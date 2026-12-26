import type { ActiveStateBinding, PetStateBoundTriggerType } from "./petDesktopState.ts";
import {
	DEFAULT_INTERACTIVE_BASE_FPS,
	type InteractiveChaseTelemetry,
	type InteractiveStepSnapshot,
	type InteractiveTapResult,
} from "./petInteractiveStep.ts";
import { type PetEffectContext, PetLocalStateStore } from "./petLocalState.ts";
import {
	CursorOrbitGestureSensor,
	PetPointerGestureHub,
	type PetPointerGestureSensor,
	type PetPointerSample,
} from "./petPointerGestures.ts";
import * as ruleDispatcher from "./petRuleDispatcher.ts";
import { PetRuleExecutionSession } from "./petRuleExecutionSession.ts";
import { selectQuickPanelRules } from "./petRuleMatcher.ts";
import type {
	PetAiChatState,
	PetConcreteDropZone,
	PetEquipSlot,
	PetInteractionRule,
	PetItemView,
	PetRuleTriggerType,
} from "./petRuleProtocol.ts";
import type {
	DispatchRuleByIdOptions,
	DispatchTriggerOptions,
	PetPointerSampleDispatchResult,
	PetRuleBundleInput,
	PetRuleClearReason,
	PetRuleRuntimeListener,
	PetRuleRuntimeOptions,
	PetRuleRuntimeSnapshot,
} from "./petRuleRuntimeTypes.ts";
import { PetRuleScheduleDriver } from "./petRuleScheduleDriver.ts";
import type { AdvanceRuleExecutionResult } from "./petRuleTimeline.ts";
import type { PetAssetCatalog } from "./petStepAssets.ts";
import type { PetRuleTriggerEvent } from "./petTriggerRegistry.ts";

export * from "./petRuleRuntimeTypes.ts";
export {
	canPreemptActiveExecution,
	isUserActiveTrigger,
	POST_PERFORMANCE_GUARD_MS,
} from "./petRulePreemption.ts";
export {
	type FoodChewMouthCheckInput,
	shouldPlayFoodChewMouthAnimation,
} from "./petStepAssets.ts";

const EMPTY_CATALOG: PetAssetCatalog = {
	expressions: [],
	motionGroups: [],
	animations: [],
	items: [],
	voicePack: null,
};

const DISPOSED_TAP_RESULT: InteractiveTapResult = {
	accepted: false,
	comboBurst: false,
	completed: false,
	dynamicFps: DEFAULT_INTERACTIVE_BASE_FPS,
	progress: 0,
};

/** Headless pure-TypeScript desktop-pet rule runtime controller shared by Player and Studio. */
export class PetRuleRuntimeController {
	private readonly clock: () => number;
	private readonly rng: () => number;
	private readonly stateStore: PetLocalStateStore;
	private readonly unsubscribeStateStore: () => void;
	private readonly listeners = new Set<PetRuleRuntimeListener>();
	private readonly cooldownMap = new Map<string, number>();
	private readonly pointerGestureHub: PetPointerGestureHub;
	private readonly scheduleDriver = new PetRuleScheduleDriver();
	private readonly session: PetRuleExecutionSession;
	private readonly lastPickedRuleIdByTrigger = new Map<PetRuleTriggerType, string>();
	private readonly dispatchEnv: ruleDispatcher.RuleDispatchEnv;

	private rules: readonly PetInteractionRule[] = [];
	private versionTag = "";
	private rulesSynced = false;
	private aiChatEnabled: boolean;
	private conversationBusy = false;
	private externalLocked = false;
	private suppressStateEmit = false;
	private disposed = false;
	private snapshot: PetRuleRuntimeSnapshot;

