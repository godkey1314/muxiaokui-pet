package dsh

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"muxiaokui-companion/internal/procgroup"
	"muxiaokui-companion/internal/protocol"
)

func (s *Supervisor) launchForGeneration(expectedGen uint64, resetRestarts bool) error {
	s.opMu.Lock()
	ev, startGate, err := s.launchForGenerationLocked(expectedGen, resetRestarts)
	s.opMu.Unlock()
	finishLaunch(ev, startGate)
	return err
}

// launchForGenerationLocked atomically checks and transitions state to "starting" under opMu -> mu,
// eliminating TOCTOU double-launches and returning a deferred stateEvent + startGate so external
// onState callbacks run strictly outside opMu and mu without reordering behind ready/error transitions.
func (s *Supervisor) launchForGenerationLocked(expectedGen uint64, resetRestarts bool) (stateEvent, chan struct{}, error) {
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		return stateEvent{}, nil, errors.New("dsh supervisor is shutting down")
	}
	if expectedGen != 0 && s.generation != expectedGen {
		s.mu.Unlock()
		return stateEvent{}, nil, nil
	}
	if s.procCancel != nil || s.state == "ready" || s.state == "stopping" || (expectedGen == 0 && s.state == "starting") {
		s.mu.Unlock()
		return stateEvent{}, nil, nil
	}

	nodeBin := FindPortableNodeBin(s.profile.RuntimeDir())
	if nodeBin == "" {
		s.state = "error"
		s.lastErr = "未检测到便携 Node.js，请先执行环境一键补齐"
		ev := s.notifier.Prepare("error", s.lastErr)
		s.mu.Unlock()
		return ev, nil, errors.New("portable node not found")
	}
	if !s.profile.IsReady() {
		s.state = "stopped"
		s.lastErr = "DSH 伴侣环境尚未初始化完成，请先执行环境一键补齐"
		ev := s.notifier.Prepare("stopped", s.lastErr)
		s.mu.Unlock()
		return ev, nil, errors.New("companion profile not ready")
	}
	entryScript := FindDSHEntryScript(s.profile.RuntimeDir())
	dshBin := FindDSHBin(s.profile.RuntimeDir())
	if entryScript == "" && dshBin == "" {
		s.state = "error"
		s.lastErr = "未检测到项目隔离版 DSH，请先执行环境一键补齐"
		ev := s.notifier.Prepare("error", s.lastErr)
		s.mu.Unlock()
		return ev, nil, errors.New("portable dsh not found")
	}

	if resetRestarts {
		s.restartCount = 0
		s.lastErr = ""
	}
	s.generation++
	gen := s.generation
	procCtx, procCancel := context.WithCancel(s.baseCtx)
	done := make(chan struct{})
	startGate := make(chan struct{})
	s.state = "starting"
	s.nodeVersion = ""
	s.dshVersion = ""
	s.procCancel = procCancel
	s.procDone = done
	ev := s.notifier.Prepare("starting", s.lastErr)
	// Register goroutine under s.mu + !s.stopping BEFORE unlocking so Shutdown()'s s.wg.Wait() cannot race s.wg.Add(1).
	s.wg.Add(1)
	s.mu.Unlock()

	s.retrySched.Cancel()

	go func() {
		defer s.wg.Done()
		defer close(done)
		select {
		case <-startGate:
		case <-procCtx.Done():
			procCancel()
			return
		}
		if procCtx.Err() != nil {
			procCancel()
			return
		}
		if removed := s.profile.CleanStaleLocks(); len(removed) > 0 {
			s.logger.Warn("removed stale dsh lock files before launch", "count", len(removed), "files", removed)
		}
		if err := s.profile.SyncManagedProfile(); err != nil {
			s.logger.Warn("sync companion managed profile before dsh launch failed", "error", err)
		}
		s.superviseProcess(gen, procCtx, procCancel, nodeBin, entryScript, dshBin)
	}()
	return ev, startGate, nil
}

