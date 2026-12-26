import {
	PET_TRIGGER_DEFAULTS,
	type PetInteractiveMode,
	type PetRuleStep,
	type PetRuleStepKind,
} from "@muxiaokui/shared";
import {
	type EditorRule,
	type EditorStep,
	type RulePresetKind,
	nextUid,
} from "../ruleEditorTypes.ts";
import {
	adaptInteractiveConfigForMode,
	createDefaultInteractiveConfig,
} from "../ruleSteps/interactiveStepTemplates.ts";
import {
	createDefaultMoveStepWithUid,
	normalizeMoveConfigForWire,
} from "../ruleSteps/moveStepTemplates.ts";
import { createDefaultTrigger, createEditorTrigger } from "../ruleTriggers/triggerCatalog.ts";

export type StepAccompanimentOverrides = Partial<
	Omit<PetRuleStep, "kind" | "durationMs" | "durationMode" | "quickAction" | "interactive" | "move">
>;

export function copyStepAccompaniments(step: PetRuleStep, uid: string) {
	return {
		_uid: uid,
		performanceId: step.performanceId,
		equipItemIds: step.equipItemIds ? [...step.equipItemIds] : undefined,
		voiceSlot: step.voiceSlot,
		bubbleText: step.bubbleText,
	};
}

export function createDefaultStep(overrides?: Partial<PetRuleStep>): EditorStep {
	return {
		_uid: nextUid("step"),
		kind: "perform",
		durationMs: 2500,
		...overrides,
		interactive: undefined,
		move: undefined,
	};
}

export function createDefaultInteractiveStep(
	mode: PetInteractiveMode = "tap_accelerate",
	overrides?: StepAccompanimentOverrides,
): EditorStep {
	return {
		_uid: nextUid("step"),
		kind: "interactive",
		...overrides,
		interactive: createDefaultInteractiveConfig(mode),
	};
}

export function createDefaultMoveStep(
	mode: "horizontal" | "plane_2d" = "horizontal",
	overrides?: StepAccompanimentOverrides,
): EditorStep {
	return createDefaultMoveStepWithUid(nextUid("step"), mode, overrides);
}

export function switchEditorStepKind(step: EditorStep, nextKind: PetRuleStepKind): EditorStep {
	if (step.kind === nextKind) {
		return step;
	}
	const shared = copyStepAccompaniments(step, step._uid);
	if (nextKind === "interactive") {
		return {
			...shared,
			kind: "interactive",
			interactive: step.interactive
				? adaptInteractiveConfigForMode(step.interactive, step.interactive.mode)
				: createDefaultInteractiveConfig("tap_accelerate"),
		};
	}
	if (nextKind === "move") {
		return { ...shared, kind: "move", move: normalizeMoveConfigForWire(step.move) };
	}
	return {
		...shared,
		kind: "perform",
		durationMs:
			step.durationMs != null && Number.isFinite(step.durationMs) && step.durationMs >= 200
				? Math.round(step.durationMs)
				: 2500,
	};
}

export function generateUniqueRuleSlug(base: string, existingIds: ReadonlySet<string>): string {
	const cleanBase =
		base
			.toLowerCase()
			.replace(/[^a-z0-9_-]+/g, "-")
			.replace(/^[^a-z0-9]+/, "")
			.slice(0, 48) || "rule";
	if (!existingIds.has(cleanBase)) {
		return cleanBase;
	}
	for (let i = 1; i <= 999; i++) {
		const candidate = `${cleanBase}-${i}`;
		if (!existingIds.has(candidate)) {
			return candidate;
		}
	}
	return `${cleanBase}-${Date.now().toString(36)}`;
}

