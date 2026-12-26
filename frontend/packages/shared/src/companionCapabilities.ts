import type { CompanionFeatureFlags, DSHStatusResponse } from "./dshProtocol.ts";
import type { EnvReport, RuntimeBootstrapStatus, SensoryMode } from "./protocol.ts";
import {
	CHAT_CORE_RUNTIME_IDS,
	checkRuntimeSubsetReady,
	isChatRuntimeBootstrapBlocking,
} from "./runtimeBootstrap.ts";
import { evaluateVoiceCapabilities } from "./voiceCapabilityEvaluator.ts";
import type { VoiceRuntimeState, VoiceRuntimeStatus } from "./voicePackProtocol.ts";

export type CompanionPetState =
	| "idle"
	| "preparing"
	| "listening"
	| "hearing"
	| "mic_silent"
	| "thinking"
	| "speaking";

export type CompanionFeatureLockTone = "sky" | "amber" | null;

export interface CompanionFeatureLockState {
	locked: boolean;
	pendingLabel: string | null;
	reason: string | null;
	tone: CompanionFeatureLockTone;
}

export interface CompanionFeatureLocks {
	aiChat: CompanionFeatureLockState;
	voiceSpeak: CompanionFeatureLockState;
	voiceCall: CompanionFeatureLockState;
}

export type CompanionFeatureKey = "aiChat" | "voiceSpeak" | "voiceCall";

export type CapabilityStage =
	| "off"
	| "needs_env"
	| "installing_env"
	| "needs_model"
	| "starting"
	| "stopping"
	| "ready"
	| "error";

export interface CapabilityReadiness {
	stage: CapabilityStage;
	canUse: boolean;
	switchLock: CompanionFeatureLockState;
	statusText: string;
	detail?: string;
}

export interface SensoryCapabilityInput {
	sttMode: SensoryMode;
	ttsMode: SensoryMode;
	sttReady: boolean;
	ttsReady: boolean;
	loaded?: boolean;
}

export interface CompanionCapabilitiesInput {
	features: CompanionFeatureFlags;
	featureWriteInFlight: boolean;
	/**
	 * Optional exact set of features currently being persisted.
	 * - Omitted (`undefined`): fall back to locking all switches during `featureWriteInFlight`.
	 * - Empty array (`[]`): non-switch metadata write (e.g. `sessionRolloverMode`), locks no toggle.
	 * - Non-empty array: locks strictly the listed toggle(s) so untouched sibling switches never turn gray.
	 */
	writingFeatures?: readonly CompanionFeatureKey[];
	voiceCallTransitioning: boolean;
	env: EnvReport | null;
	bootstrap: RuntimeBootstrapStatus;
	dshStatus: DSHStatusResponse | null;
	voiceRuntimeStatus: VoiceRuntimeStatus | null;
	sensory: SensoryCapabilityInput;
	hasChatOnboardingHint?: boolean;
	needsBrainSetup?: boolean;
}

export interface CompanionCapabilitiesSnapshot {
	aiChat: CapabilityReadiness;
	voiceSpeak: CapabilityReadiness;
	voiceCall: CapabilityReadiness;
	locks: CompanionFeatureLocks;
	effectiveVoiceState: VoiceRuntimeState | null;
	effectiveVoiceError: string | null;
}

const UNLOCKED_FEATURE: CompanionFeatureLockState = {
	locked: false,
	pendingLabel: null,
	reason: null,
	tone: null,
};

function makeWritingCheck(
	inFlight: boolean,
	writingSet?: readonly CompanionFeatureKey[],
): (key: CompanionFeatureKey) => boolean {
	return (key: CompanionFeatureKey): boolean => {
		if (!inFlight) {
			return false;
		}
		return writingSet === undefined ? true : writingSet.includes(key);
	};
}

