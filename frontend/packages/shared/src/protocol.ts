import type { BenchmarkTier } from "./dshProtocol.ts";
export type {
	CreateLive2DPerformanceRequest,
	PetAnimationKind,
	PetAnimationListResponse,
	PetAnimationPlacement,
	PetAnimationView,
	PetAssetDeleteResponse,
	PetAssetFrameView,
	PetLive2DPerformanceSpec,
	PetMotionStyle,
	PetStageEffect,
	UpdatePetAnimationRequest,
} from "./petAnimationProtocol.ts";
export * from "./bundleProtocol.ts";
export * from "./diagnosticsProtocol.ts";
export * from "./dshProtocol.ts";
export * from "./petRuleProtocol.ts";
export * from "./voicePackProtocol.ts";

export interface HealthResponse {
	status: string;
	service: string;
	version: string;
}

export interface ErrorResponse {
	error: {
		code: string;
		message: string;
	};
}

export interface GPUInfo {
	name: string;
	vendor: string;
	vramGb: number;
	driverVersion: string;
	isDiscrete: boolean;
}

export interface RuntimeComponent {
	id: string;
	name: string;
	ready: boolean;
	corrupted?: boolean;
	version: string;
	path: string;
	isolated: boolean;
	requiredFor: string;
	sizeHintMb?: number;
}

export interface SlotRecommendation {
	slot: ModelSlot;
	mode: SensoryMode;
	engine: string;
	reason: string;
}

export interface EnvReport {
	os: string;
	arch: string;
	cpuName: string;
	cpuCores: number;
	ramGb: number;
	gpus: GPUInfo[];
	primaryGpu?: GPUInfo;
	runtimeDir: string;
	modelsDir: string;
	modelsDiskFreeGb: number | null;
	runtimes: RuntimeComponent[];
	recommendations: SlotRecommendation[];
	warnings: string[];
}

export type DownloadPhase = "downloading" | "verifying" | "extracting" | "resumable";
export interface DownloadProgress {
	active: boolean;
	phase?: DownloadPhase;
	bytesDownloaded: number;
	totalBytes: number;
	percent: number;
	verifyPercent?: number;
	bytesPerSec?: number;
	error?: string;
}

export type SensorySlot = "stt" | "tts";
export type ModelSlot = "llm" | SensorySlot;
export type SensoryMode = "local" | "api" | "disabled";
export type InstallStatus = "not_installed" | "downloading" | "ready" | "corrupted";

export interface ModelView {
	id: string;
	slot: ModelSlot;
	name: string;
	version: string;
	description: string;
	sizeHintMb: number;
	hardwareTag: string;
	contextWindow?: number;
	maxTokens?: number;
	minVramGb?: number;
	recommended?: boolean;
	status: InstallStatus;
	localPath?: string;
	sha256?: string;
	modelType?: string;
	speakers?: string[];
	readOnly?: boolean;
	download: DownloadProgress;
}

export interface SelectReadyLocalModelOptions {
	requireReady?: boolean;
}

/** Selects the effective local model for a slot matching backend `modelmgr.Manager.FindReadyModelForSlot` priority. */
export function selectReadyLocalModel(
	items: readonly ModelView[],
	slot: ModelSlot,
	preferredId?: string | null,
	options?: SelectReadyLocalModelOptions,
): ModelView | undefined {
	const preferred = preferredId?.trim() ?? "";
	let customVoiceReady: ModelView | undefined;
	let firstReady: ModelView | undefined;
	let firstInSlot: ModelView | undefined;

	for (const item of items) {
		if (item.slot !== slot) {
			continue;
		}
		if (!firstInSlot) {
			firstInSlot = item;
		}
		if (item.status !== "ready") {
			continue;
		}
		if (preferred.length > 0 && item.id === preferred) {
			return item;
		}
		if (!customVoiceReady && item.modelType === "custom_voice") {
			customVoiceReady = item;
		}
		if (!firstReady) {
			firstReady = item;
		}
	}

	if (customVoiceReady) {
		return customVoiceReady;
	}
	if (firstReady) {
		return firstReady;
	}
	return options?.requireReady ? undefined : firstInSlot;
}

export interface ModelsResponse {
	modelsDir: string;
	items: ModelView[];
}

export interface DownloadStartedResponse {
	status: string;
	id: string;
}

export interface DownloadCancelResponse {
	id: string;
	cancelled: boolean;
}

export interface ModelDeletedResponse {
	status: string;
	id: string;
}

export interface LocalModelImportRequest {
	sourceDir: string;
}

export interface LocalModelImportResponse {
	model: ModelView;
}

export interface RuntimeItemView {
	id: string;
	name: string;
	version: string;
	description: string;
	sizeHintMb: number;
	status: InstallStatus;
	localPath?: string;
	download: DownloadProgress;
}

export type BootstrapStepStatus =
	| "pending"
	| "running"
	| "done"
	| "skipped"
	| "cancelled"
	| "failed";

