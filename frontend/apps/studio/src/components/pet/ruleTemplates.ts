import {
	type Live2DModelLabels,
	MAX_RULE_STEP_EQUIP_ITEMS,
	type PetEquipSlot,
	type PetInteractionRule,
	type PetInteractiveStepConfig,
	type PetQuickAction,
	type PetRuleCondition,
	type PetRuleConditionOp,
	type PetRuleEffect,
	type PetRuleStep,
	type PetStateVarSpec,
	formatExpressionLabel,
	formatMotionGroupLabel,
} from "@muxiaokui/shared";
import {
	type EditorRule,
	type EditorStateVar,
	type EditorStep,
	nextUid,
} from "./ruleEditorTypes.ts";
import { copyStepAccompaniments } from "./ruleEngine/rulePresets.ts";
import {
	createDefaultInteractiveConfig,
	normalizeInteractiveConfigForWire,
	toEditorInteractiveConfig,
} from "./ruleSteps/interactiveStepTemplates.ts";
import { normalizeMoveConfigForWire } from "./ruleSteps/moveStepTemplates.ts";
import { createDefaultTrigger, normalizeTriggerForWire } from "./ruleTriggers/triggerCatalog.ts";

export * from "./ruleEditorTypes.ts";
export * from "./ruleTriggers/triggerCatalog.ts";
export * from "./ruleSteps/interactiveStepTemplates.ts";
export {
	buildPresetRule,
	createDefaultInteractiveStep,
	createDefaultMoveStep,
	createDefaultStep,
	duplicateEditorRule,
	generateUniqueRuleSlug,
	switchEditorStepKind,
} from "./ruleEngine/rulePresets.ts";
export { formatRuleStagesSummary } from "./ruleSteps/desktopStateTemplates.ts";
export { formatExpressionLabel, formatMotionGroupLabel };

export const EQUIP_SLOT_LABELS: Record<PetEquipSlot, string> = {
	head: "头顶",
	face: "脸部",
	back: "背部",
	left_hand: "左手",
	right_hand: "右手",
};

export const CONDITION_OP_OPTIONS: readonly { value: PetRuleConditionOp; label: string }[] = [
	{ value: "eq", label: "等于 (=)" },
	{ value: "neq", label: "不等于 (≠)" },
	{ value: "gte", label: "大于等于 (≥)" },
	{ value: "lte", label: "小于等于 (≤)" },
	{ value: "gt", label: "大于 (>)" },
	{ value: "lt", label: "小于 (<)" },
];

export const QUICK_ACTION_TYPE_OPTIONS: readonly {
	type: "" | PetQuickAction["type"];
	label: string;
	defaultLabel: string;
}[] = [
	{ type: "", label: "不显示按钮", defaultLabel: "" },
	{ type: "open_inventory", label: "打开桌宠物品栏", defaultLabel: "🎒 打开物品栏" },
	{ type: "trigger_rule", label: "触发另一条规则", defaultLabel: "✨ 一起玩" },
	{ type: "dismiss", label: "收起气泡 / 结束当前剧场", defaultLabel: "👋 叫醒她" },
];

export function toEditorStateVars(vars: readonly PetStateVarSpec[]): EditorStateVar[] {
	return vars.map((sv) => ({
		...sv,
		_uid: nextUid("sv"),
		hud: sv.hud ? { ...sv.hud } : undefined,
	}));
}

export function stripEditorStateVar(sv: EditorStateVar): PetStateVarSpec {
	const { _uid: _ignored, ...rest } = sv;
	return normalizeStateVarForWire(rest);
}

function toEditorStep(s: PetRuleStep, allowInteractive: boolean): EditorStep {
	const shared = copyStepAccompaniments(s, nextUid("step"));
	if (allowInteractive && s.kind === "interactive") {
		return {
			...shared,
			kind: "interactive",
			interactive: toEditorInteractiveConfig(s.interactive),
		};
	}
	if (s.kind === "move") {
		return { ...shared, kind: "move", move: normalizeMoveConfigForWire(s.move) };
	}
	const untilExit = s.durationMode === "until_state_exit";
	return {
		...shared,
		kind: "perform",
		durationMode: untilExit ? "until_state_exit" : undefined,
		durationMs: untilExit
			? undefined
			: s.durationMs != null && Number.isFinite(s.durationMs)
				? Math.round(s.durationMs)
				: 2500,
		quickAction: s.quickAction ? { ...s.quickAction } : undefined,
	};
}

