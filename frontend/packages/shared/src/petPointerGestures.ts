import {
	DESKTOP_SHELL_GAZE_ORIGIN_X_RATIO,
	DESKTOP_SHELL_GAZE_ORIGIN_Y_RATIO,
	DESKTOP_SHELL_GAZE_RADIUS_SCALE,
	PET_TRIGGER_DEFAULTS,
	PET_TRIGGER_LIMITS,
} from "./petRuleConstants.ts";
import type { PetInteractionRule, PetRuleTriggerType } from "./petRuleProtocol.ts";
import { getRuleTotalSteps } from "./petRuleTimeline.ts";
import type { PetRuleTriggerEvent } from "./petTriggerRegistry.ts";

const TWO_PI = Math.PI * 2;
const ORBIT_TURN_EPSILON = 1e-9;

export interface StagePoint {
	x: number;
	y: number;
}

export interface CursorOrbitTrackerOptions {
	minTurns?: number;
	windowMs?: number;
	minRadiusPx?: number;
	maxRadiusPx?: number;
	cooldownMs?: number;
}

export interface CursorOrbitSampleResult {
	triggered: boolean;
	turns: number;
}

export interface MultiRuleOrbitTrackerOptions {
	minRadiusPx?: number;
	maxRadiusPx?: number;
	defaultCooldownMs?: number;
}

export interface MultiRuleOrbitHit {
	ruleId: string;
	turns: number;
}

export interface MultiRuleOrbitSampleResult {
	triggered: boolean;
	hits: MultiRuleOrbitHit[];
	maxTurns: number;
}

/**
 * Standardized pointer coordinate sample fed simultaneously by browser DOM `pointermove`
 * and desktop-shell Win32 `__muxiaokuiPetGaze` inverse projection.
 */
export interface PetPointerSample {
	readonly x: number;
	readonly y: number;
	readonly anchorX: number;
	readonly anchorY: number;
	readonly nowMs: number;
}

export interface PetPointerGestureHit {
	readonly sensorId: string;
	readonly ruleId: string;
	readonly event: PetRuleTriggerEvent;
}

/**
 * Pluggable pointer gesture sensor contract (e.g. `cursor_orbit`, future `cursor_shake` / `pet_stroke`).
 * New mouse/pointer gestures implement this interface and register into `PetPointerGestureHub`
 * without coupling to Player React hooks or `PetRuleRuntimeController` internals.
 */
export interface PetPointerGestureSensor {
	readonly id: string;
	readonly triggerType: PetRuleTriggerType;
	syncRules(rules: readonly PetInteractionRule[]): void;
	recordSample(sample: PetPointerSample): readonly PetPointerGestureHit[];
	reset(): void;
}

/**
 * Exact inverse of `backend/internal/desktopshell/shell.go:computeNormalizedGaze`:
 * reconstructs the pointer position in stage client pixels from normalized desktop-shell gaze
 * `(nx, ny)` relative to the origin `(viewportWidth * 0.5, viewportHeight * 0.52)` and radius
 * `Math.max(viewportWidth, viewportHeight) * 1.4`.
 */
export function invertDesktopShellGazeToStagePoint(
	nx: number,
	ny: number,
	viewportWidth: number,
	viewportHeight: number,
): StagePoint {
	const w = Number.isFinite(viewportWidth) && viewportWidth > 0 ? viewportWidth : 0;
	const h = Number.isFinite(viewportHeight) && viewportHeight > 0 ? viewportHeight : 0;
	const clampedNx = Number.isFinite(nx) ? Math.max(-1, Math.min(1, nx)) : 0;
	const clampedNy = Number.isFinite(ny) ? Math.max(-1, Math.min(1, ny)) : 0;
	const radius = Math.max(w, h) * DESKTOP_SHELL_GAZE_RADIUS_SCALE;
	const x = w * DESKTOP_SHELL_GAZE_ORIGIN_X_RATIO + clampedNx * radius;
	const y = h * DESKTOP_SHELL_GAZE_ORIGIN_Y_RATIO + clampedNy * radius;
	return {
		x: x === 0 ? 0 : x,
		y: y === 0 ? 0 : y,
	};
}

