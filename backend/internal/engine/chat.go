package engine

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"muxiaokui-companion/internal/protocol"
)

const (
	settingKeyActiveDSHSessionID   = "active_dsh_session_id"
	settingKeyActiveDSHSessionDate = "active_dsh_session_date"
	settingKeyActiveLocalLLMModel  = "active_local_llm_model_id"
	settingKeyLocalLLMCtxWindows   = "local_llm_context_windows_json"
	settingKeyProbeDSHSessions     = "dsh_probe_session_ids"
	settingKeyBrainBenchmarks      = "brain_benchmarks_json"
	settingKeyCompanionFeatures    = "companion_features_json"
	minLocalLLMContextWindow       = 8192
	maxLocalLLMContextWindow       = 262144
	maxTrackedProbeSessions        = 64
	subscriberChannelCapacity      = 128
	defaultHistoryLimit            = 60
	eventReplayRingCapacity        = 512
	maxSessionReplayBuffers        = 8
	maxPendingUserReqIDs           = 64
	deltaBatchWindow               = 50 * time.Millisecond
	deltaBatchMaxBytes             = 64 * 1024
	cloudProbeTimeout              = 55 * time.Second
	cloudProbePromptText           = "请用两句自然简短的中文回复我（约30字），确认对话连接正常。"
)

// ChatService orchestrates the single primary companion session, bridges DSH streaming & proactive
// events to connected Player/Studio clients with monotonic sequencing, 50ms delta batching, and replay.
// Independent sub-domains (event fan-out, feature flags, offline persona staging, delta batching, and inbox tracking)
// are encapsulated in dedicated domain components with isolated locks.
type ChatService struct {
	host             DSHHost
	store            SessionPointerStore
	localLLM         LocalLLMHost
	localModels      LocalModelFinder
	voiceInterrupter VoiceInterrupter
	logger           *slog.Logger

	baseCtx    context.Context
	baseCancel context.CancelFunc
	wg         sync.WaitGroup
	shutOnce   sync.Once

	sessionInitMu sync.Mutex
	brainOpMu     sync.Mutex // serializes ActivateLocalModel / SetDefaultModel / TestBrain / OnLocalModelDeleted

	features companionFeatureGate
	personas personaStageStore
	events   *chatEventHub

	mu                     sync.Mutex
	shuttingDown           bool
	localLLMReleasing      bool
	localOpSeq             uint64
	localOpModelID         string
	localOpCancel          context.CancelFunc
	localStateNotifyActive bool
	localStateNotifyDirty  bool
	statusBroadcastGen     uint64
	activeSessionID        string
	activeSessionDate      string
	rolledOverOnLaunch     bool
	now                    func() time.Time
	followSessionID        string
	followToken            uint64
	followCancel           context.CancelFunc
	pendingUserReqIDs      []string
	turnState              turnAttributionState
	activeStreamText       map[string]*strings.Builder
	cancelSuppressed       map[string]bool
	turnGen                uint64
	pendingInterrupts      map[string]interruptedTurnSync
	inbox                  inboxQueueTracker
	deltas                 deltaBatcher
}

func NewChatService(host DSHHost, st SessionPointerStore, logger *slog.Logger) *ChatService {
	if logger == nil {
		logger = slog.Default()
	}
	baseCtx, baseCancel := context.WithCancel(context.Background())
	return &ChatService{
		host:              host,
		store:             st,
		logger:            logger,
		baseCtx:           baseCtx,
		baseCancel:        baseCancel,
		personas:          personaStageStore{store: st},
		events:            newChatEventHub(logger),
		now:               time.Now,
		activeStreamText:  make(map[string]*strings.Builder),
		cancelSuppressed:  make(map[string]bool),
		pendingInterrupts: make(map[string]interruptedTurnSync),
		inbox:             newInboxQueueTracker(),
	}
}

// SetLocalLLM attaches the portable llama-server host and model catalog finder before startup.
func (s *ChatService) SetLocalLLM(host LocalLLMHost, finder LocalModelFinder) {
	s.mu.Lock()
	s.localLLM = host
	s.localModels = finder
	s.mu.Unlock()
}

// SetVoiceInterrupter wires the Barge-in voice pipeline so chat cancellation also aborts in-flight TTS.
func (s *ChatService) SetVoiceInterrupter(v VoiceInterrupter) {
	s.mu.Lock()
	s.voiceInterrupter = v
	s.mu.Unlock()
}

