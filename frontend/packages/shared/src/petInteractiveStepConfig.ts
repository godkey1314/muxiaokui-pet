import type {
	PetInteractiveExitCondition,
	PetInteractiveExitMode,
	PetInteractiveLocalMetric,
	PetInteractiveMode,
	PetInteractiveStepConfig,
} from "./protocol.ts";

export const INTERACTIVE_SAFETY_MAX_DURATION_SEC = 300;
export const INTERACTIVE_SAFETY_MAX_DURATION_MS = INTERACTIVE_SAFETY_MAX_DURATION_SEC * 1000;
export const PET_INTERACTIVE_EXIT_CONDITIONS_MAX = 4;

export const DEFAULT_INTERACTIVE_BASE_FPS = 6;
export const DEFAULT_INTERACTIVE_CHASE_BASE_FPS = 10;
export const DEFAULT_INTERACTIVE_MAX_FPS = 24;
export const DEFAULT_INTERACTIVE_TAP_BOOST = 2.4;
export const DEFAULT_INTERACTIVE_DECAY_PER_SEC = 1.2;
export const DEFAULT_INTERACTIVE_CHASE_SPEED_PX = 240;
export const DEFAULT_INTERACTIVE_CATCH_RADIUS_PX = 72;

export const INTERACTIVE_METRIC_LIMITS: Readonly<
	Record<PetInteractiveLocalMetric, { min: number; max: number; integer: boolean }>
> = {
	elapsed_sec: { min: 1, max: INTERACTIVE_SAFETY_MAX_DURATION_SEC, integer: false },
	tap_count: { min: 1, max: 200, integer: true },
	energy: { min: 1, max: 100, integer: false },
	catch_count: { min: 1, max: 30, integer: true },
};

export const INTERACTIVE_ALLOWED_METRICS: Readonly<
	Record<PetInteractiveMode, readonly PetInteractiveLocalMetric[]>
> = {
	tap_accelerate: ["elapsed_sec", "tap_count", "energy"],
	timed_performance: ["elapsed_sec", "tap_count"],
	cursor_chase: ["elapsed_sec", "catch_count"],
};

export interface InteractiveStepLocals {
	elapsed_sec: number;
	tap_count: number;
	energy: number;
	catch_count: number;
}

export interface InteractiveChaseTelemetry {
	dir?: number;
	speed?: number;
	dist?: number;
	caughtCount?: number;
}

export interface InteractiveStepSnapshot {
	mode: PetInteractiveMode;
	progress: number;
	locals: InteractiveStepLocals;
	dynamicFps: number;
	chaseDir: -1 | 0 | 1;
	chaseSpeedPx: number;
	chaseDistPx: number;
	mirrorX: boolean;
	statusHint: string;
	cursorItemId: string | null;
	triggerItemId: string | null;
}

export interface InteractiveTapResult {
	accepted: boolean;
	comboBurst: boolean;
	completed: boolean;
	dynamicFps: number;
	progress: number;
}

export interface InteractiveRunnerAdvanceResult {
	snapshot: InteractiveStepSnapshot;
	changed: boolean;
	completed: boolean;
}

export interface InteractiveStepRunnerOptions {
	config: PetInteractiveStepConfig;
	startedAtMs: number;
	label?: string;
	triggerItemId?: string | null;
}

const EXIT_EPSILON = 1e-6;
const CHASE_MOVING_THRESHOLD_PX = 14;

export function clampInteractiveNumber(value: number, min: number, max: number): number {
	if (!Number.isFinite(value)) {
		return min;
	}
	return Math.max(min, Math.min(max, value));
}

function defaultExitConditionsForMode(mode: PetInteractiveMode): PetInteractiveExitCondition[] {
	switch (mode) {
		case "tap_accelerate":
			return [
				{ metric: "energy", op: "gte", value: 18 },
				{ metric: "elapsed_sec", op: "gte", value: 25 },
			];
		case "timed_performance":
			return [{ metric: "elapsed_sec", op: "gte", value: 30 }];
		case "cursor_chase":
			return [
				{ metric: "catch_count", op: "gte", value: 3 },
				{ metric: "elapsed_sec", op: "gte", value: 35 },
			];
	}
}