interface OrbitDeltaSample {
	t: number;
	deltaAngle: number;
}

/**
 * Tracks continuous signed angular displacement of a pointer orbiting around the pet's head.
 * Opposite oscillations cancel out via signed summation, and out-of-band radii or stale points
 * are discarded so accidental mouse jitter never false-triggers dizziness.
 */
export class CursorOrbitTracker {
	private readonly minTurns: number;
	private readonly windowMs: number;
	private readonly minRadiusPx: number;
	private readonly maxRadiusPx: number;
	private readonly cooldownMs: number;

	private samples: OrbitDeltaSample[] = [];
	private lastSample: { t: number; angle: number } | null = null;
	private cooldownUntilMs: number | null = null;

	constructor(options?: CursorOrbitTrackerOptions) {
		this.minTurns =
			options?.minTurns != null && Number.isFinite(options.minTurns) && options.minTurns > 0
				? options.minTurns
				: PET_TRIGGER_DEFAULTS.orbitMinTurns;
		this.windowMs =
			options?.windowMs != null && Number.isFinite(options.windowMs) && options.windowMs > 0
				? options.windowMs
				: PET_TRIGGER_DEFAULTS.orbitWindowMs;
		this.minRadiusPx =
			options?.minRadiusPx != null &&
			Number.isFinite(options.minRadiusPx) &&
			options.minRadiusPx >= 0
				? options.minRadiusPx
				: PET_TRIGGER_LIMITS.orbitRadiusPx.min;
		const rawMaxRadius =
			options?.maxRadiusPx != null &&
			Number.isFinite(options.maxRadiusPx) &&
			options.maxRadiusPx > 0
				? options.maxRadiusPx
				: PET_TRIGGER_LIMITS.orbitRadiusPx.max;
		this.maxRadiusPx = Math.max(this.minRadiusPx, rawMaxRadius);
		this.cooldownMs =
			options?.cooldownMs != null && Number.isFinite(options.cooldownMs) && options.cooldownMs >= 0
				? options.cooldownMs
				: PET_TRIGGER_DEFAULTS.orbitCooldownMs;
	}

	private pruneExpired(nowMs: number): void {
		const cutoff = nowMs - this.windowMs;
		let dropCount = 0;
		while (dropCount < this.samples.length && this.samples[dropCount].t < cutoff) {
			dropCount += 1;
		}
		if (dropCount > 0) {
			this.samples.splice(0, dropCount);
		}
	}

	private computeTurns(): number {
		let netAngle = 0;
		for (const sample of this.samples) {
			netAngle += sample.deltaAngle;
		}
		return Math.abs(netAngle) / TWO_PI;
	}

	recordPoint(
		x: number,
		y: number,
		centerX: number,
		centerY: number,
		nowMs: number,
	): CursorOrbitSampleResult {
		if (
			!Number.isFinite(x) ||
			!Number.isFinite(y) ||
			!Number.isFinite(centerX) ||
			!Number.isFinite(centerY) ||
			!Number.isFinite(nowMs)
		) {
			return { triggered: false, turns: 0 };
		}

		if (this.cooldownUntilMs !== null) {
			if (nowMs < this.cooldownUntilMs) {
				return { triggered: false, turns: 0 };
			}
			this.cooldownUntilMs = null;
		}

		if (this.lastSample !== null && nowMs < this.lastSample.t) {
			return { triggered: false, turns: this.computeTurns() };
		}

		this.pruneExpired(nowMs);

		const dx = x - centerX;
		const dy = y - centerY;
		const radius = Math.hypot(dx, dy);
		if (radius < this.minRadiusPx || radius > this.maxRadiusPx) {
			this.lastSample = null;
			return { triggered: false, turns: this.computeTurns() };
		}

		const angle = Math.atan2(dy, dx);
		if (this.lastSample === null || nowMs - this.lastSample.t > this.windowMs) {
			if (this.lastSample !== null && nowMs - this.lastSample.t > this.windowMs) {
				this.samples = [];
			}
			this.lastSample = { t: nowMs, angle };
			return { triggered: false, turns: this.computeTurns() };
		}

		let delta = angle - this.lastSample.angle;
		while (delta > Math.PI) {
			delta -= TWO_PI;
		}
		while (delta <= -Math.PI) {
			delta += TWO_PI;
		}
		if (Math.abs(Math.abs(delta) - Math.PI) >= 1e-9 && delta !== 0) {
			this.samples.push({ t: nowMs, deltaAngle: delta });
		}
		this.lastSample = { t: nowMs, angle };

		const turns = this.computeTurns();
		if (turns + ORBIT_TURN_EPSILON >= this.minTurns) {
			this.samples = [];
			this.lastSample = null;
			this.cooldownUntilMs = this.cooldownMs > 0 ? nowMs + this.cooldownMs : null;
			return { triggered: true, turns };
		}

		return { triggered: false, turns };
	}

