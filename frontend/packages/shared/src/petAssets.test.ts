import { ApiClientError, CompanionApiClient, StudioApiClient } from "./api.ts";
import { VoiceCueAuditionPlayer } from "./audio.ts";
import {
	DEFAULT_HEAD_FOLLOW_PROFILE,
	DEFAULT_PET_ANIMATION_PLACEMENT,
	DEFAULT_PET_ITEM_ANCHOR,
	type Live2DHeadTransform,
	PET_ANIMATION_FADE_MAX,
	PET_ANIMATION_FADE_MIN,
	PET_ANIMATION_FPS_MAX,
	PET_ANIMATION_FPS_MIN,
	PET_ASSET_OFFSET_MAX,
	PET_ASSET_OFFSET_MIN,
	PET_ASSET_ROTATION_MAX,
	PET_ASSET_ROTATION_MIN,
	PET_ASSET_SCALE_MAX,
	PET_ASSET_SCALE_MIN,
	computeFrameIndex,
	computeHeadwearTransform,
	computePetDropZones,
	computePoseOverlayTransform,
	computePropOverlayTransform,
	computeStageOverlayFrame,
	daysInGregorianMonth,
	getPetItemPrimaryImageUrl,
	gregorianToLunarMonthDay,
	isVideoFrameMime,
	normalizePetAnimationPlacement,
	normalizePetItemAnchor,
} from "./petAssets.ts";
import {
	MAX_RULE_STEP_EQUIP_ITEMS,
	PET_EQUIP_SLOTS,
	resolveEffectiveEquippedItems,
	toggleSlotExclusiveEquipItems,
} from "./petEquipSlots.ts";
import type { PetItemView } from "./protocol.ts";
import { RUNTIME_IDS } from "./runtimeBootstrap.ts";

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

function makePetItem(overrides: Partial<PetItemView> = {}): PetItemView {
	return {
		id: "hat-default",
		name: "默认小帽",
		description: "",
		builtin: false,
		enabled: true,
		category: "headwear",
		draggable: true,
		preferredZone: "head",
		inventoryOrder: 10,
		equippable: { slot: "head", anchor: { ...DEFAULT_PET_ITEM_ANCHOR } },
		fps: 1,
		frameCount: 1,
		frames: [
			{
				filename: "001.png",
				url: "/api/pet/items/hat-default/v1/001.png",
				mimeType: "image/png",
				width: 256,
				height: 256,
				sizeBytes: 4096,
			},
		],
		versionTag: "v1",
		...overrides,
	};
}

function testNormalizeAnchorAndPlacement(): void {
	const defAnchor = normalizePetItemAnchor(undefined);
	assertEqual(defAnchor.offsetX, DEFAULT_PET_ITEM_ANCHOR.offsetX, "default anchor offsetX");
	assertEqual(defAnchor.offsetY, DEFAULT_PET_ITEM_ANCHOR.offsetY, "default anchor offsetY");
	assertEqual(defAnchor.scale, DEFAULT_PET_ITEM_ANCHOR.scale, "default anchor scale");
	assertEqual(defAnchor.rotation, DEFAULT_PET_ITEM_ANCHOR.rotation, "default anchor rotation");

	// Explicit 0 values must not fall back to non-zero defaults.
	const explicitZero = normalizePetItemAnchor({
		offsetX: -0,
		offsetY: 0,
		scale: 1,
		rotation: -0,
	});
	assertEqual(Object.is(explicitZero.offsetX, 0), true, "-0 offsetX normalized to +0");
	assertEqual(explicitZero.offsetY, 0, "explicit 0 offsetY preserved over -0.35 default");
	assertEqual(Object.is(explicitZero.rotation, 0), true, "-0 rotation normalized to +0");

	// Out-of-bounds clamping and non-finite guards.
	const clampedHigh = normalizePetItemAnchor({
		offsetX: 5,
		offsetY: -9,
		scale: 99,
		rotation: 720,
	});
	assertEqual(clampedHigh.offsetX, PET_ASSET_OFFSET_MAX, "offsetX clamped to max");
	assertEqual(clampedHigh.offsetY, PET_ASSET_OFFSET_MIN, "offsetY clamped to min");
	assertEqual(clampedHigh.scale, PET_ASSET_SCALE_MAX, "scale clamped to max");
	assertEqual(clampedHigh.rotation, PET_ASSET_ROTATION_MAX, "rotation clamped to max");

	const clampedLow = normalizePetItemAnchor({
		offsetX: Number.NaN,
		offsetY: Number.POSITIVE_INFINITY,
		scale: 0.001,
		rotation: -999,
	});
	assertEqual(clampedLow.offsetX, DEFAULT_PET_ITEM_ANCHOR.offsetX, "NaN offsetX fallback");
	assertEqual(clampedLow.offsetY, DEFAULT_PET_ITEM_ANCHOR.offsetY, "Inf offsetY fallback");
	assertEqual(clampedLow.scale, PET_ASSET_SCALE_MIN, "scale clamped to min");
	assertEqual(clampedLow.rotation, PET_ASSET_ROTATION_MIN, "rotation clamped to min");

	// Animation placement normalization & motionStyle validation.
	const defPlacement = normalizePetAnimationPlacement(null);
	assertEqual(
		defPlacement.offsetX,
		DEFAULT_PET_ANIMATION_PLACEMENT.offsetX,
		"default placement offsetX",
	);
	assertEqual(defPlacement.scale, DEFAULT_PET_ANIMATION_PLACEMENT.scale, "default placement scale");
	assertEqual(defPlacement.motionStyle, "none", "default motionStyle");

	const styled = normalizePetAnimationPlacement({
		offsetX: 0.25,
		offsetY: -0.5,
		scale: 1.5,
		rotation: 45,
		motionStyle: "orbit",
	});
	assertEqual(styled.offsetX, 0.25, "valid placement offsetX");
	assertEqual(styled.offsetY, -0.5, "valid placement offsetY");
	assertEqual(styled.scale, 1.5, "valid placement scale");
	assertEqual(styled.rotation, 45, "valid placement rotation");
	assertEqual(styled.motionStyle, "orbit", "valid motionStyle preserved");

	const invalidStyle = normalizePetAnimationPlacement({
		motionStyle: "invalid_style" as unknown as "none",
	});
	assertEqual(invalidStyle.motionStyle, "none", "unknown motionStyle falls back to none");
}

function testGregorianToLunarCalendarAccuracy(): void {
	const cases: ReadonlyArray<{
		label: string;
		g: [number, number, number];
		expected: { year: number; month: number; day: number; isLeap: boolean };
	}> = [
		{
			label: "Epoch 1900-01-31",
			g: [1900, 1, 31],
			expected: { year: 1900, month: 1, day: 1, isLeap: false },
		},
		{
			label: "2024 CNY",
			g: [2024, 2, 10],
			expected: { year: 2024, month: 1, day: 1, isLeap: false },
		},
		{
			label: "2024 Mid-Autumn",
			g: [2024, 9, 17],
			expected: { year: 2024, month: 8, day: 15, isLeap: false },
		},
		{
			label: "2025 Eve (Chuxi)",
			g: [2025, 1, 28],
			expected: { year: 2024, month: 12, day: 29, isLeap: false },
		},
		{
			label: "2025 CNY",
			g: [2025, 1, 29],
			expected: { year: 2025, month: 1, day: 1, isLeap: false },
		},
		{
			label: "2025 Lantern",
			g: [2025, 2, 12],
			expected: { year: 2025, month: 1, day: 15, isLeap: false },
		},
		{
			label: "2025 Dragon Boat",
			g: [2025, 5, 31],
			expected: { year: 2025, month: 5, day: 5, isLeap: false },
		},
		{
			label: "2025 Normal 6-1",
			g: [2025, 6, 25],
			expected: { year: 2025, month: 6, day: 1, isLeap: false },
		},
		{
			label: "2025 Leap 6-1",
			g: [2025, 7, 25],
			expected: { year: 2025, month: 6, day: 1, isLeap: true },
		},
		{
			label: "2025 Qixi",
			g: [2025, 8, 29],
			expected: { year: 2025, month: 7, day: 7, isLeap: false },
		},
		{
			label: "2025 Mid-Autumn",
			g: [2025, 10, 6],
			expected: { year: 2025, month: 8, day: 15, isLeap: false },
		},
		{
			label: "2025 Chongyang",
			g: [2025, 10, 29],
			expected: { year: 2025, month: 9, day: 9, isLeap: false },
		},
		{
			label: "2026 CNY",
			g: [2026, 2, 17],
			expected: { year: 2026, month: 1, day: 1, isLeap: false },
		},
		{
			label: "2026 Lantern",
			g: [2026, 3, 3],
			expected: { year: 2026, month: 1, day: 15, isLeap: false },
		},
		{
			label: "2026 Dragon Boat",
			g: [2026, 6, 19],
			expected: { year: 2026, month: 5, day: 5, isLeap: false },
		},
		{
			label: "2026 Qixi",
			g: [2026, 8, 19],
			expected: { year: 2026, month: 7, day: 7, isLeap: false },
		},
		{
			label: "2026 Mid-Autumn",
			g: [2026, 9, 25],
			expected: { year: 2026, month: 8, day: 15, isLeap: false },
		},
		{
			label: "2026 Chongyang",
			g: [2026, 10, 18],
			expected: { year: 2026, month: 9, day: 9, isLeap: false },
		},
		// PMO/HKO UTC+8 boundary verification years (2027 CNY Feb 6, 2030 CNY Feb 3, 2033 leap 11th month).
		{
			label: "2027 CNY",
			g: [2027, 2, 6],
			expected: { year: 2027, month: 1, day: 1, isLeap: false },
		},
		{
			label: "2028 CNY",
			g: [2028, 1, 26],
			expected: { year: 2028, month: 1, day: 1, isLeap: false },
		},
		{
			label: "2029 Qixi",
			g: [2029, 8, 16],
			expected: { year: 2029, month: 7, day: 7, isLeap: false },
		},
		{
			label: "2030 CNY",
			g: [2030, 2, 3],
			expected: { year: 2030, month: 1, day: 1, isLeap: false },
		},
		{
			label: "2031 Mid-Autumn",
			g: [2031, 10, 1],
			expected: { year: 2031, month: 8, day: 15, isLeap: false },
		},
		{
			label: "2033 Leap 11-1",
			g: [2033, 12, 22],
			expected: { year: 2033, month: 11, day: 1, isLeap: true },
		},
		{
			label: "2034 CNY",
			g: [2034, 2, 19],
			expected: { year: 2034, month: 1, day: 1, isLeap: false },
		},
		{
			label: "2035 CNY",
			g: [2035, 2, 8],
			expected: { year: 2035, month: 1, day: 1, isLeap: false },
		},
	];

	for (const tc of cases) {
		const [gy, gm, gd] = tc.g;
		const actual = gregorianToLunarMonthDay(new Date(gy, gm - 1, gd));
		assert(actual !== null, `${tc.label}: expected non-null lunar date`);
		assertEqual(actual.year, tc.expected.year, `${tc.label} lunar year`);
		assertEqual(actual.month, tc.expected.month, `${tc.label} lunar month`);
		assertEqual(actual.day, tc.expected.day, `${tc.label} lunar day`);
		assertEqual(actual.isLeap, tc.expected.isLeap, `${tc.label} lunar isLeap`);
	}

	// Out-of-range and invalid Date boundaries.
	assertEqual(
		gregorianToLunarMonthDay(new Date(1900, 0, 30)),
		null,
		"before 1900-01-31 returns null",
	);
	assertEqual(gregorianToLunarMonthDay(new Date(2101, 2, 1)), null, "beyond 2100 returns null");
	assertEqual(gregorianToLunarMonthDay(new Date(Number.NaN)), null, "invalid Date returns null");
	const end2100 = gregorianToLunarMonthDay(new Date(2100, 11, 31));
	assert(end2100 !== null && end2100.year === 2100, "2100-12-31 supported");
}

