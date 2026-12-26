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
