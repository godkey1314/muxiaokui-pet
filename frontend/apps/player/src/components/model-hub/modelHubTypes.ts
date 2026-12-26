import {
	type BrainBenchmarkResult,
	type CompanionApiClient,
	type CompanionCapabilitiesSnapshot,
	type CompanionFeatureFlags,
	type DSHProviderView,
	type DSHProvidersResponse,
	type DSHStatusResponse,
	type EnvReport,
	type Live2DClientRect,
	type ModelView,
	type PetStageVisualBounds,
	type RuntimeBootstrapStatus,
	type SensoryConfigView,
	type SensoryMode,
	type SensorySlot,
	type UpdateCompanionFeaturesRequest,
	isVoiceSlotEnvReady,
	selectReadyLocalModel,
} from "@muxiaokui/shared";
import type { RefObject } from "react";

export type CapabilityKind = "brain" | "stt" | "tts" | "env";
export type BrainModeTab = "local" | "api";

export interface BrainOpState {
	kind: "save" | "remove" | "activate";
	modelId?: string;
}

export interface BrainFeedback {
	ok: boolean;
	text: string;
}

export const LOCAL_PROVIDER_ID = "local-llm";
export const LOCAL_CTX_MIN = 8192;
export const LOCAL_CTX_MAX = 262144;
export const LOCAL_CTX_PRESETS = [
	{ label: "16K", value: 16384 },
	{ label: "32K", value: 32768 },
	{ label: "64K", value: 65536 },
	{ label: "128K", value: 131072 },
] as const;

export function formatContextK(tokens?: number): string {
	if (!tokens || !Number.isFinite(tokens) || tokens <= 0) {
		return "默认";
	}
	if (tokens % 1024 === 0) {
		return `${tokens / 1024}K`;
	}
	return `${(tokens / 1024).toFixed(1)}K`;
}

export interface SensoryRuntimeSnapshot {
	sttMode: SensoryMode;
	ttsMode: SensoryMode;
	sttReady: boolean;
	ttsReady: boolean;
}

export type ModelHubRenderMode = "inline" | "orb_only" | "card_only";

export interface ModelHubRailProps {
	api: CompanionApiClient;
	features?: CompanionFeatureFlags;
	capabilities?: CompanionCapabilitiesSnapshot;
	onToggleFeature?: (patch: UpdateCompanionFeaturesRequest) => void;
	dshStatus: DSHStatusResponse | null;
	onDshStatusSync?: (status: DSHStatusResponse) => void;
	isPetShell: boolean;
	renderMode?: ModelHubRenderMode;
	externalOpen?: boolean;
	stageOffsetX?: number;
	stageOffsetY?: number;
	stageSize?: { width: number; height: number };
	stageVisualBounds?: PetStageVisualBounds;
	avoidOverlayRect?: Live2DClientRect | null;
	panelRef?: RefObject<HTMLElement | null>;
	useMirror: boolean;
	onChangeUseMirror: (next: boolean) => void;
	env: EnvReport | null;
	envChecking: boolean;
	bootstrap: RuntimeBootstrapStatus;
	bootstrapBusy: boolean;
	runtimeError: string | null;
	onRepairRuntime: (useMirror: boolean) => Promise<void>;
	onCancelRuntimeBootstrap: () => Promise<void>;
	onModelsDirChanged?: () => void;
	allRuntimesReady: boolean;
	requestedPanel: CapabilityKind | null;
	onClearRequestedPanel: () => void;
	closeSignal: number;
	modelsRefreshKey: number;
	onRefreshEnv: () => void;
	onBrainReadinessChange?: (hasKey: boolean | null) => void;
	onSensoryStateChange?: (snapshot: SensoryRuntimeSnapshot) => void;
	onPanelOpenChange?: (open: boolean) => void;
	orbSizePx?: number;
}

export const POPULAR_PROVIDER_ORDER: Record<string, { rank: number; label: string }> = {
	"deepseek-official": { rank: 1, label: "DeepSeek 官方（推荐）" },
	deepseek: { rank: 2, label: "DeepSeek（通用兼容）" },
	openai: { rank: 3, label: "OpenAI（GPT 系列）" },
	google: { rank: 4, label: "Google Gemini" },
	anthropic: { rank: 5, label: "Anthropic Claude" },
	openrouter: { rank: 6, label: "OpenRouter 聚合" },
	xai: { rank: 7, label: "xAI (Grok)" },
	"google-vertex": { rank: 8, label: "Google Vertex AI" },
	groq: { rank: 9, label: "Groq" },
	mistral: { rank: 10, label: "Mistral AI" },
};

