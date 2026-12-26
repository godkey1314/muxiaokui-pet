package voice

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"muxiaokui-companion/internal/procgroup"
)

type adHocStartContextKey struct{}

// WithAdHocStart marks a context as an explicit out-of-band test or voice-pack synthesis call
// that may start the local sidecar even when the matching live companion toggle is OFF.
func WithAdHocStart(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, adHocStartContextKey{}, true)
}

// IsAdHocStart reports whether ctx carries the explicit ad-hoc startup marker.
func IsAdHocStart(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(adHocStartContextKey{}).(bool)
	return v
}

const (
	tokenEnvName           = "MUXIAOKUI_VOICE_TOKEN"
	defaultStartupTimeout  = 45 * time.Second
	defaultIdleTimeout     = 30 * time.Minute
	shutdownWaitDelay      = 4 * time.Second
	processTreeStopTimeout = 8 * time.Second
	maxStderrTailBytes     = 8 * 1024
	maxLogLineBufferBytes  = 32 * 1024
	maxSTTResponseBytes    = 2 * 1024 * 1024
	maxTTSResponseBytes    = 32 * 1024 * 1024
	healthProbeInterval    = 200 * time.Millisecond
)

var (
	ErrSidecarNotFound     = errors.New("未找到语音推理脚本 sidecars/voice/server.py")
	ErrSidecarVenvNotReady = errors.New("本地语音环境尚未安装，请到「模型与环境」对应页面安装本地环境后再试")
	ErrSidecarStopped      = errors.New("本地语音推理服务已停止")
	ErrTTSInterrupted      = errors.New("本地语音合成已打断")
)

// CommandFactory builds the sidecar subprocess command; overridable in tests without production backdoors.
type CommandFactory func(ctx context.Context, host string, port int, token string) (*exec.Cmd, error)

type Config struct {
	BaseDir              string
	RuntimeDir           string
	Role                 string // "all" (default) | "cpu" | "tts"
	AllowedRootsProvider func() []string
	HTTPClient           *http.Client
	CommandFactory       CommandFactory
	LogWriter            io.Writer
	StartupTimeout       time.Duration
	IdleTimeout          time.Duration
}

type TranscribePayload struct {
	ModelDir string
	AudioWAV []byte
	Filename string
	Language string
}

type TranscribeOutcome struct {
	Text            string   `json:"text"`
	Language        string   `json:"language"`
	Emotion         string   `json:"emotion"`
	Events          []string `json:"events,omitempty"`
	AudioDurationMS int64    `json:"audioDurationMs"`
	InferenceMS     int64    `json:"inferenceMs"`
	Device          string   `json:"device"`
}

type SynthesizePayload struct {
	ModelDir     string `json:"modelDir"`
	Text         string `json:"text"`
	RefAudioPath string `json:"refAudioPath,omitempty"`
	RefText      string `json:"refText,omitempty"`
	Language     string `json:"language"`
	Speaker      string `json:"speaker,omitempty"`
	ChunkSize    int    `json:"chunkSize,omitempty"`
}

type SynthesizeOutcome struct {
	AudioWAV        []byte
	SampleRate      int
	AudioDurationMS int64
	InferenceMS     int64
	Device          string
}

type SynthesizeStreamOutcome struct {
	Body         io.ReadCloser
	SampleRate   int
	Channels     int
	SampleFormat string
	Device       string
}

type AnalyzeTurnPayload struct {
	ModelPath string
	AudioWAV  []byte
	Filename  string
	Threshold float64
}

type AnalyzeTurnOutcome struct {
	Complete        bool    `json:"complete"`
	Probability     float64 `json:"probability"`
	Threshold       float64 `json:"threshold"`
	AudioDurationMS int64   `json:"audioDurationMs"`
	InferenceMS     int64   `json:"inferenceMs"`
	Device          string  `json:"device"`
}

