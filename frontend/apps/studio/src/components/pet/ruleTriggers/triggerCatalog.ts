import {
	DEFAULT_BUILTIN_ITEM_CATEGORIES,
	PET_TRIGGER_DEFAULTS,
	PET_TRIGGER_SPECS,
	type PetAiChatState,
	type PetDropZone,
	type PetInteractionRule,
	type PetItemCategory,
	type PetItemCategorySpec,
	type PetItemView,
	type PetRuleTrigger,
	type PetRuleTriggerType,
	createDefaultPetTrigger,
	normalizePetTriggerForWire,
} from "@muxiaokui/shared";
import {
	type EditorRule,
	type EditorTrigger,
	type RuleCategoryFilter,
	type TriggerGroupKey,
	nextUid,
} from "../ruleEditorTypes.ts";
import {
	DESKTOP_STATE_TRIGGER_OPTION,
	formatDesktopStateLabel,
} from "../ruleSteps/desktopStateTemplates.ts";

export interface TriggerOptionMeta {
	readonly type: PetRuleTriggerType;
	readonly group: TriggerGroupKey;
	readonly label: string;
	readonly shortLabel: string;
}

export const TRIGGER_OPTIONS: readonly TriggerOptionMeta[] = [
	{ type: "item_drop", group: "item", label: "拖放物品到角色身上时", shortLabel: "拖放物品" },
	{ type: "item_tease", group: "item", label: "拿物品晃一晃又拿走时", shortLabel: "晃物逗弄" },
	{ type: "poke", group: "gesture", label: "鼠标戳一戳角色", shortLabel: "戳一戳" },
	{ type: "cursor_orbit", group: "gesture", label: "鼠标绕头转圈时", shortLabel: "绕头转圈" },
	{ type: "hover_duration", group: "gesture", label: "鼠标停留在角色上时", shortLabel: "鼠标停留" },
	{
		type: "manual_play",
		group: "gesture",
		label: "手动点击快捷演出按钮时",
		shortLabel: "快捷按钮",
	},
	{
		type: "idle_interval",
		group: "schedule",
		label: "无操作发呆一段时间后",
		shortLabel: "发呆剧场",
	},
	{
		type: "schedule_time",
		group: "schedule",
		label: "每天固定时间点（如饭点）",
		shortLabel: "每日定时",
	},
	{ type: "holiday_date", group: "schedule", label: "公历或农历节日当天", shortLabel: "节日换帽" },
	{
		type: "ai_chat_state",
		group: "ai",
		label: "AI 思考 / 说话 / 倾听（仅开启 AI 对话生效）",
		shortLabel: "AI 联动",
	},
	DESKTOP_STATE_TRIGGER_OPTION,
];

export const TRIGGER_GROUPS: readonly { key: TriggerGroupKey; label: string }[] = [
	{ key: "item", label: "物品互动" },
	{ key: "gesture", label: "手势与点播" },
	{ key: "schedule", label: "时间与节日" },
	{ key: "ai", label: "桌面状态与 AI 对话联动" },
];

export const RULE_FILTER_OPTIONS: readonly { key: RuleCategoryFilter; label: string }[] = [
	{ key: "all", label: "全部" },
	{ key: "item", label: "物品互动" },
	{ key: "gesture", label: "手势与点播" },
	{ key: "schedule", label: "时间与节日" },
	{ key: "ai", label: "状态与 AI" },
	{ key: "interactive", label: "持续玩法" },
];

export const ITEM_CATEGORY_OPTIONS: readonly { value: "" | PetItemCategory; label: string }[] = [
	{ value: "", label: "不限分类" },
	{ value: "headwear", label: "头饰" },
	{ value: "food", label: "食物" },
	{ value: "toy", label: "玩具" },
];

export function buildItemCategoryOptions(
	categories?: readonly PetItemCategorySpec[],
	includeAny = true,
): { value: "" | PetItemCategory; label: string }[] {
	const list = categories && categories.length > 0 ? categories : DEFAULT_BUILTIN_ITEM_CATEGORIES;
	const out: { value: "" | PetItemCategory; label: string }[] = [];
	if (includeAny) {
		out.push({ value: "", label: "不限分类" });
	}
	for (const c of list) {
		out.push({ value: c.id, label: c.icon ? `${c.icon} ${c.label}` : c.label });
	}
	return out;
}

export const DROP_ZONE_OPTIONS: readonly { value: PetDropZone; label: string }[] = [
	{ value: "any", label: "任意部位" },
	{ value: "head", label: "头顶" },
	{ value: "mouth", label: "嘴边" },
	{ value: "body", label: "身体" },
];

export const AI_CHAT_STATE_OPTIONS: readonly { value: PetAiChatState; label: string }[] = [
	{ value: "thinking", label: "AI 正在思考" },
	{ value: "speaking", label: "AI 正在说话" },
	{ value: "listening", label: "AI 正在倾听" },
];

export function getTriggerGroup(type: PetRuleTriggerType): TriggerGroupKey {
	return PET_TRIGGER_SPECS[type]?.group ?? "gesture";
}

export function ruleHasInteractiveStep(
	rule: Pick<PetInteractionRule, "steps"> | Pick<EditorRule, "steps">,
): boolean {
	return (rule.steps ?? []).some((s) => s.kind === "interactive");
}

export function ruleMatchesFilter(
	rule: Pick<EditorRule, "triggers" | "steps">,
	filter: RuleCategoryFilter,
): boolean {
	if (filter === "all") {
		return true;
	}
	if (filter === "interactive") {
		return ruleHasInteractiveStep(rule);
	}
	return rule.triggers.some((t) => getTriggerGroup(t.type) === filter);
}