function testEquippedItemResolutionAndPrimaryImage(): void {
	const headHat = makePetItem({
		id: "hat-daily",
		equippable: { slot: "head", anchor: DEFAULT_PET_ITEM_ANCHOR },
	});
	const faceGlasses = makePetItem({
		id: "glasses",
		equippable: { slot: "face", anchor: DEFAULT_PET_ITEM_ANCHOR },
	});
	const holidayHat = makePetItem({
		id: "hat-xmas",
		equippable: { slot: "head", anchor: DEFAULT_PET_ITEM_ANCHOR },
	});

	assertEqual(
		getPetItemPrimaryImageUrl(headHat),
		"/api/pet/items/hat-default/v1/001.png",
		"primary image resolves first frame url",
	);
	assertEqual(
		getPetItemPrimaryImageUrl(makePetItem({ frames: [] })),
		null,
		"empty frames returns null",
	);

	const overridden = resolveEffectiveEquippedItems([headHat, faceGlasses], [holidayHat]);
	assertEqual(overridden.length, 2, "override replaces only conflicting head slot");
	assertEqual(overridden[0].id, "glasses", "non-conflicting face slot preserved");
	assertEqual(overridden[1].id, "hat-xmas", "override head item active");

	const preserved = resolveEffectiveEquippedItems([headHat, faceGlasses], null);
	assertEqual(preserved.length, 2, "null override preserves all base equipped items");

	// Multi-slot override (head + left_hand + right_hand) preserves back & face, same-slot last-wins.
	const backWings = makePetItem({
		id: "back-wings",
		equippable: { slot: "back", anchor: DEFAULT_PET_ITEM_ANCHOR },
	});
	const leftSword = makePetItem({
		id: "sword-left",
		equippable: { slot: "left_hand", anchor: DEFAULT_PET_ITEM_ANCHOR },
	});
	const rightSword = makePetItem({
		id: "sword-right",
		equippable: { slot: "right_hand", anchor: DEFAULT_PET_ITEM_ANCHOR },
	});
	const multi = resolveEffectiveEquippedItems(
		[headHat, faceGlasses, backWings],
		[headHat, holidayHat, leftSword, rightSword],
	);
	assertEqual(
		multi.map((i) => i.id).join(","),
		"glasses,back-wings,hat-xmas,sword-left,sword-right",
		"multi-slot override preserves face/back and applies last-wins on duplicate head slot",
	);

	// toggleSlotExclusiveEquipItems: toggle off, cross-slot multi-select, same-slot replace at cap, cap on new slot.
	assertEqual(PET_EQUIP_SLOTS.length, 5, "exact 5 equip slots");
	assertEqual(MAX_RULE_STEP_EQUIP_ITEMS, 5, "max 5 rule step equip items");
	const catalog = [headHat, holidayHat, faceGlasses, backWings, leftSword, rightSword];
	const r1 = toggleSlotExclusiveEquipItems(["hat-daily"], "hat-daily", catalog);
	assertEqual(r1.nextIds.length, 0, "toggling selected item removes it");
	assertEqual(r1.replacedId, null, "removal has no replacedId");

	const r2 = toggleSlotExclusiveEquipItems(["hat-daily"], "sword-left", catalog);
	assertEqual(r2.nextIds.join(","), "hat-daily,sword-left", "cross-slot appends");

	const r3 = toggleSlotExclusiveEquipItems(["hat-daily", "sword-left"], "hat-xmas", catalog, 2);
	assertEqual(
		r3.nextIds.join(","),
		"sword-left,hat-xmas",
		"same-slot replaces existing even when at maxSelect",
	);
	assertEqual(r3.replacedId, "hat-daily", "same-slot reports replacedId");
	assertEqual(r3.limitReached, false, "same-slot replacement does not trigger limitReached");

	const r4 = toggleSlotExclusiveEquipItems(["hat-daily", "sword-left"], "sword-right", catalog, 2);
	assertEqual(r4.limitReached, true, "new slot at maxSelect triggers limitReached");
	assertEqual(r4.nextIds.join(","), "hat-daily,sword-left", "limitReached keeps prevIds");
	const legacyHeadwear = makePetItem({
		id: "hat-implicit",
		category: "headwear",
		equippable: undefined,
	});
	const r5 = toggleSlotExclusiveEquipItems(["hat-daily"], "hat-implicit", [
		...catalog,
		legacyHeadwear,
	]);
	assertEqual(
		r5.nextIds.join(","),
		"hat-implicit",
		"headwear without explicit equippable replaces explicit head-slot item",
	);
	assertEqual(r5.replacedId, "hat-daily", "implicit headwear reports replaced head item");
}

