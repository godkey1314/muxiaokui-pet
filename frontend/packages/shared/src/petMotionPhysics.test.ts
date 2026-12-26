import {
	SpringDamper,
	computeGroundShadow,
	computeSquashStretchTransform,
} from "./petMotionPhysics.ts";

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

let suiteCount = 0;
function runSuite(name: string, fn: () => void): void {
	fn();
	suiteCount += 1;
	void name;
}

runSuite("SpringDamper overshoots and converges back to target", () => {
	const spring = new SpringDamper({ stiffness: 260, damping: 14 });
	spring.impulse(2.0);

	let peak = 0;
	for (let i = 0; i < 180; i++) {
		const v = spring.step(0, 1 / 60);
		if (Math.abs(v) > Math.abs(peak)) {
			peak = v;
		}
	}
	assert(peak > 0.05, `expected noticeable deflection, got peak=${peak}`);
	assertEqual(spring.isSettled(0), true, "spring settled");
	assertEqual(spring.getValue(), 0, "spring returned to 0");
});

runSuite("SpringDamper ignores NaN/Inf inputs and clamps large frame gaps", () => {
	const spring = new SpringDamper({ limit: 0.3 });
	spring.impulse(Number.NaN);
	assertEqual(spring.getVelocity(), 0, "NaN impulse ignored");

	spring.impulse(50);
	const afterHugeStep = spring.step(0, 5.0);
	assert(Number.isFinite(afterHugeStep), "finite value after large dt");
	assert(Math.abs(afterHugeStep) <= 0.3, "value clamped within limit");
});

runSuite(
	"computeSquashStretchTransform & computeGroundShadow calibrated to full Live2D model bounds",
	() => {
		const squashed = computeSquashStretchTransform({ squash: 0.25 });
		assert(squashed.scaleX > 1, "widens on positive squash");
		assert(squashed.scaleY < 1, "flattens on positive squash");

		const stretched = computeSquashStretchTransform({ squash: -0.25, liftPx: 24 });
		assert(stretched.scaleX < 1, "narrows on stretch");
		assert(stretched.scaleY > 1, "elongates on stretch");
		assertEqual(stretched.translateYPx, -24, "lifts upward");

		// Real 460x544 stage Live2D full-body bounding box: headWidth=414, headHeight=500.5.
		const grounded = computeGroundShadow({ modelWidth: 414, squash: 0.1, liftPx: 0 });
		const airborne = computeGroundShadow({ modelWidth: 414, squash: -0.1, liftPx: 200 });
		assert(
			grounded.widthPx >= 170 && grounded.widthPx <= 240,
			`shadow width matches sitting silhouette (got ${grounded.widthPx})`,
		);
		assert(grounded.heightPx >= 20 && grounded.heightPx <= 40, "shadow height stays subtle");
		assert(grounded.widthPx > airborne.widthPx, "shadow narrows in air");
		assert(grounded.opacity > airborne.opacity, "shadow fades in air");
	},
);

console.info(`PASS: shared/src/petMotionPhysics.test.ts (${suiteCount} test suites passed)`);
