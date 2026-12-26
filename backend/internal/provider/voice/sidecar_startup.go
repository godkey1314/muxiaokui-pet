package voice

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"muxiaokui-companion/internal/procgroup"
	"muxiaokui-companion/internal/redact"
)

// EnsureRunning lazily starts the local Python voice sidecar and returns its loopback base URL and auth token.
func (s *SidecarSupervisor) EnsureRunning(ctx context.Context) (string, string, error) {
	endpoint, token, release, err := s.acquire(ctx)
	if err != nil {
		return "", "", err
	}
	release()
	return endpoint, token, nil
}

// acquire guarantees the sidecar is healthy and increments inFlight atomically while disarming
// the idle shutdown timer so long inference calls can never be terminated mid-flight.
// Process startup is decoupled from individual caller contexts so a short-timeout request (e.g. Smart Turn
// or an interrupted utterance) never kills an in-flight sidecar boot shared with other callers.
func (s *SidecarSupervisor) acquire(ctx context.Context) (string, string, func(), error) {
	for {
		if err := ctx.Err(); err != nil {
			return "", "", nil, err
		}

		s.mu.Lock()
		if s.stopping || s.stopBlockers > 0 {
			s.mu.Unlock()
			return "", "", nil, ErrSidecarStopped
		}

		if s.state == "ready" && s.endpoint != "" {
			curEndpoint := s.endpoint
			curToken := s.token
			// Reserve an in-flight slot before releasing mu so idle shutdown cannot stop the process during health check.
			s.inFlight++
			s.cancelIdleTimerLocked()
			s.mu.Unlock()

			if s.apiClient.ProbeHealth(ctx, curEndpoint) {
				return curEndpoint, curToken, s.releaseInFlight, nil
			}
			if ctx.Err() != nil {
				s.releaseInFlight()
				return "", "", nil, ctx.Err()
			}

			// Never kill a running sidecar while other inference calls are still in flight.
			s.mu.Lock()
			otherActive := s.inFlight > 1
			stillReady := !s.stopping && s.state == "ready" && s.endpoint == curEndpoint
			if otherActive && stillReady {
				s.mu.Unlock()
				return curEndpoint, curToken, s.releaseInFlight, nil
			}
			s.mu.Unlock()
			s.releaseInFlight()

			// Unhealthy with no active callers: atomically verify inFlight==0 under s.mu before stopping.
			s.opMu.Lock()
			s.stopIfLocked(func() bool {
				return !s.stopping && s.state == "ready" && s.endpoint == curEndpoint && s.inFlight == 0
			})
			s.opMu.Unlock()
			continue
		}

		if s.startAttempt != nil {
			attempt := s.startAttempt
			s.mu.Unlock()
			select {
			case <-attempt.done:
			case <-ctx.Done():
				return "", "", nil, ctx.Err()
			}
			s.mu.RLock()
			ready := s.state == "ready" && s.endpoint != ""
			stopped := s.stopping || s.stopBlockers > 0
			s.mu.RUnlock()
			if stopped {
				return "", "", nil, ErrSidecarStopped
			}
			if !ready && attempt.err != nil {
				return "", "", nil, attempt.err
			}
			continue
		}

		adHoc := IsAdHocStart(ctx)
		if !adHoc && s.allowLiveStart != nil {
			allowFn := s.allowLiveStart
			s.mu.Unlock()
			if err := allowFn(); err != nil {
				return "", "", nil, err
			}
			s.mu.Lock()
			if s.stopping || s.stopBlockers > 0 {
				s.mu.Unlock()
				return "", "", nil, ErrSidecarStopped
			}
			if (s.state == "ready" && s.endpoint != "") || s.startAttempt != nil {
				s.mu.Unlock()
				continue
			}
		}

		// Transition stopped/error -> starting atomically under s.mu; a single background goroutine owns boot.
		startCtx, startCancel := context.WithCancel(s.baseCtx)
		attempt := &startupAttempt{
			gen:    s.stopGen,
			adHoc:  adHoc,
			done:   make(chan struct{}),
			cancel: startCancel,
		}
		s.state = "starting"
		s.lastErr = ""
		s.startAttempt = attempt
		s.cancelIdleTimerLocked()
		s.wg.Add(1)
		s.mu.Unlock()
		s.notifyStateChange()

		go s.runStartup(startCtx, attempt)

		select {
		case <-attempt.done:
		case <-ctx.Done():
			// Caller gave up waiting: leave the shared sidecar startup running so subsequent calls reuse it.
			return "", "", nil, ctx.Err()
		}

		s.mu.RLock()
		ready := s.state == "ready" && s.endpoint != ""
		stopped := s.stopping || s.stopBlockers > 0
		s.mu.RUnlock()
		if stopped {
			return "", "", nil, ErrSidecarStopped
		}
		if !ready && attempt.err != nil {
			return "", "", nil, attempt.err
		}
	}
}

