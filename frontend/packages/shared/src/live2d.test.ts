import {
	type CompanionCapabilitiesInput,
	findBlockedCompanionFeatureLock,
	resolveCompanionCapabilities,
} from "./companionCapabilities.ts";
import { type DialogueBubbleInput, resolveDialogueBubblePresentation } from "./dialogueBubble.ts";
import {
	DEFAULT_LIVE2D_BREATH_SPEC,
	DEFAULT_LIVE2D_DISPLAY,
	DEFAULT_MODEL_VISIBLE_FRACTION,
	LIVE2D_OFFSET_MAX,
	LIVE2D_OFFSET_MIN,
	LIVE2D_SCALE_MAX,
	LIVE2D_SCALE_MIN,
	LipSyncSmoother,
	Live2DTextureRefRegistry,
	PET_ORBS_GAP_PX,
	PET_REFERENCE_STAGE_HEIGHT,
	PET_REFERENCE_STAGE_WIDTH,
	PET_SIDE_PANEL_GAP_PX,
	PET_STAGE_MAX_HEIGHT,
	PET_STAGE_MAX_WIDTH,
	PET_STAGE_MIN_HEIGHT,
	PET_STAGE_MIN_WIDTH,
	applyCalibratedBreathParameters,
	buildPetInteractiveRects,
	clampFloatingRect,
	computeLive2DLayout,
	computeModelHitRect,
	computeModelVisualRect,
	computePetChromeLayout,
	computePetSidePanelLayout,
	computePetStageLogicalSize,
	extractModelVisibleFraction,
	hasHeadTransformChanged,
	measureUntransformedClientRect,
	normalizeLive2DDisplay,
	padClientRect,
	preloadLive2DRenderer,
	readActiveMotionGroup,
	resetLive2DExpressionManager,
	resolveLipSyncParamIds,
} from "./live2d.ts";
import {
	LIVE2D_MOTION_PRIORITY_FORCE,
	LIVE2D_MOTION_PRIORITY_IDLE,
	type Live2DMotionCoreModelLike,
	type Live2DMotionManagerLike,
	type Live2DMotionPlayableModelLike,
	type Live2DMotionStateLike,
	isHighPriorityMotionActive,
	isIdleMotionGroup,
	playLive2DMotion,
	resetLive2DMotionParameters,
	resolveLive2DMotionPlan,
	stopActiveLive2DMotion,
} from "./live2dMotionControl.ts";
import {
	Live2DMotionLoopController,
	handleControlledMotionFinish,
	playControlledLive2DMotion,
} from "./live2dMotionLoop.ts";
import {
	DEFAULT_COMPANION_FEATURES,
	type EnvReport,
	type ModelView,
	type RuntimeBootstrapStatus,
	selectReadyLocalModel,
} from "./protocol.ts";
import { RUNTIME_IDS } from "./runtimeBootstrap.ts";
import { isVoiceSlotEnvReady } from "./voiceEnv.ts";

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

function testNormalizeLive2DDisplay(): void {
	const def = normalizeLive2DDisplay(undefined);
	assertEqual(def.scale, DEFAULT_LIVE2D_DISPLAY.scale, "default scale");
	assertEqual(def.offsetX, 0, "default offsetX");
	assertEqual(def.offsetY, 0, "default offsetY");

	// Boundary clamping & NaN/Infinity defense.
	const clampedHigh = normalizeLive2DDisplay({ scale: 9.5, offsetX: 3, offsetY: -4 });
	assertEqual(clampedHigh.scale, LIVE2D_SCALE_MAX, "max scale clamped");
	assertEqual(clampedHigh.offsetX, LIVE2D_OFFSET_MAX, "max offsetX clamped");
	assertEqual(clampedHigh.offsetY, LIVE2D_OFFSET_MIN, "min offsetY clamped");

	const clampedLow = normalizeLive2DDisplay({
		scale: 0.01,
		offsetX: Number.NaN,
		offsetY: Number.POSITIVE_INFINITY,
	});
	assertEqual(clampedLow.scale, LIVE2D_SCALE_MIN, "min scale clamped");
	assertEqual(clampedLow.offsetX, 0, "NaN offsetX falls back to 0");
	assertEqual(clampedLow.offsetY, 0, "Infinity offsetY falls back to 0");

	// Explicit 0 values must never be treated as missing (value semantics rule).
	const zeroOffsets = normalizeLive2DDisplay({ scale: 1.2, offsetX: 0, offsetY: 0 });
	assertEqual(zeroOffsets.scale, 1.2, "scale preserved");
	assertEqual(zeroOffsets.offsetX, 0, "explicit 0 offsetX preserved");
	assertEqual(zeroOffsets.offsetY, 0, "explicit 0 offsetY preserved");
}

function testComputeLive2DLayout(): void {
	const centered = computeLive2DLayout({
		stageWidth: 1000,
		stageHeight: 800,
		modelWidth: 2000,
		modelHeight: 2000,
		display: { scale: 1, offsetX: 0, offsetY: 0 },
		fillRatio: 0.9,
	});
	// fitScale = min((800*0.9)/2000, (1000*0.92)/2000) = min(0.36, 0.46) = 0.36
	assert(Math.abs(centered.scale - 0.36) < 1e-6, `expected scale 0.36, got ${centered.scale}`);
	assertEqual(centered.x, 500, "centered x");
	assertEqual(centered.y, 400, "centered y");

	const shifted = computeLive2DLayout({
		stageWidth: 1000,
		stageHeight: 800,
		modelWidth: 2000,
		modelHeight: 2000,
		display: { scale: 1.5, offsetX: 0.2, offsetY: -0.25 },
		fillRatio: 0.9,
	});
	assert(Math.abs(shifted.scale - 0.54) < 1e-6, `expected scaled 0.54, got ${shifted.scale}`);
	assertEqual(shifted.x, 600, "offsetX +0.2 shifts right by 100px");
	assertEqual(shifted.y, 300, "offsetY -0.25 shifts up by 100px");
}

function testResolveLipSyncParamIds(): void {
	// Built-in Muxiaokui declares standard ParamMouthOpenY and matches against .moc3 catalog.
	const muxiaokuiParams = resolveLipSyncParamIds(
		["ParamMouthOpenY"],
		["ParamAngleX", "ParamMouthOpenY", "ParamEyeLOpen"],
	);
	assertEqual(muxiaokuiParams.length, 1, "muxiaokui single param");
	assertEqual(muxiaokuiParams[0], "ParamMouthOpenY", "muxiaokui selects declared ParamMouthOpenY");

	// Custom declared lip-sync parameter (e.g. ParamA) present in .moc3 is honored.
	const customDeclared = resolveLipSyncParamIds(
		["ParamA"],
		["ParamAngleX", "ParamA", "ParamEyeLOpen"],
	);
	assertEqual(customDeclared.length, 1, "custom declared single param");
	assertEqual(customDeclared[0], "ParamA", "custom model selects declared ParamA");

	// When model has no declared LipSync group, falls back by probing standard names against available IDs.
	const probed = resolveLipSyncParamIds([], ["ParamAngleX", "ParamMouthOpenY", "ParamEyeLOpen"]);
	assertEqual(probed.length, 1, "probed single param");
	assertEqual(probed[0], "ParamMouthOpenY", "probed standard ParamMouthOpenY");

	// Stale declared param absent from moc3 falls back to probed real param.
	const recovered = resolveLipSyncParamIds(["ParamMissing"], ["ParamAngleX", "ParamA"]);
	assertEqual(recovered.length, 1, "recovered single param");
	assertEqual(recovered[0], "ParamA", "recovers to real ParamA in moc3");

	// Empty catalog (unable to probe .moc3 parameter list) preserves declared params or falls back to ParamMouthOpenY.
	const noCatalogDeclared = resolveLipSyncParamIds(["ParamA"], []);
	assertEqual(noCatalogDeclared.length, 1, "empty catalog keeps single declared param");
	assertEqual(noCatalogDeclared[0], "ParamA", "empty catalog preserves declared param");

	const noCatalogFallback = resolveLipSyncParamIds([], []);
	assertEqual(noCatalogFallback.length, 1, "empty catalog falls back to single default");
	assertEqual(
		noCatalogFallback[0],
		"ParamMouthOpenY",
		"empty catalog falls back to ParamMouthOpenY",
	);
}

function testIncompleteModelGracefulDegradation(): void {
	// 1. Model has a real .moc3 parameter catalog, but ZERO mouth parameters:
	//    must degrade cleanly to [] rather than fabricating a non-existent ParamMouthOpenY.
	const catalogWithoutMouth = [
		"ParamAngleX",
		"ParamAngleY",
		"ParamAngleZ",
		"ParamEyeLOpen",
		"ParamEyeROpen",
		"ParamBreath",
	];
	const undeclaredMouthless = resolveLipSyncParamIds([], catalogWithoutMouth);
	assertEqual(undeclaredMouthless.length, 0, "mouthless model with empty declared list returns []");

	const undefinedDeclaredMouthless = resolveLipSyncParamIds(undefined, catalogWithoutMouth);
	assertEqual(
		undefinedDeclaredMouthless.length,
		0,
		"mouthless model with undefined declared list returns []",
	);

	const staleDeclaredMouthless = resolveLipSyncParamIds(
		["ParamMouthOpenY", "ParamA", "ParamMissing"],
		catalogWithoutMouth,
	);
	assertEqual(
		staleDeclaredMouthless.length,
		0,
		"mouthless model with stale declared mouth params returns [] instead of fabricating ParamMouthOpenY",
	);

	// 2. Model with mixed stale + valid declared params keeps only real .moc3 mouth params.
	const partialDeclared = resolveLipSyncParamIds(
		["ParamMissing", "ParamMouthOpenY", "ParamMouthOpenY"],
		["ParamAngleX", "ParamMouthOpenY"],
	);
	assertEqual(partialDeclared.length, 1, "deduplicates and filters out missing declared params");
	assertEqual(partialDeclared[0], "ParamMouthOpenY", "keeps valid declared ParamMouthOpenY");
}

function testLipSyncSmootherAsymmetricEnvelope(): void {
	const smoother = new LipSyncSmoother();

	// Below noise floor (< 0.015) stays strictly closed.
	smoother.setTargetRms(0.012);
	for (let i = 0; i < 10; i++) {
		assertEqual(smoother.step(16), 0, "ambient noise stays strictly 0");
	}

	// Strong speech rises quickly (fast attack < 60ms reaches > 0.65).
	smoother.setTargetRms(0.24);
	const afterAttack = smoother.step(50);
	assert(
		afterAttack > 0.65 && afterAttack <= 1,
		`expected fast attack > 0.65 in 50ms, got ${afterAttack}`,
	);

	// Release is strictly slower than attack (gentler closing avoids mouth chatter).
	for (let i = 0; i < 12; i++) {
		smoother.step(16);
	}
	const peak = smoother.getCurrentValue();
	smoother.setTargetRms(0);
	const afterRelease50 = smoother.step(50);
	const attackDropRatio = afterAttack / Math.max(0.001, smoother.mapRmsToOpenness(0.24));
	const releaseDropRatio = (peak - afterRelease50) / Math.max(0.001, peak);
	assert(
		releaseDropRatio < attackDropRatio,
		`release (${releaseDropRatio.toFixed(3)}) must be gentler than attack (${attackDropRatio.toFixed(3)})`,
	);

	// Eventually decays cleanly to exact 0 without sub-threshold tail drift.
	for (let i = 0; i < 60; i++) {
		smoother.step(20);
	}
	assertEqual(smoother.getCurrentValue(), 0, "decays to exact 0 after silence");

	// Reset zeroes immediately (e.g. on Barge-in or model swap).
	smoother.setTargetRms(0.25);
	smoother.step(40);
	assert(smoother.getCurrentValue() > 0.4, "mouth open before reset");
	smoother.reset();
	assertEqual(smoother.getCurrentValue(), 0, "reset zeroes current immediately");
	assertEqual(smoother.getTargetValue(), 0, "reset zeroes target immediately");
}

function testLive2DTextureRefRegistry(): void {
	const reg = new Live2DTextureRefRegistry();
	const urlA = "/api/studio/live2d/muxiaokui/v1/files/muxiaokui.model3.json";
	const urlB = "/api/studio/live2d/local-b/v2/files/b.model3.json";

	assertEqual(reg.canDestroyTextures(""), true, "empty URL can always destroy");
	assertEqual(reg.releaseMounted(""), true, "empty URL release returns true");

	// React StrictMode double-mount overlap: first instance aborts while second is still in flight.
	reg.beginLoad(urlA);
	reg.beginLoad(urlA);
	reg.endLoad(urlA);
	assertEqual(
		reg.canDestroyTextures(urlA),
		false,
		"stale StrictMode mount must not destroy shared textures while sibling load is in flight",
	);

	// Second mount finishes loading and attaches.
	reg.endLoad(urlA);
	reg.acquireMounted(urlA);
	assertEqual(reg.canDestroyTextures(urlA), false, "mounted model protects shared textures");

	// Switching A -> B: A unmounts cleanly while B loads independently.
	reg.beginLoad(urlB);
	assertEqual(reg.releaseMounted(urlA), true, "final unmount of A allows destroying A textures");
	assertEqual(reg.canDestroyTextures(urlB), false, "in-flight B stays protected");
	reg.endLoad(urlB);
	reg.acquireMounted(urlB);

	// Overlapping mounted instances for the same URL: only last release destroys.
	reg.acquireMounted(urlB);
	assertEqual(
		reg.releaseMounted(urlB),
		false,
		"first release keeps textures alive while second instance remains mounted",
	);
	assertEqual(
		reg.releaseMounted(urlB),
		true,
		"final release allows destroying textures with zero leaks",
	);
}

function testComputeModelHitRect(): void {
	const rect = computeModelHitRect({
		stageWidth: 460,
		stageHeight: 620,
		modelWidth: 2000,
		modelHeight: 2000,
		display: { scale: 1, offsetX: 0, offsetY: 0.1 },
		fillRatio: 0.85,
		offsetLeft: 0,
		offsetTop: 120,
	});
	assert(rect !== null, "valid stage and model produces non-null hit rect");
	assert(
		rect.x > 0 && rect.w < 460,
		`hit rect trims transparent horizontal margins: ${JSON.stringify(rect)}`,
	);
	assert(
		rect.y >= 120 && rect.y + rect.h <= 120 + 620,
		"hit rect stays clamped inside stage bounds",
	);

	const invalid = computeModelHitRect({
		stageWidth: 0,
		stageHeight: 620,
		modelWidth: 2000,
		modelHeight: 2000,
		display: undefined,
	});
	assertEqual(invalid, null, "zero-sized stage returns null hit rect");

	// NaN / Infinity inputs must return null rather than leaking NaN coordinates.
	for (const bad of [
		{ stageWidth: Number.NaN, stageHeight: 620, modelWidth: 2000, modelHeight: 2000 },
		{ stageWidth: 460, stageHeight: Number.POSITIVE_INFINITY, modelWidth: 2000, modelHeight: 2000 },
		{
			stageWidth: 460,
			stageHeight: 620,
			modelWidth: 2000,
			modelHeight: 2000,
			offsetLeft: Number.NaN,
		},
		{
			stageWidth: 460,
			stageHeight: 620,
			modelWidth: 2000,
			modelHeight: 2000,
			offsetTop: Number.NEGATIVE_INFINITY,
		},
	]) {
		assertEqual(
			computeModelHitRect({ ...bad, display: undefined }),
			null,
			`non-finite input returns null: ${JSON.stringify(bad)}`,
		);
	}
}

function testPetInteractiveGeometry(): void {
	// Floating context menu clamps tall menus strictly inside viewport bounds so bottom actions stay reachable.
	const lowRight = clampFloatingRect({
		x: 400,
		y: 520,
		width: 192,
		height: 393,
		viewportWidth: 460,
		viewportHeight: 620,
	});
	assertEqual(lowRight.x, 258, "clamped X stays inside right padding");
	assertEqual(lowRight.y, 217, "clamped Y keeps 393px menu fully above bottom edge");

	const padded = padClientRect({ left: 2, top: 3, width: 100, height: 40 }, 6);
	assert(
		padded !== null && padded.x === 0 && padded.y === 0 && padded.w === 112 && padded.h === 52,
		"padClientRect floors non-negative bounds",
	);
	assertEqual(
		padClientRect({ left: Number.NaN, top: 0, width: 10, height: 10 }),
		null,
		"padClientRect rejects NaN",
	);

	// Full viewport capture overrides individual rects when modal/menu is open.
	const modalRects = buildPetInteractiveRects({
		viewportWidth: 460,
		viewportHeight: 620,
		captureFullViewport: true,
		live2dPhase: "ready",
		modelRect: { x: 100, y: 120, w: 240, h: 480 },
	});
	assertEqual(modalRects.length, 1, "modal returns single full-viewport rect");
	assertEqual(modalRects[0]?.w, 460, "modal width covers viewport");

	// Booting phase with visible bubble still retains a lower-center character body protection rect.
	const bootingRects = buildPetInteractiveRects({
		viewportWidth: 460,
		viewportHeight: 620,
		captureFullViewport: false,
		live2dPhase: "loading",
		modelRect: null,
		bubbleRect: { x: 80, y: 12, w: 300, h: 64 },
	});
	assert(bootingRects.length >= 2, "booting phase keeps both body protection and speech bubble");

	// Ready phase bridges horizontal gap between character shoulder and hover rail + vertical gap to bubble.
	const readyRects = buildPetInteractiveRects({
		viewportWidth: 460,
		viewportHeight: 620,
		captureFullViewport: false,
		live2dPhase: "ready",
		modelRect: { x: 110, y: 120, w: 220, h: 480 },
		bubbleRect: { x: 72, y: 16, w: 316, h: 60 },
		controlsRailRect: { x: 404, y: 112, w: 48, h: 210 },
	});
	const railBridge = readyRects[readyRects.length - 1];
	assert(
		railBridge !== undefined && railBridge.x <= 322 && railBridge.x + railBridge.w >= 452,
		`shoulder bridge connects model right (330) to hover rail (404..452): ${JSON.stringify(railBridge)}`,
	);
	const hasVerticalBubbleBridge = readyRects.some((r) => r.y <= 76 && r.y + r.h >= 120);
	assert(
		hasVerticalBubbleBridge,
		"vertical bridge connects bubble bottom (76) to model head (120)",
	);

	// Left-side hover rail (when model sits near right edge) bridges across the left gap cleanly.
	const leftRailRects = buildPetInteractiveRects({
		viewportWidth: 460,
		viewportHeight: 620,
		captureFullViewport: false,
		live2dPhase: "ready",
		modelRect: { x: 260, y: 210, w: 140, h: 190 },
		controlsRailRect: { x: 218, y: 220, w: 32, h: 170 },
	});
	const leftBridge = leftRailRects[leftRailRects.length - 1];
	assert(
		leftBridge !== undefined && leftBridge.x <= 218 && leftBridge.x + leftBridge.w >= 268,
		`left shoulder bridge connects left rail (218..250) to model left (260): ${JSON.stringify(leftBridge)}`,
	);

	// Top status banner stacked closely above speech bubble receives a vertical bridge so cursor doesn't drop through.
	const bannerBubbleRects = buildPetInteractiveRects({
		viewportWidth: 460,
		viewportHeight: 620,
		captureFullViewport: false,
		live2dPhase: "ready",
		modelRect: { x: 165, y: 260, w: 130, h: 170 },
		topBannerRect: { x: 140, y: 170, w: 180, h: 28 },
		bubbleRect: { x: 120, y: 206, w: 220, h: 40 },
	});
	const hasBannerBridge = bannerBubbleRects.some((r) => r.y <= 198 && r.y + r.h >= 206);
	assert(hasBannerBridge, "vertical bridge connects top banner bottom (198) to bubble top (206)");
}

