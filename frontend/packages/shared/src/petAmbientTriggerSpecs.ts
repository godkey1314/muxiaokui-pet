import { daysInGregorianMonth, gregorianToLunarMonthDay } from "./petAssets.ts";
import {
	isSustainedDesktopState,
	isValidPetDesktopState,
	validateDesktopStateTriggerForSave,
} from "./petDesktopState.ts";
import {
	PET_RULE_SCHEDULE_TIMES_MAX,
	PET_TRIGGER_DEFAULTS,
	PET_TRIGGER_LIMITS,
	VALID_AI_CHAT_STATES,
	isStrictClockHHMM,
	normalizeScheduleHHMM,
	normalizeToken,
} from "./petRuleConstants.ts";
import type { PetTriggerSpec } from "./petTriggerRegistry.ts";

export const AMBIENT_TRIGGER_SPECS = {
	idle_interval: {
		type: "idle_interval",
		group: "schedule",
		isUserActive: false,
		isPassiveGesture: false,
		createDefault: () => ({
			type: "idle_interval",
			intervalMs: PET_TRIGGER_DEFAULTS.idleIntervalMs,
		}),
		normalizeForWire: (t) => ({
			type: "idle_interval",
			intervalMs: Math.round(t.intervalMs ?? PET_TRIGGER_DEFAULTS.idleIntervalMs),
		}),
		validateForSave: (prefix, t) => {
			const intervalMs = t.intervalMs ?? 0;
			const { min, max } = PET_TRIGGER_LIMITS.idleIntervalMs;
			if (!Number.isInteger(intervalMs) || intervalMs < min || intervalMs > max) {
				return `${prefix}的发呆间隔须在 ${min}~${max} 毫秒之间`;
			}
			return null;
		},
		matches: (trigger, event) => {
			if (event.type !== "idle_interval" || !Number.isFinite(event.idleMs) || event.idleMs <= 0) {
				return false;
			}
			const intervalMs =
				trigger.intervalMs != null && Number.isFinite(trigger.intervalMs) && trigger.intervalMs > 0
					? trigger.intervalMs
					: 0;
			return intervalMs > 0 ? event.idleMs >= intervalMs : event.idleMs > 0;
		},
		computeSpecificity: () => 0,
	},
	schedule_time: {
		type: "schedule_time",
		group: "schedule",
		isUserActive: false,
		isPassiveGesture: false,
		createDefault: () => ({
			type: "schedule_time",
			times: [...PET_TRIGGER_DEFAULTS.scheduleTimes],
		}),
		normalizeForWire: (t) => {
			const seen = new Set<string>();
			const times: string[] = [];
			for (const raw of t.times ?? []) {
				const clean = raw.trim();
				if (clean && !seen.has(clean)) {
					seen.add(clean);
					times.push(clean);
				}
			}
			return { type: "schedule_time", times };
		},
		validateForSave: (prefix, t) => {
			const times = t.times ?? [];
			if (!Array.isArray(times) || times.length < 1 || times.length > PET_RULE_SCHEDULE_TIMES_MAX) {
				return `${prefix}的每日定时至少需配置 1 个时间点（最多 ${PET_RULE_SCHEDULE_TIMES_MAX} 个）`;
			}
			for (const item of times) {
				if (typeof item !== "string" || !isStrictClockHHMM(item.trim())) {
					return `${prefix}包含无效时间点「${String(item)}」（须为 HH:MM，范围 00:00~23:59）`;
				}
			}
			return null;
		},
		matches: (trigger, event) => {
			if (event.type !== "schedule_time") {
				return false;
			}
			const actual = normalizeScheduleHHMM(event.timeHHMM);
			if (actual === null || !Array.isArray(trigger.times) || trigger.times.length === 0) {
				return false;
			}
			return trigger.times.some((candidate) => normalizeScheduleHHMM(candidate) === actual);
		},
		computeSpecificity: () => 0,
	},
	holiday_date: {
		type: "holiday_date",
		group: "schedule",
		isUserActive: false,
		isPassiveGesture: false,
		createDefault: () => ({
			type: "holiday_date",
			calendar: PET_TRIGGER_DEFAULTS.holidayCalendar,
			month: PET_TRIGGER_DEFAULTS.holidayMonth,
			day: PET_TRIGGER_DEFAULTS.holidayDay,
		}),
		normalizeForWire: (t) => ({
			type: "holiday_date",
			calendar: t.calendar?.trim().toLowerCase() === "lunar" ? "lunar" : "gregorian",
			month: Math.round(t.month ?? 1),
			day: Math.round(t.day ?? 1),
		}),
		validateForSave: (prefix, t) => {
			if (typeof t.calendar !== "string") {
				return `${prefix}的节日历法仅支持 gregorian 或 lunar`;
			}
			const cal = t.calendar.trim().toLowerCase();
			if (cal !== "gregorian" && cal !== "lunar") {
				return `${prefix}的节日历法仅支持 gregorian 或 lunar`;
			}
			const month = t.month ?? 0;
			const day = t.day ?? 0;
			const maxDay = cal === "lunar" ? PET_TRIGGER_LIMITS.lunarMaxDay : daysInGregorianMonth(month);
			if (
				!Number.isInteger(month) ||
				!Number.isInteger(day) ||
				month < 1 ||
				month > 12 ||
				day < 1 ||
				day > maxDay
			) {
				return `${prefix}的节日日期无效（${cal === "lunar" ? "农历" : "公历"} ${month}月${day}日）`;
			}
			return null;
		},
		matches: (trigger, event) => {
			if (
				event.type !== "holiday_date" ||
				!(event.date instanceof Date) ||
				Number.isNaN(event.date.getTime())
			) {
				return false;
			}
			const { month, day } = trigger;
			if (
				month == null ||
				day == null ||
				!Number.isInteger(month) ||
				!Number.isInteger(day) ||
				month < 1 ||
				month > 12 ||
				day < 1 ||
				day > 31
			) {
				return false;
			}
			const calendar =
				typeof trigger.calendar === "string" ? trigger.calendar.trim().toLowerCase() : "gregorian";
			if (calendar === "gregorian") {
				return event.date.getMonth() + 1 === month && event.date.getDate() === day;
			}
			if (calendar === "lunar") {
				if (day > PET_TRIGGER_LIMITS.lunarMaxDay) {
					return false;
				}
				const lunar = gregorianToLunarMonthDay(event.date);
				return lunar !== null && !lunar.isLeap && lunar.month === month && lunar.day === day;
			}
			return false;
		},
		computeSpecificity: () => 0,
	},
	ai_chat_state: {
		type: "ai_chat_state",
		group: "ai",
		isUserActive: false,
		isPassiveGesture: false,
		createDefault: () => ({
			type: "ai_chat_state",
			aiState: PET_TRIGGER_DEFAULTS.aiState,
		}),
		normalizeForWire: (t) => ({
			type: "ai_chat_state",
			aiState: t.aiState ?? PET_TRIGGER_DEFAULTS.aiState,
		}),
		validateForSave: (prefix, t) => {
			if (
				typeof t.aiState !== "string" ||
				!VALID_AI_CHAT_STATES.has(t.aiState.trim().toLowerCase())
			) {
				return `${prefix}的 AI 对话状态仅支持 thinking / speaking / listening`;
			}
			return null;
		},
		matches: (trigger, event) => {
			if (event.type !== "ai_chat_state") {
				return false;
			}
			const expected = normalizeToken(trigger.aiState);
			return expected.length > 0 && expected === normalizeToken(event.aiState);
		},
		computeSpecificity: () => 0,
		resolveStateBinding: (event) =>
			event.type === "ai_chat_state"
				? { triggerType: "ai_chat_state", stateValue: event.aiState }
				: null,
	},
	desktop_state: {
		type: "desktop_state",
		group: "ai",
		isUserActive: false,
		isPassiveGesture: false,
		createDefault: () => ({
			type: "desktop_state",
			desktopState: PET_TRIGGER_DEFAULTS.desktopState,
		}),
		normalizeForWire: (t) => {
			const raw = typeof t.desktopState === "string" ? t.desktopState.trim().toLowerCase() : "";
			return {
				type: "desktop_state",
				desktopState: isValidPetDesktopState(raw) ? raw : PET_TRIGGER_DEFAULTS.desktopState,
			};
		},
		validateForSave: (prefix, t) =>
			validateDesktopStateTriggerForSave(prefix, "desktop_state", t.desktopState),
		matches: (trigger, event) => {
			if (event.type !== "desktop_state") {
				return false;
			}
			const expected = normalizeToken(trigger.desktopState);
			return expected.length > 0 && expected === normalizeToken(event.desktopState);
		},
		computeSpecificity: () => 0,
		resolveStateBinding: (event) =>
			event.type === "desktop_state" && isSustainedDesktopState(event.desktopState)
				? { triggerType: "desktop_state", stateValue: event.desktopState }
				: null,
	},
} as const satisfies Record<
	"idle_interval" | "schedule_time" | "holiday_date" | "ai_chat_state" | "desktop_state",
	PetTriggerSpec
>;
