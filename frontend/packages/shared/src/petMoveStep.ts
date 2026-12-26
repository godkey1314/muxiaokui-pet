import type { PetInteractionRule } from "./protocol.ts";

export type PetMoveStepMode = "horizontal" | "plane_2d";
export type PetMoveStepDirection = "random" | "left" | "right";
export type PetMoveMotionStyle = "glide" | "hop";

export interface PetMoveStepConfig {
	mode: PetMoveStepMode;
	direction?: PetMoveStepDirection;
	motionStyle?: PetMoveMotionStyle;
	speedPx?: number;
	durationMs?: number;
	minDistancePx?: number;
	maxDistancePx?: number;
}

export interface NormalizedMoveStepConfig {
	mode: PetMoveStepMode;
	direction: PetMoveStepDirection;
	motionStyle: PetMoveMotionStyle;
	speedPx: number;
	durationMs: number;
	minDistancePx: number | null;
	maxDistancePx: number | null;
}

export interface ActiveMoveStepSnapshot extends NormalizedMoveStepConfig {
	moveId: string;
	ruleId: string;
	ruleName: string;
	stepIndex: number;
	startedAtMs: number;
}

export interface IdleRulePoolShare {
	intervalMs: number;
	poolSize: number;
	totalWeight: number;
	sharePct: number;
}

export const DEFAULT_MOVE_MOTION_STYLE: PetMoveMotionStyle = "glide";
export const DEFAULT_MOVE_SPEED_PX = 115;
export const MIN_MOVE_SPEED_PX = 40;
export const MAX_MOVE_SPEED_PX = 420;
export const DEFAULT_MOVE_DURATION_MS = 3600;
export const MIN_MOVE_DURATION_MS = 1000;
export const MAX_MOVE_DURATION_MS = 30000;
export const MIN_MOVE_DISTANCE_PX = 40;
export const MAX_MOVE_DISTANCE_PX = 2000;
export const MOVE_STEP_SAFETY_GRACE_MS = 1500;

function clampNumber(value: number, min: number, max: number): number {
	return Math.max(min, Math.min(max, value));
}

export function normalizeMoveStepConfig(cfg?: PetMoveStepConfig | null): NormalizedMoveStepConfig {
	const mode: PetMoveStepMode = cfg?.mode === "plane_2d" ? "plane_2d" : "horizontal";
	const direction: PetMoveStepDirection =
		mode === "plane_2d"
			? "random"
			: cfg?.direction === "left" || cfg?.direction === "right"
				? cfg.direction
				: "random";
	const motionStyle: PetMoveMotionStyle =
		cfg?.motionStyle === "hop" ? "hop" : DEFAULT_MOVE_MOTION_STYLE;
	const speedPx =
		typeof cfg?.speedPx === "number" && Number.isFinite(cfg.speedPx)
			? clampNumber(cfg.speedPx, MIN_MOVE_SPEED_PX, MAX_MOVE_SPEED_PX)
			: DEFAULT_MOVE_SPEED_PX;
	const durationMs =
		typeof cfg?.durationMs === "number" && Number.isFinite(cfg.durationMs) && cfg.durationMs > 0
			? Math.round(clampNumber(cfg.durationMs, MIN_MOVE_DURATION_MS, MAX_MOVE_DURATION_MS))
			: DEFAULT_MOVE_DURATION_MS;
	const minDistancePx =
		typeof cfg?.minDistancePx === "number" && Number.isFinite(cfg.minDistancePx)
			? clampNumber(cfg.minDistancePx, MIN_MOVE_DISTANCE_PX, MAX_MOVE_DISTANCE_PX)
			: null;
	let maxDistancePx =
		typeof cfg?.maxDistancePx === "number" && Number.isFinite(cfg.maxDistancePx)
			? clampNumber(cfg.maxDistancePx, MIN_MOVE_DISTANCE_PX, MAX_MOVE_DISTANCE_PX)
			: null;
	if (minDistancePx !== null && maxDistancePx !== null && maxDistancePx < minDistancePx) {
		maxDistancePx = minDistancePx;
	}
	return { mode, direction, motionStyle, speedPx, durationMs, minDistancePx, maxDistancePx };
}

