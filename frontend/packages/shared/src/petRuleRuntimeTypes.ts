import type { ActiveStateBinding } from "./petDesktopState.ts";
import type { InteractiveStepSnapshot } from "./petInteractiveStep.ts";
import type {
	PetEffectContext,
	PetEquippedSlotMap,
	PetLocalStateStore,
	PetLocalStorageLike,
} from "./petLocalState.ts";
import type { ActiveMoveStepSnapshot } from "./petMoveStep.ts";
import type {
	MultiRuleOrbitTrackerOptions,
	PetPointerGestureHit,
	PetPointerGestureSensor,
} from "./petPointerGestures.ts";
import type {
	PetAiChatState,
	PetInteractionRule,
	PetRuleTriggerType,
	PetStateVarSpec,
	PetStateVarValue,
} from "./petRuleProtocol.ts";
import type { PetRuleExecutionState } from "./petRuleTimeline.ts";
import type { GracefulPetStepResolution } from "./petStepAssets.ts";

export type PetRuleClearReason = "finished" | "preempted" | "cleared";

export interface PetRuleStepAppliedEvent {
	execution: PetRuleExecutionState;
	resolution: GracefulPetStepResolution;
	fallbackPropIds: string[];
	isStepTransition: boolean;
}

export interface PetRuleClearedEvent {
	reason: PetRuleClearReason;
}

export interface PetRuleRuntimeCallbacks {
	onStepApplied?: (event: PetRuleStepAppliedEvent) => void;
	onStopVoiceCue?: () => void;
	onRuleCleared?: (event: PetRuleClearedEvent) => void;
}

export interface PetRuleRuntimeOptions {
	clock?: () => number;
	rng?: () => number;
	orbitOptions?: MultiRuleOrbitTrackerOptions;
	pointerSensors?: readonly PetPointerGestureSensor[];
	localStateStore?: PetLocalStateStore;
	storage?: PetLocalStorageLike | null;
	storageKey?: string;
	aiChatEnabled?: boolean;
	callbacks?: PetRuleRuntimeCallbacks;
}

export interface DispatchTriggerOptions {
	nowMs?: number;
	ignoreCooldown?: boolean;
	excludeRuleIds?: ReadonlySet<string>;
	effectContext?: PetEffectContext;
}

export interface DispatchRuleByIdOptions {
	nowMs?: number;
	ignoreCooldown?: boolean;
	ignoreConditions?: boolean;
	forcePreempt?: boolean;
	effectContext?: PetEffectContext;
}

export interface PetRuleBundleInput {
	stateVars?: readonly PetStateVarSpec[];
	rules: readonly PetInteractionRule[];
	versionTag?: string;
}

export interface PetPointerSampleDispatchResult {
	triggered: boolean;
	hits: readonly PetPointerGestureHit[];
	ruleTriggered: boolean;
}

export interface PetRuleRuntimeSnapshot {
	versionTag: string;
	stateVars: readonly PetStateVarSpec[];
	stateValues: Readonly<Record<string, PetStateVarValue>>;
	equippedSlots: Readonly<PetEquippedSlotMap>;
	rules: readonly PetInteractionRule[];
	activeExecution: PetRuleExecutionState | null;
	readonly activeTriggerType: PetRuleTriggerType | null;
	readonly activeStateBinding: ActiveStateBinding | null;
	readonly activeAiTriggerState: PetAiChatState | null;
	activeStepResolution: GracefulPetStepResolution | null;
	activeStepFallbackProps: readonly string[];
	activeInteractive: InteractiveStepSnapshot | null;
	activeMove: ActiveMoveStepSnapshot | null;
	aiChatEnabled: boolean;
	conversationBusy: boolean;
	externalLocked: boolean;
}

export type PetRuleRuntimeListener = (snapshot: PetRuleRuntimeSnapshot) => void;
