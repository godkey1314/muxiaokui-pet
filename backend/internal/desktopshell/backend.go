//go:build windows

package desktopshell

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"muxiaokui-companion/internal/lifecycle"
)

const (
	leaseHeaderTimeout = 5 * time.Second
	leaseAttachRetries = 3
	retiringServerExit = 15 * time.Second
	leaseCloseWait     = 2 * time.Second
	waitPollMs         = 200
	serverLogTailBytes = 4096
	serverLogTailLines = 4
	// serverLogMaxBytes bounds server.log: a larger file is moved to server.log.old before the next spawn.
	serverLogMaxBytes    = 5 << 20
	backendMutexPrefix   = `Local\muxiaokui-backend-`
	healthProbeTimeout   = 1500 * time.Millisecond
	registrationProbeTTL = 3 * time.Second
)

var errBackendRetiring = errors.New("后端正在退出")

// backendHandle is one frontend's attachment to the shared backend. Closing it only drops this
// frontend's lease; the backend exits by itself once the last frontend has left.
type backendHandle struct {
	baseURL      string
	enableStudio bool
	// startedPID is non-zero when this frontend spawned the backend (used by --check-runtime to wait for teardown).
	startedPID int

	cancelLease context.CancelFunc
	leaseDone   chan struct{}
	closeOnce   sync.Once
}

func (b *backendHandle) Close() {
	if b == nil {
		return
	}
	b.closeOnce.Do(func() {
		b.cancelLease()
		select {
		case <-b.leaseDone:
		case <-time.After(leaseCloseWait):
		}
	})
}

// validateFrontendAssets checks that the files this frontend needs exist before any process is spawned.
func validateFrontendAssets(cfg desktopConfig) error {
	if !fileExists(cfg.ServerBinary) {
		return fmt.Errorf("未找到桌面端配套后端程序：%s（请先运行 scripts/build-desktop.ps1）", cfg.ServerBinary)
	}
	if cfg.Spec.Mode == ModeStudio {
		if !cfg.EnableStudio {
			return fmt.Errorf("未找到 Studio 管理端静态构建产物（index.html）：%s（请先运行 scripts/build-desktop.ps1）", cfg.StudioDistDir)
		}
		return nil
	}
	if !fileExists(filepath.Join(cfg.PlayerDistDir, "index.html")) {
		return fmt.Errorf("未找到玩家端静态构建产物（index.html）：%s（请先运行 scripts/build-desktop.ps1）", cfg.PlayerDistDir)
	}
	return nil
}

// ensureBackend attaches to the single shared backend of cfg.BaseDir, starting it first when none is
// alive, and holds a lease for the lifetime of the returned handle.
func ensureBackend(ctx context.Context, cfg desktopConfig, logger *slog.Logger) (*backendHandle, error) {
	if err := validateFrontendAssets(cfg); err != nil {
		return nil, err
	}
	unlock, err := lockBackendStart(ctx, cfg.BaseDir)
	if err != nil {
		return nil, err
	}
	defer unlock()

	var lastErr error
	for attempt := 0; attempt < leaseAttachRetries; attempt++ {
		reg, startedPID, err := resolveBackend(ctx, cfg, logger)
		if err != nil {
			return nil, err
		}
		if cfg.Spec.Mode == ModeStudio && !reg.EnableStudio {
			return nil, errors.New("已运行的后端未开启 Studio（它由不含管理端的发行布局启动）。请先退出所有桌宠/管理端后重试")
		}
		handle, err := attachLease(reg, startedPID, logger)
		if err == nil {
			return handle, nil
		}
		lastErr = err
		if !errors.Is(err, errBackendRetiring) {
			return nil, err
		}
		logger.Info("backend is retiring, waiting for it to exit before retrying", "pid", reg.PID)
		if !waitProcessExit(ctx, reg.PID, retiringServerExit) {
			return nil, fmt.Errorf("退出中的后端（pid %d）超时未退出，为避免同目录出现两个后端已放弃重试", reg.PID)
		}
	}
	return nil, fmt.Errorf("附着本地后端失败: %w", lastErr)
}