type WarmupPayload struct {
	TTSModelDir   string `json:"ttsModelDir,omitempty"`
	TTSSpeaker    string `json:"ttsSpeaker,omitempty"`
	RefAudioPath  string `json:"refAudioPath,omitempty"`
	RefText       string `json:"refText,omitempty"`
	STTModelDir   string `json:"sttModelDir,omitempty"`
	STTLanguage   string `json:"sttLanguage,omitempty"`
	TurnModelPath string `json:"turnModelPath,omitempty"`
}

type WarmupOutcome struct {
	OK        bool              `json:"ok"`
	ElapsedMS int64             `json:"elapsedMs"`
	Warmed    map[string]bool   `json:"warmed"`
	Errors    map[string]string `json:"errors,omitempty"`
	TTSDevice string            `json:"ttsDevice,omitempty"`
}

type StatusView struct {
	State    string
	Endpoint string
	Error    string
}

type WarmupSnapshotView struct {
	State     string
	Error     string
	Warmed    map[string]bool
	TTSDevice string
}

type startupAttempt struct {
	gen    uint64
	adHoc  bool
	done   chan struct{}
	cancel context.CancelFunc
	err    error
}

// SidecarSupervisor manages a single project-isolated Python 3.12 voice inference sidecar on loopback.
type SidecarSupervisor struct {
	baseDir              string
	runtimeDir           string
	role                 string
	allowedRootsProvider func() []string
	apiClient            *sidecarHTTPClient
	ttsCancels           *ttsCancelRegistry
	warmup               *warmupCache
	logger               *slog.Logger
	commandFactory       CommandFactory
	logWriter            io.Writer
	startupTimeout       time.Duration
	idleTimeout          time.Duration

	baseCtx    context.Context
	baseCancel context.CancelFunc
	wg         sync.WaitGroup
	shutOnce   sync.Once
	opMu       sync.Mutex // serializes EnsureRunning / Stop

	mu              sync.RWMutex
	stopping        bool
	stopGen         uint64
	stopBlockers    int
	state           string // stopped | starting | stopping | ready | error
	endpoint        string
	token           string
	lastErr         string
	procKill        context.CancelFunc
	procDone        chan struct{}
	procGroup       *procgroup.ProcessGroup
	osPID           int
	procID          uint64
	startAttempt    *startupAttempt
	inFlight        int
	idleTimer       *time.Timer
	idleSeq         uint64
	idleOverrideTTL time.Duration
	onStateChange   func()
	allowLiveStart  func() error
}

func NewSidecarSupervisor(cfg Config, logger *slog.Logger) *SidecarSupervisor {
	if logger == nil {
		logger = slog.Default()
	}
	baseDir := strings.TrimSpace(cfg.BaseDir)
	if baseDir == "" {
		baseDir = "."
	}
	if abs, err := filepath.Abs(filepath.Clean(baseDir)); err == nil {
		baseDir = abs
	}
	rtDir := strings.TrimSpace(cfg.RuntimeDir)
	if rtDir == "" {
		rtDir = filepath.Join(baseDir, ".runtime")
	}
	if abs, err := filepath.Abs(filepath.Clean(rtDir)); err == nil {
		rtDir = abs
	}
	startupTimeout := cfg.StartupTimeout
	if startupTimeout <= 0 {
		startupTimeout = defaultStartupTimeout
	}
	idleTimeout := cfg.IdleTimeout
	if idleTimeout <= 0 {
		idleTimeout = defaultIdleTimeout
	}

	role := strings.ToLower(strings.TrimSpace(cfg.Role))
	if role != "cpu" && role != "tts" {
		role = "all"
	}

	baseCtx, baseCancel := context.WithCancel(context.Background())
	s := &SidecarSupervisor{
		baseDir:              baseDir,
		runtimeDir:           rtDir,
		role:                 role,
		allowedRootsProvider: cfg.AllowedRootsProvider,
		apiClient:            newSidecarHTTPClient(cfg.HTTPClient),
		ttsCancels:           newTTSCancelRegistry(),
		warmup:               newWarmupCache(),
		logger:               logger,
		logWriter:            cfg.LogWriter,
		startupTimeout:       startupTimeout,
		idleTimeout:          idleTimeout,
		baseCtx:              baseCtx,
		baseCancel:           baseCancel,
		state:                "stopped",
	}
	if cfg.CommandFactory != nil {
		s.commandFactory = cfg.CommandFactory
	} else {
		s.commandFactory = s.buildDefaultCommand
	}
	return s
}

