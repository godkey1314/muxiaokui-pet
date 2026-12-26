import {
	INTERACTIVE_SAFETY_MAX_DURATION_MS,
	InteractiveStepRunner,
	computeSideRunFps,
	evaluateInteractiveExitConditions,
	extractPetItemFrameRelPath,
	normalizeInteractiveStepConfig,
} from "./petInteractiveStep.ts";
import type { PetInteractiveStepConfig } from "./protocol.ts";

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

function testTapAccelerateEnergyDecayAndZeroDecaySemantics(): void {
	let now = 1000;
	const cfg: PetInteractiveStepConfig = {
		mode: "tap_accelerate",
		exitMode: "any",
		exitConditions: [
			{ metric: "energy", op: "gte", value: 12 },
			{ metric: "elapsed_sec", op: "gte", value: 20 },
		],
		baseFps: 6,
		maxFps: 24,
		tapBoost: 5,
		decayPerSec: 1,
	};
	const runner = new InteractiveStepRunner({
		config: cfg,
		startedAtMs: now,
		label: "加速呼啦圈",
		triggerItemId: "toy_hula_hoop",
	});
	assertEqual(runner.getSnapshot().dynamicFps, 6, "initial dynamicFps equals baseFps");
	assertEqual(runner.getSnapshot().triggerItemId, "toy_hula_hoop", "triggerItemId propagated");

	const tap1 = runner.tap(now);
	assertEqual(tap1.accepted, true, "first tap accepted");
	assertEqual(tap1.completed, false, "not completed on first tap");
	assert(tap1.dynamicFps > 6, `expected dynamicFps > 6, got ${tap1.dynamicFps}`);
	assertEqual(runner.getSnapshot().locals.tap_count, 1, "tap_count=1");

	// Idle decay over 1s (5 steps of 200ms) lowers energy from 5 -> 4.
	for (let i = 0; i < 5; i++) {
		now += 200;
		runner.tick(now);
	}
	const afterDecay = runner.getSnapshot();
	assert(
		Math.abs(afterDecay.locals.energy - 4) < 0.05,
		`expected energy ~4 after 1s decay, got ${afterDecay.locals.energy}`,
	);

	// Two rapid taps push energy 4 -> 9 -> 14 (>= 12) and immediately complete.
	const tap2 = runner.tap(now);
	assertEqual(tap2.completed, false, "energy 9 not yet >= 12");
	const tap3 = runner.tap(now);
	assertEqual(tap3.accepted, true, "third tap accepted");
	assertEqual(tap3.comboBurst, true, "completing tap reports comboBurst");
	assertEqual(tap3.completed, true, "energy >= 12 completes runner");
	assertEqual(runner.isCompleted(), true, "isCompleted=true");
	assertEqual(runner.getSnapshot().progress, 1, "completed progress is 1");

	// Explicit decayPerSec = 0 must be preserved (never fallback to 1.2).
	const zeroDecayNorm = normalizeInteractiveStepConfig({
		mode: "tap_accelerate",
		exitConditions: [{ metric: "energy", op: "gte", value: 10 }],
		decayPerSec: 0,
	});
	assertEqual(
		zeroDecayNorm.decayPerSec,
		0,
		"normalizeInteractiveStepConfig preserves decayPerSec=0",
	);

	let zeroNow = 5000;
	const zeroRunner = new InteractiveStepRunner({
		config: zeroDecayNorm,
		startedAtMs: zeroNow,
	});
	zeroRunner.tap(zeroNow);
	const energyAfterTap = zeroRunner.getSnapshot().locals.energy;
	assert(energyAfterTap > 0, "tap adds energy");
	for (let i = 0; i < 10; i++) {
		zeroNow += 200;
		zeroRunner.tick(zeroNow);
	}
	assertEqual(
		zeroRunner.getSnapshot().locals.energy,
		energyAfterTap,
		"decayPerSec=0 must not decay energy over 2s",
	);
}

function testTimedPerformanceSwordDanceAndTapCountExit(): void {
	let now = 5000;
	const swordCfg: PetInteractiveStepConfig = {
		mode: "timed_performance",
		exitMode: "any",
		exitConditions: [{ metric: "elapsed_sec", op: "gte", value: 6 }],
		allowTapCombo: true,
	};
	const runner = new InteractiveStepRunner({
		config: swordCfg,
		startedAtMs: now,
		label: "乱莺双剑舞剑",
		triggerItemId: "toy_sword_luanying",
	});

	const combo = runner.tap(now + 100);
	assertEqual(combo.accepted, true, "combo tap accepted");
	assertEqual(combo.comboBurst, true, "combo tap sets comboBurst");
	assertEqual(runner.getSnapshot().locals.tap_count, 1, "tap_count incremented");

	// Completing at elapsed_sec >= 6.
	now += 6100;
	const done = runner.tick(now);
	assertEqual(done.completed, true, "timed_performance exits at elapsed_sec >= 6");
	assertEqual(done.snapshot.progress, 1, "completed progress is 1");

	// timed_performance with explicit tap_count exit condition accepts taps even when allowTapCombo=false.
	const tapExitRunner = new InteractiveStepRunner({
		config: {
			mode: "timed_performance",
			exitMode: "any",
			exitConditions: [{ metric: "tap_count", op: "gte", value: 2 }],
			allowTapCombo: false,
		},
		startedAtMs: 1000,
	});
	const t1 = tapExitRunner.tap(1100);
	assertEqual(t1.accepted, true, "tap accepted for tap_count exit metric");
	assertEqual(t1.comboBurst, false, "no visual comboBurst when allowTapCombo=false");
	assertEqual(t1.completed, false, "1 < 2 not yet done");
	const t2 = tapExitRunner.tap(1200);
	assertEqual(t2.completed, true, "2 >= 2 exits timed_performance");
}