export function normalizeInteractiveStepConfig(
	raw: PetInteractiveStepConfig,
): PetInteractiveStepConfig {
	const mode: PetInteractiveMode =
		raw.mode === "tap_accelerate" || raw.mode === "timed_performance" || raw.mode === "cursor_chase"
			? raw.mode
			: "tap_accelerate";
	const exitMode: PetInteractiveExitMode = raw.exitMode === "all" ? "all" : "any";
	const allowedMetrics = INTERACTIVE_ALLOWED_METRICS[mode];
	const normalizedConditions: PetInteractiveExitCondition[] = [];
	if (Array.isArray(raw.exitConditions)) {
		for (const cond of raw.exitConditions) {
			if (!cond || typeof cond !== "object") {
				continue;
			}
			if (!allowedMetrics.includes(cond.metric)) {
				continue;
			}
			const limits = INTERACTIVE_METRIC_LIMITS[cond.metric];
			const clamped = clampInteractiveNumber(cond.value, limits.min, limits.max);
			const value = limits.integer ? Math.round(clamped) : Math.round(clamped * 100) / 100;
			normalizedConditions.push({
				metric: cond.metric,
				op: "gte",
				value,
			});
			if (normalizedConditions.length >= PET_INTERACTIVE_EXIT_CONDITIONS_MAX) {
				break;
			}
		}
	}
	const exitConditions =
		normalizedConditions.length > 0 ? normalizedConditions : defaultExitConditionsForMode(mode);

	const defaultBaseFps =
		mode === "cursor_chase" ? DEFAULT_INTERACTIVE_CHASE_BASE_FPS : DEFAULT_INTERACTIVE_BASE_FPS;
	const baseFps = clampInteractiveNumber(raw.baseFps != null ? raw.baseFps : defaultBaseFps, 1, 30);
	const maxFps = clampInteractiveNumber(
		raw.maxFps != null ? raw.maxFps : DEFAULT_INTERACTIVE_MAX_FPS,
		baseFps,
		60,
	);
	const tapBoost = clampInteractiveNumber(
		raw.tapBoost != null ? raw.tapBoost : DEFAULT_INTERACTIVE_TAP_BOOST,
		0.2,
		20,
	);
	const decayPerSec = clampInteractiveNumber(
		raw.decayPerSec != null ? raw.decayPerSec : DEFAULT_INTERACTIVE_DECAY_PER_SEC,
		0,
		20,
	);
	const chaseSpeedPx = clampInteractiveNumber(
		raw.chaseSpeedPx != null ? raw.chaseSpeedPx : DEFAULT_INTERACTIVE_CHASE_SPEED_PX,
		80,
		520,
	);
	const catchRadiusPx = clampInteractiveNumber(
		raw.catchRadiusPx != null ? raw.catchRadiusPx : DEFAULT_INTERACTIVE_CATCH_RADIUS_PX,
		24,
		220,
	);
	const cursorItemId =
		typeof raw.cursorItemId === "string" && raw.cursorItemId.trim().length > 0
			? raw.cursorItemId.trim()
			: undefined;

	return {
		mode,
		exitMode,
		exitConditions,
		baseFps,
		maxFps,
		tapBoost,
		decayPerSec,
		allowTapCombo: Boolean(raw.allowTapCombo),
		chaseSpeedPx,
		catchRadiusPx,
		cursorItemId,
	};
}

/**
 * Evaluates step-local exit conditions according to `exitMode` ("any" | "all").
 * Always enforces the hard 300-second safety ceiling to guarantee termination.
 */
