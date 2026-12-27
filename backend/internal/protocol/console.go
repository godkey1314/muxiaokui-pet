package protocol

const (
	RuntimeIDNode      = "runtime-node"
	RuntimeIDDSH       = "runtime-dsh"
	RuntimeIDUV        = "runtime-uv"
	RuntimeIDPython    = "runtime-python"
	RuntimeIDFFmpeg    = "runtime-ffmpeg"
	RuntimeIDLlama     = "runtime-llama"
	RuntimeIDSmartTurn   = "runtime-smart-turn"
	RuntimeIDVoiceSttEnv = "runtime-voice-stt-env"
	RuntimeIDVoiceTtsEnv = "runtime-voice-tts-env"

	BootstrapScopeAll      = "all"
	BootstrapScopeChat     = "chat"
	BootstrapScopeVoice    = "voice"
	BootstrapScopeVoiceStt = "voice-stt"
	BootstrapScopeVoiceTts = "voice-tts"

	SmartTurnModelRelPath   = "smart-turn/smart-turn-v3.2-cpu.onnx"
	SmartTurnModelSHA256    = "2bb026316b14a660486a75b1733cd3fbab8c2fd0314dc9af7be49f8cca967e4f"
	SmartTurnModelSizeBytes = 8679182

	DefaultLLMModel4BID    = "qwen3.5-4b-q4km"
	DefaultLLMModel9BID    = "qwen3.5-9b-q4km"
	DefaultLLMModelQwen4ID = "qwen4-35b-a3b-q4km"

	DefaultSTTModelID               = "sensevoice-small-int8"
	DefaultTTSModelID               = "qwen3-tts-0.6b-base"
	DefaultTTSModel17BID            = "qwen3-tts-1.7b-base"
	DefaultTTSModel06BCustomVoiceID = "qwen3-tts-0.6b-customvoice"
	DefaultTTSModel17BCustomVoiceID = "qwen3-tts-1.7b-customvoice"
)

type ErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type ErrorResponse struct {
	Error ErrorBody `json:"error"`
}

type GPUInfo struct {
	Name          string  `json:"name"`
	Vendor        string  `json:"vendor"`
	VRAMGB        float64 `json:"vramGb"`
	DriverVersion string  `json:"driverVersion"`
	IsDiscrete    bool    `json:"isDiscrete"`
}

type RuntimeComponent struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Ready       bool   `json:"ready"`
	Corrupted   bool   `json:"corrupted,omitempty"`
	Version     string `json:"version"`
	Path        string `json:"path"`
	Isolated    bool   `json:"isolated"`
	RequiredFor string `json:"requiredFor"`
	SizeHintMB  int64  `json:"sizeHintMb,omitempty"`
}

type SlotRecommendation struct {
	Slot   string `json:"slot"`
	Mode   string `json:"mode"`
	Engine string `json:"engine"`
	Reason string `json:"reason"`
}

type EnvReport struct {
	OS              string               `json:"os"`
	Arch            string               `json:"arch"`
	CPUName         string               `json:"cpuName"`
	CPUCores        int                  `json:"cpuCores"`
	RAMGB           float64              `json:"ramGb"`
	GPUs            []GPUInfo            `json:"gpus"`
	PrimaryGPU      *GPUInfo             `json:"primaryGpu,omitempty"`
	RuntimeDir      string               `json:"runtimeDir"`
	ModelsDir       string               `json:"modelsDir"`
	ModelsDiskFree  *float64             `json:"modelsDiskFreeGb"`
	Runtimes        []RuntimeComponent   `json:"runtimes"`
	Recommendations []SlotRecommendation `json:"recommendations"`
	Warnings        []string             `json:"warnings"`
}

type DownloadProgress struct {
	Active          bool   `json:"active"`
	Phase           string `json:"phase,omitempty"` // downloading | verifying | extracting | resumable
	BytesDownloaded int64  `json:"bytesDownloaded"`
	TotalBytes      int64  `json:"totalBytes"`
	Percent         int    `json:"percent"`
	VerifyPercent   int    `json:"verifyPercent,omitempty"`
	BytesPerSec     int64  `json:"bytesPerSec,omitempty"`
	Error           string `json:"error,omitempty"`
}

