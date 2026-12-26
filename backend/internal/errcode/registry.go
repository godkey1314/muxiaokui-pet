package errcode

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
)

// Code is a stable machine-readable error identifier exposed in HTTP/WS error responses.
type Code string

// Definition describes one registered business error code contract.
type Definition struct {
	Code           Code
	HTTPStatus     int
	Module         string
	DefaultMessage string
}

const (
	// Common & security boundary codes.
	InternalError    Code = "INTERNAL_ERROR"
	MethodNotAllowed Code = "METHOD_NOT_ALLOWED"
	InvalidPath      Code = "INVALID_PATH"
	InvalidJSON      Code = "INVALID_JSON"
	BodyTooLarge     Code = "BODY_TOO_LARGE"
	RequestTooLarge  Code = "REQUEST_TOO_LARGE"
	InvalidArgument  Code = "INVALID_ARGUMENT"
	InvalidMultipart Code = "INVALID_MULTIPART"
	MissingFile      Code = "MISSING_FILE"
	InvalidFilePath  Code = "INVALID_FILE_PATH"
	InvalidSlot      Code = "INVALID_SLOT"
	SettingsReadOnly Code = "SETTINGS_READONLY"
	ForbiddenHost    Code = "FORBIDDEN_HOST"
	ForbiddenOrigin  Code = "FORBIDDEN_ORIGIN"
	ForbiddenReferer Code = "FORBIDDEN_REFERER"
	CSRFBlocked      Code = "CSRF_BLOCKED"

	// Console, metrics, diagnostics, env & sync codes.
	MetricsUnavailable          Code = "METRICS_UNAVAILABLE"
	DiaglogUnavailable          Code = "DIAGLOG_UNAVAILABLE"
	DiaglogWriteFailed          Code = "DIAGLOG_WRITE_FAILED"
	DiaglogReadFailed           Code = "DIAGLOG_READ_FAILED"
	DiaglogExportFailed         Code = "DIAGLOG_EXPORT_FAILED"
	InvalidDiagnosticEvents     Code = "INVALID_DIAGNOSTIC_EVENTS"
	InvalidLogQuery             Code = "INVALID_LOG_QUERY"
	PetSyncUnavailable          Code = "PET_SYNC_UNAVAILABLE"
	PetSyncBusy                 Code = "PET_SYNC_BUSY"
	EnvModelsDirFailed          Code = "ENV_MODELS_DIR_FAILED"
	EnvDetectFailed             Code = "ENV_DETECT_FAILED"
	FeatureResourceBusy         Code = "FEATURE_RESOURCE_BUSY"
	CompanionFeaturesSaveFailed Code = "COMPANION_FEATURES_SAVE_FAILED"

	// DSH, chat & local LLM codes.
	InvalidProviderID       Code = "INVALID_PROVIDER_ID"
	DSHHostMismatch         Code = "DSH_HOST_MISMATCH"
	DSHStarting             Code = "DSH_STARTING"
	DSHNotInstalled         Code = "DSH_NOT_INSTALLED"
	DSHNotReady             Code = "DSH_NOT_READY"
	DSHRestartFailed        Code = "DSH_RESTART_FAILED"
	DSHProvidersFailed      Code = "DSH_PROVIDERS_FAILED"
	DSHProviderSaveFailed   Code = "DSH_PROVIDER_SAVE_FAILED"
	DSHDiscoverModelsFailed Code = "DSH_DISCOVER_MODELS_FAILED"
	DSHSetModelFailed       Code = "DSH_SET_MODEL_FAILED"
	DSHWebSessionUnavail    Code = "DSH_WEB_SESSION_UNAVAILABLE"
	LocalLLMActivateFailed  Code = "LOCAL_LLM_ACTIVATE_FAILED"
	BrainTestFailed         Code = "BRAIN_TEST_FAILED"
	ChatHistoryFailed       Code = "CHAT_HISTORY_FAILED"
	ChatSendFailed          Code = "CHAT_SEND_FAILED"
	ChatCancelFailed        Code = "CHAT_CANCEL_FAILED"
	ChatNewSessionFailed    Code = "CHAT_NEW_SESSION_FAILED"

	// Models & portable runtime management codes.
	AlreadyDownloading    Code = "ALREADY_DOWNLOADING"
	DownloadsInFlight     Code = "DOWNLOADS_IN_FLIGHT"
	DownloadStartFailed   Code = "DOWNLOAD_START_FAILED"
	InvalidBootstrapScope Code = "INVALID_BOOTSTRAP_SCOPE"
	InvalidModelsDir      Code = "INVALID_MODELS_DIR"
	InvalidModelImport    Code = "INVALID_MODEL_IMPORT"
	ItemNotFound          Code = "ITEM_NOT_FOUND"
	ModelsListFailed      Code = "MODELS_LIST_FAILED"
	ModelDeleteFailed     Code = "MODEL_DELETE_FAILED"
	ModelDeleting         Code = "MODEL_DELETING"
	ModelImportFailed     Code = "MODEL_IMPORT_FAILED"
	ModelNotFound         Code = "MODEL_NOT_FOUND"
	SetModelsDirFailed    Code = "SET_MODELS_DIR_FAILED"
	ShuttingDown          Code = "SHUTTING_DOWN"
	TooManyDownloads      Code = "TOO_MANY_DOWNLOADS"

	// Sensory & voice runtime codes.
	InvalidAudio          Code = "INVALID_AUDIO"
	InvalidSensoryConfig  Code = "INVALID_SENSORY_CONFIG"
	InvalidText           Code = "INVALID_TEXT"
	InvalidThreshold      Code = "INVALID_THRESHOLD"
	InvalidTurnCheck      Code = "INVALID_TURN_CHECK"
	SensoryListFailed     Code = "SENSORY_LIST_FAILED"
	SensoryTestFailed     Code = "SENSORY_TEST_FAILED"
	SensoryUnavailable    Code = "SENSORY_UNAVAILABLE"
	SensoryUpdateFailed   Code = "SENSORY_UPDATE_FAILED"
	STTDisabled           Code = "STT_DISABLED"
	TTSDisabled           Code = "TTS_DISABLED"
	TTSInterrupted        Code = "TTS_INTERRUPTED"
	VoiceFeatureDisabled  Code = "VOICE_FEATURE_DISABLED"
	VoiceStopping         Code = "VOICE_STOPPING"
	VoiceSynthesizeFailed Code = "VOICE_SYNTHESIZE_FAILED"
	VoiceTranscribeFailed Code = "VOICE_TRANSCRIBE_FAILED"
	VoiceTurnCheckFailed  Code = "VOICE_TURN_CHECK_FAILED"
)

