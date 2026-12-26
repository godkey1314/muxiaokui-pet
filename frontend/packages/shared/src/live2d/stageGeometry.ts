import type { Live2DDisplayConfig } from "../protocol.ts";

export const LIVE2D_SCALE_MIN = 0.25;
export const LIVE2D_SCALE_MAX = 3.0;
export const LIVE2D_OFFSET_MIN = -1.0;
export const LIVE2D_OFFSET_MAX = 1.0;

export const PET_REFERENCE_STAGE_WIDTH = 460;
export const PET_REFERENCE_STAGE_HEIGHT = 544;
export const PET_STAGE_HEADROOM_PX = 76;
export const PET_STAGE_MIN_WIDTH = 460;
export const PET_STAGE_MAX_WIDTH = 760;
export const PET_STAGE_MIN_HEIGHT = 620;
export const PET_STAGE_MAX_HEIGHT = 880;
export const PET_ORBS_GAP_PX = 12;
export const PET_SIDE_PANEL_GAP_PX = 14;

export interface Live2DClientRect {
	x: number;
	y: number;
	w: number;
	h: number;
}

export interface Live2DVisibleFraction {
	left: number;
	top: number;
	right: number;
	bottom: number;
}

export const DEFAULT_MODEL_VISIBLE_FRACTION: Live2DVisibleFraction = {
	left: 0.04,
	top: 0.03,
	right: 0.96,
	bottom: 0.98,
};

export interface VisibleFractionModelLike {
	width?: number;
	height?: number;
	originalWidth?: number;
	originalHeight?: number;
	localTransform?: {
		a: number;
		b: number;
		c: number;
		d: number;
		tx: number;
		ty: number;
	} | null;
	getDrawableVertices?: (drawIndex: number) => Float32Array | number[] | undefined;
	coreModel?: {
		update?: () => void;
		getDrawableCount?: () => number;
		getDrawableOpacity?: (index: number) => number;
		getDrawableDynamicFlagIsVisible?: (index: number) => boolean;
		getDrawableVertexIndexCount?: (index: number) => number;
	} | null;
}

export const DEFAULT_LIVE2D_DISPLAY: Live2DDisplayConfig = {
	scale: 1,
	offsetX: 0,
	offsetY: 0,
};

export function clamp(value: number, min: number, max: number): number {
	return Math.max(min, Math.min(max, value));
}

export function normalizeLive2DDisplay(
	raw?: Partial<Live2DDisplayConfig> | null,
): Live2DDisplayConfig {
	const scale =
		raw?.scale != null && Number.isFinite(raw.scale)
			? clamp(raw.scale, LIVE2D_SCALE_MIN, LIVE2D_SCALE_MAX)
			: DEFAULT_LIVE2D_DISPLAY.scale;
	const offsetX =
		raw?.offsetX != null && Number.isFinite(raw.offsetX)
			? clamp(raw.offsetX, LIVE2D_OFFSET_MIN, LIVE2D_OFFSET_MAX)
			: DEFAULT_LIVE2D_DISPLAY.offsetX;
	const offsetY =
		raw?.offsetY != null && Number.isFinite(raw.offsetY)
			? clamp(raw.offsetY, LIVE2D_OFFSET_MIN, LIVE2D_OFFSET_MAX)
			: DEFAULT_LIVE2D_DISPLAY.offsetY;
	return { scale, offsetX, offsetY };
}

export interface Live2DLayoutResult {
	scale: number;
	x: number;
	y: number;
}

/**
 * Normalizes a partial visible-fraction bounding box inside [0, 1] x [0, 1],
 * falling back to DEFAULT_MODEL_VISIBLE_FRACTION when invalid or degenerate (< 15% span).
 */