	constructor(options?: PetRuleRuntimeOptions) {
		this.clock = options?.clock ?? (() => Date.now());
		this.rng = options?.rng ?? (() => Math.random());
		this.aiChatEnabled = options?.aiChatEnabled ?? false;
		this.stateStore =
			options?.localStateStore ??
			new PetLocalStateStore({
				storage: options?.storage,
				storageKey: options?.storageKey,
				clock: this.clock,
			});
		this.pointerGestureHub = new PetPointerGestureHub([
			new CursorOrbitGestureSensor(options?.orbitOptions),
			...(options?.pointerSensors ?? []),
		]);
		this.session = new PetRuleExecutionSession(
			{
				stateStore: this.stateStore,
				rng: this.rng,
				callbacks: options?.callbacks ?? {},
				onResetGestureBuffers: () => this.pointerGestureHub.reset(),
				onEmit: () => this.emit(),
				onSyncSnapshotOnly: () => {
					this.snapshot = this.buildSnapshot();
				},
				onSetSuppressStateEmit: (suppress) => {
					this.suppressStateEmit = suppress;
				},
				isDisposed: () => this.disposed,
			},
			EMPTY_CATALOG,
		);
		this.dispatchEnv = ruleDispatcher.createRuleDispatchEnv({
			cooldownMap: this.cooldownMap,
			lastPickedRuleIdByTrigger: this.lastPickedRuleIdByTrigger,
			stateStore: this.stateStore,
			session: this.session,
			rng: this.rng,
			startRule: this.startRule.bind(this),
			getRules: () => this.rules,
			getExternalLocked: () => this.externalLocked,
			getAiChatEnabled: () => this.aiChatEnabled,
		});
		this.unsubscribeStateStore = this.stateStore.subscribe(() => {
			if (!this.disposed && !this.suppressStateEmit) {
				this.emit();
			}
		});
		this.snapshot = this.buildSnapshot();
	}

	private buildSnapshot(): PetRuleRuntimeSnapshot {
		const stateSnap = this.stateStore.getSnapshot();
		return {
			versionTag: this.versionTag,
			stateVars: stateSnap.specs,
			stateValues: stateSnap.values,
			equippedSlots: stateSnap.equipped,
			rules: this.rules,
			activeExecution: this.session.getExecution(),
			activeTriggerType: this.session.getTriggerType(),
			activeStateBinding: this.session.getStateBinding(),
			activeAiTriggerState: this.session.getAiTriggerState(),
			activeStepResolution: this.session.getStepResolution(),
			activeStepFallbackProps: this.session.getStepFallbackProps(),
			activeInteractive: this.session.getInteractiveSnapshot(),
			activeMove: this.session.getMoveSnapshot(),
			aiChatEnabled: this.aiChatEnabled,
			conversationBusy: this.conversationBusy,
			externalLocked: this.externalLocked,
		};
	}

	private emit(): void {
		this.snapshot = this.buildSnapshot();
		for (const listener of this.listeners) {
			listener(this.snapshot);
		}
	}

	subscribe(listener: PetRuleRuntimeListener): () => void {
		if (this.disposed) {
			return () => {};
		}
		this.listeners.add(listener);
		return () => {
			this.listeners.delete(listener);
		};
	}

	getSnapshot(): PetRuleRuntimeSnapshot {
		return this.snapshot;
	}

	getStateStore(): PetLocalStateStore {
		return this.stateStore;
	}

	getPointerGestureHub(): PetPointerGestureHub {
		return this.pointerGestureHub;
	}

	registerPointerGestureSensor(sensor: PetPointerGestureSensor): void {
		if (!this.disposed) {
			this.pointerGestureHub.registerSensor(sensor);
		}
	}

	dispose(): void {
		if (this.disposed) {
			return;
		}
		this.disposed = true;
		this.unsubscribeStateStore();
		this.session.dispose();
		this.pointerGestureHub.reset();
		this.lastPickedRuleIdByTrigger.clear();
		this.listeners.clear();
		this.snapshot = this.buildSnapshot();
	}

	isPostPerformanceGuardActive(nowMs?: number): boolean {
		return this.session.isInPostPerformanceGuard(nowMs ?? this.clock());
	}

	canAcceptActivePoke(): boolean {
		return !this.disposed && !this.externalLocked && this.session.canPreempt("poke");
	}