function testComputePetChromeLayout(): void {
	// 1. Shrunk pet (0.35x) centered in viewport hugs model visual silhouette with invariant 12px rail gap.
	const shrunk = computePetChromeLayout({
		viewportWidth: 460,
		viewportHeight: 620,
		modelRect: { x: 165, y: 260, w: 130, h: 170 },
		displayScale: 0.35,
		railPanelOpen: false,
		railButtonCount: 6,
	});
	assertEqual(shrunk.compact, true, "0.35x triggers compact chrome");
	assertEqual(shrunk.orbSizePx, 28, "0.35x uses smooth minimum 28px orbs");
	assertEqual(shrunk.orbGapPx, 4, "0.35x uses smooth minimum 4px orb gap");
	assertEqual(shrunk.controlsSide, "right", "centered pet places rail on right");
	assertEqual(
		shrunk.controlsLeftPx,
		165 + 130 + PET_ORBS_GAP_PX,
		"shrunk rail sits at exact invariant 12px outside true visual right edge",
	);
	assertEqual(
		shrunk.bubbleAnchorMode,
		"above_head",
		"shrunk pet anchors bubble cleanly above head",
	);
	// railHeight = 28*6 + 4*5 = 188; controlsTop = round(260 + (170-188)*0.5) = 251; controlsBottom = 439.
	// bubbleMaxWidth = 242 -> bubbleRight = 230 + 121 = 351 > controlsLeft (307) -> overlaps rail horizontally:
	// headClearance = min(260 - 12, 251 - 8) = 243 -> bubbleBottom = 620 - 243 = 377.
	assertEqual(
		shrunk.bubbleBottomPx,
		377,
		"bubble bottom clears both model head and overlapping rail top without excessive lift",
	);
	assertEqual(
		shrunk.bottomAnchorTopPx,
		447,
		"bottom composer clears both shrunk pet feet and lowest action orb (439+8)",
	);
	assertEqual(shrunk.bubbleMaxWidthPx, 242, "0.35x uses proportional 242px max width");
	assertEqual(
		shrunk.stageVisualBounds.leftEdgeX,
		165,
		"stageVisualBounds.leftEdgeX tracks true visual left edge without phantom bubble padding",
	);
	assertEqual(
		shrunk.stageVisualBounds.rightEdgeX,
		165 + 130 + PET_ORBS_GAP_PX + 28,
		"stageVisualBounds.rightEdgeX covers right orb rail",
	);
	assertEqual(
		shrunk.stageVisualBounds.centerY,
		260 + 85,
		"stageVisualBounds.centerY tracks character visual vertical midline",
	);

	// 2. Smooth continuous interpolation at mid-scale (0.675x) has no abrupt jumps.
	const mid = computePetChromeLayout({
		viewportWidth: 460,
		viewportHeight: 620,
		modelRect: { x: 110, y: 170, w: 240, h: 320 },
		displayScale: 0.675,
		railPanelOpen: false,
		railButtonCount: 6,
	});
	assertEqual(mid.orbSizePx, 31, "0.675x smoothly interpolates orb size to 31px");
	assertEqual(mid.orbGapPx, 5, "0.675x smoothly interpolates orb gap to 5px");
	assertEqual(
		mid.controlsLeftPx - (110 + 240),
		PET_ORBS_GAP_PX,
		"mid-scale rail keeps exact 12px gap outside visual right edge",
	);

	// 3. 1.0x large model inside dynamically sized stage keeps exact 12px gap and continuous orb sizing.
	const normal = computePetChromeLayout({
		viewportWidth: 472,
		viewportHeight: 620,
		modelRect: { x: 56, y: 120, w: 360, h: 475 },
		displayScale: 1,
		railPanelOpen: false,
		railButtonCount: 6,
	});
	assertEqual(normal.compact, false, "1.0x uses normal chrome");
	assertEqual(normal.orbSizePx, 34, "1.0x uses smooth max 34px orbs");
	assertEqual(normal.orbGapPx, 6, "1.0x uses smooth max 6px orb gap");
	assertEqual(
		normal.controlsLeftPx - (56 + 360),
		PET_ORBS_GAP_PX,
		"1.0x rail keeps exact 12px gap with zero negative overlap",
	);
	// headClearance = 120 - 16 = 104: compact pill (minAboveHeadPx=68) stays snug above head,
	// whereas multi-line card bubble (minAboveHeadPx=148) cleanly switches to top anchor so it never clips off-top!
	assertEqual(
		normal.bubbleAnchorMode,
		"above_head",
		"1.0x compact pill with 104px headroom stays snug above head",
	);
	const normalCard = computePetChromeLayout({
		viewportWidth: 472,
		viewportHeight: 620,
		modelRect: { x: 56, y: 120, w: 360, h: 475 },
		displayScale: 1,
		minAboveHeadPx: 148,
		railPanelOpen: false,
		railButtonCount: 6,
	});
	assertEqual(
		normalCard.bubbleAnchorMode,
		"top",
		"1.0x multi-line card bubble with 104px headroom switches to top anchor so upper card never clips",
	);
	assertEqual(
		normal.bottomAnchorTopPx,
		null,
		"full-height model keeps bottom bar pinned to window bottom",
	);

	// 4. Model near right edge flips rail to the left side AND stageVisualBounds.leftEdgeX includes the left rail!
	const rightEdge = computePetChromeLayout({
		viewportWidth: 460,
		viewportHeight: 620,
		modelRect: { x: 330, y: 240, w: 115, h: 160 },
		displayScale: 0.4,
		railPanelOpen: false,
		railButtonCount: 6,
	});
	assertEqual(rightEdge.controlsSide, "left", "near right edge flips rail to left side");
	assertEqual(
		rightEdge.controlsLeftPx,
		330 - PET_ORBS_GAP_PX - rightEdge.orbSizePx,
		"left rail sits exact 12px outside true visual left edge",
	);
	assertEqual(
		rightEdge.stageVisualBounds.leftEdgeX,
		rightEdge.controlsLeftPx,
		"stageVisualBounds.leftEdgeX covers left-flipped orb rail so side panels never overlap it",
	);
	assertEqual(
		rightEdge.stageVisualBounds.rightEdgeX,
		330 + 115,
		"stageVisualBounds.rightEdgeX stays tight to model right edge when rail is on left",
	);

	// 5. Opening ModelHubRail keeps controls anchored beside pet instead of teleporting away.
	const withDrawer = computePetChromeLayout({
		viewportWidth: 820,
		viewportHeight: 620,
		modelRect: { x: 165, y: 260, w: 130, h: 170 },
		displayScale: 0.35,
		railPanelOpen: true,
		railButtonCount: 5,
	});
	assertEqual(withDrawer.controlsSide, "right", "railPanelOpen stays on same side beside pet");
	assertEqual(
		withDrawer.controlsLeftPx,
		165 + 130 + PET_ORBS_GAP_PX,
		"railPanelOpen does not teleport rail away from pet",
	);

	// 6. Missing/non-finite inputs produce safe finite coordinates.
	const fallback = computePetChromeLayout({
		viewportWidth: Number.NaN,
		viewportHeight: Number.NaN,
		modelRect: null,
		displayScale: Number.NaN,
		railPanelOpen: false,
	});
	assert(Number.isFinite(fallback.controlsLeftPx), "fallback controlsLeftPx is finite");
	assert(Number.isFinite(fallback.controlsTopPx), "fallback controlsTopPx is finite");
	assertEqual(
		fallback.bubbleAnchorMode,
		"top",
		"missing modelRect defaults bubbleAnchorMode to top",
	);
	assertEqual(fallback.bottomAnchorTopPx, null, "missing modelRect keeps bottomAnchorTopPx null");

	// 7. Active headwear adds extra top headroom so speech bubble & feeding tray never clip hats/bunny ears.
	const withHat = computePetChromeLayout({
		viewportWidth: 460,
		viewportHeight: 620,
		modelRect: { x: 165, y: 260, w: 130, h: 170 },
		displayScale: 0.35,
		headwearTopExtraPx: 42,
		railPanelOpen: false,
		railButtonCount: 6,
	});
	assertEqual(withHat.bubbleAnchorMode, "above_head", "withHat stays above_head");
	assert(
		withHat.bubbleBottomPx > shrunk.bubbleBottomPx,
		`headwear lifts bubble higher (withHat=${withHat.bubbleBottomPx}, base=${shrunk.bubbleBottomPx})`,
	);
	assertEqual(
		withHat.bubbleBottomPx,
		620 - (260 - 12 - 42),
		"headwear extra clearance lifts bubble above hat crown",
	);

	// Non-positive or NaN headwearTopExtraPx is safely ignored.
	const withInvalidHat = computePetChromeLayout({
		viewportWidth: 460,
		viewportHeight: 620,
		modelRect: { x: 165, y: 260, w: 130, h: 170 },
		displayScale: 0.35,
		headwearTopExtraPx: Number.NaN,
		railPanelOpen: false,
		railButtonCount: 6,
	});
	assertEqual(
		withInvalidHat.bubbleBottomPx,
		shrunk.bubbleBottomPx,
		"NaN headwearTopExtraPx does not shift bubble",
	);

	// 8. Higher minAboveHeadPx (e.g. inventory open) falls back cleanly to top anchor when headroom is tight.
	const tightHeadroom = computePetChromeLayout({
		viewportWidth: 460,
		viewportHeight: 620,
		modelRect: { x: 140, y: 200, w: 180, h: 240 },
		displayScale: 0.6,
		headwearTopExtraPx: 36,
		minAboveHeadPx: 168,
		railPanelOpen: false,
		railButtonCount: 6,
	});
	assertEqual(
		tightHeadroom.bubbleAnchorMode,
		"top",
		"tight headroom with tray + headwear switches cleanly to top anchor",
	);

	// 8b. 7-button hover rail (with first-level minigame orb) fits cleanly across 0.35x~1.50x scales without clipping or overlapping top tray.
	const compactSevenRail = computePetChromeLayout({
		viewportWidth: 460,
		viewportHeight: 620,
		modelRect: { x: 165, y: 260, w: 130, h: 170 },
		displayScale: 0.35,
		minAboveHeadPx: 168,
		railPanelOpen: false,
		railButtonCount: 7,
	});
	const compactSevenRailH = 7 * compactSevenRail.orbSizePx + 6 * compactSevenRail.orbGapPx;
	const compactTrayBottomY = 620 - compactSevenRail.bubbleBottomPx;
	assert(compactSevenRail.compact, "0.35x with 7 rail orbs stays compact");
	assertEqual(
		compactSevenRail.bubbleAnchorMode,
		"above_head",
		"0.35x with 7 rail orbs keeps overhead tray anchored above head",
	);
	assert(
		compactSevenRail.controlsTopPx >= 12 &&
			compactSevenRail.controlsTopPx + compactSevenRailH <= 620 - 12,
		`7-orb compact rail stays within viewport bounds (top=${compactSevenRail.controlsTopPx}, h=${compactSevenRailH})`,
	);
	assert(
		compactSevenRail.controlsLeftPx >= 0 &&
			compactSevenRail.controlsLeftPx + compactSevenRail.orbSizePx <= 460,
		`7-orb compact rail stays within horizontal viewport bounds (left=${compactSevenRail.controlsLeftPx})`,
	);
	assert(
		compactSevenRail.controlsLeftPx >= 165 + 130,
		"7-orb compact rail clears character visual right edge without overlapping body",
	);
	assert(
		compactTrayBottomY <= compactSevenRail.controlsTopPx,
		`overhead tray bottom (${compactTrayBottomY}) does not overlap 7-orb rail top (${compactSevenRail.controlsTopPx})`,
	);

	// 8c. 1.50x enlarged scale with 7 rail orbs expands logical stage cleanly and keeps 7 orbs inside bounds.
	const enlargedSevenStage = computePetStageLogicalSize({
		modelWidth: 1536,
		modelHeight: 2048,
		display: { scale: 1.5, offsetX: 0, offsetY: 0 },
		visibleFraction: { left: 0.1, right: 0.9, top: 0.05, bottom: 0.98 },
		fillRatio: 0.92,
		referenceStageWidth: 460,
		referenceStageHeight: 544,
		headroomPx: 76,
		railButtonCount: 7,
	});
	const enlargedSevenRail = computePetChromeLayout({
		viewportWidth: enlargedSevenStage.width,
		viewportHeight: enlargedSevenStage.height,
		modelRect: {
			x: Math.round(enlargedSevenStage.width * 0.2),
			y: 120,
			w: Math.round(enlargedSevenStage.width * 0.6),
			h: enlargedSevenStage.height - 140,
		},
		displayScale: 1.5,
		minAboveHeadPx: 168,
		railPanelOpen: false,
		railButtonCount: 7,
	});
	const enlargedSevenRailH = 7 * enlargedSevenRail.orbSizePx + 6 * enlargedSevenRail.orbGapPx;
	assert(
		enlargedSevenRail.controlsTopPx >= 12 &&
			enlargedSevenRail.controlsTopPx + enlargedSevenRailH <= enlargedSevenStage.height - 12,
		`1.50x 7-orb rail fits within enlarged stage height (top=${enlargedSevenRail.controlsTopPx}, h=${enlargedSevenRailH}, stageH=${enlargedSevenStage.height})`,
	);
	assert(
		enlargedSevenRail.controlsLeftPx >= 0 &&
			enlargedSevenRail.controlsLeftPx + enlargedSevenRail.orbSizePx <= enlargedSevenStage.width,
		`1.50x 7-orb rail fits within enlarged stage width (left=${enlargedSevenRail.controlsLeftPx}, stageW=${enlargedSevenStage.width})`,
	);
}

function testExtractModelVisibleFraction(): void {
	// 1. High-fill model (like muxiaokui) with hidden & zero-index drawables skipped.
	const frac = extractModelVisibleFraction({
		width: 1536,
		height: 2048,
		coreModel: {
			getDrawableCount: () => 4,
			getDrawableOpacity: (i) => (i === 1 ? 0 : 1),
			getDrawableDynamicFlagIsVisible: (i) => i !== 2,
			getDrawableVertexIndexCount: (i) => (i === 3 ? 0 : 6),
		},
		getDrawableVertices: (i) => {
			if (i === 0) {
				// Visible character body spanning [30..1506] x [60..2008]
				return new Float32Array([30, 60, 1506, 60, 1506, 2008, 30, 2008]);
			}
			// Hidden / invisible / zero-index drawables far outside should all be ignored.
			return new Float32Array([0, 0, 1536, 2048]);
		},
	});
	assert(Math.abs(frac.left - 30 / 1536) < 1e-5, `left extracted accurately: ${frac.left}`);
	assert(Math.abs(frac.top - 60 / 2048) < 1e-5, `top extracted accurately: ${frac.top}`);
	assert(Math.abs(frac.right - 1506 / 1536) < 1e-5, `right extracted accurately: ${frac.right}`);
	assert(Math.abs(frac.bottom - 2008 / 2048) < 1e-5, `bottom extracted accurately: ${frac.bottom}`);

	// 2. Non-identity localTransform (e.g., scale 0.5 + translation) maps original vertices into model width/height.
	const transformed = extractModelVisibleFraction({
		width: 1000,
		height: 1000,
		localTransform: { a: 0.5, b: 0, c: 0, d: 0.5, tx: 100, ty: 50 },
		coreModel: { getDrawableCount: () => 1 },
		getDrawableVertices: () => new Float32Array([400, 200, 1200, 1800]),
	});
	// x: 0.5*400+100=300..0.5*1200+100=700 -> [0.3, 0.7]
	// y: 0.5*200+50=150..0.5*1800+50=950 -> [0.15, 0.95]
	assert(Math.abs(transformed.left - 0.3) < 1e-5, `transformed left=0.3, got ${transformed.left}`);
	assert(
		Math.abs(transformed.right - 0.7) < 1e-5,
		`transformed right=0.7, got ${transformed.right}`,
	);
	assert(Math.abs(transformed.top - 0.15) < 1e-5, `transformed top=0.15, got ${transformed.top}`);
	assert(
		Math.abs(transformed.bottom - 0.95) < 1e-5,
		`transformed bottom=0.95, got ${transformed.bottom}`,
	);

	// 3. Degenerate / invisible / missing API models fall back cleanly to DEFAULT_MODEL_VISIBLE_FRACTION.
	const degenerate = extractModelVisibleFraction({
		width: 1000,
		height: 1000,
		coreModel: { getDrawableCount: () => 1 },
		getDrawableVertices: () => new Float32Array([500, 500, 510, 510]),
	});
	assertEqual(
		degenerate.left,
		DEFAULT_MODEL_VISIBLE_FRACTION.left,
		"degenerate tiny mesh falls back to default left",
	);
	assertEqual(
		extractModelVisibleFraction(null).right,
		DEFAULT_MODEL_VISIBLE_FRACTION.right,
		"null model falls back to default right",
	);

	// 4. Missing scaled width falls back to originalWidth without misapplying localTransform scaling.
	const unscaledFallback = extractModelVisibleFraction({
		originalWidth: 2000,
		originalHeight: 2000,
		localTransform: { a: 0.5, b: 0, c: 0, d: 0.5, tx: 100, ty: 100 },
		coreModel: { getDrawableCount: () => 1 },
		getDrawableVertices: () => new Float32Array([400, 200, 1600, 1800]),
	});
	assert(
		Math.abs(unscaledFallback.left - 0.2) < 1e-5 && Math.abs(unscaledFallback.right - 0.8) < 1e-5,
		`originalWidth fallback skips localTransform: ${JSON.stringify(unscaledFallback)}`,
	);

	// 5. Fault-tolerance: throwing drawable, NaN vertices, and out-of-canvas overflow vertices clamp cleanly.
	const resilient = extractModelVisibleFraction({
		width: 1000,
		height: 1000,
		coreModel: { getDrawableCount: () => 3 },
		getDrawableVertices: (i) => {
			if (i === 0) throw new Error("corrupt mesh");
			if (i === 1) return new Float32Array([Number.NaN, 100, 500, Number.POSITIVE_INFINITY]);
			return new Float32Array([-50, 100, 1120, 900]);
		},
	});
	assertEqual(resilient.left, 0, "negative overflow clamps to 0");
	assertEqual(resilient.right, 1, "positive overflow clamps to 1");
	assert(Math.abs(resilient.top - 0.1) < 1e-5, "resilient top preserved");
	assert(Math.abs(resilient.bottom - 0.9) < 1e-5, "resilient bottom preserved");
}