func registrationPath(baseDir string) string {
	return filepath.Join(baseDir, ".runtime", lifecycle.RegistrationFileName)
}

func serverLogPath(baseDir string) string {
	return filepath.Join(baseDir, ".runtime", "logs", "server.log")
}

func resolveBackend(ctx context.Context, cfg desktopConfig, logger *slog.Logger) (lifecycle.Registration, int, error) {
	regPath := registrationPath(cfg.BaseDir)
	reg, state := inspectRegistration(ctx, regPath)
	switch state {
	case registrationHealthy:
		logger.Info("attaching to running companion backend", "mode", cfg.Spec.Mode, "url", reg.URL, "pid", reg.PID)
		return reg, 0, nil
	case registrationUnresponsive:
		// A live backend that is busy or still booting must never be replaced: two backends would
		// share one SQLite file, .dsh-home and llama pid file.
		healthy, err := waitRegisteredBackend(ctx, reg)
		if err != nil {
			return lifecycle.Registration{}, 0, err
		}
		if healthy {
			logger.Info("attaching to running companion backend after it became responsive", "mode", cfg.Spec.Mode, "url", reg.URL, "pid", reg.PID)
			return reg, 0, nil
		}
	}
	return startSharedServer(ctx, cfg, regPath, logger)
}

type registrationState int

const (
	// registrationAbsent: no usable registration (missing, malformed, non-loopback or its process is gone).
	registrationAbsent registrationState = iota
	registrationHealthy
	// registrationUnresponsive: the registered process is alive but /api/health did not answer in time.
	registrationUnresponsive
)

// normalizeBackendURL reduces a registered address to canonical http://host:port. server.json lives in
// a portable directory, so it is untrusted input: only plain-http loopback origins are accepted.
func normalizeBackendURL(raw string) (string, bool) {
	origin, ok := extractLoopbackOrigin(raw)
	if !ok || !strings.HasPrefix(origin, "http://") {
		return "", false
	}
	return origin, true
}

func inspectRegistration(ctx context.Context, regPath string) (lifecycle.Registration, registrationState) {
	reg, err := lifecycle.ReadRegistration(regPath)
	if err != nil {
		return lifecycle.Registration{}, registrationAbsent
	}
	origin, ok := normalizeBackendURL(reg.URL)
	if !ok || !processAlive(reg.PID) {
		return lifecycle.Registration{}, registrationAbsent
	}
	reg.URL = origin
	probeCtx, cancel := context.WithTimeout(ctx, registrationProbeTTL)
	defer cancel()
	if err := probeHealthOnce(probeCtx, reg.URL); err != nil {
		return reg, registrationUnresponsive
	}
	return reg, registrationHealthy
}

// waitRegisteredBackend waits for a live-but-silent backend to answer. It returns (false, nil) when the
// process died meanwhile (the registration is then stale and a new backend may start).
func waitRegisteredBackend(ctx context.Context, reg lifecycle.Registration) (bool, error) {
	deadline := time.Now().Add(serverStartTimeout)
	for {
		probeCtx, cancel := context.WithTimeout(ctx, registrationProbeTTL)
		err := probeHealthOnce(probeCtx, reg.URL)
		cancel()
		if err == nil {
			return true, nil
		}
		if !processAlive(reg.PID) {
			return false, nil
		}
		if time.Now().After(deadline) {
			return false, fmt.Errorf("已登记的后端（pid %d）进程存活但长时间无响应，为避免起第二个后端已终止。请结束该进程后重试", reg.PID)
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(healthPollInterval):
		}
	}
}