function testComputeHeadwearTransform(): void {
	const neutralHead: Live2DHeadTransform = {
		centerX: 240,
		centerY: 210,
		headWidth: 300,
		headHeight: 400,
		angleX: 0,
		angleY: 0,
		angleZ: 0,
		breath: 0,
		bodyAngleZ: 0,
	};
	const anchor = { offsetX: 0.1, offsetY: -0.35, scale: 0.6, rotation: 5 };
	const neutral = computeHeadwearTransform(anchor, neutralHead);
	assert(Math.abs(neutral.x - 270) < 1e-6, `neutral x expected 270, got ${neutral.x}`);
	assert(Math.abs(neutral.y - 70) < 1e-6, `neutral y expected 70, got ${neutral.y}`);
	assert(Math.abs(neutral.width - 180) < 1e-6, `neutral width expected 180, got ${neutral.width}`);
	assertEqual(neutral.rotationDeg, 5, "neutral rotation equals anchor.rotation");
	assertEqual(
		neutral.cssTransform,
		"translate3d(270.00px, 70.00px, 0) translate(-50%, -50%) rotate(5.00deg)",
		"neutral GPU cssTransform format",
	);

	// Tilting head + body follows calibrated rigid neck-pivot orbit and Cubism Core ratios:
	// rotation = anchor.rotation + angleZ * 0.5 + bodyAngleZ * 0.211 + bodyAngleX * 0.104.
	const tilted = computeHeadwearTransform(anchor, {
		...neutralHead,
		angleX: 20,
		angleY: 15,
		angleZ: 30,
		breath: 0.8,
		bodyAngleX: 10,
		bodyAngleY: 5,
		bodyAngleZ: 10,
	});
	const expectedRot = 5 + 30 * 0.5 + 10 * 0.211 + 10 * 0.104;
	assert(
		Math.abs(tilted.rotationDeg - expectedRot) < 1e-6,
		`expected rotation ${expectedRot}, got ${tilted.rotationDeg}`,
	);
	assert(tilted.x > neutral.x + 40, "neck-pivot head roll + body sway orbits headwear right");
	assert(tilted.y > neutral.y, "clockwise roll of right-of-center crown arc dips slightly");

	// Pure head roll around neck pivot preserves exact rigid radius from neck pivot and mirrors cleanly.
	const centeredAnchor = { offsetX: 0, offsetY: -0.43, scale: 0.86, rotation: 0 };
	const pivotY = neutralHead.centerY + 0.117 * neutralHead.headHeight;
	const neutralCentered = computeHeadwearTransform(centeredAnchor, neutralHead);
	const baseRadius = Math.hypot(
		neutralCentered.x - neutralHead.centerX,
		neutralCentered.y - pivotY,
	);
	const rollPos = computeHeadwearTransform(centeredAnchor, { ...neutralHead, angleZ: 30 });
	const rollNeg = computeHeadwearTransform(centeredAnchor, { ...neutralHead, angleZ: -30 });
	const posRadius = Math.hypot(rollPos.x - neutralHead.centerX, rollPos.y - pivotY);
	assert(
		Math.abs(posRadius - baseRadius) < 1e-6,
		`pure ParamAngleZ preserves neck pivot radius (${posRadius} vs ${baseRadius})`,
	);
	assert(
		Math.abs(rollPos.x + rollNeg.x - 2 * neutralHead.centerX) < 1e-6,
		"symmetric opposite ParamAngleZ produces mirror-symmetric X",
	);
	assert(
		Math.abs(rollPos.y - rollNeg.y) < 1e-6 && rollPos.y > neutralCentered.y,
		"symmetric opposite ParamAngleZ shares equal downward arc dip",
	);
	assertEqual(rollPos.rotationDeg, 15, "ParamAngleZ=+30 rotates headwear +15 deg");
	assertEqual(rollNeg.rotationDeg, -15, "ParamAngleZ=-30 rotates headwear -15 deg");

	// Upper-body X/Y sway and breath move headwear smoothly even when head angles stay 0.
	const bodyRight = computeHeadwearTransform(centeredAnchor, {
		...neutralHead,
		bodyAngleX: 10,
	});
	const bodyLeft = computeHeadwearTransform(centeredAnchor, {
		...neutralHead,
		bodyAngleX: -10,
	});
	assert(bodyRight.x > neutralCentered.x, "positive bodyAngleX shifts headwear right");
	assert(
		Math.abs(bodyRight.x + bodyLeft.x - 2 * neutralHead.centerX) < 1e-6,
		"bodyAngleX sway is strictly mirror-symmetric",
	);
	const bodyLift = computeHeadwearTransform(centeredAnchor, {
		...neutralHead,
		bodyAngleY: 10,
		breath: 1,
	});
	assert(bodyLift.y < neutralCentered.y, "positive bodyAngleY and breath lift headwear upward");

	// Independent bodyAngleZ symmetry & clamping guards.
	const bodyZPos = computeHeadwearTransform(centeredAnchor, { ...neutralHead, bodyAngleZ: 10 });
	const bodyZNeg = computeHeadwearTransform(centeredAnchor, { ...neutralHead, bodyAngleZ: -10 });
	assert(
		Math.abs(bodyZPos.x + bodyZNeg.x - 2 * neutralHead.centerX) < 1e-6 &&
			Math.abs(bodyZPos.rotationDeg + bodyZNeg.rotationDeg) < 1e-6,
		"bodyAngleZ tilt and horizontal shift are strictly mirror-symmetric",
	);
	const extreme = computeHeadwearTransform(centeredAnchor, {
		...neutralHead,
		angleZ: 120,
		bodyAngleZ: 90,
		breath: 5,
	});
	const clampedMax = computeHeadwearTransform(centeredAnchor, {
		...neutralHead,
		angleZ: 45,
		bodyAngleZ: 45,
		breath: 1,
	});
	assertEqual(extreme.cssTransform, clampedMax.cssTransform, "extreme pose angles clamp to bounds");

	// Non-head slots (back / hand) follow torso sway & breath only and never orbit with head roll.
	const backAnchor = { offsetX: 0, offsetY: 0.28, scale: 0.5, rotation: 0 };
	const backNeutral = computeHeadwearTransform(backAnchor, neutralHead, "back");
	const backHeadRollOnly = computeHeadwearTransform(
		backAnchor,
		{ ...neutralHead, angleX: 30, angleY: 30, angleZ: 30 },
		"back",
	);
	assertEqual(
		backHeadRollOnly.cssTransform,
		backNeutral.cssTransform,
		"back slot ignores pure head angleX/Y/Z instead of whipping counter-clockwise below neck",
	);
	const handTorsoSway = computeHeadwearTransform(
		backAnchor,
		{ ...neutralHead, angleZ: 30, bodyAngleX: 10, breath: 1 },
		"left_hand",
	);
	assert(
		handTorsoSway.x > backNeutral.x && handTorsoSway.y < backNeutral.y,
		"left_hand slot still follows bodyAngleX and breath smoothly",
	);

	// Explicit left_hand -> armL and right_hand -> armR binding, independent of anchor offsetX sign.
	const rightHandAnchor = { offsetX: -0.25, offsetY: 0.22, scale: 0.45, rotation: 0 };
	const leftHandAnchor = { offsetX: 0.25, offsetY: 0.22, scale: 0.45, rotation: 0 };
	const rightHandNeutral = computeHeadwearTransform(rightHandAnchor, neutralHead, "right_hand");
	const leftHandNeutral = computeHeadwearTransform(leftHandAnchor, neutralHead, "left_hand");
	const rightHandRaised = computeHeadwearTransform(
		rightHandAnchor,
		{ ...neutralHead, armR: 1, armL: -1 },
		"right_hand",
	);
	const leftHandRaised = computeHeadwearTransform(
		leftHandAnchor,
		{ ...neutralHead, armL: 1, armR: -1 },
		"left_hand",
	);
	assert(
		rightHandRaised.y < rightHandNeutral.y &&
			rightHandRaised.x < rightHandNeutral.x &&
			Math.abs(rightHandRaised.rotationDeg - 36) < 0.05,
		"right_hand lifts up-outward +36 deg CW on armR=+1 and ignores armL",
	);
	assert(
		leftHandRaised.y < leftHandNeutral.y &&
			leftHandRaised.x > leftHandNeutral.x &&
			Math.abs(leftHandRaised.rotationDeg + 36) < 0.05,
		"left_hand lifts up-outward -36 deg CCW on armL=+1 and ignores armR",
	);
	assert(
		Math.abs(rightHandRaised.y - leftHandRaised.y) < 1e-6 &&
			Math.abs(rightHandRaised.x + leftHandRaised.x - 2 * neutralHead.centerX) < 1e-6,
		"left_hand/right_hand shoulder pivot orbits are strictly mirror-symmetric",
	);
	// Even when offsetX has opposite sign, slot binding strictly governs arm selection.
	const leftHandNegativeX = computeHeadwearTransform(
		{ offsetX: -0.25, offsetY: 0.22, scale: 0.45, rotation: 0 },
		{ ...neutralHead, armL: 1, armR: -1 },
		"left_hand",
	);
	assert(
		Math.abs(leftHandNegativeX.rotationDeg + 36) < 0.05,
		"left_hand binds strictly to armL even when offsetX < 0",
	);
	const rightHandPositiveX = computeHeadwearTransform(
		{ offsetX: 0.25, offsetY: 0.22, scale: 0.45, rotation: 0 },
		{ ...neutralHead, armR: 1, armL: -1 },
		"right_hand",
	);
	assert(
		Math.abs(rightHandPositiveX.rotationDeg - 36) < 0.05,
		"right_hand binds strictly to armR even when offsetX > 0",
	);
	const rightHandTucked = computeHeadwearTransform(
		rightHandAnchor,
		{ ...neutralHead, armR: -1 },
		"right_hand",
	);
	const leftHandTucked = computeHeadwearTransform(
		leftHandAnchor,
		{ ...neutralHead, armL: -1 },
		"left_hand",
	);
	assert(
		Math.abs(rightHandTucked.rotationDeg + 22) < 0.05 &&
			Math.abs(leftHandTucked.rotationDeg - 22) < 0.05,
		"negative armR/armL tuck rotates -22/+22 deg mirror-symmetrically",
	);
	const nanLimbsSafe = computeHeadwearTransform(
		rightHandAnchor,
		{ ...neutralHead, stand: Number.NaN, armL: Number.POSITIVE_INFINITY, armR: Number.NaN },
		"right_hand",
		{ ...DEFAULT_HEAD_FOLLOW_PROFILE, standLiftRatio: Number.NaN },
	);
	assertEqual(
		nanLimbsSafe.cssTransform,
		rightHandNeutral.cssTransform,
		"NaN/Inf stand/armL/armR/standLiftRatio safely degrade to neutral without NaN",
	);
	const backWithArms = computeHeadwearTransform(
		backAnchor,
		{ ...neutralHead, armL: 1, armR: 1, stand: 1 },
		"back",
	);
	assertEqual(
		backWithArms.cssTransform,
		backNeutral.cssTransform,
		"back slot ignores armL/armR and standLiftRatio",
	);

	// Optional standLiftRatio lifts head/face slots upward when ParamStand=1; default 0 preserves exact zero drift.
	const headAtStandDefault = computeHeadwearTransform(anchor, { ...neutralHead, stand: 1 }, "head");
	assertEqual(
		headAtStandDefault.cssTransform,
		neutral.cssTransform,
		"default standLiftRatio=0 keeps headwear strictly aligned on built-in dual-posture model",
	);
	const headAtStandCustomLift = computeHeadwearTransform(
		anchor,
		{ ...neutralHead, stand: 1 },
		"head",
		{ ...DEFAULT_HEAD_FOLLOW_PROFILE, standLiftRatio: 0.05 },
	);
	assert(
		Math.abs(neutral.y - headAtStandCustomLift.y - neutralHead.headHeight * 0.05) < 1e-6,
		"custom standLiftRatio lifts head slot by exact stand * standLiftRatio * headHeight",
	);

	// Sub-0.005 negative values normalize cleanly without "-0.00" CSS jitter.
	const tinyNeg = computeHeadwearTransform(
		{ offsetX: 0, offsetY: 0, scale: 0.5, rotation: -0.001 },
		{ ...neutralHead, centerX: -0.001, centerY: -0.001 },
	);
	assert(
		!tinyNeg.cssTransform.includes("-0.00"),
		`cssTransform avoids -0.00 jitter: ${tinyNeg.cssTransform}`,
	);

	// Looking down shifts headwear downward; zero cumulative drift after repeated oscillations.
	const lookDown = computeHeadwearTransform(anchor, { ...neutralHead, angleY: -20 });
	assert(lookDown.y > neutral.y, "negative angleY shifts headwear downward");

	for (let i = 0; i < 50; i++) {
		computeHeadwearTransform(anchor, {
			...neutralHead,
			angleX: Math.sin(i) * 30,
			angleY: Math.cos(i) * 30,
			angleZ: Math.sin(i * 0.5) * 20,
			breath: (i % 10) / 10,
			bodyAngleX: Math.sin(i * 0.2) * 10,
			bodyAngleY: Math.cos(i * 0.4) * 10,
			bodyAngleZ: Math.cos(i * 0.3) * 10,
		});
	}
	const afterOscillation = computeHeadwearTransform(anchor, neutralHead);
	assertEqual(
		afterOscillation.cssTransform,
		neutral.cssTransform,
		"stateless transform exhibits zero cumulative drift",
	);

	// NaN / Infinity safety
	const safe = computeHeadwearTransform(
		{ offsetX: Number.NaN, offsetY: Number.NaN, scale: Number.NaN, rotation: Number.NaN },
		{
			centerX: Number.NaN,
			centerY: Number.POSITIVE_INFINITY,
			headWidth: -50,
			headHeight: Number.NaN,
			angleX: Number.NaN,
			angleY: Number.NaN,
			angleZ: Number.NaN,
			breath: Number.NaN,
			bodyAngleX: Number.NaN,
			bodyAngleY: Number.NEGATIVE_INFINITY,
			bodyAngleZ: Number.NaN,
		},
	);
	assert(
		!safe.cssTransform.includes("NaN"),
		`cssTransform must never contain NaN: ${safe.cssTransform}`,
	);
	assertEqual(safe.width, 0, "negative headWidth clamped to 0");
}

