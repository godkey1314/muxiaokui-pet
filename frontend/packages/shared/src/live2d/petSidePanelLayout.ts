import { clampFloatingRect, isValidClientRect } from "./hitRectsAndDom.ts";
import type { PetStageVisualBounds } from "./petChromeLayout.ts";
import {
	type Live2DClientRect,
	PET_SIDE_PANEL_GAP_PX,
	PET_STAGE_MIN_HEIGHT,
	PET_STAGE_MIN_WIDTH,
	clamp,
} from "./stageGeometry.ts";

export type PetWindowExpandSide = "none" | "left" | "right" | "top" | "bottom";
export type PetWindowExpandDirection = "horizontal" | "vertical";

export interface PetWindowExpansion {
	side: PetWindowExpandSide;
	extraWidth: number;
	extraHeight: number;
	stageOffsetX: number;
	stageOffsetY: number;
	baseWidth: number;
	baseHeight: number;
	seq: number;
}

export interface PetSidePanelLayoutInput {
	viewportWidth: number;
	viewportHeight: number;
	panelWidth: number;
	panelHeight: number;
	expandSide: PetWindowExpandSide;
	stageOffsetX: number;
	stageOffsetY?: number;
	stageVisualBounds: PetStageVisualBounds;
	avoidOverlayRect?: Live2DClientRect | null;
	ignoreAvoidOverlay?: boolean;
	preferVerticalDock?: boolean;
	gapPx?: number;
	padPx?: number;
}

export interface PetSidePanelLayoutResult {
	x: number;
	y: number;
	width: number;
	height: number;
}

export function computePetSidePanelLayout(
	input: PetSidePanelLayoutInput,
): PetSidePanelLayoutResult {
	const pad =
		input.padPx != null && Number.isFinite(input.padPx) && input.padPx >= 0 ? input.padPx : 10;
	const gap =
		input.gapPx != null && Number.isFinite(input.gapPx) && input.gapPx >= 0
			? input.gapPx
			: PET_SIDE_PANEL_GAP_PX;
	const vpW =
		Number.isFinite(input.viewportWidth) && input.viewportWidth > 0
			? input.viewportWidth
			: PET_STAGE_MIN_WIDTH;
	const vpH =
		Number.isFinite(input.viewportHeight) && input.viewportHeight > 0
			? input.viewportHeight
			: PET_STAGE_MIN_HEIGHT;
	const panelW = Math.round(
		clamp(
			Number.isFinite(input.panelWidth) && input.panelWidth > 0 ? input.panelWidth : 260,
			160,
			Math.max(160, vpW - pad * 2),
		),
	);
	let panelH = Math.round(
		clamp(
			Number.isFinite(input.panelHeight) && input.panelHeight > 0 ? input.panelHeight : 280,
			120,
			Math.max(120, vpH - pad * 2),
		),
	);
	const offsetX = Number.isFinite(input.stageOffsetX) ? input.stageOffsetX : 0;
	const offsetY =
		input.stageOffsetY != null && Number.isFinite(input.stageOffsetY) ? input.stageOffsetY : 0;

	const useOverlay = !input.ignoreAvoidOverlay && isValidClientRect(input.avoidOverlayRect);

	const anchorTop =
		useOverlay && input.avoidOverlayRect
			? Math.min(offsetY + input.stageVisualBounds.topEdgeY, offsetY + input.avoidOverlayRect.y)
			: offsetY + input.stageVisualBounds.topEdgeY;
	const anchorBottom = offsetY + input.stageVisualBounds.bottomEdgeY;
	const charCenterX =
		offsetX + (input.stageVisualBounds.leftEdgeX + input.stageVisualBounds.rightEdgeX) * 0.5;

	let verticalSide: "top" | "bottom" | null = null;
	if (input.expandSide === "top" || input.expandSide === "bottom") {
		verticalSide = input.expandSide;
	} else if (input.expandSide === "none" && input.preferVerticalDock) {
		const topRoom = anchorTop - gap - pad;
		const bottomRoom = vpH - pad - (anchorBottom + gap);
		if (topRoom >= Math.min(panelH, 180) && topRoom >= bottomRoom) {
			verticalSide = "top";
		} else if (bottomRoom >= Math.min(panelH, 180)) {
			verticalSide = "bottom";
		}
	}

	if (verticalSide !== null) {
		const rawX = Math.round(charCenterX - panelW * 0.5);
		let rawY: number;
		if (verticalSide === "top") {
			const availTopH = Math.floor(anchorTop - gap - pad);
			if (availTopH >= 120) {
				panelH = Math.min(panelH, availTopH);
			}
			const bubbleReserve = 72;
			const desiredBottom = Math.min(anchorTop - gap, Math.max(offsetY, anchorTop - bubbleReserve));
			const maxTopY = Math.max(pad, Math.round(anchorTop - gap - panelH));
			rawY = Math.round(clamp(desiredBottom - panelH, pad, maxTopY));
		} else {
			const availBottomH = Math.floor(vpH - pad - (anchorBottom + gap));
			if (availBottomH >= 120) {
				panelH = Math.min(panelH, availBottomH);
			}
			rawY = Math.round(anchorBottom + gap);
		}
		const pos = clampFloatingRect({
			x: rawX,
			y: rawY,
			width: panelW,
			height: panelH,
			viewportWidth: vpW,
			viewportHeight: vpH,
			pad,
		});
		return {
			x: pos.x,
			y: pos.y,
			width: panelW,
			height: panelH,
		};
	}

	const idealY = Math.round(offsetY + input.stageVisualBounds.centerY - panelH * 0.5);
	const clampedY = Math.round(clamp(idealY, pad, Math.max(pad, vpH - panelH - pad)));

	let anchorLeft = offsetX + input.stageVisualBounds.leftEdgeX;
	let anchorRight = offsetX + input.stageVisualBounds.rightEdgeX;

	if (useOverlay && input.avoidOverlayRect) {
		const ov = input.avoidOverlayRect;
		const ovX = offsetX + ov.x;
		const ovY = offsetY + ov.y;
		const verticallyOverlaps = ovY + ov.h > clampedY - 4 && ovY < clampedY + panelH + 4;
		if (verticallyOverlaps) {
			anchorLeft = Math.min(anchorLeft, ovX);
			anchorRight = Math.max(anchorRight, ovX + ov.w);
		}
	}

	let rawX: number;
	if (input.expandSide === "left") {
		rawX = Math.round(anchorLeft - panelW - gap);
	} else if (input.expandSide === "right") {
		rawX = Math.round(anchorRight + gap);
	} else if (anchorLeft - gap >= panelW + pad) {
		rawX = Math.round(anchorLeft - panelW - gap);
	} else if (vpW - anchorRight - gap >= panelW + pad) {
		rawX = Math.round(anchorRight + gap);
	} else {
		rawX = Math.round((vpW - panelW) * 0.5);
	}

	const pos = clampFloatingRect({
		x: rawX,
		y: clampedY,
		width: panelW,
		height: panelH,
		viewportWidth: vpW,
		viewportHeight: vpH,
		pad,
	});

	return {
		x: pos.x,
		y: pos.y,
		width: panelW,
		height: panelH,
	};
}
