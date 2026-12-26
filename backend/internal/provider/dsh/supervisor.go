package dsh

import (
	"context"
	"errors"
	"log/slog"
	"os/exec"
	"sync"
	"time"

	"muxiaokui-companion/internal/procgroup"
	"muxiaokui-companion/internal/protocol"
)

const (
	maxAutoRestarts     = 3
	startupTimeout      = 90 * time.Second
	shutdownWaitDelay   = 4 * time.Second
	defaultRetryBackoff = 2 * time.Second
	maxOutputLineBytes  = 512 * 1024
	maxStderrLineRunes  = 160
	maxStderrTailRunes  = 320
)

// CommandFactory constructs the child DSH command (used by production defaults and subprocess tests).
type CommandFactory func(ctx context.Context, env []string, workDir, nodeBin, entryScript, dshBin string, dshArgs []string) *exec.Cmd

type SupervisorConfig struct {
	RuntimeDir       string
	DSHHome          string
	WorkDir          string
	Runner           CommandRunner
	StartupTimeout   time.Duration
	WaitDelay        time.Duration
	RetryBaseBackoff time.Duration
	CommandFactory   CommandFactory
	// EnableWebUI keeps DSH's browser client enabled (Studio layout) instead of the Headless release profile.
	EnableWebUI bool
	OnReady     func(ctx context.Context, client *Client)
	OnState     func(state, errMsg string)
}

// Supervisor manages the isolated project-local Headless DSH process (`--profile companion`)
// and exposes an authenticated loopback Client to upper layers.
// A monotonic generation counter guards all launches, stop calls, and backoff retries against TOCTOU races.
type Supervisor struct {
	profile          *ProfileManager
	versionRunner    CommandRunner
	logger           *slog.Logger
	startupTimeout   time.Duration
	waitDelay        time.Duration
	retryBaseBackoff time.Duration
	commandFactory   CommandFactory
	notifier         *stateNotifier
	retrySched       *retryScheduler

	baseCtx    context.Context
	baseCancel context.CancelFunc
	wg         sync.WaitGroup
	shutOnce   sync.Once

	opMu         sync.Mutex // serializes StartAsync / Restart / StopProcess / scheduled retries (lock order: opMu -> mu)
	mu           sync.RWMutex
	generation   uint64
	state        string // stopped | starting | ready | stopping | error
	lastErr      string
	nodeVersion  string
	dshVersion   string
	restartCount int
	client       *Client
	procCancel   context.CancelFunc
	procDone     chan struct{}
	procGroup    *procgroup.ProcessGroup
	osPID        int
	stopping     bool
}

// ProcessSnapshot returns the current managed child OS PID (0 if not running) and lifecycle state.
func (s *Supervisor) ProcessSnapshot() (int, string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.osPID, s.state
}

func NewSupervisor(cfg SupervisorConfig, logger *slog.Logger) *Supervisor {
	if logger == nil {
		logger = slog.Default()
	}
	stTimeout := cfg.StartupTimeout
	if stTimeout <= 0 {
		stTimeout = startupTimeout
	}
	wDelay := cfg.WaitDelay
	if wDelay <= 0 {
		wDelay = shutdownWaitDelay
	}
	retryBase := cfg.RetryBaseBackoff
	if retryBase <= 0 {
		retryBase = defaultRetryBackoff
	}
	cmdFactory := cfg.CommandFactory
	if cmdFactory == nil {
		cmdFactory = buildDefaultDSHCommand
	}
	baseCtx, baseCancel := context.WithCancel(context.Background())
	return &Supervisor{
		profile:          NewProfileManager(cfg.RuntimeDir, cfg.DSHHome, cfg.WorkDir, cfg.Runner, cfg.EnableWebUI),
		versionRunner:    cfg.Runner,
		logger:           logger,
		startupTimeout:   stTimeout,
		waitDelay:        wDelay,
		retryBaseBackoff: retryBase,
		commandFactory:   cmdFactory,
		notifier:         newStateNotifier(cfg.OnReady, cfg.OnState),
		retrySched:       newRetryScheduler(),
		baseCtx:          baseCtx,
		baseCancel:       baseCancel,
		state:            "stopped",
	}
}

func (s *Supervisor) Profile() *ProfileManager {
	return s.profile
}

func (s *Supervisor) Client() *Client {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.client == nil || s.client.IsClosed() {
		return nil
	}
	return s.client
}

// SetCallbacks updates lifecycle listeners before startup.
func (s *Supervisor) SetCallbacks(onReady func(ctx context.Context, client *Client), onState func(state, errMsg string)) {
	s.notifier.SetCallbacks(onReady, onState)
}

func finishLaunch(ev stateEvent, startGate chan struct{}) {
	if startGate != nil {
		defer close(startGate)
	}
	ev.Emit()
}

// StartAsync begins supervised execution of the isolated DSH process atomically if not already starting/ready.
func (s *Supervisor) StartAsync() error {
	s.opMu.Lock()
	ev, startGate, err := s.launchForGenerationLocked(0, true)
	s.opMu.Unlock()
	finishLaunch(ev, startGate)
	return err
}

