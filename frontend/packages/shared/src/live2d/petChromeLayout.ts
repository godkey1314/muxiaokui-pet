import type { Live2DDisplayConfig } from "../protocol.ts";
import { isValidClientRect } from "./hitRectsAndDom.ts";
import {
	LIVE2D_SCALE_MAX,
	LIVE2D_SCALE_MIN,
	type Live2DClientRect,
	type Live2DVisibleFraction,
	PET_ORBS_GAP_PX,
	PET_REFERENCE_STAGE_HEIGHT,
	PET_REFERENCE_STAGE_WIDTH,
	PET_STAGE_HEADROOM_PX,
	PET_STAGE_MAX_HEIGHT,
	PET_STAGE_MAX_WIDTH,
	PET_STAGE_MIN_HEIGHT,
	PET_STAGE_MIN_WIDTH,
	clamp,
	computeLive2DLayout,
	normalizeLive2DDisplay,
	normalizeVisibleFraction,
} from "./stageGeometry.ts";

export interface PetStageVisualBounds {
	leftEdgeX: number;
	rightEdgeX: number;
	topEdgeY: number;
	bottomEdgeY: number;
	centerY: number;
}

export interface PetChromeLayoutInput {
	viewportWidth: number;
	viewportHeight: number;
	modelRect: Live2DClientRect | null;
	displayScale?: number | null;
	railPanelOpen: boolean;
	railButtonCount?: number;
	headwearTopExtraPx?: number;
	minAboveHeadPx?: number;
}

export interface PetChromeLayout {
	compact: boolean;
	orbSizePx: number;
	orbGapPx: number;
	controlsSide: "left" | "right";
	controlsLeftPx: number;
	controlsTopPx: number;
	bubbleAnchorMode: "top" | "above_head";
	bubbleTopPx: number;
	bubbleBottomPx: number;
	bubbleCenterXPx: number;
	bubbleMaxWidthPx: number;
	bottomAnchorTopPx: number | null;
	stageVisualBounds: PetStageVisualBounds;
}

function computeSmoothOrbMetrics(scale: number): {
	t: number;
	orbSizePx: number;
	orbGapPx: number;
} {
	const t = clamp((scale - 0.35) / (1.0 - 0.35), 0, 1);
	return {
		t,
		orbSizePx: Math.round(28 + 6 * t),
		orbGapPx: Math.round(4 + 2 * t),
	};
}

function roundUpEven(value: number): number {
	const ceiled = Math.ceil(value);
	return ceiled % 2 === 0 ? ceiled : ceiled + 1;
}

export interface PetStageLogicalSizeInput {
	modelWidth: number;
	modelHeight: number;
	display?: Partial<Live2DDisplayConfig> | null;
	visibleFraction?: Partial<Live2DVisibleFraction> | null;
	fillRatio?: number;
	referenceStageWidth?: number;
	referenceStageHeight?: number;
	headroomPx?: number;
	railButtonCount?: number;
}

