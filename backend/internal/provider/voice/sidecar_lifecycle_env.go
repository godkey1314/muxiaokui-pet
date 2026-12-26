package voice

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"muxiaokui-companion/internal/redact"
	"muxiaokui-companion/internal/runtimebin"
)

func ResolveSidecarDir(baseDir string) string {
	if dir := runtimebin.ResolveVoiceSidecarDir(baseDir); dir != "" {
		return dir
	}
	return filepath.Join(baseDir, "sidecars", "voice")
}

func (s *SidecarSupervisor) buildDefaultCommand(ctx context.Context, host string, port int, token string) (*exec.Cmd, error) {
	sidecarDir := ResolveSidecarDir(s.baseDir)
	scriptPath := filepath.Join(sidecarDir, "server.py")
	if info, err := os.Stat(scriptPath); err != nil || info.IsDir() {
		return nil, ErrSidecarNotFound
	}
	pyBin := findSidecarPython(s.runtimeDir, s.baseDir, s.role)
	if pyBin == "" {
		return nil, ErrSidecarVenvNotReady
	}
	for _, sub := range []string{"voice-home", "voice-cache", "pycache", "hf-home", "torch-home", "xdg-cache", "xdg-data", "appdata", "localappdata"} {
		_ = os.MkdirAll(filepath.Join(s.runtimeDir, sub), 0o755)
	}
	args := []string{
		scriptPath,
		"--host", host,
		"--port", strconv.Itoa(port),
		"--token-env", tokenEnvName,
		"--cache-dir", filepath.Join(s.runtimeDir, "voice-cache"),
		"--role", s.role,
	}
	for _, root := range s.resolveAllowedRoots() {
		args = append(args, "--allowed-root", root)
	}
	cmd := exec.CommandContext(ctx, pyBin, args...)
	cmd.Dir = sidecarDir
	cmd.Env = BuildIsolatedSidecarEnv(s.runtimeDir, sidecarDir, token, s.role)
	cmd.WaitDelay = shutdownWaitDelay
	return cmd, nil
}

func (s *SidecarSupervisor) resolveAllowedRoots() []string {
	seen := make(map[string]struct{}, 4)
	roots := make([]string, 0, 4)
	addRoot := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return
		}
		abs, err := filepath.Abs(filepath.Clean(trimmed))
		if err != nil {
			return
		}
		key := strings.ToLower(abs)
		if _, exists := seen[key]; exists {
			return
		}
		seen[key] = struct{}{}
		roots = append(roots, abs)
	}
	if s.allowedRootsProvider != nil {
		for _, r := range s.allowedRootsProvider() {
			addRoot(r)
		}
	}
	addRoot(filepath.Join(s.baseDir, "models"))
	addRoot(filepath.Join(s.baseDir, "packs"))
	addRoot(filepath.Join(s.runtimeDir, "smart-turn"))
	return roots
}