type ModelView struct {
	ID            string           `json:"id"`
	Slot          string           `json:"slot"`
	Name          string           `json:"name"`
	Version       string           `json:"version"`
	Description   string           `json:"description"`
	SizeHintMB    int              `json:"sizeHintMb"`
	HardwareTag   string           `json:"hardwareTag"`
	ContextWindow int              `json:"contextWindow,omitempty"`
	MaxTokens     int              `json:"maxTokens,omitempty"`
	MinVRAMGB     float64          `json:"minVramGb,omitempty"`
	Recommended   bool             `json:"recommended,omitempty"`
	ReadOnly      bool             `json:"readOnly,omitempty"`
	ModelType     string           `json:"modelType,omitempty"`
	Speakers      []string         `json:"speakers,omitempty"`
	Status        string           `json:"status"`
	LocalPath     string           `json:"localPath,omitempty"`
	SHA256        string           `json:"sha256,omitempty"`
	Download      DownloadProgress `json:"download"`
}

type ModelsResponse struct {
	ModelsDir string      `json:"modelsDir"`
	Items     []ModelView `json:"items"`
}

type LocalModelImportRequest struct {
	SourceDir string `json:"sourceDir"`
}

type LocalModelImportResponse struct {
	Model ModelView `json:"model"`
}

type SetModelsDirRequest struct {
	ModelsDir string `json:"modelsDir"`
}

type DownloadStartedResponse struct {
	Status string `json:"status"`
	ID     string `json:"id"`
}

type DownloadCancelResponse struct {
	ID        string `json:"id"`
	Cancelled bool   `json:"cancelled"`
}

type ModelDeletedResponse struct {
	Status string `json:"status"`
	ID     string `json:"id"`
}

type RuntimeItemView struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	Version     string           `json:"version"`
	Description string           `json:"description"`
	SizeHintMB  int              `json:"sizeHintMb"`
	Status      string           `json:"status"`
	LocalPath   string           `json:"localPath,omitempty"`
	Download    DownloadProgress `json:"download"`
}

type BootstrapStepView struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	Percent int    `json:"percent"`
	Detail  string `json:"detail,omitempty"`
	Error   string `json:"error,omitempty"`
}

type RuntimeBootstrapStatus struct {
	Active      bool                `json:"active"`
	Scope       string              `json:"scope,omitempty"`
	Cancelled   bool                `json:"cancelled,omitempty"`
	CurrentStep string              `json:"currentStep,omitempty"`
	Error       string              `json:"error,omitempty"`
	Steps       []BootstrapStepView `json:"steps"`
}

type RuntimeListResponse struct {
	RuntimeDir string                 `json:"runtimeDir"`
	Items      []RuntimeItemView      `json:"items"`
	Bootstrap  RuntimeBootstrapStatus `json:"bootstrap"`
}

type SensoryConfigView struct {
	Slot       string `json:"slot"`
	Mode       string `json:"mode"`
	ProviderID string `json:"providerId"`
	Endpoint   string `json:"endpoint"`
	Model      string `json:"model"`
	Voice      string `json:"voice,omitempty"`
	HasAPIKey  bool   `json:"hasApiKey"`
	APIKeyMask string `json:"apiKeyMask,omitempty"`
}

type SensoryListResponse struct {
	Items []SensoryConfigView `json:"items"`
}

type UpdateSensoryRequest struct {
	Mode        string `json:"mode"`
	ProviderID  string `json:"providerId"`
	Endpoint    string `json:"endpoint"`
	Model       string `json:"model"`
	Voice       string `json:"voice"`
	APIKey      string `json:"apiKey,omitempty"`
	ClearAPIKey bool   `json:"clearApiKey,omitempty"`
}

type SensoryTestRequest struct {
	Text        string `json:"text,omitempty"`
	AudioBase64 string `json:"audioBase64,omitempty"`
	AudioMime   string `json:"audioMime,omitempty"`
}

type SensoryTestResult struct {
	Slot            string        `json:"slot"`
	Mode            string        `json:"mode"`
	OK              bool          `json:"ok"`
	LatencyMS       int64         `json:"latencyMs"`
	FirstAudioMS    int64         `json:"firstAudioMs,omitempty"`
	Detail          string        `json:"detail"`
	Rating          BenchmarkTier `json:"rating,omitempty"`
	RatingLabel     string        `json:"ratingLabel,omitempty"`
	Device          string        `json:"device,omitempty"`
	Transcript      string        `json:"transcript,omitempty"`
	ExpectedText    string        `json:"expectedText,omitempty"`
	SampleRate      int           `json:"sampleRate,omitempty"`
	AudioDurationMS int64         `json:"audioDurationMs,omitempty"`
	AudioMime       string        `json:"audioMime,omitempty"`
	AudioBase64     string        `json:"audioBase64,omitempty"`
}

