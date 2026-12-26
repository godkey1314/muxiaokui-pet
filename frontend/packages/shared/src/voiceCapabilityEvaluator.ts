import type {
	CapabilityReadiness,
	CompanionCapabilitiesInput,
	CompanionFeatureKey,
	CompanionFeatureLockState,
} from "./companionCapabilities.ts";
import { checkVoiceSlotEnvStatus, isVoiceEnvInstalling } from "./voiceEnv.ts";
import type { VoiceRuntimeState } from "./voicePackProtocol.ts";

const UNLOCKED_VOICE_FEATURE: CompanionFeatureLockState = {
	locked: false,
	pendingLabel: null,
	reason: null,
	tone: null,
};

export interface EvaluatedVoiceCapabilities {
	voiceSpeak: CapabilityReadiness;
	voiceCall: CapabilityReadiness;
	effectiveVoiceState: VoiceRuntimeState | null;
	effectiveVoiceError: string | null;
}

function evaluateVoiceSpeak(
	input: CompanionCapabilitiesInput,
	ttsState: VoiceRuntimeState | null,
	ttsError: string | undefined,
	ttsEnvCheck: "unknown" | "ready" | "missing",
	ttsEnvInstalling: boolean,
	isWriting: (key: CompanionFeatureKey) => boolean,
): CapabilityReadiness {
	const sensoryLoaded = input.sensory.loaded ?? true;
	let speakLock: CompanionFeatureLockState = UNLOCKED_VOICE_FEATURE;
	if (ttsState === "stopping") {
		speakLock = {
			locked: true,
			pendingLabel: "释放中…",
			reason: "正在停止语音播报并释放显存，请等释放完成后再切换",
			tone: "amber",
		};
	} else if (
		input.features.voiceSpeakEnabled &&
		input.sensory.ttsMode === "local" &&
		(ttsState === "warming" || ttsState === "starting")
	) {
		speakLock = {
			locked: true,
			pendingLabel: ttsState === "warming" ? "预热中…" : "启动中…",
			reason:
				ttsState === "warming"
					? "语音播报引擎正在预热中，请稍候完成后再切换"
					: "正在启动语音播报引擎，请稍候完成后再切换",
			tone: "sky",
		};
	} else if (isWriting("voiceSpeak")) {
		speakLock = {
			locked: true,
			pendingLabel: "同步中…",
			reason: "正在同步功能开关状态",
			tone: "sky",
		};
	}

	if (ttsState === "stopping") {
		return {
			stage: "stopping",
			canUse: false,
			switchLock: speakLock,
			statusText: "正在停止语音播报并释放显存…",
		};
	}
	if (!input.features.voiceSpeakEnabled) {
		return {
			stage: "off",
			canUse: false,
			switchLock: speakLock,
			statusText: "聊天时念出回复；关闭可完全释放显存",
		};
	}
	if (!sensoryLoaded) {
		return {
			stage: "starting",
			canUse: false,
			switchLock: speakLock,
			statusText: "正在检测语音播报配置…",
		};
	}
	if (input.sensory.ttsMode === "disabled") {
		return {
			stage: "needs_model",
			canUse: false,
			switchLock: speakLock,
			statusText: "语音合成已停用，请先在模型设置中启用",
		};
	}
	if (input.sensory.ttsMode === "api") {
		if (!input.sensory.ttsReady) {
			return {
				stage: "needs_model",
				canUse: false,
				switchLock: speakLock,
				statusText: "请先配置语音合成 API 地址",
			};
		}
		return isWriting("voiceSpeak")
			? { stage: "starting", canUse: false, switchLock: speakLock, statusText: "正在同步功能开关…" }
			: { stage: "ready", canUse: true, switchLock: speakLock, statusText: "云端语音播报已就绪" };
	}
	if (ttsEnvInstalling) {
		return {
			stage: "installing_env",
			canUse: false,
			switchLock: speakLock,
			statusText: "本地语音合成环境安装中…",
		};
	}
	if (ttsEnvCheck === "missing") {
		return {
			stage: "needs_env",
			canUse: false,
			switchLock: speakLock,
			statusText: "需安装本地语音合成环境（请在桌宠端「模型与环境 → 语音合成」安装）",
		};
	}
	if (ttsEnvCheck === "unknown") {
		return {
			stage: "starting",
			canUse: false,
			switchLock: speakLock,
			statusText: "正在检测本地语音合成环境…",
		};
	}
	if (ttsState === "error") {
		return {
			stage: "error",
			canUse: false,
			switchLock: speakLock,
			statusText: ttsError?.trim() || "语音播报引擎启动失败",
			...(ttsError ? { detail: ttsError } : {}),
		};
	}
	if (ttsState === "warming" || ttsState === "starting") {
		return {
			stage: "starting",
			canUse: false,
			switchLock: speakLock,
			statusText:
				ttsState === "warming" ? "正在预热本地语音播报引擎…" : "正在启动本地语音播报引擎…",
		};
	}
	if (ttsState === "ready" || ttsState === "stopped") {
		if (isWriting("voiceSpeak")) {
			return {
				stage: "starting",
				canUse: false,
				switchLock: speakLock,
				statusText: "正在同步功能开关…",
			};
		}
		return {
			stage: "ready",
			canUse: true,
			switchLock: speakLock,
			statusText:
				ttsState === "ready" ? "本地语音播报已就绪" : "语音播报已开启，桌宠说话时按需启动",
		};
	}
	return {
		stage: "starting",
		canUse: false,
		switchLock: speakLock,
		statusText: ttsState === null ? "正在检测语音引擎状态…" : "正在准备语音播报引擎…",
	};
}

