export interface BrowserChaseTelemetryInput {
	cursorX: number;
	cursorY: number;
	petAnchorX: number;
	petAnchorY: number;
	catchRadius: number;
	maxSpeed: number;
	prevDir: -1 | 1;
	armed: boolean;
	caughtCount: number;
	lastCatchAtMs: number;
	nowMs: number;
}

export interface BrowserChaseTelemetryResult {
	dir: -1 | 1;
	speed: number;
	dist: number;
	armed: boolean;
	caughtCount: number;
	lastCatchAtMs: number;
	justCaught: boolean;
}

const CATCH_COOLDOWN_MS = 900;
const DIR_FLIP_DEADBAND_PX = 6;
const ARM_DISTANCE_MULTIPLIER = 1.25;
const MIN_DEADZONE_PX = 14;
const DEADZONE_RADIUS_RATIO = 0.35;
const SPEED_RAMP_DISTANCE_PX = 120;
const SPEED_RAMP_BASE_RATIO = 0.35;

export function computeBrowserChaseTelemetry(
	input: BrowserChaseTelemetryInput,
): BrowserChaseTelemetryResult {
	const dx = input.cursorX - input.petAnchorX;
	const dy = input.cursorY - input.petAnchorY;
	const dist = Math.hypot(dx, dy);

	const deadZone = Math.max(MIN_DEADZONE_PX, input.catchRadius * DEADZONE_RADIUS_RATIO);
	const speed =
		dist > deadZone
			? Math.min(
					input.maxSpeed,
					input.maxSpeed *
						Math.min(1, (dist - deadZone) / SPEED_RAMP_DISTANCE_PX + SPEED_RAMP_BASE_RATIO),
				)
			: 0;

	const dir: -1 | 1 = Math.abs(dx) > DIR_FLIP_DEADBAND_PX ? (dx > 0 ? 1 : -1) : input.prevDir;

	let armed = input.armed;
	if (!armed && dist > input.catchRadius * ARM_DISTANCE_MULTIPLIER) {
		armed = true;
	}

	let caughtCount = input.caughtCount;
	let lastCatchAtMs = input.lastCatchAtMs;
	let justCaught = false;
	if (armed && dist <= input.catchRadius && input.nowMs - lastCatchAtMs >= CATCH_COOLDOWN_MS) {
		caughtCount += 1;
		lastCatchAtMs = input.nowMs;
		justCaught = true;
	}

	return {
		dir,
		speed,
		dist,
		armed,
		caughtCount,
		lastCatchAtMs,
		justCaught,
	};
}