// BuildIsolatedSidecarEnv constructs a strict allowlisted environment for the local Python sidecar.
func BuildIsolatedSidecarEnv(runtimeDir, sidecarDir, token, role string) []string {
	absRuntime, err := filepath.Abs(runtimeDir)
	if err != nil {
		absRuntime = runtimeDir
	}
	absSidecar, err := filepath.Abs(sidecarDir)
	if err != nil {
		absSidecar = sidecarDir
	}

	activeVenvDir := runtimebin.ResolveVoiceVenvDir(absRuntime, absSidecar, sidecarVenvDirName(role))
	pathParts := []string{
		filepath.Join(activeVenvDir, "Scripts"),
		filepath.Join(activeVenvDir, "bin"),
		filepath.Join(absRuntime, "bin"),
	}
	if runtime.GOOS == "windows" {
		sysRoot := os.Getenv("SystemRoot")
		if sysRoot == "" {
			sysRoot = `C:\Windows`
		}
		pathParts = append(pathParts, filepath.Join(sysRoot, "System32"), sysRoot)
	} else {
		pathParts = append(pathParts, "/usr/bin", "/bin")
	}

	env := make([]string, 0, 20)
	for _, kv := range os.Environ() {
		upper := strings.ToUpper(kv)
		if strings.HasPrefix(upper, "SYSTEMROOT=") ||
			strings.HasPrefix(upper, "WINDIR=") ||
			strings.HasPrefix(upper, "COMSPEC=") ||
			strings.HasPrefix(upper, "TEMP=") ||
			strings.HasPrefix(upper, "TMP=") ||
			strings.HasPrefix(upper, "OS=") ||
			strings.HasPrefix(upper, "NUMBER_OF_PROCESSORS=") ||
			strings.HasPrefix(upper, "PROCESSOR_ARCHITECTURE=") {
			env = append(env, kv)
		}
	}
	voiceHome := filepath.Join(absRuntime, "voice-home")
	env = append(env,
		"PATH="+strings.Join(pathParts, string(os.PathListSeparator)),
		"HOME="+voiceHome,
		"PYTHONNOUSERSITE=1",
		"PYTHONUTF8=1",
		"PYTHONPYCACHEPREFIX="+filepath.Join(absRuntime, "pycache"),
		"HF_HUB_OFFLINE=1",
		"TRANSFORMERS_OFFLINE=1",
		"HF_HOME="+filepath.Join(absRuntime, "hf-home"),
		"TORCH_HOME="+filepath.Join(absRuntime, "torch-home"),
		"TORCH_BLAS_PREFER_HIPBLASLT=0",
		"XDG_CACHE_HOME="+filepath.Join(absRuntime, "xdg-cache"),
		"XDG_DATA_HOME="+filepath.Join(absRuntime, "xdg-data"),
		tokenEnvName+"="+token,
	)
	if runtime.GOOS == "windows" {
		env = append(env,
			"USERPROFILE="+voiceHome,
			"APPDATA="+filepath.Join(absRuntime, "appdata"),
			"LOCALAPPDATA="+filepath.Join(absRuntime, "localappdata"),
			"PATHEXT=.COM;.EXE;.BAT;.CMD",
		)
	}
	return env
}

func (s *SidecarSupervisor) Stop() {
	s.mu.Lock()
	s.stopGen++
	s.stopBlockers++
	attempt := s.startAttempt
	prevState := s.state
	if attempt != nil || s.procDone != nil || s.state == "starting" || s.state == "ready" {
		s.state = "stopping"
	}
	becameStopping := s.state == "stopping" && prevState != "stopping"
	s.mu.Unlock()
	if becameStopping {
		s.notifyStateChange()
	}
	defer func() {
		s.mu.Lock()
		s.stopBlockers--
		becameStopped := false
		if s.stopBlockers == 0 && s.state == "stopping" && s.procDone == nil && s.startAttempt == nil {
			s.state = "stopped"
			becameStopped = true
		}
		s.mu.Unlock()
		if becameStopped {
			s.notifyStateChange()
		}
	}()

	if attempt != nil {
		attempt.cancel()
		<-attempt.done
	}

	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.stopLocked()
}

func (s *SidecarSupervisor) Shutdown() {
	s.shutOnce.Do(func() {
		s.mu.Lock()
		s.stopping = true
		s.cancelIdleTimerLocked()
		s.mu.Unlock()
		s.baseCancel()
		s.Stop()
		s.wg.Wait()
	})
}

func (s *SidecarSupervisor) stopLocked() {
	s.stopIfLocked(nil)
}

func (s *SidecarSupervisor) stopIfLocked(cond func() bool) bool {
	s.mu.Lock()
	if cond != nil && !cond() {
		s.mu.Unlock()
		return false
	}
	kill := s.procKill
	done := s.procDone
	procGroup := s.procGroup
	stoppingPID := s.osPID
	curProcID := s.procID
	prevState := s.state
	s.cancelIdleTimerLocked()
	s.idleOverrideTTL = 0
	s.procKill = nil
	s.procDone = nil
	s.procGroup = nil
	s.endpoint = ""
	s.token = ""
	hasProc := kill != nil || done != nil || procGroup != nil
	if hasProc {
		s.state = "stopping"
	} else {
		s.osPID = 0
		if s.stopBlockers == 0 || s.state != "stopping" {
			s.state = "stopped"
		}
	}
	s.lastErr = ""
	becameStopping := hasProc && prevState != "stopping"
	becameStoppedNoProc := !hasProc && prevState != "stopped" && s.state == "stopped"
	s.mu.Unlock()

	s.warmup.Reset(curProcID)
	if becameStopping {
		s.notifyStateChange()
	}
	s.ttsCancels.CancelAll()
	if procGroup != nil {
		procGroup.TerminateAndWait(context.Background(), processTreeStopTimeout)
	}
	if kill != nil {
		kill()
	}
	if done != nil {
		<-done
	}
	becameStopped := becameStoppedNoProc
	if hasProc {
		s.mu.Lock()
		if s.procDone == nil && s.osPID == stoppingPID {
			s.osPID = 0
		}
		if s.state == "stopping" && s.procDone == nil && s.startAttempt == nil {
			s.state = "stopped"
			becameStopped = true
		}
		s.mu.Unlock()
	}
	if becameStopped {
		s.notifyStateChange()
	}
	return true
}

