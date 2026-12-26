import type {
	PetInteractionRule,
	PetInteractiveExitCondition,
	PetInteractiveExitMode,
	PetInteractiveStepConfig,
	PetRuleCondition,
	PetRuleConditionMode,
	PetRuleEffect,
	PetRuleStep,
	PetRuleStepKind,
	PetRuleTrigger,
	PetStateVarSpec,
	PetTriggerGroupKey,
} from "@muxiaokui/shared";

export interface EditorStateVar extends PetStateVarSpec {
	_uid: string;
}

export interface EditorTrigger extends PetRuleTrigger {
	_uid: string;
}

export interface EditorCondition extends PetRuleCondition {
	_uid: string;
}

export type EditorEffect = PetRuleEffect & {
	_uid: string;
};

export interface EditorInteractiveExitCondition extends PetInteractiveExitCondition {
	_uid: string;
}

export interface EditorInteractiveStepConfig
	extends Omit<PetInteractiveStepConfig, "exitConditions"> {
	exitMode: PetInteractiveExitMode;
	exitConditions: EditorInteractiveExitCondition[];
}

export interface EditorStep extends Omit<PetRuleStep, "interactive"> {
	_uid: string;
	kind: PetRuleStepKind;
	interactive?: EditorInteractiveStepConfig;
}

export interface EditorRule
	extends Omit<
		PetInteractionRule,
		"triggers" | "conditionMode" | "conditions" | "steps" | "afterEffects" | "afterSteps"
	> {
	_uid: string;
	triggers: EditorTrigger[];
	conditionMode: PetRuleConditionMode;
	conditions?: EditorCondition[];
	steps: EditorStep[];
	afterEffects?: EditorEffect[];
	afterSteps: EditorStep[];
}

export type TriggerGroupKey = PetTriggerGroupKey;
export type RuleCategoryFilter = "all" | TriggerGroupKey | "interactive";
export type RulePresetKind = "blank" | "item_drop" | "interactive" | "meal" | "dizzy";

let uidCounter = 1;
export function nextUid(prefix: string): string {
	uidCounter += 1;
	return `${prefix}-${uidCounter}`;
}