	reset(): void {
		this.samples = [];
		this.lastSample = null;
		this.cooldownUntilMs = null;
	}
}

interface OrbitTrackEntry {
	ruleId: string;
	minTurns: number;
	windowMs: number;
	cooldownMs: number;
	tracker: CursorOrbitTracker;
}

/**
 * Maintains an isolated `CursorOrbitTracker` per enabled `cursor_orbit` rule so
 * triggering a low-turn rule never clears the accumulated arc of a higher-turn rule.
 */
export class MultiRuleCursorOrbitTracker {
	private readonly minRadiusPx?: number;
	private readonly maxRadiusPx?: number;
	private readonly defaultCooldownMs: number;
	private readonly tracks = new Map<string, OrbitTrackEntry>();

	constructor(options?: MultiRuleOrbitTrackerOptions) {
		this.minRadiusPx = options?.minRadiusPx;
		this.maxRadiusPx = options?.maxRadiusPx;
		this.defaultCooldownMs =
			options?.defaultCooldownMs != null &&
			Number.isFinite(options.defaultCooldownMs) &&
			options.defaultCooldownMs >= 0
				? options.defaultCooldownMs
				: PET_TRIGGER_DEFAULTS.orbitCooldownMs;
	}

	syncRules(rules: readonly PetInteractionRule[]): void {
		const activeTrackKeys = new Set<string>();
		for (const rule of rules) {
			if (!rule.enabled || getRuleTotalSteps(rule) === 0 || !Array.isArray(rule.triggers)) {
				continue;
			}
			const cooldownMs =
				Number.isFinite(rule.cooldownMs) && rule.cooldownMs >= 0
					? rule.cooldownMs
					: this.defaultCooldownMs;
			for (let ti = 0; ti < rule.triggers.length; ti++) {
				const trigger = rule.triggers[ti];
				if (!trigger || trigger.type !== "cursor_orbit") {
					continue;
				}
				const trackKey = `${rule.id}#${ti}`;
				activeTrackKeys.add(trackKey);
				const minTurns =
					trigger.minTurns != null && Number.isFinite(trigger.minTurns) && trigger.minTurns > 0
						? trigger.minTurns
						: PET_TRIGGER_DEFAULTS.orbitMinTurns;
				const windowMs =
					trigger.windowMs != null && Number.isFinite(trigger.windowMs) && trigger.windowMs > 0
						? trigger.windowMs
						: PET_TRIGGER_DEFAULTS.orbitWindowMs;

				const existing = this.tracks.get(trackKey);
				if (
					existing &&
					existing.minTurns === minTurns &&
					existing.windowMs === windowMs &&
					existing.cooldownMs === cooldownMs
				) {
					continue;
				}
				this.tracks.set(trackKey, {
					ruleId: rule.id,
					minTurns,
					windowMs,
					cooldownMs,
					tracker: new CursorOrbitTracker({
						minTurns,
						windowMs,
						minRadiusPx: this.minRadiusPx,
						maxRadiusPx: this.maxRadiusPx,
						cooldownMs,
					}),
				});
			}
		}

		for (const key of Array.from(this.tracks.keys())) {
			if (!activeTrackKeys.has(key)) {
				this.tracks.delete(key);
			}
		}
	}