function testReferenceStageAndDynamicSize(): void {
	// 1. Reference stage decouples fitScale from growing window dimensions (prevents positive-feedback zoom loop).
	const baseLayout = computeLive2DLayout({
		stageWidth: PET_REFERENCE_STAGE_WIDTH,
		stageHeight: PET_REFERENCE_STAGE_HEIGHT,
		modelWidth: 1536,
		modelHeight: 2048,
		display: { scale: 1.25, offsetX: 0.1, offsetY: -0.05 },
		fillRatio: 0.92,
		referenceStageWidth: PET_REFERENCE_STAGE_WIDTH,
		referenceStageHeight: PET_REFERENCE_STAGE_HEIGHT,
	});
	const grownLayout = computeLive2DLayout({
		stageWidth: 580,
		stageHeight: 720,
		modelWidth: 1536,
		modelHeight: 2048,
		display: { scale: 1.25, offsetX: 0.1, offsetY: -0.05 },
		fillRatio: 0.92,
		referenceStageWidth: PET_REFERENCE_STAGE_WIDTH,
		referenceStageHeight: PET_REFERENCE_STAGE_HEIGHT,
	});
	assert(
		Math.abs(grownLayout.scale - baseLayout.scale) < 1e-9,
		"growing stage window does not amplify fitScale when referenceStageSize is locked",
	);
	assert(
		Math.abs(grownLayout.x - 580 * 0.5 - (baseLayout.x - PET_REFERENCE_STAGE_WIDTH * 0.5)) < 1e-6,
		"offsetX pixel displacement stays constant when stage grows",
	);

	// 2. Visual rect vs hit rect using visibleFraction: visual rect covers full silhouette, hit rect insets slightly.
	const muxiaokuiFrac = { left: 0.02, top: 0.03, right: 0.98, bottom: 0.98 };
	const vis = computeModelVisualRect({
		stageWidth: 460,
		stageHeight: 544,
		modelWidth: 1536,
		modelHeight: 2048,
		display: { scale: 0.35, offsetX: 0, offsetY: 0 },
		fillRatio: 0.92,
		offsetLeft: 0,
		offsetTop: 76,
		referenceStageWidth: PET_REFERENCE_STAGE_WIDTH,
		referenceStageHeight: PET_REFERENCE_STAGE_HEIGHT,
		visibleFraction: muxiaokuiFrac,
	});
	const hit = computeModelHitRect({
		stageWidth: 460,
		stageHeight: 544,
		modelWidth: 1536,
		modelHeight: 2048,
		display: { scale: 0.35, offsetX: 0, offsetY: 0 },
		fillRatio: 0.92,
		offsetLeft: 0,
		offsetTop: 76,
		referenceStageWidth: PET_REFERENCE_STAGE_WIDTH,
		referenceStageHeight: PET_REFERENCE_STAGE_HEIGHT,
		visibleFraction: muxiaokuiFrac,
	});
	assert(vis !== null && hit !== null, "both visual and hit rects exist");
	assert(vis.w > 120 && vis.w < 135, `0.35x muxiaokui visual width ~126px, got ${vis.w}`);
	assert(hit.x >= vis.x && hit.w <= vis.w, "hit rect sits cleanly inside visual rect");

	// 3. computePetStageLogicalSize keeps 460x620 for scale <= 0.95 and grows smoothly for 1.0..1.5 without clipping.
	for (const s of [0.25, 0.35, 0.5, 0.75, 0.95]) {
		const sz = computePetStageLogicalSize({
			modelWidth: 1536,
			modelHeight: 2048,
			display: { scale: s, offsetX: 0, offsetY: 0 },
			visibleFraction: muxiaokuiFrac,
		});
		assertEqual(sz.width, PET_STAGE_MIN_WIDTH, `scale ${s} keeps default 460px width`);
		assertEqual(sz.height, PET_STAGE_MIN_HEIGHT, `scale ${s} keeps default 620px height`);
	}

	const sz125 = computePetStageLogicalSize({
		modelWidth: 1536,
		modelHeight: 2048,
		display: { scale: 1.25, offsetX: 0, offsetY: 0 },
		visibleFraction: muxiaokuiFrac,
	});
	assert(
		sz125.width > PET_STAGE_MIN_WIDTH && sz125.height > PET_STAGE_MIN_HEIGHT,
		`scale 1.25x expands stage dynamically: ${JSON.stringify(sz125)}`,
	);
	// Verify that inside sz125, visual rect + 12px gap + 34px orb rail fits with ZERO overlap and ZERO clipping!
	const vis125 = computeModelVisualRect({
		stageWidth: sz125.width,
		stageHeight: sz125.height - 76,
		modelWidth: 1536,
		modelHeight: 2048,
		display: { scale: 1.25, offsetX: 0, offsetY: 0 },
		fillRatio: 0.92,
		offsetLeft: 0,
		offsetTop: 76,
		referenceStageWidth: PET_REFERENCE_STAGE_WIDTH,
		referenceStageHeight: PET_REFERENCE_STAGE_HEIGHT,
		visibleFraction: muxiaokuiFrac,
	});
	assert(vis125 !== null, "1.25x visual rect valid");
	const chrome125 = computePetChromeLayout({
		viewportWidth: sz125.width,
		viewportHeight: sz125.height,
		modelRect: vis125,
		displayScale: 1.25,
		railPanelOpen: false,
	});
	assert(
		chrome125.controlsLeftPx >= Math.round(vis125.x + vis125.w) + PET_ORBS_GAP_PX - 1,
		`1.25x orb rail (${chrome125.controlsLeftPx}) stays >= 12px outside visual right (${vis125.x + vis125.w})`,
	);
	assert(
		chrome125.controlsLeftPx + chrome125.orbSizePx <= sz125.width - 8,
		"1.25x orb rail stays completely inside expanded stage width",
	);

	// Extreme scale caps safely at PET_STAGE_MAX_WIDTH x PET_STAGE_MAX_HEIGHT.
	const szExtreme = computePetStageLogicalSize({
		modelWidth: 1536,
		modelHeight: 2048,
		display: { scale: 2.5, offsetX: 0, offsetY: 0 },
		visibleFraction: muxiaokuiFrac,
	});
	assertEqual(szExtreme.width, PET_STAGE_MAX_WIDTH, "extreme scale caps width at 760");
	assertEqual(szExtreme.height, PET_STAGE_MAX_HEIGHT, "extreme scale caps height at 880");

	// Padded 3rd-party 2048x2048 model (only 56% filled horizontally) stays 460x620 even at 1.0x!
	const paddedSz = computePetStageLogicalSize({
		modelWidth: 2048,
		modelHeight: 2048,
		display: { scale: 1.0, offsetX: 0, offsetY: 0 },
		visibleFraction: { left: 0.22, top: 0.08, right: 0.78, bottom: 0.95 },
	});
	assertEqual(paddedSz.width, PET_STAGE_MIN_WIDTH, "padded 3rd-party model stays 460px at 1.0x");

	// Tiny-scale hit rect stays symmetrically centered around the visual silhouette when hitting 48x64 floor.
	const tinyVis = computeModelVisualRect({
		stageWidth: 460,
		stageHeight: 544,
		modelWidth: 2048,
		modelHeight: 2048,
		display: { scale: 0.25, offsetX: 0, offsetY: 0 },
		fillRatio: 0.92,
		offsetLeft: 0,
		offsetTop: 76,
		referenceStageWidth: PET_REFERENCE_STAGE_WIDTH,
		referenceStageHeight: PET_REFERENCE_STAGE_HEIGHT,
		visibleFraction: { left: 0.4, top: 0.4, right: 0.6, bottom: 0.6 },
	});
	const tinyHit = computeModelHitRect({
		stageWidth: 460,
		stageHeight: 544,
		modelWidth: 2048,
		modelHeight: 2048,
		display: { scale: 0.25, offsetX: 0, offsetY: 0 },
		fillRatio: 0.92,
		offsetLeft: 0,
		offsetTop: 76,
		referenceStageWidth: PET_REFERENCE_STAGE_WIDTH,
		referenceStageHeight: PET_REFERENCE_STAGE_HEIGHT,
		visibleFraction: { left: 0.4, top: 0.4, right: 0.6, bottom: 0.6 },
	});
	assert(tinyVis !== null && tinyHit !== null, "tiny scale rects valid");
	assert(
		Math.abs(tinyHit.x + tinyHit.w * 0.5 - (tinyVis.x + tinyVis.w * 0.5)) < 1e-6,
		"tiny scale hit rect stays horizontally centered on visual silhouette",
	);

	// Large non-zero offsetX/offsetY expands stage safely; invalid model dimensions return default 460x620.
	const shiftedSz = computePetStageLogicalSize({
		modelWidth: 1536,
		modelHeight: 2048,
		display: { scale: 0.85, offsetX: 0.5, offsetY: -0.4 },
		visibleFraction: muxiaokuiFrac,
	});
	assert(
		shiftedSz.width > PET_STAGE_MIN_WIDTH && shiftedSz.height > PET_STAGE_MIN_HEIGHT,
		`large offset expands stage to prevent clipping: ${JSON.stringify(shiftedSz)}`,
	);
	const badSz = computePetStageLogicalSize({
		modelWidth: Number.NaN,
		modelHeight: 0,
		display: { scale: 1.5, offsetX: 0, offsetY: 0 },
	});
	assertEqual(badSz.width, PET_STAGE_MIN_WIDTH, "NaN model width falls back to 460");
	assertEqual(badSz.height, PET_STAGE_MIN_HEIGHT, "zero model height falls back to 620");
}

function testComputePetSidePanelLayout(): void {
	const bounds = { leftEdgeX: 165, rightEdgeX: 335, topEdgeY: 251, bottomEdgeY: 439, centerY: 345 };

	// 1. Left-expanded panel docks exact 14px left of character visual edge and vertically centers on character midline.
	const leftRes = computePetSidePanelLayout({
		viewportWidth: 460 + 292,
		viewportHeight: 620,
		panelWidth: 268,
		panelHeight: 276,
		expandSide: "left",
		stageOffsetX: 292,
		stageVisualBounds: bounds,
	});
	assertEqual(
		leftRes.x,
		292 + 165 - 268 - PET_SIDE_PANEL_GAP_PX,
		"left panel sits exact 14px left of visual left edge",
	);
	assertEqual(
		leftRes.y,
		Math.round(345 - 276 * 0.5),
		"left panel centers vertically on character visual midline",
	);

	// 2. Right-expanded panel docks exact 14px right of orb rail outer edge.
	const rightRes = computePetSidePanelLayout({
		viewportWidth: 460 + 292,
		viewportHeight: 620,
		panelWidth: 268,
		panelHeight: 276,
		expandSide: "right",
		stageOffsetX: 0,
		stageVisualBounds: bounds,
	});
	assertEqual(
		rightRes.x,
		335 + PET_SIDE_PANEL_GAP_PX,
		"right panel sits exact 14px right of stageVisualBounds.rightEdgeX",
	);
	assertEqual(rightRes.y, leftRes.y, "left and right panels share identical Y alignment");

	// 3. Stage-local non-overlapping overhead speech bubble does NOT push side panel away unnecessarily.
	const noOverlapBubble = computePetSidePanelLayout({
		viewportWidth: 460 + 292,
		viewportHeight: 620,
		panelWidth: 268,
		panelHeight: 276,
		expandSide: "left",
		stageOffsetX: 292,
		stageVisualBounds: bounds,
		avoidOverlayRect: { x: 109, y: 120, w: 242, h: 42 }, // stage-local bottom = 162 < panelY (207)
	});
	assertEqual(
		noOverlapBubble.x,
		leftRes.x,
		"overhead bubble that does not vertically overlap panel leaves panel snugly beside character",
	);

	// 4. Stage-local vertically overlapping wide bubble translates atomically with stageOffsetX (zero frame lag!).
	const overlapBubble = computePetSidePanelLayout({
		viewportWidth: 460 + 292,
		viewportHeight: 620,
		panelWidth: 268,
		panelHeight: 276,
		expandSide: "left",
		stageOffsetX: 292,
		stageVisualBounds: bounds,
		avoidOverlayRect: { x: 109, y: 190, w: 242, h: 60 }, // stage-local, overlaps [207..483]
	});
	assertEqual(
		overlapBubble.x,
		292 + 109 - 268 - PET_SIDE_PANEL_GAP_PX,
		"overlapping stage-local bubble pushes left panel cleanly 14px left of live bubble edge",
	);

	// 4b. Centered browser preview mode (stageOffsetX=490, stageOffsetY=130, expandSide="none") avoids covering pet!
	const browserWide = computePetSidePanelLayout({
		viewportWidth: 1440,
		viewportHeight: 900,
		panelWidth: 544,
		panelHeight: 364,
		expandSide: "none",
		stageOffsetX: 490,
		stageOffsetY: 130,
		stageVisualBounds: bounds,
		avoidOverlayRect: { x: 109, y: 190, w: 242, h: 60 },
	});
	assertEqual(
		browserWide.x + browserWide.width,
		490 + 109 - PET_SIDE_PANEL_GAP_PX,
		"browser preview docks panel cleanly 14px left of centered stage without covering character",
	);
	assertEqual(
		browserWide.y,
		Math.round(130 + 345 - 364 * 0.5),
		"browser preview vertically centers panel using stageOffsetY + centerY",
	);

	// 5. Left-flipped orb rail is automatically respected via stageVisualBounds.leftEdgeX.
	const leftRailBounds = {
		leftEdgeX: 290,
		rightEdgeX: 445,
		topEdgeY: 240,
		bottomEdgeY: 420,
		centerY: 320,
	};
	const besideLeftRail = computePetSidePanelLayout({
		viewportWidth: 460 + 568,
		viewportHeight: 620,
		panelWidth: 544,
		panelHeight: 364,
		expandSide: "left",
		stageOffsetX: 568,
		stageVisualBounds: leftRailBounds,
	});
	assertEqual(
		besideLeftRail.x + besideLeftRail.width,
		568 + 290 - PET_SIDE_PANEL_GAP_PX,
		"left-expanded hub panel stops 14px outside left-flipped orb rail with zero overlap",
	);

	// 6. Browser preview fallback (expandSide = "none", narrow 460px viewport) centers safely inside pad.
	const browserFallback = computePetSidePanelLayout({
		viewportWidth: 460,
		viewportHeight: 620,
		panelWidth: 544,
		panelHeight: 364,
		expandSide: "none",
		stageOffsetX: 0,
		stageVisualBounds: bounds,
	});
	assertEqual(browserFallback.width, 440, "oversized panel clamps width to viewport minus 2*pad");
	assertEqual(browserFallback.x, 10, "centered fallback stays inside left pad");

	// 7. 4-way vertical expansion ("top" / "bottom") docks landscape game cleanly above/below character without overlap.
	const topDock = computePetSidePanelLayout({
		viewportWidth: 660,
		viewportHeight: 620 + 390,
		panelWidth: 620,
		panelHeight: 370,
		expandSide: "top",
		stageOffsetX: 100,
		stageOffsetY: 390,
		stageVisualBounds: bounds,
		ignoreAvoidOverlay: true,
	});
	assert(
		topDock.y + topDock.height <= 390 + bounds.topEdgeY - PET_SIDE_PANEL_GAP_PX,
		`top-docked panel must sit cleanly above character topEdgeY (${topDock.y + topDock.height} <= ${390 + bounds.topEdgeY - PET_SIDE_PANEL_GAP_PX})`,
	);
	// charCenterX = 100 + (165 + 335) / 2 = 350 -> rawX = 40 -> clamped to viewportWidth(660) - 620 - pad(10) = 30.
	assertEqual(
		topDock.x,
		30,
		"top-docked wide panel aligns to character visual center and clamps cleanly inside right pad",
	);
	const symmetricTopDock = computePetSidePanelLayout({
		viewportWidth: 660,
		viewportHeight: 620 + 390,
		panelWidth: 620,
		panelHeight: 370,
		expandSide: "top",
		stageOffsetX: 100,
		stageOffsetY: 390,
		stageVisualBounds: { ...bounds, leftEdgeX: 165, rightEdgeX: 295 },
		ignoreAvoidOverlay: true,
	});
	assertEqual(
		symmetricTopDock.x,
		20,
		"symmetric character visual center places 620px panel symmetrically at x=20 inside 660px width",
	);

	const bottomDock = computePetSidePanelLayout({
		viewportWidth: 660,
		viewportHeight: 620 + 390,
		panelWidth: 620,
		panelHeight: 370,
		expandSide: "bottom",
		stageOffsetX: 100,
		stageOffsetY: 0,
		stageVisualBounds: bounds,
		ignoreAvoidOverlay: true,
	});
	assert(
		bottomDock.y >= bounds.bottomEdgeY + PET_SIDE_PANEL_GAP_PX,
		`bottom-docked panel must sit cleanly below character bottomEdgeY (${bottomDock.y} >= ${bounds.bottomEdgeY + PET_SIDE_PANEL_GAP_PX})`,
	);

	// 8. ignoreAvoidOverlay prevents transient speech bubbles from shoving minigame drawer horizontally.
	const stableMinigame = computePetSidePanelLayout({
		viewportWidth: 460 + 400,
		viewportHeight: 620,
		panelWidth: 380,
		panelHeight: 560,
		expandSide: "left",
		stageOffsetX: 400,
		stageVisualBounds: bounds,
		avoidOverlayRect: { x: 109, y: 190, w: 242, h: 60 },
		ignoreAvoidOverlay: true,
	});
	assertEqual(
		stableMinigame.x + stableMinigame.width,
		400 + bounds.leftEdgeX - PET_SIDE_PANEL_GAP_PX,
		"ignoreAvoidOverlay keeps left-docked minigame anchored directly beside character",
	);

	// 9. Browser preview with preferVerticalDock docks landscape game above centered character when vertical room exists.
	const browserVert = computePetSidePanelLayout({
		viewportWidth: 1440,
		viewportHeight: 1100,
		panelWidth: 620,
		panelHeight: 370,
		expandSide: "none",
		stageOffsetX: 490,
		stageOffsetY: 420,
		stageVisualBounds: bounds,
		preferVerticalDock: true,
		ignoreAvoidOverlay: true,
	});
	assert(
		browserVert.y + browserVert.height <= 420 + bounds.topEdgeY - PET_SIDE_PANEL_GAP_PX,
		`browser preview with preferVerticalDock docks landscape above character (${browserVert.y + browserVert.height} <= ${420 + bounds.topEdgeY - PET_SIDE_PANEL_GAP_PX})`,
	);
}

