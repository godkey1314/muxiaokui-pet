import {
	DEFAULT_INTERACTIVE_BASE_FPS,
	DEFAULT_INTERACTIVE_CATCH_RADIUS_PX,
	DEFAULT_INTERACTIVE_CHASE_BASE_FPS,
	DEFAULT_INTERACTIVE_CHASE_SPEED_PX,
	DEFAULT_INTERACTIVE_DECAY_PER_SEC,
	DEFAULT_INTERACTIVE_MAX_FPS,
	DEFAULT_INTERACTIVE_TAP_BOOST,
	INTERACTIVE_ALLOWED_METRICS,
	INTERACTIVE_METRIC_LIMITS,
	PET_INTERACTIVE_EXIT_CONDITIONS_MAX,
	type PetInteractiveExitCondition,
	type PetInteractiveExitMode,
	type PetInteractiveLocalMetric,
	type PetInteractiveMode,
	type PetInteractiveStepConfig,
} from "@muxiaokui/shared";
import {
	type EditorInteractiveExitCondition,
	type EditorInteractiveStepConfig,
	nextUid,
} from "../ruleEditorTypes.ts";

export const INTERACTIVE_MODE_OPTIONS: readonly {
	mode: PetInteractiveMode;
	label: string;
	shortLabel: string;
	description: string;
}[] = [
	{
		mode: "tap_accelerate",
		label: "连点加速",
		shortLabel: "连点加速",
		description: "连续点击桌宠提升播放速度与加速能量（如转呼啦圈）",
	},
	{
		mode: "timed_performance",
		label: "限时演出",
		shortLabel: "限时演出",
		description: "持续播放所选演出，直到达到设定时长或点击次数",
	},
	{
		mode: "cursor_chase",
		label: "满屏光标追逐",
		shortLabel: "满屏追逐",
		description: "物品跟随鼠标飘动，桌宠沿屏幕边缘奔跑抓捕（如遛风筝）",
	},
];

export const INTERACTIVE_METRIC_META: Readonly<
	Record<
		PetInteractiveLocalMetric,
		{ label: string; unit: string; defaultValue: number; integer: boolean; decimals: number }
	>
> = {
	elapsed_sec: {
		label: "已持续时间（秒）",
		unit: "秒",
		defaultValue: 25,
		integer: false,
		decimals: 1,
	},
	tap_count: {
		label: "本次点击次数",
		unit: "次",
		defaultValue: 15,
		integer: true,
		decimals: 0,
	},
	energy: {
		label: "加速能量值",
		unit: "点",
		defaultValue: 18,
		integer: false,
		decimals: 1,
	},
	catch_count: {
		label: "本次抓到次数",
		unit: "次",
		defaultValue: 3,
		integer: true,
		decimals: 0,
	},
};

export function formatInteractiveModeLabel(mode: PetInteractiveMode | undefined): string {
	return INTERACTIVE_MODE_OPTIONS.find((opt) => opt.mode === mode)?.label ?? "持续互动";
}

export function createDefaultInteractiveExitCondition(
	metric: PetInteractiveLocalMetric,
	value?: number,
): EditorInteractiveExitCondition {
	const meta = INTERACTIVE_METRIC_META[metric];
	const limits = INTERACTIVE_METRIC_LIMITS[metric];
	const raw = value != null && Number.isFinite(value) ? value : meta.defaultValue;
	const clamped = Math.max(limits.min, Math.min(limits.max, raw));
	return {
		_uid: nextUid("exit"),
		metric,
		op: "gte",
		value: limits.integer ? Math.round(clamped) : Number(clamped.toFixed(2)),
	};
}

