import {
	EMPTY_LIVE2D_MODEL_LABELS,
	countLive2DModelLabels,
	formatExpressionLabel,
	formatMotionGroupLabel,
	normalizeLive2DModelLabels,
	resolveLive2DLabel,
} from "./live2dLabels.ts";
import type { Live2DModelLabels } from "./protocol.ts";

function assertEqual<T>(actual: T, expected: T, message: string): void {
	if (actual !== expected) {
		throw new Error(
			`${message}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`,
		);
	}
}

function assertDeepEqual<T>(actual: T, expected: T, message: string): void {
	const actualJson = JSON.stringify(actual);
	const expectedJson = JSON.stringify(expected);
	if (actualJson !== expectedJson) {
		throw new Error(`${message}: expected ${expectedJson}, got ${actualJson}`);
	}
}

function testRawPassthrough(): void {
	assertEqual(formatExpressionLabel("default"), "default", "unmapped default expression");
	assertEqual(formatExpressionLabel("WINK_RIGHT"), "WINK_RIGHT", "unmapped WINK_RIGHT expression");
	assertEqual(
		formatExpressionLabel("  custom_smile  "),
		"custom_smile",
		"trimmed unmapped expression",
	);
	assertEqual(formatExpressionLabel("   "), "", "blank expression");

	assertEqual(formatMotionGroupLabel("TapBody"), "TapBody", "unmapped TapBody motion");
	assertEqual(formatMotionGroupLabel("idle"), "idle", "unmapped idle motion");
	assertEqual(formatMotionGroupLabel("Walk"), "Walk", "unmapped Walk motion");
	assertEqual(formatMotionGroupLabel("Wave"), "Wave", "unmapped Wave motion");
	assertEqual(
		formatMotionGroupLabel("  CustomDance  ", EMPTY_LIVE2D_MODEL_LABELS),
		"CustomDance",
		"empty labels object passthrough",
	);
}

function testResolvePriority(): void {
	const map = {
		happy: "开心",
		Happy: "大笑",
		WINK_LEFT: "  左眼眨眼  ",
		emptyVal: "   ",
	};
	assertEqual(resolveLive2DLabel("happy", map), "开心", "exact match lowercase");
	assertEqual(resolveLive2DLabel("Happy", map), "大笑", "exact match capitalized");
	assertEqual(resolveLive2DLabel("HAPPY", map), "开心", "case-insensitive fallback");
	assertEqual(resolveLive2DLabel("wink_left", map), "左眼眨眼", "case-insensitive trimmed value");
	assertEqual(resolveLive2DLabel("emptyVal", map), "emptyVal", "blank value falls back to raw");
	assertEqual(resolveLive2DLabel("unknown", map), "unknown", "missing key falls back to raw");
}

function testFullLabelsVsPlainRecord(): void {
	const fullLabels: Live2DModelLabels = {
		expressions: { happy: "微笑", shy: "脸红" },
		motionGroups: { TapBody: "轻戳", Walk: "散步" },
	};
	assertEqual(formatExpressionLabel("happy", fullLabels), "微笑", "full labels expression exact");
	assertEqual(formatExpressionLabel("SHY", fullLabels), "脸红", "full labels expression ci");
	assertEqual(
		formatExpressionLabel("TapBody", fullLabels),
		"TapBody",
		"expression does not read motionGroups",
	);
	assertEqual(formatMotionGroupLabel("TapBody", fullLabels), "轻戳", "full labels motion exact");
	assertEqual(formatMotionGroupLabel("walk", fullLabels), "散步", "full labels motion ci");
	assertEqual(
		formatMotionGroupLabel("happy", fullLabels),
		"happy",
		"motion does not read expressions",
	);

	assertEqual(
		formatExpressionLabel("happy", { happy: "纯映射微笑" }),
		"纯映射微笑",
		"plain record expression",
	);
	assertEqual(
		formatMotionGroupLabel("Walk", { Walk: "纯映射走路" }),
		"纯映射走路",
		"plain record motion",
	);
}

function testPlainRecordWithReservedKeyNames(): void {
	const plainRecord: Record<string, string> = {
		expressions: "表情展示",
		motionGroups: "动作组展示",
	};
	assertEqual(
		formatExpressionLabel("expressions", plainRecord),
		"表情展示",
		"plain record key named expressions not misdetected",
	);
	assertEqual(
		formatMotionGroupLabel("motionGroups", plainRecord),
		"动作组展示",
		"plain record key named motionGroups not misdetected",
	);
}

function testNormalizeAndCount(): void {
	const normalized = normalizeLive2DModelLabels({
		expressions: {
			" happy ": " 开心 ",
			"   ": "ignored",
			blankValue: "   ",
		},
		motionGroups: {
			" TapBody ": " 轻戳 ",
			empty: "",
		},
	});
	assertDeepEqual(
		normalized,
		{
			expressions: { happy: "开心" },
			motionGroups: { TapBody: "轻戳" },
		},
		"normalizeLive2DModelLabels trims and strips blank entries",
	);
	assertDeepEqual(
		normalizeLive2DModelLabels(null),
		{ expressions: {}, motionGroups: {} },
		"normalizeLive2DModelLabels handles null",
	);

	assertEqual(countLive2DModelLabels(null), 0, "count null");
	assertEqual(countLive2DModelLabels(EMPTY_LIVE2D_MODEL_LABELS), 0, "count empty");
	assertEqual(
		countLive2DModelLabels({
			expressions: { happy: "开心", empty: "  " },
			motionGroups: { Walk: "走路", Wave: "挥手" },
		}),
		3,
		"count non-empty entries across both maps",
	);
}

testRawPassthrough();
testResolvePriority();
testFullLabelsVsPlainRecord();
testPlainRecordWithReservedKeyNames();
testNormalizeAndCount();

console.log("PASS: shared/src/live2dLabels.test.ts (5 test suites passed)");
