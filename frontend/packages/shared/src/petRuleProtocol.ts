import type { PetAssetFrameView } from "./petAnimationProtocol.ts";
import type { PetDesktopState, PetRuleStepDurationMode } from "./petDesktopState.ts";
import type { PetMoveStepConfig } from "./petMoveStep.ts";
import type { Live2DDisplayConfig } from "./protocol.ts";

export type PetSyncEventType =
	| "live2d_display_preview"
	| "live2d_updated"
	| "pet_assets_updated"
	| "runtime_changed"
	| "companion_state_changed"
	| "minigames_updated"
	| "app_update_changed";

export interface PetSyncEvent {
	type: PetSyncEventType;
	modelId?: string;
	display?: Live2DDisplayConfig;
	timestampMs: number;
}

export type PetBuiltinItemCategory = "headwear" | "food" | "toy";
export type PetItemCategory = string;
export type PetEquipSlot = "head" | "face" | "back" | "left_hand" | "right_hand";
export type PetDropZone = "head" | "mouth" | "body" | "any";
export type PetConcreteDropZone = Exclude<PetDropZone, "any">;

export interface PetItemCategorySpec {
	id: string;
	label: string;
	icon: string;
	builtin?: boolean;
}

export const DEFAULT_BUILTIN_ITEM_CATEGORIES: readonly PetItemCategorySpec[] = [
	{ id: "headwear", label: "头饰", icon: "🎀", builtin: true },
	{ id: "food", label: "食物", icon: "🍙", builtin: true },
	{ id: "toy", label: "玩具", icon: "🪁", builtin: true },
];

export interface UpdatePetItemCategoriesRequest {
	categories: PetItemCategorySpec[];
}

export interface PetItemAnchor {
	offsetX: number;
	offsetY: number;
	scale: number;
	rotation: number;
}

export interface PetItemEquippable {
	slot: PetEquipSlot;
	anchor: PetItemAnchor;
}

export interface PetItemView {
	id: string;
	name: string;
	description: string;
	builtin: boolean;
	enabled: boolean;
	category: PetItemCategory;
	draggable: boolean;
	preferredZone: PetDropZone;
	inventoryOrder: number;
	equippable?: PetItemEquippable;
	fps: number;
	frameCount: number;
	frames: PetAssetFrameView[];
	versionTag: string;
}

export interface PetItemListResponse {
	petAssetsDir: string;
	categories?: PetItemCategorySpec[];
	items: PetItemView[];
}

export interface UpdatePetItemRequest {
	name?: string;
	description?: string;
	enabled?: boolean;
	category?: PetItemCategory;
	draggable?: boolean;
	preferredZone?: PetDropZone;
	inventoryOrder?: number;
	equippable?: PetItemEquippable;
	clearEquippable?: boolean;
	fps?: number;
}

export type PetStateVarType = "number" | "boolean" | "string";
export type PetStateVarValue = number | boolean | string;

export interface PetStateVarHud {
	category: PetItemCategory;
	icon: string;
	fullFlagKey?: string;
	fullPromptText?: string;
}

export interface PetStateVarSpec {
	key: string;
	label: string;
	type: PetStateVarType;
	defaultValue: PetStateVarValue;
	min?: number;
	max?: number;
	persist?: boolean;
	decayAfterMs?: number;
	hud?: PetStateVarHud;
}

export type PetRuleConditionMode = "all" | "any";
export type PetRuleStepKind = "perform" | "interactive" | "move";
export type PetInteractiveMode = "tap_accelerate" | "timed_performance" | "cursor_chase";
export type PetInteractiveExitMode = "any" | "all";
export type PetInteractiveLocalMetric = "elapsed_sec" | "tap_count" | "energy" | "catch_count";

export interface PetInteractiveExitCondition {
	metric: PetInteractiveLocalMetric;
	op: "gte";
	value: number;
}

export interface PetInteractiveStepConfig {
	mode: PetInteractiveMode;
	exitMode?: PetInteractiveExitMode;
	exitConditions: PetInteractiveExitCondition[];
	baseFps?: number;
	maxFps?: number;
	tapBoost?: number;
	decayPerSec?: number;
	allowTapCombo?: boolean;
	chaseSpeedPx?: number;
	catchRadiusPx?: number;
	cursorItemId?: string;
}

export type PetRuleConditionOp = "eq" | "neq" | "gte" | "lte" | "gt" | "lt";

export interface PetRuleCondition {
	varKey: string;
	op: PetRuleConditionOp;
	value: PetStateVarValue;
}

export type PetEquipMode = "manual" | "day";

export type PetRuleEffect =
	| { type: "set_var"; varKey: string; value: PetStateVarValue }
	| { type: "inc_var"; varKey: string; delta: number }
	| { type: "reset_var"; varKey: string }
	| { type: "equip_dropped_item"; slot?: PetEquipSlot; mode?: PetEquipMode }
	| { type: "equip_item"; slot: PetEquipSlot; itemId: string; mode?: PetEquipMode }
	| { type: "unequip_slot"; slot: PetEquipSlot };

export type PetAiChatState = "thinking" | "speaking" | "listening";

export type PetRuleTriggerType =
	| "item_drop"
	| "item_tease"
	| "cursor_orbit"
	| "poke"
	| "hover_duration"
	| "manual_play"
	| "idle_interval"
	| "schedule_time"
	| "holiday_date"
	| "ai_chat_state"
	| "desktop_state";

export type PetQuickAction =
	| { type: "open_inventory"; category?: PetItemCategory; label: string }
	| { type: "trigger_rule"; ruleId: string; label: string }
	| { type: "dismiss"; label: string };

export interface PetRuleTrigger {
	type: PetRuleTriggerType;
	itemId?: string;
	itemCategory?: PetItemCategory;
	zone?: PetDropZone;
	windowMs?: number;
	minTurns?: number;
	minMs?: number;
	intervalMs?: number;
	times?: string[];
	calendar?: "gregorian" | "lunar";
	month?: number;
	day?: number;
	panelLabel?: string;
	panelIcon?: string;
	aiState?: PetAiChatState;
	desktopState?: PetDesktopState;
}

export interface PetRuleStep {
	kind?: PetRuleStepKind;
	durationMs?: number;
	durationMode?: PetRuleStepDurationMode;
	performanceId?: string;
	equipItemIds?: string[];
	voiceSlot?: string;
	bubbleText?: string;
	quickAction?: PetQuickAction;
	interactive?: PetInteractiveStepConfig;
	move?: PetMoveStepConfig;
}

export interface PetInteractionRule {
	id: string;
	name: string;
	enabled: boolean;
	cooldownMs: number;
	weight: number;
	triggers: PetRuleTrigger[];
	conditionMode?: PetRuleConditionMode;
	conditions?: PetRuleCondition[];
	steps?: PetRuleStep[];
	afterEffects?: PetRuleEffect[];
	afterSteps?: PetRuleStep[];
}

export interface PetRuleListResponse {
	versionTag: string;
	stateVars: PetStateVarSpec[];
	rules: PetInteractionRule[];
}

export interface UpdatePetRulesRequest {
	stateVars: PetStateVarSpec[];
	rules: PetInteractionRule[];
}
