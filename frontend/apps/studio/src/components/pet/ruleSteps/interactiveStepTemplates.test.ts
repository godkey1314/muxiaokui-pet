import {
	DEFAULT_INTERACTIVE_BASE_FPS,
	DEFAULT_INTERACTIVE_CATCH_RADIUS_PX,
	DEFAULT_INTERACTIVE_CHASE_BASE_FPS,
	DEFAULT_INTERACTIVE_CHASE_SPEED_PX,
	DEFAULT_INTERACTIVE_DECAY_PER_SEC,
	DEFAULT_INTERACTIVE_MAX_FPS,
	DEFAULT_INTERACTIVE_TAP_BOOST,
	INTERACTIVE_METRIC_LIMITS,
	PET_INTERACTIVE_EXIT_CONDITIONS_MAX,
	type PetInteractiveStepConfig,
} from "@muxiaokui/shared";
import {
	adaptInteractiveConfigForMode,
	createDefaultInteractiveConfig,
	createDefaultInteractiveExitCondition,
	formatInteractiveModeLabel,
	normalizeInteractiveConfigForWire,
	toEditorInteractiveConfig,
} from "./interactiveStepTemplates.ts";

let passed = 0;

function assert(condition: unknown, message: string): asserts condition {
	if (!condition) {
		throw new Error(`Assertion failed: ${message}`);
	}
}

function assertEqual<T>(actual: T, expected: T, message: string): void {
	if (!Object.is(actual, expected)) {
		throw new Error(
			`${message}\n  expected: ${JSON.stringify(expected)}\n  actual:   ${JSON.stringify(actual)}`,
		);
	}
}