function evaluateVoiceCall(
	input: CompanionCapabilitiesInput,
	aiChatReady: boolean,
	sttState: VoiceRuntimeState | null,
	sttError: string | undefined,
	sttEnvCheck: "unknown" | "ready" | "missing",
	sttEnvInstalling: boolean,
	isWriting: (key: CompanionFeatureKey) => boolean,
): CapabilityReadiness {
	const sensoryLoaded = input.sensory.loaded ?? true;
	let callLock: CompanionFeatureLockState = UNLOCKED_VOICE_FEATURE;
	if (sttState === "stopping") {
		callLock = {
			locked: true,
			pendingLabel: "释放中…",
			reason: "正在停止语音识别进程，请等释放完成后再切换",
			tone: "amber",
		};
	} else if (input.voiceCallTransitioning) {
		callLock = {
			locked: true,
			pendingLabel: "开启中…",
			reason: "正在开启麦克风通话",
			tone: "sky",
		};
	} else if (
		input.features.voiceCallEnabled &&
		input.sensory.sttMode === "local" &&
		(sttState === "warming" || sttState === "starting")
	) {
		callLock = {
			locked: true,
			pendingLabel: sttState === "warming" ? "预热中…" : "启动中…",
			reason:
				sttState === "warming"
					? "语音识别引擎正在预热中，请稍候完成后再切换"
					: "正在启动语音识别引擎，请稍候完成后再切换",
			tone: "sky",
		};
	} else if (isWriting("voiceCall")) {
		callLock = {
			locked: true,
			pendingLabel: "同步中…",
			reason: "正在同步功能开关状态",
			tone: "sky",
		};
	}

	const voiceLinkReadyText = (base: string): string => {
		if (!input.features.aiChatEnabled) {
			return "语音输入已就绪 · 开启「AI 对话」后才会回复";
		}
		if (!aiChatReady) {
			return "语音输入已就绪 · 等待「AI 对话」就绪";
		}
		return base;
	};

	if (sttState === "stopping") {
		return {
			stage: "stopping",
			canUse: false,
			switchLock: callLock,
			statusText: "正在停止语音识别进程…",
		};
	}
	if (!input.features.voiceCallEnabled) {
		return { stage: "off", canUse: false, switchLock: callLock, statusText: "麦克风实时语音交流" };
	}
	if (!sensoryLoaded) {
		return {
			stage: "starting",
			canUse: false,
			switchLock: callLock,
			statusText: "正在检测语音识别配置…",
		};
	}
	if (input.sensory.sttMode === "disabled") {
		return {
			stage: "needs_model",
			canUse: false,
			switchLock: callLock,
			statusText: "语音识别已停用，请先在模型设置中启用",
		};
	}
	if (input.sensory.sttMode === "api") {
		if (!input.sensory.sttReady) {
			return {
				stage: "needs_model",
				canUse: false,
				switchLock: callLock,
				statusText: "请先配置语音识别 API 地址",
			};
		}
		return isWriting("voiceCall")
			? { stage: "starting", canUse: false, switchLock: callLock, statusText: "正在同步功能开关…" }
			: {
					stage: "ready",
					canUse: true,
					switchLock: callLock,
					statusText: voiceLinkReadyText("云端语音通话已就绪，随时开口"),
				};
	}
	if (sttEnvInstalling) {
		return {
			stage: "installing_env",
			canUse: false,
			switchLock: callLock,
			statusText: "本地语音识别环境安装中，装好后自动接入语音",
		};
	}
	if (sttEnvCheck === "missing") {
		return {
			stage: "needs_env",
			canUse: false,
			switchLock: callLock,
			statusText: "需安装本地语音识别环境（请在桌宠端「模型与环境 → 语音识别」安装）",
		};
	}
	if (sttEnvCheck === "unknown") {
		return {
			stage: "starting",
			canUse: false,
			switchLock: callLock,
			statusText: "正在检测本地语音识别环境…",
		};
	}
	if (sttState === "error") {
		return {
			stage: "error",
			canUse: false,
			switchLock: callLock,
			statusText: sttError?.trim() || "语音识别引擎启动失败",
			...(sttError ? { detail: sttError } : {}),
		};
	}
	if (sttState === "warming" || sttState === "starting") {
		return {
			stage: "starting",
			canUse: false,
			switchLock: callLock,
			statusText: sttState === "warming" ? "正在预热语音识别引擎…" : "正在启动语音识别引擎…",
		};
	}
	if (sttState === "ready" || sttState === "stopped") {
		if (isWriting("voiceCall")) {
			return {
				stage: "starting",
				canUse: false,
				switchLock: callLock,
				statusText: "正在同步功能开关…",
			};
		}
		return {
			stage: "ready",
			canUse: true,
			switchLock: callLock,
			statusText: voiceLinkReadyText(
				sttState === "ready" ? "语音通话已就绪，随时开口" : "语音通话已开启，随时开口",
			),
		};
	}
	return {
		stage: "starting",
		canUse: false,
		switchLock: callLock,
		statusText: sttState === null ? "正在检测语音引擎状态…" : "正在准备语音识别引擎…",
	};
}

