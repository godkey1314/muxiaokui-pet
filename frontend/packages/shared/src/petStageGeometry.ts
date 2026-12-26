import {
	type Live2DHeadTransform,
	PET_ASSET_OFFSET_MAX,
	PET_ASSET_OFFSET_MIN,
	PET_ASSET_ROTATION_MAX,
	PET_ASSET_ROTATION_MIN,
	PET_ASSET_SCALE_MAX,
	PET_ASSET_SCALE_MIN,
	clampPetAssetNum,
	normalizeFiniteOrDefault,
	safeFiniteNum,
} from "./petHeadFollow.ts";
import type { Live2DDisplayConfig, PetAnimationPlacement, PetMotionStyle } from "./protocol.ts";

export const PET_ANIMATION_FPS_MIN = 0.5;
export const PET_ANIMATION_FPS_MAX = 60;
export const PET_ANIMATION_FADE_MIN = 0;
export const PET_ANIMATION_FADE_MAX = 3000;
export const DEFAULT_PET_ANIMATION_FADE_MS = 220;

export const DEFAULT_PET_ANIMATION_PLACEMENT: PetAnimationPlacement = {
	offsetX: 0,
	offsetY: 0,
	scale: 1,
	rotation: 0,
	motionStyle: "none",
};

const VALID_PET_MOTION_STYLES = new Set<PetMotionStyle>(["none", "float", "orbit", "shake", "pop"]);

export function normalizePetAnimationPlacement(
	raw?: Partial<PetAnimationPlacement> | null,
): PetAnimationPlacement {
	const motionStyle: PetMotionStyle =
		raw?.motionStyle != null && VALID_PET_MOTION_STYLES.has(raw.motionStyle)
			? raw.motionStyle
			: "none";
	return {
		offsetX: normalizeFiniteOrDefault(
			raw?.offsetX,
			PET_ASSET_OFFSET_MIN,
			PET_ASSET_OFFSET_MAX,
			DEFAULT_PET_ANIMATION_PLACEMENT.offsetX,
		),
		offsetY: normalizeFiniteOrDefault(
			raw?.offsetY,
			PET_ASSET_OFFSET_MIN,
			PET_ASSET_OFFSET_MAX,
			DEFAULT_PET_ANIMATION_PLACEMENT.offsetY,
		),
		scale: normalizeFiniteOrDefault(
			raw?.scale,
			PET_ASSET_SCALE_MIN,
			PET_ASSET_SCALE_MAX,
			DEFAULT_PET_ANIMATION_PLACEMENT.scale,
		),
		rotation: normalizeFiniteOrDefault(
			raw?.rotation,
			PET_ASSET_ROTATION_MIN,
			PET_ASSET_ROTATION_MAX,
			DEFAULT_PET_ANIMATION_PLACEMENT.rotation,
		),
		motionStyle,
	};
}

/**
 * Computes the active zero-based frame index for a sprite sequence animation.
 * Returns -1 when `frameCount <= 0`, clamps negative `elapsedMs` to 0, and holds
 * the final frame when `loop` is false.
 */
export function computeFrameIndex(
	elapsedMs: number,
	frameCount: number,
	fps: number,
	loop: boolean,
): number {
	if (!Number.isFinite(frameCount)) {
		return -1;
	}
	const count = Math.floor(frameCount);
	if (count <= 0) {
		return -1;
	}
	if (count === 1) {
		return 0;
	}
	if (!Number.isFinite(elapsedMs) || elapsedMs <= 0) {
		return 0;
	}
	const safeFps = Number.isFinite(fps) && fps > 0 ? fps : 0;
	if (safeFps === 0) {
		return 0;
	}
	const rawIndex = Math.floor((elapsedMs * safeFps) / 1000);
	if (loop) {
		return rawIndex % count;
	}
	return Math.min(count - 1, rawIndex);
}

/**
 * Clamps pose-override cross-fade duration into [0, 3000] ms, defaulting non-finite or
 * omitted values to 220 ms so Player and Studio overlays share identical transition timing.
 */
export function clampAnimationFadeMs(fadeMs: number | undefined): number {
	if (fadeMs == null || !Number.isFinite(fadeMs)) {
		return DEFAULT_PET_ANIMATION_FADE_MS;
	}
	return clampPetAssetNum(Math.round(fadeMs), PET_ANIMATION_FADE_MIN, PET_ANIMATION_FADE_MAX);
}

/**
 * Resolves a `PetMotionStyle` enum to its CSS `animation` shorthand string (or empty string for "none").
 * Accepts an optional keyframe name prefix (defaults to `"pet-prop"`) so Player and Studio stay pure TS.
 */
export function resolvePetMotionStyleCss(
	style: PetMotionStyle | undefined,
	keyframePrefix = "pet-prop",
): string {
	const prefix = keyframePrefix.trim() || "pet-prop";
	switch (style) {
		case "float":
			return `${prefix}-float 2.6s ease-in-out infinite`;
		case "orbit":
			return `${prefix}-orbit 3.2s linear infinite`;
		case "shake":
			return `${prefix}-shake 0.55s ease-in-out infinite`;
		case "pop":
			return `${prefix}-pop 1.15s ease-in-out infinite`;
		default:
			return "";
	}
}

export interface StageOverlayFrame {
	scale: number;
	translateXPct: number;
	translateYPct: number;
	cssTransform: string;
}