var builtinDefinitions = []Definition{
	{Code: InternalError, HTTPStatus: http.StatusInternalServerError, Module: "common", DefaultMessage: "服务内部异常"},
	{Code: MethodNotAllowed, HTTPStatus: http.StatusMethodNotAllowed, Module: "common", DefaultMessage: "不支持的请求方法"},
	{Code: InvalidPath, HTTPStatus: http.StatusBadRequest, Module: "common", DefaultMessage: "非法请求路径"},
	{Code: InvalidJSON, HTTPStatus: http.StatusBadRequest, Module: "common", DefaultMessage: "请求 JSON 格式错误"},
	{Code: BodyTooLarge, HTTPStatus: http.StatusRequestEntityTooLarge, Module: "common", DefaultMessage: "请求体过大"},
	{Code: RequestTooLarge, HTTPStatus: http.StatusRequestEntityTooLarge, Module: "common", DefaultMessage: "请求体超出大小限制"},
	{Code: InvalidArgument, HTTPStatus: http.StatusBadRequest, Module: "common", DefaultMessage: "请求参数无效"},
	{Code: InvalidMultipart, HTTPStatus: http.StatusBadRequest, Module: "common", DefaultMessage: "请使用 multipart/form-data 上传文件"},
	{Code: MissingFile, HTTPStatus: http.StatusBadRequest, Module: "common", DefaultMessage: "缺少上传文件"},
	{Code: InvalidFilePath, HTTPStatus: http.StatusBadRequest, Module: "common", DefaultMessage: "文件路径无效"},
	{Code: InvalidSlot, HTTPStatus: http.StatusBadRequest, Module: "common", DefaultMessage: "不支持的目标槽位"},
	{Code: SettingsReadOnly, HTTPStatus: http.StatusServiceUnavailable, Module: "common", DefaultMessage: "配置存储当前不可写入"},
	{Code: ForbiddenHost, HTTPStatus: http.StatusForbidden, Module: "security", DefaultMessage: "仅允许本机回环地址访问"},
	{Code: ForbiddenOrigin, HTTPStatus: http.StatusForbidden, Module: "security", DefaultMessage: "拒绝非本机来源的请求"},
	{Code: ForbiddenReferer, HTTPStatus: http.StatusForbidden, Module: "security", DefaultMessage: "拒绝非本机来源的写请求"},
	{Code: CSRFBlocked, HTTPStatus: http.StatusForbidden, Module: "security", DefaultMessage: "拒绝跨站请求"},

	{Code: MetricsUnavailable, HTTPStatus: http.StatusServiceUnavailable, Module: "console", DefaultMessage: "运行监控服务未就绪"},
	{Code: DiaglogUnavailable, HTTPStatus: http.StatusServiceUnavailable, Module: "diaglog", DefaultMessage: "排障日志服务未就绪"},
	{Code: DiaglogWriteFailed, HTTPStatus: http.StatusInternalServerError, Module: "diaglog", DefaultMessage: "记录前端排障事件失败"},
	{Code: DiaglogReadFailed, HTTPStatus: http.StatusInternalServerError, Module: "diaglog", DefaultMessage: "读取排障日志失败"},
	{Code: DiaglogExportFailed, HTTPStatus: http.StatusInternalServerError, Module: "diaglog", DefaultMessage: "导出排障日志失败"},
	{Code: InvalidDiagnosticEvents, HTTPStatus: http.StatusBadRequest, Module: "diaglog", DefaultMessage: "前端排障事件参数无效"},
	{Code: InvalidLogQuery, HTTPStatus: http.StatusBadRequest, Module: "diaglog", DefaultMessage: "排障日志查询参数无效"},
	{Code: PetSyncUnavailable, HTTPStatus: http.StatusServiceUnavailable, Module: "sync", DefaultMessage: "实时同步通道未就绪"},
	{Code: PetSyncBusy, HTTPStatus: http.StatusServiceUnavailable, Module: "sync", DefaultMessage: "实时同步连接数已达上限"},
	{Code: EnvModelsDirFailed, HTTPStatus: http.StatusInternalServerError, Module: "envcheck", DefaultMessage: "读取模型目录配置失败"},
	{Code: EnvDetectFailed, HTTPStatus: http.StatusInternalServerError, Module: "envcheck", DefaultMessage: "环境探测失败"},
	{Code: FeatureResourceBusy, HTTPStatus: http.StatusConflict, Module: "engine", DefaultMessage: "引擎资源正在切换中，请稍候"},
	{Code: CompanionFeaturesSaveFailed, HTTPStatus: http.StatusInternalServerError, Module: "engine", DefaultMessage: "保存功能开关失败"},

	{Code: InvalidProviderID, HTTPStatus: http.StatusBadRequest, Module: "dsh", DefaultMessage: "提供商标识不能为空"},
	{Code: DSHHostMismatch, HTTPStatus: http.StatusBadRequest, Module: "dsh", DefaultMessage: "DSH 控制台需要与 DSH 同主机访问"},
	{Code: DSHStarting, HTTPStatus: http.StatusServiceUnavailable, Module: "dsh", DefaultMessage: "大脑服务正在启动中"},
	{Code: DSHNotInstalled, HTTPStatus: http.StatusServiceUnavailable, Module: "dsh", DefaultMessage: "尚未安装隔离 DSH 运行环境"},
	{Code: DSHNotReady, HTTPStatus: http.StatusServiceUnavailable, Module: "dsh", DefaultMessage: "大脑服务尚未就绪"},
	{Code: DSHRestartFailed, HTTPStatus: http.StatusBadGateway, Module: "dsh", DefaultMessage: "大脑服务暂时不可用，请检查隔离环境与模型配置后重试"},
	{Code: DSHProvidersFailed, HTTPStatus: http.StatusBadGateway, Module: "dsh", DefaultMessage: "大脑服务暂时不可用，请检查隔离环境与模型配置后重试"},
	{Code: DSHProviderSaveFailed, HTTPStatus: http.StatusBadGateway, Module: "dsh", DefaultMessage: "大脑服务暂时不可用，请检查隔离环境与模型配置后重试"},
	{Code: DSHDiscoverModelsFailed, HTTPStatus: http.StatusBadGateway, Module: "dsh", DefaultMessage: "大脑服务暂时不可用，请检查隔离环境与模型配置后重试"},
	{Code: DSHSetModelFailed, HTTPStatus: http.StatusBadGateway, Module: "dsh", DefaultMessage: "大脑服务暂时不可用，请检查隔离环境与模型配置后重试"},
	{Code: DSHWebSessionUnavail, HTTPStatus: http.StatusBadGateway, Module: "dsh", DefaultMessage: "大脑服务暂时不可用，请检查隔离环境与模型配置后重试"},
	{Code: LocalLLMActivateFailed, HTTPStatus: http.StatusBadGateway, Module: "dsh", DefaultMessage: "大脑服务暂时不可用，请检查隔离环境与模型配置后重试"},
	{Code: BrainTestFailed, HTTPStatus: http.StatusBadGateway, Module: "dsh", DefaultMessage: "大脑服务暂时不可用，请检查隔离环境与模型配置后重试"},
	{Code: ChatHistoryFailed, HTTPStatus: http.StatusBadGateway, Module: "chat", DefaultMessage: "大脑服务暂时不可用，请检查隔离环境与模型配置后重试"},
	{Code: ChatSendFailed, HTTPStatus: http.StatusBadGateway, Module: "chat", DefaultMessage: "大脑服务暂时不可用，请检查隔离环境与模型配置后重试"},
	{Code: ChatCancelFailed, HTTPStatus: http.StatusBadGateway, Module: "chat", DefaultMessage: "大脑服务暂时不可用，请检查隔离环境与模型配置后重试"},
	{Code: ChatNewSessionFailed, HTTPStatus: http.StatusBadGateway, Module: "chat", DefaultMessage: "大脑服务暂时不可用，请检查隔离环境与模型配置后重试"},

	{Code: AlreadyDownloading, HTTPStatus: http.StatusConflict, Module: "modelmgr", DefaultMessage: "目标任务已在下载中"},
	{Code: DownloadsInFlight, HTTPStatus: http.StatusConflict, Module: "modelmgr", DefaultMessage: "仍有进行中的下载或安装任务，请稍后重试"},
	{Code: DownloadStartFailed, HTTPStatus: http.StatusInternalServerError, Module: "modelmgr", DefaultMessage: "启动下载失败"},
	{Code: InvalidBootstrapScope, HTTPStatus: http.StatusBadRequest, Module: "modelmgr", DefaultMessage: "无效的运行环境安装范围"},
	{Code: InvalidModelsDir, HTTPStatus: http.StatusBadRequest, Module: "modelmgr", DefaultMessage: "模型存储目录无效"},
	{Code: InvalidModelImport, HTTPStatus: http.StatusBadRequest, Module: "modelmgr", DefaultMessage: "本地模型目录无效"},
	{Code: ItemNotFound, HTTPStatus: http.StatusNotFound, Module: "modelmgr", DefaultMessage: "未找到指定的模型或组件"},
	{Code: ModelsListFailed, HTTPStatus: http.StatusInternalServerError, Module: "modelmgr", DefaultMessage: "读取模型列表失败"},
	{Code: ModelDeleteFailed, HTTPStatus: http.StatusInternalServerError, Module: "modelmgr", DefaultMessage: "删除模型失败"},
	{Code: ModelDeleting, HTTPStatus: http.StatusConflict, Module: "modelmgr", DefaultMessage: "该模型正在删除中，请稍候"},
	{Code: ModelImportFailed, HTTPStatus: http.StatusInternalServerError, Module: "modelmgr", DefaultMessage: "导入本地模型失败"},
	{Code: ModelNotFound, HTTPStatus: http.StatusNotFound, Module: "modelmgr", DefaultMessage: "未找到指定的本地模型"},
	{Code: SetModelsDirFailed, HTTPStatus: http.StatusInternalServerError, Module: "modelmgr", DefaultMessage: "更新模型目录失败"},
	{Code: ShuttingDown, HTTPStatus: http.StatusServiceUnavailable, Module: "modelmgr", DefaultMessage: "服务正在关闭，已拒绝新任务"},
	{Code: TooManyDownloads, HTTPStatus: http.StatusTooManyRequests, Module: "modelmgr", DefaultMessage: "并发下载任务已达上限，请等待当前任务完成"},

	{Code: InvalidAudio, HTTPStatus: http.StatusBadRequest, Module: "sensory", DefaultMessage: "读取音频数据失败"},
	{Code: InvalidSensoryConfig, HTTPStatus: http.StatusBadRequest, Module: "sensory", DefaultMessage: "感官配置参数无效"},
	{Code: InvalidText, HTTPStatus: http.StatusBadRequest, Module: "sensory", DefaultMessage: "合成文本参数无效"},
	{Code: InvalidThreshold, HTTPStatus: http.StatusBadRequest, Module: "sensory", DefaultMessage: "threshold 必须是合法小数"},
	{Code: InvalidTurnCheck, HTTPStatus: http.StatusBadRequest, Module: "sensory", DefaultMessage: "语义轮次判定参数无效"},
	{Code: SensoryListFailed, HTTPStatus: http.StatusInternalServerError, Module: "sensory", DefaultMessage: "读取感官配置失败"},
	{Code: SensoryTestFailed, HTTPStatus: http.StatusInternalServerError, Module: "sensory", DefaultMessage: "测试感官槽位失败"},
	{Code: SensoryUnavailable, HTTPStatus: http.StatusServiceUnavailable, Module: "sensory", DefaultMessage: "语音感官服务未初始化"},
	{Code: SensoryUpdateFailed, HTTPStatus: http.StatusInternalServerError, Module: "sensory", DefaultMessage: "保存感官配置失败"},
	{Code: STTDisabled, HTTPStatus: http.StatusServiceUnavailable, Module: "sensory", DefaultMessage: "语音识别槽位已关闭"},
	{Code: TTSDisabled, HTTPStatus: http.StatusServiceUnavailable, Module: "sensory", DefaultMessage: "语音合成槽位已关闭"},
	{Code: TTSInterrupted, HTTPStatus: 499, Module: "sensory", DefaultMessage: "语音合成已打断"},
	{Code: VoiceFeatureDisabled, HTTPStatus: http.StatusConflict, Module: "sensory", DefaultMessage: "语音功能未开启，已拒绝启动语音引擎"},
	{Code: VoiceStopping, HTTPStatus: http.StatusConflict, Module: "sensory", DefaultMessage: "语音引擎正在停止并释放显存，请稍候"},
	{Code: VoiceSynthesizeFailed, HTTPStatus: http.StatusBadGateway, Module: "sensory", DefaultMessage: "语音合成失败"},
	{Code: VoiceTranscribeFailed, HTTPStatus: http.StatusBadGateway, Module: "sensory", DefaultMessage: "语音识别失败"},
	{Code: VoiceTurnCheckFailed, HTTPStatus: http.StatusBadGateway, Module: "sensory", DefaultMessage: "语义轮次判定失败"},
}

