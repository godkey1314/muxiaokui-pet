//go:build windows

package desktopshell

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

func probeHealthOnce(ctx context.Context, baseURL string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/api/health", nil)
	if err != nil {
		return err
	}
	// Keep-alives off: each probe uses a throwaway transport, so pooled idle connections would never be reclaimed.
	client := &http.Client{Timeout: healthProbeTimeout, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health status %d", resp.StatusCode)
	}
	return nil
}

// waitServerHealthy polls /api/health until it answers 200, the backend process exits (exited closes),
// ctx ends, or serverStartTimeout elapses. exited may be nil when the process is not owned.
func waitServerHealthy(ctx context.Context, baseURL string, exited <-chan struct{}) error {
	deadline := time.Now().Add(serverStartTimeout)
	for {
		select {
		case <-exited:
			return errors.New("后端服务在健康检查完成前提前退出")
		default:
		}
		if err := probeHealthOnce(ctx, baseURL); err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("本地后端健康检查超时 (%s)", strings.TrimRight(baseURL, "/")+"/api/health")
		}
		timer := time.NewTimer(healthPollInterval)
		select {
		case <-exited:
			timer.Stop()
			return errors.New("后端服务在健康检查完成前提前退出")
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// lockBackendStart serialises "probe, then maybe spawn" across frontends of the same BaseDir with a
// named mutex. The mutex is thread-owned, so the OS thread stays pinned until unlock.
func lockBackendStart(ctx context.Context, baseDir string) (func(), error) {
	runtime.LockOSThread()
	// Resolve symlinks/junctions best-effort so two spellings of one directory share a mutex.
	canonical := baseDir
	if resolved, err := filepath.EvalSymlinks(baseDir); err == nil {
		canonical = resolved
	}
	sum := sha1.Sum([]byte(strings.ToLower(filepath.Clean(canonical))))
	name, err := windows.UTF16PtrFromString(backendMutexPrefix + hex.EncodeToString(sum[:8]))
	if err != nil {
		runtime.UnlockOSThread()
		return nil, err
	}
	handle, err := windows.CreateMutex(nil, false, name)
	if handle == 0 {
		runtime.UnlockOSThread()
		return nil, fmt.Errorf("create backend start mutex: %w", err)
	}
	for {
		event, waitErr := windows.WaitForSingleObject(handle, waitPollMs)
		switch event {
		case windows.WAIT_OBJECT_0, windows.WAIT_ABANDONED:
			var once sync.Once
			return func() {
				once.Do(func() {
					_ = windows.ReleaseMutex(handle)
					_ = windows.CloseHandle(handle)
					runtime.UnlockOSThread()
				})
			}, nil
		case uint32(windows.WAIT_TIMEOUT):
			if ctx.Err() != nil {
				_ = windows.CloseHandle(handle)
				runtime.UnlockOSThread()
				return nil, ctx.Err()
			}
		default:
			_ = windows.CloseHandle(handle)
			runtime.UnlockOSThread()
			return nil, fmt.Errorf("wait backend start mutex: %w", waitErr)
		}
	}
}

// processStillActive is the Win32 STILL_ACTIVE exit code; x/sys/windows does not export it.
const processStillActive = 259

func processAlive(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == processStillActive
}

// waitProcessExit blocks until pid has exited, the timeout elapses, or ctx ends. It reports whether the
// process is gone (a process that cannot be opened is treated as gone).
func waitProcessExit(ctx context.Context, pid int, timeout time.Duration) bool {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return true
	}
	defer windows.CloseHandle(h)
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		if event, _ := windows.WaitForSingleObject(h, waitPollMs); event == windows.WAIT_OBJECT_0 {
			return true
		}
	}
	return false
}