function testCompanionFeatureLocksAndChatBarGate(): void {
	const readyDsh = {
		state: "ready" as const,
		profile: "companion",
		profileReady: true,
		plugins: [],
		heartbeatEnabled: false,
		localLlm: { state: "stopped" as const, phase: "stopped" as const },
	};
	const idleBootstrap: RuntimeBootstrapStatus = {
		active: false,
		steps: [],
	};
	const makeEnv = (missingIds: readonly string[] = []): EnvReport => ({
		os: "windows",
		arch: "amd64",
		cpuName: "Ryzen 9",
		cpuCores: 16,
		ramGb: 32,
		gpus: [
			{
				name: "RX 9070 XT",
				vendor: "amd",
				vramGb: 16,
				driverVersion: "25.1",
				isDiscrete: true,
			},
		],
		runtimeDir: ".runtime",
		modelsDir: "models",
		modelsDiskFreeGb: 200,
		runtimes: [
			RUNTIME_IDS.node,
			RUNTIME_IDS.dsh,
			RUNTIME_IDS.llama,
			RUNTIME_IDS.uv,
			RUNTIME_IDS.python,
			RUNTIME_IDS.ffmpeg,
			RUNTIME_IDS.smartTurn,
			RUNTIME_IDS.voiceSttEnv,
			RUNTIME_IDS.voiceTtsEnv,
		].map((id) => ({
			id,
			name: id,
			ready: !missingIds.includes(id),
			version: "1.0.0",
			path: `.runtime/${id}`,
			isolated: true,
			requiredFor: "companion",
		})),
		recommendations: [],
		warnings: [],
	});
	const baseInput = (
		overrides?: Partial<CompanionCapabilitiesInput>,
	): CompanionCapabilitiesInput => ({
		features: DEFAULT_COMPANION_FEATURES,
		featureWriteInFlight: false,
		voiceCallTransitioning: false,
		env: makeEnv(),
		bootstrap: idleBootstrap,
		dshStatus: readyDsh,
		voiceRuntimeStatus: {
			state: "stopped",
			tts: { state: "stopped" },
			stt: { state: "stopped" },
		},
		sensory: {
			sttMode: "local",
			ttsMode: "local",
			sttReady: true,
			ttsReady: true,
			loaded: true,
		},
		...overrides,
	});

	// 0. Role-specific env readiness: STT and TTS envs are independent; smartTurn degrades gracefully.
	assertEqual(isVoiceSlotEnvReady(null, "stt"), false, "null env is not STT env ready");
	assertEqual(
		isVoiceSlotEnvReady(makeEnv([RUNTIME_IDS.voiceSttEnv]), "stt"),
		false,
		"missing STT env fails STT env check",
	);
	assertEqual(
		isVoiceSlotEnvReady(makeEnv([RUNTIME_IDS.voiceSttEnv]), "tts"),
		true,
		"missing STT env does not affect TTS env check",
	);
	assertEqual(
		isVoiceSlotEnvReady(makeEnv([RUNTIME_IDS.voiceTtsEnv]), "stt"),
		true,
		"missing TTS env does not affect STT env check",
	);
	assertEqual(
		isVoiceSlotEnvReady(makeEnv([RUNTIME_IDS.smartTurn]), "tts"),
		true,
		"missing smartTurn alone does not block voice env readiness",
	);

	// 1. Split isolation: stopping GPU TTS locks ONLY voiceSpeak; active voiceCall stays ready & unlocked!
	const ttsStopping = resolveCompanionCapabilities(
		baseInput({
			features: { aiChatEnabled: true, voiceSpeakEnabled: false, voiceCallEnabled: true },
			voiceRuntimeStatus: {
				state: "stopping",
				tts: { state: "stopping" },
				stt: { state: "ready", warmed: { stt: true } },
			},
		}),
	);
	assertEqual(ttsStopping.aiChat.switchLock.locked, false, "TTS stopping does not lock aiChat");
	assertEqual(ttsStopping.voiceSpeak.stage, "stopping", "TTS stopping reports stopping stage");
	assertEqual(ttsStopping.voiceSpeak.switchLock.locked, true, "TTS stopping locks voiceSpeak");
	assertEqual(
		ttsStopping.voiceSpeak.switchLock.pendingLabel,
		"释放中…",
		"TTS stopping shows release label",
	);
	assertEqual(
		ttsStopping.voiceSpeak.switchLock.tone,
		"amber",
		"TTS stopping uses amber release tone",
	);
	assertEqual(
		ttsStopping.voiceCall.switchLock.locked,
		false,
		"TTS stopping must NOT lock sibling voiceCall",
	);
	assertEqual(
		ttsStopping.voiceCall.stage,
		"ready",
		"voiceCall stays ready while TTS releases VRAM",
	);
	assertEqual(ttsStopping.voiceCall.canUse, true, "voiceCall mic stays usable while TTS stops");
	assertEqual(
		ttsStopping.effectiveVoiceState,
		"stopping",
		"bubble summary surfaces active TTS VRAM release",
	);

	// 1b. Legacy unsplit stopping status still locks both switches defensively.
	const legacyStopping = resolveCompanionCapabilities(
		baseInput({
			voiceRuntimeStatus: { state: "stopping" },
		}),
	);
	assertEqual(legacyStopping.locks.voiceSpeak.locked, true, "legacy stopping locks voiceSpeak");
	assertEqual(legacyStopping.locks.voiceCall.locked, true, "legacy stopping locks voiceCall");
	assertEqual(legacyStopping.locks.voiceCall.tone, "amber", "legacy stopping uses amber tone");

	// 2. Voice warming locks only the warming engine with sky tone; error state unlocks for recovery.
	const ttsWarming = resolveCompanionCapabilities(
		baseInput({
			features: { aiChatEnabled: true, voiceSpeakEnabled: true, voiceCallEnabled: false },
			voiceRuntimeStatus: {
				state: "warming",
				tts: { state: "warming" },
				stt: { state: "stopped" },
			},
		}),
	);
	assertEqual(ttsWarming.voiceSpeak.stage, "starting", "TTS warming maps to starting stage");
	assertEqual(ttsWarming.voiceSpeak.canUse, false, "TTS warming is not usable yet");
	assertEqual(ttsWarming.voiceSpeak.switchLock.locked, true, "warming locks voiceSpeak");
	assertEqual(ttsWarming.voiceSpeak.switchLock.pendingLabel, "预热中…", "warming label");
	assertEqual(ttsWarming.voiceSpeak.switchLock.tone, "sky", "warming uses sky tone");
	assertEqual(
		ttsWarming.voiceCall.switchLock.locked,
		false,
		"warming voiceSpeak must NOT grey out untouched voiceCall switch",
	);

	// 2b. Toggling voiceSpeak write-in-flight only locks voiceSpeak, never sibling voiceCall or aiChat.
	const writingSpeak = resolveCompanionCapabilities(
		baseInput({
			features: { aiChatEnabled: true, voiceSpeakEnabled: true, voiceCallEnabled: false },
			featureWriteInFlight: true,
			writingFeatures: ["voiceSpeak"],
		}),
	);
	assertEqual(writingSpeak.locks.voiceSpeak.locked, true, "writing voiceSpeak locks voiceSpeak");
	assertEqual(
		writingSpeak.locks.voiceCall.locked,
		false,
		"writing voiceSpeak does NOT lock voiceCall",
	);
	assertEqual(writingSpeak.locks.aiChat.locked, false, "writing voiceSpeak does NOT lock aiChat");

	// 2c. Non-toggle metadata write (writingFeatures=[]) locks zero switches.
	const metadataWrite = resolveCompanionCapabilities(
		baseInput({
			features: { aiChatEnabled: true, voiceSpeakEnabled: false, voiceCallEnabled: false },
			featureWriteInFlight: true,
			writingFeatures: [],
		}),
	);
	assertEqual(metadataWrite.locks.aiChat.locked, false, "metadata write does not lock aiChat");
	assertEqual(
		metadataWrite.locks.voiceSpeak.locked,
		false,
		"metadata write does not lock voiceSpeak",
	);
	assertEqual(
		metadataWrite.locks.voiceCall.locked,
		false,
		"metadata write does not lock voiceCall",
	);

	// 2d. Engine error unlocks switch for recovery and does not leak when disabled.
	const ttsError = resolveCompanionCapabilities(
		baseInput({
			features: { aiChatEnabled: true, voiceSpeakEnabled: true, voiceCallEnabled: false },
			voiceRuntimeStatus: {
				state: "error",
				tts: { state: "error", error: "OOM" },
				stt: { state: "stopped" },
			},
		}),
	);
	assertEqual(ttsError.voiceSpeak.stage, "error", "TTS error reports error stage");
	assertEqual(ttsError.voiceSpeak.canUse, false, "TTS error cannot use");
	assertEqual(
		ttsError.voiceSpeak.switchLock.locked,
		false,
		"voice error unlocks switch for recovery",
	);

	const disabledTtsError = resolveCompanionCapabilities(
		baseInput({
			features: { aiChatEnabled: true, voiceSpeakEnabled: false, voiceCallEnabled: true },
			voiceRuntimeStatus: {
				state: "error",
				tts: { state: "error", error: "stale tts error" },
				stt: { state: "ready", warmed: { stt: true } },
			},
		}),
	);
	assertEqual(
		disabledTtsError.voiceCall.canUse,
		true,
		"stale disabled TTS error does not block STT",
	);
	assertEqual(
		disabledTtsError.effectiveVoiceState,
		"ready",
		"disabled TTS error does not pollute active voice call summary",
	);

	// 3. Local LLM stopping locks aiChat with amber tone until VRAM is freed; voiceCall is an
	// independent switch and is never locked by the AI chat VRAM release.
	const localStopping = resolveCompanionCapabilities(
		baseInput({
			dshStatus: { ...readyDsh, localLlm: { state: "stopping", phase: "stopping" } },
		}),
	);
	assertEqual(localStopping.aiChat.stage, "stopping", "local LLM stopping stage");
	assertEqual(localStopping.locks.aiChat.locked, true, "local LLM stopping locks aiChat");
	assertEqual(localStopping.locks.aiChat.pendingLabel, "释放中…", "local LLM stopping label");
	assertEqual(localStopping.locks.aiChat.tone, "amber", "local LLM stopping uses amber tone");
	assertEqual(
		localStopping.locks.voiceCall.locked,
		false,
		"local LLM stopping never locks the independent voiceCall switch",
	);

	// 4. Voice call strict readiness gate (never canUse=true unless env + model + stt ready + brain ready!).
	const callMissingVoiceEnv = resolveCompanionCapabilities(
		baseInput({
			features: { aiChatEnabled: true, voiceSpeakEnabled: false, voiceCallEnabled: true },
			env: makeEnv([RUNTIME_IDS.voiceSttEnv]),
			voiceRuntimeStatus: {
				state: "stopped",
				tts: { state: "stopped" },
				stt: { state: "stopped" },
			},
		}),
	);
	assertEqual(callMissingVoiceEnv.voiceCall.stage, "needs_env", "missing STT env -> needs_env");
	assertEqual(callMissingVoiceEnv.voiceCall.canUse, false, "missing STT env blocks mic");
	assertEqual(
		callMissingVoiceEnv.voiceCall.statusText,
		"需安装本地语音识别环境（请在桌宠端「模型与环境 → 语音识别」安装）",
		"missing STT env points to model/env panel",
	);
	assertEqual(
		callMissingVoiceEnv.voiceCall.switchLock.locked,
		false,
		"needs_env does not deadlock switch",
	);

	const callInstallingVoiceEnv = resolveCompanionCapabilities(
		baseInput({
			features: { aiChatEnabled: true, voiceSpeakEnabled: false, voiceCallEnabled: true },
			env: makeEnv([RUNTIME_IDS.voiceSttEnv]),
			bootstrap: {
				active: true,
				scope: "voice-stt",
				steps: [{ id: RUNTIME_IDS.voiceSttEnv, name: "stt-env", status: "running", percent: 40 }],
			},
		}),
	);
	assertEqual(
		callInstallingVoiceEnv.voiceCall.stage,
		"installing_env",
		"voice bootstrap -> installing_env",
	);
	assertEqual(callInstallingVoiceEnv.voiceCall.canUse, false, "voice bootstrap blocks mic");
	assertEqual(
		callInstallingVoiceEnv.aiChat.canUse,
		true,
		"voice-only bootstrap never blocks already-ready text chat",
	);

	const callMissingSttModel = resolveCompanionCapabilities(
		baseInput({
			features: { aiChatEnabled: true, voiceSpeakEnabled: false, voiceCallEnabled: true },
			sensory: {
				sttMode: "local",
				ttsMode: "local",
				sttReady: false,
				ttsReady: true,
				loaded: true,
			},
			voiceRuntimeStatus: {
				state: "ready",
				tts: { state: "stopped" },
				stt: { state: "ready" },
			},
		}),
	);
	assertEqual(
		callMissingSttModel.voiceCall.stage,
		"ready",
		"missing STT weights no longer blocks the switch (judged at call time)",
	);
	assertEqual(
		callMissingSttModel.voiceCall.canUse,
		true,
		"engine ready stays usable even when local STT weights are missing",
	);
	assertEqual(
		callMissingSttModel.voiceCall.statusText,
		"语音通话已就绪，随时开口",
		"engine ready wording",
	);

	const callSttStopped = resolveCompanionCapabilities(
		baseInput({
			features: { aiChatEnabled: true, voiceSpeakEnabled: false, voiceCallEnabled: true },
			voiceRuntimeStatus: {
				state: "stopped",
				tts: { state: "stopped" },
				stt: { state: "stopped" },
			},
		}),
	);
	assertEqual(
		callSttStopped.voiceCall.stage,
		"ready",
		"stopped local STT with ready env -> lazy ready",
	);
	assertEqual(
		callSttStopped.voiceCall.canUse,
		true,
		"stopped local STT stays usable (started on demand)",
	);
	assertEqual(
		callSttStopped.voiceCall.statusText,
		"语音通话已开启，随时开口",
		"stopped local STT uses on-demand wording",
	);

	const callDshStarting = resolveCompanionCapabilities(
		baseInput({
			features: { aiChatEnabled: true, voiceSpeakEnabled: false, voiceCallEnabled: true },
			dshStatus: { ...readyDsh, state: "starting" },
			voiceRuntimeStatus: {
				state: "ready",
				tts: { state: "stopped" },
				stt: { state: "ready" },
			},
		}),
	);
	assertEqual(callDshStarting.aiChat.canUse, false, "starting DSH blocks text chat");
	assertEqual(
		callDshStarting.voiceCall.canUse,
		true,
		"starting DSH never blocks the voice-input link",
	);
	assertEqual(
		callDshStarting.voiceCall.statusText,
		"语音输入已就绪 · 等待「AI 对话」就绪",
		"starting DSH surfaces the AND hint wording",
	);

	// 4b. API mode exempts local voice runtime environment completely!
	const callApiReadyWithoutVoiceEnv = resolveCompanionCapabilities(
		baseInput({
			features: { aiChatEnabled: true, voiceSpeakEnabled: true, voiceCallEnabled: true },
			env: makeEnv([
				RUNTIME_IDS.voiceSttEnv,
				RUNTIME_IDS.voiceTtsEnv,
				RUNTIME_IDS.uv,
				RUNTIME_IDS.python,
			]),
			sensory: { sttMode: "api", ttsMode: "api", sttReady: true, ttsReady: true, loaded: true },
			voiceRuntimeStatus: {
				state: "stopped",
				tts: { state: "stopped" },
				stt: { state: "stopped" },
			},
		}),
	);
	assertEqual(
		callApiReadyWithoutVoiceEnv.voiceSpeak.canUse,
		true,
		"API TTS ready even without local voice env",
	);
	assertEqual(
		callApiReadyWithoutVoiceEnv.voiceCall.canUse,
		true,
		"API STT ready even without local voice env",
	);

	// 5. Voice-call coordinator persistence must NOT self-block on voiceCallTransitioning,
	// while external callers remain blocked and underlying voice/AI engine locks still block both.
	const micTransition = resolveCompanionCapabilities(
		baseInput({
			voiceCallTransitioning: true,
		}),
	);
	const nextVoiceCallOn = {
		aiChatEnabled: true,
		voiceSpeakEnabled: false,
		voiceCallEnabled: true,
	};
	assert(
		findBlockedCompanionFeatureLock(
			DEFAULT_COMPANION_FEATURES,
			nextVoiceCallOn,
			micTransition.locks,
		) !== null,
		"external voiceCall toggle is blocked during voiceCallTransitioning",
	);
	assertEqual(
		findBlockedCompanionFeatureLock(
			DEFAULT_COMPANION_FEATURES,
			nextVoiceCallOn,
			micTransition.locks,
			{ allowVoiceCallTransition: true },
		),
		null,
		"voice-call coordinator persistence write is NOT self-blocked by voiceCallTransitioning",
	);
	assertEqual(
		findBlockedCompanionFeatureLock(
			nextVoiceCallOn,
			{ aiChatEnabled: true, voiceSpeakEnabled: false, voiceCallEnabled: false },
			micTransition.locks,
			{ allowVoiceCallTransition: true },
		),
		null,
		"rollback write is NOT self-blocked by voiceCallTransitioning",
	);
	assert(
		findBlockedCompanionFeatureLock(
			DEFAULT_COMPANION_FEATURES,
			nextVoiceCallOn,
			legacyStopping.locks,
			{ allowVoiceCallTransition: true },
		) !== null,
		"underlying voice stopping lock still blocks coordinator writes",
	);

	// 6. Regression guards from blind review:
	// 6a. Declarative mic startup (voiceCallEnabled=true + voiceCallTransitioning=true) MUST show "开启中…", never "关闭中…".
	const openingMicCap = resolveCompanionCapabilities(
		baseInput({
			features: nextVoiceCallOn,
			voiceCallTransitioning: true,
			voiceRuntimeStatus: { state: "ready", tts: { state: "stopped" }, stt: { state: "ready" } },
		}),
	);
	assertEqual(
		openingMicCap.voiceCall.switchLock.pendingLabel,
		"开启中…",
		"voiceCallTransitioning while enabled must display 开启中… (never 关闭中…)",
	);

	// 6b. Split mode error on STT must NOT bleed into TTS detail/statusText (and vice versa).
	const sttErrOnly = resolveCompanionCapabilities(
		baseInput({
			features: { aiChatEnabled: true, voiceSpeakEnabled: true, voiceCallEnabled: true },
			voiceRuntimeStatus: {
				state: "error",
				error: "stt failed",
				tts: { state: "ready" },
				stt: { state: "error", error: "stt failed" },
			},
		}),
	);
	assertEqual(sttErrOnly.voiceSpeak.canUse, true, "healthy TTS stays usable when STT errors");
	assertEqual(sttErrOnly.voiceSpeak.detail, undefined, "STT error must not bleed into TTS detail");

	// 6c. Incomplete env.runtimes missing a role env entry stays unknown for that role only.
	const incompleteEnv = makeEnv();
	incompleteEnv.runtimes = incompleteEnv.runtimes.filter((r) => r.id !== RUNTIME_IDS.voiceSttEnv);
	assertEqual(
		isVoiceSlotEnvReady(incompleteEnv, "stt"),
		false,
		"env missing runtime-voice-stt-env entry must not pass STT env check",
	);
	assertEqual(
		isVoiceSlotEnvReady(incompleteEnv, "tts"),
		true,
		"missing STT env entry does not affect TTS env readiness",
	);

	// 6d. needsBrainSetup=true blocks only aiChat; the voice-input link stays ready and hints the wait.
	const needsBrainCap = resolveCompanionCapabilities(
		baseInput({
			features: { aiChatEnabled: true, voiceSpeakEnabled: false, voiceCallEnabled: true },
			needsBrainSetup: true,
			voiceRuntimeStatus: { state: "ready", tts: { state: "stopped" }, stt: { state: "ready" } },
		}),
	);
	assertEqual(
		needsBrainCap.aiChat.stage,
		"needs_model",
		"needsBrainSetup maps aiChat to needs_model",
	);
	assertEqual(needsBrainCap.aiChat.canUse, false, "needsBrainSetup blocks text chat");
	assertEqual(
		needsBrainCap.voiceCall.stage,
		"ready",
		"needsBrainSetup never blocks the independent voice-input link",
	);
	assertEqual(needsBrainCap.voiceCall.canUse, true, "voice-input link stays usable");
	assertEqual(
		needsBrainCap.voiceCall.statusText,
		"语音输入已就绪 · 等待「AI 对话」就绪",
		"voiceCall hints AI chat needs model setup",
	);

	// 6e. Stale sidecar errors never surface in the bubble while the role env is missing or installing.
	const ttsEnvErrorRaw = "本地语音推理进程启动失败：ModuleNotFoundError: No module named 'fastapi'";
	const installingTtsEnv = resolveCompanionCapabilities(
		baseInput({
			features: { aiChatEnabled: true, voiceSpeakEnabled: true, voiceCallEnabled: true },
			env: makeEnv([RUNTIME_IDS.voiceTtsEnv]),
			bootstrap: {
				active: true,
				scope: "voice-tts",
				steps: [{ id: RUNTIME_IDS.voiceTtsEnv, name: "tts-env", status: "running", percent: 76 }],
			},
			voiceRuntimeStatus: {
				state: "error",
				tts: { state: "error", error: ttsEnvErrorRaw },
				stt: { state: "stopped" },
			},
		}),
	);
	assertEqual(
		installingTtsEnv.voiceSpeak.stage,
		"installing_env",
		"installing TTS env stage wins over stale sidecar error",
	);
	assertEqual(
		installingTtsEnv.effectiveVoiceState,
		"stopped",
		"installing TTS env suppresses stale error bubble state",
	);
	assertEqual(
		installingTtsEnv.effectiveVoiceError,
		null,
		"installing TTS env suppresses stale error bubble text",
	);

	const missingTtsEnv = resolveCompanionCapabilities(
		baseInput({
			features: { aiChatEnabled: true, voiceSpeakEnabled: true, voiceCallEnabled: false },
			env: makeEnv([RUNTIME_IDS.voiceTtsEnv]),
			voiceRuntimeStatus: {
				state: "error",
				tts: { state: "error", error: ttsEnvErrorRaw },
				stt: { state: "stopped" },
			},
		}),
	);
	assertEqual(
		missingTtsEnv.voiceSpeak.stage,
		"needs_env",
		"missing TTS env stage wins over stale sidecar error",
	);
	assertEqual(
		missingTtsEnv.effectiveVoiceState,
		"stopped",
		"missing TTS env suppresses stale error bubble state",
	);
	assertEqual(
		missingTtsEnv.effectiveVoiceError,
		null,
		"missing TTS env suppresses stale error bubble text",
	);

	const readyTtsEnvError = resolveCompanionCapabilities(
		baseInput({
			features: { aiChatEnabled: true, voiceSpeakEnabled: true, voiceCallEnabled: false },
			voiceRuntimeStatus: {
				state: "error",
				tts: { state: "error", error: "本地语音服务启动失败，请检查本地语音环境或稍后重试" },
				stt: { state: "stopped" },
			},
		}),
	);
	assertEqual(
		readyTtsEnvError.effectiveVoiceState,
		"error",
		"ready env surfaces genuine sidecar error",
	);
	assertEqual(
		readyTtsEnvError.effectiveVoiceError,
		"本地语音服务启动失败，请检查本地语音环境或稍后重试",
		"ready env surfaces friendly sidecar error text",
	);
}