function testComputeFrameIndex(): void {
	assertEqual(computeFrameIndex(0, 0, 12, true), -1, "0 frames returns -1");
	assertEqual(computeFrameIndex(100, -3, 12, false), -1, "negative frames returns -1");
	assertEqual(computeFrameIndex(100, Number.NaN, 12, true), -1, "NaN frames returns -1");
	assertEqual(computeFrameIndex(500, 1, 12, true), 0, "single frame returns 0");
	assertEqual(computeFrameIndex(-100, 6, 12, true), 0, "negative elapsedMs clamps to 0");
	assertEqual(computeFrameIndex(Number.NaN, 6, 12, true), 0, "NaN elapsedMs clamps to 0");
	assertEqual(computeFrameIndex(500, 6, 0, true), 0, "0 fps stays on frame 0");

	// 4 frames at 10 fps = 100ms per frame
	assertEqual(computeFrameIndex(0, 4, 10, true), 0, "t=0ms -> frame 0");
	assertEqual(computeFrameIndex(99, 4, 10, true), 0, "t=99ms -> frame 0");
	assertEqual(computeFrameIndex(100, 4, 10, true), 1, "t=100ms -> frame 1");
	assertEqual(computeFrameIndex(399, 4, 10, true), 3, "t=399ms -> frame 3");
	assertEqual(computeFrameIndex(400, 4, 10, true), 0, "loop=true wraps at 400ms");
	assertEqual(computeFrameIndex(550, 4, 10, true), 1, "loop=true wraps to frame 1 at 550ms");
	assertEqual(computeFrameIndex(400, 4, 10, false), 3, "loop=false holds final frame at 400ms");
	assertEqual(computeFrameIndex(99999, 4, 10, false), 3, "loop=false holds final frame long after");

	// Floating-point exact boundary: (290 * 100) / 1000 = 29 (avoids (290/1000)*100 = 28.999999999999996)
	assertEqual(
		computeFrameIndex(290, 40, 100, false),
		29,
		"exact integer boundary avoids float drift",
	);
}

function testSharedConstantsAndDaysInGregorianMonth(): void {
	assertEqual(PET_ASSET_OFFSET_MIN, -1, "PET_ASSET_OFFSET_MIN");
	assertEqual(PET_ASSET_OFFSET_MAX, 1, "PET_ASSET_OFFSET_MAX");
	assertEqual(PET_ASSET_SCALE_MIN, 0.1, "PET_ASSET_SCALE_MIN");
	assertEqual(PET_ASSET_SCALE_MAX, 3, "PET_ASSET_SCALE_MAX");
	assertEqual(PET_ASSET_ROTATION_MIN, -180, "PET_ASSET_ROTATION_MIN");
	assertEqual(PET_ASSET_ROTATION_MAX, 180, "PET_ASSET_ROTATION_MAX");
	assertEqual(PET_ANIMATION_FPS_MIN, 0.5, "PET_ANIMATION_FPS_MIN");
	assertEqual(PET_ANIMATION_FPS_MAX, 60, "PET_ANIMATION_FPS_MAX");
	assertEqual(PET_ANIMATION_FADE_MIN, 0, "PET_ANIMATION_FADE_MIN");
	assertEqual(PET_ANIMATION_FADE_MAX, 3000, "PET_ANIMATION_FADE_MAX");

	const expectedByMonth = [31, 29, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31];
	for (let m = 1; m <= 12; m++) {
		assertEqual(daysInGregorianMonth(m), expectedByMonth[m - 1], `daysInGregorianMonth(${m})`);
	}
	assertEqual(daysInGregorianMonth(0), 31, "month 0 fallback 31");
	assertEqual(daysInGregorianMonth(-2), 31, "negative month fallback 31");
	assertEqual(daysInGregorianMonth(13), 31, "month 13 fallback 31");
	assertEqual(daysInGregorianMonth(2.5), 31, "fractional month fallback 31");
	assertEqual(daysInGregorianMonth(Number.NaN), 31, "NaN month fallback 31");
	assertEqual(daysInGregorianMonth(Number.POSITIVE_INFINITY), 31, "Infinity month fallback 31");

	// Runtime IDs contract must stay 1:1 aligned with backend protocol.RuntimeID* constants.
	assertEqual(RUNTIME_IDS.node, "runtime-node", "RUNTIME_IDS.node");
	assertEqual(RUNTIME_IDS.dsh, "runtime-dsh", "RUNTIME_IDS.dsh");
	assertEqual(RUNTIME_IDS.uv, "runtime-uv", "RUNTIME_IDS.uv");
	assertEqual(RUNTIME_IDS.python, "runtime-python", "RUNTIME_IDS.python");
	assertEqual(RUNTIME_IDS.ffmpeg, "runtime-ffmpeg", "RUNTIME_IDS.ffmpeg");
	assertEqual(RUNTIME_IDS.llama, "runtime-llama", "RUNTIME_IDS.llama");
	assertEqual(RUNTIME_IDS.smartTurn, "runtime-smart-turn", "RUNTIME_IDS.smartTurn");
}

function testComputeStageOverlayFrame(): void {
	const identity = computeStageOverlayFrame(undefined);
	assertEqual(identity.scale, 1, "default overlay scale is 1");
	assertEqual(identity.translateXPct, 0, "default overlay translateXPct is 0");
	assertEqual(identity.translateYPct, 0, "default overlay translateYPct is 0");
	assertEqual(
		identity.cssTransform,
		"translate3d(0.000%, 0.000%, 0) scale(1.0000)",
		"default framing produces exact identity transform",
	);

	const shrunkShifted = computeStageOverlayFrame({
		scale: 0.35,
		offsetX: 0.2,
		offsetY: -0.4,
	});
	assertEqual(shrunkShifted.scale, 0.35, "0.35 scale preserved");
	assertEqual(shrunkShifted.translateXPct, 10, "offsetX 0.2 shifts +10%");
	assertEqual(shrunkShifted.translateYPct, -20, "offsetY -0.4 shifts -20%");
	assertEqual(
		shrunkShifted.cssTransform,
		"translate3d(10.000%, -20.000%, 0) scale(0.3500)",
		"shrunk & offset overlay matches Live2D anchor(0.5, 0.5) math",
	);

	const clamped = computeStageOverlayFrame({
		scale: 9.9,
		offsetX: -5,
		offsetY: Number.NaN,
	});
	assertEqual(clamped.scale, 3, "overlay scale clamped to 3.0");
	assertEqual(clamped.translateXPct, -50, "overlay translateXPct clamped to -50%");
	assertEqual(clamped.translateYPct, 0, "NaN offsetY falls back to 0");

	const negZero = computeStageOverlayFrame({ scale: 0.05, offsetX: -0, offsetY: -0 });
	assertEqual(negZero.scale, 0.25, "overlay scale clamped to 0.25");
	assertEqual(Object.is(negZero.translateXPct, 0), true, "-0 translateXPct normalized to +0");
	assertEqual(Object.is(negZero.translateYPct, 0), true, "-0 translateYPct normalized to +0");
}

