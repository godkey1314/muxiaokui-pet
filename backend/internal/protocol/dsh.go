package protocol

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

const (
	// MinPortableNodeMajor / Minor / Patch match @deepseek-ai/dsh@0.3.0-rc.3 engines.node (>= 24.22.3).
	MinPortableNodeMajor = 24
	MinPortableNodeMinor = 22
	MinPortableNodePatch = 3
	MinPortableNodeText  = "v24.22.3"

	DSHCompanionProfileName = "companion"
	DSHCompanionPresetName  = "companion"
	DSHDefaultPersonaName   = "沐小葵"
	DSHLocalProviderID      = "local-llm"
	DSHLocalAPIKeyEnv       = "LOCAL_LLM_API_KEY"
)

// DSHPluginSpec locks the exact community plugins pre-installed into the companion profile
// with zero compatibility.json version exemptions.
type DSHPluginSpec struct {
	ID          string `json:"id"`
	Package     string `json:"package"`
	Version     string `json:"version"`
	Role        string `json:"role"`
	Description string `json:"description"`
	Standby     bool   `json:"standby,omitempty"`
}

func DefaultDSHPlugins() []DSHPluginSpec {
	return []DSHPluginSpec{
		{
			ID:          "fish-memory",
			Package:     "dsh-fish-memory",
			Version:     "1.6.9",
			Role:        "跨会话记忆",
			Description: "带时间衰减与强化的情景记忆库，同工作区跨会话自动共享记忆",
		},
		{
			ID:          "soul-md",
			Package:     "dsh-soul-md",
			Version:     "0.17.0",
			Role:        "角色人设卡",
			Description: "静态角色人设与对话规范（托管于 DSH 原生设置）",
		},
	}
}

// ParseSemver parses leading "vX.Y.Z" or "X.Y.Z" from CLI output such as "v24.24.0".
func ParseSemver(raw string) (major, minor, patch int, ok bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, 0, 0, false
	}
	// Take first whitespace-separated token in case output has trailing annotations.
	if fields := strings.Fields(trimmed); len(fields) > 0 {
		trimmed = fields[0]
	}
	trimmed = strings.TrimPrefix(strings.TrimPrefix(trimmed, "v"), "V")
	if idx := strings.IndexAny(trimmed, "-+"); idx >= 0 {
		trimmed = trimmed[:idx]
	}
	parts := strings.Split(trimmed, ".")
	if len(parts) < 3 {
		return 0, 0, 0, false
	}
	maj, err1 := strconv.Atoi(parts[0])
	min, err2 := strconv.Atoi(parts[1])
	pat, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil || maj < 0 || min < 0 || pat < 0 {
		return 0, 0, 0, false
	}
	return maj, min, pat, true
}

// MeetsMinNodeVersion checks whether a Node version string satisfies >= 24.22.3.
func MeetsMinNodeVersion(raw string) bool {
	maj, min, pat, ok := ParseSemver(raw)
	if !ok {
		return false
	}
	if maj != MinPortableNodeMajor {
		return maj > MinPortableNodeMajor
	}
	if min != MinPortableNodeMinor {
		return min > MinPortableNodeMinor
	}
	return pat >= MinPortableNodePatch
}

// FormatNodeVersionHint returns a clear human-readable reason when portable Node is below the DSH floor.
func FormatNodeVersionHint(found string) string {
	v := strings.TrimSpace(found)
	if v == "" {
		v = "未知版本"
	}
	return fmt.Sprintf("便携 Node.js 版本过旧（当前 %s，DSH 要求 >= %s），请执行一键补齐无损升级", v, MinPortableNodeText)
}

type DSHPluginStatusView struct {
	ID          string `json:"id"`
	Package     string `json:"package"`
	Version     string `json:"version"`
	Role        string `json:"role"`
	Description string `json:"description"`
	Installed   bool   `json:"installed"`
	Standby     bool   `json:"standby,omitempty"`
}

type DSHModelSelection struct {
	Provider        string `json:"provider"`
	Model           string `json:"model"`
	ReasoningEffort string `json:"reasoningEffort,omitempty"`
}

