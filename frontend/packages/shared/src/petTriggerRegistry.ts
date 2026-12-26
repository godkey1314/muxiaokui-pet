import { AMBIENT_TRIGGER_SPECS } from "./petAmbientTriggerSpecs.ts";
import {
	type ActiveStateBinding,
	type PetDesktopState,
	validateDesktopStateTriggerForSave,
} from "./petDesktopState.ts";
import {
	PET_RULE_PANEL_ICON_MAX_RUNES,
	PET_RULE_PANEL_LABEL_MAX_RUNES,
	PET_TRIGGER_DEFAULTS,
	PET_TRIGGER_LIMITS,
	VALID_DROP_ZONES,
	countUnicodeRunes,
	isValidItemCategorySlug,
	isValidRuleSlug,
	normalizeNonEmpty,
	normalizeToken,
	readOptionalString,
} from "./petRuleConstants.ts";
import type {
	PetAiChatState,
	PetConcreteDropZone,
	PetItemCategory,
	PetRuleTrigger,
	PetRuleTriggerType,
} from "./petRuleProtocol.ts";

const ORBIT_TURN_EPSILON = 1e-9;

export type PetTriggerGroupKey = "item" | "gesture" | "schedule" | "ai";

export type PetRuleTriggerEvent =
	| {
			type: "item_drop";
			itemId: string;
			itemCategory: PetItemCategory;
			zone: PetConcreteDropZone;
	  }
	| {
			type: "item_tease";
			itemId: string;
			itemCategory: PetItemCategory;
			zone: PetConcreteDropZone;
	  }
	| { type: "cursor_orbit"; turns: number }
	| { type: "poke" }
	| { type: "hover_duration"; durationMs: number }
	| { type: "idle_interval"; idleMs: number }
	| { type: "schedule_time"; timeHHMM: string }
	| { type: "holiday_date"; date: Date }
	| { type: "ai_chat_state"; aiState: PetAiChatState }
	| { type: "desktop_state"; desktopState: PetDesktopState };

export interface PetTriggerSpec {
	readonly type: PetRuleTriggerType;
	readonly group: PetTriggerGroupKey;
	readonly isUserActive: boolean;
	readonly isPassiveGesture: boolean;
	createDefault(): PetRuleTrigger;
	normalizeForWire(trigger: PetRuleTrigger): PetRuleTrigger;
	validateForSave(prefix: string, trigger: PetRuleTrigger): string | null;
	matches(trigger: PetRuleTrigger, event: PetRuleTriggerEvent): boolean;
	computeSpecificity(trigger: PetRuleTrigger): number;
	resolveStateBinding?(event: PetRuleTriggerEvent): ActiveStateBinding | null;
}

function makeItemTriggerSpec(type: "item_drop" | "item_tease"): PetTriggerSpec {
	return {
		type,
		group: "item",
		isUserActive: true,
		isPassiveGesture: false,
		createDefault: () => ({
			type,
			itemCategory: PET_TRIGGER_DEFAULTS.itemCategory,
			zone: PET_TRIGGER_DEFAULTS.itemZone,
		}),
		normalizeForWire: (t) => {
			const out: PetRuleTrigger = { type };
			const itemId = t.itemId?.trim();
			if (itemId) {
				out.itemId = itemId;
			}
			if (t.itemCategory) {
				out.itemCategory = t.itemCategory;
			}
			if (t.zone) {
				out.zone = t.zone;
			}
			return out;
		},
		validateForSave: (prefix, t) => {
			const itemIdRes = readOptionalString(t.itemId);
			if (!itemIdRes.ok) {
				return `${prefix}的物品 ID 须为字符串`;
			}
			if (itemIdRes.text && !isValidRuleSlug(itemIdRes.text)) {
				return `${prefix}的物品 ID「${t.itemId}」无效`;
			}
			const itemCatRes = readOptionalString(t.itemCategory);
			if (!itemCatRes.ok || (itemCatRes.text && !isValidItemCategorySlug(itemCatRes.text))) {
				return `${prefix}的物品分类「${String(t.itemCategory)}」无效`;
			}
			const zoneRes = readOptionalString(t.zone);
			if (!zoneRes.ok) {
				return `${prefix}的命中区域「${String(t.zone)}」无效`;
			}
			const zone = zoneRes.text || "any";
			if (!VALID_DROP_ZONES.has(zone)) {
				return `${prefix}的命中区域「${String(t.zone)}」无效`;
			}
			return null;
		},
		matches: (trigger, event) => {
			if (event.type !== type) {
				return false;
			}
			const expectedId = normalizeToken(trigger.itemId);
			if (expectedId.length > 0 && expectedId !== normalizeToken(event.itemId)) {
				return false;
			}
			const expectedCat = normalizeToken(trigger.itemCategory);
			if (expectedCat.length > 0 && expectedCat !== normalizeToken(event.itemCategory)) {
				return false;
			}
			const expectedZone = normalizeToken(trigger.zone) || "any";
			return expectedZone === "any" || expectedZone === normalizeToken(event.zone);
		},
		computeSpecificity: (trigger) => {
			let score = 0;
			if (normalizeNonEmpty(trigger.itemId) !== null) {
				score += 4;
			}
			if (normalizeNonEmpty(trigger.itemCategory) !== null) {
				score += 1;
			}
			if (trigger.zone && trigger.zone !== "any") {
				score += 1;
			}
			return score;
		},
	};
}