function testCursorChaseTelemetryMirroringAndCursorItemFallback(): void {
	const now = 10_000;
	const kiteRunner = new InteractiveStepRunner({
		config: {
			mode: "cursor_chase",
			exitMode: "any",
			exitConditions: [
				{ metric: "catch_count", op: "gte", value: 2 },
				{ metric: "elapsed_sec", op: "gte", value: 30 },
			],
			chaseSpeedPx: 260,
			catchRadiusPx: 72,
		},
		startedAtMs: now,
		label: "跨屏遛风筝",
		triggerItemId: "toy_kite",
	});

	// cursorItemId defaults to triggerItemId when omitted in config.
	assertEqual(
		kiteRunner.getSnapshot().cursorItemId,
		"toy_kite",
		"cursorItemId falls back to triggerItemId",
	);

	// Verify cursor_chase keeps 10 FPS baseline and flips mirrorX when moving left.
	const mid = kiteRunner.updateChaseTelemetry(
		{ dir: -1, speed: 140, dist: 90, caughtCount: 1 },
		now + 100,
	);
	assertEqual(mid.completed, false, "1/2 catches not complete");
	assertEqual(mid.snapshot.mirrorX, true, "moving left sets mirrorX=true");
	assertEqual(mid.snapshot.dynamicFps, 10, "140px/s maps to 10 FPS baseline");
	assertEqual(mid.snapshot.locals.catch_count, 1, "catch_count synced to 1");

	// Stopping between telemetry frames keeps the last non-zero direction's facing.
	const paused = kiteRunner.tick(now + 200);
	assertEqual(paused.snapshot.mirrorX, true, "paused chase keeps last left-facing mirrorX=true");

	const fin = kiteRunner.updateChaseTelemetry(
		{ dir: 1, speed: 220, dist: 40, caughtCount: 2 },
		now + 300,
	);
	assertEqual(fin.completed, true, "2/2 catches completes cursor_chase");
	assertEqual(fin.snapshot.mirrorX, false, "moving right clears mirrorX");

	// Explicit cursorItemId overrides triggerItemId.
	const overrideRunner = new InteractiveStepRunner({
		config: {
			mode: "cursor_chase",
			exitConditions: [{ metric: "catch_count", op: "gte", value: 3 }],
			cursorItemId: "toy_butterfly_lure",
		},
		startedAtMs: now,
		triggerItemId: "toy_kite",
	});
	assertEqual(
		overrideRunner.getSnapshot().cursorItemId,
		"toy_butterfly_lure",
		"explicit cursorItemId takes precedence over triggerItemId",
	);
	assertEqual(overrideRunner.getSnapshot().triggerItemId, "toy_kite", "triggerItemId preserved");

	// Removed duplicate rule-level mirror switch is not normalized back onto the config.
	const normalized = normalizeInteractiveStepConfig({
		mode: "cursor_chase",
		exitConditions: [{ metric: "catch_count", op: "gte", value: 3 }],
	});
	assertEqual("mirrorByDirection" in normalized, false, "mirrorByDirection removed from config");
}

