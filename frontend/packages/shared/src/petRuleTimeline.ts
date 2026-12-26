import { isUntilStateExitStep } from "./petDesktopState.ts";
import { normalizeMoveStepConfig } from "./petMoveStep.ts";
import {
	PET_RULE_DEFAULT_PREVIEW_INTERACTIVE_MS,
	PET_RULE_DEFAULT_STEP_DURATION_MS,
	isValidItemCategorySlug,
	normalizeNonEmpty,
} from "./petRuleConstants.ts";
import type { PetInteractionRule, PetQuickAction, PetRuleStep } from "./petRuleProtocol.ts";

export interface ResolvedPetStepEffect {
	performanceId: string | null;
	equipItemIds: string[];
	voiceSlot: string | null;
	bubbleText: string | null;
	quickAction: PetQuickAction | null;
}

export type PetRuleExecutionPhase = "active" | "after";

export interface PetRuleTimelineEntry {
	phase: PetRuleExecutionPhase;
	phaseStepIndex: number;
	timelineIndex: number;
	step: PetRuleStep;
}

export interface StartRuleExecutionOptions {
	/**
	 * Duration used for `kind === "interactive"` steps on the linear timeline.
	 * Defaults to `4000` ms for Studio stage previews; `PetRuleRuntimeController` passes
	 * `Number.POSITIVE_INFINITY` so completion is driven strictly by `InteractiveStepRunner`.
	 */
	previewInteractiveDurationMs?: number;
}

export interface AdvanceRuleExecutionOptions {
	/** Force-advances past the current step (e.g. interactive exit reached or Studio skip button). */
	forceAdvance?: boolean;
}

export interface PetRuleExecutionState {
	ruleId: string;
	ruleName: string;
	rule: PetInteractionRule;
	phase: PetRuleExecutionPhase;
	phaseStepIndex: number;
	stepIndex: number;
	totalSteps: number;
	startedAtMs: number;
	stepStartedAtMs: number;
	stepEndsAtMs: number;
	interactiveStepDurationMs: number;
	currentStep: PetRuleStep;
	currentEffect: ResolvedPetStepEffect;
}

export interface AdvanceRuleExecutionResult {
	next: PetRuleExecutionState | null;
	stepChanged: boolean;
	finished: boolean;
}

export function dedupeNonEmptyStrings(raw: unknown): string[] {
	if (!Array.isArray(raw)) {
		return [];
	}
	const seen = new Set<string>();
	const out: string[] = [];
	for (const item of raw) {
		const clean = normalizeNonEmpty(typeof item === "string" ? item : undefined);
		if (clean !== null && !seen.has(clean)) {
			seen.add(clean);
			out.push(clean);
		}
	}
	return out;
}

function normalizeQuickAction(qa: PetQuickAction | undefined): PetQuickAction | null {
	if (!qa) {
		return null;
	}
	const label = qa.label.trim();
	if (label.length === 0) {
		return null;
	}
	switch (qa.type) {
		case "open_inventory":
			return {
				type: "open_inventory",
				category:
					qa.category && isValidItemCategorySlug(qa.category) ? qa.category.trim() : undefined,
				label,
			};
		case "trigger_rule": {
			const ruleId = normalizeNonEmpty(qa.ruleId);
			return ruleId === null ? null : { type: "trigger_rule", ruleId, label };
		}
		case "dismiss":
			return { type: "dismiss", label };
		default:
			return null;
	}
}

export function extractStepEffect(step: PetRuleStep): ResolvedPetStepEffect {
	return {
		performanceId: normalizeNonEmpty(step.performanceId),
		equipItemIds: dedupeNonEmptyStrings(step.equipItemIds),
		voiceSlot: normalizeNonEmpty(step.voiceSlot),
		bubbleText: normalizeNonEmpty(step.bubbleText),
		quickAction: normalizeQuickAction(step.quickAction),
	};
}

function normalizeStepDurationMs(durationMs: number | undefined): number {
	if (durationMs == null || !Number.isFinite(durationMs) || durationMs <= 0) {
		return PET_RULE_DEFAULT_STEP_DURATION_MS;
	}
	return durationMs;
}

/**
 * Expands a rule's `steps` (phase: "active") followed by `afterSteps` (phase: "after")
 * into a flat linear timeline shared by both runtime execution and Studio previews.
 */
export function buildRuleTimeline(
	rule: Pick<PetInteractionRule, "steps" | "afterSteps">,
): PetRuleTimelineEntry[] {
	const timeline: PetRuleTimelineEntry[] = [];
	const activeSteps = Array.isArray(rule.steps) ? rule.steps : [];
	for (let i = 0; i < activeSteps.length; i++) {
		timeline.push({
			phase: "active",
			phaseStepIndex: i,
			timelineIndex: timeline.length,
			step: activeSteps[i],
		});
	}
	const afterSteps = Array.isArray(rule.afterSteps) ? rule.afterSteps : [];
	for (let i = 0; i < afterSteps.length; i++) {
		timeline.push({
			phase: "after",
			phaseStepIndex: i,
			timelineIndex: timeline.length,
			step: afterSteps[i],
		});
	}
	return timeline;
}

/**
 * Returns total executable step count (`steps.length + afterSteps.length`) for a rule.
 */
export function getRuleTotalSteps(rule: Pick<PetInteractionRule, "steps" | "afterSteps">): number {
	const activeCount = Array.isArray(rule.steps) ? rule.steps.length : 0;
	const afterCount = Array.isArray(rule.afterSteps) ? rule.afterSteps.length : 0;
	return activeCount + afterCount;
}