export function normalizeVisibleFraction(
	raw?: Partial<Live2DVisibleFraction> | null,
): Live2DVisibleFraction {
	if (!raw) {
		return { ...DEFAULT_MODEL_VISIBLE_FRACTION };
	}
	const { left, top, right, bottom } = raw;
	if (
		typeof left !== "number" ||
		typeof top !== "number" ||
		typeof right !== "number" ||
		typeof bottom !== "number" ||
		!Number.isFinite(left) ||
		!Number.isFinite(top) ||
		!Number.isFinite(right) ||
		!Number.isFinite(bottom)
	) {
		return { ...DEFAULT_MODEL_VISIBLE_FRACTION };
	}
	const cl = clamp(left, 0, 1);
	const ct = clamp(top, 0, 1);
	const cr = clamp(right, 0, 1);
	const cb = clamp(bottom, 0, 1);
	if (cr - cl < 0.15 || cb - ct < 0.15) {
		return { ...DEFAULT_MODEL_VISIBLE_FRACTION };
	}
	return { left: cl, top: ct, right: cr, bottom: cb };
}

/**
 * Extracts the normalized [0, 1] visible character silhouette fraction from a loaded Cubism 4
 * internal model by scanning all currently visible opaque drawable vertices transformed into
 * model-local canvas space. Falls back cleanly to DEFAULT_MODEL_VISIBLE_FRACTION on missing APIs
 * or degenerate models.
 */
export function extractModelVisibleFraction(
	internalModel: VisibleFractionModelLike | null | undefined,
): Live2DVisibleFraction {
	const core = internalModel?.coreModel;
	if (
		!internalModel ||
		!core ||
		typeof core.getDrawableCount !== "function" ||
		typeof internalModel.getDrawableVertices !== "function"
	) {
		return { ...DEFAULT_MODEL_VISIBLE_FRACTION };
	}

	const hasScaledSize =
		internalModel.width != null &&
		Number.isFinite(internalModel.width) &&
		internalModel.width > 0 &&
		internalModel.height != null &&
		Number.isFinite(internalModel.height) &&
		internalModel.height > 0;
	const targetW = hasScaledSize
		? (internalModel.width as number)
		: internalModel.originalWidth &&
				Number.isFinite(internalModel.originalWidth) &&
				internalModel.originalWidth > 0
			? internalModel.originalWidth
			: 0;
	const targetH = hasScaledSize
		? (internalModel.height as number)
		: internalModel.originalHeight &&
				Number.isFinite(internalModel.originalHeight) &&
				internalModel.originalHeight > 0
			? internalModel.originalHeight
			: 0;
	if (targetW <= 0 || targetH <= 0) {
		return { ...DEFAULT_MODEL_VISIBLE_FRACTION };
	}

	let drawableCount = 0;
	try {
		drawableCount = core.getDrawableCount();
	} catch {
		return { ...DEFAULT_MODEL_VISIBLE_FRACTION };
	}
	if (!Number.isFinite(drawableCount) || drawableCount <= 0) {
		return { ...DEFAULT_MODEL_VISIBLE_FRACTION };
	}

	const tf = internalModel.localTransform;
	const hasTransform =
		hasScaledSize &&
		tf != null &&
		Number.isFinite(tf.a) &&
		Number.isFinite(tf.b) &&
		Number.isFinite(tf.c) &&
		Number.isFinite(tf.d) &&
		Number.isFinite(tf.tx) &&
		Number.isFinite(tf.ty);

	let minX = Number.POSITIVE_INFINITY;
	let minY = Number.POSITIVE_INFINITY;
	let maxX = Number.NEGATIVE_INFINITY;
	let maxY = Number.NEGATIVE_INFINITY;
	let foundAny = false;

	for (let i = 0; i < drawableCount; i++) {
		try {
			if (typeof core.getDrawableOpacity === "function") {
				const opacity = core.getDrawableOpacity(i);
				if (!Number.isFinite(opacity) || opacity <= 0.05) {
					continue;
				}
			}
			if (typeof core.getDrawableDynamicFlagIsVisible === "function") {
				if (!core.getDrawableDynamicFlagIsVisible(i)) {
					continue;
				}
			}
			if (typeof core.getDrawableVertexIndexCount === "function") {
				const indexCount = core.getDrawableVertexIndexCount(i);
				if (!Number.isFinite(indexCount) || indexCount <= 0) {
					continue;
				}
			}
			const verts = internalModel.getDrawableVertices(i);
			if (!verts || verts.length < 2) {
				continue;
			}
			for (let j = 0; j + 1 < verts.length; j += 2) {
				const vx = verts[j];
				const vy = verts[j + 1];
				if (vx === undefined || vy === undefined || !Number.isFinite(vx) || !Number.isFinite(vy)) {
					continue;
				}
				const x = hasTransform ? tf.a * vx + tf.c * vy + tf.tx : vx;
				const y = hasTransform ? tf.b * vx + tf.d * vy + tf.ty : vy;
				if (!Number.isFinite(x) || !Number.isFinite(y)) {
					continue;
				}
				if (x < minX) minX = x;
				if (y < minY) minY = y;
				if (x > maxX) maxX = x;
				if (y > maxY) maxY = y;
				foundAny = true;
			}
		} catch {
			// Skip unreadable drawable safely and continue scanning remaining meshes.
		}
	}

	if (!foundAny) {
		return { ...DEFAULT_MODEL_VISIBLE_FRACTION };
	}

	return normalizeVisibleFraction({
		left: minX / targetW,
		top: minY / targetH,
		right: maxX / targetW,
		bottom: maxY / targetH,
	});
}

