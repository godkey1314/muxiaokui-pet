import type { CompanionFeatureFlags } from "./dshProtocol.ts";
import type { EnvReport, RuntimeBootstrapStatus, SensoryMode } from "./protocol.ts";
import {
	VOICE_STT_ENV_RUNTIME_ID,
	VOICE_TTS_ENV_RUNTIME_ID,
	isVoiceEnvInstalling,
} from "./voiceEnv.ts";

export const RUNTIME_IDS = {
	node: "runtime-node",
	dsh: "runtime-dsh",
	uv: "runtime-uv",
	python: "runtime-python",
	ffmpeg: "runtime-ffmpeg",
	llama: "runtime-llama",
	smartTurn: "runtime-smart-turn",
	voiceSttEnv: VOICE_STT_ENV_RUNTIME_ID,
	voiceTtsEnv: VOICE_TTS_ENV_RUNTIME_ID,
} as const;

export type RuntimeComponentId = (typeof RUNTIME_IDS)[keyof typeof RUNTIME_IDS];

/** Runtime components required for text AI chat (Node + DSH + optional local LLM engine). */
export const CHAT_RUNTIME_IDS: readonly RuntimeComponentId[] = [
	RUNTIME_IDS.node,
	RUNTIME_IDS.dsh,
	RUNTIME_IDS.llama,
];

/** Core runtime components strictly required before the text chat bar can open. */
export const CHAT_CORE_RUNTIME_IDS: readonly RuntimeComponentId[] = [
	RUNTIME_IDS.node,
	RUNTIME_IDS.dsh,
];

/** Runtime components installed for local voice features (shared prerequisites + role envs). */
export const VOICE_RUNTIME_IDS: readonly RuntimeComponentId[] = [
	RUNTIME_IDS.uv,
	RUNTIME_IDS.python,
	RUNTIME_IDS.ffmpeg,
	RUNTIME_IDS.smartTurn,
	RUNTIME_IDS.voiceSttEnv,
	RUNTIME_IDS.voiceTtsEnv,
];

export function checkRuntimeSubsetReady(
	env: EnvReport | null,
	ids: readonly RuntimeComponentId[],
): "unknown" | "ready" | "missing" {
	if (!env || env.runtimes.length === 0) {
		return "unknown";
	}
	const idSet = new Set<string>(ids);
	const matchedIds = new Set<string>();
	for (const rt of env.runtimes) {
		if (!idSet.has(rt.id)) {
			continue;
		}
		matchedIds.add(rt.id);
		if (!rt.ready) {
			return "missing";
		}
	}
	return matchedIds.size === idSet.size ? "ready" : "unknown";
}

export interface SensorySlotModes {
	sttMode: SensoryMode;
	ttsMode: SensoryMode;
}

/**
 * Returns the runtime components needed by the enabled features (used for missing-status display;
 * local voice envs are installed only from the "模型与环境" panel, never auto-triggered by switches).
 */
export function getRequiredRuntimeIdsForFeatures(
	features: CompanionFeatureFlags,
	sensory?: SensorySlotModes | null,
): RuntimeComponentId[] {
	const ids: RuntimeComponentId[] = [];
	if (features.aiChatEnabled) {
		ids.push(...CHAT_RUNTIME_IDS);
	}
	const ttsLocal = !sensory || sensory.ttsMode === "local";
	const sttLocal = !sensory || sensory.sttMode === "local";
	if (features.voiceSpeakEnabled && ttsLocal) {
		ids.push(RUNTIME_IDS.voiceTtsEnv);
	}
	if (features.voiceCallEnabled && sttLocal) {
		ids.push(RUNTIME_IDS.voiceSttEnv);
	}
	return ids;
}

export function calcBootstrapPercent(bootstrap: RuntimeBootstrapStatus): number {
	if (bootstrap.steps.length === 0) {
		return 0;
	}
	let relevant = bootstrap.steps;
	if (bootstrap.scope === "chat") {
		const scoped = bootstrap.steps.filter((s) =>
			(CHAT_RUNTIME_IDS as readonly string[]).includes(s.id),
		);
		if (scoped.length > 0) {
			relevant = scoped;
		}
	} else if (bootstrap.scope === "voice") {
		const scoped = bootstrap.steps.filter((s) =>
			(VOICE_RUNTIME_IDS as readonly string[]).includes(s.id),
		);
		if (scoped.length > 0) {
			relevant = scoped;
		}
	} else if (bootstrap.scope === "voice-stt" || bootstrap.scope === "voice-tts") {
		const envStepId =
			bootstrap.scope === "voice-stt" ? RUNTIME_IDS.voiceSttEnv : RUNTIME_IDS.voiceTtsEnv;
		const scoped = bootstrap.steps.filter(
			(s) => s.id === envStepId || s.id === RUNTIME_IDS.uv || s.id === RUNTIME_IDS.python,
		);
		if (scoped.length > 0) {
			relevant = scoped;
		}
	}
	const sum = relevant.reduce((acc, s) => {
		if (s.status === "done" || s.status === "skipped") {
			return acc + 100;
		}
		return acc + s.percent;
	}, 0);
	return Math.round(sum / relevant.length);
}

/**
 * Returns true only while chat-essential runtime steps (Node / DSH) are still pending or running.
 * Voice environment downloads (uv/Python/PyTorch) never block text chat once Node+DSH are ready.
 */
export function isChatRuntimeBootstrapBlocking(bootstrap: RuntimeBootstrapStatus): boolean {
	if (!bootstrap.active) {
		return false;
	}
	if (bootstrap.scope !== undefined && bootstrap.scope !== "all" && bootstrap.scope !== "chat") {
		return false;
	}
	const coreSteps = bootstrap.steps.filter((s) =>
		(CHAT_CORE_RUNTIME_IDS as readonly string[]).includes(s.id),
	);
	if (coreSteps.length === 0) {
		return true;
	}
	return coreSteps.some((s) => s.status === "pending" || s.status === "running");
}

/** Returns true while any local voice runtime step is actively pending or running. */
export function isVoiceRuntimeBootstrapActive(bootstrap: RuntimeBootstrapStatus): boolean {
	if (!bootstrap.active || bootstrap.scope === "chat") {
		return false;
	}
	if (bootstrap.scope === "voice-stt" || bootstrap.scope === "voice-tts") {
		const slot = bootstrap.scope === "voice-stt" ? "stt" : "tts";
		return isVoiceEnvInstalling(bootstrap, slot);
	}
	return bootstrap.steps.some(
		(s) =>
			(VOICE_RUNTIME_IDS as readonly string[]).includes(s.id) &&
			(s.status === "pending" || s.status === "running"),
	);
}