export function toEditorRules(rules: readonly PetInteractionRule[]): EditorRule[] {
	return rules.map((r) => {
		const rawTriggers =
			Array.isArray(r.triggers) && r.triggers.length > 0
				? r.triggers
				: [createDefaultTrigger("poke")];
		return {
			id: r.id,
			name: r.name,
			enabled: r.enabled,
			cooldownMs: r.cooldownMs,
			weight: r.weight,
			_uid: nextUid("rule"),
			triggers: rawTriggers.map((t) => ({
				...normalizeTriggerForWire(t),
				_uid: nextUid("trig"),
			})),
			conditionMode: r.conditionMode === "any" ? "any" : "all",
			conditions: Array.isArray(r.conditions)
				? r.conditions.map((c) => ({ ...c, _uid: nextUid("cond") }))
				: undefined,
			steps: Array.isArray(r.steps) ? r.steps.map((s) => toEditorStep(s, true)) : [],
			afterEffects: Array.isArray(r.afterEffects)
				? r.afterEffects.map((e) => ({ ...e, _uid: nextUid("eff") }))
				: undefined,
			afterSteps: Array.isArray(r.afterSteps)
				? r.afterSteps.map((s) => toEditorStep(s, false))
				: [],
		};
	});
}

function normalizeQuickActionForWire(qa?: PetQuickAction): PetQuickAction | undefined {
	if (!qa) {
		return undefined;
	}
	const label = qa.label.trim();
	switch (qa.type) {
		case "open_inventory":
			return {
				type: "open_inventory",
				...(qa.category ? { category: qa.category } : {}),
				label,
			};
		case "trigger_rule":
			return {
				type: "trigger_rule",
				ruleId: (qa.ruleId ?? "").trim(),
				label,
			};
		case "dismiss":
			return { type: "dismiss", label };
	}
}

export function stripEditorStep(
	step: Omit<PetRuleStep, "interactive"> & { interactive?: PetInteractiveStepConfig },
	allowInteractive = true,
): PetRuleStep {
	const isInteractive = allowInteractive && step.kind === "interactive";
	const isMove = step.kind === "move";
	const out: PetRuleStep = isInteractive
		? { kind: "interactive" }
		: isMove
			? { kind: "move" }
			: step.durationMode === "until_state_exit"
				? { kind: "perform", durationMode: "until_state_exit" }
				: { kind: "perform", durationMs: Math.round(step.durationMs ?? 2500) };

	const performanceId = step.performanceId?.trim();
	if (performanceId) {
		out.performanceId = performanceId;
	}
	const equipItemIds = (step.equipItemIds ?? [])
		.map((id) => id.trim())
		.filter((id, idx, arr) => id.length > 0 && arr.indexOf(id) === idx)
		.slice(0, MAX_RULE_STEP_EQUIP_ITEMS);
	if (equipItemIds.length > 0) {
		out.equipItemIds = equipItemIds;
	}
	const voiceSlot = step.voiceSlot?.trim();
	if (voiceSlot) {
		out.voiceSlot = voiceSlot;
	}
	const bubbleText = step.bubbleText?.trim();
	if (bubbleText) {
		out.bubbleText = bubbleText;
	}

	if (isInteractive) {
		out.interactive = normalizeInteractiveConfigForWire(
			step.interactive ?? createDefaultInteractiveConfig("tap_accelerate"),
		);
	} else if (isMove) {
		out.move = normalizeMoveConfigForWire(step.move);
	} else {
		const quickAction = normalizeQuickActionForWire(step.quickAction);
		if (quickAction) {
			out.quickAction = quickAction;
		}
	}
	return out;
}

