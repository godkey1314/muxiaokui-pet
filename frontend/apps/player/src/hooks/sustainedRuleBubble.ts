import {
	type PetQuickAction,
	type PetRuleExecutionPhase,
	type PetRuleStep,
	isUntilStateExitStep,
} from "@muxiaokui/shared";

export const SUSTAINED_RULE_BUBBLE_GRACE_MS = 400;
export const SUSTAINED_RULE_BUBBLE_FALLBACK_MS = 4500;
export const SUSTAINED_RULE_BUBBLE_MAX_VOICE_SEC = 3600;

export interface SustainedRuleBubbleExecutionInput {
	ruleId: string;
	phase: PetRuleExecutionPhase;
	startedAtMs: number;
	stepIndex: number;
	stepStartedAtMs: number;
	currentStep: Pick<PetRuleStep, "kind" | "durationMode"> | null | undefined;
}

export interface SustainedRuleBubbleResolutionInput {
	bubbleText?: string | null;
	quickAction?: PetQuickAction | null;
	voiceLine?: { durationSec?: number | null } | null;
}

export interface SustainedRuleBubbleTimer {
	key: string;
	hideMs: number;
}

/**
 * Computes the display lifetime for a rule bubble belonging to an `until_state_exit` step.
 * Returns `null` for fixed-duration steps, empty bubble text, pinned quick-action bubbles, or missing inputs.
 */
export function resolveSustainedRuleBubbleTimer(
	exec: SustainedRuleBubbleExecutionInput | null | undefined,
	resolution: SustainedRuleBubbleResolutionInput | null | undefined,
): SustainedRuleBubbleTimer | null {
	if (!exec || !resolution || !isUntilStateExitStep(exec.currentStep)) {
		return null;
	}
	if (typeof resolution.bubbleText !== "string" || resolution.bubbleText.trim().length === 0) {
		return null;
	}
	if (resolution.quickAction != null) {
		return null;
	}
	const durationSec = resolution.voiceLine?.durationSec;
	const hideMs =
		typeof durationSec === "number" &&
		Number.isFinite(durationSec) &&
		durationSec > 0 &&
		durationSec <= SUSTAINED_RULE_BUBBLE_MAX_VOICE_SEC
			? Math.round(durationSec * 1000) + SUSTAINED_RULE_BUBBLE_GRACE_MS
			: SUSTAINED_RULE_BUBBLE_FALLBACK_MS;
	return {
		key: `${exec.ruleId}:${exec.phase}:${exec.startedAtMs}:${exec.stepIndex}:${exec.stepStartedAtMs}`,
		hideMs,
	};
}
