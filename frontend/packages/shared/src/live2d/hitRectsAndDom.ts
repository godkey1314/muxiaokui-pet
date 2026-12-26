import type { Live2DDisplayConfig } from "../protocol.ts";
import { type Live2DClientRect, clamp } from "./stageGeometry.ts";

export type Live2DStagePhase = "idle" | "loading" | "ready" | "error";

export interface Live2DStageStatus {
	phase: Live2DStagePhase;
	modelId: string | null;
	error: string | null;
}

export interface Live2DLoadedMetadata {
	expressions: string[];
	motionGroups: string[];
	lipSyncParams: string[];
}

export interface Live2DModelSource {
	id?: string;
	modelUrl: string;
	display?: Partial<Live2DDisplayConfig> | null;
	lipSyncParams?: readonly string[];
}

export type Live2DGazeSource = "dom" | "external" | "none";

export interface PetInteractiveRectsInput {
	viewportWidth: number;
	viewportHeight: number;
	captureFullViewport: boolean;
	live2dPhase: Live2DStagePhase;
	modelRect: Live2DClientRect | null;
	errorCardRect?: Live2DClientRect | null;
	topBannerRect?: Live2DClientRect | null;
	bubbleRect?: Live2DClientRect | null;
	chatBarRect?: Live2DClientRect | null;
	controlsRailRect?: Live2DClientRect | null;
}

export function clampFloatingRect(params: {
	x: number;
	y: number;
	width: number;
	height: number;
	viewportWidth: number;
	viewportHeight: number;
	pad?: number;
}): { x: number; y: number } {
	const pad =
		params.pad != null && Number.isFinite(params.pad) && params.pad >= 0 ? params.pad : 10;
	const vpW =
		Number.isFinite(params.viewportWidth) && params.viewportWidth > 0 ? params.viewportWidth : 460;
	const vpH =
		Number.isFinite(params.viewportHeight) && params.viewportHeight > 0
			? params.viewportHeight
			: 620;
	const w = Number.isFinite(params.width) && params.width > 0 ? params.width : 0;
	const h = Number.isFinite(params.height) && params.height > 0 ? params.height : 0;
	const rawX = Number.isFinite(params.x) ? params.x : pad;
	const rawY = Number.isFinite(params.y) ? params.y : pad;
	const maxX = Math.max(pad, vpW - w - pad);
	const maxY = Math.max(pad, vpH - h - pad);
	return {
		x: Math.round(clamp(rawX, pad, maxX)),
		y: Math.round(clamp(rawY, pad, maxY)),
	};
}

export interface UntransformedClientRect {
	left: number;
	top: number;
	width: number;
	height: number;
}

/**
 * Resolves an element's untransformed layout box (padding-box: `clientLeft/clientTop` +
 * `clientWidth/clientHeight`) in viewport CSS coordinates, immune to ancestor CSS `transform`.
 */
export function measureUntransformedClientRect(
	el: HTMLElement | null | undefined,
): UntransformedClientRect | null {
	if (!el) {
		return null;
	}
	const width = el.clientWidth;
	const height = el.clientHeight;
	if (!(Number.isFinite(width) && Number.isFinite(height) && width > 0 && height > 0)) {
		if (typeof el.getBoundingClientRect !== "function") {
			return null;
		}
		const fallback = el.getBoundingClientRect();
		if (
			!Number.isFinite(fallback.left) ||
			!Number.isFinite(fallback.top) ||
			!Number.isFinite(fallback.width) ||
			!Number.isFinite(fallback.height) ||
			fallback.width <= 0 ||
			fallback.height <= 0
		) {
			return null;
		}
		return {
			left: fallback.left,
			top: fallback.top,
			width: fallback.width,
			height: fallback.height,
		};
	}

	const doc = el.ownerDocument;
	const win = doc?.defaultView;
	const body = doc?.body ?? null;
	const docEl = doc?.documentElement ?? null;
	let left = el.clientLeft || 0;
	let top = el.clientTop || 0;
	let cur: HTMLElement | null = el;
	let isFixed = false;
	let guard = 0;

	while (cur && guard < 64) {
		guard += 1;
		left += cur.offsetLeft || 0;
		top += cur.offsetTop || 0;
		const op: HTMLElement | null = (cur.offsetParent as HTMLElement | null) ?? null;

		if (op) {
			let p: HTMLElement | null = cur.parentElement;
			while (p && p !== op && p !== body && p !== docEl) {
				left -= p.scrollLeft || 0;
				top -= p.scrollTop || 0;
				p = p.parentElement;
			}
			if (op !== body && op !== docEl) {
				left += (op.clientLeft || 0) - (op.scrollLeft || 0);
				top += (op.clientTop || 0) - (op.scrollTop || 0);
			}
		} else if (win && typeof win.getComputedStyle === "function") {
			try {
				if (win.getComputedStyle(cur).position === "fixed") {
					isFixed = true;
				}
			} catch {
				// Ignore getComputedStyle errors on detached nodes.
			}
		}
		cur = op;
	}

	if (!isFixed && win) {
		left -= win.scrollX || 0;
		top -= win.scrollY || 0;
	}

	if (!Number.isFinite(left) || !Number.isFinite(top)) {
		return null;
	}
	return { left, top, width, height };
}