function evaluateAiChatCapability(
	input: CompanionCapabilitiesInput,
	isWriting: (key: CompanionFeatureKey) => boolean,
): CapabilityReadiness {
	const localState = input.dshStatus?.localLlm?.state ?? null;
	const localPhase = input.dshStatus?.localLlm?.phase ?? null;
	const dshState = input.dshStatus?.state ?? null;
	const chatBootstrapBlocking = isChatRuntimeBootstrapBlocking(input.bootstrap);
	const chatEnvCheck = checkRuntimeSubsetReady(input.env, CHAT_CORE_RUNTIME_IDS);

	let aiLock: CompanionFeatureLockState = UNLOCKED_FEATURE;
	if (localState === "stopping") {
		aiLock = {
			locked: true,
			pendingLabel: "释放中…",
			reason: "正在释放本地模型显存，请等释放完成后再切换",
			tone: "amber",
		};
	} else if (localState === "starting") {
		aiLock = {
			locked: true,
			pendingLabel: localPhase === "warming" ? "预热中…" : "加载中…",
			reason: "本地对话模型正在加载中，请稍候完成后再切换",
			tone: "sky",
		};
	} else if (input.features.aiChatEnabled && dshState === "starting") {
		aiLock = {
			locked: true,
			pendingLabel: "启动中…",
			reason: "对话大脑正在启动中，请稍候",
			tone: "sky",
		};
	} else if (isWriting("aiChat")) {
		aiLock = {
			locked: true,
			pendingLabel: "同步中…",
			reason: "正在同步功能开关状态",
			tone: "sky",
		};
	}

	if (localState === "stopping") {
		return {
			stage: "stopping",
			canUse: false,
			switchLock: aiLock,
			statusText: "正在释放本地模型显存…",
		};
	}
	if (!input.features.aiChatEnabled) {
		return { stage: "off", canUse: false, switchLock: aiLock, statusText: "开启后可打字聊天" };
	}
	if (chatBootstrapBlocking) {
		return {
			stage: "installing_env",
			canUse: false,
			switchLock: aiLock,
			statusText: "正在安装对话运行环境…",
		};
	}
	if (
		input.hasChatOnboardingHint ||
		chatEnvCheck === "missing" ||
		Boolean(input.dshStatus?.runtimeMissing)
	) {
		return {
			stage: "needs_env",
			canUse: false,
			switchLock: aiLock,
			statusText: "需先补齐对话运行环境",
		};
	}
	if (dshState === "error" || localState === "error") {
		const detail = input.dshStatus?.localLlm?.error || input.dshStatus?.error;
		return {
			stage: "error",
			canUse: false,
			switchLock: aiLock,
			statusText: detail?.trim() || "对话大脑异常，请检查模型配置",
			...(detail ? { detail } : {}),
		};
	}
	if (localState === "starting") {
		return {
			stage: "starting",
			canUse: false,
			switchLock: aiLock,
			statusText: localPhase === "warming" ? "正在预热本地大脑…" : "正在加载本地大脑模型…",
		};
	}
	if (dshState !== "ready" || aiLock.locked) {
		return {
			stage: "starting",
			canUse: false,
			switchLock: aiLock,
			statusText: isWriting("aiChat") ? "正在同步功能开关…" : "正在唤醒对话大脑…",
		};
	}
	if (input.needsBrainSetup) {
		return {
			stage: "needs_model",
			canUse: false,
			switchLock: aiLock,
			statusText: "需先配置对话模型或 API Key",
		};
	}
	return {
		stage: "ready",
		canUse: true,
		switchLock: aiLock,
		statusText: "已就绪 · 点击聊天图标可打字交流",
	};
}

/**
 * Single authoritative headless state machine that reduces backend runtime snapshots,
 * bootstrap progress, sensory slot modes/models, and feature toggles into unified readiness,
 * switch locks, and user-facing status text for AI chat, TTS playback, and voice call.
 */
export function resolveCompanionCapabilities(
	input: CompanionCapabilitiesInput,
): CompanionCapabilitiesSnapshot {
	const isWriting = makeWritingCheck(input.featureWriteInFlight, input.writingFeatures);
	const aiChat = evaluateAiChatCapability(input, isWriting);
	const voice = evaluateVoiceCapabilities(input, aiChat.canUse, isWriting);

	return {
		aiChat,
		voiceSpeak: voice.voiceSpeak,
		voiceCall: voice.voiceCall,
		locks: {
			aiChat: aiChat.switchLock,
			voiceSpeak: voice.voiceSpeak.switchLock,
			voiceCall: voice.voiceCall.switchLock,
		},
		effectiveVoiceState: voice.effectiveVoiceState,
		effectiveVoiceError: voice.effectiveVoiceError,
	};
}

export function findBlockedCompanionFeatureLock(
	prev: CompanionFeatureFlags,
	next: CompanionFeatureFlags,
	locks: CompanionFeatureLocks,
	opts?: { allowVoiceCallTransition?: boolean },
): CompanionFeatureLockState | null {
	if (next.aiChatEnabled !== prev.aiChatEnabled && locks.aiChat.locked) {
		return locks.aiChat;
	}
	if (next.voiceSpeakEnabled !== prev.voiceSpeakEnabled && locks.voiceSpeak.locked) {
		return locks.voiceSpeak;
	}
	if (next.voiceCallEnabled !== prev.voiceCallEnabled && locks.voiceCall.locked) {
		if (!opts?.allowVoiceCallTransition || locks.voiceCall.tone === "amber") {
			return locks.voiceCall;
		}
	}
	return null;
}
