package sensory

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"muxiaokui-companion/internal/pack"
	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/provider/stt"
	"muxiaokui-companion/internal/provider/tts"
	"muxiaokui-companion/internal/provider/voice"
	"muxiaokui-companion/internal/store"
)

const (
	defaultTTSTestSentence  = "你好，今天风很轻，有什么想聊的都可以慢慢说。"
	defaultSTTLanguage      = "zh"
	maxTestAudioInputBytes  = 8 * 1024 * 1024
	maxTestAudioReplyBytes  = 6 * 1024 * 1024
	maxTestTextRunes        = 300
	maxSynthesizeTextRunes  = 1000
	adHocTestIdleReleaseTTL = 60 * time.Second
)

var (
	ErrInvalidSlot          = errors.New("invalid sensory slot")
	ErrInvalidMode          = errors.New("invalid sensory mode")
	ErrInvalidEndpoint      = errors.New("invalid api endpoint")
	ErrSlotDisabled         = errors.New("sensory slot is disabled")
	ErrInvalidInput         = errors.New("invalid sensory test input")
	ErrVoiceFeatureDisabled = errors.New("voice feature is disabled")
	ErrVoiceStopping        = errors.New("voice engine is stopping")
	ErrTTSInterrupted       = voice.ErrTTSInterrupted
)

type LocalModelChecker interface {
	FindReadyModelForSlot(ctx context.Context, slot, preferredModelID string) (string, bool, error)
}

type VoiceRefResolver interface {
	ResolveActiveVoice(ctx context.Context) (pack.VoiceRef, error)
}

// VoiceRefByPackResolver is optionally implemented by character-pack loaders that resolve
// reference voice assets for an explicit pack ID rather than only the active pack.
type VoiceRefByPackResolver interface {
	ResolveVoiceByPackID(ctx context.Context, packID string) (pack.VoiceRef, error)
}

// TurnAnalyzer is the narrow CPU semantic turn-detection boundary implemented by voice.SidecarSupervisor.
type TurnAnalyzer interface {
	AnalyzeTurn(ctx context.Context, payload voice.AnalyzeTurnPayload) (voice.AnalyzeTurnOutcome, error)
}

// VoiceWarmer preloads local voice sidecar models and reference clone prompts in parallel with DSH startup.
type VoiceWarmer interface {
	Warmup(ctx context.Context, payload voice.WarmupPayload) (voice.WarmupOutcome, error)
}

// VoiceWarmupInspector is an optional narrow interface for inspecting local voice sidecar warmup progress.
type VoiceWarmupInspector interface {
	WarmupSnapshot() voice.WarmupSnapshotView
}

// VoiceSidecarStopper is an optional narrow interface for stopping the local voice sidecar when voice features turn off.
type VoiceSidecarStopper interface {
	Stop()
}

// VoiceSidecarIdleController is an optional narrow interface for overriding idle release delay
// after ad-hoc tests or voice-pack synthesis while the matching companion toggle is off.
type VoiceSidecarIdleController interface {
	ArmIdleStop(ttl time.Duration)
	ClearIdleStopOverride()
}

// VoiceTTSInterrupter is an optional narrow interface for cooperatively aborting in-flight GPU TTS synthesis.
type VoiceTTSInterrupter interface {
	InterruptTTS(ctx context.Context) (bool, error)
}

type Service struct {
	configs      *slotConfigStore
	ttsOps       *ttsOpRegistry
	warmup       *warmupStateTracker
	checker      LocalModelChecker
	packs        VoiceRefResolver
	localSTT     stt.Provider
	apiSTT       stt.Provider
	localTTS     tts.Provider
	apiTTS       tts.Provider
	runtimeDir   string
	turnAnalyzer TurnAnalyzer
	voiceWarmer  VoiceWarmer // legacy shared warmer or GPU TTS sidecar
	sttWarmer    VoiceWarmer // isolated CPU STT/Turn sidecar (when split)
	splitVoice   bool
	client       *http.Client
	logger       *slog.Logger

	mu                  sync.Mutex
	lifecyclePhaseFn    func() string
	sttLifecyclePhaseFn func() string
	onStateChange       func()
	onConfigChange      func(slot, mode string)
	featureStateFn      func() protocol.CompanionFeatures
}

func secureProbeClient(base *http.Client) *http.Client {
	return voice.NewSecureExternalClient(base, 5*time.Second)
}

func NewService(st *store.Store, checker LocalModelChecker, client *http.Client, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	probeClient := secureProbeClient(client)
	return &Service{
		configs: newSlotConfigStore(st, logger),
		ttsOps:  newTTSOpRegistry(),
		warmup:  newWarmupStateTracker(),
		checker: checker,
		apiSTT:  stt.NewOpenAIProvider(client),
		apiTTS:  tts.NewOpenAIProvider(client),
		client:  probeClient,
		logger:  logger,
	}
}