	setExternalLock(locked: boolean): void {
		if (this.disposed || this.externalLocked === locked) {
			return;
		}
		this.externalLocked = locked;
		if (locked) {
			this.pointerGestureHub.reset();
		}
		this.emit();
	}

	setRuleBundle(bundle: PetRuleBundleInput): boolean {
		if (this.disposed) {
			return false;
		}
		const cleanTag = bundle.versionTag?.trim() ?? "";
		if (cleanTag.length > 0 && cleanTag === this.versionTag && this.rulesSynced) {
			return false;
		}
		this.rules = [...bundle.rules];
		this.versionTag = cleanTag;
		this.rulesSynced = true;
		this.pointerGestureHub.syncRules(this.rules);
		this.lastPickedRuleIdByTrigger.clear();
		this.suppressStateEmit = true;
		try {
			this.stateStore.syncSpecs(bundle.stateVars ?? [], this.clock());
		} finally {
			this.suppressStateEmit = false;
		}
		this.emit();
		return true;
	}

	setCatalog(catalog: PetAssetCatalog): void {
		if (!this.disposed && this.session.setCatalog(catalog)) {
			this.emit();
		}
	}

	setAiChatEnabled(enabled: boolean): void {
		if (this.disposed || this.aiChatEnabled === enabled) {
			return;
		}
		this.aiChatEnabled = enabled;
		if (!enabled && this.session.isBoundTo("ai_chat_state")) {
			this.clearActiveRule({ reason: "cleared" });
			return;
		}
		this.emit();
	}

	dismissStateBoundRule(
		triggerType: PetStateBoundTriggerType,
		currentActiveState: string | null,
		nowMs?: number,
		reason: "completed" | "cancelled" = "completed",
		onlyIfBoundState?: string,
	): boolean {
		return this.disposed
			? false
			: this.session.dismissStateBound(
					triggerType,
					currentActiveState,
					nowMs ?? this.clock(),
					reason,
					onlyIfBoundState,
				);
	}

	setConversationBusy(busy: boolean): void {
		if (!this.disposed && this.conversationBusy !== busy) {
			this.conversationBusy = busy;
			this.emit();
		}
	}

	getQuickPanelRules(): PetInteractionRule[] {
		return selectQuickPanelRules(this.rules);
	}

	pruneExpired(nowDate?: Date): boolean {
		return this.disposed ? false : this.stateStore.pruneExpired(nowDate);
	}

	toggleEquipItem(item: PetItemView, nowDate?: Date): boolean {
		return this.disposed ? false : this.stateStore.toggleEquipItem(item, nowDate);
	}

	unequipSlot(slot: PetEquipSlot): boolean {
		return this.disposed ? false : this.stateStore.unequipSlot(slot);
	}

	private startRule(
		rule: PetInteractionRule,
		nowMs: number,
		recordCooldown: boolean,
		forcePreempt = false,
		effectContext?: PetEffectContext,
		applyEffects = true,
		triggerType: PetRuleTriggerType | null = null,
		stateBinding: ActiveStateBinding | null = null,
	): boolean {
		return this.session.start({
			rule,
			nowMs,
			externalLocked: this.externalLocked,
			forcePreempt,
			effectContext,
			applyEffects,
			triggerType,
			stateBinding,
			onRecordCooldown: recordCooldown ? () => this.cooldownMap.set(rule.id, nowMs) : undefined,
		});
	}

	playRuleDirect(
		rule: PetInteractionRule,
		opts?: {
			nowMs?: number;
			recordCooldown?: boolean;
			forcePreempt?: boolean;
			applyEffects?: boolean;
			effectContext?: PetEffectContext;
		},
	): boolean {
		return this.startRule(
			rule,
			opts?.nowMs ?? this.clock(),
			opts?.recordCooldown ?? false,
			opts?.forcePreempt ?? true,
			opts?.effectContext,
			opts?.applyEffects ?? false,
		);
	}