export interface PetOverlayTransform {
	x: number;
	y: number;
	size: number;
	rotationDeg: number;
	cssTransform: string;
}

// Built-in 768x768 full-body pose sprites occupy ~88% of canvas height while Live2D visible height
// occupies ~95% of headHeight (and default pose placement.scale is 0.94): 1.13 aligns pose & Live2D 1:1.
const POSE_OVERLAY_BASE_SIZE_RATIO = 1.13;
const PROP_OVERLAY_OFFSET_RATIO = 1.15;

/**
 * Computes exact pixel position and square box size for a cross-pose override animation
 * directly anchored to the live rendered Live2D model transform (`centerX`, `centerY`,
 * `headWidth`, `headHeight`), keeping pose size locked 1:1 with the character across
 * Player and Studio at every display scale and offset.
 */
export function computePoseOverlayTransform(
	placement: Partial<PetAnimationPlacement> | null | undefined,
	head: Live2DHeadTransform,
): PetOverlayTransform {
	const norm = normalizePetAnimationPlacement(placement);
	const centerX = safeFiniteNum(head.centerX);
	const centerY = safeFiniteNum(head.centerY);
	const refSize = Math.max(
		Math.max(0, safeFiniteNum(head.headWidth)),
		Math.max(0, safeFiniteNum(head.headHeight)),
	);
	const x = centerX + norm.offsetX * refSize * 0.5;
	const y = centerY + norm.offsetY * refSize * 0.5;
	const size = refSize * POSE_OVERLAY_BASE_SIZE_RATIO * norm.scale;
	const cleanX = x === 0 ? 0 : x;
	const cleanY = y === 0 ? 0 : y;
	const cleanRot = norm.rotation === 0 ? 0 : norm.rotation;
	const cssTransform = `translate3d(${cleanX.toFixed(2)}px, ${cleanY.toFixed(2)}px, 0) translate(-50%, -50%) rotate(${cleanRot.toFixed(2)}deg)`;
	return {
		x: cleanX,
		y: cleanY,
		size,
		rotationDeg: cleanRot,
		cssTransform,
	};
}

/**
 * Computes exact pixel position and square box size for a floating prop overlay directly
 * from the rendered Live2D model dimensions so props never get double-scaled or pulled
 * onto the character's face when the pet is scaled down.
 */
export function computePropOverlayTransform(
	placement: Partial<PetAnimationPlacement> | null | undefined,
	head: Live2DHeadTransform,
): PetOverlayTransform {
	const norm = normalizePetAnimationPlacement(placement);
	const centerX = safeFiniteNum(head.centerX);
	const centerY = safeFiniteNum(head.centerY);
	const refSize = Math.max(
		Math.max(0, safeFiniteNum(head.headWidth)),
		Math.max(0, safeFiniteNum(head.headHeight)),
	);
	const x = centerX + norm.offsetX * refSize * PROP_OVERLAY_OFFSET_RATIO;
	const y = centerY + norm.offsetY * refSize * PROP_OVERLAY_OFFSET_RATIO;
	const size = refSize * norm.scale;
	const cleanX = x === 0 ? 0 : x;
	const cleanY = y === 0 ? 0 : y;
	const cleanRot = norm.rotation === 0 ? 0 : norm.rotation;
	const cssTransform = `translate3d(${cleanX.toFixed(2)}px, ${cleanY.toFixed(2)}px, 0) translate(-50%, -50%) rotate(${cleanRot.toFixed(2)}deg)`;
	return {
		x: cleanX,
		y: cleanY,
		size,
		rotationDeg: cleanRot,
		cssTransform,
	};
}

/**
 * Computes the shared CSS transform applied to cross-pose override animations and floating
 * prop overlays as a fallback before Live2D head metrics become available.
 * At default framing `(1, 0, 0)` this produces an exact identity transform.
 */
export function computeStageOverlayFrame(
	display?: Partial<Live2DDisplayConfig> | null,
): StageOverlayFrame {
	const rawScale = display?.scale;
	const scale =
		rawScale != null && Number.isFinite(rawScale) ? clampPetAssetNum(rawScale, 0.25, 3.0) : 1;
	const rawOx = display?.offsetX;
	const offsetX = rawOx != null && Number.isFinite(rawOx) ? clampPetAssetNum(rawOx, -1, 1) : 0;
	const rawOy = display?.offsetY;
	const offsetY = rawOy != null && Number.isFinite(rawOy) ? clampPetAssetNum(rawOy, -1, 1) : 0;

	const translateXPct = offsetX * 50 === 0 ? 0 : offsetX * 50;
	const translateYPct = offsetY * 50 === 0 ? 0 : offsetY * 50;
	const cssTransform = `translate3d(${translateXPct.toFixed(3)}%, ${translateYPct.toFixed(3)}%, 0) scale(${scale.toFixed(4)})`;
	return {
		scale,
		translateXPct,
		translateYPct,
		cssTransform,
	};
}

/**
 * Identifies whether a pet animation frame represents a looping transparent video clip
 * (e.g. WebM VP8/VP9 with alpha channel) rather than a raster image frame.
 */
export function isVideoFrameMime(mimeType?: string | null, filename?: string | null): boolean {
	const mime = mimeType?.trim().toLowerCase() ?? "";
	if (mime.startsWith("video/")) {
		return true;
	}
	const name = filename?.trim().toLowerCase() ?? "";
	return name.endsWith(".webm");
}