type LocalLLMStatusView struct {
	State                  string         `json:"state"`           // stopped | starting | stopping | ready | error
	Phase                  string         `json:"phase,omitempty"` // loading | warming | ready | stopping | stopped | error
	ModelID                string         `json:"modelId,omitempty"`
	Endpoint               string         `json:"endpoint,omitempty"`
	ContextWindow          int            `json:"contextWindow,omitempty"`
	RequestedContextWindow int            `json:"requestedContextWindow,omitempty"`
	ContextWindowPrefs     map[string]int `json:"contextWindowPrefs,omitempty"`
	Backend                string         `json:"backend,omitempty"`
	StartedAtMs            int64          `json:"startedAtMs,omitempty"`
	Error                  string         `json:"error,omitempty"`
}

type CancelLocalLLMResponse struct {
	Cancelled bool `json:"cancelled"`
}

type BenchmarkTier string

const (
	BenchmarkTierOptimal    BenchmarkTier = "optimal"
	BenchmarkTierUsable     BenchmarkTier = "usable"
	BenchmarkTierUnsuitable BenchmarkTier = "unsuitable"
	BenchmarkTierError      BenchmarkTier = "error"
)

type BrainBenchmarkResult struct {
	Mode         string        `json:"mode"` // local | api
	Provider     string        `json:"provider"`
	Model        string        `json:"model"`
	OK           bool          `json:"ok"`
	Rating       BenchmarkTier `json:"rating"`
	RatingLabel  string        `json:"ratingLabel"`
	Summary      string        `json:"summary"`
	TTFTMS       int64         `json:"ttftMs"`
	TotalMS      int64         `json:"totalMs"`
	TokensPerSec float64       `json:"tokensPerSec"`
	OutputTokens int           `json:"outputTokens"`
	ReplyPreview string        `json:"replyPreview,omitempty"`
	TestedAt     string        `json:"testedAt"`
	Error        string        `json:"error,omitempty"`
}

type BrainBenchmarksResponse struct {
	Items []BrainBenchmarkResult `json:"items"`
}

type ActivateLocalLLMRequest struct {
	ModelID       string `json:"modelId"`
	ContextWindow int    `json:"contextWindow,omitempty"`
}

type TestBrainRequest struct {
	Mode     string `json:"mode,omitempty"` // local | api (empty infers from provider/default)
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
}

type DSHStatusResponse struct {
	State           string                `json:"state"` // stopped | starting | ready | error
	Error           string                `json:"error,omitempty"`
	Profile         string                `json:"profile"`
	ProfileReady    bool                  `json:"profileReady"`
	RuntimeMissing  bool                  `json:"runtimeMissing,omitempty"`
	NodeVersion     string                `json:"nodeVersion,omitempty"`
	DSHVersion      string                `json:"dshVersion,omitempty"`
	ActiveSessionID string                `json:"activeSessionId,omitempty"`
	DefaultModel    *DSHModelSelection    `json:"defaultModel,omitempty"`
	LocalLLM        *LocalLLMStatusView   `json:"localLlm,omitempty"`
	Plugins         []DSHPluginStatusView `json:"plugins"`
}

// DSHReasoningEffort 是 DSH models/catalog 为模型声明的一档可选推理等级（只读元数据）。
type DSHReasoningEffort struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// DSHModelReasoning 是 DSH models/catalog 随模型返回的推理等级元数据（只读）。
type DSHModelReasoning struct {
	Efforts       []DSHReasoningEffort `json:"efforts"`
	DefaultEffort string               `json:"defaultEffort,omitempty"`
}

// DSHModelEntry 同时承担 DSH 模型配置条目与只读目录元数据：ReasoningEfforts 是配置原样 JSON
// （false | {level: wire|null}；请求中 null 表示删除该配置恢复继承），Reasoning 来自 models/catalog 不可写。
type DSHModelEntry struct {
	ID               string             `json:"id"`
	Name             string             `json:"name"`
	Description      string             `json:"description,omitempty"`
	ContextWindow    int                `json:"contextWindow,omitempty"`
	MaxTokens        int                `json:"maxTokens,omitempty"`
	Input            []string           `json:"input,omitempty"`
	ReasoningEfforts json.RawMessage    `json:"reasoningEfforts,omitempty"`
	Reasoning        *DSHModelReasoning `json:"reasoning,omitempty"`
}