// SetClock overrides the wall clock used for daily session rollover and simulated mood timestamps.
func (s *ChatService) SetClock(fn func() time.Time) {
	s.mu.Lock()
	if fn == nil {
		s.now = time.Now
	} else {
		s.now = fn
	}
	s.mu.Unlock()
}

func (s *ChatService) currentTime() time.Time {
	s.mu.Lock()
	fn := s.now
	s.mu.Unlock()
	if fn == nil {
		return time.Now()
	}
	return fn()
}

// EnsureDSHStarted triggers asynchronous startup of the isolated DSH host when lifecycle control is available.
func (s *ChatService) EnsureDSHStarted() error {
	if s.host == nil {
		return ErrDSHNotReady
	}
	ctrl, ok := s.host.(DSHLifecycleController)
	if !ok {
		return ErrDSHNotReady
	}
	return ctrl.StartAsync()
}

func (s *ChatService) Shutdown() {
	s.shutOnce.Do(func() {
		s.mu.Lock()
		s.shuttingDown = true
		localCancel := s.localOpCancel
		s.localOpCancel = nil
		s.deltas.resetAll()
		cancel := s.followCancel
		s.followCancel = nil
		s.followSessionID = ""
		s.mu.Unlock()

		if localCancel != nil {
			localCancel()
		}
		if cancel != nil {
			cancel()
		}
		s.baseCancel()
		s.wg.Wait()

		s.events.closeAll()
	})
}

// OnDSHReady is wired to Supervisor.OnReady so active session recovery and live follow start silently.
func (s *ChatService) OnDSHReady(parentCtx context.Context) {
	s.mu.Lock()
	if s.shuttingDown {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	if parentCtx == nil {
		parentCtx = s.baseCtx
	}
	ctx, cancel := context.WithTimeout(parentCtx, 15*time.Second)
	defer cancel()

	if err := s.FlushPendingPersonas(ctx); err != nil && ctx.Err() == nil {
		s.logger.Warn("flush pending dsh personas on dsh ready failed", "error", err)
	}

	sessionID, err := s.EnsureActiveSession(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.logger.Warn("auto-attach companion session on dsh ready failed", "error", err)
		}
	} else {
		s.logger.Info("companion session attached", "sessionId", sessionID)
	}
	status := s.Status(ctx)
	s.broadcastControl(protocol.ChatWSServerFrame{
		Type:      "status",
		SessionID: status.ActiveSessionID,
		Status:    &status,
	})

	s.autoRestoreLocalLLMAsync(status)
}

// OnDSHStateChange broadcasts supervisor lifecycle changes to live WebSocket listeners.
func (s *ChatService) OnDSHStateChange(state, errMsg string) {
	s.mu.Lock()
	if s.shuttingDown {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	if state != "ready" {
		s.stopFollow()
	}
	ctx, cancel := context.WithTimeout(s.baseCtx, 2*time.Second)
	defer cancel()
	status := s.Status(ctx)
	status.State = state
	if errMsg != "" {
		status.Error = errMsg
	}
	s.broadcastControl(protocol.ChatWSServerFrame{
		Type:      "status",
		SessionID: status.ActiveSessionID,
		Status:    &status,
	})
	s.notifyExternalStateChange()
}

func (s *ChatService) ActiveSessionID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.activeSessionID
}

func (s *ChatService) Status(ctx context.Context) protocol.DSHStatusResponse {
	var st protocol.DSHStatusResponse
	if s.host != nil {
		st = s.host.Status(ctx, s.ActiveSessionID())
	} else {
		st = protocol.DSHStatusResponse{
			State:           "stopped",
			Profile:         protocol.DSHCompanionProfileName,
			ActiveSessionID: s.ActiveSessionID(),
			Plugins:         []protocol.DSHPluginStatusView{},
		}
	}
	s.mu.Lock()
	localHost := s.localLLM
	releasingLocal := s.localLLMReleasing
	s.mu.Unlock()
	if localHost != nil {
		lv := localHost.Status()
		if releasingLocal && lv.State != "stopped" {
			lv.State = "stopping"
			lv.Phase = "stopping"
		}
		if prefs := s.loadLocalContextWindowPrefs(ctx); len(prefs) > 0 {
			lv.ContextWindowPrefs = prefs
		}
		st.LocalLLM = &lv
	}
	return st
}

func (s *ChatService) RestartDSH(ctx context.Context) error {
	s.stopFollow()
	return s.classifyError(ctx, s.host.Restart(ctx))
}