function testDialogueBubblePresentation(): void {
	const baseInput: DialogueBubbleInput = {
		anyAdvancedEnabled: true,
		aiChatEnabled: true,
		anyVoiceFeatureEnabled: true,
		chatOpen: true,
		micActive: false,
		voiceCallPhase: "off",
		micSilentAlert: false,
		suppressMicSilenceAlert: false,
		generating: false,
		stageMediaPhase: "idle",
		autoplayBlocked: false,
		bootstrapActive: false,
		dshState: "ready",
		localLlmState: "stopped",
		localLlmPhase: "stopped",
		wsState: "connected",
		voiceRuntimeState: "ready",
		voiceRuntimeError: null,
		petToast: null,
		onboardingHint: null,
		needsBrainSetup: false,
		bubbleError: null,
		userEcho: "",
		subtitle: "",
		subtitleProactive: false,
	};

	// 1. Standalone voice warmup must NEVER display stale userEcho ("你：在吗" + "正在预热...")!
	const warmingOnly = resolveDialogueBubblePresentation({
		...baseInput,
		voiceRuntimeState: "warming",
		userEcho: "在吗",
		subtitle: "",
	});
	assertEqual(warmingOnly.mode, "compact", "standalone voice warmup uses compact pill");
	assertEqual(warmingOnly.userQuote, null, "standalone voice warmup hides stale userEcho");
	assertEqual(warmingOnly.statusLabel, "正在预热语音引擎…", "shows clean warmup status");

	// 2. When an AI reply already exists, background voice warmup renders as footer hint without wiping the reply!
	const replyWithWarmup = resolveDialogueBubblePresentation({
		...baseInput,
		voiceRuntimeState: "warming",
		userEcho: "在吗",
		subtitle: "在呢，有什么想聊的呀？",
	});
	assertEqual(replyWithWarmup.mode, "card", "active reply uses structured dialogue card");
	assertEqual(replyWithWarmup.userQuote, "在吗", "keeps user quote for active dialogue turn");
	assertEqual(replyWithWarmup.replyText, "在呢，有什么想聊的呀？", "preserves AI reply text");
	assert(replyWithWarmup.footerHint !== null, "shows non-destructive warmup footer hint");
	assertEqual(
		replyWithWarmup.footerHint.text,
		"语音引擎预热中，可先文字聊",
		"warmup footer hint copy",
	);

	// 2b. Background voice bootstrap (chatBootstrapBlocking=false) must NEVER overwrite chat bubble or force pinned=true.
	const replyDuringVoiceBootstrap = resolveDialogueBubblePresentation({
		...baseInput,
		chatOpen: false,
		bootstrapActive: true,
		chatBootstrapBlocking: false,
		subtitle: "文字聊天完全不受语音环境下载影响！",
	});
	assertEqual(
		replyDuringVoiceBootstrap.replyText,
		"文字聊天完全不受语音环境下载影响！",
		"voice bootstrap does not block or overwrite active text reply",
	);
	assertEqual(
		replyDuringVoiceBootstrap.statusLabel,
		null,
		"voice bootstrap does not stamp any preparing statusLabel over chat",
	);
	assertEqual(
		replyDuringVoiceBootstrap.pinned,
		false,
		"voice bootstrap does NOT permanently pin text bubble when chat bar is closed",
	);

	// 2c. Brain setup card must remain dismissible (pinned=false) so it can never get stuck forever.
	const brainSetupCard = resolveDialogueBubblePresentation({
		...baseInput,
		needsBrainSetup: true,
	});
	assertEqual(brainSetupCard.statusLabel, "对话大脑待配置", "brain setup card label");
	assertEqual(
		brainSetupCard.pinned,
		false,
		"brain setup card is dismissible (not permanently pinned)",
	);

	// 3. Re-sending voice (speaking / transcribing) must clear/suppress prior turn's userEcho and reply!
	const resendingVoice = resolveDialogueBubblePresentation({
		...baseInput,
		micActive: true,
		voiceCallPhase: "speaking",
		userEcho: "旧问题",
		subtitle: "旧回复",
	});
	assertEqual(resendingVoice.mode, "compact", "voice capture collapses to clean listening pill");
	assertEqual(resendingVoice.userQuote, null, "prior userEcho hidden when speaking new voice");
	assertEqual(resendingVoice.replyText, null, "prior reply hidden when speaking new voice");
	assertEqual(resendingVoice.statusLabel, "正在听你说…", "listening status shown");

	// 4. Mic silent alert with existing reply renders once in footer without duplicating in header.
	const silentWithReply = resolveDialogueBubblePresentation({
		...baseInput,
		micActive: true,
		voiceCallPhase: "listening",
		micSilentAlert: true,
		subtitle: "上一句回复",
	});
	assertEqual(silentWithReply.statusLabel, "语音通话中", "header avoids duplicating silence copy");
	assertEqual(
		silentWithReply.footerHint?.text,
		"未检测到人声，检查一下麦克风",
		"silence alert rendered in footer hint",
	);

	// 5. Background voice teardown must NOT hide an active text reply or thinking pulse; show in footer instead.
	const voiceStoppingWithReply = resolveDialogueBubblePresentation({
		...baseInput,
		anyVoiceFeatureEnabled: false,
		voiceRuntimeState: "stopping",
		generating: true,
		userEcho: "今天天气怎么样",
		subtitle: "今天晴朗微风，很适合出门散步呀～",
	});
	assertEqual(
		voiceStoppingWithReply.mode,
		"card",
		"text reply stays in card mode during voice teardown",
	);
	assertEqual(
		voiceStoppingWithReply.userQuote,
		"今天天气怎么样",
		"keeps active text userQuote during voice teardown",
	);
	assertEqual(
		voiceStoppingWithReply.replyText,
		"今天晴朗微风，很适合出门散步呀～",
		"keeps active text reply during voice teardown",
	);
	assertEqual(
		voiceStoppingWithReply.footerHint?.text,
		"正在释放语音资源…",
		"voice teardown shown non-destructively in footer hint",
	);
	assertEqual(
		voiceStoppingWithReply.footerHint?.tone,
		"amber",
		"voice teardown footer uses amber tone",
	);

	const voiceStoppingWhileThinking = resolveDialogueBubblePresentation({
		...baseInput,
		anyVoiceFeatureEnabled: false,
		voiceRuntimeState: "stopping",
		generating: true,
		userEcho: "帮我想个标题",
		subtitle: "",
	});
	assertEqual(
		voiceStoppingWhileThinking.showThinkingPulse,
		true,
		"thinking pulse survives voice teardown",
	);
	assertEqual(
		voiceStoppingWhileThinking.footerHint?.text,
		"正在释放语音资源…",
		"voice teardown footer shown while thinking",
	);

	// 5b. Completed (non-generating) text reply during voice teardown must NOT duplicate copy in header & footer.
	const voiceStoppingWithCompletedReply = resolveDialogueBubblePresentation({
		...baseInput,
		anyVoiceFeatureEnabled: false,
		voiceRuntimeState: "stopping",
		generating: false,
		userEcho: "今天天气怎么样",
		subtitle: "今天晴朗微风，很适合出门散步呀～",
	});
	assertEqual(
		voiceStoppingWithCompletedReply.statusLabel,
		null,
		"completed reply avoids duplicating voice teardown copy in header",
	);
	assertEqual(
		voiceStoppingWithCompletedReply.replyText,
		"今天晴朗微风，很适合出门散步呀～",
		"keeps completed text reply visible during voice teardown",
	);
	assertEqual(
		voiceStoppingWithCompletedReply.footerHint?.text,
		"正在释放语音资源…",
		"shows voice teardown once in footer for completed reply",
	);

	// 6. Proactive messages never display a stale prior userEcho quote above the greeting.
	const proactiveTurn = resolveDialogueBubblePresentation({
		...baseInput,
		userEcho: "之前聊过的话",
		subtitle: "忙完啦？要不要休息一下喝口水～",
		subtitleProactive: true,
	});
	assertEqual(proactiveTurn.mode, "card", "proactive greeting renders in card mode");
	assertEqual(proactiveTurn.userQuote, null, "proactive greeting hides stale userEcho");
	assertEqual(proactiveTurn.showProactiveBadge, true, "proactive greeting shows proactive badge");

	// 7. Generic character-agnostic labels & semantic status micro-icons.
	const thinkingTurn = resolveDialogueBubblePresentation({
		...baseInput,
		generating: true,
		subtitle: "",
	});
	assertEqual(thinkingTurn.statusIndicator, "thinking", "thinking turn uses thinking micro-icon");

	const replyingTurn = resolveDialogueBubblePresentation({
		...baseInput,
		generating: true,
		subtitle: "正在回复测试",
	});
	assertEqual(replyingTurn.statusLabel, "回复中", "replying label stays character-agnostic");
	assertEqual(replyingTurn.statusIndicator, "speaking", "replying turn uses speaking micro-icon");

	const speakingTurn = resolveDialogueBubblePresentation({
		...baseInput,
		stageMediaPhase: "speaking",
		subtitle: "正在播报测试",
	});
	assertEqual(speakingTurn.statusLabel, "说话中", "speaking label stays character-agnostic");
	assertEqual(speakingTurn.statusIndicator, "speaking", "speaking turn uses speaking micro-icon");

	assertEqual(warmingOnly.statusIndicator, "warming", "warmup pill uses warming micro-icon");
	assertEqual(resendingVoice.statusIndicator, "mic", "voice capture pill uses mic micro-icon");
	assertEqual(
		silentWithReply.footerHint?.indicator,
		"alert",
		"mic silence alert footer uses alert micro-icon",
	);
}

async function testPreloadLive2DRendererIdempotent(): Promise<void> {
	const first = preloadLive2DRenderer();
	const second = preloadLive2DRenderer();
	assertEqual(
		first,
		second,
		"concurrent preloadLive2DRenderer calls return the exact same Promise instance",
	);
	const settled = await first;
	assertEqual(settled, undefined, "preloadLive2DRenderer resolves cleanly without throwing");
}

function testSelectReadyLocalModel(): void {
	const idleDownload = { active: false, bytesDownloaded: 0, totalBytes: 0, percent: 0 };
	const makeModel = (overrides: Partial<ModelView> & Pick<ModelView, "id" | "slot" | "status">) =>
		({
			name: overrides.id,
			version: "1.0",
			description: "",
			sizeHintMb: 100,
			hardwareTag: "gpu",
			download: idleDownload,
			...overrides,
		}) satisfies ModelView;

	const baseTtsReady = makeModel({ id: "qwen3-tts-0.6b-base", slot: "tts", status: "ready" });
	const largeTtsPending = makeModel({
		id: "qwen3-tts-1.7b-base",
		slot: "tts",
		status: "not_installed",
	});
	const customVoiceReady = makeModel({
		id: "local-tts-muxiaokui-v6-2slot-pro",
		slot: "tts",
		status: "ready",
		modelType: "custom_voice",
		speakers: ["muxiaokui_calm", "muxiaokui_lively"],
		readOnly: true,
	});
	const sttReady = makeModel({ id: "sensevoice-small-int8", slot: "stt", status: "ready" });

	const catalog = [sttReady, baseTtsReady, largeTtsPending, customVoiceReady];

	// 1. Explicit ready preferredId takes highest priority over custom_voice.
	assertEqual(
		selectReadyLocalModel(catalog, "tts", "qwen3-tts-0.6b-base")?.id,
		"qwen3-tts-0.6b-base",
		"ready preferredId takes priority over custom_voice",
	);

	// 2. Missing/unready preferredId falls through to ready custom_voice before generic ready base.
	assertEqual(
		selectReadyLocalModel(catalog, "tts", "qwen3-tts-1.7b-base")?.id,
		"local-tts-muxiaokui-v6-2slot-pro",
		"unready preferredId falls back to ready custom_voice model",
	);
	assertEqual(
		selectReadyLocalModel(catalog, "tts", undefined)?.id,
		"local-tts-muxiaokui-v6-2slot-pro",
		"absent preferredId prioritizes ready custom_voice over ready base model",
	);
	assertEqual(
		selectReadyLocalModel(catalog, "tts", "   ")?.id,
		"local-tts-muxiaokui-v6-2slot-pro",
		"whitespace preferredId prioritizes ready custom_voice",
	);

	// 3. Without a ready custom_voice, picks first ready model in the requested slot.
	const withoutCustomVoice = [sttReady, largeTtsPending, baseTtsReady];
	assertEqual(
		selectReadyLocalModel(withoutCustomVoice, "tts", "unknown-id")?.id,
		"qwen3-tts-0.6b-base",
		"falls back to first ready model in matching slot",
	);

	// 4. When no model in the slot is ready: default returns first slot entry; requireReady returns undefined.
	const unreadyOnly = [
		sttReady,
		largeTtsPending,
		makeModel({ id: "qwen3-tts-0.6b-base", slot: "tts", status: "corrupted" }),
	];
	assertEqual(
		selectReadyLocalModel(unreadyOnly, "tts", "qwen3-tts-0.6b-base")?.id,
		"qwen3-tts-1.7b-base",
		"default mode falls back to first model in slot when none are ready",
	);
	assertEqual(
		selectReadyLocalModel(unreadyOnly, "tts", "qwen3-tts-0.6b-base", { requireReady: true }),
		undefined,
		"requireReady returns undefined when no model in slot is ready",
	);

	// 5. Empty or missing slot returns undefined.
	assertEqual(selectReadyLocalModel(catalog, "llm"), undefined, "missing slot returns undefined");
}