func (s *Supervisor) superviseProcess(
	gen uint64,
	procCtx context.Context,
	procCancel context.CancelFunc,
	nodeBin, entryScript, dshBin string,
) {
	defer procCancel()
	defer func() {
		s.mu.Lock()
		if s.generation == gen {
			s.procCancel = nil
			s.procDone = nil
			s.procGroup = nil
			s.osPID = 0
		}
		s.mu.Unlock()
	}()

	isoEnv := BuildIsolatedDSHEnv(s.profile.RuntimeDir(), s.profile.DSHHome())

	// Version probes execute inside procCtx so StopProcess / BeforeNodeUpgrade can abort immediately.
	if ver, ok := s.probeVersionQuick(procCtx, isoEnv, nodeBin, "-v"); ok {
		s.mu.Lock()
		if s.generation == gen && !s.stopping {
			s.nodeVersion = ver
		}
		s.mu.Unlock()
		if !protocol.MeetsMinNodeVersion(ver) {
			msg := protocol.FormatNodeVersionHint(ver)
			s.setStateForGen(gen, "error", msg)
			return
		}
	}
	if procCtx.Err() != nil {
		return
	}
	if ver := readDSHPackageVersion(s.profile.RuntimeDir()); ver != "" {
		s.mu.Lock()
		if s.generation == gen && !s.stopping {
			s.dshVersion = ver
		}
		s.mu.Unlock()
	} else if entryScript != "" {
		if ver, ok := s.probeVersionQuick(procCtx, isoEnv, nodeBin, entryScript, "--version"); ok {
			s.mu.Lock()
			if s.generation == gen && !s.stopping {
				s.dshVersion = ver
			}
			s.mu.Unlock()
		}
	} else if dshBin != "" {
		if ver, ok := s.probeVersionQuick(procCtx, isoEnv, dshBin, "--version"); ok {
			s.mu.Lock()
			if s.generation == gen && !s.stopping {
				s.dshVersion = ver
			}
			s.mu.Unlock()
		}
	}
	if procCtx.Err() != nil {
		return
	}

	_ = os.MkdirAll(s.profile.WorkDir(), 0o755)
	_ = os.MkdirAll(s.profile.DSHHome(), 0o755)

	dshArgs := []string{
		"--profile", protocol.DSHCompanionProfileName,
		"--no-open",
		"--host", "127.0.0.1",
		"--port", "0",
	}
	cmd := s.commandFactory(procCtx, isoEnv, s.profile.WorkDir(), nodeBin, entryScript, dshBin, dshArgs)
	if cmd == nil {
		s.handleProcessExit(gen, errors.New("无法构造隔离 DSH 启动命令"))
		return
	}
	if cmd.Dir == "" {
		cmd.Dir = s.profile.WorkDir()
	}
	if cmd.Env == nil {
		cmd.Env = isoEnv
	}
	if cmd.WaitDelay <= 0 {
		cmd.WaitDelay = s.waitDelay
	}

	type launchInfo struct {
		baseURL string
		token   string
	}
	launchCh := make(chan launchInfo, 1)
	var stderrTailMu sync.Mutex
	var stderrTail []string
	recordStderr := func(line string) {
		redacted := truncateRunes(redactSensitiveURL(line), maxStderrLineRunes)
		stderrTailMu.Lock()
		stderrTail = append(stderrTail, redacted)
		if len(stderrTail) > 12 {
			stderrTail = stderrTail[len(stderrTail)-12:]
		}
		stderrTailMu.Unlock()
	}
	formatStderrTail := func() string {
		stderrTailMu.Lock()
		joined := strings.Join(stderrTail, " | ")
		stderrTailMu.Unlock()
		return truncateRunes(joined, maxStderrTailRunes)
	}

	handleLine := func(line string, isStderr bool) {
		if baseURL, token, ok := extractLaunchURL(line); ok {
			select {
			case launchCh <- launchInfo{baseURL: baseURL, token: token}:
			default:
			}
			s.logger.Info("dsh loopback endpoint ready", "gen", gen, "url", baseURL)
			return
		}
		if isStderr {
			trimmed := strings.TrimSpace(line)
			if trimmed != "" {
				recordStderr(trimmed)
			}
		}
	}

	// Bind custom io.Writers directly instead of StdoutPipe/StderrPipe + pre-Wait pipeWG.Wait() so Go's
	// cmd.WaitDelay forcefully closes inherited stdio handles if a grandchild lingers after exit/cancel.
	stdoutWriter := newLineCallbackWriter(func(line string) { handleLine(line, false) })
	stderrWriter := newLineCallbackWriter(func(line string) { handleLine(line, true) })
	cmd.Stdout = stdoutWriter
	cmd.Stderr = stderrWriter

	if err := cmd.Start(); err != nil {
		s.handleProcessExit(gen, fmt.Errorf("start isolated dsh: %w", err))
		return
	}
	var pg *procgroup.ProcessGroup
	if cmd.Process != nil && cmd.Process.Pid > 0 {
		pg = procgroup.AttachProcessTree(cmd.Process.Pid)
		s.mu.Lock()
		if s.generation == gen {
			s.osPID = cmd.Process.Pid
			s.procGroup = pg
		}
		s.mu.Unlock()
	}
	defer func() {
		if pg != nil {
			pg.TerminateAndWait(context.Background(), 8*time.Second)
		}
	}()
	s.logger.Info("isolated dsh process started", "gen", gen, "pid", cmd.Process.Pid, "profile", protocol.DSHCompanionProfileName)

	waitCh := make(chan error, 1)
	go func() {
		waitErr := cmd.Wait()
		stdoutWriter.Flush()
		stderrWriter.Flush()
		waitCh <- waitErr
	}()

	startTimer := time.NewTimer(s.startupTimeout)
	var info launchInfo
	select {
	case info = <-launchCh:
		startTimer.Stop()
	case waitErr := <-waitCh:
		startTimer.Stop()
		tail := formatStderrTail()
		if waitErr != nil {
			s.handleProcessExit(gen, fmt.Errorf("dsh exited before ready (%w): %s", waitErr, tail))
		} else {
			s.handleProcessExit(gen, fmt.Errorf("dsh exited before ready (code 0): %s", tail))
		}
		return
	case <-startTimer.C:
		procCancel()
		<-waitCh
		tail := formatStderrTail()
		if tail != "" {
			s.handleProcessExit(gen, fmt.Errorf("等待隔离 DSH 就绪超时: %s", tail))
		} else {
			s.handleProcessExit(gen, errors.New("等待隔离 DSH 就绪超时"))
		}
		return
	case <-procCtx.Done():
		startTimer.Stop()
		<-waitCh
		return
	}

	connectCtx, connectCancel := context.WithTimeout(procCtx, 15*time.Second)
	client, err := Connect(connectCtx, info.baseURL, info.token, ClientOptions{
		Logger: s.logger,
		OnClosed: func(closeErr error) {
			s.logger.Warn("dsh remote.mux connection closed unexpectedly", "gen", gen, "error", redactSensitiveURL(fmt.Sprint(closeErr)))
			procCancel()
		},
	})
	connectCancel()
	if err != nil {
		procCancel()
		<-waitCh
		s.handleProcessExit(gen, fmt.Errorf("连接隔离 DSH 鉴权通道失败: %w", err))
		return
	}

	onReady := s.notifier.OnReady()
	s.mu.Lock()
	if s.stopping || s.generation != gen || s.state == "stopped" || s.state == "stopping" {
		s.mu.Unlock()
		_ = client.Close()
		<-waitCh
		return
	}
	if procCtx.Err() != nil || client.IsClosed() {
		s.mu.Unlock()
		_ = client.Close()
		<-waitCh
		s.handleProcessExit(gen, errors.New("隔离 DSH 连接在初始化阶段意外中断"))
		return
	}
	s.client = client
	s.state = "ready"
	s.lastErr = ""
	s.restartCount = 0
	ev := s.notifier.Prepare("ready", "")
	// Register background post-ready tasks under s.mu + s.wg before releasing lock so Shutdown drains them cleanly.
	s.wg.Add(1)
	if onReady != nil {
		s.wg.Add(1)
	}
	s.mu.Unlock()

	ev.Emit()
	s.logger.Info("isolated dsh ready", "gen", gen, "profile", protocol.DSHCompanionProfileName)
	// Seed default Mu Xiaokui persona asynchronously after marking ready so cold start is never delayed by settings RPC.
	go func() {
		defer s.wg.Done()
		seedCtx, seedCancel := context.WithTimeout(procCtx, 8*time.Second)
		defer seedCancel()
		if seedErr := client.EnsureDefaultPersona(seedCtx); seedErr != nil && procCtx.Err() == nil {
			s.logger.Warn("seed default Mu Xiaokui persona skipped", "gen", gen, "error", redactSensitiveURL(seedErr.Error()))
		}
	}()
	if onReady != nil {
		go func() {
			defer s.wg.Done()
			onReady(procCtx, client)
		}()
	}

	waitErr := <-waitCh
	_ = client.Close()
	s.mu.Lock()
	if s.client == client {
		s.client = nil
	}
	sameGen := s.generation == gen
	s.mu.Unlock()

	if sameGen && !s.isStoppedOrStopping() {
		if waitErr != nil {
			s.handleProcessExit(gen, fmt.Errorf("隔离 DSH 进程意外退出: %w", waitErr))
		} else {
			s.handleProcessExit(gen, errors.New("隔离 DSH 进程意外退出（退出码 0）"))
		}
	}
}