export function createDefaultInteractiveConfig(
	mode: PetInteractiveMode = "tap_accelerate",
): EditorInteractiveStepConfig {
	switch (mode) {
		case "tap_accelerate":
			return {
				mode: "tap_accelerate",
				exitMode: "any",
				exitConditions: [
					createDefaultInteractiveExitCondition("energy", 18),
					createDefaultInteractiveExitCondition("elapsed_sec", 25),
				],
				baseFps: DEFAULT_INTERACTIVE_BASE_FPS,
				maxFps: DEFAULT_INTERACTIVE_MAX_FPS,
				tapBoost: DEFAULT_INTERACTIVE_TAP_BOOST,
				decayPerSec: DEFAULT_INTERACTIVE_DECAY_PER_SEC,
			};
		case "timed_performance":
			return {
				mode: "timed_performance",
				exitMode: "any",
				exitConditions: [createDefaultInteractiveExitCondition("elapsed_sec", 30)],
				allowTapCombo: true,
			};
		case "cursor_chase":
			return {
				mode: "cursor_chase",
				exitMode: "any",
				exitConditions: [
					createDefaultInteractiveExitCondition("catch_count", 3),
					createDefaultInteractiveExitCondition("elapsed_sec", 35),
				],
				chaseSpeedPx: DEFAULT_INTERACTIVE_CHASE_SPEED_PX,
				catchRadiusPx: DEFAULT_INTERACTIVE_CATCH_RADIUS_PX,
				baseFps: DEFAULT_INTERACTIVE_CHASE_BASE_FPS,
			};
	}
}

export function adaptInteractiveConfigForMode(
	prev: EditorInteractiveStepConfig | undefined,
	nextMode: PetInteractiveMode,
): EditorInteractiveStepConfig {
	const defaults = createDefaultInteractiveConfig(nextMode);
	if (!prev) {
		return defaults;
	}
	const allowed = INTERACTIVE_ALLOWED_METRICS[nextMode];
	const keptConditions: EditorInteractiveExitCondition[] = [];
	for (const cond of prev.exitConditions) {
		if (!allowed.includes(cond.metric)) {
			continue;
		}
		const limits = INTERACTIVE_METRIC_LIMITS[cond.metric];
		const clamped = Math.max(limits.min, Math.min(limits.max, cond.value));
		keptConditions.push({
			_uid: cond._uid,
			metric: cond.metric,
			op: "gte",
			value: limits.integer ? Math.round(clamped) : Number(clamped.toFixed(2)),
		});
		if (keptConditions.length >= PET_INTERACTIVE_EXIT_CONDITIONS_MAX) {
			break;
		}
	}
	const exitMode: PetInteractiveExitMode = prev.exitMode === "all" ? "all" : "any";
	const exitConditions = keptConditions.length > 0 ? keptConditions : defaults.exitConditions;

	if (nextMode === "tap_accelerate") {
		const baseFps =
			prev.baseFps != null && Number.isFinite(prev.baseFps)
				? Math.max(1, Math.min(30, prev.baseFps))
				: DEFAULT_INTERACTIVE_BASE_FPS;
		const maxFps =
			prev.maxFps != null && Number.isFinite(prev.maxFps)
				? Math.max(baseFps, Math.min(60, prev.maxFps))
				: Math.max(DEFAULT_INTERACTIVE_MAX_FPS, baseFps);
		const tapBoost =
			prev.tapBoost != null && Number.isFinite(prev.tapBoost)
				? Math.max(0.2, Math.min(20, prev.tapBoost))
				: DEFAULT_INTERACTIVE_TAP_BOOST;
		const decayPerSec =
			prev.decayPerSec != null && Number.isFinite(prev.decayPerSec)
				? Math.max(0, Math.min(20, prev.decayPerSec))
				: DEFAULT_INTERACTIVE_DECAY_PER_SEC;
		return {
			mode: "tap_accelerate",
			exitMode,
			exitConditions,
			baseFps,
			maxFps,
			tapBoost,
			decayPerSec,
		};
	}

	if (nextMode === "timed_performance") {
		return {
			mode: "timed_performance",
			exitMode,
			exitConditions,
			allowTapCombo: prev.allowTapCombo != null ? Boolean(prev.allowTapCombo) : true,
		};
	}

	const chaseSpeedPx =
		prev.chaseSpeedPx != null && Number.isFinite(prev.chaseSpeedPx)
			? Math.max(80, Math.min(520, Math.round(prev.chaseSpeedPx)))
			: DEFAULT_INTERACTIVE_CHASE_SPEED_PX;
	const catchRadiusPx =
		prev.catchRadiusPx != null && Number.isFinite(prev.catchRadiusPx)
			? Math.max(24, Math.min(220, Math.round(prev.catchRadiusPx)))
			: DEFAULT_INTERACTIVE_CATCH_RADIUS_PX;
	const baseFps =
		prev.baseFps != null && Number.isFinite(prev.baseFps)
			? Math.max(1, Math.min(30, prev.baseFps))
			: DEFAULT_INTERACTIVE_CHASE_BASE_FPS;
	return {
		mode: "cursor_chase",
		exitMode,
		exitConditions,
		chaseSpeedPx,
		catchRadiusPx,
		baseFps,
		...(prev.cursorItemId?.trim() ? { cursorItemId: prev.cursorItemId.trim() } : {}),
	};
}