export function buildPresetRule(
	preset: RulePresetKind,
	existingIds: ReadonlySet<string>,
	currentCount: number,
): EditorRule {
	if (preset === "item_drop") {
		return {
			_uid: nextUid("rule"),
			id: generateUniqueRuleSlug("drop-item-show", existingIds),
			name: "拖放物品互动彩蛋",
			enabled: true,
			cooldownMs: 2000,
			weight: 70,
			triggers: [
				createEditorTrigger({ type: "item_drop", itemCategory: "headwear", zone: "head" }),
			],
			conditionMode: "all",
			steps: [],
			afterEffects: [
				{ _uid: nextUid("eff"), type: "equip_dropped_item", slot: "head", mode: "manual" },
			],
			afterSteps: [
				createDefaultStep({
					durationMs: 2600,
					bubbleText: "戴上新帽子啦，好看吗～",
				}),
			],
		};
	}
	if (preset === "interactive") {
		return {
			_uid: nextUid("rule"),
			id: generateUniqueRuleSlug("interactive-play", existingIds),
			name: "持续互动玩法模板",
			enabled: true,
			cooldownMs: 1000,
			weight: 100,
			triggers: [createEditorTrigger({ type: "item_drop", itemCategory: "toy", zone: "any" })],
			conditionMode: "all",
			steps: [
				createDefaultInteractiveStep("tap_accelerate", {
					bubbleText: "互动玩法开始啦！连续点我越转越快哦～✨",
				}),
			],
			afterSteps: [
				createDefaultStep({
					durationMs: 3200,
					bubbleText: "玩得好尽兴呀～歇一小会儿吧！",
				}),
			],
		};
	}
	if (preset === "meal") {
		return {
			_uid: nextUid("rule"),
			id: generateUniqueRuleSlug("meal-hungry", existingIds),
			name: "饭点饿了求投喂",
			enabled: true,
			cooldownMs: 60000,
			weight: 60,
			triggers: [
				createEditorTrigger({
					type: "schedule_time",
					times: [...PET_TRIGGER_DEFAULTS.scheduleTimes],
				}),
			],
			conditionMode: "all",
			steps: [
				createDefaultStep({
					durationMs: 4500,
					voiceSlot: "hungry",
					quickAction: { type: "open_inventory", category: "food", label: "🍙 打开食物栏" },
				}),
			],
			afterSteps: [],
		};
	}
	if (preset === "dizzy") {
		return {
			_uid: nextUid("rule"),
			id: generateUniqueRuleSlug("orbit-dizzy", existingIds),
			name: "鼠标绕头转晕三连",
			enabled: true,
			cooldownMs: PET_TRIGGER_DEFAULTS.orbitCooldownMs,
			weight: 80,
			triggers: [
				createEditorTrigger({
					type: "cursor_orbit",
					minTurns: PET_TRIGGER_DEFAULTS.orbitMinTurns,
					windowMs: PET_TRIGGER_DEFAULTS.orbitWindowMs,
				}),
			],
			conditionMode: "all",
			steps: [
				createDefaultStep({ durationMs: 2200, voiceSlot: "dizzy" }),
				createDefaultStep({ durationMs: 2400, bubbleText: "转、转不动了…让我缓两秒…" }),
				createDefaultStep({ durationMs: 1600, bubbleText: "甩甩头清醒过来啦！哼~" }),
			],
			afterSteps: [],
		};
	}
	return {
		_uid: nextUid("rule"),
		id: generateUniqueRuleSlug("custom-rule", existingIds),
		name: `新交互规则 ${currentCount + 1}`,
		enabled: true,
		cooldownMs: 5000,
		weight: 50,
		triggers: [createEditorTrigger(createDefaultTrigger("poke"))],
		conditionMode: "all",
		steps: [
			createDefaultStep({
				durationMs: 2500,
				bubbleText: "唔，戳我干嘛呀~",
			}),
		],
		afterSteps: [],
	};
}

function cloneEditorStep(s: EditorStep): EditorStep {
	return {
		...s,
		_uid: nextUid("step"),
		equipItemIds: s.equipItemIds ? [...s.equipItemIds] : undefined,
		quickAction: s.quickAction ? { ...s.quickAction } : undefined,
		interactive: s.interactive
			? {
					...s.interactive,
					exitConditions: s.interactive.exitConditions.map((c) => ({
						...c,
						_uid: nextUid("exit"),
					})),
				}
			: undefined,
		move: s.move ? { ...s.move } : undefined,
	};
}

export function duplicateEditorRule(
	source: EditorRule,
	existingIds: ReadonlySet<string>,
): EditorRule {
	const copyName = Array.from(`${source.name}（副本）`).slice(0, 80).join("");
	return {
		...source,
		_uid: nextUid("rule"),
		id: generateUniqueRuleSlug(`${source.id}-copy`, existingIds),
		name: copyName,
		triggers: source.triggers.map((t) => ({
			...t,
			_uid: nextUid("trig"),
			times: t.times ? [...t.times] : undefined,
		})),
		conditionMode: source.conditionMode,
		conditions: source.conditions
			? source.conditions.map((c) => ({ ...c, _uid: nextUid("cond") }))
			: undefined,
		steps: source.steps.map(cloneEditorStep),
		afterEffects: source.afterEffects
			? source.afterEffects.map((e) => ({ ...e, _uid: nextUid("eff") }))
			: undefined,
		afterSteps: source.afterSteps.map(cloneEditorStep),
	};
}