type DSHProviderView struct {
	ID            string          `json:"id"`
	DisplayName   string          `json:"displayName"`
	SettingsNs    string          `json:"settingsNs"`
	SettingsPath  []string        `json:"settingsPath"`
	Custom        bool            `json:"custom"`
	Configured    bool            `json:"configured"`
	HasAPIKey     bool            `json:"hasApiKey"`
	APIKeyEnv     string          `json:"apiKeyEnv,omitempty"`
	API           string          `json:"api,omitempty"`
	BaseURL       string          `json:"baseUrl,omitempty"`
	DefaultBase   string          `json:"defaultBaseUrl,omitempty"`
	Models        []DSHModelEntry `json:"models"`
	Routable      bool            `json:"routable"`
	Error         string          `json:"error,omitempty"`
}

type DSHModelGroupView struct {
	ID     string          `json:"id"`
	Name   string          `json:"name"`
	Models []DSHModelEntry `json:"models"`
}

type DSHProvidersResponse struct {
	Ready        bool                `json:"ready"`
	DefaultModel *DSHModelSelection  `json:"defaultModel,omitempty"`
	Providers    []DSHProviderView   `json:"providers"`
	ModelGroups  []DSHModelGroupView `json:"modelGroups"`
}

type UpdateDSHProviderRequest struct {
	SettingsNs   string          `json:"settingsNs,omitempty"`
	DisplayName  string          `json:"displayName,omitempty"`
	API          string          `json:"api,omitempty"`
	BaseURL      string          `json:"baseUrl,omitempty"`
	APIKeyEnv    string          `json:"apiKeyEnv,omitempty"`
	APIKey       string          `json:"apiKey,omitempty"`
	ClearAPIKey  bool            `json:"clearApiKey,omitempty"`
	Models       []DSHModelEntry `json:"models,omitempty"`
	ClearModels  bool            `json:"clearModels,omitempty"`
	Remove       bool            `json:"remove,omitempty"`
}

type DiscoverDSHModelsRequest struct {
	SettingsNs string `json:"settingsNs,omitempty"`
	Provider   string `json:"provider,omitempty"`
	BaseURL    string `json:"baseUrl,omitempty"`
	API        string `json:"api,omitempty"`
	APIKey     string `json:"apiKey,omitempty"`
}

type DiscoverDSHModelsResponse struct {
	Models []DSHModelEntry `json:"models"`
}

type SetDSHDefaultModelRequest struct {
	Provider        string `json:"provider"`
	Model           string `json:"model"`
	ReasoningEffort string `json:"reasoningEffort,omitempty"`
}

// DSHWebSessionResponse tells the Studio console which loopback URL serves the DSH web app. The matching
// login cookie travels as an HttpOnly Set-Cookie on the same response; no token is ever returned in the body.
type DSHWebSessionResponse struct {
	URL string `json:"url"`
}

type ChatMessage struct {
	ID          string `json:"id"`
	Role        string `json:"role"` // user | assistant
	Content     string `json:"content"`
	Source      string `json:"source,omitempty"` // reply | proactive | user
	TimestampMs int64  `json:"timestampMs"`
	Interrupted bool   `json:"interrupted,omitempty"`
}

type ChatHistoryResponse struct {
	SessionID string        `json:"sessionId"`
	EventSeq  int64         `json:"eventSeq"`
	Messages  []ChatMessage `json:"messages"`
}

type ChatSendRequest struct {
	Text    string   `json:"text"`
	Emotion string   `json:"emotion,omitempty"`
	Events  []string `json:"events,omitempty"`
}

type ChatSendResponse struct {
	Accepted  bool   `json:"accepted"`
	RequestID string `json:"requestId"`
	SessionID string `json:"sessionId"`
	EventSeq  int64  `json:"eventSeq"`
}

type ChatCancelRequest struct {
	SpokenText  string `json:"spokenText,omitempty"`
	FullText    string `json:"fullText,omitempty"`
	SpokenChars int    `json:"spokenChars,omitempty"`
	TotalChars  int    `json:"totalChars,omitempty"`
	PlayedMS    int64  `json:"playedMs,omitempty"`
}