function normalizeConditionForWire(c: PetRuleCondition): PetRuleCondition {
	return {
		varKey: c.varKey.trim(),
		op: c.op,
		value: typeof c.value === "string" ? c.value.trim() : c.value,
	};
}

function normalizeEffectForWire(e: PetRuleEffect): PetRuleEffect {
	switch (e.type) {
		case "set_var":
			return {
				type: "set_var",
				varKey: e.varKey.trim(),
				value: typeof e.value === "string" ? e.value.trim() : e.value,
			};
		case "inc_var":
			return {
				type: "inc_var",
				varKey: e.varKey.trim(),
				delta: Number.isFinite(e.delta) ? e.delta : 1,
			};
		case "reset_var":
			return { type: "reset_var", varKey: e.varKey.trim() };
		case "equip_dropped_item":
			return {
				type: "equip_dropped_item",
				...(e.slot ? { slot: e.slot } : {}),
				...(e.mode ? { mode: e.mode } : {}),
			};
		case "equip_item":
			return {
				type: "equip_item",
				slot: e.slot,
				itemId: e.itemId.trim(),
				...(e.mode ? { mode: e.mode } : {}),
			};
		case "unequip_slot":
			return { type: "unequip_slot", slot: e.slot };
	}
}

export function normalizeStateVarForWire(sv: PetStateVarSpec): PetStateVarSpec {
	const out: PetStateVarSpec = {
		key: sv.key.trim(),
		label: sv.label.trim(),
		type: sv.type,
		defaultValue:
			sv.type === "number"
				? Number.isFinite(Number(sv.defaultValue))
					? Number(sv.defaultValue)
					: 0
				: sv.type === "boolean"
					? Boolean(sv.defaultValue)
					: String(sv.defaultValue ?? "").trim(),
	};
	if (sv.type === "number") {
		if (sv.min != null && Number.isFinite(sv.min)) {
			out.min = sv.min;
		}
		if (sv.max != null && Number.isFinite(sv.max)) {
			out.max = sv.max;
		}
	}
	if (sv.persist) {
		out.persist = true;
	}
	if (sv.decayAfterMs != null && Number.isFinite(sv.decayAfterMs) && sv.decayAfterMs > 0) {
		out.decayAfterMs = Math.round(sv.decayAfterMs);
	}
	if (sv.hud) {
		out.hud = {
			category: sv.hud.category,
			icon: sv.hud.icon.trim() || "✨",
			...(sv.hud.fullFlagKey?.trim() ? { fullFlagKey: sv.hud.fullFlagKey.trim() } : {}),
			...(sv.hud.fullPromptText?.trim() ? { fullPromptText: sv.hud.fullPromptText.trim() } : {}),
		};
	}
	return out;
}

export function stripEditorRule(rule: EditorRule): PetInteractionRule {
	const conditions = (rule.conditions ?? [])
		.map(normalizeConditionForWire)
		.filter((c) => c.varKey.length > 0);
	const steps = rule.steps.map((s) => stripEditorStep(s, true));
	const afterEffects = (rule.afterEffects ?? []).map(normalizeEffectForWire);
	const afterSteps = rule.afterSteps.map((s) => stripEditorStep(s, false));
	return {
		id: rule.id.trim(),
		name: rule.name.trim(),
		enabled: rule.enabled,
		cooldownMs: Math.round(rule.cooldownMs),
		weight: Math.round(rule.weight),
		triggers: rule.triggers.map(normalizeTriggerForWire),
		conditionMode: rule.conditionMode === "any" ? "any" : "all",
		...(conditions.length > 0 ? { conditions } : {}),
		...(steps.length > 0 ? { steps } : {}),
		...(afterEffects.length > 0 ? { afterEffects } : {}),
		...(afterSteps.length > 0 ? { afterSteps } : {}),
	};
}