export function toEditorInteractiveConfig(
	cfg: PetInteractiveStepConfig | undefined,
): EditorInteractiveStepConfig {
	if (!cfg) {
		return createDefaultInteractiveConfig("tap_accelerate");
	}
	const mode: PetInteractiveMode =
		cfg.mode === "tap_accelerate" || cfg.mode === "timed_performance" || cfg.mode === "cursor_chase"
			? cfg.mode
			: "tap_accelerate";
	const exitMode: PetInteractiveExitMode = cfg.exitMode === "all" ? "all" : "any";
	const exitConditions =
		Array.isArray(cfg.exitConditions) && cfg.exitConditions.length > 0
			? cfg.exitConditions.map((c) => ({
					_uid: nextUid("exit"),
					metric: c.metric,
					op: "gte" as const,
					value: c.value,
				}))
			: createDefaultInteractiveConfig(mode).exitConditions;
	return {
		...cfg,
		mode,
		exitMode,
		exitConditions,
	};
}

export function normalizeInteractiveConfigForWire(
	cfg: PetInteractiveStepConfig,
): PetInteractiveStepConfig {
	const mode: PetInteractiveMode =
		cfg.mode === "tap_accelerate" || cfg.mode === "timed_performance" || cfg.mode === "cursor_chase"
			? cfg.mode
			: "tap_accelerate";
	const exitMode: PetInteractiveExitMode = cfg.exitMode === "all" ? "all" : "any";
	const exitConditions: PetInteractiveExitCondition[] = (cfg.exitConditions ?? []).map((cond) => {
		const limits = INTERACTIVE_METRIC_LIMITS[cond.metric];
		const numericVal = Number.isFinite(cond.value) ? cond.value : 1;
		return {
			metric: cond.metric,
			op: "gte",
			value: limits?.integer ? Math.round(numericVal) : Number(numericVal.toFixed(2)),
		};
	});

	if (mode === "tap_accelerate") {
		const baseFps =
			cfg.baseFps != null && Number.isFinite(cfg.baseFps)
				? Number(cfg.baseFps.toFixed(2))
				: DEFAULT_INTERACTIVE_BASE_FPS;
		const maxFps =
			cfg.maxFps != null && Number.isFinite(cfg.maxFps)
				? Number(cfg.maxFps.toFixed(2))
				: Math.max(DEFAULT_INTERACTIVE_MAX_FPS, baseFps);
		const tapBoost =
			cfg.tapBoost != null && Number.isFinite(cfg.tapBoost)
				? Number(cfg.tapBoost.toFixed(2))
				: DEFAULT_INTERACTIVE_TAP_BOOST;
		const decayPerSec =
			cfg.decayPerSec != null && Number.isFinite(cfg.decayPerSec)
				? Number(cfg.decayPerSec.toFixed(2))
				: DEFAULT_INTERACTIVE_DECAY_PER_SEC;
		return { mode, exitMode, exitConditions, baseFps, maxFps, tapBoost, decayPerSec };
	}

	if (mode === "timed_performance") {
		return { mode, exitMode, exitConditions, allowTapCombo: Boolean(cfg.allowTapCombo) };
	}

	const chaseSpeedPx =
		cfg.chaseSpeedPx != null && Number.isFinite(cfg.chaseSpeedPx)
			? Math.round(cfg.chaseSpeedPx)
			: DEFAULT_INTERACTIVE_CHASE_SPEED_PX;
	const catchRadiusPx =
		cfg.catchRadiusPx != null && Number.isFinite(cfg.catchRadiusPx)
			? Math.round(cfg.catchRadiusPx)
			: DEFAULT_INTERACTIVE_CATCH_RADIUS_PX;
	const out: PetInteractiveStepConfig = {
		mode,
		exitMode,
		exitConditions,
		chaseSpeedPx,
		catchRadiusPx,
	};
	if (cfg.baseFps != null && Number.isFinite(cfg.baseFps)) {
		out.baseFps = Number(cfg.baseFps.toFixed(2));
	}
	const cursorItemId = cfg.cursorItemId?.trim();
	if (cursorItemId) {
		out.cursorItemId = cursorItemId;
	}
	return out;
}