type ChatCancelResponse struct {
	Accepted    bool   `json:"accepted"`
	SessionID   string `json:"sessionId"`
	Truncated   bool   `json:"truncated,omitempty"`
	SpokenText  string `json:"spokenText,omitempty"`
	SpokenChars int    `json:"spokenChars,omitempty"`
}

type ChatNewSessionResponse struct {
	SessionID string `json:"sessionId"`
	EventSeq  int64  `json:"eventSeq"`
}

// ChatWSClientFrame carries strictly control-plane frames over /ws/chat (read/write separation:
// message sends and cancellations go over HTTP POST /api/chat/send and /api/chat/cancel).
type ChatWSClientFrame struct {
	Type         string `json:"type"` // session_init | heartbeat | page_visibility
	SessionID    string `json:"sessionId,omitempty"`
	LastEventSeq int64  `json:"lastEventSeq,omitempty"`
	SkipReplay   bool   `json:"skipReplay,omitempty"`
	Visible      *bool  `json:"visible,omitempty"`
}

// ChatWSServerFrame is pushed from Go backend over /ws/chat with monotonic per-session Seq for replay & dedupe.
type ChatWSServerFrame struct {
	Type         string             `json:"type"` // session_ready | heartbeat_ack | status | delta | message | done | cancelled | error
	Seq          int64              `json:"seq,omitempty"`
	LastEventSeq int64              `json:"lastEventSeq,omitempty"`
	SessionID    string             `json:"sessionId,omitempty"`
	RequestID    string             `json:"requestId,omitempty"`
	AttemptID    string             `json:"attemptId,omitempty"`
	Delta        string             `json:"delta,omitempty"`
	Message      *ChatMessage       `json:"message,omitempty"`
	Status       *DSHStatusResponse `json:"status,omitempty"`
	Code         string             `json:"code,omitempty"`
	Error        string             `json:"error,omitempty"`
}

const (
	SessionRolloverDaily    = "daily"
	SessionRolloverOnLaunch = "on_launch"
	SessionRolloverManual   = "manual"
)

// CompanionFeatures stores opt-in progressive-enhancement toggles persisted in app_settings.
// All switches default to false so the desktop pet launches cleanly with zero heavy background engines.
type CompanionFeatures struct {
	AIChatEnabled       bool   `json:"aiChatEnabled"`
	VoiceSpeakEnabled   bool   `json:"voiceSpeakEnabled"`
	VoiceCallEnabled    bool   `json:"voiceCallEnabled"`
	SessionRolloverMode string `json:"sessionRolloverMode,omitempty"`
}

// UpdateCompanionFeaturesRequest applies partial updates using pointer booleans to distinguish omitted fields from false.
type UpdateCompanionFeaturesRequest struct {
	AIChatEnabled       *bool   `json:"aiChatEnabled,omitempty"`
	VoiceSpeakEnabled   *bool   `json:"voiceSpeakEnabled,omitempty"`
	VoiceCallEnabled    *bool   `json:"voiceCallEnabled,omitempty"`
	SessionRolloverMode *string `json:"sessionRolloverMode,omitempty"`
}

// VoiceEngineStatusView reports lifecycle state for one isolated voice engine (GPU TTS or CPU STT/Turn).
type VoiceEngineStatusView struct {
	State     string          `json:"state"` // "stopped" | "starting" | "warming" | "ready" | "stopping" | "error"
	Warmed    map[string]bool `json:"warmed,omitempty"`
	Device    string          `json:"device,omitempty"`
	TurnReady bool            `json:"turnReady,omitempty"`
	Error     string          `json:"error,omitempty"`
}

// VoiceRuntimeStatusResponse reports the live local voice sidecar lifecycle and warmup progress.
// TTS (GPU) and STT (CPU) run as independent isolated processes; top-level fields remain derived
// summaries for backwards compatibility.
type VoiceRuntimeStatusResponse struct {
	State     string                 `json:"state"` // "stopped" | "starting" | "warming" | "ready" | "stopping" | "error"
	Warmed    map[string]bool        `json:"warmed,omitempty"`
	TTSDevice string                 `json:"ttsDevice,omitempty"`
	Error     string                 `json:"error,omitempty"`
	TTS       *VoiceEngineStatusView `json:"tts,omitempty"`
	STT       *VoiceEngineStatusView `json:"stt,omitempty"`
}