	dispatchTrigger(event: PetRuleTriggerEvent, opts?: DispatchTriggerOptions): boolean {
		return this.disposed
			? false
			: ruleDispatcher.evaluateAndDispatchTrigger(
					this.dispatchEnv,
					event,
					opts?.nowMs ?? this.clock(),
					opts,
				);
	}

	dispatchItemDrop(item: PetItemView, zone: PetConcreteDropZone, nowMs?: number): boolean {
		const t = nowMs ?? this.clock();
		return this.dispatchTrigger(
			{ type: "item_drop", itemId: item.id, itemCategory: item.category, zone },
			{ nowMs: t, effectContext: { droppedItem: item, now: new Date(t) } },
		);
	}

	dispatchItemTease(item: PetItemView, zone: PetConcreteDropZone, nowMs?: number): boolean {
		const t = nowMs ?? this.clock();
		return this.dispatchTrigger(
			{ type: "item_tease", itemId: item.id, itemCategory: item.category, zone },
			{ nowMs: t, effectContext: { droppedItem: item, now: new Date(t) } },
		);
	}

	dispatchRuleById(ruleId: string, opts?: DispatchRuleByIdOptions): boolean {
		return this.disposed
			? false
			: ruleDispatcher.evaluateAndDispatchRuleById(
					this.dispatchEnv,
					ruleId,
					opts?.nowMs ?? this.clock(),
					opts,
				);
	}

	dispatchAiChatState(aiState: PetAiChatState, nowMs?: number): boolean {
		return this.aiChatEnabled
			? this.dispatchTrigger({ type: "ai_chat_state", aiState }, { nowMs: nowMs ?? this.clock() })
			: false;
	}

	dispatchPoke(nowMs?: number): boolean {
		return this.dispatchTrigger({ type: "poke" }, { nowMs: nowMs ?? this.clock() });
	}

	feedInteractiveTap(nowMs?: number): InteractiveTapResult {
		return this.disposed
			? DISPOSED_TAP_RESULT
			: this.session.feedInteractiveTap(nowMs ?? this.clock());
	}

	updateInteractiveChase(
		telemetry: InteractiveChaseTelemetry,
		nowMs?: number,
	): InteractiveStepSnapshot | null {
		return this.disposed || !this.session.updateInteractiveChase(telemetry, nowMs ?? this.clock())
			? null
			: this.snapshot.activeInteractive;
	}

	completeActiveMoveStep(
		moveId: string,
		reason: "completed" | "cancelled" = "completed",
		nowMs?: number,
	): boolean {
		return this.disposed
			? false
			: this.session.completeMoveStep(moveId, reason, nowMs ?? this.clock());
	}

	clearActiveRule(opts?: { reason?: PetRuleClearReason; nowMs?: number }): void {
		if (!this.disposed) {
			this.session.clear(opts?.reason ?? "cleared", opts?.nowMs ?? this.clock());
		}
	}

	tick(nowMs?: number): AdvanceRuleExecutionResult {
		if (this.disposed) {
			return { next: null, stepChanged: false, finished: false };
		}
		const t = nowMs ?? this.clock();
		this.stateStore.pruneExpired(new Date(t));
		return this.session.tick(t);
	}

	feedPointerSample(
		input: Omit<PetPointerSample, "nowMs"> & { nowMs?: number },
	): PetPointerSampleDispatchResult {
		return this.disposed
			? { triggered: false, hits: [], ruleTriggered: false }
			: ruleDispatcher.evaluatePointerSample(this.dispatchEnv, this.pointerGestureHub, {
					...input,
					nowMs: input.nowMs ?? this.clock(),
				});
	}

	checkScheduleTick(date: Date): boolean {
		return this.disposed ? false : this.scheduleDriver.runScheduleTick(this.dispatchEnv, date);
	}

	triggerHolidayIfReady(date: Date, stageReady: boolean): boolean {
		return (
			!this.disposed &&
			this.scheduleDriver.runHolidayCheck(this.dispatchEnv, date, stageReady, this.rulesSynced)
		);
	}
}