func (s *Supervisor) isStoppedOrStopping() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.stopping || s.state == "stopped" || s.state == "stopping"
}

func (s *Supervisor) handleProcessExit(gen uint64, cause error) {
	if s.baseCtx.Err() != nil {
		return
	}
	errMsg := redactSensitiveURL(cause.Error())

	s.mu.Lock()
	if s.stopping || s.state == "stopped" || s.state == "stopping" || s.generation != gen {
		s.mu.Unlock()
		return
	}
	s.procCancel = nil
	s.procDone = nil
	s.procGroup = nil
	s.osPID = 0
	s.restartCount++
	attempt := s.restartCount
	if attempt > maxAutoRestarts {
		s.state = "error"
		s.lastErr = fmt.Sprintf("隔离 DSH 连续启动/运行失败（已重试 %d 次）：%s", maxAutoRestarts, errMsg)
		msg := s.lastErr
		ev := s.notifier.Prepare("error", msg)
		s.mu.Unlock()
		s.logger.Error("dsh supervisor gave up after max restarts", "gen", gen, "error", msg)
		ev.Emit()
		return
	}
	s.state = "starting"
	s.lastErr = errMsg
	retryCtx, retryCancel := s.retrySched.Replace(s.baseCtx)
	ev := s.notifier.Prepare("starting", errMsg)
	s.wg.Add(1)
	s.mu.Unlock()

	ev.Emit()

	backoff := time.Duration(attempt*attempt) * s.retryBaseBackoff
	s.logger.Warn("dsh process exited, scheduling restart", "gen", gen, "attempt", attempt, "backoff", backoff, "error", errMsg)

	go func() {
		defer s.wg.Done()
		defer retryCancel()
		timer := time.NewTimer(backoff)
		defer timer.Stop()
		select {
		case <-retryCtx.Done():
			return
		case <-timer.C:
		}
		if err := s.launchForGeneration(gen, false); err != nil {
			s.logger.Warn("dsh scheduled restart failed", "gen", gen, "error", redactSensitiveURL(err.Error()))
		}
	}()
}

func (s *Supervisor) setStateForGen(gen uint64, state, errMsg string) {
	s.mu.Lock()
	if s.generation != gen || s.stopping {
		s.mu.Unlock()
		return
	}
	s.state = state
	s.lastErr = errMsg
	ev := s.notifier.Prepare(state, errMsg)
	s.mu.Unlock()
	ev.Emit()
}