func startSharedServer(ctx context.Context, cfg desktopConfig, regPath string, logger *slog.Logger) (lifecycle.Registration, int, error) {
	_ = os.Remove(regPath)
	logPath := serverLogPath(cfg.BaseDir)
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return lifecycle.Registration{}, 0, fmt.Errorf("create server log dir: %w", err)
	}
	rotateServerLog(logPath)
	logStart := fileSize(logPath)
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return lifecycle.Registration{}, 0, fmt.Errorf("open server log: %w", err)
	}

	cmd := exec.Command(cfg.ServerBinary)
	cmd.Dir = cfg.BaseDir
	cmd.Env = buildBackendEnv(os.Environ(), cfg)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	// Detached from this frontend: the backend must outlive whichever exe started it.
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP,
	}
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return lifecycle.Registration{}, 0, fmt.Errorf("start companion server: %w", err)
	}
	_ = logFile.Close()
	pid := cmd.Process.Pid

	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()

	startTimer := time.NewTimer(serverStartTimeout)
	defer startTimer.Stop()
	for {
		if reg, err := lifecycle.ReadRegistration(regPath); err == nil && reg.PID == pid {
			if origin, ok := normalizeBackendURL(reg.URL); ok {
				reg.URL = origin
				if err := waitServerHealthy(ctx, reg.URL, exited); err != nil {
					_ = cmd.Process.Kill()
					return lifecycle.Registration{}, 0, withServerLogTail(err, logPath, logStart)
				}
				logger.Info("started shared companion backend", "mode", cfg.Spec.Mode, "url", reg.URL, "pid", pid, "enableStudio", reg.EnableStudio)
				return reg, pid, nil
			}
		}
		select {
		case <-exited:
			return lifecycle.Registration{}, 0, withServerLogTail(errors.New("后端服务启动后提前退出"), logPath, logStart)
		case <-ctx.Done():
			_ = cmd.Process.Kill()
			return lifecycle.Registration{}, 0, ctx.Err()
		case <-startTimer.C:
			_ = cmd.Process.Kill()
			return lifecycle.Registration{}, 0, withServerLogTail(errors.New("等待本地伴侣后端就绪超时"), logPath, logStart)
		case <-time.After(healthPollInterval):
		}
	}
}

// rotateServerLog moves an oversized server.log aside so the file cannot grow without bound.
func rotateServerLog(path string) {
	if fileSize(path) > serverLogMaxBytes {
		_ = os.Rename(path, path+".old")
	}
}

func fileSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}

// withServerLogTail appends the part of server.log written by this spawn (offset logStart onwards),
// so a backend that dies silently is never blamed for an earlier run's output.
func withServerLogTail(err error, logPath string, logStart int64) error {
	tail := readLogTail(logPath, logStart, serverLogTailBytes, serverLogTailLines)
	if tail == "" {
		return err
	}
	return fmt.Errorf("%w: %s", err, tail)
}

func readLogTail(path string, from, maxBytes int64, maxLines int) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	start := info.Size() - maxBytes
	if start < from {
		start = from
	}
	if start < 0 || start >= info.Size() {
		return ""
	}
	buf := make([]byte, info.Size()-start)
	if _, err := f.ReadAt(buf, start); err != nil && !errors.Is(err, io.EOF) {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(buf)), "\n")
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.TrimSpace(strings.Join(lines, " | "))
}

// attachLease opens the long-lived lease connection and keeps it until the handle is closed.
func attachLease(reg lifecycle.Registration, startedPID int, logger *slog.Logger) (*backendHandle, error) {
	leaseCtx, cancel := context.WithCancel(context.Background())
	client := &http.Client{Transport: &http.Transport{Proxy: nil, ResponseHeaderTimeout: leaseHeaderTimeout}}
	req, err := http.NewRequestWithContext(leaseCtx, http.MethodGet, strings.TrimRight(reg.URL, "/")+lifecycle.LeaseRoute, nil)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("build lease request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("attach backend lease: %w", err)
	}
	if resp.StatusCode == http.StatusServiceUnavailable {
		_ = resp.Body.Close()
		cancel()
		return nil, errBackendRetiring
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		cancel()
		return nil, fmt.Errorf("backend lease rejected with HTTP %d", resp.StatusCode)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		if leaseCtx.Err() == nil {
			logger.Warn("backend lease connection lost", "url", reg.URL)
		}
	}()
	return &backendHandle{
		baseURL:      strings.TrimRight(reg.URL, "/"),
		enableStudio: reg.EnableStudio,
		startedPID:   startedPID,
		cancelLease:  cancel,
		leaseDone:    done,
	}, nil
}
