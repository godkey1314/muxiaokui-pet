import type { PetStageEffect } from "./petAnimationProtocol.ts";
import { PET_EQUIP_SLOTS } from "./petEquipSlots.ts";
import type {
	PetAiChatState,
	PetDropZone,
	PetEquipSlot,
	PetInteractiveMode,
	PetRuleConditionMode,
	PetRuleConditionOp,
	PetRuleStepKind,
} from "./petRuleProtocol.ts";

export const PET_RULE_WEIGHT_MIN = 1;
export const PET_RULE_WEIGHT_MAX = 100;

export const PET_RULES_MAX_COUNT = 128;
export const PET_STATE_VARS_MAX_COUNT = 32;
export const PET_RULE_TRIGGERS_MIN = 1;
export const PET_RULE_TRIGGERS_MAX = 8;
export const PET_RULE_CONDITIONS_MAX = 8;
export const PET_RULE_EFFECTS_MAX = 8;
export const PET_RULE_MAX_STEPS = 16;
export const PET_RULE_DEFAULT_PREVIEW_INTERACTIVE_MS = 4000;
export const PET_RULE_STEP_DURATION_MIN_MS = 200;
export const PET_RULE_STEP_DURATION_MAX_MS = 60000;
export const PET_RULE_COOLDOWN_MAX_MS = 86400000;
export const PET_RULE_NAME_MAX_RUNES = 80;
export const PET_STATE_VAR_LABEL_MAX_RUNES = 40;
export const PET_STATE_VAR_STRING_MAX_RUNES = 64;
export const PET_STATE_VAR_DECAY_MAX_MS = 86400000;
export const PET_STATE_VAR_HUD_ICON_MAX_RUNES = 8;
export const PET_STATE_VAR_HUD_TEXT_MAX_RUNES = 40;
export const PET_RULE_PANEL_LABEL_MAX_RUNES = 24;
export const PET_RULE_PANEL_ICON_MAX_RUNES = 8;
export const PET_RULE_STEP_BUBBLE_MAX_RUNES = 240;
export const PET_RULE_QUICK_ACTION_LABEL_MAX_RUNES = 40;
export const PET_RULE_SCHEDULE_TIMES_MAX = 24;
export const PET_RULE_DEFAULT_STEP_DURATION_MS = 1500;

export const DESKTOP_SHELL_GAZE_ORIGIN_X_RATIO = 0.5;
export const DESKTOP_SHELL_GAZE_ORIGIN_Y_RATIO = 0.52;
export const DESKTOP_SHELL_GAZE_RADIUS_SCALE = 1.4;

/**
 * Single authoritative bounds and defaults for built-in triggers, shared across
 * shared rule validation/runtime, Studio forms/templates, and aligned 1:1 with backend Go constants.
 */
export const PET_TRIGGER_LIMITS = {
	orbitTurns: { min: 0.5, max: 20 },
	orbitWindowMs: { min: 500, max: 60000 },
	orbitRadiusPx: { min: 18, max: 420 },
	hoverDurationMs: { min: 100, max: 600000 },
	idleIntervalMs: { min: 1000, max: 3600000 },
	lunarMaxDay: 30,
} as const;

export const PET_TRIGGER_DEFAULTS = {
	itemCategory: "food",
	itemZone: "mouth" as const,
	orbitMinTurns: 3,
	orbitWindowMs: 4000,
	orbitCooldownMs: 8000,
	hoverMinMs: 3000,
	idleIntervalMs: 45000,
	scheduleTimes: ["08:00", "12:00", "18:30"] as readonly string[],
	holidayCalendar: "gregorian" as const,
	holidayMonth: 12,
	holidayDay: 25,
	manualPanelLabel: "新剧场",
	manualPanelIcon: "✨",
	aiState: "thinking" as const,
	desktopState: "edge_peek" as const,
} as const;

const RULE_SLUG_PATTERN = /^[a-z0-9][a-z0-9_-]{0,63}$/;
const ITEM_CATEGORY_SLUG_PATTERN = /^[a-z0-9][a-z0-9_-]{0,31}$/;
const STRICT_CLOCK_HHMM_PATTERN = /^(?:[01]\d|2[0-3]):[0-5]\d$/;

