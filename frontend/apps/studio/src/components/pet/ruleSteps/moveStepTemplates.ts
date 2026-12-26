import {
	DEFAULT_MOVE_DURATION_MS,
	DEFAULT_MOVE_MOTION_STYLE,
	DEFAULT_MOVE_SPEED_PX,
	MAX_MOVE_DISTANCE_PX,
	MIN_MOVE_DISTANCE_PX,
	type PetMoveMotionStyle,
	type PetMoveStepConfig,
	type PetMoveStepDirection,
	type PetMoveStepMode,
	type PetRuleStep,
	normalizeMoveStepConfig,
} from "@muxiaokui/shared";

let moveStepUidCounter = 1;

export const MOVE_MODE_OPTIONS: readonly {
	value: PetMoveStepMode;
	label: string;
	shortLabel: string;
	description: string;
}[] = [
	{
		value: "horizontal",
		label: "水平走动 (horizontal)",
		shortLabel: "水平漫步",
		description: "沿当前高度在桌面左右平稳走动，贴边自动停步或折返",
	},
	{
		value: "plane_2d",
		label: "全屏 2D 漫步 (plane_2d)",
		shortLabel: "2D 漫步",
		description: "在屏幕工作区内沿 2D 平面自由斜向漫步，始终安全不出屏",
	},
];

export const MOVE_DIRECTION_OPTIONS: readonly {
	value: PetMoveStepDirection;
	label: string;
}[] = [
	{ value: "random", label: "随机方向" },
	{ value: "left", label: "向左" },
	{ value: "right", label: "向右" },
];

export const MOVE_MOTION_STYLE_OPTIONS: readonly {
	value: PetMoveMotionStyle;
	label: string;
}[] = [
	{ value: "glide", label: "平稳滑行" },
	{ value: "hop", label: "蹦跳移动" },
];

export function createDefaultMoveConfig(mode: PetMoveStepMode = "horizontal"): PetMoveStepConfig {
	return {
		mode,
		...(mode === "horizontal" ? { direction: "random" as const } : {}),
		motionStyle: DEFAULT_MOVE_MOTION_STYLE,
		speedPx: DEFAULT_MOVE_SPEED_PX,
		durationMs: DEFAULT_MOVE_DURATION_MS,
	};
}

export function createDefaultMoveStepWithUid(
	uid: string,
	mode: PetMoveStepMode = "horizontal",
	overrides?: Partial<
		Omit<PetRuleStep, "kind" | "durationMs" | "quickAction" | "interactive" | "move">
	>,
) {
	let resolvedUid = uid;
	if (!resolvedUid) {
		moveStepUidCounter += 1;
		resolvedUid = `step-move-${moveStepUidCounter}`;
	}
	return {
		_uid: resolvedUid,
		kind: "move" as const,
		...overrides,
		move: createDefaultMoveConfig(mode),
	};
}

export function adaptMoveConfigForMode(
	prev: PetMoveStepConfig | undefined,
	nextMode: PetMoveStepMode,
): PetMoveStepConfig {
	const base = normalizeMoveConfigForWire(prev);
	const out: PetMoveStepConfig = {
		mode: nextMode,
		motionStyle: base.motionStyle,
		speedPx: base.speedPx,
		durationMs: base.durationMs,
	};
	if (nextMode === "horizontal") {
		out.direction =
			prev?.direction === "left" || prev?.direction === "right" ? prev.direction : "random";
	}
	if (base.minDistancePx != null) {
		out.minDistancePx = base.minDistancePx;
	}
	if (base.maxDistancePx != null) {
		out.maxDistancePx = base.maxDistancePx;
	}
	return out;
}

