import type { PetRuleStep, PetRuleTrigger } from "./protocol.ts";

export type PetDesktopState =
	| "edge_peek"
	| "snapped_bottom"
	| "airborne"
	| "landed"
	| "landed_hard";

export type PetSustainedDesktopState = "edge_peek" | "snapped_bottom" | "airborne";

export type PetRuleStepDurationMode = "fixed" | "until_state_exit";

export type PetStateBoundTriggerType = "ai_chat_state" | "desktop_state";
export type UntilStateExitEligibility = "allowed" | "position" | "trigger";

export interface ActiveStateBinding {
	readonly triggerType: PetStateBoundTriggerType;
	readonly stateValue: string;
}

export const PET_DESKTOP_STATES: readonly PetDesktopState[] = [
	"edge_peek",
	"snapped_bottom",
	"airborne",
	"landed",
	"landed_hard",
];

export const PET_SUSTAINED_DESKTOP_STATES: readonly PetSustainedDesktopState[] = [
	"edge_peek",
	"snapped_bottom",
	"airborne",
];

const DESKTOP_STATE_SET: ReadonlySet<string> = new Set<PetDesktopState>(PET_DESKTOP_STATES);
const SUSTAINED_DESKTOP_STATE_SET: ReadonlySet<string> = new Set<PetSustainedDesktopState>(
	PET_SUSTAINED_DESKTOP_STATES,
);

export function isValidPetDesktopState(v: unknown): v is PetDesktopState {
	return typeof v === "string" && DESKTOP_STATE_SET.has(v);
}

export function isSustainedDesktopState(state: PetDesktopState): boolean {
	return typeof state === "string" && SUSTAINED_DESKTOP_STATE_SET.has(state.trim().toLowerCase());
}

export function isSustainedStateTrigger(
	trigger: Pick<PetRuleTrigger, "type" | "desktopState"> | null | undefined,
): boolean {
	if (!trigger || typeof trigger !== "object") {
		return false;
	}
	const trigType = typeof trigger.type === "string" ? trigger.type.trim() : "";
	if (trigType === "ai_chat_state") {
		return true;
	}
	if (trigType === "desktop_state") {
		const raw =
			typeof trigger.desktopState === "string" ? trigger.desktopState.trim().toLowerCase() : "";
		return isValidPetDesktopState(raw) && isSustainedDesktopState(raw);
	}
	return false;
}

export function ruleSupportsUntilStateExit(
	triggers: readonly Pick<PetRuleTrigger, "type" | "desktopState">[] | null | undefined,
): boolean {
	return (
		Array.isArray(triggers) &&
		triggers.length > 0 &&
		triggers.every((t) => isSustainedStateTrigger(t))
	);
}

export function isUntilStateExitStep(
	step: Pick<PetRuleStep, "kind" | "durationMode"> | null | undefined,
): boolean {
	if (!step || typeof step !== "object") {
		return false;
	}
	const kind = typeof step.kind === "string" ? step.kind.trim() : "";
	if (kind !== "" && kind !== "perform") {
		return false;
	}
	const mode = typeof step.durationMode === "string" ? step.durationMode.trim().toLowerCase() : "";
	return mode === "until_state_exit";
}

export function validateDesktopStateTriggerForSave(
	prefix: string,
	trigType: string,
	desktopState: unknown,
): string | null {
	if (trigType !== "desktop_state") {
		if (
			desktopState != null &&
			(typeof desktopState !== "string" || desktopState.trim().length > 0)
		) {
			return `${prefix}不支持配置 desktopState`;
		}
		return null;
	}
	if (
		typeof desktopState !== "string" ||
		!isValidPetDesktopState(desktopState.trim().toLowerCase())
	) {
		return `${prefix}的桌面物理状态仅支持 edge_peek / snapped_bottom / airborne / landed / landed_hard`;
	}
	return null;
}

export function validateStepDurationModeForSave(
	prefix: string,
	kind: string,
	step: Pick<PetRuleStep, "durationMode" | "durationMs">,
	untilExitEligibility: UntilStateExitEligibility,
	minMs = 200,
	maxMs = 60000,
): string | null {
	const { durationMode, durationMs } = step;
	if (durationMode != null && typeof durationMode !== "string") {
		return `${prefix}的持续方式 durationMode 须为字符串`;
	}
	const rawMode = typeof durationMode === "string" ? durationMode.trim().toLowerCase() : "";
	if (kind !== "perform") {
		if (rawMode.length > 0) {
			return `${prefix}不是剧场播片步骤，禁止配置 durationMode`;
		}
		if (durationMs != null && durationMs !== 0) {
			return `${prefix}的 durationMs 须省略或为 0`;
		}
		return null;
	}
	if (rawMode !== "" && rawMode !== "fixed" && rawMode !== "until_state_exit") {
		return `${prefix}的持续方式 durationMode 无效（仅支持 fixed / until_state_exit）`;
	}
	if (rawMode === "until_state_exit") {
		if (untilExitEligibility === "position") {
			return `${prefix}的 until_state_exit 仅允许配置在「触发中」最后一个步骤`;
		}
		if (untilExitEligibility === "trigger") {
			return `${prefix}配置了持续到状态结束，但规则所有触发来源必须均为持续状态（ai_chat_state 或 edge_peek/snapped_bottom/airborne）`;
		}
		if (durationMs != null && durationMs !== 0) {
			return `${prefix}为持续到状态结束模式，durationMs 须省略或为 0`;
		}
		return null;
	}
	if (
		typeof durationMs !== "number" ||
		!Number.isFinite(durationMs) ||
		!Number.isInteger(durationMs) ||
		durationMs < minMs ||
		durationMs > maxMs
	) {
		return `${prefix}持续时长须在 ${minMs}~${maxMs} 毫秒之间`;
	}
	return null;
}
