import type {
	BootstrapStepView,
	EnvReport,
	RuntimeBootstrapScope,
	RuntimeBootstrapStatus,
	RuntimeComponent,
	SensorySlot,
} from "./protocol.ts";
import type { RuntimeComponentId } from "./runtimeBootstrap.ts";

/** Role-specific local voice environment runtime IDs (mirror backend protocol constants). */
export const VOICE_STT_ENV_RUNTIME_ID = "runtime-voice-stt-env" as const;
export const VOICE_TTS_ENV_RUNTIME_ID = "runtime-voice-tts-env" as const;

export const VOICE_ENV_RUNTIME_IDS = {
	stt: VOICE_STT_ENV_RUNTIME_ID,
	tts: VOICE_TTS_ENV_RUNTIME_ID,
} as const satisfies Record<SensorySlot, RuntimeComponentId>;

export function voiceEnvRuntimeIdForSlot(slot: SensorySlot): RuntimeComponentId {
	return slot === "stt" ? VOICE_STT_ENV_RUNTIME_ID : VOICE_TTS_ENV_RUNTIME_ID;
}

/** Bootstrap step IDs equal the runtime component IDs; both voice envs are individual steps. */
export function voiceEnvStepIdForSlot(slot: SensorySlot): string {
	return voiceEnvRuntimeIdForSlot(slot);
}

export function getVoiceEnvComponent(
	env: EnvReport | null | undefined,
	slot: SensorySlot,
): RuntimeComponent | undefined {
	if (!env) {
		return undefined;
	}
	const id = voiceEnvRuntimeIdForSlot(slot);
	return env.runtimes.find((runtime) => runtime.id === id);
}

export type VoiceEnvReadiness = "unknown" | "ready" | "missing";

/** Checks only the slot's own environment; the other role's env never affects this slot. */
export function checkVoiceSlotEnvStatus(
	env: EnvReport | null | undefined,
	slot: SensorySlot,
): VoiceEnvReadiness {
	if (!env || env.runtimes.length === 0) {
		return "unknown";
	}
	const component = getVoiceEnvComponent(env, slot);
	if (!component) {
		return "unknown";
	}
	return component.ready ? "ready" : "missing";
}

export function isVoiceSlotEnvReady(env: EnvReport | null | undefined, slot: SensorySlot): boolean {
	return checkVoiceSlotEnvStatus(env, slot) === "ready";
}

/** Whether a bootstrap scope installs the given slot's environment. */
export function scopeCoversVoiceSlot(
	scope: RuntimeBootstrapScope | undefined,
	slot: SensorySlot,
): boolean {
	if (scope === "chat") {
		return false;
	}
	if (scope === "voice-stt") {
		return slot === "stt";
	}
	if (scope === "voice-tts") {
		return slot === "tts";
	}
	return true;
}

export function getVoiceEnvStep(
	bootstrap: RuntimeBootstrapStatus,
	slot: SensorySlot,
): BootstrapStepView | undefined {
	const id = voiceEnvStepIdForSlot(slot);
	return bootstrap.steps.find((step) => step.id === id);
}

/**
 * True only while the active bootstrap scope covers this slot and its env step is pending/running.
 * A pending step from an unrelated scope (e.g. voice-stt active while checking TTS) never counts.
 */
export function isVoiceEnvInstalling(
	bootstrap: RuntimeBootstrapStatus,
	slot: SensorySlot,
): boolean {
	if (!bootstrap.active || !scopeCoversVoiceSlot(bootstrap.scope, slot)) {
		return false;
	}
	const step = getVoiceEnvStep(bootstrap, slot);
	return step !== undefined && (step.status === "pending" || step.status === "running");
}

export type VoiceEnvSlotStatus =
	| "ready"
	| "installing"
	| "failed"
	| "stopped"
	| "missing"
	| "unknown";

export interface VoiceEnvSlotSnapshot {
	status: VoiceEnvSlotStatus;
	env?: RuntimeComponent;
	step?: BootstrapStepView;
	percent?: number;
	detail?: string;
	error?: string;
	estimateInstallMb?: number;
}

/** Resolves the status bar view for one role-specific local voice environment. */
export function resolveVoiceEnvSlotSnapshot(
	env: EnvReport | null,
	bootstrap: RuntimeBootstrapStatus,
	slot: SensorySlot,
): VoiceEnvSlotSnapshot {
	const component = getVoiceEnvComponent(env, slot);
	const step = getVoiceEnvStep(bootstrap, slot);
	const estimateInstallMb = component?.sizeHintMb;
	const base = {
		env: component,
		step,
		estimateInstallMb,
	};
	if (isVoiceEnvInstalling(bootstrap, slot) && step) {
		return {
			...base,
			status: "installing",
			percent: step.status === "running" ? step.percent : 0,
			detail: step.detail,
		};
	}
	if (component?.ready) {
		return { ...base, status: "ready" };
	}
	if (step && scopeCoversVoiceSlot(bootstrap.scope, slot)) {
		if (step.status === "failed") {
			return { ...base, status: "failed", error: step.error, detail: step.detail };
		}
		if (step.status === "cancelled") {
			return { ...base, status: "stopped", detail: step.detail, error: step.error };
		}
	}
	const readiness = checkVoiceSlotEnvStatus(env, slot);
	if (readiness === "unknown") {
		return { ...base, status: "unknown" };
	}
	return { ...base, status: "missing" };
}

export function formatVoiceEnvSizeMb(sizeMb?: number): string {
	if (!sizeMb || sizeMb <= 0) {
		return "";
	}
	if (sizeMb >= 1000) {
		return `${(sizeMb / 1000).toFixed(1)} GB`;
	}
	return `${sizeMb} MB`;
}