func (s *SidecarSupervisor) stopResidualProcessLocked() {
	s.mu.Lock()
	kill := s.procKill
	done := s.procDone
	procGroup := s.procGroup
	stoppingPID := s.osPID
	curProcID := s.procID
	s.cancelIdleTimerLocked()
	s.idleOverrideTTL = 0
	s.procKill = nil
	s.procDone = nil
	s.procGroup = nil
	hasProc := kill != nil || done != nil || procGroup != nil
	if !hasProc {
		s.osPID = 0
	}
	s.endpoint = ""
	s.token = ""
	s.mu.Unlock()

	s.warmup.Reset(curProcID)
	if procGroup != nil {
		procGroup.TerminateAndWait(context.Background(), processTreeStopTimeout)
	}
	if kill != nil {
		kill()
	}
	if done != nil {
		<-done
	}
	if hasProc {
		s.mu.Lock()
		if s.procDone == nil && s.osPID == stoppingPID {
			s.osPID = 0
		}
		s.mu.Unlock()
	}
}

// armIdleTimerLocked resets the idle timer strictly inside an existing s.mu.Lock() critical section.
func (s *SidecarSupervisor) armIdleTimerLocked() {
	ttl := s.idleTimeout
	if s.idleOverrideTTL > 0 {
		ttl = s.idleOverrideTTL
	}
	if s.stopping || s.state != "ready" || s.inFlight > 0 || ttl <= 0 {
		return
	}
	s.cancelIdleTimerLocked()
	seq := s.idleSeq
	s.idleTimer = time.AfterFunc(ttl, func() {
		s.mu.Lock()
		if s.stopping || s.idleSeq != seq || s.inFlight > 0 {
			s.mu.Unlock()
			return
		}
		s.wg.Add(1)
		s.mu.Unlock()
		go func() {
			defer s.wg.Done()
			s.stopIfIdleSeq(seq)
		}()
	})
}

func (s *SidecarSupervisor) cancelIdleTimerLocked() {
	s.idleSeq++
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
}

func (s *SidecarSupervisor) stopIfIdleSeq(seq uint64) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	stopped := s.stopIfLocked(func() bool {
		return !s.stopping && s.idleSeq == seq && s.state == "ready" && s.inFlight == 0
	})
	if stopped {
		s.logger.Info("releasing idle local voice sidecar", "role", s.role)
	}
}

func (s *SidecarSupervisor) waitHealthy(
	ctx context.Context,
	endpoint string,
	done <-chan struct{},
	exitErrCh <-chan error,
	stderrTail *redact.TailBuffer,
) error {
	ticker := time.NewTicker(healthProbeInterval)
	defer ticker.Stop()

	for {
		if s.apiClient.ProbeHealth(ctx, endpoint) {
			return nil
		}
		select {
		case <-done:
			var waitErr error
			select {
			case waitErr = <-exitErrCh:
			default:
			}
			if tail := summarizeTail(stderrTail.String()); tail != "" {
				return fmt.Errorf("本地语音推理进程启动失败：%s", tail)
			}
			if waitErr != nil {
				return fmt.Errorf("本地语音推理进程提前退出：%w", waitErr)
			}
			return errors.New("本地语音推理进程提前退出")
		case <-ctx.Done():
			return fmt.Errorf("等待本地语音推理服务就绪超时: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}