export function normalizeMoveConfigForWire(cfg?: PetMoveStepConfig | null): PetMoveStepConfig {
	const mode: PetMoveStepMode = cfg?.mode === "plane_2d" ? "plane_2d" : "horizontal";
	const speedPx =
		cfg?.speedPx != null && Number.isFinite(cfg.speedPx)
			? Math.round(cfg.speedPx)
			: DEFAULT_MOVE_SPEED_PX;
	const durationMs =
		cfg?.durationMs != null && Number.isFinite(cfg.durationMs) && cfg.durationMs > 0
			? Math.round(cfg.durationMs)
			: DEFAULT_MOVE_DURATION_MS;
	const out: PetMoveStepConfig = {
		mode,
		motionStyle: cfg?.motionStyle === "hop" ? "hop" : DEFAULT_MOVE_MOTION_STYLE,
		speedPx,
		durationMs,
	};
	if (mode === "horizontal") {
		out.direction =
			cfg?.direction === "left" || cfg?.direction === "right" ? cfg.direction : "random";
	}
	if (cfg?.minDistancePx != null && Number.isFinite(cfg.minDistancePx) && cfg.minDistancePx > 0) {
		out.minDistancePx = Math.round(cfg.minDistancePx);
	}
	if (cfg?.maxDistancePx != null && Number.isFinite(cfg.maxDistancePx) && cfg.maxDistancePx > 0) {
		out.maxDistancePx = Math.round(cfg.maxDistancePx);
	}
	return out;
}

export function formatMoveStepSummary(cfg?: PetMoveStepConfig | null): string {
	const norm = normalizeMoveStepConfig(cfg);
	const sec = (norm.durationMs / 1000).toFixed(1);
	return norm.mode === "plane_2d" ? `🚶 2D 漫步 ${sec}s` : `🚶 水平漫步 ${sec}s`;
}

export function parseOptionalMoveDistancePx(raw: string): number | undefined | null {
	const trimmed = raw.trim();
	if (!trimmed) {
		return undefined;
	}
	const parsed = Number(trimmed);
	if (!Number.isFinite(parsed) || parsed <= 0) {
		return null;
	}
	return Math.round(Math.max(MIN_MOVE_DISTANCE_PX, Math.min(MAX_MOVE_DISTANCE_PX, parsed)));
}

export function patchMoveDistanceRange(
	prev: PetMoveStepConfig,
	bound: "min" | "max",
	next: number | undefined,
): PetMoveStepConfig {
	if (bound === "min") {
		return {
			...prev,
			minDistancePx: next,
			...(next != null && prev.maxDistancePx != null && prev.maxDistancePx < next
				? { maxDistancePx: next }
				: {}),
		};
	}
	return {
		...prev,
		maxDistancePx: next,
		...(next != null && prev.minDistancePx != null && prev.minDistancePx > next
			? { minDistancePx: next }
			: {}),
	};
}

export function formatMoveStepDetails(cfg?: PetMoveStepConfig | null): string {
	const norm = normalizeMoveStepConfig(cfg);
	const parts: string[] = [formatMoveStepSummary(cfg)];
	if (norm.mode === "horizontal") {
		const dirLabel =
			norm.direction === "left" ? "向左" : norm.direction === "right" ? "向右" : "随机方向";
		parts.push(dirLabel);
	}
	parts.push(norm.motionStyle === "hop" ? "蹦跳移动" : "平稳滑行");
	parts.push(`${Math.round(norm.speedPx)}px/s`);
	if (norm.minDistancePx != null || norm.maxDistancePx != null) {
		const minText = norm.minDistancePx != null ? `${Math.round(norm.minDistancePx)}` : "不限";
		const maxText = norm.maxDistancePx != null ? `${Math.round(norm.maxDistancePx)}` : "不限";
		parts.push(`距离 ${minText}~${maxText}px`);
	}
	return parts.join(" · ");
}

export function getStepEffectiveDurationMs(
	step: Pick<PetRuleStep, "kind" | "durationMs" | "move">,
): number {
	if (step.kind === "interactive") {
		return 0;
	}
	if (step.kind === "move") {
		return normalizeMoveStepConfig(step.move).durationMs;
	}
	return step.durationMs ?? 0;
}
