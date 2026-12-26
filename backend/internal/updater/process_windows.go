//go:build windows

package updater

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	winProcessStillActive = 259
	wmCloseMessage        = 0x0010
	waitPollInterval      = 150 * time.Millisecond
)

var (
	modUser32                 = windows.NewLazySystemDLL("user32.dll")
	procEnumWindows           = modUser32.NewProc("EnumWindows")
	procGetWindowThreadProcID = modUser32.NewProc("GetWindowThreadProcessId")
	procPostMessageW          = modUser32.NewProc("PostMessageW")
)

// StartDetachedUpdater launches the copied updater executable outside the server's kill-on-close
// Job Object so it survives after the old muxiaokui-server.exe exits to release file locks.
// Refuses to silently fall back into a kill-on-close Job when breakaway is denied by a sandbox.
func StartDetachedUpdater(exePath string, args []string, workDir string) error {
	cmd := exec.Command(exePath, args...)
	cmd.Dir = workDir
	cmd.Env = CleanChildRuntimeEnv(os.Environ())
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_BREAKAWAY_FROM_JOB,
	}
	if err := cmd.Start(); err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return fmt.Errorf("%w: 当前运行环境禁止更新器脱离父进程作业，请关闭程序后手动替换更新", ErrApplyFailed)
		}
		return fmt.Errorf("%w: %v", ErrApplyFailed, err)
	}
	return nil
}

// LaunchDetachedApp reopens a desktop launcher after in-place replacement completes with clean env.
func LaunchDetachedApp(exePath, workDir string) error {
	cmd := exec.Command(exePath)
	cmd.Dir = workDir
	cmd.Env = CleanChildRuntimeEnv(os.Environ())
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP,
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("relaunch %s: %w", filepath.Base(exePath), err)
	}
	return nil
}

// WaitProcessExit waits until pid terminates or timeout expires.
func WaitProcessExit(ctx context.Context, pid int, timeout time.Duration) bool {
	if pid <= 0 || pid == os.Getpid() {
		return true
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return true
	}
	defer windows.CloseHandle(h)
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		event, _ := windows.WaitForSingleObject(h, uint32(waitPollInterval.Milliseconds()))
		if event == windows.WAIT_OBJECT_0 {
			return true
		}
		var code uint32
		if err := windows.GetExitCodeProcess(h, &code); err == nil && code != winProcessStillActive {
			return true
		}
	}
	return false
}

// CleanupLingeringServer stops any muxiaokui-server.exe still running from baseDir (for example,
// a detached backend left behind by a timed-out --check-runtime probe) using a verified kernel handle.
func CleanupLingeringServer(ctx context.Context, runtimeDir, baseDir string) {
	absBase, err := filepath.Abs(filepath.Clean(baseDir))
	if err != nil {
		absBase = filepath.Clean(baseDir)
	}
	allowed := map[string]struct{}{
		strings.ToLower(filepath.Join(absBase, "app", "muxiaokui-server.exe")): {},
		strings.ToLower(filepath.Join(absBase, "muxiaokui-server.exe")):        {},
	}
	matches := openMatchingProcesses(allowed)
	for _, m := range matches {
		defer windows.CloseHandle(m.handle)
	}
	if len(matches) == 0 {
		return
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		if allHandlesExited(matches) {
			return
		}
		time.Sleep(waitPollInterval)
	}
	for _, m := range matches {
		if handleStillAlive(m.handle) {
			_ = windows.TerminateProcess(m.handle, 0)
			_, _ = windows.WaitForSingleObject(m.handle, 2000)
		}
	}
	_ = os.Remove(filepath.Join(runtimeDir, "server.json"))
}

