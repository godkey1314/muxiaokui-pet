import {
	DEFAULT_INTERACTIVE_BASE_FPS,
	DEFAULT_INTERACTIVE_CHASE_BASE_FPS,
	DEFAULT_INTERACTIVE_DECAY_PER_SEC,
	DEFAULT_INTERACTIVE_MAX_FPS,
	DEFAULT_INTERACTIVE_TAP_BOOST,
	INTERACTIVE_SAFETY_MAX_DURATION_SEC,
	type InteractiveChaseTelemetry,
	type InteractiveRunnerAdvanceResult,
	type InteractiveStepLocals,
	type InteractiveStepRunnerOptions,
	type InteractiveStepSnapshot,
	type InteractiveTapResult,
	clampInteractiveNumber,
	computeSideRunFps,
	evaluateInteractiveExitConditions,
	hasVisibleInteractiveSnapshotChange,
	normalizeInteractiveStepConfig,
} from "./petInteractiveStepConfig.ts";
import type { PetInteractiveStepConfig } from "./protocol.ts";

export * from "./petInteractiveStepConfig.ts";

const DEFAULT_ENERGY_REFERENCE = 18;
const SPRINT_ENERGY_RATIO_THRESHOLD = 0.72;
const MAX_STEP_TICK_DT_MS = 250;

/**
 * Pure headless stepper for a single `kind === "interactive"` rule step (zero React/DOM).
 * Owns step-local gameplay variables (`elapsed_sec`, `tap_count`, `energy`, `catch_count`)
 * and signals completion as soon as `exitMode` + `exitConditions` (or the 300s safety limit) are met.
 */
export class InteractiveStepRunner {
	private readonly config: PetInteractiveStepConfig;
	private readonly label: string;
	private readonly triggerItemId: string | null;
	private readonly cursorItemId: string | null;
	private readonly startedAtMs: number;
	private readonly energyCap: number;
	private readonly energyTarget: number | null;
	private readonly tapTarget: number | null;
	private readonly elapsedTargetSec: number | null;
	private readonly catchTarget: number | null;

	private lastTickMs: number;
	private elapsedMs = 0;
	private tapCount = 0;
	private energy = 0;
	private catchCount = 0;
	private chaseDir: -1 | 0 | 1 = 0;
	private lastNonZeroDir: -1 | 1 = 1;
	private chaseSpeedPx = 0;
	private chaseDistPx = 999;
	private completed = false;
	private snapshot: InteractiveStepSnapshot;

	constructor(options: InteractiveStepRunnerOptions) {
		this.config = normalizeInteractiveStepConfig(options.config);
		this.label = options.label?.trim() ?? "";
		const cleanTriggerId = options.triggerItemId?.trim() || null;
		this.triggerItemId = cleanTriggerId;
		this.cursorItemId = this.config.cursorItemId ?? cleanTriggerId;
		const safeStart = Number.isFinite(options.startedAtMs) ? options.startedAtMs : 0;
		this.startedAtMs = safeStart;
		this.lastTickMs = safeStart;

		let minEnergy: number | null = null;
		let maxEnergy = 100;
		let minTap: number | null = null;
		let minElapsed: number | null = null;
		let minCatch: number | null = null;
		for (const cond of this.config.exitConditions) {
			if (cond.metric === "energy") {
				minEnergy = minEnergy === null ? cond.value : Math.min(minEnergy, cond.value);
				maxEnergy = Math.max(maxEnergy, cond.value);
			} else if (cond.metric === "tap_count") {
				minTap = minTap === null ? cond.value : Math.min(minTap, cond.value);
			} else if (cond.metric === "elapsed_sec") {
				minElapsed = minElapsed === null ? cond.value : Math.min(minElapsed, cond.value);
			} else if (cond.metric === "catch_count") {
				minCatch = minCatch === null ? cond.value : Math.min(minCatch, cond.value);
			}
		}
		this.energyCap = maxEnergy;
		this.energyTarget = minEnergy;
		this.tapTarget = minTap;
		this.elapsedTargetSec = minElapsed;
		this.catchTarget = minCatch;
		this.snapshot = this.buildSnapshot();
	}

	getConfig(): PetInteractiveStepConfig {
		return this.config;
	}

	getSnapshot(): InteractiveStepSnapshot {
		return this.snapshot;
	}

	isCompleted(): boolean {
		return this.completed;
	}

	private getLocals(): InteractiveStepLocals {
		return {
			elapsed_sec: this.elapsedMs / 1000,
			tap_count: this.tapCount,
			energy: this.energy,
			catch_count: this.catchCount,
		};
	}

