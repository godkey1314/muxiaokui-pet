import {
	type ActiveStateBinding,
	type PetStateBoundTriggerType,
	isUntilStateExitStep,
} from "./petDesktopState.ts";
import {
	DEFAULT_INTERACTIVE_BASE_FPS,
	type InteractiveChaseTelemetry,
	InteractiveStepRunner,
	type InteractiveStepSnapshot,
	type InteractiveTapResult,
} from "./petInteractiveStep.ts";
import type { PetEffectContext, PetLocalStateStore } from "./petLocalState.ts";
import {
	type ActiveMoveStepSnapshot,
	MOVE_STEP_SAFETY_GRACE_MS,
	normalizeMoveStepConfig,
} from "./petMoveStep.ts";
import {
	POST_PERFORMANCE_GUARD_MS,
	canPreemptActiveExecution,
	isPureSustainedTriggerTypeRule,
	shouldHoldStateBoundRule,
} from "./petRulePreemption.ts";
import type { PetAiChatState, PetInteractionRule, PetRuleTriggerType } from "./petRuleProtocol.ts";
import type { PetRuleClearReason, PetRuleRuntimeCallbacks } from "./petRuleRuntimeTypes.ts";
import {
	type AdvanceRuleExecutionResult,
	type PetRuleExecutionState,
	advanceRuleExecution,
	getRuleTotalSteps,
	startRuleExecution,
} from "./petRuleTimeline.ts";
import {
	type GracefulPetStepResolution,
	type PetAssetCatalog,
	computeFallbackPropIds,
	resolveStepAssetsGracefully,
} from "./petStepAssets.ts";

export interface ExecutionSessionHooks {
	readonly stateStore: PetLocalStateStore;
	readonly rng: () => number;
	readonly callbacks: PetRuleRuntimeCallbacks;
	onResetGestureBuffers(): void;
	onEmit(): void;
	onSyncSnapshotOnly(): void;
	onSetSuppressStateEmit(suppress: boolean): void;
	isDisposed(): boolean;
}

/**
 * Owns the single active rule execution lifecycle (linear step timeline, embedded
 * `InteractiveStepRunner`, desktop `ActiveMoveStepSnapshot`, atomic `afterEffects` settlement,
 * and 1500ms post-performance passive-gesture guard).
 */
export class PetRuleExecutionSession {
	private readonly hooks: ExecutionSessionHooks;
	private catalog: PetAssetCatalog;
	private activeExecution: PetRuleExecutionState | null = null;
	private activeStepResolution: GracefulPetStepResolution | null = null;
	private activeStepFallbackProps: readonly string[] = [];
	private activeInteractiveRunner: InteractiveStepRunner | null = null;
	private activeMove: ActiveMoveStepSnapshot | null = null;
	private moveSeq = 0;
	private activeEffectContext: PetEffectContext | null = null;
	private activeAfterEffectsApplied = false;
	private activeApplyEffects = true;
	private activeTriggerItemId: string | null = null;
	private activeTriggerType: PetRuleTriggerType | null = null;
	private activeStateBinding: ActiveStateBinding | null = null;
	private postPerformanceGuardUntilMs = 0;

	constructor(hooks: ExecutionSessionHooks, initialCatalog: PetAssetCatalog) {
		this.hooks = hooks;
		this.catalog = initialCatalog;
	}

	getExecution(): PetRuleExecutionState | null {
		return this.activeExecution;
	}

	getTriggerType(): PetRuleTriggerType | null {
		return this.activeTriggerType;
	}

	getStateBinding(): ActiveStateBinding | null {
		return this.activeStateBinding;
	}

	getAiTriggerState(): PetAiChatState | null {
		return this.activeStateBinding?.triggerType === "ai_chat_state"
			? (this.activeStateBinding.stateValue as PetAiChatState)
			: null;
	}

	getStepResolution(): GracefulPetStepResolution | null {
		return this.activeStepResolution;
	}

	getStepFallbackProps(): readonly string[] {
		return this.activeStepFallbackProps;
	}