function resolveInteractiveDurationOption(options?: StartRuleExecutionOptions): number {
	const raw = options?.previewInteractiveDurationMs;
	if (raw === Number.POSITIVE_INFINITY) {
		return Number.POSITIVE_INFINITY;
	}
	if (raw != null && Number.isFinite(raw) && raw > 0) {
		return raw;
	}
	return PET_RULE_DEFAULT_PREVIEW_INTERACTIVE_MS;
}

function resolveTimelineEntryDurationMs(
	entry: PetRuleTimelineEntry,
	interactiveStepDurationMs: number,
): number {
	if (entry.step.kind === "interactive") {
		return interactiveStepDurationMs;
	}
	if (entry.step.kind === "move") {
		return normalizeMoveStepConfig(entry.step.move).durationMs;
	}
	if (isUntilStateExitStep(entry.step)) {
		return Number.POSITIVE_INFINITY;
	}
	return normalizeStepDurationMs(entry.step.durationMs);
}

function buildExecutionStateAtTimelineIndex(
	rule: PetInteractionRule,
	timeline: readonly PetRuleTimelineEntry[],
	timelineIndex: number,
	startedAtMs: number,
	stepStartedAtMs: number,
	interactiveStepDurationMs: number,
): PetRuleExecutionState {
	const entry = timeline[timelineIndex];
	const durationMs = resolveTimelineEntryDurationMs(entry, interactiveStepDurationMs);
	const stepEndsAtMs = Number.isFinite(durationMs)
		? stepStartedAtMs + durationMs
		: Number.POSITIVE_INFINITY;
	return {
		ruleId: rule.id,
		ruleName: rule.name,
		rule,
		phase: entry.phase,
		phaseStepIndex: entry.phaseStepIndex,
		stepIndex: entry.timelineIndex,
		totalSteps: timeline.length,
		startedAtMs,
		stepStartedAtMs,
		stepEndsAtMs,
		interactiveStepDurationMs,
		currentStep: entry.step,
		currentEffect: extractStepEffect(entry.step),
	};
}

export function startRuleExecution(
	rule: PetInteractionRule,
	nowMs: number,
	options?: StartRuleExecutionOptions,
): PetRuleExecutionState {
	const safeNow = Number.isFinite(nowMs) ? nowMs : 0;
	const interactiveStepDurationMs = resolveInteractiveDurationOption(options);
	const timeline = buildRuleTimeline(rule);
	if (timeline.length === 0) {
		const emptyStep: PetRuleStep = { kind: "perform", durationMs: 0 };
		return {
			ruleId: rule.id,
			ruleName: rule.name,
			rule,
			phase: "active",
			phaseStepIndex: 0,
			stepIndex: 0,
			totalSteps: 0,
			startedAtMs: safeNow,
			stepStartedAtMs: safeNow,
			stepEndsAtMs: safeNow,
			interactiveStepDurationMs,
			currentStep: emptyStep,
			currentEffect: extractStepEffect(emptyStep),
		};
	}
	return buildExecutionStateAtTimelineIndex(
		rule,
		timeline,
		0,
		safeNow,
		safeNow,
		interactiveStepDurationMs,
	);
}

export function advanceRuleExecution(
	state: PetRuleExecutionState | null,
	nowMs: number,
	options?: AdvanceRuleExecutionOptions,
): AdvanceRuleExecutionResult {
	if (state === null) {
		return { next: null, stepChanged: false, finished: false };
	}
	const timeline = buildRuleTimeline(state.rule);
	if (state.totalSteps === 0 || timeline.length === 0) {
		return { next: null, stepChanged: false, finished: true };
	}

	const safeNow = Number.isFinite(nowMs) ? nowMs : state.stepStartedAtMs;
	if (options?.forceAdvance) {
		const nextIdx = state.stepIndex + 1;
		if (nextIdx >= timeline.length) {
			return { next: null, stepChanged: true, finished: true };
		}
		return {
			next: buildExecutionStateAtTimelineIndex(
				state.rule,
				timeline,
				nextIdx,
				state.startedAtMs,
				safeNow,
				state.interactiveStepDurationMs,
			),
			stepChanged: true,
			finished: false,
		};
	}

	if (!Number.isFinite(nowMs) || nowMs < state.stepEndsAtMs) {
		return { next: state, stepChanged: false, finished: false };
	}

	let idx = state.stepIndex + 1;
	let stepStart = state.stepEndsAtMs;
	while (idx < timeline.length) {
		const duration = resolveTimelineEntryDurationMs(timeline[idx], state.interactiveStepDurationMs);
		if (!Number.isFinite(duration)) {
			return {
				next: buildExecutionStateAtTimelineIndex(
					state.rule,
					timeline,
					idx,
					state.startedAtMs,
					safeNow,
					state.interactiveStepDurationMs,
				),
				stepChanged: true,
				finished: false,
			};
		}
		const stepEnd = stepStart + duration;
		if (nowMs < stepEnd) {
			return {
				next: buildExecutionStateAtTimelineIndex(
					state.rule,
					timeline,
					idx,
					state.startedAtMs,
					stepStart,
					state.interactiveStepDurationMs,
				),
				stepChanged: true,
				finished: false,
			};
		}
		stepStart = stepEnd;
		idx += 1;
	}

	return { next: null, stepChanged: true, finished: true };
}