async function testVoiceCueAuditionPlayer(): Promise<void> {
	const origFetch = globalThis.fetch;
	const origAudioCtxDesc = Object.getOwnPropertyDescriptor(globalThis, "AudioContext");
	const origAudioDesc = Object.getOwnPropertyDescriptor(globalThis, "Audio");
	const origRafDesc = Object.getOwnPropertyDescriptor(globalThis, "requestAnimationFrame");
	const origCafDesc = Object.getOwnPropertyDescriptor(globalThis, "cancelAnimationFrame");

	try {
		// 1. Web Audio path: fetch -> decodeAudioData -> AnalyserNode RAF RMS -> onended zeroes RMS
		const rmsLog: number[] = [];
		const stateLog: Array<{ playing: boolean; lineId: string | null }> = [];
		const errorLog: string[] = [];
		interface FakeSourceNode {
			buffer: unknown;
			onended: (() => void) | null;
			started: boolean;
			stopped: boolean;
			disconnected: boolean;
			connect: (dest: unknown) => void;
			disconnect: () => void;
			start: (when?: number) => void;
			stop: () => void;
		}
		const webAudioState: {
			activeSource: FakeSourceNode | null;
			analyserDisconnected: boolean;
			ctxClosed: boolean;
			suspendCalls: number;
			resumeCalls: number;
			decodeCalls: number;
			staySuspended: boolean;
			failDecode: boolean;
		} = {
			activeSource: null,
			analyserDisconnected: false,
			ctxClosed: false,
			suspendCalls: 0,
			resumeCalls: 0,
			decodeCalls: 0,
			staySuspended: false,
			failDecode: false,
		};
		const rafQueue = new Map<number, () => void>();
		let nextRafId = 1;
		const cancelledRafIds: number[] = [];

		Object.defineProperty(globalThis, "requestAnimationFrame", {
			configurable: true,
			writable: true,
			value: (cb: () => void) => {
				const id = nextRafId++;
				rafQueue.set(id, cb);
				return id;
			},
		});
		Object.defineProperty(globalThis, "cancelAnimationFrame", {
			configurable: true,
			writable: true,
			value: (id: number) => {
				cancelledRafIds.push(id);
				rafQueue.delete(id);
			},
		});

		class FakeAudioContext {
			state = webAudioState.staySuspended ? "suspended" : "running";
			destination = {};
			async resume(): Promise<void> {
				webAudioState.resumeCalls += 1;
				if (!webAudioState.staySuspended) {
					this.state = "running";
				}
			}
			async suspend(): Promise<void> {
				webAudioState.suspendCalls += 1;
				if (this.state !== "closed") {
					this.state = "suspended";
				}
			}
			async decodeAudioData(buf: ArrayBuffer): Promise<AudioBuffer> {
				webAudioState.decodeCalls += 1;
				if (webAudioState.failDecode) {
					throw new Error("corrupt wav payload");
				}
				assert(buf.byteLength > 0, "decodeAudioData received non-empty buffer");
				return { duration: 1.0 } as AudioBuffer;
			}
			createBufferSource() {
				const src: FakeSourceNode = {
					buffer: null,
					onended: null,
					started: false,
					stopped: false,
					disconnected: false,
					connect(_dest: unknown) {},
					disconnect() {
						src.disconnected = true;
					},
					start(_when?: number) {
						src.started = true;
					},
					stop() {
						src.stopped = true;
					},
				};
				webAudioState.activeSource = src;
				return src;
			}
			createAnalyser() {
				webAudioState.analyserDisconnected = false;
				return {
					fftSize: 512,
					connect(_dest: unknown) {},
					disconnect() {
						webAudioState.analyserDisconnected = true;
					},
					getFloatTimeDomainData(buf: Float32Array) {
						buf.fill(0.25);
					},
				};
			}
			async close(): Promise<void> {
				webAudioState.ctxClosed = true;
				this.state = "closed";
			}
		}

		Object.defineProperty(globalThis, "AudioContext", {
			configurable: true,
			writable: true,
			value: FakeAudioContext,
		});

		globalThis.fetch = (async (input: string | URL | Request) => {
			const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
			if (url.includes("missing")) {
				return new Response("not found", { status: 404 });
			}
			return new Response(new Uint8Array([82, 73, 70, 70, 1, 2, 3, 4]), { status: 200 });
		}) as typeof fetch;

		const player = new VoiceCueAuditionPlayer({
			onRms: (rms) => rmsLog.push(rms),
			onStateChange: (playing, lineId) => stateLog.push({ playing, lineId }),
			onError: (msg) => errorLog.push(msg),
		});

		const started = await player.play("/api/studio/packs/demo/voice-pack/audio/greet_1", "greet_1");
		assertEqual(started, true, "WebAudio play resolves true");
		assertEqual(player.isPlaying(), true, "player isPlaying true");
		assertEqual(player.getActiveLineId(), "greet_1", "activeLineId matches");
		assertEqual(stateLog.length, 1, "stateLog recorded start");
		assertEqual(stateLog[0].playing, true, "stateLog[0].playing true");
		assertEqual(stateLog[0].lineId, "greet_1", "stateLog[0].lineId greet_1");
		assert(webAudioState.activeSource?.started, "AudioBufferSourceNode started");

		// Pump one RAF tick and verify analyser RMS (~0.25) is emitted.
		const pendingCallbacks = Array.from(rafQueue.entries());
		rafQueue.clear();
		assert(pendingCallbacks.length === 1, "RAF scheduled once");
		pendingCallbacks[0][1]();
		assert(
			rmsLog.some((v) => Math.abs(v - 0.25) < 1e-4),
			`expected RMS ~0.25 from analyser, got ${JSON.stringify(rmsLog)}`,
		);

		// Simulate natural playback end -> cancels RAF, disconnects nodes, zeroes RMS, resets state.
		webAudioState.activeSource?.onended?.();
		assertEqual(player.isPlaying(), false, "isPlaying false after onended");
		assertEqual(player.getActiveLineId(), null, "activeLineId null after onended");
		assertEqual(rmsLog[rmsLog.length - 1], 0, "final RMS strictly zeroed on natural end");
		assertEqual(webAudioState.analyserDisconnected, true, "analyser disconnected on end");
		assert(cancelledRafIds.length >= 1, "pending RAF cancelled on end");
		assertEqual(stateLog[stateLog.length - 1].playing, false, "stateChange emitted playing=false");
		assertEqual(stateLog[stateLog.length - 1].lineId, null, "stateChange emitted lineId=null");

		// 2. HTTP 404 reports onError cleanly without crashing.
		const failed = await player.play("/api/pack/active/voice-pack/audio/missing", "missing");
		assertEqual(failed, false, "HTTP 404 returns false");
		assert(
			errorLog.some((m) => m.includes("404")),
			`expected 404 error message, got ${JSON.stringify(errorLog)}`,
		);

		// 3. Superseding race: second play() aborts first in-flight fetch cleanly with zero spurious error.
		let firstSignalAborted = false;
		let resolveFirstFetch: (() => void) | null = null;
		const errorCountBeforeRace = errorLog.length;
		globalThis.fetch = ((input: string | URL | Request, init?: RequestInit) => {
			const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
			if (url.includes("slow-first")) {
				return new Promise<Response>((resolve, reject) => {
					init?.signal?.addEventListener("abort", () => {
						firstSignalAborted = true;
						const err = new Error("Aborted");
						err.name = "AbortError";
						reject(err);
					});
					resolveFirstFetch = () =>
						resolve(new Response(new Uint8Array([1, 2, 3, 4]), { status: 200 }));
				});
			}
			return Promise.resolve(new Response(new Uint8Array([5, 6, 7, 8]), { status: 200 }));
		}) as typeof fetch;

		const firstPromise = player.play("/audio/slow-first", "line_slow");
		const secondOk = await player.play("/audio/fast-second", "line_fast");
		const firstOk = await firstPromise;
		assertEqual(firstSignalAborted, true, "first fetch aborted when superseded");
		assertEqual(firstOk, false, "superseded play returns false");
		assertEqual(secondOk, true, "second play succeeds");
		assertEqual(player.getActiveLineId(), "line_fast", "active line is line_fast");
		assertEqual(errorLog.length, errorCountBeforeRace, "aborting stale fetch emits no onError");
		if (resolveFirstFetch) {
			(resolveFirstFetch as () => void)();
		}

		// 4. stop() suspends idle AudioContext; decodeAudioData failure invokes onError cleanly.
		const suspendsBeforeStop = webAudioState.suspendCalls;
		player.stop();
		assert(
			webAudioState.suspendCalls > suspendsBeforeStop,
			"stop() suspends idle AudioContext to release audio thread",
		);

		webAudioState.failDecode = true;
		const decodeErrorsBefore = errorLog.length;
		const decodeFailOk = await player.play("/audio/corrupt.wav", "line_corrupt");
		assertEqual(decodeFailOk, false, "decodeAudioData rejection returns false");
		assertEqual(player.isPlaying(), false, "player remains idle on decode failure");
		assertEqual(rmsLog[rmsLog.length - 1], 0, "RMS zeroed on decode failure");
		assert(
			errorLog.length > decodeErrorsBefore &&
				errorLog[errorLog.length - 1].includes("corrupt wav payload"),
			`expected decode error callback, got ${JSON.stringify(errorLog)}`,
		);
		webAudioState.failDecode = false;

		// 5. dispose() releases source, zeroes RMS, closes AudioContext, and blocks future play() calls.
		player.dispose();
		assertEqual(webAudioState.ctxClosed, true, "dispose closes AudioContext");
		assertEqual(player.isPlaying(), false, "dispose stops playback");
		assertEqual(rmsLog[rmsLog.length - 1], 0, "dispose zeroes RMS");
		const afterDispose = await player.play("/audio/fast-second", "line_fast");
		assertEqual(afterDispose, false, "play after dispose returns false");

		// 6. AudioContext remaining suspended after resume() must NEVER start source or schedule RAF;
		//    falls back to HTMLAudioElement, and reports autoplay-blocked error if HTMLAudio is also blocked.
		webAudioState.staySuspended = true;
		webAudioState.activeSource = null;
		const decodeCallsBeforeSuspended = webAudioState.decodeCalls;
		let htmlAudioPaused = false;
		let htmlAudioBlockPlay = false;
		let htmlAudioInstance: {
			src: string;
			onended: (() => void) | null;
			onerror: (() => void) | null;
			play: () => Promise<void>;
			pause: () => void;
		} | null = null;

		class FakeHtmlAudio {
			src: string;
			onended: (() => void) | null = null;
			onerror: (() => void) | null = null;
			constructor(url: string) {
				this.src = url;
				htmlAudioInstance = this;
			}
			async play(): Promise<void> {
				if (htmlAudioBlockPlay) {
					const err = new Error("Not allowed");
					err.name = "NotAllowedError";
					throw err;
				}
			}
			pause(): void {
				htmlAudioPaused = true;
			}
		}
		Object.defineProperty(globalThis, "Audio", {
			configurable: true,
			writable: true,
			value: FakeHtmlAudio,
		});

		const suspendedErrors: string[] = [];
		const suspendedStates: Array<{ playing: boolean; lineId: string | null }> = [];
		const suspendedPlayer = new VoiceCueAuditionPlayer({
			onStateChange: (p, id) => suspendedStates.push({ playing: p, lineId: id }),
			onError: (msg) => suspendedErrors.push(msg),
		});

		const rafIdBeforeSuspended = nextRafId;
		htmlAudioBlockPlay = false;
		const suspendedFallbackOk = await suspendedPlayer.play("/audio/suspended.wav", "line_susp_ok");
		assertEqual(
			suspendedFallbackOk,
			true,
			"suspended AudioContext falls back cleanly to HTMLAudio",
		);
		assertEqual(
			webAudioState.activeSource,
			null,
			"suspended AudioContext never creates/starts source",
		);
		assertEqual(
			webAudioState.decodeCalls,
			decodeCallsBeforeSuspended,
			"suspended skips decodeAudioData",
		);
		assertEqual(nextRafId, rafIdBeforeSuspended, "suspended AudioContext NEVER schedules RAF loop");
		assertEqual(suspendedPlayer.isPlaying(), true, "HTMLAudio fallback is active");
		suspendedPlayer.stop();

		htmlAudioBlockPlay = true;
		const blockedOk = await suspendedPlayer.play("/audio/blocked.wav", "line_blocked");
		assertEqual(blockedOk, false, "autoplay-blocked fallback returns false");
		assertEqual(suspendedPlayer.isPlaying(), false, "blocked playback never locks playing=true");
		assertEqual(nextRafId, rafIdBeforeSuspended, "blocked playback NEVER schedules RAF loop");
		assert(
			suspendedErrors.some((m) => m.includes("浏览器阻止了音频播放")),
			`expected Chinese autoplay-blocked message, got ${JSON.stringify(suspendedErrors)}`,
		);
		suspendedPlayer.dispose();
		webAudioState.staySuspended = false;

		// 7. Fallback <audio> path when AudioContext is completely unavailable.
		Reflect.deleteProperty(globalThis, "AudioContext");
		htmlAudioBlockPlay = false;
		htmlAudioPaused = false;
		htmlAudioInstance = null;

		const fallbackRms: number[] = [];
		const fallbackStates: Array<{ playing: boolean; lineId: string | null }> = [];
		const fallbackPlayer = new VoiceCueAuditionPlayer({
			onRms: (r) => fallbackRms.push(r),
			onStateChange: (p, id) => fallbackStates.push({ playing: p, lineId: id }),
		});
		const fallbackOk = await fallbackPlayer.play("/audio/fallback.wav", "line_fb");
		assertEqual(fallbackOk, true, "HTMLAudio fallback plays cleanly");
		assertEqual(fallbackPlayer.isPlaying(), true, "fallback isPlaying true");
		assert(
			fallbackRms.some((v) => v > 0),
			"fallback emits positive baseline RMS",
		);
		assert(htmlAudioInstance !== null, "FakeHtmlAudio constructed");
		fallbackPlayer.stop();
		assertEqual(htmlAudioPaused, true, "stop pauses fallback HTMLAudioElement");
		assertEqual(fallbackRms[fallbackRms.length - 1], 0, "stop zeroes fallback RMS");
		assertEqual(
			fallbackStates[fallbackStates.length - 1].playing,
			false,
			"stop emits playing=false on fallback",
		);
		fallbackPlayer.dispose();
	} finally {
		globalThis.fetch = origFetch;
		if (origAudioCtxDesc) {
			Object.defineProperty(globalThis, "AudioContext", origAudioCtxDesc);
		} else {
			Reflect.deleteProperty(globalThis, "AudioContext");
		}
		if (origAudioDesc) {
			Object.defineProperty(globalThis, "Audio", origAudioDesc);
		} else {
			Reflect.deleteProperty(globalThis, "Audio");
		}
		if (origRafDesc) {
			Object.defineProperty(globalThis, "requestAnimationFrame", origRafDesc);
		} else {
			Reflect.deleteProperty(globalThis, "requestAnimationFrame");
		}
		if (origCafDesc) {
			Object.defineProperty(globalThis, "cancelAnimationFrame", origCafDesc);
		} else {
			Reflect.deleteProperty(globalThis, "cancelAnimationFrame");
		}
	}
}