export function serializeRuleBundleForDirtyCheck(
	stateVars: readonly PetStateVarSpec[],
	rules: readonly PetInteractionRule[],
): string {
	return JSON.stringify({
		stateVars: stateVars.map(normalizeStateVarForWire),
		rules: rules.map((r) => ({
			id: r.id.trim(),
			name: r.name.trim(),
			enabled: r.enabled,
			cooldownMs: Math.round(r.cooldownMs),
			weight: Math.round(r.weight),
			triggers: (Array.isArray(r.triggers) ? r.triggers : []).map(normalizeTriggerForWire),
			conditionMode: r.conditionMode === "any" ? "any" : "all",
			conditions: (r.conditions ?? [])
				.map(normalizeConditionForWire)
				.filter((c) => c.varKey.length > 0),
			steps: (r.steps ?? []).map((s) => stripEditorStep(s, true)),
			afterEffects: (r.afterEffects ?? []).map(normalizeEffectForWire),
			afterSteps: (r.afterSteps ?? []).map((s) => stripEditorStep(s, false)),
		})),
	});
}

export function formatMissingRefNotice(
	ref: string,
	modelLabels?: Live2DModelLabels | null,
): string {
	const sep = ref.indexOf(":");
	const kind = sep >= 0 ? ref.slice(0, sep) : "";
	const id = sep >= 0 ? ref.slice(sep + 1) : ref;
	switch (kind) {
		case "performance":
			return `未找到人物演出「${id}」或素材缺失（桌宠端会自动跳过）`;
		case "expression":
			return `未找到表情「${formatExpressionLabel(id, modelLabels)}」（${id}，桌宠端会自动跳过）`;
		case "motionGroup":
			return `未找到身体动作「${formatMotionGroupLabel(id, modelLabels)}」（${id}，桌宠端会自动跳过）`;
		case "propOverlay":
			return `未找到特效贴纸「${id}」或图片缺失（桌宠端会自动跳过）`;
		case "equipItem":
			return `未找到穿戴物品「${id}」或图片缺失（桌宠端会自动跳过）`;
		case "cursorItem":
			return `未找到跟随鼠标物品「${id}」或图片缺失（桌宠端会自动回退到触发物品）`;
		case "voiceSlot":
			return `关联的配音台词组「${id}」尚未就绪（桌宠端仅显示气泡文案）`;
		default:
			return `关联素材缺失：${ref}（桌宠端会自动跳过）`;
	}
}

export function formatDurationSeconds(ms: number): string {
	return `${(ms / 1000).toFixed(1)} 秒`;
}

export function formatDurationCompact(ms: number): string {
	return `${Number((ms / 1000).toFixed(2))} 秒`;
}

export function humanizeRuleValidationError(raw: string): string {
	return raw
		.replace(/\baiState\b/g, "AI 对话状态")
		.replace(/\bdesktopState\b/g, "桌面物理状态")
		.replace(/\bdurationMode\b/g, "持续方式")
		.replace(/\bperformanceId\b/g, "播放演出")
		.replace(/\bvarKey\b/g, "状态变量键名")
		.replace(/\bconditionMode\b/g, "前置条件组合方式")
		.replace(/\bexitMode\b/g, "结束条件判定方式")
		.replace(/\bdurationMs\b/g, "持续时长")
		.replace(/\bquickAction\b/g, "气泡快捷按钮")
		.replace(/\bruleId\b/g, "目标规则编号")
		.replace(/\ballowTapCombo\b/g, "点击加快招式开关")
		.replace(/\bgregorian\b/g, "公历")
		.replace(/\blunar\b/g, "农历")
		.replace(/\bslug\b/gi, "内部编号")
		.replace(
			/(\d+)\s*~\s*(\d+)\s*(?:ms|毫秒)/gi,
			(_, minNum: string, maxNum: string) =>
				`${Number((Number(minNum) / 1000).toFixed(2))}~${Number((Number(maxNum) / 1000).toFixed(2))} 秒`,
		)
		.replace(
			/(\d+)\s*(?:ms|毫秒)/gi,
			(_, num: string) => `${Number((Number(num) / 1000).toFixed(2))} 秒`,
		);
}