export function friendlyProviderName(p: DSHProviderView): string {
	const popular = POPULAR_PROVIDER_ORDER[p.id];
	if (popular) {
		return popular.label;
	}
	const display = (p.displayName || "").trim();
	if (!display || display.toLowerCase() === p.id.toLowerCase()) {
		return p.id;
	}
	return `${display} · ${p.id}`;
}

export function sortCloudProviders(dshProviders: DSHProvidersResponse | null): DSHProviderView[] {
	const raw = (dshProviders?.providers ?? []).filter((p) => p.id !== LOCAL_PROVIDER_ID);
	return [...raw].sort((a, b) => {
		const scoreOf = (p: DSHProviderView) => {
			if (p.hasApiKey) {
				return 0;
			}
			const pop = POPULAR_PROVIDER_ORDER[p.id];
			if (pop) {
				return 10 + pop.rank;
			}
			if (p.configured) {
				return 50;
			}
			return 100;
		};
		const sa = scoreOf(a);
		const sb = scoreOf(b);
		if (sa !== sb) {
			return sa - sb;
		}
		return a.id.localeCompare(b.id);
	});
}

export function resolveInitialCloudProviderId(
	prov: DSHProvidersResponse,
	prevId: string,
	preferredId?: string,
): string | null {
	const cloudList = (prov.providers ?? []).filter((p) => p.id !== LOCAL_PROVIDER_ID);
	if (cloudList.length === 0) {
		return null;
	}
	if (preferredId && cloudList.some((p) => p.id === preferredId)) {
		return preferredId;
	}
	if (cloudList.some((p) => p.id === prevId)) {
		return prevId;
	}
	const defaultProv = prov.defaultModel?.provider;
	if (defaultProv && cloudList.some((p) => p.id === defaultProv)) {
		return defaultProv;
	}
	const keyed = cloudList.find((p) => p.hasApiKey);
	if (keyed) {
		return keyed.id;
	}
	if (cloudList.some((p) => p.id === "deepseek-official")) {
		return "deepseek-official";
	}
	return cloudList[0].id;
}

export function computeSensorySlotDotClass(params: {
	slot: SensorySlot;
	configBySlot: ReadonlyMap<SensorySlot, SensoryConfigView>;
	capabilities?: CompanionCapabilitiesSnapshot;
	models: readonly ModelView[];
	env: EnvReport | null;
}): string {
	const cfg = params.configBySlot.get(params.slot);
	const mode = cfg?.mode ?? "local";
	if (mode === "disabled") {
		return "bg-neutral-400";
	}
	const cap =
		params.slot === "tts" ? params.capabilities?.voiceSpeak : params.capabilities?.voiceCall;
	if (cap && cap.stage !== "off") {
		switch (cap.stage) {
			case "ready":
				return mode === "api" ? "bg-sky-400" : "bg-emerald-400";
			case "error":
				return "bg-rose-400";
			case "starting":
			case "installing_env":
				return "bg-sky-400";
			case "stopping":
			case "needs_env":
			case "needs_model":
				return "bg-amber-400";
		}
	}
	if (mode === "api") {
		return cfg?.endpoint ? "bg-sky-400" : "bg-amber-400";
	}
	const readyModel = selectReadyLocalModel(params.models, params.slot, cfg?.providerId);
	const envReady = isVoiceSlotEnvReady(params.env, params.slot);
	return envReady && readyModel?.status === "ready" ? "bg-emerald-400" : "bg-amber-400";
}

export function resolveDisplayedLocalBenchmark(params: {
	latestBenchmark: BrainBenchmarkResult | null;
	isLocalBrainSelected: boolean;
	defaultModelId?: string;
	benchmarks: Record<string, BrainBenchmarkResult>;
	localLlmModels: readonly ModelView[];
}): BrainBenchmarkResult | null {
	const candidate =
		params.latestBenchmark && params.latestBenchmark.mode === "local"
			? params.latestBenchmark
			: params.isLocalBrainSelected && params.defaultModelId
				? (params.benchmarks[`${LOCAL_PROVIDER_ID}/${params.defaultModelId}`] ?? null)
				: null;
	if (!candidate) {
		return null;
	}
	const mv = params.localLlmModels.find((m) => m.id === candidate.model);
	if (mv && mv.status !== "ready") {
		return null;
	}
	return candidate;
}