	getInteractiveSnapshot(): InteractiveStepSnapshot | null {
		return this.activeInteractiveRunner ? this.activeInteractiveRunner.getSnapshot() : null;
	}

	getMoveSnapshot(): ActiveMoveStepSnapshot | null {
		return this.activeMove;
	}

	resetFields(): void {
		this.activeExecution = null;
		this.activeStepResolution = null;
		this.activeStepFallbackProps = [];
		this.activeInteractiveRunner = null;
		this.activeMove = null;
		this.activeEffectContext = null;
		this.activeAfterEffectsApplied = false;
		this.activeApplyEffects = true;
		this.activeTriggerItemId = null;
		this.activeTriggerType = null;
		this.activeStateBinding = null;
	}

	dispose(): void {
		if (this.activeExecution !== null) {
			this.hooks.callbacks.onStopVoiceCue?.();
		}
		this.resetFields();
		this.postPerformanceGuardUntilMs = 0;
	}

	isInPostPerformanceGuard(nowMs: number): boolean {
		if (
			this.activeExecution !== null ||
			!Number.isFinite(nowMs) ||
			this.postPerformanceGuardUntilMs <= 0
		) {
			return false;
		}
		const remaining = this.postPerformanceGuardUntilMs - nowMs;
		return remaining > 0 && remaining <= POST_PERFORMANCE_GUARD_MS;
	}

	canPreempt(triggerType: PetRuleTriggerType): boolean {
		return canPreemptActiveExecution(this.activeExecution, triggerType, this.activeTriggerType);
	}

	isBoundTo(triggerType: PetStateBoundTriggerType): boolean {
		if (this.activeExecution === null) {
			return false;
		}
		if (this.activeStateBinding !== null) {
			return this.activeStateBinding.triggerType === triggerType;
		}
		return isPureSustainedTriggerTypeRule(this.activeExecution.rule, triggerType);
	}

	setCatalog(catalog: PetAssetCatalog): boolean {
		this.catalog = catalog;
		if (this.activeExecution === null) {
			return false;
		}
		const nextRes = resolveStepAssetsGracefully(
			this.activeExecution.currentStep,
			this.catalog,
			this.hooks.rng,
		);
		this.activeStepResolution = nextRes;
		this.activeStepFallbackProps = computeFallbackPropIds(nextRes);
		return true;
	}

	private applyActiveAfterEffectsOnce(rule: PetInteractionRule, nowMs: number): void {
		if (this.activeAfterEffectsApplied || !this.activeApplyEffects) {
			return;
		}
		this.activeAfterEffectsApplied = true;
		if (!rule.afterEffects || rule.afterEffects.length === 0) {
			return;
		}
		const ctx: PetEffectContext = {
			droppedItem: this.activeEffectContext?.droppedItem,
			now: new Date(nowMs),
		};
		this.hooks.onSetSuppressStateEmit(true);
		try {
			this.hooks.stateStore.applyEffects(rule.afterEffects, ctx);
		} finally {
			this.hooks.onSetSuppressStateEmit(false);
		}
	}

	private applyExecutionStep(
		exec: PetRuleExecutionState,
		isStepTransition: boolean,
		nowMs: number,
	): void {
		const resolution = resolveStepAssetsGracefully(exec.currentStep, this.catalog, this.hooks.rng);
		const fallbackPropIds = computeFallbackPropIds(resolution);
		let effectiveExec = exec;

		if (exec.currentStep.kind === "interactive" && exec.currentStep.interactive) {
			this.activeInteractiveRunner = new InteractiveStepRunner({
				config: exec.currentStep.interactive,
				startedAtMs: nowMs,
				label: exec.ruleName,
				triggerItemId: this.activeTriggerItemId,
			});
			this.activeMove = null;
		} else if (exec.currentStep.kind === "move") {
			const moveCfg = normalizeMoveStepConfig(exec.currentStep.move);
			effectiveExec = {
				...exec,
				stepEndsAtMs: nowMs + moveCfg.durationMs + MOVE_STEP_SAFETY_GRACE_MS,
			};
			this.activeInteractiveRunner = null;
			this.activeMove = {
				moveId: `${exec.ruleId}#${exec.stepIndex}#${++this.moveSeq}`,
				ruleId: exec.ruleId,
				ruleName: exec.ruleName,
				stepIndex: exec.stepIndex,
				startedAtMs: nowMs,
				...moveCfg,
			};
		} else {
			this.activeInteractiveRunner = null;
			this.activeMove = null;
		}

		this.activeExecution = effectiveExec;
		this.activeStepResolution = resolution;
		this.activeStepFallbackProps = fallbackPropIds;
		this.hooks.onEmit();
		this.hooks.callbacks.onStepApplied?.({
			execution: effectiveExec,
			resolution,
			fallbackPropIds,
			isStepTransition,
		});
	}