export interface BootstrapStepView {
	id: string;
	name: string;
	status: BootstrapStepStatus;
	percent: number;
	detail?: string;
	error?: string;
}

export type RuntimeBootstrapScope = "all" | "chat" | "voice" | "voice-stt" | "voice-tts";

export interface RuntimeBootstrapStatus {
	active: boolean;
	scope?: RuntimeBootstrapScope;
	cancelled?: boolean;
	currentStep?: string;
	error?: string;
	steps: BootstrapStepView[];
}

export interface RuntimeListResponse {
	runtimeDir: string;
	items: RuntimeItemView[];
	bootstrap: RuntimeBootstrapStatus;
}

export interface SensoryConfigView {
	slot: SensorySlot;
	mode: SensoryMode;
	providerId: string;
	endpoint: string;
	model: string;
	voice?: string;
	hasApiKey: boolean;
	apiKeyMask?: string;
}

export interface SensoryListResponse {
	items: SensoryConfigView[];
}

export interface UpdateSensoryRequest {
	mode: SensoryMode;
	providerId: string;
	endpoint: string;
	model: string;
	voice: string;
	apiKey?: string;
	clearApiKey?: boolean;
}

export interface SensoryTestRequest {
	text?: string;
	audioBase64?: string;
	audioMime?: string;
}

export interface SensoryTestResult {
	slot: SensorySlot;
	mode: SensoryMode;
	ok: boolean;
	latencyMs: number;
	firstAudioMs?: number;
	detail: string;
	rating?: BenchmarkTier;
	ratingLabel?: string;
	device?: string;
	transcript?: string;
	expectedText?: string;
	sampleRate?: number;
	audioDurationMs?: number;
	audioMime?: string;
	audioBase64?: string;
}

export type PackMediaSlot = "backdrop" | "refAudio";
export type PackMediaKind = "video" | "image" | "audio";

export interface PackMediaSlotView {
	exists: boolean;
	filename?: string;
	mimeType?: string;
	kind?: PackMediaKind;
	sizeBytes?: number;
	durationSec?: number;
	sampleRate?: number;
	channels?: number;
	width?: number;
	height?: number;
	versionTag?: string;
	url?: string;
}

export interface CharacterPackView {
	id: string;
	name: string;
	version: string;
	description: string;
	systemPrompt: string;
	refText: string;
	douyinUrl: string;
	active: boolean;
	backdrop: PackMediaSlotView;
	refAudio: PackMediaSlotView;
}

export interface PackListResponse {
	packsDir: string;
	activePackId: string;
	ffmpegReady: boolean;
	items: CharacterPackView[];
}

export interface ActivePackResponse {
	id: string;
	name: string;
	version: string;
	description: string;
	douyinUrl?: string;
	hasBackdrop: boolean;
	backdropKind?: "image" | "video";
	backdropMime?: string;
	backdropVersion?: string;
	hasRefAudio: boolean;
	hasTestVoice: boolean;
}

export interface CreatePackRequest {
	id: string;
	name: string;
	description?: string;
	systemPrompt?: string;
	refText?: string;
}

export interface UpdatePackRequest {
	name: string;
	description: string;
	systemPrompt: string;
	refText: string;
	douyinUrl: string;
}

export interface PackDeleteResponse {
	status: string;
	id: string;
	activePackId: string;
}

export interface Live2DDisplayConfig {
	scale: number;
	offsetX: number;
	offsetY: number;
}

export interface Live2DModelLabels {
	expressions: Record<string, string>;
	motionGroups: Record<string, string>;
}

export type UpdateLive2DLabelsRequest = Live2DModelLabels;

export interface Live2DModelView {
	id: string;
	name: string;
	description: string;
	builtin: boolean;
	active: boolean;
	entryFile: string;
	modelUrl?: string;
	previewModelUrl?: string;
	expressionCount: number;
	motionGroupCount: number;
	expressions: string[];
	motionGroups: string[];
	lipSyncParams: string[];
	fileCount: number;
	totalBytes: number;
	versionTag: string;
	display: Live2DDisplayConfig;
	labels?: Live2DModelLabels;
}

export interface Live2DListResponse {
	live2dDir: string;
	activeModelId: string;
	items: Live2DModelView[];
}

export interface ActiveLive2DResponse {
	id: string;
	name: string;
	description: string;
	builtin: boolean;
	entryFile: string;
	modelUrl: string;
	expressions: string[];
	motionGroups: string[];
	lipSyncParams: string[];
	versionTag: string;
	display: Live2DDisplayConfig;
	labels?: Live2DModelLabels;
}

export interface UpdateLive2DModelRequest {
	name?: string;
	description?: string;
	display?: Live2DDisplayConfig;
}

export interface Live2DDeleteResponse {
	status: string;
	id: string;
	activeModelId: string;
}

export interface Live2DPreviewSyncResponse {
	synced: boolean;
	display: Live2DDisplayConfig;
}
