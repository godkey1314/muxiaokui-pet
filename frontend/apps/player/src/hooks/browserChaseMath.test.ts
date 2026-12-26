import {
	type BrowserChaseTelemetryInput,
	computeBrowserChaseTelemetry,
} from "./browserChaseMath.ts";

let passed = 0;

function assertEqual<T>(actual: T, expected: T, message: string): void {
	if (!Object.is(actual, expected)) {
		throw new Error(
			`${message}\n  expected: ${JSON.stringify(expected)}\n  actual:   ${JSON.stringify(actual)}`,
		);
	}
}

function assertTrue(condition: boolean, message: string): void {
	if (!condition) {
		throw new Error(message);
	}
}

function runSuite(name: string, fn: () => void): void {
	try {
		fn();
		passed += 1;
	} catch (err) {
		console.error(`FAIL [${name}]:`, err);
		throw err;
	}
}

const BASE_INPUT: BrowserChaseTelemetryInput = {
	cursorX: 200,
	cursorY: 200,
	petAnchorX: 200,
	petAnchorY: 200,
	catchRadius: 60,
	maxSpeed: 420,
	prevDir: 1,
	armed: false,
	caughtCount: 0,
	lastCatchAtMs: 0,
	nowMs: 1000,
};

runSuite("computes 2D Euclidean distance and smooth speed for diagonal and vertical chase", () => {
	const diag = computeBrowserChaseTelemetry({
		...BASE_INPUT,
		cursorX: 260,
		cursorY: 120,
		prevDir: -1,
	});
	assertEqual(diag.dist, 100, "diagonal Euclidean distance should be 100");
	assertEqual(diag.dir, 1, "positive dx > 6 should flip dir to 1");
	assertTrue(
		diag.speed > 0 && diag.speed <= BASE_INPUT.maxSpeed,
		"diagonal speed should be positive and capped at maxSpeed",
	);
	assertEqual(diag.armed, true, "dist=100 > 60*1.25 should arm chase");

	const verticalUp = computeBrowserChaseTelemetry({
		...BASE_INPUT,
		cursorX: 200,
		cursorY: 80,
		prevDir: -1,
	});
	assertEqual(verticalUp.dist, 120, "vertical distance should be 120");
	assertEqual(verticalUp.dir, -1, "pure vertical chase should preserve prevDir");
	assertTrue(
		verticalUp.speed > 0 && verticalUp.speed <= BASE_INPUT.maxSpeed,
		"vertical speed should be positive and capped at maxSpeed",
	);
});

runSuite("preserves prevDir when |dx| <= 6 and flips only when |dx| > 6", () => {
	for (const dx of [-6, -3, 0, 3, 6]) {
		const keepLeft = computeBrowserChaseTelemetry({
			...BASE_INPUT,
			cursorX: BASE_INPUT.petAnchorX + dx,
			cursorY: BASE_INPUT.petAnchorY - 100,
			prevDir: -1,
		});
		assertEqual(keepLeft.dir, -1, `dx=${dx} should preserve prevDir=-1`);

		const keepRight = computeBrowserChaseTelemetry({
			...BASE_INPUT,
			cursorX: BASE_INPUT.petAnchorX + dx,
			cursorY: BASE_INPUT.petAnchorY + 100,
			prevDir: 1,
		});
		assertEqual(keepRight.dir, 1, `dx=${dx} should preserve prevDir=1`);
	}

	const flipLeft = computeBrowserChaseTelemetry({
		...BASE_INPUT,
		cursorX: BASE_INPUT.petAnchorX - 7,
		cursorY: BASE_INPUT.petAnchorY - 100,
		prevDir: 1,
	});
	assertEqual(flipLeft.dir, -1, "dx=-7 should flip dir to -1");

	const flipRight = computeBrowserChaseTelemetry({
		...BASE_INPUT,
		cursorX: BASE_INPUT.petAnchorX + 7,
		cursorY: BASE_INPUT.petAnchorY + 100,
		prevDir: -1,
	});
	assertEqual(flipRight.dir, 1, "dx=7 should flip dir to 1");
});

runSuite("zeros speed inside deadzone and caps speed at maxSpeed far away", () => {
	// catchRadius=60 -> deadZone = max(14, 21) = 21
	const insideDeadzone = computeBrowserChaseTelemetry({
		...BASE_INPUT,
		cursorX: 212,
		cursorY: 216,
	});
	assertEqual(insideDeadzone.speed, 0, "dist=20 <= deadZone(21) should zero speed");

	const atDeadzoneBoundary = computeBrowserChaseTelemetry({
		...BASE_INPUT,
		cursorX: 221,
		cursorY: 200,
	});
	assertEqual(atDeadzoneBoundary.speed, 0, "dist=21 == deadZone(21) should zero speed");

	const farDiagonal = computeBrowserChaseTelemetry({
		...BASE_INPUT,
		cursorX: 800,
		cursorY: -400,
		maxSpeed: 380,
	});
	assertEqual(farDiagonal.speed, 380, "far diagonal speed must cap at maxSpeed");
});

runSuite("arms strictly above 1.25 * catchRadius and enforces 900ms catch cooldown", () => {
	// catchRadius = 60 -> arming threshold = 75
	const atThreshold = computeBrowserChaseTelemetry({
		...BASE_INPUT,
		cursorX: 200,
		cursorY: 125,
		armed: false,
	});
	assertEqual(atThreshold.armed, false, "dist=75 == 1.25*r should not arm");

	const aboveThreshold = computeBrowserChaseTelemetry({
		...BASE_INPUT,
		cursorX: 200,
		cursorY: 124,
		armed: false,
	});
	assertEqual(aboveThreshold.armed, true, "dist=76 > 1.25*r should arm");

	const firstCatch = computeBrowserChaseTelemetry({
		...BASE_INPUT,
		cursorX: 230,
		cursorY: 240,
		armed: true,
		caughtCount: 0,
		lastCatchAtMs: 0,
		nowMs: 1000,
	});
	assertEqual(firstCatch.justCaught, true, "armed within catchRadius should catch");
	assertEqual(firstCatch.caughtCount, 1, "caughtCount should increment to 1");
	assertEqual(firstCatch.lastCatchAtMs, 1000, "lastCatchAtMs should update to 1000");

	const withinCooldown = computeBrowserChaseTelemetry({
		...BASE_INPUT,
		cursorX: 200,
		cursorY: 220,
		armed: true,
		caughtCount: firstCatch.caughtCount,
		lastCatchAtMs: firstCatch.lastCatchAtMs,
		nowMs: 1899,
	});
	assertEqual(withinCooldown.justCaught, false, "899ms elapsed should not trigger catch");
	assertEqual(withinCooldown.caughtCount, 1, "caughtCount should stay 1 during cooldown");
	assertEqual(withinCooldown.lastCatchAtMs, 1000, "lastCatchAtMs should stay 1000");

	const afterCooldown = computeBrowserChaseTelemetry({
		...BASE_INPUT,
		cursorX: 200,
		cursorY: 220,
		armed: true,
		caughtCount: firstCatch.caughtCount,
		lastCatchAtMs: firstCatch.lastCatchAtMs,
		nowMs: 1900,
	});
	assertEqual(afterCooldown.justCaught, true, "900ms elapsed should trigger next catch");
	assertEqual(afterCooldown.caughtCount, 2, "caughtCount should increment to 2");
	assertEqual(afterCooldown.lastCatchAtMs, 1900, "lastCatchAtMs should update to 1900");
});

console.log(`PASS: player/src/hooks/browserChaseMath.test.ts (${passed} test suites passed)`);