async function testApiClientPetAndVoicePackContracts(): Promise<void> {
	const origFetch = globalThis.fetch;
	const calls: Array<{ url: string; method: string; body: BodyInit | null | undefined }> = [];
	try {
		globalThis.fetch = (async (input: string | URL | Request, init?: RequestInit) => {
			const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
			calls.push({ url, method: init?.method ?? "GET", body: init?.body });
			return new Response(JSON.stringify({ ok: true }), {
				status: 200,
				headers: { "Content-Type": "application/json" },
			});
		}) as typeof fetch;

		const pub = new CompanionApiClient("http://127.0.0.1:18080");
		await pub.listPetItems();
		await pub.listPetAnimations();
		await pub.getActiveVoicePack();

		assertEqual(calls[0].url, "http://127.0.0.1:18080/api/pet/items", "public items route");
		assertEqual(
			calls[1].url,
			"http://127.0.0.1:18080/api/pet/animations",
			"public animations route",
		);
		assertEqual(
			calls[2].url,
			"http://127.0.0.1:18080/api/pack/active/voice-pack",
			"public active voice-pack route",
		);
		for (let i = 0; i < 3; i++) {
			assert(
				!calls[i].url.toLowerCase().includes("studio"),
				`CompanionApiClient route must never contain studio: ${calls[i].url}`,
			);
		}

		const studio = new StudioApiClient("http://127.0.0.1:18080");
		const pngFile = new File([new Uint8Array([0x89, 0x50, 0x4e, 0x47])], "santa.png", {
			type: "image/png",
		});
		await studio.createStudioPetItem([pngFile], {
			id: "santa-hat",
			name: "圣诞帽",
			category: "headwear",
			preferredZone: "head",
			equippable: { slot: "head", anchor: { offsetX: 0, offsetY: -0.35, scale: 0.7, rotation: 0 } },
		});
		const itemCall = calls[3];
		assertEqual(itemCall.url, "http://127.0.0.1:18080/api/studio/pet/items", "create item route");
		assertEqual(itemCall.method, "POST", "create item method");
		assert(itemCall.body instanceof FormData, "create item sends FormData");
		assertEqual(itemCall.body.get("id"), "santa-hat", "item FormData id");
		assertEqual(itemCall.body.get("name"), "圣诞帽", "item FormData name");
		assertEqual(itemCall.body.get("category"), "headwear", "item FormData category");
		assertEqual(itemCall.body.get("tags"), null, "item FormData does not send removed tags field");
		assertEqual(itemCall.body.getAll("files").length, 1, "item FormData files");
		assert(
			String(itemCall.body.get("equippable")).includes('"head"'),
			"item FormData serialized equippable",
		);

		await studio.updateStudioPetItem("santa-hat", {
			enabled: true,
			inventoryOrder: 20,
			equippable: {
				slot: "head",
				anchor: { offsetX: 0.05, offsetY: -0.4, scale: 0.75, rotation: 12 },
			},
		});
		assertEqual(
			calls[4].url,
			"http://127.0.0.1:18080/api/studio/pet/items/santa-hat",
			"update item route",
		);
		assertEqual(calls[4].method, "PUT", "update item method");
		const parsedUpdateItem = JSON.parse(String(calls[4].body)) as {
			enabled?: boolean;
			inventoryOrder?: number;
			equippable?: { slot: string; anchor: { offsetY: number; rotation: number } };
		};
		assertEqual(parsedUpdateItem.enabled, true, "update item JSON enabled");
		assertEqual(parsedUpdateItem.inventoryOrder, 20, "update item JSON inventoryOrder");
		assertEqual(
			parsedUpdateItem.equippable?.anchor.offsetY,
			-0.4,
			"update item JSON anchor.offsetY",
		);
		assertEqual(
			parsedUpdateItem.equippable?.anchor.rotation,
			12,
			"update item JSON anchor.rotation",
		);

		await studio.replaceStudioPetItemFrames("santa-hat", [pngFile]);
		assertEqual(
			calls[5].url,
			"http://127.0.0.1:18080/api/studio/pet/items/santa-hat/frames",
			"replace item frames route",
		);
		assertEqual(calls[5].method, "PUT", "replace item frames method");

		await studio.deleteStudioPetItem("santa-hat");
		assertEqual(calls[6].method, "DELETE", "delete item method");

		const frame1 = new File([new Uint8Array([0x89, 0x50, 0x4e, 0x47])], "f1.png", {
			type: "image/png",
		});
		const frame2 = new File([new Uint8Array([0x89, 0x50, 0x4e, 0x47])], "f2.png", {
			type: "image/png",
		});
		await studio.createStudioPetAnimation([frame1, frame2], {
			name: "趴睡",
			kind: "pose_override",
			fps: 8,
			loop: true,
			fadeMs: 220,
		});
		const animCall = calls[7];
		assertEqual(
			animCall.url,
			"http://127.0.0.1:18080/api/studio/pet/animations",
			"create anim route",
		);
		assert(animCall.body instanceof FormData, "create anim sends FormData");
		assertEqual(animCall.body.getAll("files").length, 2, "create anim appends all frame files");
		assertEqual(animCall.body.get("kind"), "pose_override", "create anim kind");
		assertEqual(animCall.body.get("fps"), "8", "create anim fps");
		assertEqual(animCall.body.get("loop"), "true", "create anim loop");
		assertEqual(animCall.body.get("fadeMs"), "220", "create anim fadeMs");

		await studio.updateStudioPetAnimation("sleep-pose", { fps: 10, fadeMs: 180, loop: false });
		assertEqual(
			calls[8].url,
			"http://127.0.0.1:18080/api/studio/pet/animations/sleep-pose",
			"update anim route",
		);
		assertEqual(calls[8].method, "PUT", "update anim method");
		const parsedUpdateAnim = JSON.parse(String(calls[8].body)) as {
			fps?: number;
			fadeMs?: number;
			loop?: boolean;
		};
		assertEqual(parsedUpdateAnim.fps, 10, "update anim JSON fps");
		assertEqual(parsedUpdateAnim.fadeMs, 180, "update anim JSON fadeMs");
		assertEqual(parsedUpdateAnim.loop, false, "update anim JSON loop");

		await studio.replaceStudioPetAnimationFrames("sleep-pose", [frame1]);
		assertEqual(
			calls[9].url,
			"http://127.0.0.1:18080/api/studio/pet/animations/sleep-pose/frames",
			"replace anim frames route",
		);
		assertEqual(calls[9].method, "PUT", "replace anim frames method");

		await studio.deleteStudioPetAnimation("sleep-pose");
		assertEqual(calls[10].method, "DELETE", "delete anim method");

		await studio.getStudioVoicePack("local-pack");
		assertEqual(
			calls[11].url,
			"http://127.0.0.1:18080/api/studio/packs/local-pack/voice-pack",
			"get voice-pack route",
		);

		await studio.updateStudioVoicePack("local-pack", {
			slots: [
				{
					slot: "greeting",
					label: "打招呼",
					lines: [
						{
							id: "g1",
							text: "早安呀",
							bubbleText: "早安呀！",
							speakerSlot: "voice_lively",
						},
					],
				},
			],
		});
		assertEqual(calls[12].method, "PUT", "update voice-pack method");
		const parsedUpdateVp = JSON.parse(String(calls[12].body)) as {
			slots: Array<{
				slot: string;
				lines: Array<{ id: string; text: string; speakerSlot: string }>;
			}>;
		};
		assertEqual(parsedUpdateVp.slots.length, 1, "update voice-pack JSON slots length");
		assertEqual(parsedUpdateVp.slots[0].slot, "greeting", "update voice-pack JSON slot");
		assertEqual(
			parsedUpdateVp.slots[0].lines[0].text,
			"早安呀",
			"update voice-pack JSON line text",
		);
		assertEqual(
			parsedUpdateVp.slots[0].lines[0].speakerSlot,
			"voice_lively",
			"update voice-pack JSON speakerSlot",
		);

		await studio.synthesizeStudioVoicePack("local-pack", {
			slot: "greeting",
			lineId: "g1",
			force: true,
			speakerSlot: "voice_lively",
		});
		assertEqual(
			calls[13].url,
			"http://127.0.0.1:18080/api/studio/packs/local-pack/voice-pack/synthesize",
			"synthesize voice-pack route",
		);
		assertEqual(calls[13].method, "POST", "synthesize voice-pack method");
		const parsedSynth = JSON.parse(String(calls[13].body)) as {
			slot?: string;
			lineId?: string;
			force?: boolean;
			speakerSlot?: string;
		};
		assertEqual(parsedSynth.slot, "greeting", "synthesize JSON slot");
		assertEqual(parsedSynth.lineId, "g1", "synthesize JSON lineId");
		assertEqual(parsedSynth.force, true, "synthesize JSON force");
		assertEqual(parsedSynth.speakerSlot, "voice_lively", "synthesize JSON speakerSlot");

		const wavFile = new File([new Uint8Array([82, 73, 70, 70])], "line.wav", { type: "audio/wav" });
		await studio.uploadStudioVoicePackLineAudio("local-pack", "g1", wavFile);
		assertEqual(
			calls[14].url,
			"http://127.0.0.1:18080/api/studio/packs/local-pack/voice-pack/lines/g1/audio",
			"upload line audio route",
		);
		assert(calls[14].body instanceof FormData, "upload line audio sends FormData");
		assert(calls[14].body.get("file") instanceof File, "upload line audio field file");

		await studio.deleteStudioVoicePackLineAudio("local-pack", "g1");
		assertEqual(
			calls[15].url,
			"http://127.0.0.1:18080/api/studio/packs/local-pack/voice-pack/lines/g1/audio",
			"delete line audio route",
		);
		assertEqual(calls[15].method, "DELETE", "delete line audio method");

		await studio.previewStudioLive2DDisplay("demo-model", {
			scale: 0.35,
			offsetX: 0.12,
			offsetY: -0.08,
		});
		assertEqual(
			calls[16].url,
			"http://127.0.0.1:18080/api/studio/live2d/demo-model/preview",
			"preview live2d display route",
		);
		assertEqual(calls[16].method, "POST", "preview live2d display method");
		const parsedPreview = JSON.parse(String(calls[16].body)) as {
			display: { scale: number; offsetX: number; offsetY: number };
		};
		assertEqual(parsedPreview.display.scale, 0.35, "preview display scale");
		assertEqual(parsedPreview.display.offsetX, 0.12, "preview display offsetX");
		assertEqual(parsedPreview.display.offsetY, -0.08, "preview display offsetY");

		await studio.getStudioMetrics();
		assertEqual(calls[17].url, "http://127.0.0.1:18080/api/studio/metrics", "studio metrics route");
		assertEqual(calls[17].method, "GET", "studio metrics method");

		assert(
			!("previewStudioLive2DDisplay" in pub) && !("getStudioMetrics" in pub),
			"CompanionApiClient remains physically isolated from Studio-only routes",
		);

		// 4xx structured JSON error & 5xx plain-text error parsing into ApiClientError.
		globalThis.fetch = (async (input: string | URL | Request) => {
			const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
			if (url.includes("/demo/")) {
				return new Response(
					JSON.stringify({
						error: { code: "BUILTIN_PACK_READONLY", message: "内置演示包受保护只读" },
					}),
					{ status: 403, headers: { "Content-Type": "application/json" } },
				);
			}
			return new Response("upstream tts timeout", { status: 502 });
		}) as typeof fetch;

		let caught4xx: unknown = null;
		try {
			await studio.updateStudioVoicePack("demo", { slots: [] });
		} catch (err) {
			caught4xx = err;
		}
		assert(caught4xx instanceof ApiClientError, "4xx response throws ApiClientError");
		assertEqual(caught4xx.status, 403, "4xx ApiClientError status");
		assertEqual(caught4xx.code, "BUILTIN_PACK_READONLY", "4xx ApiClientError structured code");
		assertEqual(caught4xx.message, "内置演示包受保护只读", "4xx ApiClientError message");

		let caught5xx: unknown = null;
		try {
			await studio.synthesizeStudioVoicePack("local-pack", { synthesizeAll: true });
		} catch (err) {
			caught5xx = err;
		}
		assert(caught5xx instanceof ApiClientError, "5xx response throws ApiClientError");
		assertEqual(caught5xx.status, 502, "5xx ApiClientError status");
		assertEqual(caught5xx.code, "HTTP_502", "5xx fallback ApiClientError code");
		assertEqual(caught5xx.message, "upstream tts timeout", "5xx plain text message preserved");
	} finally {
		globalThis.fetch = origFetch;
	}
}