export function computeLive2DLayout(params: {
	stageWidth: number;
	stageHeight: number;
	modelWidth: number;
	modelHeight: number;
	display?: Partial<Live2DDisplayConfig> | null;
	fillRatio?: number;
	referenceStageWidth?: number;
	referenceStageHeight?: number;
}): Live2DLayoutResult {
	const stageW =
		Number.isFinite(params.stageWidth) && params.stageWidth > 0 ? params.stageWidth : 1;
	const stageH =
		Number.isFinite(params.stageHeight) && params.stageHeight > 0 ? params.stageHeight : 1;
	const refW =
		params.referenceStageWidth != null &&
		Number.isFinite(params.referenceStageWidth) &&
		params.referenceStageWidth > 0
			? params.referenceStageWidth
			: stageW;
	const refH =
		params.referenceStageHeight != null &&
		Number.isFinite(params.referenceStageHeight) &&
		params.referenceStageHeight > 0
			? params.referenceStageHeight
			: stageH;
	const modelW =
		Number.isFinite(params.modelWidth) && params.modelWidth > 0 ? params.modelWidth : 1000;
	const modelH =
		Number.isFinite(params.modelHeight) && params.modelHeight > 0 ? params.modelHeight : 1000;
	const fill =
		params.fillRatio != null && Number.isFinite(params.fillRatio)
			? clamp(params.fillRatio, 0.2, 1.5)
			: 0.9;
	const display = normalizeLive2DDisplay(params.display);

	const fitScale = Math.min((refH * fill) / modelH, (refW * 0.92) / modelW);
	const scale = Math.max(0.01, fitScale * display.scale);
	const x = stageW * 0.5 + display.offsetX * refW * 0.5;
	const y = stageH * 0.5 + display.offsetY * refH * 0.5;
	return { scale, x, y };
}

export interface ModelBoundsParams {
	stageWidth: number;
	stageHeight: number;
	modelWidth: number;
	modelHeight: number;
	display: Partial<Live2DDisplayConfig> | null | undefined;
	fillRatio?: number;
	offsetLeft?: number;
	offsetTop?: number;
	referenceStageWidth?: number;
	referenceStageHeight?: number;
	visibleFraction?: Partial<Live2DVisibleFraction> | null;
}