// SetOnStateChange registers a non-blocking lifecycle callback invoked strictly outside s.mu
// whenever this sidecar transitions across starting/ready/stopping/stopped/error.
func (s *SidecarSupervisor) SetOnStateChange(fn func()) {
	s.mu.Lock()
	s.onStateChange = fn
	s.mu.Unlock()
}

func (s *SidecarSupervisor) notifyStateChange() {
	s.mu.RLock()
	fn := s.onStateChange
	stopping := s.stopping
	s.mu.RUnlock()
	if fn != nil && !stopping {
		fn()
	}
}

// SetAllowLiveStart registers a guard invoked strictly outside s.mu (and serialized under opMu
// with Stop) before auto-starting a stopped sidecar for non-ad-hoc requests, closing TOCTOU
// resurrection windows when a user disables the voice feature while a request is in flight.
func (s *SidecarSupervisor) SetAllowLiveStart(fn func() error) {
	s.mu.Lock()
	s.allowLiveStart = fn
	s.mu.Unlock()
}

// ArmIdleStop overrides the next idle release delay (e.g. 60s after an ad-hoc Studio/panel test
// while the user's voice feature toggle is OFF) so VRAM is reclaimed promptly instead of waiting 30m.
// Recording during "starting" ensures ad-hoc requests cancelled mid-boot still release VRAM in 60s.
func (s *SidecarSupervisor) ArmIdleStop(ttl time.Duration) {
	if ttl <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping || (s.state != "ready" && s.state != "starting") {
		return
	}
	s.idleOverrideTTL = ttl
	if s.state == "ready" && s.inFlight == 0 {
		s.armIdleTimerLocked()
	}
}

// ClearIdleStopOverride restores the normal keep-alive idle timeout once a voice feature is actively enabled.
func (s *SidecarSupervisor) ClearIdleStopOverride() {
	s.mu.Lock()
	defer s.mu.Unlock()
	hadOverride := s.idleOverrideTTL > 0
	s.idleOverrideTTL = 0
	if hadOverride && !s.stopping && s.state == "ready" && s.inFlight == 0 {
		s.armIdleTimerLocked()
	}
}

func (s *SidecarSupervisor) Status() StatusView {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st := s.state
	if s.stopBlockers > 0 && st != "stopped" {
		st = "stopping"
	}
	return StatusView{
		State:    st,
		Endpoint: s.endpoint,
		Error:    s.lastErr,
	}
}

// ProcessSnapshot returns the current managed sidecar OS PID (0 if not running) and lifecycle state.
func (s *SidecarSupervisor) ProcessSnapshot() (int, string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st := s.state
	if s.stopBlockers > 0 && st != "stopped" {
		st = "stopping"
	}
	return s.osPID, st
}

// WarmupSnapshot returns a race-free point-in-time snapshot of sidecar lifecycle and current-process warmup state.
func (s *SidecarSupervisor) WarmupSnapshot() WarmupSnapshotView {
	s.mu.RLock()
	st := s.state
	if s.stopBlockers > 0 && st != "stopped" {
		st = "stopping"
	}
	lastErr := s.lastErr
	procID := s.procID
	s.mu.RUnlock()

	view := WarmupSnapshotView{
		State: st,
		Error: SanitizeText(lastErr),
	}
	if st == "ready" && procID != 0 {
		if warmed, ttsDevice, ok := s.warmup.SnapshotForProc(procID); ok {
			view.Warmed = warmed
			view.TTSDevice = ttsDevice
		}
	}
	return view
}
