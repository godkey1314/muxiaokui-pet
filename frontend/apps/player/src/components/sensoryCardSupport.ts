import type {
	CompanionApiClient,
	EnvReport,
	ModelView,
	RuntimeBootstrapScope,
	RuntimeBootstrapStatus,
	SensoryConfigView,
	SensoryMode,
	SensorySlot,
} from "@muxiaokui/shared";

export const DEFAULT_TTS_SAMPLE_TEXT = "你好，今天风很轻，有什么想聊的都可以慢慢说。";
export const MAX_UPLOAD_WAV_BYTES = 8 * 1024 * 1024;

export const LEVEL_BARS = [
	{ id: "b1", weight: 0.45 },
	{ id: "b2", weight: 0.72 },
	{ id: "b3", weight: 1.0 },
	{ id: "b4", weight: 0.88 },
	{ id: "b5", weight: 1.0 },
	{ id: "b6", weight: 0.78 },
	{ id: "b7", weight: 0.55 },
] as const;

export const DEFAULT_LOCAL_PROVIDER: Record<SensorySlot, string> = {
	stt: "sensevoice-small-int8",
	tts: "qwen3-tts-0.6b-base",
};

export function resolveProviderIdForMode(
	slot: SensorySlot,
	nextMode: SensoryMode,
	currentProviderId: string,
	localModelIds: readonly string[],
	preferredLocalId?: string,
): string {
	const trimmed = currentProviderId.trim();
	if (nextMode === "local") {
		if (trimmed && localModelIds.includes(trimmed)) {
			return trimmed;
		}
		if (preferredLocalId && localModelIds.includes(preferredLocalId)) {
			return preferredLocalId;
		}
		return localModelIds[0] ?? DEFAULT_LOCAL_PROVIDER[slot];
	}
	if (nextMode === "disabled") {
		return trimmed;
	}
	if (!trimmed || trimmed === DEFAULT_LOCAL_PROVIDER[slot] || localModelIds.includes(trimmed)) {
		return "custom";
	}
	return trimmed;
}

export const VOICE_REF_MAX_UPLOAD_BYTES = 32 * 1024 * 1024;

export interface ActiveVoicePackState {
	id: string;
	name: string;
	hasRefAudio: boolean;
	hasTestVoice: boolean;
}

export interface TtsVoiceRefGuideProps {
	api: CompanionApiClient;
	disabled?: boolean;
	onSaved: () => void;
}

export interface SensoryCapabilityCardProps {
	api: CompanionApiClient;
	slot: SensorySlot;
	config: SensoryConfigView | null;
	models: ModelView[];
	busyIds: ReadonlySet<string>;
	onConfigUpdated: (updated: SensoryConfigView) => void;
	onStartDownload: (modelId: string) => void;
	onCancelDownload: (modelId: string) => void;
	onDeleteModel: (modelId: string) => void;
	externalError: string | null;
	onClearExternalError: () => void;
	env: EnvReport | null;
	bootstrap: RuntimeBootstrapStatus;
	useMirror: boolean;
}

export function base64ToBytes(base64: string): Uint8Array<ArrayBuffer> {
	const binary = atob(base64);
	const bytes = new Uint8Array(new ArrayBuffer(binary.length));
	for (let i = 0; i < binary.length; i++) {
		bytes[i] = binary.charCodeAt(i);
	}
	return bytes;
}

export const VOICE_ENV_SLOT_LABEL: Record<SensorySlot, string> = {
	stt: "语音识别",
	tts: "语音合成",
};

export const VOICE_ENV_SLOT_SCOPE: Record<SensorySlot, RuntimeBootstrapScope> = {
	stt: "voice-stt",
	tts: "voice-tts",
};
