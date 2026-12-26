package localllm

import (
	"context"
	"sync"
	"time"

	"muxiaokui-companion/internal/procgroup"
	"muxiaokui-companion/internal/protocol"
)

type stopTransition struct {
	prevState   string
	hasProc     bool
	stoppingPID int
	kill        context.CancelFunc
	done        chan struct{}
	procGroup   *procgroup.ProcessGroup
}

// lifecycleState encapsulates the managed llama-server process state and status snapshot
// behind its own leaf RWMutex. External callbacks and blocking teardown strictly run outside mu.
type lifecycleState struct {
	mu           sync.RWMutex
	onState      func(protocol.LocalLLMStatusView)
	state        string // stopped | starting | stopping | ready | error
	phase        string // stopped | loading | warming | ready | stopping | error
	startedAtMs  int64
	lastErr      string
	active       *ActiveInstance
	requestedCtx int
	procKill     context.CancelFunc
	procDone     chan struct{}
	procGroup    *procgroup.ProcessGroup
	osPID        int
	stopping     bool
	backend      string
	instanceGen  uint64
}

func newLifecycleState(backend string, onState func(protocol.LocalLLMStatusView)) *lifecycleState {
	return &lifecycleState{
		onState: onState,
		state:   "stopped",
		phase:   "stopped",
		backend: backend,
	}
}

func (l *lifecycleState) SetOnState(fn func(protocol.LocalLLMStatusView)) {
	l.mu.Lock()
	l.onState = fn
	l.mu.Unlock()
}

func (l *lifecycleState) snapshotLocked() protocol.LocalLLMStatusView {
	out := protocol.LocalLLMStatusView{
		State:       l.state,
		Phase:       l.phase,
		Backend:     l.backend,
		StartedAtMs: l.startedAtMs,
		Error:       l.lastErr,
	}
	if l.active != nil {
		out.ModelID = l.active.ModelID
		out.Endpoint = l.active.BaseURL
		out.ContextWindow = l.active.ContextWindow
		out.RequestedContextWindow = l.requestedCtx
	}
	return out
}

func (l *lifecycleState) Status() protocol.LocalLLMStatusView {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.snapshotLocked()
}

func (l *lifecycleState) ProcessSnapshot() (int, string) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.osPID, l.state
}

func (l *lifecycleState) ReadyInstance() (*ActiveInstance, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if l.active == nil || l.state != "ready" {
		return nil, false
	}
	cp := *l.active
	return &cp, true
}

func (l *lifecycleState) EnsureCheck() (stopping bool, active ActiveInstance, hasActive bool, state string, requestedCtx int, gen uint64) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if l.active != nil {
		active = *l.active
		hasActive = true
	}
	return l.stopping, active, hasActive, l.state, l.requestedCtx, l.instanceGen
}

func (l *lifecycleState) UpdateRequestedCtx(gen uint64, reqCtx int) {
	l.mu.Lock()
	if l.active != nil && l.instanceGen == gen {
		l.requestedCtx = reqCtx
	}
	l.mu.Unlock()
}

func (l *lifecycleState) UpdateEffectiveCtx(gen uint64, effectiveCtx int) {
	l.mu.Lock()
	if l.active != nil && l.instanceGen == gen {
		l.active.ContextWindow = effectiveCtx
	}
	l.mu.Unlock()
}

func (l *lifecycleState) ReadyModelGen(modelID string) (uint64, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if l.stopping || l.state != "ready" || l.active == nil || l.active.ModelID != modelID {
		return 0, false
	}
	return l.instanceGen, true
}

func (l *lifecycleState) MatchesModel(modelID string) bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.active != nil && l.active.ModelID == modelID
}

func (l *lifecycleState) MatchesActiveModelGen(modelID string, gen uint64) bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return !l.stopping && l.state == "ready" && l.active != nil && l.active.ModelID == modelID && l.instanceGen == gen
}

func (l *lifecycleState) IsStopping() bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.stopping
}

// TryAddWGForActiveModel atomically verifies the supervisor is not shutting down and still
// runs the exact ready model generation before calling wg.Add(1), preventing Add/Wait races with Shutdown.
func (l *lifecycleState) TryAddWGForActiveModel(wg *sync.WaitGroup, modelID string, gen uint64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stopping || l.state != "ready" || l.active == nil || l.active.ModelID != modelID || l.instanceGen != gen {
		return false
	}
	if wg != nil {
		wg.Add(1)
	}
	return true
}