// SetVoiceRuntime injects the character-pack voice resolver and local/API STT & TTS providers.
func (s *Service) SetVoiceRuntime(
	packs VoiceRefResolver,
	localSTT stt.Provider,
	apiSTT stt.Provider,
	localTTS tts.Provider,
	apiTTS tts.Provider,
) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.packs = packs
	if localSTT != nil {
		s.localSTT = localSTT
	}
	if apiSTT != nil {
		s.apiSTT = apiSTT
	}
	if localTTS != nil {
		s.localTTS = localTTS
	}
	if apiTTS != nil {
		s.apiTTS = apiTTS
	}
}

// SetTurnRuntime configures the built-in .runtime Smart Turn v3 CPU analyzer without exposing an external model slot.
func (s *Service) SetTurnRuntime(runtimeDir string, analyzer TurnAnalyzer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if trimmed := strings.TrimSpace(runtimeDir); trimmed != "" {
		s.runtimeDir = filepath.Clean(trimmed)
	}
	if analyzer != nil {
		s.turnAnalyzer = analyzer
	}
}

// SetVoiceWarmer attaches a single shared local voice sidecar preheater (legacy/single-sidecar mode).
func (s *Service) SetVoiceWarmer(warmer VoiceWarmer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.voiceWarmer = warmer
	s.sttWarmer = warmer
	s.splitVoice = false
}

// SetSplitVoiceRuntimes attaches physically isolated GPU TTS and CPU STT/Turn sidecar supervisors
// so disabling voice playback terminates the GPU process and releases 100% of VRAM while voice call stays alive.
func (s *Service) SetSplitVoiceRuntimes(ttsRuntime, sttRuntime VoiceWarmer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.voiceWarmer = ttsRuntime
	s.sttWarmer = sttRuntime
	s.splitVoice = true
}

// SetLifecyclePhaseProvider binds a single VoiceLifecycleCoordinator phase provider (legacy/shared mode).
func (s *Service) SetLifecyclePhaseProvider(fn func() string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lifecyclePhaseFn = fn
	s.sttLifecyclePhaseFn = fn
}

// SetSplitLifecyclePhaseProviders binds independent transition phase providers for TTS and STT coordinators.
func (s *Service) SetSplitLifecyclePhaseProviders(ttsPhaseFn, sttPhaseFn func() string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lifecyclePhaseFn = ttsPhaseFn
	s.sttLifecyclePhaseFn = sttPhaseFn
}

// SetOnStateChange registers a non-blocking listener notified when voice warmup/stop/config state changes.
func (s *Service) SetOnStateChange(fn func()) {
	s.mu.Lock()
	s.onStateChange = fn
	s.mu.Unlock()
}

// SetOnConfigChange registers a listener notified after a sensory slot config changes (e.g. local <-> api).
func (s *Service) SetOnConfigChange(fn func(slot, mode string)) {
	s.mu.Lock()
	s.onConfigChange = fn
	s.mu.Unlock()
}

// SetFeatureStateProvider injects a read-only probe of current CompanionFeatures so ad-hoc tests
// and voice-pack synthesis arm a short idle release timer when the matching live toggle is OFF.
func (s *Service) SetFeatureStateProvider(fn func() protocol.CompanionFeatures) {
	s.mu.Lock()
	s.featureStateFn = fn
	s.mu.Unlock()
}

func (s *Service) notifyStateChange() {
	s.mu.Lock()
	fn := s.onStateChange
	s.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (s *Service) armAdHocIdleReleaseIfInactive(slot string) {
	s.mu.Lock()
	featFn := s.featureStateFn
	ttsW := s.voiceWarmer
	sttW := s.sttWarmer
	split := s.splitVoice
	s.mu.Unlock()
	if featFn == nil {
		return
	}
	f := featFn()
	if !split {
		if !f.VoiceSpeakEnabled && !f.VoiceCallEnabled {
			if ctrl, ok := ttsW.(VoiceSidecarIdleController); ok {
				ctrl.ArmIdleStop(adHocTestIdleReleaseTTL)
			}
		}
		return
	}
	switch slot {
	case "tts":
		if !f.VoiceSpeakEnabled {
			if ctrl, ok := ttsW.(VoiceSidecarIdleController); ok {
				ctrl.ArmIdleStop(adHocTestIdleReleaseTTL)
			}
		}
	case "stt":
		if !f.VoiceCallEnabled {
			if ctrl, ok := sttW.(VoiceSidecarIdleController); ok {
				ctrl.ArmIdleStop(adHocTestIdleReleaseTTL)
			}
		}
	}
}

// InterruptTTS cancels all in-flight TTS synthesis requests at the Go service layer and cooperatively
// signals the running Python voice sidecar (`/tts/interrupt`) to release `_tts_lock` and GPU compute.
func (s *Service) InterruptTTS(ctx context.Context) bool {
	cancelled := s.ttsOps.CancelAll()

	s.mu.Lock()
	warmer := s.voiceWarmer
	s.mu.Unlock()

	interrupted := cancelled > 0
	if sidecarInt, ok := warmer.(VoiceTTSInterrupter); ok {
		if sidecarHit, err := sidecarInt.InterruptTTS(ctx); err != nil {
			s.logger.Warn("voice sidecar gpu tts interrupt signal failed", "error", voice.SanitizeText(err.Error()))
		} else if sidecarHit {
			interrupted = true
		}
	}
	return interrupted
}