type VoiceTranscribeRequest struct {
	AudioBase64 string `json:"audioBase64"`
	AudioMime   string `json:"audioMime,omitempty"`
	Language    string `json:"language,omitempty"`
}

type VoiceTranscribeResponse struct {
	Text            string   `json:"text"`
	Language        string   `json:"language,omitempty"`
	Emotion         string   `json:"emotion,omitempty"`
	Events          []string `json:"events,omitempty"`
	LatencyMS       int64    `json:"latencyMs"`
	AudioDurationMS int64    `json:"audioDurationMs,omitempty"`
	Device          string   `json:"device,omitempty"`
	Mode            string   `json:"mode"`
}

type VoiceTurnCheckRequest struct {
	AudioBase64 string  `json:"audioBase64"`
	AudioMime   string  `json:"audioMime,omitempty"`
	Threshold   float64 `json:"threshold,omitempty"`
}

type VoiceTurnCheckResponse struct {
	Complete        bool    `json:"complete"`
	Probability     float64 `json:"probability"`
	Threshold       float64 `json:"threshold"`
	InferenceMS     int64   `json:"inferenceMs"`
	AudioDurationMS int64   `json:"audioDurationMs,omitempty"`
	Device          string  `json:"device,omitempty"`
	Fallback        bool    `json:"fallback"`
	Reason          string  `json:"reason,omitempty"`
}

type VoiceSynthesizeRequest struct {
	Text      string `json:"text"`
	Language  string `json:"language,omitempty"`
	Voice     string `json:"voice,omitempty"`
	ChunkSize int    `json:"chunkSize,omitempty"`
}

type VoiceInterruptResponse struct {
	Interrupted bool `json:"interrupted"`
}

type PackMediaSlotView struct {
	Exists      bool    `json:"exists"`
	Filename    string  `json:"filename,omitempty"`
	MimeType    string  `json:"mimeType,omitempty"`
	Kind        string  `json:"kind,omitempty"` // video | image | audio
	SizeBytes   int64   `json:"sizeBytes,omitempty"`
	DurationSec float64 `json:"durationSec,omitempty"`
	SampleRate  int     `json:"sampleRate,omitempty"`
	Channels    int     `json:"channels,omitempty"`
	Width       int     `json:"width,omitempty"`
	Height      int     `json:"height,omitempty"`
	VersionTag  string  `json:"versionTag,omitempty"`
	URL         string  `json:"url,omitempty"`
}

type CharacterPackView struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Version      string            `json:"version"`
	Description  string            `json:"description"`
	SystemPrompt string            `json:"systemPrompt"`
	RefText      string            `json:"refText"`
	DouyinURL    string            `json:"douyinUrl"`
	Active       bool              `json:"active"`
	Backdrop     PackMediaSlotView `json:"backdrop"`
	RefAudio     PackMediaSlotView `json:"refAudio"`
}

type PackListResponse struct {
	PacksDir     string              `json:"packsDir"`
	ActivePackID string              `json:"activePackId"`
	FFmpegReady  bool                `json:"ffmpegReady"`
	Items        []CharacterPackView `json:"items"`
}

type ActivePackResponse struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Version         string `json:"version"`
	Description     string `json:"description"`
	DouyinURL       string `json:"douyinUrl,omitempty"`
	HasBackdrop     bool   `json:"hasBackdrop"`
	BackdropKind    string `json:"backdropKind,omitempty"` // image | video
	BackdropMime    string `json:"backdropMime,omitempty"`
	BackdropVersion string `json:"backdropVersion,omitempty"`
	HasRefAudio     bool   `json:"hasRefAudio"`
	HasTestVoice    bool   `json:"hasTestVoice"`
}

type CreatePackRequest struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Description  string `json:"description,omitempty"`
	SystemPrompt string `json:"systemPrompt,omitempty"`
	RefText      string `json:"refText,omitempty"`
}

type UpdatePackRequest struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	SystemPrompt string `json:"systemPrompt"`
	RefText      string `json:"refText"`
	DouyinURL    string `json:"douyinUrl"`
}

type SetActivePackRequest struct {
	PackID string `json:"packId"`
}

