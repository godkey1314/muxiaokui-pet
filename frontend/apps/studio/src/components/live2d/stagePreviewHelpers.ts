import {
	type Live2DStageEngine,
	type Live2DStageStatus,
	type PetAnimationView,
	type PetItemAnchor,
	type PetItemView,
	type PetRuleExecutionState,
	type PetStageEffect,
	computeHeadWobbleLookAt,
	isUntilStateExitStep,
	resolveEffectiveEquippedItems,
} from "@muxiaokui/shared";
import type { MutableRefObject } from "react";
import { useEffect } from "react";
import type { RuleStagePreview } from "./RulePreviewHud";

const UNTIL_STATE_EXIT_PREVIEW_MS = 4000;

export function capPreviewExecutionState(exec: PetRuleExecutionState): PetRuleExecutionState {
	if (isUntilStateExitStep(exec.currentStep) && !Number.isFinite(exec.stepEndsAtMs)) {
		return {
			...exec,
			stepEndsAtMs: exec.stepStartedAtMs + UNTIL_STATE_EXIT_PREVIEW_MS,
		};
	}
	return exec;
}

export function useHeadWobblePreviewEffect(
	activeStageEffect: PetStageEffect,
	previewStepIndex: number,
	stagePhase: Live2DStageStatus["phase"],
	engineRef: MutableRefObject<Live2DStageEngine | null>,
): void {
	useEffect(() => {
		if (activeStageEffect !== "head_wobble" || stagePhase !== "ready") {
			return;
		}
		const startedAt = Date.now();
		const wobbleTimer = window.setInterval(() => {
			const lookAt = computeHeadWobbleLookAt(Date.now() - startedAt, previewStepIndex);
			engineRef.current?.setExternalLookAt(lookAt.nx, lookAt.ny);
		}, 65);
		return () => {
			window.clearInterval(wobbleTimer);
			engineRef.current?.setExternalLookAt(0, 0);
		};
	}, [activeStageEffect, previewStepIndex, stagePhase, engineRef]);
}

export function resolveStagePreviewEquippedItems(
	petItems: readonly PetItemView[],
	previewItemId: string | null,
	draftItemAnchorOverride: { id: string; anchor: PetItemAnchor } | null,
	rulePreview: RuleStagePreview | null,
): PetItemView[] {
	const baseList: PetItemView[] = [];
	if (previewItemId) {
		const found = petItems.find((it) => it.id === previewItemId);
		if (found) {
			const withDraft =
				draftItemAnchorOverride && draftItemAnchorOverride.id === found.id
					? {
							...found,
							equippable: {
								slot: found.equippable?.slot ?? "head",
								anchor: draftItemAnchorOverride.anchor,
							},
						}
					: found;
			baseList.push(withDraft);
		}
	}
	return resolveEffectiveEquippedItems(baseList, rulePreview?.resolution.equipItems ?? null);
}

export function resolveStagePreviewPoseOverride(
	animations: readonly PetAnimationView[],
	activePoseOverrideId: string | null,
	draftAnimationOverride: { id: string; animation: PetAnimationView } | null,
	rulePreview: RuleStagePreview | null,
): PetAnimationView | null {
	if (rulePreview !== null) {
		return rulePreview.resolution.poseAnimation;
	}
	if (!activePoseOverrideId) {
		return null;
	}
	if (
		draftAnimationOverride &&
		draftAnimationOverride.id === activePoseOverrideId &&
		draftAnimationOverride.animation.kind === "pose_override"
	) {
		return draftAnimationOverride.animation;
	}
	return (
		animations.find((a) => a.id === activePoseOverrideId && a.kind === "pose_override") ?? null
	);
}

export function resolveStagePreviewStageEffect(
	rulePreview: RuleStagePreview | null,
	stagePoseOverride: PetAnimationView | null,
	live2DPerformanceStageEffect: PetStageEffect,
): PetStageEffect {
	if (rulePreview !== null) {
		return rulePreview.resolution.stageEffect;
	}
	if (stagePoseOverride !== null) {
		return stagePoseOverride.stageEffect ?? "none";
	}
	return live2DPerformanceStageEffect;
}

export function resolveStagePreviewPropOverlays(
	animations: readonly PetAnimationView[],
	activePropOverlayIds: readonly string[],
	draftAnimationOverride: { id: string; animation: PetAnimationView } | null,
	rulePreview: RuleStagePreview | null,
	stagePoseOverride: PetAnimationView | null,
): PetAnimationView[] {
	if (rulePreview !== null) {
		return rulePreview.resolution.propOverlays;
	}
	const out: PetAnimationView[] = [];
	const pushPropOverlay = (id: string) => {
		if (out.some((item) => item.id === id)) {
			return;
		}
		if (draftAnimationOverride && draftAnimationOverride.id === id) {
			if (draftAnimationOverride.animation.kind === "prop_overlay") {
				out.push(draftAnimationOverride.animation);
			}
			return;
		}
		const found = animations.find((a) => a.id === id && a.kind === "prop_overlay");
		if (found) {
			out.push(found);
		}
	};
	for (const id of activePropOverlayIds) {
		pushPropOverlay(id);
	}
	if (stagePoseOverride) {
		for (const id of stagePoseOverride.propOverlayIds ?? []) {
			pushPropOverlay(id);
		}
	}
	return out;
}