function assertJsonEqual(actual: unknown, expected: unknown, message: string): void {
	const a = JSON.stringify(actual);
	const b = JSON.stringify(expected);
	if (a !== b) {
		throw new Error(`${message}\n  expected: ${b}\n  actual:   ${a}`);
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

runSuite(
	"formatInteractiveModeLabel and createDefaultInteractiveExitCondition enforce metric bounds",
	() => {
		assertEqual(formatInteractiveModeLabel("tap_accelerate"), "连点加速", "tap_accelerate label");
		assertEqual(
			formatInteractiveModeLabel("timed_performance"),
			"限时演出",
			"timed_performance label",
		);
		assertEqual(formatInteractiveModeLabel("cursor_chase"), "满屏光标追逐", "cursor_chase label");
		assertEqual(formatInteractiveModeLabel(undefined), "持续互动", "undefined fallback label");

		const clampedLowTap = createDefaultInteractiveExitCondition("tap_count", -5);
		assertEqual(
			clampedLowTap.value,
			INTERACTIVE_METRIC_LIMITS.tap_count.min,
			"tap_count min clamp",
		);

		const clampedHighEnergy = createDefaultInteractiveExitCondition("energy", 99999);
		assertEqual(clampedHighEnergy.value, INTERACTIVE_METRIC_LIMITS.energy.max, "energy max clamp");

		const roundedCatch = createDefaultInteractiveExitCondition("catch_count", 3.6);
		assertEqual(roundedCatch.value, 4, "integer metric rounds value");

		const fallbackNaN = createDefaultInteractiveExitCondition("elapsed_sec", Number.NaN);
		assertEqual(fallbackNaN.value, 25, "NaN falls back to metric defaultValue");
	},
);

runSuite("createDefaultInteractiveConfig initializes all 3 interactive modes cleanly", () => {
	const tap = createDefaultInteractiveConfig("tap_accelerate");
	assertEqual(tap.mode, "tap_accelerate", "tap mode");
	assertEqual(tap.baseFps, DEFAULT_INTERACTIVE_BASE_FPS, "tap baseFps");
	assertEqual(tap.maxFps, DEFAULT_INTERACTIVE_MAX_FPS, "tap maxFps");
	assertEqual(tap.tapBoost, DEFAULT_INTERACTIVE_TAP_BOOST, "tap tapBoost");
	assertEqual(tap.decayPerSec, DEFAULT_INTERACTIVE_DECAY_PER_SEC, "tap decayPerSec");
	assertJsonEqual(
		tap.exitConditions.map((c) => c.metric),
		["energy", "elapsed_sec"],
		"tap default exit metrics",
	);

	const timed = createDefaultInteractiveConfig("timed_performance");
	assertEqual(timed.allowTapCombo, true, "timed default allowTapCombo");
	assertJsonEqual(
		timed.exitConditions.map((c) => c.metric),
		["elapsed_sec"],
		"timed default exit metrics",
	);

	const chase = createDefaultInteractiveConfig("cursor_chase");
	assertEqual(chase.chaseSpeedPx, DEFAULT_INTERACTIVE_CHASE_SPEED_PX, "chase speed");
	assertEqual(chase.catchRadiusPx, DEFAULT_INTERACTIVE_CATCH_RADIUS_PX, "chase radius");
	assertEqual(chase.baseFps, DEFAULT_INTERACTIVE_CHASE_BASE_FPS, "chase baseFps");
	assertJsonEqual(
		chase.exitConditions.map((c) => c.metric),
		["catch_count", "elapsed_sec"],
		"chase default exit metrics",
	);
});

runSuite(
	"adaptInteractiveConfigForMode preserves explicit zero/false values and filters incompatible metrics",
	() => {
		const fromUndefined = adaptInteractiveConfigForMode(undefined, "cursor_chase");
		assertEqual(fromUndefined.mode, "cursor_chase", "undefined prev uses defaults");

		const prevTap = {
			mode: "tap_accelerate" as const,
			exitMode: "all" as const,
			exitConditions: [
				{ _uid: "e-energy", metric: "energy" as const, op: "gte" as const, value: 20 },
				{ _uid: "e-time", metric: "elapsed_sec" as const, op: "gte" as const, value: 42.346 },
			],
			baseFps: 25,
			maxFps: 10,
			tapBoost: 0.05,
			decayPerSec: 0,
		};

		const selfAdapted = adaptInteractiveConfigForMode(prevTap, "tap_accelerate");
		assertEqual(
			selfAdapted.decayPerSec,
			0,
			"explicit 0 decayPerSec preserved (not overwritten by default)",
		);
		assertEqual(selfAdapted.maxFps, 25, "maxFps raised to at least baseFps");
		assertEqual(selfAdapted.tapBoost, 0.2, "tapBoost clamped to min 0.2");
		assertEqual(selfAdapted.exitMode, "all", "exitMode preserved");

		const toChase = adaptInteractiveConfigForMode(prevTap, "cursor_chase");
		assertEqual(toChase.mode, "cursor_chase", "switched to cursor_chase");
		assertEqual(toChase.exitConditions.length, 1, "incompatible energy condition dropped");
		assertEqual(
			toChase.exitConditions[0]?._uid,
			"e-time",
			"compatible elapsed_sec condition keeps _uid",
		);
		assertEqual(toChase.exitConditions[0]?.value, 42.35, "elapsed_sec rounded to 2 decimals");

		const onlyEnergyTap = {
			...prevTap,
			exitConditions: [
				{ _uid: "only-e", metric: "energy" as const, op: "gte" as const, value: 15 },
			],
		};
		const fallbackChase = adaptInteractiveConfigForMode(onlyEnergyTap, "cursor_chase");
		assertJsonEqual(
			fallbackChase.exitConditions.map((c) => c.metric),
			["catch_count", "elapsed_sec"],
			"falls back to target mode defaults when no exit conditions survive",
		);

		const timedFalse = adaptInteractiveConfigForMode(
			{
				mode: "timed_performance",
				exitMode: "any",
				exitConditions: Array.from({ length: PET_INTERACTIVE_EXIT_CONDITIONS_MAX + 3 }, (_, i) => ({
					_uid: `c-${i}`,
					metric: "elapsed_sec" as const,
					op: "gte" as const,
					value: 10 + i,
				})),
				allowTapCombo: false,
			},
			"timed_performance",
		);
		assertEqual(timedFalse.allowTapCombo, false, "explicit false allowTapCombo preserved");
		assertEqual(
			timedFalse.exitConditions.length,
			PET_INTERACTIVE_EXIT_CONDITIONS_MAX,
			"caps exit conditions at PET_INTERACTIVE_EXIT_CONDITIONS_MAX",
		);

		const chaseClamped = adaptInteractiveConfigForMode(
			{
				mode: "cursor_chase",
				exitMode: "any",
				exitConditions: [],
				chaseSpeedPx: 9999,
				catchRadiusPx: 5,
				baseFps: 0,
				cursorItemId: "  kite-01  ",
			},
			"cursor_chase",
		);
		assertEqual(chaseClamped.chaseSpeedPx, 520, "chaseSpeedPx clamped to 520");
		assertEqual(chaseClamped.catchRadiusPx, 24, "catchRadiusPx clamped to 24");
		assertEqual(chaseClamped.baseFps, 1, "baseFps clamped to min 1");
		assertEqual(chaseClamped.cursorItemId, "kite-01", "cursorItemId trimmed");
	},
);

runSuite(
	"toEditorInteractiveConfig and normalizeInteractiveConfigForWire preserve zero values and strip _uid",
	() => {
		const fallbackEditor = toEditorInteractiveConfig(undefined);
		assertEqual(
			fallbackEditor.mode,
			"tap_accelerate",
			"undefined config creates tap_accelerate default",
		);

		const emptyCondsEditor = toEditorInteractiveConfig({
			mode: "cursor_chase",
			exitMode: "all",
			exitConditions: [],
			chaseSpeedPx: 260,
		});
		assertEqual(
			emptyCondsEditor.exitConditions.length,
			2,
			"empty exitConditions repopulated with defaults",
		);

		const tapWire = normalizeInteractiveConfigForWire({
			mode: "tap_accelerate",
			exitMode: "all",
			exitConditions: [
				{ metric: "energy", op: "gte", value: Number.NaN },
				{ metric: "tap_count", op: "gte", value: 12.6 },
			],
			baseFps: 8.126,
			maxFps: 24.456,
			tapBoost: 2.5,
			decayPerSec: 0,
		});
		assertEqual(tapWire.decayPerSec, 0, "wire preserves 0 decayPerSec");
		assertEqual(tapWire.baseFps, 8.13, "wire rounds baseFps to 2 decimals");
		assertJsonEqual(
			tapWire.exitConditions,
			[
				{ metric: "energy", op: "gte", value: 1 },
				{ metric: "tap_count", op: "gte", value: 13 },
			],
			"wire replaces NaN with 1 and rounds integer metric",
		);
		assert(!("_uid" in (tapWire.exitConditions[0] ?? {})), "wire strips _uid");

		const timedWire = normalizeInteractiveConfigForWire({
			mode: "timed_performance",
			exitMode: "any",
			exitConditions: [{ metric: "elapsed_sec", op: "gte", value: 30 }],
			allowTapCombo: false,
		});
		assertEqual(timedWire.allowTapCombo, false, "timed wire preserves false allowTapCombo");

		const chaseWire = normalizeInteractiveConfigForWire({
			mode: "cursor_chase",
			exitMode: "any",
			exitConditions: [{ metric: "catch_count", op: "gte", value: 3 }],
			chaseSpeedPx: 240.4,
			catchRadiusPx: 64.6,
			baseFps: 0,
			cursorItemId: "   ",
		} as PetInteractiveStepConfig);
		assertEqual(chaseWire.chaseSpeedPx, 240, "wire rounds chaseSpeedPx");
		assertEqual(chaseWire.catchRadiusPx, 65, "wire rounds catchRadiusPx");
		assertEqual(chaseWire.baseFps, 0, "wire preserves explicit finite 0 baseFps");
		assertEqual(chaseWire.cursorItemId, undefined, "blank cursorItemId omitted on wire");
	},
);

console.log(
	`# PASS: studio/src/components/pet/ruleSteps/interactiveStepTemplates.test.ts (${passed} test suites passed)`,
);