	start(params: {
		rule: PetInteractionRule;
		nowMs: number;
		externalLocked: boolean;
		forcePreempt?: boolean;
		effectContext?: PetEffectContext;
		applyEffects?: boolean;
		triggerType?: PetRuleTriggerType | null;
		stateBinding?: ActiveStateBinding | null;
		onRecordCooldown?: () => void;
	}): boolean {
		const {
			rule,
			nowMs,
			externalLocked,
			forcePreempt = false,
			effectContext,
			applyEffects = true,
			triggerType = null,
			stateBinding = null,
			onRecordCooldown,
		} = params;
		if (
			this.hooks.isDisposed() ||
			getRuleTotalSteps(rule) === 0 ||
			(!forcePreempt && externalLocked)
		) {
			return false;
		}
		const canStartNow =
			forcePreempt ||
			this.activeExecution === null ||
			(triggerType !== null && this.canPreempt(triggerType));
		if (!canStartNow) {
			return false;
		}
		const hadActive = this.activeExecution !== null;
		if (hadActive) {
			this.hooks.callbacks.onStopVoiceCue?.();
		}
		this.resetFields();
		this.hooks.onResetGestureBuffers();
		this.postPerformanceGuardUntilMs = 0;
		if (hadActive) {
			this.hooks.onSyncSnapshotOnly();
			this.hooks.callbacks.onRuleCleared?.({ reason: "preempted" });
			if (this.hooks.isDisposed()) {
				return false;
			}
		}

		onRecordCooldown?.();
		this.activeEffectContext = effectContext ?? { now: new Date(nowMs) };
		this.activeAfterEffectsApplied = false;
		this.activeApplyEffects = applyEffects;
		this.activeTriggerItemId = effectContext?.droppedItem?.id ?? null;
		this.activeTriggerType = triggerType;
		this.activeStateBinding = stateBinding;

		const exec = startRuleExecution(rule, nowMs, {
			previewInteractiveDurationMs: Number.POSITIVE_INFINITY,
		});
		if (exec.phase === "after") {
			this.applyActiveAfterEffectsOnce(rule, nowMs);
		}
		this.applyExecutionStep(exec, false, nowMs);
		return true;
	}

	forceAdvanceCurrentStep(nowMs: number): AdvanceRuleExecutionResult {
		if (this.activeExecution === null) {
			return { next: null, stepChanged: false, finished: false };
		}
		const currentRule = this.activeExecution.rule;
		this.activeInteractiveRunner = null;
		this.activeMove = null;
		const res = advanceRuleExecution(this.activeExecution, nowMs, { forceAdvance: true });
		if (res.finished || res.next === null) {
			this.applyActiveAfterEffectsOnce(currentRule, nowMs);
			this.clear("finished", nowMs);
			return res;
		}
		if (res.next.phase === "after") {
			this.applyActiveAfterEffectsOnce(res.next.rule, nowMs);
		}
		if (res.next.currentStep.voiceSlot) {
			this.hooks.callbacks.onStopVoiceCue?.();
		}
		this.applyExecutionStep(res.next, true, nowMs);
		return res;
	}