function testApplyCalibratedBreathParameters(): void {
	class FakeBreathParam {
		readonly parameterId: string;
		readonly offset: number;
		readonly peak: number;
		readonly cycle: number;
		readonly weight: number;
		constructor(parameterId: string, offset: number, peak: number, cycle: number, weight: number) {
			this.parameterId = parameterId;
			this.offset = offset;
			this.peak = peak;
			this.cycle = cycle;
			this.weight = weight;
		}
	}

	let applied: FakeBreathParam[] = [];
	const ok = applyCalibratedBreathParameters(
		{
			breath: {
				setParameters: (params) => {
					applied = params;
				},
			},
			idParamAngleX: "ParamAngleX",
			idParamAngleY: "ParamAngleY",
			idParamAngleZ: "ParamAngleZ",
			idParamBodyAngleX: "ParamBodyAngleX",
			idParamBreath: "ParamBreath",
		},
		FakeBreathParam,
	);
	assertEqual(ok, true, "applies calibrated breath curves when breath controller exists");
	assertEqual(
		applied.length,
		DEFAULT_LIVE2D_BREATH_SPEC.length,
		"applies all 5 calibrated breath channels",
	);
	const byId = new Map(applied.map((p) => [p.parameterId, p]));
	for (const spec of DEFAULT_LIVE2D_BREATH_SPEC) {
		const id = spec.paramKey.replace(/^id/, "");
		const entry = byId.get(id);
		assert(entry !== undefined, `breath channel ${id} applied`);
		assertEqual(entry.offset, spec.offset, `${id} offset`);
		assertEqual(entry.peak, spec.peak, `${id} peak`);
		assertEqual(entry.cycle, spec.cycle, `${id} cycle`);
		assertEqual(entry.weight, spec.weight, `${id} weight`);
	}
	assert((byId.get("ParamAngleX")?.peak ?? 99) <= 5, "AngleX breath peak stays gentle (<= 5 deg)");
	assert((byId.get("ParamAngleZ")?.peak ?? 99) <= 5, "AngleZ breath peak stays gentle (<= 5 deg)");
	assert(
		(byId.get("ParamBodyAngleX")?.peak ?? 0) > 0,
		"BodyAngleX participates in subtle idle breathing",
	);

	// Plain-object fallback (omitting BreathParamCtor) + .moc3 catalog filtering + trimming + invalid cycle/NaN guard.
	let fallbackApplied: Array<{
		parameterId?: string;
		offset: number;
		peak: number;
		cycle: number;
		weight: number;
	}> = [];
	const fallbackOk = applyCalibratedBreathParameters(
		{
			breath: {
				setParameters: (params) => {
					fallbackApplied = params;
				},
			},
			idParamAngleX: "  ParamAngleX  ",
			idParamAngleY: "ParamMissingInMoc",
			idParamAngleZ: "ParamAngleZ",
			idParamBodyAngleX: "ParamBodyAngleX",
			idParamBreath: "ParamBreath",
		},
		undefined,
		[
			{ paramKey: "idParamAngleX", offset: 0, peak: 4, cycle: 6, weight: 0.5 },
			{ paramKey: "idParamAngleY", offset: 0, peak: 3, cycle: 4, weight: 0.5 },
			{ paramKey: "idParamAngleZ", offset: 0, peak: 3, cycle: 0, weight: 0.5 },
			{ paramKey: "idParamBodyAngleX", offset: Number.NaN, peak: 2, cycle: 10, weight: 0.5 },
			{ paramKey: "idParamBreath", offset: 0, peak: 0.3, cycle: 3.2, weight: 0.5 },
		],
		new Set(["ParamAngleX", "ParamAngleZ", "ParamBodyAngleX", "ParamBreath"]),
	);
	assertEqual(
		fallbackOk,
		true,
		"fallback without constructor applies valid catalog-filtered waves",
	);
	assertEqual(
		fallbackApplied.length,
		2,
		"filters out missing moc3 param, cycle<=0, and NaN offset",
	);
	assertEqual(fallbackApplied[0]?.parameterId, "ParamAngleX", "trims parameterId whitespace");
	assertEqual(fallbackApplied[1]?.parameterId, "ParamBreath", "retains valid breath channel");

	// Missing breath controller or missing parameter IDs degrade cleanly without throwing.
	assertEqual(
		applyCalibratedBreathParameters(null, FakeBreathParam),
		false,
		"null internalModel returns false",
	);
	assertEqual(
		applyCalibratedBreathParameters({ breath: null }, FakeBreathParam),
		false,
		"null breath returns false",
	);
	assertEqual(
		applyCalibratedBreathParameters(
			{
				breath: {
					setParameters: () => {
						throw new Error("should not be called when all param IDs are blank");
					},
				},
				idParamAngleX: "  ",
			},
			FakeBreathParam,
		),
		false,
		"blank param IDs skip setParameters and return false",
	);

	// 11-channel head transform epsilon comparator.
	const baseTf = {
		centerX: 200,
		centerY: 220,
		headWidth: 150,
		headHeight: 200,
		angleX: 0,
		angleY: 0,
		angleZ: 0,
		breath: 0,
		bodyAngleX: 0,
		bodyAngleY: 0,
		bodyAngleZ: 0,
	};
	assertEqual(hasHeadTransformChanged(null, baseTf), true, "first transform always emits");
	assertEqual(
		hasHeadTransformChanged(baseTf, { ...baseTf, angleX: 0.004, breath: 0.001, bodyAngleX: 0.005 }),
		false,
		"sub-threshold jitter does not emit",
	);
	assertEqual(
		hasHeadTransformChanged(baseTf, { ...baseTf, bodyAngleX: 0.02 }),
		true,
		"bodyAngleX change above 0.01 triggers emit",
	);
	assertEqual(
		hasHeadTransformChanged(baseTf, { ...baseTf, bodyAngleY: -0.02 }),
		true,
		"bodyAngleY change above 0.01 triggers emit",
	);
	assertEqual(
		hasHeadTransformChanged(baseTf, { ...baseTf, breath: 0.003 }),
		true,
		"breath change above 0.002 triggers emit",
	);
}

function testMeasureUntransformedClientRect(): void {
	assertEqual(measureUntransformedClientRect(null), null, "null element returns null");
	assertEqual(measureUntransformedClientRect(undefined), null, "undefined element returns null");

	// Simulates Player DOM during a -14deg counter-clockwise drag_sway cross-monitor WM_DPICHANGED:
	// getBoundingClientRect() returns a rotated AABB shifted left by -121px and widened to 585px,
	// whereas CSSOM layout metrics (clientWidth/clientHeight + offsetParent chain) remain exact.
	const fakeDoc = {
		body: null as unknown as HTMLElement,
		documentElement: null as unknown as HTMLElement,
		defaultView: {
			scrollX: 0,
			scrollY: 0,
			getComputedStyle: () => ({ position: "static" }),
		},
	};
	const mainEl = {
		offsetLeft: 0,
		offsetTop: 0,
		clientLeft: 0,
		clientTop: 0,
		scrollLeft: 0,
		scrollTop: 0,
		offsetParent: null,
		parentElement: null,
		ownerDocument: fakeDoc,
	} as unknown as HTMLElement;
	const stageWrapper = {
		offsetLeft: 292, // e.g. left-expanded pet window with 292px side panel
		offsetTop: 0,
		clientLeft: 0,
		clientTop: 0,
		scrollLeft: 0,
		scrollTop: 0,
		offsetParent: mainEl,
		parentElement: mainEl,
		ownerDocument: fakeDoc,
	} as unknown as HTMLElement;
	const stageRoot = {
		offsetLeft: 0,
		offsetTop: 0,
		clientLeft: 0,
		clientTop: 0,
		clientWidth: 460,
		clientHeight: 620,
		scrollLeft: 0,
		scrollTop: 0,
		offsetParent: stageWrapper,
		parentElement: stageWrapper,
		ownerDocument: fakeDoc,
	} as unknown as HTMLElement;
	const physicsTiltedWrapper = {
		offsetLeft: 0,
		offsetTop: 0,
		clientLeft: 0,
		clientTop: 0,
		scrollLeft: 0,
		scrollTop: 0,
		offsetParent: stageRoot,
		parentElement: stageRoot,
		ownerDocument: fakeDoc,
	} as unknown as HTMLElement;
	const live2dHost = {
		offsetLeft: 0,
		offsetTop: 76,
		clientLeft: 0,
		clientTop: 0,
		clientWidth: 460,
		clientHeight: 544,
		scrollLeft: 0,
		scrollTop: 0,
		offsetParent: physicsTiltedWrapper,
		parentElement: physicsTiltedWrapper,
		ownerDocument: fakeDoc,
		getBoundingClientRect: () => ({
			left: 171, // corrupted by -14deg rotation (-121px shift from 292)
			top: 102,
			width: 585,
			height: 648,
		}),
	} as unknown as HTMLElement;

	const hostBox = measureUntransformedClientRect(live2dHost);
	const rootBox = measureUntransformedClientRect(stageRoot);
	assert(hostBox !== null && rootBox !== null, "measures untransformed host and root boxes");
	assertEqual(hostBox.left, 292, "ignores rotated AABB left shift and preserves stageOffsetX");
	assertEqual(hostBox.top, 76, "ignores rotated AABB top shift and preserves 76px headroom");
	assertEqual(hostBox.width, 460, "uses untransformed clientWidth instead of rotated AABB width");
	assertEqual(
		hostBox.height,
		544,
		"uses untransformed clientHeight instead of rotated AABB height",
	);
	assertEqual(hostBox.left - rootBox.left, 0, "stage-relative host X stays strictly 0 under tilt");
	assertEqual(hostBox.top - rootBox.top, 76, "stage-relative host Y stays strictly 76 under tilt");

	// Scrollable intermediate ancestor & bordered offsetParent & window scroll subtraction.
	const scrolledWin = {
		scrollX: 15,
		scrollY: 40,
		getComputedStyle: () => ({ position: "relative" }),
	};
	const scrollDoc = { body: null, documentElement: null, defaultView: scrolledWin };
	const outerOp = {
		offsetLeft: 50,
		offsetTop: 100,
		clientLeft: 2,
		clientTop: 3,
		scrollLeft: 10,
		scrollTop: 20,
		offsetParent: null,
		parentElement: null,
		ownerDocument: scrollDoc,
	} as unknown as HTMLElement;
	const midScroller = {
		scrollLeft: 5,
		scrollTop: 8,
		parentElement: outerOp,
		ownerDocument: scrollDoc,
	} as unknown as HTMLElement;
	const innerBoxEl = {
		offsetLeft: 30,
		offsetTop: 60,
		clientLeft: 1,
		clientTop: 1,
		clientWidth: 200,
		clientHeight: 300,
		offsetParent: outerOp,
		parentElement: midScroller,
		ownerDocument: scrollDoc,
	} as unknown as HTMLElement;
	const scrolledBox = measureUntransformedClientRect(innerBoxEl);
	assert(scrolledBox !== null, "computes scrolled container rect");
	// left = 1 + 30 - 5 + 2 - 10 + 50 - 15 = 53; top = 1 + 60 - 8 + 3 - 20 + 100 - 40 = 96
	assertEqual(scrolledBox.left, 53, "accounts for intermediate scroll, border, and window.scrollX");
	assertEqual(scrolledBox.top, 96, "accounts for intermediate scroll, border, and window.scrollY");

	// Fixed-position element nested inside a scrolled DOM ancestor must NOT subtract ancestor scroll or window scroll.
	const fixedWin = {
		scrollX: 100,
		scrollY: 200,
		getComputedStyle: () => ({ position: "fixed" }),
	};
	const fixedDoc = { body: null, documentElement: null, defaultView: fixedWin };
	const scrolledAncestorOfFixed = {
		scrollLeft: 45,
		scrollTop: 120,
		parentElement: null,
		ownerDocument: fixedDoc,
	} as unknown as HTMLElement;
	const fixedEl = {
		offsetLeft: 24,
		offsetTop: 32,
		clientLeft: 0,
		clientTop: 0,
		clientWidth: 120,
		clientHeight: 80,
		offsetParent: null,
		parentElement: scrolledAncestorOfFixed,
		ownerDocument: fixedDoc,
	} as unknown as HTMLElement;
	const fixedBox = measureUntransformedClientRect(fixedEl);
	assert(fixedBox !== null, "measures fixed-position element inside scrolled ancestor");
	assertEqual(fixedBox.left, 24, "fixed element ignores ancestor scrollLeft and window.scrollX");
	assertEqual(fixedBox.top, 32, "fixed element ignores ancestor scrollTop and window.scrollY");

	// Real non-null body & documentElement with scrollTop must NOT be double-subtracted alongside window.scrollY.
	const realWin = {
		scrollX: 12,
		scrollY: 60,
		getComputedStyle: () => ({ position: "static" }),
	};
	const realDocEl = {
		offsetLeft: 0,
		offsetTop: 0,
		clientLeft: 0,
		clientTop: 0,
		scrollLeft: 12,
		scrollTop: 60,
		offsetParent: null,
		parentElement: null,
	} as unknown as HTMLElement;
	const realBody = {
		offsetLeft: 0,
		offsetTop: 0,
		clientLeft: 4, // static body border is already baked into child offsetLeft per CSSOM
		clientTop: 4,
		scrollLeft: 12,
		scrollTop: 60,
		offsetParent: null,
		parentElement: realDocEl,
	} as unknown as HTMLElement;
	const realDoc = { body: realBody, documentElement: realDocEl, defaultView: realWin };
	(realDocEl as unknown as { ownerDocument: unknown }).ownerDocument = realDoc;
	(realBody as unknown as { ownerDocument: unknown }).ownerDocument = realDoc;
	const bodyChild = {
		offsetLeft: 80,
		offsetTop: 200,
		clientLeft: 0,
		clientTop: 0,
		clientWidth: 300,
		clientHeight: 400,
		offsetParent: realBody,
		parentElement: realBody,
		ownerDocument: realDoc,
	} as unknown as HTMLElement;
	const bodyChildBox = measureUntransformedClientRect(bodyChild);
	assert(bodyChildBox !== null, "measures child whose offsetParent is real document.body");
	assertEqual(
		bodyChildBox.left,
		68,
		"subtracts window.scrollX once without double-subtracting body.scrollLeft or adding static body.clientLeft",
	);
	assertEqual(
		bodyChildBox.top,
		140,
		"subtracts window.scrollY once without double-subtracting body.scrollTop or adding static body.clientTop",
	);

	// getComputedStyle throwing on detached node degrades gracefully without throwing.
	const throwingDoc = {
		body: null,
		documentElement: null,
		defaultView: {
			scrollX: 5,
			scrollY: 10,
			getComputedStyle: () => {
				throw new Error("detached");
			},
		},
	};
	const detachedEl = {
		offsetLeft: 20,
		offsetTop: 30,
		clientLeft: 0,
		clientTop: 0,
		clientWidth: 100,
		clientHeight: 100,
		offsetParent: null,
		parentElement: null,
		ownerDocument: throwingDoc,
	} as unknown as HTMLElement;
	const detachedBox = measureUntransformedClientRect(detachedEl);
	assert(detachedBox !== null, "handles getComputedStyle error gracefully");
	assertEqual(detachedBox.left, 15, "falls back to non-fixed scroll subtraction on style error");
	assertEqual(detachedBox.top, 20, "falls back to non-fixed scrollY subtraction on style error");

	// Display-none / zero-area element returns null cleanly.
	const hiddenEl = {
		clientWidth: 0,
		clientHeight: 0,
		getBoundingClientRect: () => ({ left: 0, top: 0, width: 0, height: 0 }),
	} as unknown as HTMLElement;
	assertEqual(measureUntransformedClientRect(hiddenEl), null, "hidden 0x0 element returns null");

	// Zero-clientWidth fallback (jsdom environments that only stub getBoundingClientRect).
	const jsdomEl = {
		clientWidth: 0,
		clientHeight: 0,
		getBoundingClientRect: () => ({ left: 12, top: 76, width: 460, height: 544 }),
	} as unknown as HTMLElement;
	const fallbackBox = measureUntransformedClientRect(jsdomEl);
	assert(fallbackBox !== null, "falls back to getBoundingClientRect when clientWidth is 0");
	assertEqual(fallbackBox.left, 12, "fallback left");
	assertEqual(fallbackBox.width, 460, "fallback width");
}

function testHeadTransformReadOnlySampling(): void {
	// 14-channel hasHeadTransformChanged detects stand/armL/armR deltas and skips sub-epsilon noise.
	const baseTf = {
		centerX: 230,
		centerY: 310,
		headWidth: 320,
		headHeight: 420,
		angleX: 0,
		angleY: 0,
		angleZ: 0,
		breath: 0,
		bodyAngleX: 0,
		bodyAngleY: 0,
		bodyAngleZ: 0,
		stand: 0,
		armL: 0,
		armR: 0,
	};
	assertEqual(
		hasHeadTransformChanged(baseTf, { ...baseTf, stand: 0.002, armL: 0.002, armR: -0.002 }),
		false,
		"sub-epsilon stand/arm deltas skip redundant DOM updates",
	);
	assertEqual(
		hasHeadTransformChanged(baseTf, { ...baseTf, stand: 0.02 }),
		true,
		"meaningful stand change emits frame transform",
	);
	assertEqual(
		hasHeadTransformChanged(baseTf, { ...baseTf, armR: 0.05 }),
		true,
		"meaningful armR change emits frame transform",
	);
}

function testExpressionResetAndActiveMotionHelpers(): void {
	// 1. Null/undefined guards.
	assertEqual(resetLive2DExpressionManager(null), false, "null expression manager returns false");
	assertEqual(
		resetLive2DExpressionManager(undefined),
		false,
		"undefined expression manager returns false",
	);
	assertEqual(readActiveMotionGroup(null), null, "null motion manager returns null");
	assertEqual(
		readActiveMotionGroup({ playing: false, state: { currentGroup: "Wave" } }),
		null,
		"non-playing motion manager returns null",
	);

	// 2. ExpressionManager reset clears currentExpression and reserveExpressionIndex before resetExpression().
	const defaultExpr = { name: "default" };
	const happyExpr = { name: "happy" };
	let resetCalls = 0;
	let currentAtResetTime: unknown = null;
	const mgr = {
		defaultExpression: defaultExpr,
		currentExpression: happyExpr as unknown,
		reserveExpressionIndex: 2,
		resetExpression: () => {
			resetCalls += 1;
			currentAtResetTime = mgr.currentExpression;
		},
	};
	assertEqual(resetLive2DExpressionManager(mgr), true, "valid expression manager returns true");
	assertEqual(mgr.reserveExpressionIndex, -1, "reserveExpressionIndex cleared to -1");
	assertEqual(mgr.currentExpression, defaultExpr, "currentExpression reset to defaultExpression");
	assertEqual(resetCalls, 1, "resetExpression invoked once");
	assertEqual(
		currentAtResetTime,
		defaultExpr,
		"currentExpression updated prior to resetExpression()",
	);

	// 3. Active motion group trimming & blank handling.
	assertEqual(
		readActiveMotionGroup({ playing: true, state: { currentGroup: "  Wave  " } }),
		"Wave",
		"playing motion group trimmed cleanly",
	);
	assertEqual(
		readActiveMotionGroup({ playing: true, state: { currentGroup: "   " } }),
		null,
		"whitespace-only motion group returns null",
	);
}

