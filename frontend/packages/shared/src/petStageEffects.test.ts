import { computeHeadWobbleLookAt } from "./petStageEffects.ts";

function assert(condition: unknown, message: string): asserts condition {
	if (!condition) {
		throw new Error(`Assertion failed: ${message}`);
	}
}

function assertEqual<T>(actual: T, expected: T, message: string): void {
	if (actual !== expected) {
		throw new Error(
			`Assertion failed (${message}): expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`,
		);
	}
}

function testHeadWobbleBoundsAndMultiStepContinuity(): void {
	const invalidInputs: Array<[string, number, number | undefined]> = [
		["zero", 0, undefined],
		["negative", -500, 1],
		["NaN elapsed", Number.NaN, 0],
		["Infinity elapsed", Number.POSITIVE_INFINITY, 2],
		["negative Infinity elapsed", Number.NEGATIVE_INFINITY, -1],
		["NaN step", 250, Number.NaN],
		["negative step", 250, -1],
		["Infinity step", 250, Number.POSITIVE_INFINITY],
	];
	for (const [label, elapsed, stepIndex] of invalidInputs) {
		const point =
			stepIndex === undefined
				? computeHeadWobbleLookAt(elapsed)
				: computeHeadWobbleLookAt(elapsed, stepIndex);
		assert(Number.isFinite(point.nx), `${label}: nx finite`);
		assert(Number.isFinite(point.ny), `${label}: ny finite`);
		assert(Math.abs(point.nx) <= 1, `${label}: nx within [-1, 1]`);
		assert(Math.abs(point.ny) <= 1, `${label}: ny within [-1, 1]`);
	}

	const zero = computeHeadWobbleLookAt(0, 0);
	assertEqual(zero.nx, 0, "elapsed 0 starts at nx=0");
	assert(Math.abs(zero.ny - 0.24) < 1e-9, "elapsed 0 starts at peak ny");

	// Omitted stepIndex (minigame preview call style) behaves exactly like step 0.
	for (const t of [0, 150, 425, 850]) {
		const omitted = computeHeadWobbleLookAt(t);
		const explicit = computeHeadWobbleLookAt(t, 0);
		assertEqual(omitted.nx, explicit.nx, `elapsed ${t}: default stepIndex matches step 0 nx`);
		assertEqual(omitted.ny, explicit.ny, `elapsed ${t}: default stepIndex matches step 0 ny`);
	}
	const negativeStep = computeHeadWobbleLookAt(212, -1);
	const fullStep = computeHeadWobbleLookAt(212, 0);
	assertEqual(negativeStep.nx, fullStep.nx, "negative stepIndex falls back to full amplitude");
	assertEqual(negativeStep.ny, fullStep.ny, "negative stepIndex falls back to full amplitude");

	// Both step 0 and later steps keep moving over time (no frozen pose at step 1+).
	for (const stepIndex of [0, 1, 2, 7]) {
		const a = computeHeadWobbleLookAt(0, stepIndex);
		const b = computeHeadWobbleLookAt(212, stepIndex);
		const distance = Math.hypot(b.nx - a.nx, b.ny - a.ny);
		assert(distance > 0.05, `step ${stepIndex} stays animated (moved ${distance})`);
		const min = { nx: Number.POSITIVE_INFINITY, ny: Number.POSITIVE_INFINITY };
		const max = { nx: Number.NEGATIVE_INFINITY, ny: Number.NEGATIVE_INFINITY };
		for (let t = 0; t <= 850; t += 50) {
			const p = computeHeadWobbleLookAt(t, stepIndex);
			min.nx = Math.min(min.nx, p.nx);
			max.nx = Math.max(max.nx, p.nx);
			min.ny = Math.min(min.ny, p.ny);
			max.ny = Math.max(max.ny, p.ny);
		}
		assert(max.nx - min.nx > 0.5, `step ${stepIndex} sweeps horizontally`);
		assert(max.ny - min.ny > 0.2, `step ${stepIndex} sweeps vertically`);
	}

	// Step 1+ reuses the exact same waveform scaled to 75% amplitude.
	const full = computeHeadWobbleLookAt(123, 0);
	const followup = computeHeadWobbleLookAt(123, 1);
	assert(Math.abs(followup.nx - full.nx * 0.75) < 1e-9, "step 1 scales nx by 0.75");
	assert(Math.abs(followup.ny - full.ny * 0.75) < 1e-9, "step 1 scales ny by 0.75");
	const later = computeHeadWobbleLookAt(123, 5);
	assertEqual(later.nx, followup.nx, "step 2+ matches step 1 waveform");
	assertEqual(later.ny, followup.ny, "step 2+ matches step 1 waveform");

	// Elapsed time advances continuously: 1ms drift is small.
	const t0 = computeHeadWobbleLookAt(400, 0);
	const t1 = computeHeadWobbleLookAt(401, 0);
	assert(Math.hypot(t1.nx - t0.nx, t1.ny - t0.ny) < 0.02, "waveform is continuous per ms");
}

testHeadWobbleBoundsAndMultiStepContinuity();
console.log("PASS: shared/src/petStageEffects.test.ts (1 test suite passed)");