/**
 * Standardized table-driven registry for all desktop-pet rule trigger types.
 * Adding a new trigger (such as `cursor_shake`) only requires registering its descriptor here.
 */
export const PET_TRIGGER_SPECS: Readonly<Record<PetRuleTriggerType, PetTriggerSpec>> = {
	item_drop: makeItemTriggerSpec("item_drop"),
	item_tease: makeItemTriggerSpec("item_tease"),
	poke: {
		type: "poke",
		group: "gesture",
		isUserActive: true,
		isPassiveGesture: false,
		createDefault: () => ({ type: "poke" }),
		normalizeForWire: () => ({ type: "poke" }),
		validateForSave: (prefix, t) => {
			if (t.windowMs != null && t.windowMs !== 0) {
				return `${prefix}的 poke 触发器不支持 windowMs`;
			}
			return null;
		},
		matches: (_trigger, event) => event.type === "poke",
		computeSpecificity: () => 0,
	},
	cursor_orbit: {
		type: "cursor_orbit",
		group: "gesture",
		isUserActive: true,
		isPassiveGesture: true,
		createDefault: () => ({
			type: "cursor_orbit",
			minTurns: PET_TRIGGER_DEFAULTS.orbitMinTurns,
			windowMs: PET_TRIGGER_DEFAULTS.orbitWindowMs,
		}),
		normalizeForWire: (t) => {
			const out: PetRuleTrigger = {
				type: "cursor_orbit",
				minTurns: Number((t.minTurns ?? PET_TRIGGER_DEFAULTS.orbitMinTurns).toFixed(2)),
			};
			if (t.windowMs != null && t.windowMs > 0) {
				out.windowMs = Math.round(t.windowMs);
			}
			return out;
		},
		validateForSave: (prefix, t) => {
			const minTurns = t.minTurns ?? 0;
			const windowMs = t.windowMs ?? 0;
			const { min: minT, max: maxT } = PET_TRIGGER_LIMITS.orbitTurns;
			const { min: minW, max: maxW } = PET_TRIGGER_LIMITS.orbitWindowMs;
			if (!Number.isFinite(minTurns) || minTurns < minT || minTurns > maxT) {
				return `${prefix}的绕圈次数须在 ${minT}~${maxT} 圈之间`;
			}
			if (
				!Number.isInteger(windowMs) ||
				windowMs < 0 ||
				(windowMs > 0 && (windowMs < minW || windowMs > maxW))
			) {
				return `${prefix}的绕圈检测窗口须为 0 或 ${minW}~${maxW} 毫秒`;
			}
			return null;
		},
		matches: (trigger, event) => {
			if (event.type !== "cursor_orbit" || !Number.isFinite(event.turns) || event.turns <= 0) {
				return false;
			}
			const minTurns =
				trigger.minTurns != null && Number.isFinite(trigger.minTurns) && trigger.minTurns > 0
					? trigger.minTurns
					: PET_TRIGGER_DEFAULTS.orbitMinTurns;
			return event.turns + ORBIT_TURN_EPSILON >= minTurns;
		},
		computeSpecificity: () => 0,
	},
	hover_duration: {
		type: "hover_duration",
		group: "gesture",
		isUserActive: false,
		isPassiveGesture: true,
		createDefault: () => ({
			type: "hover_duration",
			minMs: PET_TRIGGER_DEFAULTS.hoverMinMs,
		}),
		normalizeForWire: (t) => ({
			type: "hover_duration",
			minMs: Math.round(t.minMs ?? PET_TRIGGER_DEFAULTS.hoverMinMs),
		}),
		validateForSave: (prefix, t) => {
			const minMs = t.minMs ?? 0;
			const { min, max } = PET_TRIGGER_LIMITS.hoverDurationMs;
			if (!Number.isInteger(minMs) || minMs < min || minMs > max) {
				return `${prefix}的悬停时长须在 ${min}~${max} 毫秒之间`;
			}
			return null;
		},
		matches: (trigger, event) => {
			if (
				event.type !== "hover_duration" ||
				!Number.isFinite(event.durationMs) ||
				event.durationMs <= 0
			) {
				return false;
			}
			const minMs =
				trigger.minMs != null && Number.isFinite(trigger.minMs) && trigger.minMs > 0
					? trigger.minMs
					: 0;
			return minMs > 0 ? event.durationMs >= minMs : event.durationMs > 0;
		},
		computeSpecificity: () => 0,
	},
	manual_play: {
		type: "manual_play",
		group: "gesture",
		isUserActive: true,
		isPassiveGesture: false,
		createDefault: () => ({
			type: "manual_play",
			panelLabel: PET_TRIGGER_DEFAULTS.manualPanelLabel,
			panelIcon: PET_TRIGGER_DEFAULTS.manualPanelIcon,
		}),
		normalizeForWire: (t) => {
			const out: PetRuleTrigger = { type: "manual_play" };
			const panelLabel = t.panelLabel?.trim();
			if (panelLabel) {
				out.panelLabel = panelLabel;
			}
			const panelIcon = t.panelIcon?.trim();
			if (panelIcon) {
				out.panelIcon = panelIcon;
			}
			return out;
		},
		validateForSave: (prefix, t) => {
			const panelLabelRes = readOptionalString(t.panelLabel);
			if (!panelLabelRes.ok) {
				return `${prefix}的互动面板显示名须为字符串`;
			}
			if (countUnicodeRunes(panelLabelRes.text) > PET_RULE_PANEL_LABEL_MAX_RUNES) {
				return `${prefix}的互动面板显示名不能超过 ${PET_RULE_PANEL_LABEL_MAX_RUNES} 字符`;
			}
			const panelIconRes = readOptionalString(t.panelIcon);
			if (!panelIconRes.ok) {
				return `${prefix}的互动面板图标须为字符串`;
			}
			if (countUnicodeRunes(panelIconRes.text) > PET_RULE_PANEL_ICON_MAX_RUNES) {
				return `${prefix}的互动面板图标不能超过 ${PET_RULE_PANEL_ICON_MAX_RUNES} 字符`;
			}
			return null;
		},
		matches: () => false,
		computeSpecificity: () => 0,
	},
	...AMBIENT_TRIGGER_SPECS,
};