	private advanceClockInternal(nowMs: number): void {
		if (this.completed) {
			return;
		}
		const safeNow = Number.isFinite(nowMs) ? nowMs : this.lastTickMs;
		const dtMs = Math.max(0, Math.min(MAX_STEP_TICK_DT_MS, safeNow - this.lastTickMs));
		const dtSec = dtMs / 1000;
		this.lastTickMs = safeNow;
		this.elapsedMs = Math.max(0, safeNow - this.startedAtMs);

		if (this.config.mode === "tap_accelerate") {
			const decay = this.config.decayPerSec ?? DEFAULT_INTERACTIVE_DECAY_PER_SEC;
			if (decay > 0 && dtSec > 0) {
				this.energy = Math.max(0, this.energy - decay * dtSec);
			}
		}

		if (evaluateInteractiveExitConditions(this.config, this.getLocals())) {
			this.completed = true;
		}
	}

	tick(nowMs: number): InteractiveRunnerAdvanceResult {
		if (this.completed) {
			return { snapshot: this.snapshot, changed: false, completed: true };
		}
		this.advanceClockInternal(nowMs);
		const next = this.buildSnapshot();
		const changed = this.completed || hasVisibleInteractiveSnapshotChange(this.snapshot, next);
		this.snapshot = next;
		return { snapshot: next, changed, completed: this.completed };
	}

	tap(nowMs: number): InteractiveTapResult {
		if (this.completed) {
			return {
				accepted: false,
				comboBurst: false,
				completed: true,
				dynamicFps: this.snapshot.dynamicFps,
				progress: this.snapshot.progress,
			};
		}
		this.advanceClockInternal(nowMs);
		if (this.completed) {
			this.snapshot = this.buildSnapshot();
			return {
				accepted: false,
				comboBurst: false,
				completed: true,
				dynamicFps: this.snapshot.dynamicFps,
				progress: 1,
			};
		}

		if (this.config.mode === "tap_accelerate") {
			this.tapCount += 1;
			const boost = this.config.tapBoost ?? DEFAULT_INTERACTIVE_TAP_BOOST;
			this.energy = Math.min(this.energyCap, this.energy + boost);
			if (evaluateInteractiveExitConditions(this.config, this.getLocals())) {
				this.completed = true;
			}
			this.snapshot = this.buildSnapshot();
			return {
				accepted: true,
				comboBurst: this.completed,
				completed: this.completed,
				dynamicFps: this.snapshot.dynamicFps,
				progress: this.snapshot.progress,
			};
		}

		if (
			this.config.mode === "timed_performance" &&
			(this.config.allowTapCombo || this.tapTarget !== null)
		) {
			this.tapCount += 1;
			const hasVisualCombo = Boolean(this.config.allowTapCombo);
			if (evaluateInteractiveExitConditions(this.config, this.getLocals())) {
				this.completed = true;
			}
			this.snapshot = this.buildSnapshot();
			return {
				accepted: true,
				comboBurst: hasVisualCombo,
				completed: this.completed,
				dynamicFps: this.snapshot.dynamicFps,
				progress: this.snapshot.progress,
			};
		}

		return {
			accepted: false,
			comboBurst: false,
			completed: false,
			dynamicFps: this.snapshot.dynamicFps,
			progress: this.snapshot.progress,
		};
	}

	updateChaseTelemetry(
		telemetry: InteractiveChaseTelemetry,
		nowMs: number,
	): InteractiveRunnerAdvanceResult {
		if (this.completed || this.config.mode !== "cursor_chase") {
			return { snapshot: this.snapshot, changed: false, completed: this.completed };
		}
		this.advanceClockInternal(nowMs);
		if (this.completed) {
			this.snapshot = this.buildSnapshot();
			return { snapshot: this.snapshot, changed: true, completed: true };
		}

		if (telemetry.dir !== undefined && Number.isFinite(telemetry.dir)) {
			const nextDir: -1 | 0 | 1 = telemetry.dir > 0 ? 1 : telemetry.dir < 0 ? -1 : 0;
			this.chaseDir = nextDir;
			if (nextDir !== 0) {
				this.lastNonZeroDir = nextDir;
			}
		}
		if (telemetry.speed !== undefined && Number.isFinite(telemetry.speed)) {
			this.chaseSpeedPx = Math.max(0, telemetry.speed);
		}
		if (telemetry.dist !== undefined && Number.isFinite(telemetry.dist)) {
			this.chaseDistPx = Math.max(0, telemetry.dist);
		}
		if (telemetry.caughtCount !== undefined && Number.isFinite(telemetry.caughtCount)) {
			this.catchCount = Math.max(this.catchCount, Math.floor(telemetry.caughtCount));
		}

		if (evaluateInteractiveExitConditions(this.config, this.getLocals())) {
			this.completed = true;
		}
		const next = this.buildSnapshot();
		const changed = this.completed || hasVisibleInteractiveSnapshotChange(this.snapshot, next);
		this.snapshot = next;
		return { snapshot: next, changed, completed: this.completed };
	}

