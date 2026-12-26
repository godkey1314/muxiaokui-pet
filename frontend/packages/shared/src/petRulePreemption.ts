import {
	type ActiveStateBinding,
	type PetStateBoundTriggerType,
	isSustainedDesktopState,
} from "./petDesktopState.ts";
import type { PetInteractionRule, PetRuleTriggerType } from "./petRuleProtocol.ts";
import type { PetRuleExecutionState } from "./petRuleTimeline.ts";
import { type PetRuleTriggerEvent, getPetTriggerSpec } from "./petTriggerRegistry.ts";

/** Hard cooldown guard (ms) after any rule releases the performance lock, blocking passive gesture misfires. */
export const POST_PERFORMANCE_GUARD_MS = 1500;

export function isPassiveGestureTrigger(type: PetRuleTriggerType): boolean {
	return getPetTriggerSpec(type)?.isPassiveGesture ?? false;
}

/**
 * Returns true for active user-initiated interaction triggers that are allowed to
 * seamlessly preempt a finished rule's post-settlement `afterSteps` playback.
 * Driven directly by `PET_TRIGGER_SPECS[type].isUserActive` rather than hardcoded lists.
 */
export function isUserActiveTrigger(type: PetRuleTriggerType): boolean {
	return getPetTriggerSpec(type)?.isUserActive ?? false;
}

/**
 * Determines whether an incoming trigger may start while `exec` is active.
 * - Idle (`exec === null`): always allowed.
 * - Active phase (`phase === "active"`): strictly locked until natural completion.
 * - Post-settlement tail (`phase === "after"`): preemptible only by active user triggers
 *   (`afterEffects` has already settled atomically); passive triggers still wait.
 */
export function canPreemptActiveExecution(
	exec: PetRuleExecutionState | null,
	triggerType: PetRuleTriggerType,
	activeTriggerType?: PetRuleTriggerType | null,
): boolean {
	if (exec === null) {
		return true;
	}
	if (exec.phase !== "after") {
		return false;
	}
	if (isUserActiveTrigger(triggerType) || triggerType === "desktop_state") {
		return true;
	}
	return triggerType === "ai_chat_state" && activeTriggerType === "ai_chat_state";
}

export function isPureSustainedTriggerTypeRule(
	rule: PetInteractionRule,
	triggerType: PetStateBoundTriggerType,
): boolean {
	if (!Array.isArray(rule.triggers) || rule.triggers.length === 0) {
		return false;
	}
	if (triggerType === "ai_chat_state") {
		return rule.triggers.every((t) => t.type === "ai_chat_state");
	}
	return rule.triggers.every(
		(t) =>
			t.type === "desktop_state" &&
			t.desktopState != null &&
			isSustainedDesktopState(t.desktopState),
	);
}

export function resolveTriggerStateBinding(event: PetRuleTriggerEvent): ActiveStateBinding | null {
	return getPetTriggerSpec(event.type)?.resolveStateBinding?.(event) ?? null;
}

export function shouldHoldStateBoundRule(
	activeRule: PetInteractionRule,
	activeStateBinding: ActiveStateBinding | null,
	triggerType: PetStateBoundTriggerType,
	currentActiveState: string | null,
	onlyIfBoundState?: string,
): boolean {
	if (onlyIfBoundState != null) {
		if (
			activeStateBinding?.triggerType !== triggerType ||
			activeStateBinding.stateValue !== onlyIfBoundState
		) {
			return true;
		}
	}
	if (currentActiveState === null) {
		return false;
	}
	if (activeStateBinding !== null) {
		return (
			activeStateBinding.triggerType === triggerType &&
			activeStateBinding.stateValue === currentActiveState
		);
	}
	return activeRule.triggers.some((t) =>
		triggerType === "ai_chat_state"
			? t.type === "ai_chat_state" && t.aiState === currentActiveState
			: t.type === "desktop_state" && t.desktopState === currentActiveState,
	);
}