export function validateMoveStepConfig(raw: unknown, prefix: string): string | null {
	if (!raw || typeof raw !== "object" || Array.isArray(raw)) {
		return `${prefix}为桌面移动步骤，缺少 move 配置`;
	}
	const cfg = raw as Record<string, unknown>;
	const rawMode = typeof cfg.mode === "string" ? cfg.mode.trim() : "";
	if (rawMode !== "horizontal" && rawMode !== "plane_2d") {
		return `${prefix}的桌面移动模式无效（仅支持 horizontal / plane_2d）`;
	}
	const mode = rawMode as PetMoveStepMode;

	if (cfg.direction != null) {
		if (typeof cfg.direction !== "string") {
			return `${prefix}的移动方向须为字符串`;
		}
		const dir = cfg.direction.trim();
		if (mode === "plane_2d") {
			if (dir !== "" && dir !== "random") {
				return `${prefix}在 2D 平面漫步模式下不支持指定左右方向`;
			}
		} else if (dir !== "" && dir !== "random" && dir !== "left" && dir !== "right") {
			return `${prefix}的移动方向无效（仅支持 random / left / right）`;
		}
	}

	if (cfg.motionStyle != null) {
		if (typeof cfg.motionStyle !== "string") {
			return `${prefix}的移动轨迹须为字符串`;
		}
		const style = cfg.motionStyle.trim();
		if (style !== "" && style !== "glide" && style !== "hop") {
			return `${prefix}的移动轨迹无效（仅支持 glide / hop）`;
		}
	}

	if (cfg.speedPx != null) {
		if (
			typeof cfg.speedPx !== "number" ||
			!Number.isFinite(cfg.speedPx) ||
			cfg.speedPx < MIN_MOVE_SPEED_PX ||
			cfg.speedPx > MAX_MOVE_SPEED_PX
		) {
			return `${prefix}的移动速度须在 ${MIN_MOVE_SPEED_PX}~${MAX_MOVE_SPEED_PX} px/s 之间`;
		}
	}

	if (cfg.durationMs != null) {
		if (
			typeof cfg.durationMs !== "number" ||
			!Number.isFinite(cfg.durationMs) ||
			!Number.isInteger(cfg.durationMs) ||
			(cfg.durationMs !== 0 &&
				(cfg.durationMs < MIN_MOVE_DURATION_MS || cfg.durationMs > MAX_MOVE_DURATION_MS))
		) {
			return `${prefix}的移动时长须为 0 或在 ${MIN_MOVE_DURATION_MS}~${MAX_MOVE_DURATION_MS} 毫秒之间`;
		}
	}

	if (cfg.minDistancePx != null) {
		if (
			typeof cfg.minDistancePx !== "number" ||
			!Number.isFinite(cfg.minDistancePx) ||
			cfg.minDistancePx < MIN_MOVE_DISTANCE_PX ||
			cfg.minDistancePx > MAX_MOVE_DISTANCE_PX
		) {
			return `${prefix}的最小移动距离须在 ${MIN_MOVE_DISTANCE_PX}~${MAX_MOVE_DISTANCE_PX} px 之间`;
		}
	}

	if (cfg.maxDistancePx != null) {
		if (
			typeof cfg.maxDistancePx !== "number" ||
			!Number.isFinite(cfg.maxDistancePx) ||
			cfg.maxDistancePx < MIN_MOVE_DISTANCE_PX ||
			cfg.maxDistancePx > MAX_MOVE_DISTANCE_PX
		) {
			return `${prefix}的最大移动距离须在 ${MIN_MOVE_DISTANCE_PX}~${MAX_MOVE_DISTANCE_PX} px 之间`;
		}
	}

	if (
		typeof cfg.minDistancePx === "number" &&
		typeof cfg.maxDistancePx === "number" &&
		cfg.minDistancePx > cfg.maxDistancePx
	) {
		return `${prefix}的最小移动距离不能大于最大移动距离`;
	}

	return null;
}

/**
 * Groups enabled `idle_interval` rules by exact `intervalMs` (using each rule's first
 * `idle_interval` trigger) and computes each rule's pool size, total weight, and rounded
 * integer percentage share.
 */
export function computeIdlePoolWeightShares(
	rules: readonly Pick<PetInteractionRule, "id" | "enabled" | "weight" | "triggers">[],
): Map<string, IdleRulePoolShare> {
	const groups = new Map<number, Array<{ id: string; weight: number }>>();
	for (const rule of rules) {
		if (!rule.enabled || !Array.isArray(rule.triggers)) {
			continue;
		}
		const idleTrigger = rule.triggers.find(
			(t) =>
				t.type === "idle_interval" &&
				typeof t.intervalMs === "number" &&
				Number.isFinite(t.intervalMs) &&
				t.intervalMs > 0,
		);
		if (!idleTrigger || idleTrigger.intervalMs == null) {
			continue;
		}
		const intervalMs = Math.round(idleTrigger.intervalMs);
		const weight = Number.isFinite(rule.weight) ? clampNumber(rule.weight, 1, 100) : 1;
		let bucket = groups.get(intervalMs);
		if (!bucket) {
			bucket = [];
			groups.set(intervalMs, bucket);
		}
		bucket.push({ id: rule.id, weight });
	}

	const shares = new Map<string, IdleRulePoolShare>();
	for (const [intervalMs, bucket] of groups) {
		let totalWeight = 0;
		for (const item of bucket) {
			totalWeight += item.weight;
		}
		const poolSize = bucket.length;
		for (const item of bucket) {
			const sharePct = totalWeight > 0 ? Math.round((item.weight / totalWeight) * 100) : 0;
			shares.set(item.id, { intervalMs, poolSize, totalWeight, sharePct });
		}
	}
	return shares;
}