	private computeProgress(locals: InteractiveStepLocals): number {
		if (this.completed) {
			return 1;
		}
		const conds = this.config.exitConditions;
		if (conds.length === 0) {
			return clampInteractiveNumber(
				locals.elapsed_sec / INTERACTIVE_SAFETY_MAX_DURATION_SEC,
				0,
				0.999,
			);
		}
		const ratios = conds.map((c) =>
			c.value > 0 ? clampInteractiveNumber(locals[c.metric] / c.value, 0, 1) : 1,
		);
		if (this.config.exitMode === "all") {
			const avg = ratios.reduce((acc, r) => acc + r, 0) / ratios.length;
			return clampInteractiveNumber(avg, 0, 0.999);
		}
		return clampInteractiveNumber(Math.max(...ratios), 0, 0.999);
	}

	private buildSnapshot(): InteractiveStepSnapshot {
		const locals = this.getLocals();
		const progress = this.computeProgress(locals);
		const prefix = this.label ? `${this.label} · ` : "";

		let dynamicFps = this.config.baseFps ?? DEFAULT_INTERACTIVE_BASE_FPS;
		let mirrorX = false;
		let statusHint = this.label;

		if (this.config.mode === "tap_accelerate") {
			const baseFps = this.config.baseFps ?? DEFAULT_INTERACTIVE_BASE_FPS;
			const maxFps = this.config.maxFps ?? DEFAULT_INTERACTIVE_MAX_FPS;
			const energyRatio =
				this.energyTarget !== null
					? clampInteractiveNumber(this.energy / this.energyTarget, 0, 1)
					: this.tapTarget !== null
						? clampInteractiveNumber(this.tapCount / this.tapTarget, 0, 1)
						: clampInteractiveNumber(this.energy / DEFAULT_ENERGY_REFERENCE, 0, 1);
			dynamicFps = Math.round((baseFps + (maxFps - baseFps) * energyRatio) * 10) / 10;
			statusHint =
				energyRatio >= SPRINT_ENERGY_RATIO_THRESHOLD
					? `${prefix}冲刺加速中！`
					: `${prefix}连续点她加速`;
		} else if (this.config.mode === "timed_performance") {
			if (this.elapsedTargetSec !== null) {
				const remainSec = Math.max(0, Math.ceil(this.elapsedTargetSec - locals.elapsed_sec));
				statusHint = this.config.allowTapCombo
					? `${prefix}剩余 ${remainSec} 秒（点击可互动反馈）`
					: `${prefix}剩余 ${remainSec} 秒`;
			} else if (this.tapTarget !== null) {
				statusHint = `${prefix}已点击 ${this.tapCount}/${this.tapTarget} 次`;
			} else {
				statusHint = `${prefix}演出进行中`;
			}
		} else if (this.config.mode === "cursor_chase") {
			dynamicFps = computeSideRunFps(
				this.chaseSpeedPx,
				this.config.baseFps ?? DEFAULT_INTERACTIVE_CHASE_BASE_FPS,
			);
			mirrorX = this.lastNonZeroDir < 0;
			if (this.catchTarget !== null) {
				statusHint = `${prefix}已抓到 ${this.catchCount}/${this.catchTarget} 次（打开菜单或 ESC 结束）`;
			} else if (this.elapsedTargetSec !== null) {
				const remainSec = Math.max(0, Math.ceil(this.elapsedTargetSec - locals.elapsed_sec));
				statusHint = `${prefix}追逐剩余 ${remainSec} 秒（打开菜单或 ESC 结束）`;
			} else {
				statusHint = `${prefix}跨屏追逐中（打开菜单或 ESC 结束）`;
			}
		}

		return {
			mode: this.config.mode,
			progress,
			locals,
			dynamicFps,
			chaseDir: this.chaseDir,
			chaseSpeedPx: this.chaseSpeedPx,
			chaseDistPx: this.chaseDistPx,
			mirrorX,
			statusHint,
			cursorItemId: this.cursorItemId,
			triggerItemId: this.triggerItemId,
		};
	}
}