func (s *SidecarSupervisor) runStartup(startCtx context.Context, attempt *startupAttempt) {
	defer s.wg.Done()
	defer close(attempt.done)
	defer attempt.cancel()

	isAbortedLocked := func() bool {
		return s.stopping || s.stopGen != attempt.gen || startCtx.Err() != nil
	}

	finishAttempt := func(err error, recordErrState bool) {
		s.mu.Lock()
		attempt.err = err
		if s.startAttempt == attempt {
			s.startAttempt = nil
		}
		changed := false
		if recordErrState && !isAbortedLocked() {
			s.state = "error"
			s.lastErr = FriendlyError(err)
			changed = true
		} else if s.state == "starting" && s.procDone == nil {
			s.state = "stopped"
			changed = true
		}
		s.mu.Unlock()
		if changed {
			s.notifyStateChange()
		}
	}

	s.opMu.Lock()
	defer s.opMu.Unlock()

	s.mu.RLock()
	aborted := isAbortedLocked()
	allowFn := s.allowLiveStart
	s.mu.RUnlock()
	if aborted {
		finishAttempt(ErrSidecarStopped, false)
		return
	}
	// Re-check live startup permission under opMu (serialized with Stop) to eliminate TOCTOU resurrection.
	if !attempt.adHoc && allowFn != nil {
		if err := allowFn(); err != nil {
			finishAttempt(err, false)
			return
		}
	}
	// Terminate any residual process without downgrading s.state from "starting" to "stopped"
	// so concurrent callers continue coalescing on this startupAttempt.
	s.stopResidualProcessLocked()
	s.mu.Lock()
	if isAbortedLocked() {
		s.mu.Unlock()
		finishAttempt(ErrSidecarStopped, false)
		return
	}
	s.state = "starting"
	s.mu.Unlock()

	port, err := reserveLoopbackPort()
	if err != nil {
		finishAttempt(fmt.Errorf("分配语音推理本地端口失败: %w", err), true)
		return
	}
	token := randomHexToken()
	endpoint := fmt.Sprintf("http://127.0.0.1:%d", port)
	procCtx, procCancel := context.WithCancel(s.baseCtx)
	cmd, buildErr := s.commandFactory(procCtx, "127.0.0.1", port, token)
	if buildErr != nil {
		procCancel()
		finishAttempt(buildErr, true)
		return
	}

	stderrTail := redact.NewTailBuffer(maxStderrTailBytes)
	var stdoutLog, stderrLog *bestEffortLineWriter
	if s.logWriter != nil {
		stdoutLog = newBestEffortLineWriter(s.logWriter)
		stderrLog = newBestEffortLineWriter(s.logWriter)
		cmd.Stdout = stdoutLog
		cmd.Stderr = io.MultiWriter(stderrTail, stderrLog)
	} else {
		cmd.Stdout = io.Discard
		cmd.Stderr = stderrTail
	}

	if startErr := cmd.Start(); startErr != nil {
		procCancel()
		wrapped := fmt.Errorf("start voice sidecar: %w", startErr)
		finishAttempt(wrapped, true)
		return
	}

	done := make(chan struct{})
	exitErrCh := make(chan error, 1)
	var procGroup *procgroup.ProcessGroup
	if cmd.Process != nil && cmd.Process.Pid > 0 {
		procGroup = procgroup.AttachProcessTree(cmd.Process.Pid)
	}

	s.mu.Lock()
	s.procID++
	prevProcID := s.procID - 1
	s.state = "starting"
	s.endpoint = endpoint
	s.token = token
	s.lastErr = ""
	s.procKill = procCancel
	s.procDone = done
	s.procGroup = procGroup
	if cmd.Process != nil {
		s.osPID = cmd.Process.Pid
	} else {
		s.osPID = 0
	}
	s.wg.Add(1)
	s.mu.Unlock()
	s.warmup.Reset(prevProcID)

	go func() {
		defer s.wg.Done()
		waitErr := cmd.Wait()
		if stdoutLog != nil {
			stdoutLog.Flush()
		}
		if stderrLog != nil {
			stderrLog.Flush()
		}
		exitErrCh <- waitErr

		crashed := false
		var orphanGroup *procgroup.ProcessGroup
		var exitTail string
		var exitedProcID uint64
		s.mu.Lock()
		if s.procDone == done {
			exitedProcID = s.procID
			s.procDone = nil
			s.procKill = nil
			orphanGroup = s.procGroup
			s.procGroup = nil
			s.osPID = 0
			s.cancelIdleTimerLocked()
			if !s.stopping && s.state != "stopped" && s.state != "stopping" {
				s.state = "error"
				crashed = true
				exitTail = summarizeTail(stderrTail.String())
				if exitTail != "" || waitErr != nil {
					s.lastErr = "本地语音服务意外退出，请稍后重试"
				} else {
					s.lastErr = "本地语音服务已退出，请稍后重试"
				}
			}
		}
		s.mu.Unlock()
		if exitedProcID > 0 {
			s.warmup.Reset(exitedProcID)
		}
		if crashed {
			detail := exitTail
			if waitErr != nil {
				detail = strings.TrimSpace(detail + " " + waitErr.Error())
			}
			if detail == "" {
				detail = "exited without error"
			}
			s.logger.Warn("local voice sidecar exited unexpectedly", "role", s.role, "detail", SanitizeText(detail))
		}
		if orphanGroup != nil {
			orphanGroup.TerminateAndWait(context.Background(), processTreeStopTimeout)
		}
		close(done)
		if crashed {
			s.notifyStateChange()
		}
	}()

	s.logger.Info("starting local voice sidecar", "role", s.role, "endpoint", endpoint)
	waitCtx, waitCancel := context.WithTimeout(startCtx, s.startupTimeout)
	defer waitCancel()
	if err := s.waitHealthy(waitCtx, endpoint, done, exitErrCh, stderrTail); err != nil {
		s.stopLocked()
		s.mu.RLock()
		wasAborted := isAbortedLocked()
		s.mu.RUnlock()
		if wasAborted {
			finishAttempt(ErrSidecarStopped, false)
			return
		}
		finishAttempt(err, true)
		return
	}

	s.mu.Lock()
	if isAbortedLocked() {
		s.mu.Unlock()
		s.stopLocked()
		finishAttempt(ErrSidecarStopped, false)
		return
	}
	if s.procDone != done {
		errMsg := s.lastErr
		s.mu.Unlock()
		if errMsg == "" {
			errMsg = "本地语音推理进程在就绪前退出"
		}
		finishAttempt(errors.New(errMsg), true)
		return
	}
	s.state = "ready"
	s.lastErr = ""
	if s.startAttempt == attempt {
		s.startAttempt = nil
	}
	if s.inFlight == 0 {
		s.armIdleTimerLocked()
	}
	s.mu.Unlock()

	s.notifyStateChange()
	s.logger.Info("local voice sidecar ready", "role", s.role, "endpoint", endpoint)
}

func (s *SidecarSupervisor) releaseInFlight() {
	s.mu.Lock()
	if s.inFlight > 0 {
		s.inFlight--
	}
	if s.inFlight == 0 && !s.stopping && s.state == "ready" {
		s.armIdleTimerLocked()
	}
	s.mu.Unlock()
}