export function getPetTriggerSpec(type: string): PetTriggerSpec | null {
	return Object.hasOwn(PET_TRIGGER_SPECS, type)
		? PET_TRIGGER_SPECS[type as PetRuleTriggerType]
		: null;
}

export function createDefaultPetTrigger(type: PetRuleTriggerType): PetRuleTrigger {
	return PET_TRIGGER_SPECS[type].createDefault();
}

export function normalizePetTriggerForWire(trigger: PetRuleTrigger): PetRuleTrigger {
	const spec = getPetTriggerSpec(trigger.type);
	return spec ? spec.normalizeForWire(trigger) : trigger;
}

export function validateRuleTriggerForSave(
	ruleLabel: string,
	triggerIdx: number,
	t: PetRuleTrigger | null | undefined,
): string | null {
	const prefix = `规则「${ruleLabel}」第 ${triggerIdx + 1} 个触发来源`;
	if (!t || typeof t !== "object") {
		return `${prefix}格式无效`;
	}
	const trigType = typeof t.type === "string" ? t.type.trim() : "";
	if (trigType !== "desktop_state") {
		const desktopErr = validateDesktopStateTriggerForSave(prefix, trigType, t.desktopState);
		if (desktopErr) {
			return desktopErr;
		}
	}
	const spec = getPetTriggerSpec(trigType);
	if (!spec) {
		return `${prefix}包含不支持的触发器类型`;
	}
	return spec.validateForSave(prefix, t);
}

export function computeTriggerSpecificity(trigger: PetRuleTrigger): number {
	const spec = getPetTriggerSpec(trigger.type);
	return spec ? spec.computeSpecificity(trigger) : 0;
}

export function matchesRuleTrigger(trigger: PetRuleTrigger, event: PetRuleTriggerEvent): boolean {
	if (trigger.type !== event.type) {
		return false;
	}
	const spec = getPetTriggerSpec(trigger.type);
	return spec ? spec.matches(trigger, event) : false;
}