export function evaluateInteractiveExitConditions(
	config: Pick<PetInteractiveStepConfig, "exitMode" | "exitConditions">,
	locals: InteractiveStepLocals,
): boolean {
	if (
		Number.isFinite(locals.elapsed_sec) &&
		locals.elapsed_sec >= INTERACTIVE_SAFETY_MAX_DURATION_SEC - EXIT_EPSILON
	) {
		return true;
	}
	const conds = config.exitConditions;
	if (!Array.isArray(conds) || conds.length === 0) {
		return false;
	}
	const mode: PetInteractiveExitMode = config.exitMode === "all" ? "all" : "any";
	const matchesOne = (cond: PetInteractiveExitCondition): boolean => {
		if (cond.op !== "gte" || !Number.isFinite(cond.value)) {
			return false;
		}
		const actual = locals[cond.metric];
		if (typeof actual !== "number" || !Number.isFinite(actual)) {
			return false;
		}
		return actual >= cond.value - EXIT_EPSILON;
	};
	if (mode === "all") {
		return conds.every(matchesOne);
	}
	return conds.some(matchesOne);
}

/**
 * Quantized snapshot diff guard preventing 144Hz re-render storms when only sub-percent elapsed
 * time ticks forward with no visible visual or status-hint change.
 */
export function hasVisibleInteractiveSnapshotChange(
	prev: InteractiveStepSnapshot,
	next: InteractiveStepSnapshot,
): boolean {
	if (
		prev.mode !== next.mode ||
		prev.locals.tap_count !== next.locals.tap_count ||
		prev.locals.catch_count !== next.locals.catch_count ||
		prev.chaseDir !== next.chaseDir ||
		prev.mirrorX !== next.mirrorX ||
		prev.statusHint !== next.statusHint ||
		prev.cursorItemId !== next.cursorItemId ||
		prev.triggerItemId !== next.triggerItemId
	) {
		return true;
	}
	if (
		prev.chaseSpeedPx > CHASE_MOVING_THRESHOLD_PX !==
		next.chaseSpeedPx > CHASE_MOVING_THRESHOLD_PX
	) {
		return true;
	}
	if (Math.round(prev.progress * 100) !== Math.round(next.progress * 100)) {
		return true;
	}
	if (Math.round(prev.dynamicFps * 2) !== Math.round(next.dynamicFps * 2)) {
		return true;
	}
	return false;
}

/**
 * Extracts a safe pet-assets-relative file path from an item frame API URL
 * (e.g. `/api/pet/items/toy_kite/v1/001.png?modelId=local-a` -> `characters/local-a/items/toy_kite/001.png`
 * or `items/toy_kite/001.png` for the default character).
 * Returns empty string if the URL does not match the controlled item frame pattern.
 */
export function extractPetItemFrameRelPath(
	frameUrl: string | undefined | null,
	defaultModelId = "muxiaokui",
): string {
	if (!frameUrl) {
		return "";
	}
	try {
		const parsed = new URL(frameUrl, "http://127.0.0.1");
		const match = /^\/api\/pet\/items\/([a-z0-9][a-z0-9_-]{0,63})\/[^/]+\/([^/]+)$/i.exec(
			parsed.pathname,
		);
		if (!match) {
			return "";
		}
		const itemId = match[1];
		const filename = decodeURIComponent(match[2]);
		if (
			filename.length === 0 ||
			filename.includes("..") ||
			filename.includes("/") ||
			filename.includes("\\")
		) {
			return "";
		}
		const modelId = parsed.searchParams.get("modelId")?.trim() ?? "";
		if (modelId.length > 0 && modelId.toLowerCase() !== defaultModelId.toLowerCase()) {
			if (!/^[a-z0-9][a-z0-9_-]{0,63}$/i.test(modelId)) {
				return "";
			}
			return `characters/${modelId}/items/${itemId}/${filename}`;
		}
		return `items/${itemId}/${filename}`;
	} catch {
		return "";
	}
}

/**
 * Maps logical travel speed (px/s) smoothly onto sprite playback FPS for side-running animations.
 */
export function computeSideRunFps(speedPxPerSec: number, baseFps = 10): number {
	const safeBase = clampInteractiveNumber(baseFps, 1, 30);
	if (!Number.isFinite(speedPxPerSec) || speedPxPerSec <= 1) {
		return safeBase;
	}
	const ratio = clampInteractiveNumber(speedPxPerSec / 140, 0.55, 2.4);
	return Math.round(clampInteractiveNumber(safeBase * ratio, 1, 30) * 10) / 10;
}
