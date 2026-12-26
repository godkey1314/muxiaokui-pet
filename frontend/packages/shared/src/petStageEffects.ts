export interface HeadWobbleLookAt {
	nx: number;
	ny: number;
}

const WOBBLE_PERIOD_MS = 850;
const WOBBLE_AMP_X = 0.56;
const WOBBLE_AMP_Y = 0.24;
const WOBBLE_FOLLOWUP_AMP_SCALE = 0.75;
const TWO_PI = Math.PI * 2;

/**
 * Computes the shared `head_wobble` stage-effect gaze target.
 * Step 0 uses full amplitude; later steps keep the same waveform at 75% amplitude
 * so multi-step rules never freeze on a hard-coded pose.
 */
export function computeHeadWobbleLookAt(elapsedMs: number, stepIndex = 0): HeadWobbleLookAt {
	const elapsed = Number.isFinite(elapsedMs) && elapsedMs > 0 ? elapsedMs : 0;
	const phase = (elapsed / WOBBLE_PERIOD_MS) * TWO_PI;
	const ampScale = Number.isFinite(stepIndex) && stepIndex > 0 ? WOBBLE_FOLLOWUP_AMP_SCALE : 1;
	return {
		nx: Math.sin(phase) * WOBBLE_AMP_X * ampScale,
		ny: Math.cos(phase * 0.85) * WOBBLE_AMP_Y * ampScale,
	};
}
