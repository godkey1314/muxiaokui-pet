import {
	PET_RULE_STEP_DURATION_MIN_MS,
	type PetDesktopState,
	type PetInteractionRule,
	type PetRuleExecutionPhase,
	type PetRuleStep,
	type PetRuleTrigger,
	isSustainedDesktopState,
	isUntilStateExitStep,
	isValidPetDesktopState,
	ruleSupportsUntilStateExit,
} from "@muxiaokui/shared";
import { getStepEffectiveDurationMs } from "./moveStepTemplates.ts";

export const DESKTOP_STATE_OPTIONS: readonly { value: PetDesktopState; label: string }[] = [
	{ value: "edge_peek", label: "贴边偷看（持续状态）" },
	{ value: "snapped_bottom", label: "吸附底边（持续状态）" },
	{ value: "airborne", label: "被抛飞在空中（持续状态）" },
	{ value: "landed", label: "轻柔落地（瞬时事件）" },
	{ value: "landed_hard", label: "重摔落地（瞬时事件）" },
];

export const DESKTOP_STATE_TRIGGER_OPTION = {
	type: "desktop_state",
	group: "ai",
	label: "桌面物理 / 边缘状态（贴边偷看 / 抛飞 / 落地）",
	shortLabel: "桌面状态",
} as const;

export function formatDesktopStateLabel(state?: PetDesktopState): string {
	return DESKTOP_STATE_OPTIONS.find((opt) => opt.value === state)?.label ?? state ?? "桌面物理状态";
}

export function getDesktopStateHint(state?: PetDesktopState): string {
	const resolved: PetDesktopState = isValidPetDesktopState(state) ? state : "edge_peek";
	return isSustainedDesktopState(resolved)
		? "持续状态：剧场播片可选「持续到状态结束」，离开该桌面状态时自动收尾。"
		: "瞬时事件：仅在落地瞬间触发，剧场播片仅支持固定时长。";
}

export function normalizeDesktopStateTrigger(trigger: PetRuleTrigger): PetRuleTrigger {
	return {
		type: "desktop_state",
		desktopState: isValidPetDesktopState(trigger.desktopState) ? trigger.desktopState : "edge_peek",
	};
}

function revertStepToFixedDuration<
	T extends Pick<PetRuleStep, "kind" | "durationMode" | "durationMs">,
>(step: T): T {
	const fallbackDurationMs =
		step.durationMs != null &&
		Number.isFinite(step.durationMs) &&
		step.durationMs >= PET_RULE_STEP_DURATION_MIN_MS
			? Math.round(step.durationMs)
			: 2500;
	return {
		...step,
		durationMode: undefined,
		durationMs: fallbackDurationMs,
	};
}

export function normalizeUntilStateExitStepsForRule<
	T extends Pick<PetRuleStep, "kind" | "durationMode" | "durationMs">,
>(
	triggers: readonly Pick<PetRuleTrigger, "type" | "desktopState">[],
	steps: T[],
	afterSteps: T[],
): { steps: T[]; afterSteps: T[]; changed: boolean } {
	const allowLastActive = ruleSupportsUntilStateExit(triggers);
	let stepsChanged = false;
	const nextSteps = steps.map((step, idx) => {
		if (!isUntilStateExitStep(step) || (allowLastActive && idx === steps.length - 1)) {
			return step;
		}
		stepsChanged = true;
		return revertStepToFixedDuration(step);
	});
	let afterChanged = false;
	const nextAfterSteps = afterSteps.map((step) => {
		if (!isUntilStateExitStep(step)) {
			return step;
		}
		afterChanged = true;
		return revertStepToFixedDuration(step);
	});
	return {
		steps: stepsChanged ? nextSteps : steps,
		afterSteps: afterChanged ? nextAfterSteps : afterSteps,
		changed: stepsChanged || afterChanged,
	};
}

export function summarizePhaseStepMetrics(steps: readonly PetRuleStep[]) {
	let fixedDurationMs = 0;
	let interactiveCount = 0;
	let moveCount = 0;
	let untilExitCount = 0;
	for (const s of steps) {
		if (s.kind === "interactive") {
			interactiveCount += 1;
		} else if (s.kind === "move") {
			moveCount += 1;
			fixedDurationMs += getStepEffectiveDurationMs(s);
		} else if (isUntilStateExitStep(s)) {
			untilExitCount += 1;
		} else {
			fixedDurationMs += getStepEffectiveDurationMs(s);
		}
	}
	return { fixedDurationMs, interactiveCount, moveCount, untilExitCount };
}

function formatPhaseStepsSummary(
	phase: PetRuleExecutionPhase,
	steps: readonly PetRuleStep[],
): string {
	const untilExitCount = steps.filter(isUntilStateExitStep).length;
	const fixedMs = steps.reduce(
		(acc, s) => acc + (isUntilStateExitStep(s) ? 0 : getStepEffectiveDurationMs(s)),
		0,
	);
	const sec = `${(fixedMs / 1000).toFixed(1)} 秒`;
	if (phase === "active") {
		const interactiveCount = steps.filter((s) => s.kind === "interactive").length;
		if (interactiveCount > 0) {
			const tag = interactiveCount === steps.length ? "持续" : "含持续";
			return `触发中 ${steps.length} 步(${tag})${fixedMs > 0 ? ` · ${sec}` : ""}${untilExitCount > 0 ? " · 持续到状态结束" : ""}`;
		}
		return untilExitCount > 0
			? `触发中 ${steps.length} 步 · ${fixedMs > 0 ? `${sec} + 持续到状态结束` : "持续到状态结束"}`
			: `触发中 ${steps.length} 步 · ${sec}`;
	}
	const moveSuffix = steps.some((s) => s.kind === "move") ? "(含移动)" : "";
	return untilExitCount > 0
		? `触发后 ${steps.length} 步${moveSuffix} · ${fixedMs > 0 ? `${sec} + 持续到状态结束` : "持续到状态结束"}`
		: `触发后 ${steps.length} 步${moveSuffix} · ${sec}`;
}

export function formatRuleStagesSummary(
	rule: Pick<PetInteractionRule, "steps" | "afterSteps" | "afterEffects">,
): string {
	const activeSteps = rule.steps ?? [];
	const afterSteps = rule.afterSteps ?? [];
	const afterEffects = rule.afterEffects ?? [];
	if (activeSteps.length === 0 && afterSteps.length === 0) {
		return "未配置步骤";
	}
	const segments: string[] = [];
	if (activeSteps.length > 0) {
		segments.push(formatPhaseStepsSummary("active", activeSteps));
	}
	if (afterSteps.length > 0) {
		segments.push(formatPhaseStepsSummary("after", afterSteps));
	} else if (afterEffects.length > 0) {
		segments.push(`触发后改 ${afterEffects.length} 项状态`);
	}
	return segments.join(" → ");
}