// BeginStart registers a newly started child process and increments wg under mu.
// Returns (0, false) without mutating state or wg if Shutdown has already begun.
func (l *lifecycleState) BeginStart(
	inst *ActiveInstance,
	reqCtx int,
	kill context.CancelFunc,
	done chan struct{},
	pg *procgroup.ProcessGroup,
	pid int,
	wg *sync.WaitGroup,
) (uint64, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stopping {
		return 0, false
	}
	l.instanceGen++
	l.state = "starting"
	l.phase = "loading"
	l.startedAtMs = time.Now().UnixMilli()
	l.lastErr = ""
	if inst != nil {
		cp := *inst
		l.active = &cp
	} else {
		l.active = nil
	}
	l.requestedCtx = reqCtx
	l.procKill = kill
	l.procDone = done
	l.procGroup = pg
	l.osPID = pid
	if wg != nil {
		wg.Add(1)
	}
	return l.instanceGen, true
}

func (l *lifecycleState) MarkWarming(done chan struct{}) (bool, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stopping || l.procDone != done {
		return false, l.lastErr
	}
	l.phase = "warming"
	return true, ""
}

func (l *lifecycleState) MarkReady(done chan struct{}) (ActiveInstance, bool, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stopping || l.procDone != done || l.active == nil {
		return ActiveInstance{}, false, l.lastErr
	}
	l.state = "ready"
	l.phase = "ready"
	l.startedAtMs = 0
	l.lastErr = ""
	return *l.active, true, ""
}

// HandleProcessExit atomically reconciles a child process exit against the current active process,
// returning any unclosed process group for lock-free teardown by the caller.
func (l *lifecycleState) HandleProcessExit(
	done chan struct{},
	crashErrMsg func() string,
) (crashed bool, orphanGroup *procgroup.ProcessGroup, exitPID int, exitErrMsg string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.procDone != done {
		return false, nil, 0, ""
	}
	exitPID = l.osPID
	l.procDone = nil
	l.procKill = nil
	orphanGroup = l.procGroup
	l.procGroup = nil
	l.osPID = 0
	if !l.stopping && l.state != "stopped" && l.state != "stopping" {
		l.state = "error"
		l.phase = "error"
		l.startedAtMs = 0
		crashed = true
		if crashErrMsg != nil {
			l.lastErr = crashErrMsg()
		}
		if l.lastErr == "" {
			l.lastErr = "本地模型进程已退出"
		}
		exitErrMsg = l.lastErr
	}
	return crashed, orphanGroup, exitPID, exitErrMsg
}

func (l *lifecycleState) BeginStop() stopTransition {
	l.mu.Lock()
	defer l.mu.Unlock()
	tr := stopTransition{
		prevState:   l.state,
		kill:        l.procKill,
		done:        l.procDone,
		procGroup:   l.procGroup,
		stoppingPID: l.osPID,
	}
	l.procKill = nil
	l.procDone = nil
	l.procGroup = nil
	l.active = nil
	l.requestedCtx = 0
	tr.hasProc = tr.kill != nil || tr.done != nil || tr.procGroup != nil
	if tr.hasProc {
		l.state = "stopping"
		l.phase = "stopping"
	} else {
		l.osPID = 0
		l.state = "stopped"
		l.phase = "stopped"
	}
	l.startedAtMs = 0
	l.lastErr = ""
	return tr
}

func (l *lifecycleState) FinishStop(stoppingPID int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.procDone == nil && l.osPID == stoppingPID {
		l.osPID = 0
	}
	if l.state == "stopping" && l.procDone == nil {
		l.state = "stopped"
		l.phase = "stopped"
	}
}

func (l *lifecycleState) SetError(msg string) {
	l.mu.Lock()
	l.state = "error"
	l.phase = "error"
	l.startedAtMs = 0
	l.lastErr = msg
	l.mu.Unlock()
}

func (l *lifecycleState) MarkShuttingDown() {
	l.mu.Lock()
	l.stopping = true
	l.mu.Unlock()
}

// NotifyState captures a consistent status snapshot under RLock and invokes onState after unlocking.
func (l *lifecycleState) NotifyState() {
	l.mu.RLock()
	fn := l.onState
	stopping := l.stopping
	if fn == nil || stopping {
		l.mu.RUnlock()
		return
	}
	snap := l.snapshotLocked()
	l.mu.RUnlock()
	fn(snap)
}