var registry map[Code]Definition

func init() {
	all := make([]Definition, 0, len(builtinDefinitions)+len(assetDefinitions))
	all = append(all, builtinDefinitions...)
	all = append(all, assetDefinitions...)
	reg, err := BuildRegistry(all)
	if err != nil {
		panic(err)
	}
	registry = reg
}

// BuildRegistry validates uniqueness and required contract fields for a set of error definitions.
func BuildRegistry(defs []Definition) (map[Code]Definition, error) {
	out := make(map[Code]Definition, len(defs))
	for _, d := range defs {
		code := Code(strings.TrimSpace(string(d.Code)))
		if code == "" {
			return nil, fmt.Errorf("errcode: empty code in module %q", d.Module)
		}
		if d.HTTPStatus < 400 || d.HTTPStatus > 599 {
			return nil, fmt.Errorf("errcode %q: invalid HTTP status %d", code, d.HTTPStatus)
		}
		if strings.TrimSpace(d.Module) == "" {
			return nil, fmt.Errorf("errcode %q: missing module", code)
		}
		if strings.TrimSpace(d.DefaultMessage) == "" {
			return nil, fmt.Errorf("errcode %q: missing default message", code)
		}
		if _, dup := out[code]; dup {
			return nil, fmt.Errorf("errcode: duplicate code %q", code)
		}
		d.Code = code
		out[code] = d
	}
	return out, nil
}

// Lookup returns the registered definition for code.
func Lookup(code Code) (Definition, bool) {
	def, ok := registry[code]
	return def, ok
}

// MustLookup returns the registered definition for code or panics if code is unregistered.
func MustLookup(code Code) Definition {
	def, ok := registry[code]
	if !ok {
		panic(fmt.Sprintf("errcode: unregistered code %q", code))
	}
	return def
}

// All returns a sorted copy of all registered error definitions.
func All() []Definition {
	out := make([]Definition, 0, len(registry))
	for _, def := range registry {
		out = append(out, def)
	}
	slices.SortFunc(out, func(a, b Definition) int {
		return strings.Compare(string(a.Code), string(b.Code))
	})
	return out
}