	dismissStateBound(
		triggerType: PetStateBoundTriggerType,
		currentActiveState: string | null,
		nowMs: number,
		reason: "completed" | "cancelled",
		onlyIfBoundState?: string,
	): boolean {
		if (this.activeExecution === null || !this.isBoundTo(triggerType)) {
			return false;
		}
		if (
			shouldHoldStateBoundRule(
				this.activeExecution.rule,
				this.activeStateBinding,
				triggerType,
				currentActiveState,
				onlyIfBoundState,
			)
		) {
			return false;
		}
		if (
			reason === "completed" &&
			this.activeExecution.phase === "active" &&
			isUntilStateExitStep(this.activeExecution.currentStep)
		) {
			this.activeStateBinding = null;
			this.forceAdvanceCurrentStep(nowMs);
			while (
				this.activeExecution !== null &&
				this.activeExecution.phase === "active" &&
				isUntilStateExitStep(this.activeExecution.currentStep)
			) {
				this.forceAdvanceCurrentStep(nowMs);
			}
			return true;
		}
		this.clear("cleared", nowMs);
		return true;
	}

	feedInteractiveTap(nowMs: number): InteractiveTapResult {
		if (this.activeInteractiveRunner === null || this.activeExecution === null) {
			return {
				accepted: false,
				comboBurst: false,
				completed: false,
				dynamicFps: DEFAULT_INTERACTIVE_BASE_FPS,
				progress: 0,
			};
		}
		const res = this.activeInteractiveRunner.tap(nowMs);
		if (res.completed) {
			this.forceAdvanceCurrentStep(nowMs);
			return res;
		}
		if (res.accepted) {
			this.hooks.onEmit();
		}
		return res;
	}

	updateInteractiveChase(telemetry: InteractiveChaseTelemetry, nowMs: number): boolean {
		if (this.activeInteractiveRunner === null || this.activeExecution === null) {
			return false;
		}
		const res = this.activeInteractiveRunner.updateChaseTelemetry(telemetry, nowMs);
		if (res.completed) {
			this.forceAdvanceCurrentStep(nowMs);
			return true;
		}
		if (res.changed) {
			this.hooks.onEmit();
		}
		return true;
	}

	completeMoveStep(moveId: string, reason: "completed" | "cancelled", nowMs: number): boolean {
		if (
			this.activeMove === null ||
			this.activeExecution === null ||
			this.activeMove.moveId !== moveId
		) {
			return false;
		}
		if (reason === "cancelled") {
			this.clear("cleared", nowMs);
			return true;
		}
		this.forceAdvanceCurrentStep(nowMs);
		return true;
	}

	clear(reason: PetRuleClearReason, nowMs: number): void {
		const hadActive = this.activeExecution !== null;
		if (hadActive && reason !== "finished") {
			this.hooks.callbacks.onStopVoiceCue?.();
		}
		this.resetFields();
		this.hooks.onResetGestureBuffers();
		if (hadActive) {
			this.postPerformanceGuardUntilMs = nowMs + POST_PERFORMANCE_GUARD_MS;
		}
		this.hooks.onEmit();
		if (hadActive) {
			this.hooks.callbacks.onRuleCleared?.({ reason });
		}
	}

	tick(nowMs: number): AdvanceRuleExecutionResult {
		if (this.activeExecution === null) {
			return { next: null, stepChanged: false, finished: false };
		}
		if (this.activeInteractiveRunner !== null) {
			const stepRes = this.activeInteractiveRunner.tick(nowMs);
			if (stepRes.completed) {
				return this.forceAdvanceCurrentStep(nowMs);
			}
			if (stepRes.changed) {
				this.hooks.onEmit();
			}
			return { next: this.activeExecution, stepChanged: false, finished: false };
		}
		const currentExec = this.activeExecution;
		const res = advanceRuleExecution(currentExec, nowMs);
		if (res.finished || res.next === null) {
			this.applyActiveAfterEffectsOnce(currentExec.rule, nowMs);
			this.clear("finished", nowMs);
			return res;
		}
		if (res.stepChanged) {
			if (res.next.phase === "after") {
				this.applyActiveAfterEffectsOnce(res.next.rule, nowMs);
			}
			if (res.next.currentStep.voiceSlot) {
				this.hooks.callbacks.onStopVoiceCue?.();
			}
			this.applyExecutionStep(res.next, true, nowMs);
		}
		return res;
	}
}
