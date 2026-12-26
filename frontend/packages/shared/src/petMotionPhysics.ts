export const SQUASH_STRETCH_LIMIT = 0.42;

function clamp(value: number, min: number, max: number): number {
	if (!Number.isFinite(value)) {
		return min;
	}
	return Math.max(min, Math.min(max, value));
}

function finiteOr(value: number | undefined, fallback: number): number {
	return value != null && Number.isFinite(value) ? value : fallback;
}

export interface SpringDamperOptions {
	stiffness?: number;
	damping?: number;
	limit?: number;
	initialValue?: number;
}

/**
 * Frame-rate-independent damped harmonic oscillator for tactile squash-and-stretch,
 * bounce recovery, and inertial sway without React re-renders.
 */
export class SpringDamper {
	private readonly stiffness: number;
	private readonly damping: number;
	private readonly limit: number;
	private value: number;
	private velocity = 0;

	constructor(options: SpringDamperOptions = {}) {
		this.stiffness = Math.max(1, finiteOr(options.stiffness, 260));
		this.damping = Math.max(0.5, finiteOr(options.damping, 15));
		this.limit = Math.max(0.01, finiteOr(options.limit, SQUASH_STRETCH_LIMIT));
		this.value = clamp(finiteOr(options.initialValue, 0), -this.limit, this.limit);
	}

	getValue(): number {
		return this.value;
	}

	getVelocity(): number {
		return this.velocity;
	}

	impulse(deltaVelocity: number): void {
		if (!Number.isFinite(deltaVelocity)) {
			return;
		}
		this.velocity = clamp(this.velocity + deltaVelocity, -this.limit * 60, this.limit * 60);
	}

	reset(value = 0): void {
		this.value = clamp(finiteOr(value, 0), -this.limit, this.limit);
		this.velocity = 0;
	}

	step(target: number, dtSec: number): number {
		if (!Number.isFinite(target) || !Number.isFinite(dtSec) || dtSec <= 0) {
			return this.value;
		}
		// Sub-step large frame gaps so spring integration never blows up after background tab wake.
		let remaining = Math.min(dtSec, 0.12);
		const safeTarget = clamp(target, -this.limit, this.limit);
		while (remaining > 0) {
			const h = Math.min(remaining, 1 / 60);
			const accel = (safeTarget - this.value) * this.stiffness - this.velocity * this.damping;
			this.velocity += accel * h;
			this.value += this.velocity * h;
			if (Math.abs(this.value) > this.limit) {
				this.value = Math.sign(this.value) * this.limit;
				this.velocity = 0;
			}
			remaining -= h;
		}
		if (Math.abs(safeTarget - this.value) < 0.0004 && Math.abs(this.velocity) < 0.004) {
			this.value = safeTarget;
			this.velocity = 0;
		}
		return this.value;
	}

	isSettled(target = 0): boolean {
		const safeTarget = clamp(finiteOr(target, 0), -this.limit, this.limit);
		return Math.abs(safeTarget - this.value) < 0.0005 && Math.abs(this.velocity) < 0.005;
	}
}

export interface SquashStretchResult {
	scaleX: number;
	scaleY: number;
	translateYPx: number;
	cssTransform: string;
}

/**
 * Converts a scalar squash value (+ = squashed wider/shorter, - = stretched taller/slimmer)
 * and optional vertical lift & horizontal tilt into an area-preserving GPU CSS transform.
 */
export function computeSquashStretchTransform(params: {
	squash: number;
	liftPx?: number;
	tiltDeg?: number;
}): SquashStretchResult {
	const sq = clamp(finiteOr(params.squash, 0), -SQUASH_STRETCH_LIMIT, SQUASH_STRETCH_LIMIT);
	const liftPx = clamp(finiteOr(params.liftPx, 0), -260, 120);
	const tiltDeg = clamp(finiteOr(params.tiltDeg, 0), -35, 35);
	const scaleX = 1 + sq * 0.55;
	const scaleY = 1 - sq * 0.65;
	const translateYPx = -liftPx;

	const cleanTx = Math.abs(translateYPx) < 0.05 ? 0 : translateYPx;
	const cleanTilt = Math.abs(tiltDeg) < 0.05 ? 0 : tiltDeg;
	const cssTransform = `translate3d(0, ${cleanTx.toFixed(2)}px, 0) rotate(${cleanTilt.toFixed(2)}deg) scale(${scaleX.toFixed(4)}, ${scaleY.toFixed(4)})`;
	return {
		scaleX,
		scaleY,
		translateYPx: cleanTx,
		cssTransform,
	};
}

export interface GroundShadowGeometry {
	widthPx: number;
	heightPx: number;
	opacity: number;
}

/**
 * Computes a soft grounding shadow beneath the character based on full rendered Live2D model
 * width (`Live2DHeadTransform.headWidth`). Widens on landing squash and shrinks/fades smoothly
 * as the pet lifts off the floor.
 */
export function computeGroundShadow(params: {
	modelWidth: number;
	squash?: number;
	liftPx?: number;
}): GroundShadowGeometry {
	const modelW = Math.max(24, finiteOr(params.modelWidth, 360));
	const sq = clamp(finiteOr(params.squash, 0), -SQUASH_STRETCH_LIMIT, SQUASH_STRETCH_LIMIT);
	const lift = Math.max(0, finiteOr(params.liftPx, 0));
	const heightFactor = clamp(1 - lift / 360, 0.28, 1);
	const widthPx = Math.max(28, modelW * 0.48 * heightFactor * (1 + sq * 0.32));
	const heightPx = Math.max(6, widthPx * 0.14);
	const opacity = clamp(0.24 * heightFactor * (1 + sq * 0.25), 0.06, 0.36);
	return {
		widthPx,
		heightPx,
		opacity,
	};
}