	getTrackedRuleIds(): string[] {
		const ids = new Set<string>();
		for (const entry of this.tracks.values()) {
			ids.add(entry.ruleId);
		}
		return Array.from(ids);
	}

	recordPoint(
		x: number,
		y: number,
		centerX: number,
		centerY: number,
		nowMs: number,
	): MultiRuleOrbitSampleResult {
		if (this.tracks.size === 0) {
			return { triggered: false, hits: [], maxTurns: 0 };
		}

		const hits: MultiRuleOrbitHit[] = [];
		let maxTurns = 0;
		for (const entry of this.tracks.values()) {
			const res = entry.tracker.recordPoint(x, y, centerX, centerY, nowMs);
			if (res.turns > maxTurns) {
				maxTurns = res.turns;
			}
			if (res.triggered) {
				hits.push({ ruleId: entry.ruleId, turns: res.turns });
			}
		}
		return {
			triggered: hits.length > 0,
			hits,
			maxTurns,
		};
	}

	reset(): void {
		for (const entry of this.tracks.values()) {
			entry.tracker.reset();
		}
	}
}

export class CursorOrbitGestureSensor implements PetPointerGestureSensor {
	readonly id = "cursor_orbit";
	readonly triggerType = "cursor_orbit" as const;
	readonly tracker: MultiRuleCursorOrbitTracker;

	constructor(options?: MultiRuleOrbitTrackerOptions) {
		this.tracker = new MultiRuleCursorOrbitTracker(options);
	}

	syncRules(rules: readonly PetInteractionRule[]): void {
		this.tracker.syncRules(rules);
	}

	recordSample(sample: PetPointerSample): readonly PetPointerGestureHit[] {
		const res = this.tracker.recordPoint(
			sample.x,
			sample.y,
			sample.anchorX,
			sample.anchorY,
			sample.nowMs,
		);
		if (!res.triggered) {
			return [];
		}
		return res.hits.map((hit) => ({
			sensorId: this.id,
			ruleId: hit.ruleId,
			event: { type: "cursor_orbit", turns: hit.turns },
		}));
	}

	reset(): void {
		this.tracker.reset();
	}
}

/**
 * Multiplexes incoming pointer samples across all registered `PetPointerGestureSensor`s.
 */
export class PetPointerGestureHub {
	private readonly sensors = new Map<string, PetPointerGestureSensor>();
	private syncedRules: readonly PetInteractionRule[] = [];

	constructor(initialSensors?: readonly PetPointerGestureSensor[]) {
		if (initialSensors) {
			for (const sensor of initialSensors) {
				this.sensors.set(sensor.id, sensor);
			}
		}
	}

	registerSensor(sensor: PetPointerGestureSensor): void {
		this.sensors.set(sensor.id, sensor);
		if (this.syncedRules.length > 0) {
			sensor.syncRules(this.syncedRules);
		}
	}

	unregisterSensor(sensorId: string): boolean {
		return this.sensors.delete(sensorId);
	}

	getSensor<TSensor extends PetPointerGestureSensor = PetPointerGestureSensor>(
		sensorId: string,
	): TSensor | undefined {
		return this.sensors.get(sensorId) as TSensor | undefined;
	}

	listSensors(): PetPointerGestureSensor[] {
		return Array.from(this.sensors.values());
	}

	syncRules(rules: readonly PetInteractionRule[]): void {
		this.syncedRules = rules;
		for (const sensor of this.sensors.values()) {
			sensor.syncRules(rules);
		}
	}

	recordSample(
		sample: PetPointerSample,
		shouldSample?: (sensor: PetPointerGestureSensor) => boolean,
	): PetPointerGestureHit[] {
		const hits: PetPointerGestureHit[] = [];
		for (const sensor of this.sensors.values()) {
			if (shouldSample && !shouldSample(sensor)) {
				continue;
			}
			const sensorHits = sensor.recordSample(sample);
			for (const hit of sensorHits) {
				hits.push(hit);
			}
		}
		return hits;
	}

	reset(): void {
		for (const sensor of this.sensors.values()) {
			sensor.reset();
		}
	}
}