export const VALID_CONDITION_MODES: ReadonlySet<string> = new Set<PetRuleConditionMode>([
	"all",
	"any",
]);
export const VALID_STEP_KINDS: ReadonlySet<string> = new Set<PetRuleStepKind>([
	"perform",
	"interactive",
	"move",
]);
export const VALID_INTERACTIVE_MODES: ReadonlySet<string> = new Set<PetInteractiveMode>([
	"tap_accelerate",
	"timed_performance",
	"cursor_chase",
]);
export const VALID_DROP_ZONES: ReadonlySet<string> = new Set<PetDropZone>([
	"head",
	"mouth",
	"body",
	"any",
]);
export const VALID_EQUIP_SLOTS: ReadonlySet<string> = new Set<PetEquipSlot>(PET_EQUIP_SLOTS);
export const VALID_AI_CHAT_STATES: ReadonlySet<string> = new Set<PetAiChatState>([
	"thinking",
	"speaking",
	"listening",
]);
export const VALID_CONDITION_OPS: ReadonlySet<string> = new Set<PetRuleConditionOp>([
	"eq",
	"neq",
	"gte",
	"lte",
	"gt",
	"lt",
]);
export const VALID_STAGE_EFFECTS: ReadonlySet<string> = new Set<PetStageEffect>([
	"none",
	"head_wobble",
	"bounce",
	"shake",
]);

export const WINDOWS_RESERVED_ASSET_IDS: Readonly<Record<string, true>> = {
	con: true,
	prn: true,
	aux: true,
	nul: true,
	com1: true,
	com2: true,
	com3: true,
	com4: true,
	com5: true,
	com6: true,
	com7: true,
	com8: true,
	com9: true,
	lpt1: true,
	lpt2: true,
	lpt3: true,
	lpt4: true,
	lpt5: true,
	lpt6: true,
	lpt7: true,
	lpt8: true,
	lpt9: true,
};

export function isValidRuleSlug(raw: string): boolean {
	return RULE_SLUG_PATTERN.test(raw);
}

export function isValidItemCategorySlug(raw: string | undefined | null): boolean {
	if (typeof raw !== "string") {
		return false;
	}
	const clean = raw.trim();
	return clean.length > 0 && clean !== "all" && ITEM_CATEGORY_SLUG_PATTERN.test(clean);
}

export function isStrictClockHHMM(raw: string): boolean {
	return STRICT_CLOCK_HHMM_PATTERN.test(raw);
}

/**
 * Counts Unicode code points (aligned with Go `utf8.RuneCountInString`), so surrogate-pair
 * emoji such as 🍙 count as 1 rune rather than 2 UTF-16 code units.
 */
export function countUnicodeRunes(str: string): number {
	return Array.from(str).length;
}

export function normalizeScheduleHHMM(raw: string | undefined | null): string | null {
	if (raw == null) {
		return null;
	}
	const trimmed = raw.trim();
	const match = /^(\d{1,2}):(\d{2})$/.exec(trimmed);
	if (!match) {
		return null;
	}
	const hours = Number(match[1]);
	const minutes = Number(match[2]);
	if (
		!Number.isInteger(hours) ||
		!Number.isInteger(minutes) ||
		hours < 0 ||
		hours > 23 ||
		minutes < 0 ||
		minutes > 59
	) {
		return null;
	}
	return `${String(hours).padStart(2, "0")}:${String(minutes).padStart(2, "0")}`;
}

export function normalizeToken(value: string | undefined | null): string {
	return value != null ? value.trim().toLowerCase() : "";
}

export function normalizeNonEmpty(value: string | undefined | null): string | null {
	if (value == null) {
		return null;
	}
	const trimmed = value.trim();
	return trimmed.length > 0 ? trimmed : null;
}

export function normalizeUnitRandom(rng: () => number): number {
	const raw = rng();
	if (!Number.isFinite(raw) || raw <= 0) {
		return 0;
	}
	if (raw >= 1) {
		return 1 - Number.EPSILON;
	}
	return raw;
}

export function readOptionalString(value: unknown): { ok: true; text: string } | { ok: false } {
	if (value == null) {
		return { ok: true, text: "" };
	}
	if (typeof value !== "string") {
		return { ok: false };
	}
	return { ok: true, text: value.trim() };
}
