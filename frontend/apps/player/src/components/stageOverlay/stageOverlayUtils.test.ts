import type { Live2DHeadTransform } from "@muxiaokui/shared";
import {
	computePosePlaybackPlan,
	hasValidHeadBox,
	isSameLayoutHeadBox,
	resolveBuiltinPropKind,
	toMotionCss,
} from "./stageOverlayUtils.ts";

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

function runTest(name: string, fn: () => void): void {
	fn();
	passed += 1;
	console.log(`PASS: ${name}`);
}

runTest("resolveBuiltinPropKind handles normal, casing, whitespace and unknown inputs", () => {
	assertEqual(resolveBuiltinPropKind("  PROP_ANGRY_01 "), "angry_vein", "trim and lowercase angry");
	assertEqual(resolveBuiltinPropKind("spin_stars"), "dizzy_stars", "spin stars mapping");
	assertEqual(
		resolveBuiltinPropKind("prop_dizzy_stars"),
		"dizzy_stars",
		"stock dizzy prop falls back to generic vector sticker",
	);
	assertEqual(resolveBuiltinPropKind("hula_hoop"), "hula_hoop", "hula hoop mapping");
	assertEqual(resolveBuiltinPropKind("kite_fly"), "kite", "kite mapping");
	assertEqual(resolveBuiltinPropKind("   "), null, "whitespace only returns null");
	assertEqual(resolveBuiltinPropKind("completely_unknown"), null, "unknown id returns null");
});

runTest("hasValidHeadBox and isSameLayoutHeadBox distinguish zero/NaN and 0.5px threshold", () => {
	const valid: Live2DHeadTransform = {
		centerX: 200,
		centerY: 220,
		headWidth: 180,
		headHeight: 240,
		angleX: 0,
		angleY: 0,
		angleZ: 0,
		breath: 0,
		bodyAngleZ: 0,
	};
	assertEqual(hasValidHeadBox(null), false, "null head box invalid");
	assertEqual(hasValidHeadBox({ ...valid, headWidth: 0 }), false, "zero width invalid");
	assertEqual(hasValidHeadBox({ ...valid, centerX: Number.NaN }), false, "NaN centerX invalid");
	assertEqual(hasValidHeadBox(valid), true, "valid head box accepted");

	assertEqual(isSameLayoutHeadBox(null, valid), false, "null prev differs");
	assertEqual(isSameLayoutHeadBox(valid, { ...valid, centerX: 200.49 }), true, "delta < 0.5px");
	assertEqual(isSameLayoutHeadBox(valid, { ...valid, centerX: 200.5 }), false, "delta == 0.5px");
});

runTest("computePosePlaybackPlan caps low-frame sprites and clamps video playbackRate", () => {
	const twoFrame = computePosePlaybackPlan({ fps: 4, frameCount: 2, isVideo: false }, 20);
	assertEqual(twoFrame.effectivePoseFps, 8.5, "2-frame sprite capped at 8.5 fps");
	assert(Boolean(twoFrame.lowFrameBoostMotionStyle?.animation), "boost animation added");

	const threeFrame = computePosePlaybackPlan({ fps: 4, frameCount: 3, isVideo: false }, 20);
	assertEqual(threeFrame.effectivePoseFps, 12, "3-frame sprite capped at 12 fps");

	const zeroBaseVideo = computePosePlaybackPlan({ fps: 0, frameCount: 1, isVideo: true }, 1);
	assertEqual(zeroBaseVideo.videoPlaybackRate, 0.35, "video playbackRate floor clamped to 0.35");

	const fastVideo = computePosePlaybackPlan({ fps: 10, frameCount: 1, isVideo: true }, 80);
	assertEqual(fastVideo.videoPlaybackRate, 4.0, "video playbackRate ceiling clamped to 4.0");

	const invalidOverride = computePosePlaybackPlan(
		{ fps: 0, frameCount: 4, isVideo: false },
		Number.POSITIVE_INFINITY,
	);
	assertEqual(invalidOverride.effectivePoseFps, 8, "invalid override falls back to default 8 fps");
	assertEqual(invalidOverride.videoPlaybackRate, 1, "invalid override keeps 1x playbackRate");
	assertEqual(invalidOverride.lowFrameBoostMotionStyle, null, "no boost motion without override");

	const negativeBaseFps = computePosePlaybackPlan({ fps: -1, frameCount: 4, isVideo: false }, null);
	assertEqual(negativeBaseFps.effectivePoseFps, 8, "negative base fps falls back to default 8 fps");
});

runTest("toMotionCss returns empty object for undefined or none style", () => {
	assertEqual(Object.keys(toMotionCss(undefined)).length, 0, "undefined style empty");
	assertEqual(Object.keys(toMotionCss("none")).length, 0, "none style empty");
});

console.log(`stageOverlayUtils tests passed: ${passed}`);