function testPosePropAndFeedingTransforms(): void {
	// 1. Pose override scales 1:1 with Live2D head metrics across 0.35x and 1.0x without double scaling.
	const headSmall: Live2DHeadTransform = {
		centerX: 230,
		centerY: 272,
		headWidth: 145,
		headHeight: 175.2,
		angleX: 0,
		angleY: 0,
		angleZ: 0,
		bodyAngleZ: 0,
		breath: 0,
	};
	const headFull: Live2DHeadTransform = {
		centerX: 230,
		centerY: 272,
		headWidth: 414,
		headHeight: 500.5,
		angleX: 0,
		angleY: 0,
		angleZ: 0,
		bodyAngleZ: 0,
		breath: 0,
	};
	const poseSmall = computePoseOverlayTransform(
		{
			offsetX: 0,
			offsetY: 0,
			scale: 0.94,
			rotation: 0,
			motionStyle: "none",
		},
		headSmall,
	);
	const poseFull = computePoseOverlayTransform(
		{
			offsetX: 0,
			offsetY: 0,
			scale: 0.94,
			rotation: 0,
			motionStyle: "none",
		},
		headFull,
	);
	assert(
		Math.abs(poseSmall.size / headSmall.headHeight - poseFull.size / headFull.headHeight) < 0.005,
		`pose overlay maintains constant ratio to Live2D height across scales (${poseSmall.size}/${headSmall.headHeight} vs ${poseFull.size}/${headFull.headHeight})`,
	);
	assert(
		poseSmall.size > 170 && poseSmall.size < 200,
		`0.35x pose size matches ~186px visual height (got ${poseSmall.size})`,
	);
	assertEqual(poseSmall.x, headSmall.centerX, "zero-offset pose aligns horizontally with centerX");
	assertEqual(poseSmall.y, headSmall.centerY, "zero-offset pose aligns vertically with centerY");
	const nanPose = computePoseOverlayTransform(undefined, {
		...headSmall,
		headWidth: Number.NaN,
		headHeight: Number.NaN,
	});
	assertEqual(nanPose.size, 0, "NaN head dimensions clamp pose size cleanly to 0");

	// 2. Floating prop overlay keeps readable size proportional to head and anchors cleanly outside the face.
	const kiteProp = computePropOverlayTransform(
		{
			offsetX: 0.22,
			offsetY: -0.34,
			scale: 0.34,
			rotation: -8,
			motionStyle: "float",
		},
		headSmall,
	);
	assert(
		kiteProp.size >= 55 && kiteProp.size <= 68,
		`0.35x kite prop stays ~60px readable instead of tiny ~18px speck (got ${kiteProp.size})`,
	);
	assert(
		kiteProp.x > headSmall.centerX + headSmall.headWidth * 0.22,
		"kite prop anchors cleanly outside character right shoulder",
	);
	assert(
		kiteProp.y < headSmall.centerY - headSmall.headHeight * 0.34,
		"kite prop floats cleanly above character face/eye line",
	);
	assertEqual(kiteProp.rotationDeg, -8, "prop rotation preserved");

	// 3. Multi-zone drop target computes head, mouth, and body zones scaled proportionally to Live2D head metrics.
	const hostRect = { left: 0, top: 76 };
	const expectedHeadX = hostRect.left + headSmall.centerX;
	const expectedHeadY = hostRect.top + headSmall.centerY - headSmall.headHeight * 0.3;
	const expectedMouthX = hostRect.left + headSmall.centerX;
	const expectedMouthY = hostRect.top + headSmall.centerY + headSmall.headHeight * 0.005;
	const expectedBodyX = hostRect.left + headSmall.centerX;
	const expectedBodyY = hostRect.top + headSmall.centerY + headSmall.headHeight * 0.3;

	const atHead = computePetDropZones({
		clientX: expectedHeadX,
		clientY: expectedHeadY,
		head: headSmall,
		hostRect,
		modelBounds: null,
		viewportWidth: 460,
		viewportHeight: 620,
		preferredZone: "head",
	});
	assertEqual(atHead.head.hit, true, "cursor at crown hits head zone");
	assertEqual(atHead.matchedZone, "head", "matchedZone selects head");
	assertEqual(atHead.hitAny, true, "hitAny is true at head");
	assertEqual(atHead.farFromPreferred, false, "at head is not farFromPreferred");

	const atMouth = computePetDropZones({
		clientX: expectedMouthX,
		clientY: expectedMouthY,
		head: headSmall,
		hostRect,
		modelBounds: null,
		viewportWidth: 460,
		viewportHeight: 620,
		preferredZone: "mouth",
	});
	assertEqual(atMouth.mouth.hit, true, "cursor at mouth hits mouth zone");
	assertEqual(atMouth.matchedZone, "mouth", "matchedZone selects mouth");
	assertEqual(atMouth.farFromPreferred, false, "cursor at mouth is not farFromPreferred");
	assert(
		atMouth.mouth.radius >= 28 && atMouth.mouth.radius <= 48,
		`0.35x mouth radius scales proportionally (got ${atMouth.mouth.radius})`,
	);

	const atBody = computePetDropZones({
		clientX: expectedBodyX,
		clientY: expectedBodyY,
		head: headSmall,
		hostRect,
		modelBounds: null,
		viewportWidth: 460,
		viewportHeight: 620,
		preferredZone: "body",
	});

	// Non-zero head roll shifts head/mouth zones along neck pivot arc while body zone ignores pure head roll.
	const rolledZones = computePetDropZones({
		clientX: expectedHeadX,
		clientY: expectedHeadY,
		head: { ...headSmall, angleZ: 30 },
		hostRect,
		modelBounds: null,
		viewportWidth: 460,
		viewportHeight: 620,
		preferredZone: "head",
	});
	assert(
		rolledZones.head.x > expectedHeadX + 12,
		"head drop zone orbits right with clockwise head roll",
	);
	assert(
		Math.abs(rolledZones.body.x - expectedBodyX) < 1e-6 &&
			Math.abs(rolledZones.body.y - expectedBodyY) < 1e-6,
		"body drop zone stays anchored on torso during pure head roll",
	);
	assertEqual(atBody.body.hit, true, "cursor at torso hits body zone");
	assertEqual(atBody.matchedZone, "body", "matchedZone selects body");

	const farPoint = computePetDropZones({
		clientX: expectedMouthX + atMouth.mouth.radius * 2.2,
		clientY: expectedMouthY,
		head: headSmall,
		hostRect,
		modelBounds: null,
		viewportWidth: 460,
		viewportHeight: 620,
		preferredZone: "mouth",
	});
	assertEqual(farPoint.mouth.hit, false, "far point does not hit mouth");
	assertEqual(farPoint.hitAny, false, "far point misses all zones");
	assertEqual(farPoint.farFromPreferred, true, "far point triggers tease withdrawal radius");
	assert(
		farPoint.normX >= -1 && farPoint.normX <= 1 && farPoint.normY >= -1 && farPoint.normY <= 1,
		"normalized gaze coordinates always clamp to [-1, 1]",
	);

	// Model-bounds fallback & viewport fallback when head metrics are unavailable.
	const boundsFallback = computePetDropZones({
		clientX: 230,
		clientY: 260 + 170 * 0.44,
		head: null,
		hostRect: null,
		modelBounds: { x: 165, y: 260, w: 130, h: 170 },
		viewportWidth: 460,
		viewportHeight: 620,
		preferredZone: "mouth",
	});
	assertEqual(boundsFallback.mouth.hit, true, "modelBounds fallback detects mouth center");
	const vpFallback = computePetDropZones({
		clientX: 230,
		clientY: 620 * 0.48,
		head: null,
		hostRect: null,
		modelBounds: null,
		viewportWidth: 460,
		viewportHeight: 620,
		preferredZone: "mouth",
	});
	assertEqual(vpFallback.mouth.hit, true, "viewport fallback detects mouth point");

	// NaN head.centerX falls back cleanly to modelBounds instead of snapping to host top-left.
	const nanCenterFallback = computePetDropZones({
		clientX: 230,
		clientY: 260 + 170 * 0.44,
		head: { ...headSmall, centerX: Number.NaN },
		hostRect,
		modelBounds: { x: 165, y: 260, w: 130, h: 170 },
		viewportWidth: 460,
		viewportHeight: 620,
		preferredZone: "mouth",
	});
	assertEqual(
		nanCenterFallback.mouth.hit,
		true,
		"NaN head.centerX falls back gracefully to modelBounds mouth target",
	);

	// Capture radii clamp strictly across tiny and giant models.
	const tinyTarget = computePetDropZones({
		clientX: 230,
		clientY: 348,
		head: { ...headSmall, headWidth: 20, headHeight: 20 },
		hostRect,
		modelBounds: null,
	});
	assertEqual(tinyTarget.head.radius, 32, "tiny model clamps head radius to floor 32px");
	assertEqual(tinyTarget.mouth.radius, 28, "tiny model clamps mouth radius to floor 28px");
	assertEqual(tinyTarget.body.radius, 38, "tiny model clamps body radius to floor 38px");
	const giantTarget = computePetDropZones({
		clientX: 230,
		clientY: 348,
		head: { ...headFull, headWidth: 800, headHeight: 900 },
		hostRect,
		modelBounds: null,
	});
	assertEqual(giantTarget.head.radius, 108, "giant model clamps head radius to ceiling 108px");
	assertEqual(giantTarget.mouth.radius, 96, "giant model clamps mouth radius to ceiling 96px");
	assertEqual(giantTarget.body.radius, 130, "giant model clamps body radius to ceiling 130px");

	// 4. Video frame MIME/extension detector distinguishes transparent WebM clips from raster frames.
	assertEqual(isVideoFrameMime("video/webm", "001.webm"), true, "video/webm mime");
	assertEqual(isVideoFrameMime("", "loop.WEBM"), true, ".WEBM filename");
	assertEqual(isVideoFrameMime("image/png", "frame_001.png"), false, "png raster frame");
	assertEqual(isVideoFrameMime(undefined, undefined), false, "empty inputs");
}

async function main(): Promise<void> {
	testNormalizeAnchorAndPlacement();
	testGregorianToLunarCalendarAccuracy();
	testEquippedItemResolutionAndPrimaryImage();
	testComputeHeadwearTransform();
	testComputeFrameIndex();
	testSharedConstantsAndDaysInGregorianMonth();
	testComputeStageOverlayFrame();
	testPosePropAndFeedingTransforms();
	await testVoiceCueAuditionPlayer();
	await testApiClientPetAndVoicePackContracts();
	console.log("PASS: shared/src/petAssets.test.ts (10 test suites passed)");
}

await main();
