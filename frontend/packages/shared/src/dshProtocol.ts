export interface DSHPersonaCardView {
	name: string;
	content: string;
	active: boolean;
	staged?: boolean;
}

export interface DSHPersonaListResponse {
	dshInstalled: boolean;
	dshReady: boolean;
	active: string;
	cards: DSHPersonaCardView[];
}

export type DSHSupervisorState = "stopped" | "starting" | "stopping" | "ready" | "error";

export interface DSHPluginStatusView {
	id: string;
	package: string;
	version: string;
	role: string;
	description: string;
	installed: boolean;
	standby?: boolean;
}

export interface DSHModelSelection {
	provider: string;
	model: string;
	reasoningEffort?: string;
}

export type LocalLLMPhase = "stopped" | "loading" | "warming" | "ready" | "stopping" | "error";

export interface LocalLLMStatusView {
	state: DSHSupervisorState;
	phase?: LocalLLMPhase;
	modelId?: string;
	endpoint?: string;
	contextWindow?: number;
	requestedContextWindow?: number;
	contextWindowPrefs?: Record<string, number>;
	backend?: string;
	startedAtMs?: number;
	error?: string;
}

export interface CancelLocalLLMResponse {
	cancelled: boolean;
}

export type BenchmarkTier = "optimal" | "usable" | "unsuitable" | "error";

export interface BrainBenchmarkResult {
	mode: "local" | "api";
	provider: string;
	model: string;
	ok: boolean;
	rating: BenchmarkTier;
	ratingLabel: string;
	summary: string;
	ttftMs: number;
	totalMs: number;
	tokensPerSec: number;
	outputTokens: number;
	replyPreview?: string;
	testedAt: string;
	error?: string;
}

export interface BrainBenchmarksResponse {
	items: BrainBenchmarkResult[];
}

export interface ActivateLocalLLMRequest {
	modelId: string;
	contextWindow?: number;
}

export interface TestBrainRequest {
	mode?: "local" | "api";
	provider?: string;
	model?: string;
}

export interface DSHStatusResponse {
	state: DSHSupervisorState;
	error?: string;
	profile: string;
	profileReady: boolean;
	runtimeMissing?: boolean;
	nodeVersion?: string;
	dshVersion?: string;
	activeSessionId?: string;
	defaultModel?: DSHModelSelection;
	localLlm?: LocalLLMStatusView;
	plugins: DSHPluginStatusView[];
}

export interface DSHReasoningEffort {
	id: string;
	name: string;
	description?: string;
}

export interface DSHModelReasoning {
	efforts: DSHReasoningEffort[];
	defaultEffort?: string;
}

export interface DSHModelEntry {
	id: string;
	name: string;
	description?: string;
	contextWindow?: number;
	maxTokens?: number;
	input?: string[];
	/** DSH llm-pi-ai model override: false = non-reasoning, a level map = offered levels, null = clear (inherit catalog). */
	reasoningEfforts?: Record<string, string | null> | false | null;
	/** Read-only reasoning metadata reported by DSH models/catalog for this model route. */
	reasoning?: DSHModelReasoning;
}

export interface DSHProviderView {
	id: string;
	displayName: string;
	settingsNs: string;
	settingsPath: string[];
	custom: boolean;
	configured: boolean;
	hasApiKey: boolean;
	apiKeyEnv?: string;
	api?: string;
	baseUrl?: string;
	defaultBaseUrl?: string;
	models: DSHModelEntry[];
	routable: boolean;
	error?: string;
}

export interface DSHModelGroupView {
	id: string;
	name: string;
	models: DSHModelEntry[];
}

export interface DSHProvidersResponse {
	ready: boolean;
	defaultModel?: DSHModelSelection;
	providers: DSHProviderView[];
	modelGroups: DSHModelGroupView[];
}

export interface UpdateDSHProviderRequest {
	settingsNs?: string;
	displayName?: string;
	api?: string;
	baseUrl?: string;
	apiKeyEnv?: string;
	apiKey?: string;
	clearApiKey?: boolean;
	models?: DSHModelEntry[];
	clearModels?: boolean;
	remove?: boolean;
}

export interface DiscoverDSHModelsRequest {
	settingsNs?: string;
	provider?: string;
	baseUrl?: string;
	api?: string;
	apiKey?: string;
}

export interface DiscoverDSHModelsResponse {
	models: DSHModelEntry[];
}

export interface SetDSHDefaultModelRequest {
	provider: string;
	model: string;
	reasoningEffort?: string;
}

export interface DSHWebSessionResponse {
	url: string;
}

export interface ChatMessage {
	id: string;
	role: "user" | "assistant";
	content: string;
	source?: "reply" | "proactive" | "user";
	timestampMs: number;
	interrupted?: boolean;
}

export interface ChatHistoryResponse {
	sessionId: string;
	eventSeq: number;
	messages: ChatMessage[];
}

export interface ChatSendRequest {
	text: string;
	emotion?: string;
	events?: string[];
}

export interface ChatSendResponse {
	accepted: boolean;
	requestId: string;
	sessionId: string;
	eventSeq: number;
}

export interface ChatCancelRequest {
	fullText?: string;
	spokenText?: string;
	spokenChars?: number;
	totalChars?: number;
	playedMs?: number;
}

export interface ChatCancelResponse {
	accepted: boolean;
	sessionId: string;
	truncated?: boolean;
	spokenText?: string;
	spokenChars?: number;
}

export interface ChatNewSessionResponse {
	sessionId: string;
	eventSeq: number;
}

export type ChatWSConnectionState =
	| "disconnected"
	| "connecting"
	| "connected"
	| "reconnecting"
	| "exhausted";

export type ChatWSServerFrameType =
	| "session_ready"
	| "heartbeat_ack"
	| "status"
	| "delta"
	| "message"
	| "done"
	| "cancelled"
	| "error";

export interface ChatWSServerFrame {
	type: ChatWSServerFrameType;
	seq?: number;
	lastEventSeq?: number;
	sessionId?: string;
	requestId?: string;
	attemptId?: string;
	delta?: string;
	message?: ChatMessage;
	status?: DSHStatusResponse;
	code?: string;
	error?: string;
}

export type SessionRolloverMode = "daily" | "on_launch" | "manual";

export interface CompanionFeatureFlags {
	aiChatEnabled: boolean;
	voiceSpeakEnabled: boolean;
	voiceCallEnabled: boolean;
	sessionRolloverMode?: SessionRolloverMode;
}

export type UpdateCompanionFeaturesRequest = Partial<CompanionFeatureFlags>;

export const DEFAULT_COMPANION_FEATURES: CompanionFeatureFlags = {
	aiChatEnabled: false,
	voiceSpeakEnabled: false,
	voiceCallEnabled: false,
	sessionRolloverMode: "daily",
};