async function testMotionSwitchingPostureResetIdleAndReplay(): Promise<void> {
	// Faithful Cubism 4 CoreModel + MotionManager double mirroring cubism4.es.js:
	// - saveParameters()/loadParameters() snapshot semantics
	// - setParameterValueByIndex() primary path + optional ID-only fallback
	// - MotionState.reserve/start priority & active-index guards
	// - startRandomMotion skipping state.isActive(group, i)
	// - stopAllMotions() leaving `playing` unchanged & update() auto-requesting Idle
	const createCubism4Harness = (options: {
		paramIds: readonly string[];
		defaults?: Record<string, number>;
		definitions: Record<string, readonly { File: string }[]>;
		curves?: Record<string, Record<string, number>>;
		idleGroup?: string;
		asyncLoad?: boolean;
		omitIndexSetter?: boolean;
		onMotionFinish?: (group: string | null) => void;
	}) => {
		const values = new Map<string, number>();
		const saved = new Map<string, number>();
		const defaults = new Map<string, number>();
		for (const id of options.paramIds) {
			const defVal = options.defaults?.[id] ?? 0;
			values.set(id, defVal);
			saved.set(id, defVal);
			defaults.set(id, defVal);
		}
		const setByIdCalls: Array<{ id: string; value: number }> = [];
		const setByIndexCalls: Array<{ index: number; id: string; value: number }> = [];
		let saveCount = 0;
		let loadCount = 0;
		const coreModel: Live2DMotionCoreModelLike & {
			readCurrent: (id: string) => number;
			readSaved: (id: string) => number;
		} = {
			getModel: () => ({ parameters: { ids: options.paramIds } }),
			getParameterCount: () => options.paramIds.length,
			getParameterIndex: (id: string) => options.paramIds.indexOf(id),
			getParameterDefaultValue: (idx: number) => defaults.get(options.paramIds[idx] ?? "") ?? 0,
			setParameterValueByIndex: options.omitIndexSetter
				? undefined
				: (idx: number, value: number) => {
						const id = options.paramIds[idx];
						if (!id || !values.has(id)) {
							throw new Error(`Unexpected setParameterValueByIndex on invalid index: ${idx}`);
						}
						values.set(id, value);
						setByIndexCalls.push({ index: idx, id, value });
					},
			setParameterValueById: (id: string, value: number) => {
				if (!values.has(id)) {
					throw new Error(`Unexpected setParameterValueById on missing param: ${id}`);
				}
				values.set(id, value);
				setByIdCalls.push({ id, value });
			},
			saveParameters: () => {
				saveCount += 1;
				for (const [k, v] of values) {
					saved.set(k, v);
				}
			},
			loadParameters: () => {
				loadCount += 1;
				for (const [k, v] of saved) {
					values.set(k, v);
				}
			},
			readCurrent: (id: string) => values.get(id) ?? Number.NaN,
			readSaved: (id: string) => saved.get(id) ?? Number.NaN,
		};

		const state: Live2DMotionStateLike & {
			reservePriority: number;
		} = {
			currentGroup: undefined,
			currentIndex: undefined,
			currentPriority: 0,
			reservedGroup: undefined,
			reservedIndex: undefined,
			reservePriority: 0,
			reservedIdleGroup: undefined,
			reservedIdleIndex: undefined,
		};
		let queueActive = false;
		let stopAllCalls = 0;
		const motionFinishEvents: Array<string | null> = [];
		const motionCalls: Array<{
			group: string;
			index: number | undefined;
			priority: number | undefined;
			resolvedIndex: number;
		}> = [];

		const isActive = (group: string, index: number): boolean =>
			(state.currentGroup === group && state.currentIndex === index) ||
			(state.reservedGroup === group && state.reservedIndex === index) ||
			(state.reservedIdleGroup === group && state.reservedIdleIndex === index);

		const motionGroups: Record<string, (object | null | undefined)[]> = {};
		for (const group of Object.keys(options.definitions)) {
			motionGroups[group] = [];
		}

		const motionManager: Live2DMotionManagerLike = {
			definitions: options.definitions,
			motionGroups,
			groups: { idle: options.idleGroup ?? "Idle" },
			state,
			playing: false,
			stopAllMotions: () => {
				stopAllCalls += 1;
				queueActive = false;
				state.currentGroup = undefined;
				state.currentIndex = undefined;
				state.currentPriority = 0;
				state.reservedGroup = undefined;
				state.reservedIndex = undefined;
				state.reservePriority = 0;
				state.reservedIdleGroup = undefined;
				state.reservedIdleIndex = undefined;
				// Deliberately do NOT clear motionManager.playing here (matches cubism4.es.js).
			},
		};

		const reserve = (group: string, index: number, priority: number): boolean => {
			if (priority <= 0) return false;
			if (group === state.currentGroup && index === state.currentIndex) return false;
			if (
				(group === state.reservedGroup && index === state.reservedIndex) ||
				(group === state.reservedIdleGroup && index === state.reservedIdleIndex)
			) {
				return false;
			}
			if (priority === LIVE2D_MOTION_PRIORITY_IDLE) {
				if (state.currentPriority !== 0 || state.reservedIdleGroup !== undefined) return false;
				state.reservedIdleGroup = group;
				state.reservedIdleIndex = index;
			} else {
				if (priority < LIVE2D_MOTION_PRIORITY_FORCE) {
					if (priority <= state.currentPriority || priority <= state.reservePriority) return false;
				}
				state.reservedGroup = group;
				state.reservedIndex = index;
				state.reservePriority = priority;
			}
			return true;
		};

		const start = (group: string, index: number, priority: number): boolean => {
			if (priority === LIVE2D_MOTION_PRIORITY_IDLE) {
				state.reservedIdleGroup = undefined;
				state.reservedIdleIndex = undefined;
				if (state.currentPriority !== 0) return false;
			} else {
				if (group !== state.reservedGroup || index !== state.reservedIndex) return false;
				state.reservedGroup = undefined;
				state.reservedIndex = undefined;
				state.reservePriority = 0;
			}
			state.currentGroup = group;
			state.currentIndex = index;
			state.currentPriority = priority;
			return true;
		};

		let pendingResolve: (() => void) | null = null;

		const model: Live2DMotionPlayableModelLike = {
			internalModel: { coreModel, motionManager },
			motion: async (group, index, priority = 2) => {
				const defs = options.definitions[group];
				if (!defs || defs.length === 0) return false;
				let chosenIndex: number;
				if (index === undefined) {
					const available: number[] = [];
					for (let i = 0; i < defs.length; i += 1) {
						if (motionGroups[group]?.[i] !== null && !isActive(group, i)) {
							available.push(i);
						}
					}
					if (available.length === 0) return false;
					chosenIndex = available[0];
				} else {
					if (!defs[index]) return false;
					chosenIndex = index;
				}
				if (!reserve(group, chosenIndex, priority)) {
					return false;
				}
				// Idle motions are preloaded by MotionManager.setupMotions(); non-idle loads stay async.
				if (options.asyncLoad && priority !== LIVE2D_MOTION_PRIORITY_IDLE) {
					await new Promise<void>((resolve) => {
						pendingResolve = resolve;
					});
				}
				if (!start(group, chosenIndex, priority)) {
					return false;
				}
				motionManager.playing = true;
				queueActive = true;
				motionCalls.push({ group, index, priority, resolvedIndex: chosenIndex });
				return true;
			},
		};

		const tickFrame = (focusDeltaAngleX = 0): void => {
			// Mirrors Cubism4InternalModel.update(dt, now):
			// 1. motionManager.update() -> emits motionFinish, auto-requests Idle if empty, applies curves
			if (!queueActive) {
				if (motionManager.playing) {
					const finishedGroup = state.currentGroup?.trim() || null;
					motionManager.playing = false;
					motionFinishEvents.push(finishedGroup);
					options.onMotionFinish?.(finishedGroup);
				}
				state.currentGroup = undefined;
				state.currentIndex = undefined;
				state.currentPriority = 0;
				const idleGroup = motionManager.groups?.idle;
				if (
					idleGroup &&
					state.currentGroup === undefined &&
					state.reservedIdleGroup === undefined &&
					options.definitions[idleGroup]?.length
				) {
					void model.motion(idleGroup, undefined, LIVE2D_MOTION_PRIORITY_IDLE);
				}
			} else if (state.currentGroup) {
				const curve = options.curves?.[state.currentGroup];
				if (curve) {
					for (const [paramId, paramVal] of Object.entries(curve)) {
						coreModel.setParameterValueById?.(paramId, paramVal, 1);
					}
				}
			}
			// 2. model.saveParameters()
			coreModel.saveParameters?.();
			// 3. focus/breath deltas (ephemeral for this frame)
			if (focusDeltaAngleX !== 0 && values.has("ParamAngleX")) {
				coreModel.setParameterValueById?.(
					"ParamAngleX",
					coreModel.readCurrent("ParamAngleX") + focusDeltaAngleX,
					1,
				);
			}
			// 4. model.loadParameters() at frame end
			coreModel.loadParameters?.();
		};

		return {
			model,
			coreModel,
			motionManager,
			motionGroups,
			state,
			availableParamIds: new Set(options.paramIds),
			motionCalls,
			motionFinishEvents,
			setByIdCalls,
			setByIndexCalls,
			getStopAllCalls: () => stopAllCalls,
			getSaveCount: () => saveCount,
			getLoadCount: () => loadCount,
			tickFrame,
			completeActiveMotion: () => {
				queueActive = false;
				tickFrame();
			},
			flushPendingLoad: () => {
				const fn = pendingResolve;
				pendingResolve = null;
				fn?.();
			},
		};
	};

	// 1. Full-model parameter reset (index-based Cubism4 path): interrupting Walk / TapBody / Wave
	//    resets ALL authored .moc3 parameters (stand, limbs, mouth, torso, head, eyes, and custom
	//    3rd-party rigs like ParamArmLA) to their .moc3 defaults across loadParameters()/saveParameters().
	const fullRig = createCubism4Harness({
		paramIds: [
			"ParamAngleX",
			"ParamAngleY",
			"ParamBodyAngleY",
			"ParamEyeLOpen",
			"ParamEyeROpen",
			"ParamEyeBallY",
			"ParamMouthOpenY",
			"ParamStand",
			"ParamLegL",
			"ParamLegR",
			"ParamArmL",
			"ParamArmR",
			"ParamArmLA",
		],
		defaults: {
			ParamEyeLOpen: 1,
			ParamEyeROpen: 1,
		},
		definitions: {
			Idle: [{ File: "idle_calm.motion3.json" }],
			TapBody: [
				{ File: "tap_giggle.motion3.json" },
				{ File: "tap_nod.motion3.json" },
				{ File: "tap_shy.motion3.json" },
			],
			Walk: [{ File: "walk_stroll.motion3.json" }],
			Wave: [{ File: "wave_hello.motion3.json" }],
		},
		curves: {
			Walk: {
				ParamStand: 1,
				ParamLegL: 0.72,
				ParamLegR: -0.72,
				ParamArmL: 0.45,
				ParamArmR: -0.45,
				ParamArmLA: 0.65,
				ParamBodyAngleY: 4.5,
				ParamAngleY: -6,
			},
			Wave: {
				ParamStand: 1,
				ParamArmL: 0.9,
				ParamArmR: -0.2,
				ParamArmLA: 0.8,
				ParamMouthOpenY: 0.7,
				ParamEyeBallY: 0.5,
			},
			TapBody: {
				ParamAngleX: 6,
				ParamAngleY: 12,
				ParamBodyAngleY: 5,
				ParamMouthOpenY: 0.85,
				ParamEyeBallY: -0.4,
			},
			Idle: {
				ParamAngleX: 1,
			},
		},
	});

	assertEqual(
		await playLive2DMotion(fullRig.model, "Walk", undefined, {
			availableParamIds: fullRig.availableParamIds,
		}),
		true,
		"Walk starts cleanly",
	);
	fullRig.tickFrame(12);
	assertEqual(fullRig.coreModel.readSaved("ParamStand"), 1, "Walk saves ParamStand=1");
	assertEqual(fullRig.coreModel.readSaved("ParamLegL"), 0.72, "Walk saves ParamLegL");
	assertEqual(fullRig.coreModel.readSaved("ParamArmLA"), 0.65, "Walk saves 3rd-party ParamArmLA");
	assertEqual(fullRig.coreModel.readSaved("ParamBodyAngleY"), 4.5, "Walk saves ParamBodyAngleY");
	assertEqual(isHighPriorityMotionActive(fullRig.motionManager), true, "Walk is high-priority");

	// Interrupt Walk with TapBody (no ParamStand/limb/ParamArmLA curves in TapBody).
	const indexCallsBeforeSwitch = fullRig.setByIndexCalls.length;
	assertEqual(
		await playLive2DMotion(fullRig.model, "TapBody", undefined, {
			availableParamIds: fullRig.availableParamIds,
		}),
		true,
		"TapBody interrupts Walk",
	);
	assert(
		fullRig.setByIndexCalls.length > indexCallsBeforeSwitch,
		"real Cubism4 path resets all parameters via setParameterValueByIndex",
	);
	assertEqual(fullRig.coreModel.readCurrent("ParamStand"), 0, "ParamStand zeroed immediately");
	assertEqual(
		fullRig.coreModel.readSaved("ParamStand"),
		0,
		"ParamStand zero persisted in snapshot",
	);
	assertEqual(
		fullRig.coreModel.readSaved("ParamAngleX"),
		0,
		"ephemeral focus delta is not baked into saved parameters during reset",
	);
	assertEqual(fullRig.coreModel.readSaved("ParamLegL"), 0, "ParamLegL zero persisted");
	assertEqual(fullRig.coreModel.readSaved("ParamLegR"), 0, "ParamLegR zero persisted");
	assertEqual(fullRig.coreModel.readSaved("ParamArmL"), 0, "ParamArmL zero persisted");
	assertEqual(fullRig.coreModel.readSaved("ParamArmR"), 0, "ParamArmR zero persisted");
	assertEqual(fullRig.coreModel.readSaved("ParamArmLA"), 0, "3rd-party ParamArmLA zero persisted");
	assertEqual(fullRig.coreModel.readSaved("ParamBodyAngleY"), 0, "ParamBodyAngleY reset to 0");
	assertEqual(fullRig.coreModel.readSaved("ParamAngleY"), 0, "ParamAngleY reset to 0");
	assertEqual(
		fullRig.coreModel.readSaved("ParamEyeLOpen"),
		1,
		"ParamEyeLOpen restored to default 1",
	);
	assertEqual(
		fullRig.coreModel.readSaved("ParamEyeROpen"),
		1,
		"ParamEyeROpen restored to default 1",
	);
	// Advance frames and confirm loadParameters() never snaps ParamStand or ParamArmLA back.
	fullRig.tickFrame(8);
	fullRig.tickFrame(0);
	assertEqual(fullRig.coreModel.readCurrent("ParamStand"), 0, "ParamStand stays 0 after frames");
	assertEqual(
		fullRig.coreModel.readSaved("ParamStand"),
		0,
		"ParamStand saved stays 0 after frames",
	);
	assertEqual(fullRig.coreModel.readSaved("ParamArmLA"), 0, "ParamArmLA stays 0 after frames");
	assertEqual(fullRig.coreModel.readCurrent("ParamAngleX"), 6, "TapBody own curve applied cleanly");
	assertEqual(fullRig.coreModel.readSaved("ParamMouthOpenY"), 0.85, "TapBody opens mouth");
	assertEqual(fullRig.coreModel.readSaved("ParamEyeBallY"), -0.4, "TapBody moves eyeBallY");

	// Interrupt TapBody with Idle (Idle does NOT animate ParamMouthOpenY / ParamBodyAngleY /
	// ParamAngleY / ParamEyeBallY): ALL stale TapBody parameters must reset to .moc3 defaults.
	assertEqual(
		await playLive2DMotion(fullRig.model, "Idle", undefined, {
			availableParamIds: fullRig.availableParamIds,
		}),
		true,
		"Idle interrupts TapBody cleanly",
	);
	fullRig.tickFrame();
	assertEqual(fullRig.coreModel.readSaved("ParamMouthOpenY"), 0, "mouth closes on TapBody->Idle");
	assertEqual(
		fullRig.coreModel.readSaved("ParamBodyAngleY"),
		0,
		"body tilt resets on TapBody->Idle",
	);
	assertEqual(fullRig.coreModel.readSaved("ParamAngleY"), 0, "head pitch resets on TapBody->Idle");
	assertEqual(fullRig.coreModel.readSaved("ParamEyeBallY"), 0, "eyeballY resets on TapBody->Idle");
	assertEqual(fullRig.coreModel.readSaved("ParamEyeLOpen"), 1, "eye openness default 1 preserved");

	// Re-enter TapBody so section 2 tests multi-file same-group re-triggering.
	assertEqual(
		await playLive2DMotion(fullRig.model, "TapBody", undefined, {
			availableParamIds: fullRig.availableParamIds,
		}),
		true,
		"TapBody starts again before same-group test",
	);

	// 2. Multi-file TapBody re-triggered mid-playback delegates to random selection without repeating.
	const firstTapIndex = fullRig.state.currentIndex;
	assertEqual(firstTapIndex, 0, "first TapBody picks index 0");
	const tapPlanWhileActive = resolveLive2DMotionPlan(fullRig.motionManager, "TapBody");
	assertEqual(tapPlanWhileActive.resolvedIndex, undefined, "multi-file TapBody keeps random index");
	assertEqual(
		tapPlanWhileActive.stopBeforeStart,
		false,
		"multi-file same-group switch preserves state.isActive to avoid repeating",
	);
	assertEqual(
		await playLive2DMotion(fullRig.model, "TapBody", undefined, {
			availableParamIds: fullRig.availableParamIds,
		}),
		true,
		"re-clicking multi-file TapBody starts another clip",
	);
	assert(
		fullRig.state.currentIndex !== firstTapIndex,
		`multi-file TapBody picks non-repeating index (got ${fullRig.state.currentIndex})`,
	);

	// 3. Wave -> Idle stops Wave, resets ParamStand/arms, uses IDLE priority (not FORCE),
	//    keeps isHighPriorityMotionActive() false, and never blocks subsequent NORMAL motions.
	assertEqual(
		await playLive2DMotion(fullRig.model, "Wave", undefined, {
			availableParamIds: fullRig.availableParamIds,
		}),
		true,
		"Wave starts cleanly",
	);
	fullRig.tickFrame();
	assertEqual(fullRig.coreModel.readSaved("ParamStand"), 1, "Wave raises ParamStand=1");
	assertEqual(fullRig.coreModel.readSaved("ParamArmL"), 0.9, "Wave raises ParamArmL=0.9");

	assertEqual(
		await playLive2DMotion(fullRig.model, "Idle", undefined, {
			availableParamIds: fullRig.availableParamIds,
		}),
		true,
		"Idle stops Wave and starts cleanly",
	);
	const idleCall = fullRig.motionCalls[fullRig.motionCalls.length - 1];
	assertEqual(
		idleCall?.priority,
		LIVE2D_MOTION_PRIORITY_IDLE,
		"Idle uses MotionPriority.IDLE (1), never FORCE (3)",
	);
	assertEqual(fullRig.state.currentPriority, LIVE2D_MOTION_PRIORITY_IDLE, "state priority is IDLE");
	assertEqual(
		isHighPriorityMotionActive(fullRig.motionManager),
		false,
		"Idle is never treated as high-priority motion",
	);
	fullRig.tickFrame();
	assertEqual(fullRig.coreModel.readSaved("ParamStand"), 0, "Idle sits cleanly (ParamStand=0)");
	assertEqual(fullRig.coreModel.readSaved("ParamArmL"), 0, "Idle lowers arm cleanly (ParamArmL=0)");

	// A NORMAL (priority=2) motion MUST NOT be deadlocked after Idle starts.
	assertEqual(
		await fullRig.model.motion("TapBody", undefined, 2),
		true,
		"NORMAL priority motion preempts Idle without deadlock",
	);
	// Re-clicking Idle while Idle is already active also succeeds.
	assertEqual(
		await playLive2DMotion(fullRig.model, "Idle", undefined, {
			availableParamIds: fullRig.availableParamIds,
		}),
		true,
		"Idle can return from NORMAL motion",
	);
	assertEqual(
		await playLive2DMotion(fullRig.model, "Idle", undefined, {
			availableParamIds: fullRig.availableParamIds,
		}),
		true,
		"re-clicking Idle while active still succeeds",
	);

	// 4. Single-file group (Walk / Wave) re-triggered mid-playback stops old motion and replays
	//    explicitly from index=0 without emitting a spurious motionFinish(null) during async load.
	const asyncHarness = createCubism4Harness({
		paramIds: ["ParamAngleX", "ParamStand", "ParamArmL", "ParamArmR"],
		definitions: {
			Idle: [{ File: "idle_calm.motion3.json" }],
			Walk: [{ File: "walk_stroll.motion3.json" }],
			Wave: [{ File: "wave_hello.motion3.json" }],
		},
		curves: {
			Wave: { ParamStand: 1, ParamArmL: 0.85 },
		},
		asyncLoad: true,
	});
	const firstWavePromise = playLive2DMotion(asyncHarness.model, "Wave", undefined, {
		availableParamIds: asyncHarness.availableParamIds,
	});
	asyncHarness.flushPendingLoad();
	assertEqual(await firstWavePromise, true, "first Wave resolves true");
	asyncHarness.tickFrame();
	assertEqual(asyncHarness.state.currentGroup, "Wave", "Wave is active");
	assertEqual(asyncHarness.state.currentIndex, 0, "Wave plays index 0");

	const stopsBeforeReplay = asyncHarness.getStopAllCalls();
	const replayWavePromise = playLive2DMotion(asyncHarness.model, "Wave", undefined, {
		availableParamIds: asyncHarness.availableParamIds,
	});
	// Tick a frame while the replayed motion is still awaiting async loadMotion():
	// playing was cleared alongside stopAllMotions(), so no spurious motionFinish(null) fires,
	// even when MotionManager.update() auto-requests Idle via shouldRequestIdleMotion().
	asyncHarness.tickFrame();
	await Promise.resolve();
	assertEqual(
		asyncHarness.motionFinishEvents.length,
		0,
		"stopping active motion before replay emits no spurious motionFinish(null)",
	);
	assertEqual(
		asyncHarness.state.currentGroup,
		"Idle",
		"auto-idle runs safely during async load gap without cancelling reserved Wave",
	);
	asyncHarness.flushPendingLoad();
	assertEqual(await replayWavePromise, true, "re-clicked single-file Wave overrides auto-idle");
	assertEqual(asyncHarness.state.currentGroup, "Wave", "Wave takes over cleanly after load");
	assertEqual(asyncHarness.motionFinishEvents.length, 0, "still zero spurious motionFinish events");
	assert(asyncHarness.getStopAllCalls() > stopsBeforeReplay, "replay stops previous motion queue");
	const lastWaveCall = asyncHarness.motionCalls[asyncHarness.motionCalls.length - 1];
	assertEqual(lastWaveCall?.index, 0, "single-file Wave explicitly replays index=0");
	assertEqual(lastWaveCall?.priority, LIVE2D_MOTION_PRIORITY_FORCE, "Wave uses FORCE priority");

	// Single-file Walk also replays explicitly from index=0 when re-clicked mid-playback.
	assertEqual(
		await playLive2DMotion(fullRig.model, "Walk", undefined, {
			availableParamIds: fullRig.availableParamIds,
		}),
		true,
		"Walk starts before mid-playback replay",
	);
	fullRig.tickFrame();
	assertEqual(
		await playLive2DMotion(fullRig.model, "Walk", undefined, {
			availableParamIds: fullRig.availableParamIds,
		}),
		true,
		"re-clicked single-file Walk replays returning true",
	);
	const lastWalkCall = fullRig.motionCalls[fullRig.motionCalls.length - 1];
	assertEqual(lastWalkCall?.group, "Walk", "last call is Walk");
	assertEqual(lastWalkCall?.index, 0, "single-file Walk explicitly replays index=0");

	// 5. Invalid explicit index or failed motion slot returns false WITHOUT stopping active motion.
	fullRig.tickFrame();
	assertEqual(fullRig.state.currentGroup, "Walk", "Walk is active prior to invalid index checks");
	assertEqual(
		fullRig.coreModel.readSaved("ParamStand"),
		1,
		"Walk ParamStand=1 before invalid call",
	);
	const stopsBeforeInvalid = fullRig.getStopAllCalls();
	assertEqual(
		await playLive2DMotion(fullRig.model, "Walk", 99, {
			availableParamIds: fullRig.availableParamIds,
		}),
		false,
		"out-of-range explicit index returns false",
	);
	assertEqual(
		await playLive2DMotion(fullRig.model, "Walk", -1, {
			availableParamIds: fullRig.availableParamIds,
		}),
		false,
		"negative explicit index returns false",
	);
	fullRig.motionGroups.TapBody[1] = null;
	assertEqual(
		await playLive2DMotion(fullRig.model, "TapBody", 1, {
			availableParamIds: fullRig.availableParamIds,
		}),
		false,
		"explicit index targeting failed-to-load slot returns false",
	);
	fullRig.motionGroups.Wave[0] = null;
	assertEqual(
		await playLive2DMotion(fullRig.model, "Wave", undefined, {
			availableParamIds: fullRig.availableParamIds,
		}),
		false,
		"group with zero playable slots returns false",
	);
	assertEqual(
		fullRig.getStopAllCalls(),
		stopsBeforeInvalid,
		"invalid motion targets never stop the currently playing motion",
	);
	assertEqual(fullRig.state.currentGroup, "Walk", "active Walk stays playing after invalid calls");
	assertEqual(fullRig.coreModel.readSaved("ParamStand"), 1, "active Walk posture stays untouched");

	// 6. Stale request guard prevents an outdated resolution from clearing a newer motion's posture.
	assertEqual(
		await playLive2DMotion(fullRig.model, "TapBody", undefined, {
			availableParamIds: fullRig.availableParamIds,
		}),
		true,
		"enter TapBody before stale same-group test",
	);
	fullRig.coreModel.setParameterValueById?.("ParamStand", 1, 1);
	fullRig.coreModel.saveParameters?.();
	assertEqual(
		await playLive2DMotion(fullRig.model, "TapBody", undefined, {
			availableParamIds: fullRig.availableParamIds,
			isRequestCurrent: () => false,
		}),
		true,
		"same-group stale resolution skips post-start parameter reset",
	);
	assertEqual(
		fullRig.coreModel.readSaved("ParamStand"),
		1,
		"stale request does not overwrite newer motion posture",
	);

	// 7. ID-only fallback path (when setParameterValueByIndex is absent) & custom defaults work cleanly.
	const idOnlyFallback = createCubism4Harness({
		paramIds: ["ParamAngleX", "ParamMouthOpenY", "ParamArmR"],
		defaults: { ParamAngleX: 0, ParamMouthOpenY: 0, ParamArmR: 0.25 },
		definitions: {
			Idle: [{ File: "idle.motion3.json" }],
			TapBody: [{ File: "tap.motion3.json" }],
		},
		curves: { TapBody: { ParamAngleX: 10, ParamMouthOpenY: 0.6, ParamArmR: 0.9 } },
		idleGroup: "Standby",
		omitIndexSetter: true,
	});
	assertEqual(isIdleMotionGroup("Standby", "Standby"), true, "custom idle group detected");
	assertEqual(isIdleMotionGroup("idle"), true, "standard idle group case-insensitive");
	assertEqual(isIdleMotionGroup("Walk", "Standby"), false, "non-idle group returns false");
	assertEqual(
		await playLive2DMotion(idOnlyFallback.model, "TapBody", undefined, {
			availableParamIds: idOnlyFallback.availableParamIds,
		}),
		true,
		"ID-only fallback model plays TapBody without throwing",
	);
	idOnlyFallback.tickFrame();
	assertEqual(idOnlyFallback.coreModel.readSaved("ParamMouthOpenY"), 0.6, "TapBody sets mouth");
	assertEqual(idOnlyFallback.coreModel.readSaved("ParamArmR"), 0.9, "TapBody sets armR");
	assertEqual(
		resetLive2DMotionParameters(idOnlyFallback.coreModel, idOnlyFallback.availableParamIds),
		3,
		"ID-only fallback resets all 3 authored parameters",
	);
	assertEqual(
		idOnlyFallback.setByIndexCalls.length,
		0,
		"ID-only fallback never calls index setter",
	);
	assertEqual(idOnlyFallback.coreModel.readSaved("ParamMouthOpenY"), 0, "mouth reset to 0");
	assertEqual(
		idOnlyFallback.coreModel.readSaved("ParamArmR"),
		0.25,
		"ParamArmR restored to model default 0.25",
	);

	// 8. Bust-only model without ParamStand or limb params switches motions cleanly without throwing.
	const bustOnly = createCubism4Harness({
		paramIds: ["ParamAngleX", "ParamEyeLOpen", "ParamMouthOpenY"],
		defaults: { ParamEyeLOpen: 1 },
		definitions: {
			Idle: [{ File: "idle.motion3.json" }],
			TapBody: [{ File: "tap.motion3.json" }],
		},
		curves: { TapBody: { ParamAngleX: 10, ParamMouthOpenY: 0.7 } },
	});
	assertEqual(
		await playLive2DMotion(bustOnly.model, "TapBody", undefined, {
			availableParamIds: bustOnly.availableParamIds,
		}),
		true,
		"bust-only model plays TapBody cleanly",
	);
	bustOnly.tickFrame();
	assertEqual(
		await playLive2DMotion(bustOnly.model, "Idle", undefined, {
			availableParamIds: bustOnly.availableParamIds,
		}),
		true,
		"bust-only model switches back to Idle cleanly",
	);
	bustOnly.tickFrame();
	assertEqual(bustOnly.coreModel.readSaved("ParamMouthOpenY"), 0, "bust-only mouth resets to 0");
	assertEqual(
		bustOnly.coreModel.readSaved("ParamEyeLOpen"),
		1,
		"bust-only eye default 1 preserved",
	);
	// 9. Looped motion replays at FORCE priority on real motionFinish (beating SDK auto-Idle),
	//    cancels cleanly when stopped mid-async-load or switched to Idle even with loop:true,
	//    and stopActiveLive2DMotion immediately halts playback and resets .moc3 parameters.
	const loop = new Live2DMotionLoopController();
	const finishedEvents: Array<string | null> = [];
	let loopReqSeq = 0;
	let pendingReplayPromise: Promise<boolean> | null = null;
	const loopHarness = createCubism4Harness({
		paramIds: ["ParamAngleX", "ParamEyeLOpen", "ParamMouthOpenY"],
		defaults: { ParamEyeLOpen: 1 },
		definitions: {
			Idle: [{ File: "idle.motion3.json" }],
			TapBody: [{ File: "tap.motion3.json" }],
			Flick: [{ File: "flick.motion3.json" }],
		},
		curves: {
			TapBody: { ParamAngleX: 18, ParamMouthOpenY: 0.6 },
			Flick: { ParamAngleX: -12 },
		},
		onMotionFinish: (group) => {
			pendingReplayPromise = handleControlledMotionFinish(loop, loopCtx, group, (g) =>
				finishedEvents.push(g),
			);
		},
	});
	const loopCtx = {
		model: loopHarness.model,
		availableParamIds: loopHarness.availableParamIds,
		allocateRequestSeq: () => ++loopReqSeq,
		isRequestSeqCurrent: (seq: number) => seq === loopReqSeq,
	};

	// 9a. Start looped TapBody -> real motionFinish replays TapBody at FORCE priority & suppresses onMotionFinish
	assertEqual(
		await playControlledLive2DMotion(loop, loopCtx, "TapBody", undefined, { loop: true }),
		true,
		"initial looped TapBody plays",
	);
	loopHarness.tickFrame();
	assertEqual(loopHarness.coreModel.readSaved("ParamAngleX"), 18, "TapBody curve applied");
	const callsBeforeFinish = loopHarness.motionCalls.length;
	loopHarness.completeActiveMotion();
	await pendingReplayPromise;
	assertEqual(finishedEvents.length, 0, "looped finish suppresses external onMotionFinish");
	assertEqual(loop.isLooping(), true, "loop remains active after replay");
	const replayedTapCalls = loopHarness.motionCalls
		.slice(callsBeforeFinish)
		.filter((c) => c.group === "TapBody" && c.priority === LIVE2D_MOTION_PRIORITY_FORCE);
	assertEqual(
		replayedTapCalls.length,
		1,
		"motionFinish actually replayed TapBody at FORCE priority",
	);
	assertEqual(loopHarness.state.currentGroup, "TapBody", "replayed TapBody beats SDK auto-Idle");

	// 9b. playMotion("Idle", undefined, { loop: true }) MUST clear prior non-Idle loop target
	assertEqual(
		await playControlledLive2DMotion(loop, loopCtx, "Idle", undefined, { loop: true }),
		true,
		"Idle with loop:true still plays cleanly",
	);
	assertEqual(loop.isLooping(), false, "Idle with loop:true terminates prior TapBody loop");

	// 9c. stopActiveLive2DMotion immediately halts active motion and resets .moc3 parameters
	assertEqual(
		await playControlledLive2DMotion(loop, loopCtx, "TapBody", undefined, { loop: true }),
		true,
		"re-arm looped TapBody before stopActive test",
	);
	loopHarness.tickFrame();
	assertEqual(
		loopHarness.coreModel.readSaved("ParamAngleX"),
		18,
		"TapBody active before stopActive",
	);
	loop.stop();
	loopReqSeq += 1;
	stopActiveLive2DMotion(loopHarness.model, loopHarness.availableParamIds);
	assertEqual(loopHarness.motionManager.playing, false, "stopActive clears playing flag");
	assertEqual(
		loopHarness.coreModel.readSaved("ParamAngleX"),
		0,
		"stopActive resets ParamAngleX immediately",
	);
	assertEqual(
		loopHarness.coreModel.readSaved("ParamMouthOpenY"),
		0,
		"stopActive resets ParamMouthOpenY immediately",
	);

	// 9d. Async load cancelled via loop.stop() mid-flight never leaks active playback
	const asyncLoop = new Live2DMotionLoopController();
	let asyncSeq = 0;
	const asyncLoopHarness = createCubism4Harness({
		paramIds: ["ParamAngleX"],
		definitions: {
			Idle: [{ File: "idle.motion3.json" }],
			TapBody: [{ File: "tap.motion3.json" }],
		},
		curves: { TapBody: { ParamAngleX: 24 } },
		asyncLoad: true,
	});
	const asyncCtx = {
		model: asyncLoopHarness.model,
		availableParamIds: asyncLoopHarness.availableParamIds,
		allocateRequestSeq: () => ++asyncSeq,
		isRequestSeqCurrent: (seq: number) => seq === asyncSeq,
	};
	const inflightPlay = playControlledLive2DMotion(asyncLoop, asyncCtx, "TapBody", undefined, {
		loop: true,
	});
	asyncLoop.stop();
	asyncLoopHarness.flushPendingLoad();
	assertEqual(await inflightPlay, false, "cancelled in-flight loop play resolves false");
	assertEqual(
		asyncLoopHarness.motionManager.playing,
		false,
		"cancelled in-flight loop does not stay playing",
	);
	assertEqual(
		asyncLoopHarness.coreModel.readSaved("ParamAngleX"),
		0,
		"cancelled in-flight loop keeps baseline reset",
	);
}

async function main(): Promise<void> {
	testNormalizeLive2DDisplay();
	testComputeLive2DLayout();
	testComputeModelHitRect();
	testExtractModelVisibleFraction();
	testReferenceStageAndDynamicSize();
	testPetInteractiveGeometry();
	testComputePetChromeLayout();
	testComputePetSidePanelLayout();
	testResolveLipSyncParamIds();
	testIncompleteModelGracefulDegradation();
	await testPreloadLive2DRendererIdempotent();
	testSelectReadyLocalModel();
	testLipSyncSmootherAsymmetricEnvelope();
	testLive2DTextureRefRegistry();
	testApplyCalibratedBreathParameters();
	testCompanionFeatureLocksAndChatBarGate();
	testDialogueBubblePresentation();
	testMeasureUntransformedClientRect();
	testHeadTransformReadOnlySampling();
	testExpressionResetAndActiveMotionHelpers();
	await testMotionSwitchingPostureResetIdleAndReplay();
	console.log("PASS: shared/src/live2d.test.ts (21 test suites passed)");
}

await main();