export function computePetStageLogicalSize(params: PetStageLogicalSizeInput): {
	width: number;
	height: number;
} {
	if (
		!Number.isFinite(params.modelWidth) ||
		!Number.isFinite(params.modelHeight) ||
		params.modelWidth <= 0 ||
		params.modelHeight <= 0
	) {
		return { width: PET_STAGE_MIN_WIDTH, height: PET_STAGE_MIN_HEIGHT };
	}

	const refW =
		params.referenceStageWidth != null &&
		Number.isFinite(params.referenceStageWidth) &&
		params.referenceStageWidth > 0
			? params.referenceStageWidth
			: PET_REFERENCE_STAGE_WIDTH;
	const refH =
		params.referenceStageHeight != null &&
		Number.isFinite(params.referenceStageHeight) &&
		params.referenceStageHeight > 0
			? params.referenceStageHeight
			: PET_REFERENCE_STAGE_HEIGHT;
	const headroom =
		params.headroomPx != null && Number.isFinite(params.headroomPx) && params.headroomPx >= 0
			? params.headroomPx
			: PET_STAGE_HEADROOM_PX;
	const btnCount =
		params.railButtonCount != null && Number.isFinite(params.railButtonCount)
			? Math.max(1, Math.round(params.railButtonCount))
			: 6;

	const display = normalizeLive2DDisplay(params.display);
	const frac = normalizeVisibleFraction(params.visibleFraction);
	const layout = computeLive2DLayout({
		stageWidth: refW,
		stageHeight: refH,
		modelWidth: params.modelWidth,
		modelHeight: params.modelHeight,
		display,
		fillRatio: params.fillRatio ?? 0.92,
		referenceStageWidth: refW,
		referenceStageHeight: refH,
	});
	const renderedW = params.modelWidth * layout.scale;
	const renderedH = params.modelHeight * layout.scale;
	const { orbSizePx, orbGapPx } = computeSmoothOrbMetrics(display.scale);
	const railHeight = btnCount * orbSizePx + Math.max(0, btnCount - 1) * orbGapPx;

	const leftExt = Math.max(0, (0.5 - frac.left) * renderedW - display.offsetX * refW * 0.5);
	const rightExt = Math.max(0, (frac.right - 0.5) * renderedW + display.offsetX * refW * 0.5);
	const railNeed = PET_ORBS_GAP_PX + orbSizePx + 10;
	const sidePad = 12;
	const halfForRightRail = Math.max(rightExt + railNeed, leftExt + sidePad);
	const halfForLeftRail = Math.max(leftExt + railNeed, rightExt + sidePad);
	const reqHalfW = Math.min(halfForRightRail, halfForLeftRail);
	const width = clamp(roundUpEven(reqHalfW * 2), PET_STAGE_MIN_WIDTH, PET_STAGE_MAX_WIDTH);

	const topExt = Math.max(0, (0.5 - frac.top) * renderedH - display.offsetY * refH * 0.5);
	const bottomExt = Math.max(0, (frac.bottom - 0.5) * renderedH + display.offsetY * refH * 0.5);
	const reqHalfH = Math.max(topExt + 12, bottomExt + 16, railHeight * 0.5 + 16);
	const height = clamp(
		roundUpEven(reqHalfH * 2 + headroom),
		PET_STAGE_MIN_HEIGHT,
		PET_STAGE_MAX_HEIGHT,
	);

	return { width, height };
}