export function padClientRect(
	rect: { left: number; top: number; width: number; height: number } | null | undefined,
	pad = 4,
): Live2DClientRect | null {
	if (!rect) {
		return null;
	}
	const { left, top, width, height } = rect;
	if (
		!Number.isFinite(left) ||
		!Number.isFinite(top) ||
		!Number.isFinite(width) ||
		!Number.isFinite(height) ||
		width <= 0 ||
		height <= 0
	) {
		return null;
	}
	const safePad = Number.isFinite(pad) && pad >= 0 ? pad : 0;
	return {
		x: Math.floor(Math.max(0, left - safePad)),
		y: Math.floor(Math.max(0, top - safePad)),
		w: Math.ceil(width + safePad * 2),
		h: Math.ceil(height + safePad * 2),
	};
}

export function isValidClientRect(
	rect: Live2DClientRect | null | undefined,
): rect is Live2DClientRect {
	return (
		rect != null &&
		Number.isFinite(rect.x) &&
		Number.isFinite(rect.y) &&
		Number.isFinite(rect.w) &&
		Number.isFinite(rect.h) &&
		rect.w > 0 &&
		rect.h > 0
	);
}

/**
 * Pure desktop-pet interactive hit-rect aggregator.
 */
export function buildPetInteractiveRects(input: PetInteractiveRectsInput): Live2DClientRect[] {
	const vpW =
		Number.isFinite(input.viewportWidth) && input.viewportWidth > 0
			? Math.ceil(input.viewportWidth)
			: 460;
	const vpH =
		Number.isFinite(input.viewportHeight) && input.viewportHeight > 0
			? Math.ceil(input.viewportHeight)
			: 620;

	if (input.captureFullViewport) {
		return [{ x: 0, y: 0, w: vpW, h: vpH }];
	}

	const rects: Live2DClientRect[] = [];
	let bodyRect: Live2DClientRect | null = null;

	if (input.live2dPhase === "ready" && isValidClientRect(input.modelRect)) {
		bodyRect = {
			x: Math.floor(Math.max(0, input.modelRect.x)),
			y: Math.floor(Math.max(0, input.modelRect.y)),
			w: Math.ceil(input.modelRect.w),
			h: Math.ceil(input.modelRect.h),
		};
		rects.push(bodyRect);
	} else if (input.live2dPhase === "error") {
		if (isValidClientRect(input.errorCardRect)) {
			rects.push(input.errorCardRect);
		}
	} else {
		bodyRect = {
			x: Math.floor(vpW * 0.22),
			y: Math.floor(vpH * 0.3),
			w: Math.ceil(vpW * 0.56),
			h: Math.ceil(vpH * 0.67),
		};
		rects.push(bodyRect);
	}

	if (isValidClientRect(input.topBannerRect)) {
		rects.push(input.topBannerRect);
		const lowerAnchor = isValidClientRect(input.bubbleRect) ? input.bubbleRect : bodyRect;
		if (lowerAnchor) {
			const bannerBottom = input.topBannerRect.y + input.topBannerRect.h;
			if (lowerAnchor.y > bannerBottom && lowerAnchor.y - bannerBottom <= 48) {
				const left = Math.max(0, Math.min(input.topBannerRect.x, lowerAnchor.x));
				const right = Math.max(
					input.topBannerRect.x + input.topBannerRect.w,
					lowerAnchor.x + lowerAnchor.w,
				);
				rects.push({
					x: Math.floor(left),
					y: Math.floor(bannerBottom - 2),
					w: Math.ceil(right - left),
					h: Math.ceil(lowerAnchor.y - bannerBottom + 4),
				});
			}
		}
	}
	if (isValidClientRect(input.bubbleRect)) {
		rects.push(input.bubbleRect);
		if (bodyRect) {
			const bubbleBottom = input.bubbleRect.y + input.bubbleRect.h;
			if (bodyRect.y > bubbleBottom && bodyRect.y - bubbleBottom <= 96) {
				const left = Math.max(0, Math.min(input.bubbleRect.x, bodyRect.x));
				const right = Math.max(input.bubbleRect.x + input.bubbleRect.w, bodyRect.x + bodyRect.w);
				rects.push({
					x: Math.floor(left),
					y: Math.floor(bubbleBottom - 2),
					w: Math.ceil(right - left),
					h: Math.ceil(bodyRect.y - bubbleBottom + 6),
				});
			}
		}
	}
	if (isValidClientRect(input.chatBarRect)) {
		rects.push(input.chatBarRect);
	}
	if (isValidClientRect(input.controlsRailRect)) {
		const rr = input.controlsRailRect;
		if (bodyRect) {
			const railIsLeft = rr.x + rr.w * 0.5 < bodyRect.x + bodyRect.w * 0.5;
			const bridgeLeft = railIsLeft
				? Math.floor(Math.max(0, Math.min(rr.x, bodyRect.x)))
				: Math.floor(Math.max(0, Math.min(rr.x, bodyRect.x + bodyRect.w - 8)));
			const bridgeRight = railIsLeft
				? Math.ceil(Math.max(rr.x + rr.w, bodyRect.x + 8))
				: Math.ceil(Math.max(rr.x + rr.w, bodyRect.x + bodyRect.w));
			const bridgeTop = Math.floor(Math.max(0, Math.min(rr.y, bodyRect.y)));
			const bottomEdge = Math.max(rr.y + rr.h, Math.min(bodyRect.y + bodyRect.h, rr.y + rr.h + 16));
			rects.push({
				x: bridgeLeft,
				y: bridgeTop,
				w: Math.ceil(Math.max(rr.w, bridgeRight - bridgeLeft)),
				h: Math.ceil(Math.max(rr.h, bottomEdge - bridgeTop)),
			});
		} else {
			rects.push(rr);
		}
	}

	return rects;
}