export function createDefaultTrigger(type: PetRuleTriggerType): PetRuleTrigger {
	return createDefaultPetTrigger(type);
}

export function normalizeTriggerForWire(trigger: PetRuleTrigger): PetRuleTrigger {
	return normalizePetTriggerForWire(trigger);
}

export function createEditorTrigger(trigger: PetRuleTrigger): EditorTrigger {
	return {
		...normalizeTriggerForWire(trigger),
		_uid: nextUid("trig"),
	};
}

export function getItemTriggerMatchKey(trigger: PetRuleTrigger): string {
	return [
		(trigger.itemId ?? "").trim().toLowerCase(),
		(trigger.itemCategory ?? "").trim().toLowerCase(),
		(trigger.zone ?? "any").trim().toLowerCase(),
	].join("|");
}

function formatItemTriggerTarget(
	trigger: PetRuleTrigger,
	items?: readonly PetItemView[],
	categories?: readonly PetItemCategorySpec[],
): string {
	const zoneLabel =
		DROP_ZONE_OPTIONS.find((z) => z.value === (trigger.zone ?? "any"))?.label ?? "任意部位";
	const parts: string[] = [];
	if (trigger.itemId) {
		const found = items?.find((it) => it.id === trigger.itemId);
		parts.push(`「${found ? found.name : trigger.itemId}」`);
	} else if (trigger.itemCategory) {
		const catSpec = categories?.find((c) => c.id === trigger.itemCategory);
		const cat =
			catSpec?.label ?? ITEM_CATEGORY_OPTIONS.find((c) => c.value === trigger.itemCategory)?.label;
		parts.push(cat ? `${cat}类物品` : trigger.itemCategory);
	}
	const targetText = parts.length > 0 ? parts.join(" ") : "任意物品";
	return `${targetText} → ${zoneLabel}`;
}

export function formatTriggerSummary(
	trigger: PetRuleTrigger,
	items?: readonly PetItemView[],
	categories?: readonly PetItemCategorySpec[],
): string {
	switch (trigger.type) {
		case "item_drop":
		case "item_tease": {
			const verb = trigger.type === "item_drop" ? "拖放" : "晃逗";
			return `${verb}${formatItemTriggerTarget(trigger, items, categories)}`;
		}
		case "poke":
			return "鼠标戳一戳角色";
		case "cursor_orbit": {
			const winMs =
				trigger.windowMs && trigger.windowMs > 0
					? trigger.windowMs
					: PET_TRIGGER_DEFAULTS.orbitWindowMs;
			const minTurns = trigger.minTurns ?? PET_TRIGGER_DEFAULTS.orbitMinTurns;
			return `鼠标绕头 ${minTurns} 圈以上（${Number((winMs / 1000).toFixed(2))} 秒内）`;
		}
		case "hover_duration":
			return `鼠标停留超过 ${Number(((trigger.minMs ?? PET_TRIGGER_DEFAULTS.hoverMinMs) / 1000).toFixed(2))} 秒`;
		case "idle_interval":
			return `无操作每 ${Number(((trigger.intervalMs ?? PET_TRIGGER_DEFAULTS.idleIntervalMs) / 1000).toFixed(2))} 秒触发`;
		case "schedule_time": {
			const list = trigger.times ?? [];
			return list.length > 0 ? `每天 ${list.join(" / ")}` : "每日定时（未设时间）";
		}
		case "holiday_date":
			return `${trigger.calendar?.trim().toLowerCase() === "lunar" ? "农历" : "公历"} ${trigger.month ?? 1}月${trigger.day ?? 1}日`;
		case "manual_play": {
			const label = trigger.panelLabel?.trim();
			return label ? `互动面板按钮「${label}」` : "互动面板快捷按钮";
		}
		case "ai_chat_state": {
			const label =
				AI_CHAT_STATE_OPTIONS.find((o) => o.value === trigger.aiState)?.label ??
				trigger.aiState ??
				"AI 对话状态";
			return `${label}（仅开启 AI 生效）`;
		}
		case "desktop_state":
			return formatDesktopStateLabel(trigger.desktopState);
	}
}

/**
 * Formats a rule's OR trigger list into concise Chinese, automatically folding paired
 * `item_drop` + `item_tease` entries with identical item/zone filters into "拖放或晃逗".
 */
export function formatRuleTriggersSummary(
	triggers: readonly PetRuleTrigger[],
	items?: readonly PetItemView[],
	categories?: readonly PetItemCategorySpec[],
): string {
	if (!Array.isArray(triggers) || triggers.length === 0) {
		return "未配置触发来源";
	}
	const consumed = new Set<number>();
	const parts: string[] = [];
	for (let i = 0; i < triggers.length; i++) {
		if (consumed.has(i)) {
			continue;
		}
		const t = triggers[i];
		if (t.type === "item_drop" || t.type === "item_tease") {
			const opposite = t.type === "item_drop" ? "item_tease" : "item_drop";
			const key = getItemTriggerMatchKey(t);
			let pairIdx = -1;
			for (let j = i + 1; j < triggers.length; j++) {
				if (
					!consumed.has(j) &&
					triggers[j].type === opposite &&
					getItemTriggerMatchKey(triggers[j]) === key
				) {
					pairIdx = j;
					break;
				}
			}
			if (pairIdx >= 0) {
				consumed.add(pairIdx);
				parts.push(`拖放或晃逗${formatItemTriggerTarget(t, items, categories)}`);
				continue;
			}
		}
		parts.push(formatTriggerSummary(t, items, categories));
	}
	return parts.join(" 或 ");
}