function testExitModeAllAnyAndSafetyCeiling(): void {
	const allConfig: PetInteractiveStepConfig = {
		mode: "tap_accelerate",
		exitMode: "all",
		exitConditions: [
			{ metric: "tap_count", op: "gte", value: 3 },
			{ metric: "elapsed_sec", op: "gte", value: 5 },
		],
		tapBoost: 2,
		decayPerSec: 0,
	};

	// Direct evaluator tests.
	assertEqual(
		evaluateInteractiveExitConditions(allConfig, {
			elapsed_sec: 2,
			tap_count: 5,
			energy: 10,
			catch_count: 0,
		}),
		false,
		"exitMode=all rejects when only tap_count is satisfied",
	);
	assertEqual(
		evaluateInteractiveExitConditions(allConfig, {
			elapsed_sec: 6,
			tap_count: 2,
			energy: 4,
			catch_count: 0,
		}),
		false,
		"exitMode=all rejects when only elapsed_sec is satisfied",
	);
	assertEqual(
		evaluateInteractiveExitConditions(allConfig, {
			elapsed_sec: 5,
			tap_count: 3,
			energy: 6,
			catch_count: 0,
		}),
		true,
		"exitMode=all passes once every condition is satisfied",
	);

	// Stepper end-to-end with exitMode="all".
	let now = 20_000;
	const runner = new InteractiveStepRunner({ config: allConfig, startedAtMs: now });
	runner.tap(now + 100);
	runner.tap(now + 200);
	const tap3 = runner.tap(now + 300);
	assertEqual(tap3.completed, false, "3 taps alone does not exit exitMode=all before 5s");
	assert(runner.getSnapshot().progress < 1, "incomplete exitMode=all keeps progress < 1");

	now += 4900;
	assertEqual(runner.tick(now).completed, false, "4.9s still incomplete");
	now += 200;
	assertEqual(runner.tick(now).completed, true, "5.1s with 3 taps completes exitMode=all");

	// Hard 300s safety ceiling guarantees termination even for impossible exitMode="all".
	const impossibleAll: PetInteractiveStepConfig = {
		mode: "tap_accelerate",
		exitMode: "all",
		exitConditions: [
			{ metric: "energy", op: "gte", value: 99 },
			{ metric: "tap_count", op: "gte", value: 200 },
		],
		decayPerSec: 0,
	};
	const safetyRunner = new InteractiveStepRunner({ config: impossibleAll, startedAtMs: 0 });
	assertEqual(
		safetyRunner.tick(INTERACTIVE_SAFETY_MAX_DURATION_MS - 100).completed,
		false,
		"299.9s does not trigger 300s safety ceiling early",
	);
	assertEqual(
		safetyRunner.tick(INTERACTIVE_SAFETY_MAX_DURATION_MS).completed,
		true,
		"300s safety ceiling terminates unreachable exitMode=all step",
	);
}

function testQuantizedSnapshotDiffPrevents144HzSpam(): void {
	let now = 30_000;
	const runner = new InteractiveStepRunner({
		config: {
			mode: "tap_accelerate",
			exitMode: "any",
			exitConditions: [{ metric: "energy", op: "gte", value: 20 }],
			decayPerSec: 0,
		},
		startedAtMs: now,
	});

	let changedCount = 0;
	for (let i = 0; i < 20; i++) {
		now += 16;
		const res = runner.tick(now);
		if (res.changed) {
			changedCount += 1;
		}
	}
	assertEqual(changedCount, 0, "20 unchanged 16ms ticks emit zero visible snapshot diffs");
}

function testPureHelpersAndFpsClamping(): void {
	assertEqual(
		extractPetItemFrameRelPath("/api/pet/items/toy_kite/v1-20261222/001.png"),
		"items/toy_kite/001.png",
		"default model relative path",
	);
	assertEqual(
		extractPetItemFrameRelPath("/api/pet/items/toy_kite/v2/001.png?modelId=local-hero"),
		"characters/local-hero/items/toy_kite/001.png",
		"character-scoped relative path",
	);
	assertEqual(
		extractPetItemFrameRelPath("/api/pet/items/toy_kite/v2/001.png?modelId=muxiaokui"),
		"characters/muxiaokui/items/toy_kite/001.png",
		"muxiaokui modelId maps uniformly to characters/muxiaokui/items",
	);
	assertEqual(
		extractPetItemFrameRelPath("/api/pet/items/../secret/v1/a.png"),
		"",
		"traversal path rejected",
	);
	assert(computeSideRunFps(280, 10) > computeSideRunFps(90, 10), "faster speed yields higher FPS");
	assertEqual(computeSideRunFps(0, 2), 2, "baseFps in 1..3.9 is preserved without clamping to 4");
	assertEqual(
		computeSideRunFps(0, 28),
		28,
		"baseFps in 24.1..30 is preserved without clamping to 24",
	);
	assertEqual(computeSideRunFps(140, 2), 2, "nominal speed preserves baseFps=2");
	assertEqual(computeSideRunFps(140, 28), 28, "nominal speed preserves baseFps=28");
	assertEqual(
		computeSideRunFps(10, 1),
		1,
		"low speed and baseFps=1 clamps lower output bound to 1",
	);
	assertEqual(computeSideRunFps(500, 28), 30, "high speed clamps upper output bound to 30");
	assertEqual(computeSideRunFps(0, 0.2), 1, "below-range baseFps clamps to 1");
	assertEqual(computeSideRunFps(0, 45), 30, "above-range baseFps clamps to 30");
}

testTapAccelerateEnergyDecayAndZeroDecaySemantics();
testTimedPerformanceSwordDanceAndTapCountExit();
testCursorChaseTelemetryMirroringAndCursorItemFallback();
testExitModeAllAnyAndSafetyCeiling();
testQuantizedSnapshotDiffPrevents144HzSpam();
testPureHelpersAndFpsClamping();
console.log("PASS: shared/src/petInteractiveStep.test.ts (6 test suites passed)");