export function computeModelVisualRect(params: ModelBoundsParams): Live2DClientRect | null {
	const offsetLeft = params.offsetLeft ?? 0;
	const offsetTop = params.offsetTop ?? 0;
	if (
		!Number.isFinite(params.stageWidth) ||
		!Number.isFinite(params.stageHeight) ||
		!Number.isFinite(params.modelWidth) ||
		!Number.isFinite(params.modelHeight) ||
		!Number.isFinite(offsetLeft) ||
		!Number.isFinite(offsetTop) ||
		params.stageWidth <= 0 ||
		params.stageHeight <= 0 ||
		params.modelWidth <= 0 ||
		params.modelHeight <= 0
	) {
		return null;
	}
	const layout = computeLive2DLayout(params);
	const renderedW = params.modelWidth * layout.scale;
	const renderedH = params.modelHeight * layout.scale;
	const frac = normalizeVisibleFraction(params.visibleFraction);
	const left = offsetLeft + layout.x + (frac.left - 0.5) * renderedW;
	const right = offsetLeft + layout.x + (frac.right - 0.5) * renderedW;
	const top = offsetTop + layout.y + (frac.top - 0.5) * renderedH;
	const bottom = offsetTop + layout.y + (frac.bottom - 0.5) * renderedH;
	const clampedLeft = Math.max(offsetLeft, left);
	const clampedTop = Math.max(offsetTop, top);
	const clampedRight = Math.min(offsetLeft + params.stageWidth, right);
	const clampedBottom = Math.min(offsetTop + params.stageHeight, bottom);
	if (
		!Number.isFinite(clampedLeft) ||
		!Number.isFinite(clampedTop) ||
		!Number.isFinite(clampedRight) ||
		!Number.isFinite(clampedBottom) ||
		clampedRight <= clampedLeft ||
		clampedBottom <= clampedTop
	) {
		return null;
	}
	return {
		x: clampedLeft,
		y: clampedTop,
		w: clampedRight - clampedLeft,
		h: clampedBottom - clampedTop,
	};
}

export function computeModelHitRect(params: ModelBoundsParams): Live2DClientRect | null {
	const offsetLeft = params.offsetLeft ?? 0;
	const offsetTop = params.offsetTop ?? 0;
	if (
		!Number.isFinite(params.stageWidth) ||
		!Number.isFinite(params.stageHeight) ||
		!Number.isFinite(params.modelWidth) ||
		!Number.isFinite(params.modelHeight) ||
		!Number.isFinite(offsetLeft) ||
		!Number.isFinite(offsetTop) ||
		params.stageWidth <= 0 ||
		params.stageHeight <= 0 ||
		params.modelWidth <= 0 ||
		params.modelHeight <= 0
	) {
		return null;
	}
	const layout = computeLive2DLayout(params);
	const renderedW = params.modelWidth * layout.scale;
	const renderedH = params.modelHeight * layout.scale;

	let left: number;
	let top: number;
	let w: number;
	let h: number;

	if (params.visibleFraction) {
		const frac = normalizeVisibleFraction(params.visibleFraction);
		const visLeft = offsetLeft + layout.x + (frac.left - 0.5) * renderedW;
		const visTop = offsetTop + layout.y + (frac.top - 0.5) * renderedH;
		const visW = (frac.right - frac.left) * renderedW;
		const visH = (frac.bottom - frac.top) * renderedH;
		const insetX = visW * 0.04;
		const insetY = visH * 0.02;
		w = Math.max(48, visW - insetX * 2);
		h = Math.max(64, visH - insetY * 2);
		left = visLeft + (visW - w) * 0.5;
		top = visTop + (visH - h) * 0.5;
	} else {
		const trimX = renderedW * 0.2;
		const trimTop = renderedH * 0.06;
		const trimBottom = renderedH * 0.02;
		left = offsetLeft + layout.x - renderedW * 0.5 + trimX;
		top = offsetTop + layout.y - renderedH * 0.5 + trimTop;
		w = Math.max(48, renderedW - trimX * 2);
		h = Math.max(64, renderedH - trimTop - trimBottom);
	}

	const clampedLeft = Math.max(offsetLeft, left);
	const clampedTop = Math.max(offsetTop, top);
	const clampedRight = Math.min(offsetLeft + params.stageWidth, left + w);
	const clampedBottom = Math.min(offsetTop + params.stageHeight, top + h);
	if (
		!Number.isFinite(clampedLeft) ||
		!Number.isFinite(clampedTop) ||
		!Number.isFinite(clampedRight) ||
		!Number.isFinite(clampedBottom) ||
		clampedRight <= clampedLeft ||
		clampedBottom <= clampedTop
	) {
		return null;
	}
	return {
		x: clampedLeft,
		y: clampedTop,
		w: clampedRight - clampedLeft,
		h: clampedBottom - clampedTop,
	};
}
