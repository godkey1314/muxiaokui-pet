import type { ModelView, SensoryConfigView } from "./protocol";

export interface TtsEngineGate {
	selectedModelId: string;
	selectedModel: ModelView | null;
	speakers: string[];
	canSynthesize: boolean;
	synthBlockedReason: string;
}

/** Derives the Studio TTS gate state from the backend models list and TTS sensory config. */
export function deriveTtsEngineGate(
	models: readonly ModelView[],
	ttsConfig: SensoryConfigView | null,
): TtsEngineGate {
	const selectedModelId =
		ttsConfig && ttsConfig.mode === "local" ? ttsConfig.providerId.trim() : "";
	const selectedModel =
		models.find((item) => item.id === selectedModelId && item.status === "ready") ?? null;
	const speakers = selectedModel?.speakers ?? [];

	let synthBlockedReason = "";
	if (!ttsConfig) {
		synthBlockedReason = "正在检测语音模型配置…";
	} else if (ttsConfig.mode === "disabled") {
		synthBlockedReason = "语音合成已停用，请先下载并选用语音模型";
	} else if (ttsConfig.mode === "local") {
		if (!selectedModelId) {
			synthBlockedReason = "请先在左侧「语音模型」中选择并下载模型，再合成配音";
		} else if (!selectedModel) {
			synthBlockedReason = "左侧「语音模型」中选用的模型未下载或已删除，请下载就绪后再合成配音";
		}
	} else if (!ttsConfig.endpoint.trim()) {
		synthBlockedReason = "第三方语音合成 API 地址未配置，无法合成配音";
	}

	return {
		selectedModelId,
		selectedModel,
		speakers,
		canSynthesize: ttsConfig !== null && synthBlockedReason === "",
		synthBlockedReason,
	};
}

const BUILTIN_TTS_SPEAKER_LABELS: Readonly<Record<string, string>> = {
	serena: "Serena · 温柔清甜少女（默认）",
	vivian: "Vivian · 清脆俏皮少主",
	ono_anna: "Ono_Anna · 轻灵二次元萌妹",
	sohee: "Sohee · 柔和韩系女声",
	aiden: "Aiden · 清朗青年男声",
	ryan: "Ryan · 自然沉稳男声",
	uncle_fu: "Uncle_Fu · 醇厚磁性男声",
	dylan: "Dylan · 北京腔少年男声",
	eric: "Eric · 四川话活力男声",
};

/** Formats an internal Qwen3-TTS speaker ID with a friendly Chinese description when known. */
export function formatBuiltinTtsSpeakerLabel(speaker: string): string {
	const trimmed = speaker.trim();
	return BUILTIN_TTS_SPEAKER_LABELS[trimmed.toLowerCase()] ?? trimmed;
}

/** Resolves the effective built-in speaker matching backend `resolveCustomVoiceSpeaker` precedence. */
export function resolveActiveBuiltinTtsSpeaker(
	speakers: readonly string[] | undefined,
	configuredVoice?: string | null,
): string {
	if (!speakers || speakers.length === 0) {
		return "";
	}
	const target = configuredVoice?.trim() ?? "";
	if (target.length > 0) {
		const exact = speakers.find((s) => s === target);
		if (exact) {
			return exact;
		}
		const lower = target.toLowerCase();
		const folded = speakers.find((s) => s.toLowerCase() === lower);
		if (folded) {
			return folded;
		}
	}
	return speakers.find((s) => s.toLowerCase() === "serena") ?? speakers[0] ?? "";
}
