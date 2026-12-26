import type {
	PetAnimationKind,
	PetAnimationPlacement,
	PetAnimationView,
	PetMotionStyle,
	PetStageEffect,
} from "@muxiaokui/shared";

export const ANIMATION_MOTION_STYLE_OPTIONS: readonly { value: PetMotionStyle; label: string }[] = [
	{ value: "none", label: "静止不动" },
	{ value: "float", label: "上下轻飘" },
	{ value: "orbit", label: "绕头转圈" },
	{ value: "shake", label: "微微抖动" },
	{ value: "pop", label: "轻快弹跳" },
];

export const KIND_LABELS: Record<PetAnimationKind, string> = {
	live2d_performance: "Live2D 演出",
	pose_override: "2D 整身演出",
	prop_overlay: "特效贴纸",
};

export const MAX_FRAMES = 32;

export function formatMotionStyleLabel(style: PetMotionStyle | undefined): string {
	return ANIMATION_MOTION_STYLE_OPTIONS.find((opt) => opt.value === style)?.label ?? "静止不动";
}

export function sortFilesByName(files: readonly File[]): File[] {
	return [...files].sort((a, b) =>
		a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: "base" }),
	);
}

export function isSupportedAnimationFile(file: File): boolean {
	const lower = file.name.toLowerCase();
	return (
		lower.endsWith(".png") ||
		lower.endsWith(".webp") ||
		lower.endsWith(".gif") ||
		lower.endsWith(".webm")
	);
}

export function hasInvalidMixedVideoUpload(files: readonly File[]): boolean {
	const hasVideo = files.some((f) => f.name.toLowerCase().endsWith(".webm"));
	return hasVideo && files.length > 1;
}

export function placementEquals(a: PetAnimationPlacement, b: PetAnimationPlacement): boolean {
	return (
		Math.abs(a.offsetX - b.offsetX) < 0.001 &&
		Math.abs(a.offsetY - b.offsetY) < 0.001 &&
		Math.abs(a.scale - b.scale) < 0.001 &&
		Math.abs(a.rotation - b.rotation) < 0.01 &&
		(a.motionStyle ?? "none") === (b.motionStyle ?? "none")
	);
}

export type AnimationLiveDraftPatch = Partial<{
	kind: PetAnimationKind;
	fps: number;
	loop: boolean;
	fadeMs: number;
	placement: PetAnimationPlacement;
	stageEffect: PetStageEffect;
	propOverlayIds: string[];
}>;

export interface AnimationLiveDraftState {
	kind: PetAnimationKind;
	fps: number;
	loop: boolean;
	fadeMs: number;
	placement: PetAnimationPlacement;
	stageEffect: PetStageEffect;
	propOverlayIds: string[];
}

export function buildLiveDraftAnimation(
	base: PetAnimationView,
	patch: AnimationLiveDraftPatch,
	state: AnimationLiveDraftState,
): PetAnimationView {
	return {
		...base,
		kind: patch.kind ?? state.kind,
		fps: patch.fps ?? state.fps,
		loop: patch.loop ?? state.loop,
		fadeMs: patch.fadeMs ?? state.fadeMs,
		placement: patch.placement ?? state.placement,
		stageEffect: patch.stageEffect ?? state.stageEffect,
		propOverlayIds: patch.propOverlayIds ?? state.propOverlayIds,
	};
}