type PackDeleteResponse struct {
	Status       string `json:"status"`
	ID           string `json:"id"`
	ActivePackID string `json:"activePackId"`
}

type ModuleMetricView struct {
	ID       string  `json:"id"`       // "core" | "brain" | "local_llm" | "voice"
	Label    string  `json:"label"`    // 面向普通用户的中文模块名
	State    string  `json:"state"`    // "running" | "starting" | "stopping" | "standby" | "error"
	MemoryMB float64 `json:"memoryMb"` // 包含子进程树的常驻内存 (MB)
	VRAMMB   float64 `json:"vramMb"`   // 包含子进程树的驻留显存 (MB)
}

type GPUProcessMetricView struct {
	PID         int     `json:"pid"`
	Name        string  `json:"name"`
	ModuleID    string  `json:"moduleId,omitempty"`    // "core" | "brain" | "local_llm" | "voice" | "ui"
	ModuleLabel string  `json:"moduleLabel,omitempty"` // 归属模块中文名
	IsCompanion bool    `json:"isCompanion"`
	VRAMMB      float64 `json:"vramMb"`
}

type SystemMetricsSnapshot struct {
	TimestampMS    int64                  `json:"timestampMs"`
	CPUPercent     float64                `json:"cpuPercent"`
	RAMUsedGB      float64                `json:"ramUsedGb"`
	RAMTotalGB     float64                `json:"ramTotalGb"`
	RAMPercent     float64                `json:"ramPercent"`
	GPUName        string                 `json:"gpuName,omitempty"`
	VRAMUsedGB     float64                `json:"vramUsedGb"`
	VRAMTotalGB    float64                `json:"vramTotalGb"`
	VRAMPercent    float64                `json:"vramPercent"`
	VRAMAvailable  bool                   `json:"vramAvailable"`
	DiskFreeGB     *float64               `json:"diskFreeGb,omitempty"`
	AppTotalMB     float64                `json:"appTotalMb"`
	AppTotalVRAMMB float64                `json:"appTotalVramMb"`
	Modules        []ModuleMetricView     `json:"modules"`
	VRAMProcesses  []GPUProcessMetricView `json:"vramProcesses,omitempty"`
}

type DiagnosticLogEntry struct {
	Timestamp   string `json:"timestamp"`
	TimestampMS int64  `json:"timestampMs"`
	Source      string `json:"source"` // "server" | "voice" | "player" | "desktop"
	Level       string `json:"level"`  // "info" | "warn" | "error"
	Module      string `json:"module,omitempty"`
	Message     string `json:"message"`
	Raw         string `json:"raw,omitempty"`
}

type DiagnosticLogSourceInfo struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Filename  string `json:"filename"`
	SizeBytes int64  `json:"sizeBytes"`
	UpdatedMS int64  `json:"updatedMs"`
	Exists    bool   `json:"exists"`
}

type DiagnosticLogsResponse struct {
	GeneratedMS  int64                     `json:"generatedMs"`
	LogsDir      string                    `json:"logsDir"`
	Sources      []DiagnosticLogSourceInfo `json:"sources"`
	Entries      []DiagnosticLogEntry      `json:"entries"`
	TotalMatched int                       `json:"totalMatched"`
	Truncated    bool                      `json:"truncated"`
}

type ClientDiagnosticEvent struct {
	TimestampMS int64          `json:"timestampMs,omitempty"`
	Level       string         `json:"level"`    // "info" | "warn" | "error"
	Category    string         `json:"category"` // e.g. "voice" | "chat" | "vad" | "live2d"
	Event       string         `json:"event"`
	Detail      string         `json:"detail,omitempty"`
	Meta        map[string]any `json:"meta,omitempty"`
}

type ClientDiagnosticEventsRequest struct {
	Events []ClientDiagnosticEvent `json:"events"`
}

type ClientDiagnosticEventsResponse struct {
	Accepted int `json:"accepted"`
}

type DSHPersonaCardView struct {
	Name    string `json:"name"`
	Content string `json:"content"`
	Active  bool   `json:"active"`
	Staged  bool   `json:"staged,omitempty"`
}

type DSHPersonaListResponse struct {
	DSHInstalled bool                 `json:"dshInstalled"`
	DSHReady     bool                 `json:"dshReady"`
	Active       string               `json:"active"`
	Cards        []DSHPersonaCardView `json:"cards"`
}
