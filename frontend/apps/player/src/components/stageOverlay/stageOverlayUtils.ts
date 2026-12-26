import {
	type Live2DHeadTransform,
	type PetAnimationView,
	type PetMotionStyle,
	resolvePetMotionStyleCss,
} from "@muxiaokui/shared";
import type { CSSProperties } from "react";

export type PlayerHeadTransformSubscriber = (
	listener: (transform: Live2DHeadTransform | null) => void,
) => () => void;

export type BuiltinPropKind =
	| "angry_vein"
	| "dizzy_stars"
	| "butterfly"
	| "drool"
	| "heart"
	| "sparkle"
	| "hula_hoop"
	| "kite";

export interface PosePlaybackPlan {
	effectivePoseFps: number;
	lowFrameBoostMotionStyle: CSSProperties | null;
	videoPlaybackRate: number;
}

export function toMotionCss(style: PetMotionStyle | undefined): CSSProperties {
	const anim = resolvePetMotionStyleCss(style, "pet-prop");
	return anim ? { animation: anim } : {};
}

export function resolveBuiltinPropKind(rawId: string): BuiltinPropKind | null {
	const id = rawId.trim().toLowerCase();
	if (!id) {
		return null;
	}
	if (id.includes("angry") || id.includes("vein") || id.includes("pout") || id.includes("mad")) {
		return "angry_vein";
	}
	if (id.includes("dizzy") || id.includes("star") || id.includes("spin")) {
		return "dizzy_stars";
	}
	if (id.includes("butterfly") || id.includes("butter")) {
		return "butterfly";
	}
	if (id.includes("drool") || id.includes("goofy")) {
		return "drool";
	}
	if (id.includes("hula") || id.includes("hoop")) {
		return "hula_hoop";
	}
	if (id.includes("kite")) {
		return "kite";
	}
	if (id.includes("heart") || id.includes("love")) {
		return "heart";
	}
	if (id.includes("sparkle") || id.includes("shine") || id.includes("happy")) {
		return "sparkle";
	}
	return null;
}

export function hasValidHeadBox(head: Live2DHeadTransform | null): head is Live2DHeadTransform {
	return (
		head !== null &&
		Number.isFinite(head.centerX) &&
		Number.isFinite(head.centerY) &&
		Number.isFinite(head.headWidth) &&
		Number.isFinite(head.headHeight) &&
		head.headWidth > 0 &&
		head.headHeight > 0
	);
}

export function isSameLayoutHeadBox(
	prev: Live2DHeadTransform | null,
	head: Live2DHeadTransform,
): boolean {
	return Boolean(
		prev &&
			Math.abs(prev.centerX - head.centerX) < 0.5 &&
			Math.abs(prev.centerY - head.centerY) < 0.5 &&
			Math.abs(prev.headWidth - head.headWidth) < 0.5 &&
			Math.abs(prev.headHeight - head.headHeight) < 0.5,
	);
}

export function computePosePlaybackPlan(
	pose: Pick<PetAnimationView, "fps"> & { frameCount: number; isVideo: boolean },
	poseFpsOverride: number | null | undefined,
): PosePlaybackPlan {
	const hasValidOverride =
		poseFpsOverride != null && Number.isFinite(poseFpsOverride) && poseFpsOverride > 0;
	const rawPoseFps = hasValidOverride
		? poseFpsOverride
		: Number.isFinite(pose.fps) && pose.fps > 0
			? pose.fps
			: 8;
	// Low-frame sprite sheets (2-3 frames, e.g. builtin hula hoop) strobe harshly above ~8.5-12 FPS.
	// Cap frame swaps cleanly and add smooth rhythmic sway so rapid tapping feels lively instead of flickery.
	const lowFrameSprite = !pose.isVideo && pose.frameCount > 1 && pose.frameCount <= 3;
	const effectivePoseFps = lowFrameSprite
		? Math.min(rawPoseFps, pose.frameCount === 2 ? 8.5 : 12)
		: rawPoseFps;
	const baseAnimFps = pose.fps > 0 ? pose.fps : 4.5;
	const lowFrameBoostRatio =
		lowFrameSprite && poseFpsOverride != null && Number.isFinite(poseFpsOverride)
			? Math.max(0, Math.min(1, (poseFpsOverride - baseAnimFps) / Math.max(2, baseAnimFps)))
			: 0;
	const lowFrameBoostMotionStyle: CSSProperties | null =
		lowFrameBoostRatio > 0.12
			? {
					animation: `pet-prop-shake ${(0.52 - lowFrameBoostRatio * 0.22).toFixed(2)}s ease-in-out infinite`,
				}
			: null;
	const baseVideoFps = pose.fps > 0 ? pose.fps : 10;
	const videoPlaybackRate = hasValidOverride
		? Math.max(0.35, Math.min(4.0, poseFpsOverride / baseVideoFps))
		: 1;
	return {
		effectivePoseFps,
		lowFrameBoostMotionStyle,
		videoPlaybackRate,
	};
}