export function computePetChromeLayout(input: PetChromeLayoutInput): PetChromeLayout {
	const vpW =
		Number.isFinite(input.viewportWidth) && input.viewportWidth > 0
			? input.viewportWidth
			: PET_STAGE_MIN_WIDTH;
	const vpH =
		Number.isFinite(input.viewportHeight) && input.viewportHeight > 0
			? input.viewportHeight
			: PET_STAGE_MIN_HEIGHT;
	const scale =
		input.displayScale != null && Number.isFinite(input.displayScale)
			? clamp(input.displayScale, LIVE2D_SCALE_MIN, LIVE2D_SCALE_MAX)
			: 1;
	const btnCount =
		input.railButtonCount != null && Number.isFinite(input.railButtonCount)
			? Math.max(1, Math.round(input.railButtonCount))
			: 6;

	const compact = scale < 0.85;
	const { t, orbSizePx, orbGapPx } = computeSmoothOrbMetrics(scale);
	const railHeight = btnCount * orbSizePx + Math.max(0, btnCount - 1) * orbGapPx;
	const edgePad = 8;

	const rect = isValidClientRect(input.modelRect) ? input.modelRect : null;
	const modelCenterX = rect ? rect.x + rect.w * 0.5 : vpW * 0.5;
	const railGap = PET_ORBS_GAP_PX;

	let controlsSide: "left" | "right" = "right";
	let controlsLeftPx = Math.max(edgePad, vpW - orbSizePx - 12);
	let controlsTopPx = clamp(112, 16, Math.max(16, vpH - railHeight - 20));

	if (rect) {
		const rightCandidate = rect.x + rect.w + railGap;
		const leftCandidate = rect.x - railGap - orbSizePx;
		if (rightCandidate + orbSizePx <= vpW - edgePad) {
			controlsSide = "right";
			controlsLeftPx = rightCandidate;
		} else if (leftCandidate >= edgePad) {
			controlsSide = "left";
			controlsLeftPx = leftCandidate;
		} else {
			const rightSpace = vpW - edgePad - (rect.x + rect.w);
			const leftSpace = rect.x - edgePad;
			if (leftSpace > rightSpace) {
				controlsSide = "left";
				controlsLeftPx = clamp(
					leftCandidate,
					edgePad,
					Math.max(edgePad, vpW - orbSizePx - edgePad),
				);
			} else {
				controlsSide = "right";
				controlsLeftPx = clamp(
					rightCandidate,
					edgePad,
					Math.max(edgePad, vpW - orbSizePx - edgePad),
				);
			}
		}
		const idealTop = rect.y + (rect.h - railHeight) * 0.5;
		controlsTopPx = clamp(idealTop, 16, Math.max(16, vpH - railHeight - 20));
	}

	const roundedControlsLeft = Math.round(controlsLeftPx);
	const roundedControlsTop = Math.round(controlsTopPx);
	const controlsBottomPx = roundedControlsTop + railHeight;

	const bubbleMaxWidthPx = Math.round(clamp(242 + 74 * t, 200, Math.max(200, vpW - 24)));
	const halfBubble = bubbleMaxWidthPx * 0.5;
	const bubbleCenterXPx = Math.round(
		clamp(modelCenterX, halfBubble + 10, Math.max(halfBubble + 10, vpW - halfBubble - 10)),
	);

	const bubbleGap = Math.round(12 + 4 * t);
	const headwearClearance =
		input.headwearTopExtraPx != null &&
		Number.isFinite(input.headwearTopExtraPx) &&
		input.headwearTopExtraPx > 0
			? input.headwearTopExtraPx
			: 0;
	const minAboveHead =
		input.minAboveHeadPx != null &&
		Number.isFinite(input.minAboveHeadPx) &&
		input.minAboveHeadPx > 0
			? input.minAboveHeadPx
			: 68;

	let headClearance = 0;
	if (rect) {
		headClearance = rect.y - bubbleGap - headwearClearance;
		const bubbleLeft = bubbleCenterXPx - halfBubble;
		const bubbleRight = bubbleCenterXPx + halfBubble;
		const railHorizontallyOverlapsBubble =
			roundedControlsLeft < bubbleRight && roundedControlsLeft + orbSizePx > bubbleLeft;
		if (railHorizontallyOverlapsBubble) {
			headClearance = Math.min(headClearance, roundedControlsTop - 8);
		}
	}

	const bubbleAnchorMode: "top" | "above_head" =
		rect && headClearance >= minAboveHead ? "above_head" : "top";
	const bubbleTopPx = 10;
	const bubbleBottomPx =
		bubbleAnchorMode === "above_head"
			? Math.round(clamp(vpH - headClearance, 48, Math.max(48, vpH - 48)))
			: Math.round(Math.max(48, vpH - 160));

	let bottomAnchorTopPx: number | null = null;
	if (rect) {
		const footGap = Math.round(10 + 4 * t);
		const footBelowY = Math.max(rect.y + rect.h + footGap, controlsBottomPx + 8);
		if (vpH - footBelowY >= 52) {
			bottomAnchorTopPx = Math.round(clamp(footBelowY, 120, vpH - 52));
		}
	}

	const stageVisualBounds: PetStageVisualBounds = rect
		? {
				leftEdgeX: Math.max(
					0,
					Math.round(controlsSide === "left" ? Math.min(rect.x, roundedControlsLeft) : rect.x),
				),
				rightEdgeX: Math.min(
					Math.round(vpW),
					Math.round(
						controlsSide === "right"
							? Math.max(rect.x + rect.w, roundedControlsLeft + orbSizePx)
							: rect.x + rect.w,
					),
				),
				topEdgeY: Math.max(0, Math.round(Math.min(rect.y, roundedControlsTop))),
				bottomEdgeY: Math.min(
					Math.round(vpH),
					Math.round(Math.max(rect.y + rect.h, controlsBottomPx)),
				),
				centerY: Math.round(rect.y + rect.h * 0.5),
			}
		: {
				leftEdgeX: Math.max(
					0,
					Math.round(controlsSide === "left" ? roundedControlsLeft : vpW * 0.22),
				),
				rightEdgeX: Math.min(
					Math.round(vpW),
					Math.round(
						controlsSide === "right"
							? Math.max(vpW * 0.78, roundedControlsLeft + orbSizePx)
							: vpW * 0.78,
					),
				),
				topEdgeY: Math.round(vpH * 0.28),
				bottomEdgeY: Math.round(vpH * 0.92),
				centerY: Math.round(vpH * 0.58),
			};

	return {
		compact,
		orbSizePx,
		orbGapPx,
		controlsSide,
		controlsLeftPx: roundedControlsLeft,
		controlsTopPx: roundedControlsTop,
		bubbleAnchorMode,
		bubbleTopPx,
		bubbleBottomPx,
		bubbleCenterXPx,
		bubbleMaxWidthPx,
		bottomAnchorTopPx,
		stageVisualBounds,
	};
}