// Restart stops any existing DSH process and starts a fresh instance, resetting restart counters.
func (s *Supervisor) Restart(ctx context.Context) error {
	s.StopProcess()
	if err := s.StartAsync(); err != nil {
		return err
	}
	return s.WaitReady(ctx)
}

// WaitReady blocks until DSH reaches ready, hits error/stopped, or ctx expires.
func (s *Supervisor) WaitReady(ctx context.Context) error {
	ticker := time.NewTicker(30 * time.Millisecond)
	defer ticker.Stop()
	for {
		s.mu.RLock()
		st := s.state
		errMsg := s.lastErr
		s.mu.RUnlock()
		if st == "ready" {
			return nil
		}
		if st == "error" || st == "stopped" {
			if errMsg != "" {
				return errors.New(errMsg)
			}
			if st == "stopped" {
				return errors.New("隔离 DSH 已停止")
			}
			return errors.New("dsh failed to start")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// StopProcess terminates the active DSH child process and cancels any pending backoff restart timers.
func (s *Supervisor) StopProcess() {
	s.opMu.Lock()
	ev := s.stopProcessLocked()
	s.opMu.Unlock()
	ev.Emit()
}

func (s *Supervisor) stopProcessLocked() stateEvent {
	s.mu.Lock()
	baseStopped := s.state == "stopped" && s.procCancel == nil && s.client == nil
	s.generation++
	cancel := s.procCancel
	done := s.procDone
	procGroup := s.procGroup
	stoppingPID := s.osPID
	client := s.client
	s.client = nil
	s.procCancel = nil
	s.procDone = nil
	s.procGroup = nil
	hasProc := cancel != nil || done != nil || procGroup != nil
	if hasProc {
		s.state = "stopping"
		s.notifier.AdvanceSeq()
	} else {
		s.osPID = 0
		s.state = "stopped"
		if !baseStopped {
			s.notifier.AdvanceSeq()
		}
	}
	s.lastErr = ""
	s.nodeVersion = ""
	s.dshVersion = ""
	stopping := s.stopping
	s.mu.Unlock()

	hadRetry := s.retrySched.Cancel()
	wasStopped := baseStopped && !hadRetry

	if client != nil {
		_ = client.Close()
	}
	if procGroup != nil {
		procGroup.TerminateAndWait(context.Background(), 8*time.Second)
	}
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}

	var ev stateEvent
	if hasProc {
		s.mu.Lock()
		if s.procDone == nil && s.osPID == stoppingPID {
			s.osPID = 0
		}
		if s.state == "stopping" && s.procDone == nil {
			s.state = "stopped"
		}
		if !wasStopped && !stopping && !s.stopping {
			ev = s.notifier.Prepare("stopped", "")
		}
		s.mu.Unlock()
	} else if !wasStopped && !stopping {
		s.mu.Lock()
		if !s.stopping {
			ev = s.notifier.Prepare("stopped", "")
		}
		s.mu.Unlock()
	}
	return ev
}

// Shutdown permanently stops DSH and waits for all background supervisor goroutines to exit (idempotent).
func (s *Supervisor) Shutdown() {
	s.shutOnce.Do(func() {
		s.notifier.Suppress()
		s.mu.Lock()
		s.stopping = true
		s.mu.Unlock()

		s.StopProcess()
		s.baseCancel()
		s.wg.Wait()
		s.notifier.WaitIdle()
	})
}

// Status returns a point-in-time health snapshot safe for frontend consumption (never leaks tokens).
func (s *Supervisor) Status(ctx context.Context, activeSessionID string) protocol.DSHStatusResponse {
	s.mu.RLock()
	st := s.state
	errMsg := s.lastErr
	nodeVer := s.nodeVersion
	dshVer := s.dshVersion
	client := s.client
	s.mu.RUnlock()

	plugins, profileReady := s.profile.InspectReady()
	rtDir := s.profile.RuntimeDir()
	hasNode := FindPortableNodeBin(rtDir) != ""
	hasDSH := FindDSHEntryScript(rtDir) != "" || FindDSHBin(rtDir) != ""
	nodeTooOld := st != "ready" && nodeVer != "" && !protocol.MeetsMinNodeVersion(nodeVer)
	resp := protocol.DSHStatusResponse{
		State:           st,
		Error:           errMsg,
		Profile:         protocol.DSHCompanionProfileName,
		ProfileReady:    profileReady,
		RuntimeMissing:  !profileReady || !hasNode || !hasDSH || nodeTooOld,
		NodeVersion:     nodeVer,
		DSHVersion:      dshVer,
		ActiveSessionID: activeSessionID,
		Plugins:         plugins,
	}

	if client != nil && !client.IsClosed() && st == "ready" {
		if catalog, err := client.ModelCatalog(ctx); err == nil && catalog.Default.Provider != "" && catalog.Default.Provider != "deepseek-account" && catalog.Default.Model != "" {
			def := catalog.Default
			resp.DefaultModel = &def
		}
	}
	return resp
}
