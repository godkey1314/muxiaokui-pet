import {
	PET_ANIMATION_FADE_MAX,
	PET_ANIMATION_FADE_MIN,
	PET_ANIMATION_FPS_MAX,
	PET_ANIMATION_FPS_MIN,
	type PetAnimationKind,
	type PetAnimationPlacement,
	type PetAnimationView,
	type PetLive2DPerformanceSpec,
	type PetStageEffect,
	type StudioApiClient,
	normalizePetAnimationPlacement,
} from "@muxiaokui/shared";
import {
	MAX_FRAMES,
	hasInvalidMixedVideoUpload,
	isSupportedAnimationFile,
	placementEquals,
	sortFilesByName,
} from "../animationPanelUtils.ts";
import type { AnimationFilterKind } from "./AnimationInventoryList";

export interface AnimationEditDraft {
	name: string;
	description: string;
	kind: PetAnimationKind;
	fps: number;
	loop: boolean;
	fadeMs: number;
	placement: PetAnimationPlacement;
	live2d: PetLive2DPerformanceSpec;
	stageEffect: PetStageEffect;
	propOverlayIds: string[];
	mirrorOnMove: boolean;
}

export function createAnimationEditDraft(item: PetAnimationView): AnimationEditDraft {
	return {
		name: item.name,
		description: item.description,
		kind: item.kind,
		fps: Math.max(PET_ANIMATION_FPS_MIN, Math.min(PET_ANIMATION_FPS_MAX, item.fps || 8)),
		loop: item.loop,
		fadeMs: Math.max(
			PET_ANIMATION_FADE_MIN,
			Math.min(PET_ANIMATION_FADE_MAX, Math.round(item.fadeMs ?? 220)),
		),
		placement: normalizePetAnimationPlacement(item.placement),
		live2d: item.live2d ? { ...item.live2d } : {},
		stageEffect: item.stageEffect ?? "none",
		propOverlayIds: item.propOverlayIds ? [...item.propOverlayIds] : [],
		mirrorOnMove: item.mirrorOnMove !== false,
	};
}

export function isAnimationDraftDirty(
	selected: PetAnimationView | null,
	draft: AnimationEditDraft,
): boolean {
	if (!selected) return false;
	const savedStageEffect = selected.stageEffect ?? "none";
	const savedPropsKey = (selected.propOverlayIds ?? []).join(",");
	if (selected.kind === "live2d_performance") {
		const savedL2D = selected.live2d ?? {};
		return (
			draft.name.trim() !== selected.name ||
			draft.description.trim() !== selected.description ||
			(draft.live2d.expression ?? "") !== (savedL2D.expression ?? "") ||
			(draft.live2d.motionGroup ?? "") !== (savedL2D.motionGroup ?? "") ||
			Boolean(draft.live2d.motionLoop) !== Boolean(savedL2D.motionLoop) ||
			draft.stageEffect !== savedStageEffect ||
			draft.propOverlayIds.join(",") !== savedPropsKey
		);
	}
	const savedPlacement = normalizePetAnimationPlacement(selected.placement);
	return (
		draft.name.trim() !== selected.name ||
		draft.description.trim() !== selected.description ||
		draft.kind !== selected.kind ||
		Math.abs(draft.fps - selected.fps) > 0.01 ||
		draft.loop !== selected.loop ||
		Math.round(draft.fadeMs) !== Math.round(selected.fadeMs) ||
		!placementEquals(draft.placement, savedPlacement) ||
		(draft.kind === "pose_override" &&
			(draft.stageEffect !== savedStageEffect ||
				draft.propOverlayIds.join(",") !== savedPropsKey)) ||
		(draft.kind === "pose_override" && draft.mirrorOnMove !== (selected.mirrorOnMove !== false))
	);
}

export function buildAnimationUpdatePayload(
	selected: PetAnimationView,
	draft: AnimationEditDraft,
	trimmedName: string,
): Parameters<StudioApiClient["updateStudioPetAnimation"]>[1] {
	if (selected.kind === "live2d_performance") {
		return {
			name: trimmedName,
			description: draft.description.trim(),
			live2d: draft.live2d,
			stageEffect: draft.stageEffect,
			propOverlayIds: draft.propOverlayIds,
		};
	}
	return {
		name: trimmedName,
		description: draft.description.trim(),
		kind: draft.kind,
		fps: Math.max(PET_ANIMATION_FPS_MIN, Math.min(PET_ANIMATION_FPS_MAX, draft.fps)),
		loop: draft.loop,
		fadeMs: Math.max(
			PET_ANIMATION_FADE_MIN,
			Math.min(PET_ANIMATION_FADE_MAX, Math.round(draft.fadeMs)),
		),
		placement: normalizePetAnimationPlacement(draft.placement),
		...(draft.kind === "pose_override"
			? {
					stageEffect: draft.stageEffect,
					propOverlayIds: draft.propOverlayIds,
					mirrorOnMove: draft.mirrorOnMove,
				}
			: {}),
	};
}

export function countAnimationsByKind(
	animations: readonly PetAnimationView[],
): Record<AnimationFilterKind, number> {
	const counts: Record<AnimationFilterKind, number> = {
		all: animations.length,
		live2d_performance: 0,
		pose_override: 0,
		prop_overlay: 0,
	};
	for (const item of animations) {
		counts[item.kind] = (counts[item.kind] ?? 0) + 1;
	}
	return counts;
}

export function validateAnimationUploadFiles(
	fileList: FileList | null,
): { files: File[] } | { error: string } | null {
	if (!fileList || fileList.length === 0) return null;
	const incoming = Array.from(fileList);
	const invalid = incoming.find((f) => !isSupportedAnimationFile(f));
	if (invalid) {
		return {
			error: `文件「${invalid.name}」格式不支持，仅支持 PNG / WebP / GIF 或透明 WebM 循环视频`,
		};
	}
	if (hasInvalidMixedVideoUpload(incoming)) {
		return {
			error: "透明 WebM 循环播片请单独上传 1 个文件，不可与多帧图片混传",
		};
	}
	const sorted = sortFilesByName(incoming);
	if (sorted.length > MAX_FRAMES) {
		return {
			error: `单组动画最多支持 ${MAX_FRAMES} 帧，当前选择了 ${sorted.length} 帧`,
		};
	}
	return { files: sorted };
}