// CloseSiblingDesktopApps finds running desktop/studio launchers strictly inside baseDir,
// holds verified kernel handles across the wait/terminate window (preventing PID-reuse mis-kills),
// posts WM_CLOSE gracefully first, and terminates only handles still alive after timeout.
func CloseSiblingDesktopApps(ctx context.Context, baseDir string, timeout time.Duration) []string {
	absBase, err := filepath.Abs(filepath.Clean(baseDir))
	if err != nil {
		absBase = filepath.Clean(baseDir)
	}
	allowed := map[string]struct{}{
		strings.ToLower(filepath.Join(absBase, petLauncherFilename)):    {},
		strings.ToLower(filepath.Join(absBase, studioLauncherFilename)): {},
		strings.ToLower(filepath.Join(absBase, "muxiaokui-desktop.exe")): {},
		strings.ToLower(filepath.Join(absBase, "muxiaokui-studio.exe")):  {},
	}
	matches := openMatchingProcesses(allowed)
	for _, m := range matches {
		defer windows.CloseHandle(m.handle)
	}
	if len(matches) == 0 {
		return nil
	}

	pids := make(map[uint32]struct{}, len(matches))
	seenPath := make(map[string]struct{}, len(matches))
	var closedPaths []string
	for _, m := range matches {
		pids[m.pid] = struct{}{}
		key := strings.ToLower(m.exePath)
		if _, ok := seenPath[key]; !ok {
			seenPath[key] = struct{}{}
			closedPaths = append(closedPaths, m.exePath)
		}
	}

	postCloseToProcessWindows(pids)

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		if allHandlesExited(matches) {
			return closedPaths
		}
		time.Sleep(waitPollInterval)
	}

	for _, m := range matches {
		if handleStillAlive(m.handle) {
			_ = windows.TerminateProcess(m.handle, 0)
			_, _ = windows.WaitForSingleObject(m.handle, 2000)
		}
	}
	return closedPaths
}

type matchedProcess struct {
	pid     uint32
	exePath string
	handle  windows.Handle
}

func openMatchingProcesses(allowedPaths map[string]struct{}) []matchedProcess {
	allowedNames := make(map[string]struct{}, len(allowedPaths))
	for p := range allowedPaths {
		allowedNames[strings.ToLower(filepath.Base(p))] = struct{}{}
	}

	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snap, &entry); err != nil {
		return nil
	}

	selfPID := uint32(os.Getpid())
	var out []matchedProcess
	for {
		pid := entry.ProcessID
		exeName := strings.ToLower(windows.UTF16ToString(entry.ExeFile[:]))
		_, nameMatch := allowedNames[exeName]
		if pid != selfPID && pid != 0 && nameMatch {
			h, openErr := windows.OpenProcess(
				windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE|windows.PROCESS_TERMINATE,
				false,
				pid,
			)
			if openErr == nil {
				fullPath := queryHandleImagePath(h)
				if fullPath != "" {
					if _, ok := allowedPaths[strings.ToLower(filepath.Clean(fullPath))]; ok {
						out = append(out, matchedProcess{pid: pid, exePath: filepath.Clean(fullPath), handle: h})
						h = 0
					}
				}
				if h != 0 {
					_ = windows.CloseHandle(h)
				}
			}
		}
		if err := windows.Process32Next(snap, &entry); err != nil {
			break
		}
	}
	return out
}

func queryHandleImagePath(h windows.Handle) string {
	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:size])
}

func handleStillAlive(h windows.Handle) bool {
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == winProcessStillActive
}

func allHandlesExited(matches []matchedProcess) bool {
	for _, m := range matches {
		if handleStillAlive(m.handle) {
			return false
		}
	}
	return true
}

func postCloseToProcessWindows(pids map[uint32]struct{}) {
	cb := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		var wpid uint32
		_, _, _ = procGetWindowThreadProcID.Call(hwnd, uintptr(unsafe.Pointer(&wpid)))
		if _, match := pids[wpid]; match {
			_, _, _ = procPostMessageW.Call(hwnd, wmCloseMessage, 0, 0)
		}
		return 1
	})
	_, _, _ = procEnumWindows.Call(cb, 0)
}