export function evaluateVoiceCapabilities(
	input: CompanionCapabilitiesInput,
	aiChatReady: boolean,
	isWriting: (key: CompanionFeatureKey) => boolean,
): EvaluatedVoiceCapabilities {
	const ttsEngine = input.voiceRuntimeStatus?.tts ?? null;
	const sttEngine = input.voiceRuntimeStatus?.stt ?? null;
	const ttsState = ttsEngine?.state ?? input.voiceRuntimeStatus?.state ?? null;
	const sttState = sttEngine?.state ?? input.voiceRuntimeStatus?.state ?? null;
	const ttsError = ttsEngine ? ttsEngine.error : input.voiceRuntimeStatus?.error;
	const sttError = sttEngine ? sttEngine.error : input.voiceRuntimeStatus?.error;

	const ttsEnvInstalling = isVoiceEnvInstalling(input.bootstrap, "tts");
	const sttEnvInstalling = isVoiceEnvInstalling(input.bootstrap, "stt");
	const ttsEnvCheck = checkVoiceSlotEnvStatus(input.env, "tts");
	const sttEnvCheck = checkVoiceSlotEnvStatus(input.env, "stt");

	const voiceSpeak = evaluateVoiceSpeak(
		input,
		ttsState,
		ttsError,
		ttsEnvCheck,
		ttsEnvInstalling,
		isWriting,
	);
	const voiceCall = evaluateVoiceCall(
		input,
		aiChatReady,
		sttState,
		sttError,
		sttEnvCheck,
		sttEnvInstalling,
		isWriting,
	);

	let effectiveVoiceState: VoiceRuntimeState | null = null;
	let effectiveVoiceError: string | null = null;
	const speakLocalUsable =
		input.features.voiceSpeakEnabled &&
		input.sensory.ttsMode === "local" &&
		ttsEnvCheck === "ready" &&
		!ttsEnvInstalling;
	const callLocalUsable =
		input.features.voiceCallEnabled &&
		input.sensory.sttMode === "local" &&
		sttEnvCheck === "ready" &&
		!sttEnvInstalling;
	if (ttsState === "stopping" || sttState === "stopping") {
		effectiveVoiceState = "stopping";
	} else if (
		(speakLocalUsable && ttsState === "warming") ||
		(callLocalUsable && sttState === "warming")
	) {
		effectiveVoiceState = "warming";
	} else if (
		(speakLocalUsable && ttsState === "starting") ||
		(callLocalUsable && sttState === "starting")
	) {
		effectiveVoiceState = "starting";
	} else if (speakLocalUsable && ttsState === "error") {
		effectiveVoiceState = "error";
		effectiveVoiceError = ttsError?.trim() || "本地语音服务暂时不可用，可先文字聊";
	} else if (callLocalUsable && sttState === "error") {
		effectiveVoiceState = "error";
		effectiveVoiceError = sttError?.trim() || "本地语音服务暂时不可用，可先文字聊";
	} else if (
		(speakLocalUsable && ttsState === "ready") ||
		(callLocalUsable && sttState === "ready")
	) {
		effectiveVoiceState = "ready";
	} else if (input.voiceRuntimeStatus) {
		effectiveVoiceState = "stopped";
	}

	return {
		voiceSpeak,
		voiceCall,
		effectiveVoiceState,
		effectiveVoiceError,
	};
}
