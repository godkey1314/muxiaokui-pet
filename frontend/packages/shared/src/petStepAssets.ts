import type { PetAnimationView, PetStageEffect } from "./petAnimationProtocol.ts";
import { VALID_STAGE_EFFECTS, normalizeNonEmpty, normalizeUnitRandom } from "./petRuleConstants.ts";
import type { PetConcreteDropZone, PetItemView, PetRuleStep } from "./petRuleProtocol.ts";
import {
	type ResolvedPetStepEffect,
	dedupeNonEmptyStrings,
	extractStepEffect,
} from "./petRuleTimeline.ts";
import type { VoicePackLineView, VoicePackView } from "./voicePackProtocol.ts";

export interface PetAssetCatalog {
	expressions: readonly string[];
	motionGroups: readonly string[];
	animations: readonly PetAnimationView[];
	items: readonly PetItemView[];
	voicePack: VoicePackView | null;
}

export interface GracefulPetStepResolution extends ResolvedPetStepEffect {
	performance: PetAnimationView | null;
	expression: string | null;
	motionGroup: string | null;
	motionLoop: boolean;
	poseAnimationId: string | null;
	poseAnimation: PetAnimationView | null;
	stageEffect: PetStageEffect;
	propOverlayIds: string[];
	propOverlays: PetAnimationView[];
	equipItems: PetItemView[];
	voiceLine: VoicePackLineView | null;
	voiceAudioUrl: string | null;
	missingRefs: string[];
}

export interface FoodChewMouthCheckInput {
	itemCategory: string;
	zone: PetConcreteDropZone;
	ruleTriggered: boolean;
	hasPoseAnimation: boolean;
	stepHasVoiceAudio: boolean;
	voiceCuesEnabled: boolean;
	globalMuted: boolean;
	stageMediaMuted: boolean;
	stageMediaPhase: string;
}

/**
 * Decides whether a food mouth-drop should play the fallback Live2D manual chew animation.
 * Never overrides full-body pose animations, active AI voice playback lip-sync, or rule voice-cue lip-sync.
 */
export function shouldPlayFoodChewMouthAnimation(input: FoodChewMouthCheckInput): boolean {
	if (input.itemCategory !== "food" || input.zone !== "mouth" || !input.ruleTriggered) {
		return false;
	}
	if (input.hasPoseAnimation) {
		return false;
	}
	const aiVoiceLipSyncBusy =
		input.stageMediaPhase !== "idle" && !input.globalMuted && !input.stageMediaMuted;
	if (aiVoiceLipSyncBusy) {
		return false;
	}
	const cueVoiceWillPlay =
		input.stepHasVoiceAudio &&
		input.voiceCuesEnabled &&
		!input.globalMuted &&
		!input.stageMediaMuted &&
		input.stageMediaPhase === "idle";
	return !cueVoiceWillPlay;
}

export function computeFallbackPropIds(resolution: GracefulPetStepResolution): string[] {
	const resolvedSet = new Set(resolution.propOverlayIds);
	return (resolution.performance?.propOverlayIds ?? []).filter((id) => !resolvedSet.has(id));
}

function matchCatalogName(
	raw: string | undefined | null,
	available: readonly string[],
): string | null {
	const target = normalizeNonEmpty(raw);
	if (target === null) {
		return null;
	}
	for (const item of available) {
		if (item === target) {
			return item;
		}
	}
	const lower = target.toLowerCase();
	for (const item of available) {
		if (item.toLowerCase() === lower) {
			return item;
		}
	}
	return null;
}

function hasUsableAnimationFrames(anim: PetAnimationView): boolean {
	return (
		Array.isArray(anim.frames) &&
		anim.frames.length > 0 &&
		anim.frames.some((frame) => frame.url.trim().length > 0)
	);
}

function normalizeStageEffect(raw: PetStageEffect | undefined): PetStageEffect {
	if (raw && VALID_STAGE_EFFECTS.has(raw)) {
		return raw;
	}
	return "none";
}

/**
 * Resolves all assets referenced by a rule step against the active model and asset catalog.
 * Missing Live2D expressions/motions, empty-frame animations, missing accessories, or
 * unsynthesized voice slots are silently omitted from playable fields and reported in `missingRefs`.
 */
export function resolveStepAssetsGracefully(
	step: PetRuleStep,
	catalog: PetAssetCatalog,
	rng: () => number = Math.random,
): GracefulPetStepResolution {
	const rawEffect = extractStepEffect(step);
	const missingRefs: string[] = [];

	let performance: PetAnimationView | null = null;
	let expression: string | null = null;
	let motionGroup: string | null = null;
	let motionLoop = false;
	let poseAnimation: PetAnimationView | null = null;
	let poseAnimationId: string | null = null;
	let stageEffect: PetStageEffect = "none";
	const propOverlays: PetAnimationView[] = [];
	const propOverlayIds: string[] = [];

	if (rawEffect.performanceId !== null) {
		const found = catalog.animations.find(
			(anim) =>
				anim.id === rawEffect.performanceId &&
				(anim.kind === "live2d_performance" ||
					(anim.kind === "pose_override" && hasUsableAnimationFrames(anim))),
		);
		if (!found) {
			missingRefs.push(`performance:${rawEffect.performanceId}`);
		} else {
			performance = found;
			stageEffect = normalizeStageEffect(found.stageEffect);
			for (const propId of dedupeNonEmptyStrings(found.propOverlayIds)) {
				const propAnim = catalog.animations.find(
					(anim) =>
						anim.id === propId && anim.kind === "prop_overlay" && hasUsableAnimationFrames(anim),
				);
				if (propAnim) {
					propOverlays.push(propAnim);
					propOverlayIds.push(propAnim.id);
				} else {
					missingRefs.push(`propOverlay:${propId}`);
				}
			}
			if (found.kind === "live2d_performance") {
				const rawExpr = normalizeNonEmpty(found.live2d?.expression);
				if (rawExpr !== null) {
					const matched = matchCatalogName(rawExpr, catalog.expressions);
					if (matched !== null) {
						expression = matched;
					} else {
						missingRefs.push(`expression:${rawExpr}`);
					}
				}
				const rawMotion = normalizeNonEmpty(found.live2d?.motionGroup);
				if (rawMotion !== null) {
					const matched = matchCatalogName(rawMotion, catalog.motionGroups);
					if (matched !== null) {
						motionGroup = matched;
					} else {
						missingRefs.push(`motionGroup:${rawMotion}`);
					}
				}
				motionLoop = Boolean(motionGroup && found.live2d?.motionLoop);
			} else {
				poseAnimation = found;
				poseAnimationId = found.id;
			}
		}
	}

	const equipItems: PetItemView[] = [];
	const equipItemIds: string[] = [];
	for (const itemId of rawEffect.equipItemIds) {
		const found = catalog.items.find(
			(item) =>
				item.id === itemId &&
				item.enabled &&
				Array.isArray(item.frames) &&
				item.frames.length > 0 &&
				item.frames[0].url.trim().length > 0,
		);
		if (found) {
			equipItems.push(found);
			equipItemIds.push(found.id);
		} else {
			missingRefs.push(`equipItem:${itemId}`);
		}
	}

	let voiceSlot: string | null = null;
	let voiceLine: VoicePackLineView | null = null;
	let voiceAudioUrl: string | null = null;
	let fallbackLineBubble: string | null = null;

	if (rawEffect.voiceSlot !== null) {
		const slotTarget = rawEffect.voiceSlot;
		const slots = catalog.voicePack?.slots ?? [];
		const matchedSlot =
			slots.find((s) => s.slot === slotTarget) ??
			slots.find((s) => s.slot.toLowerCase() === slotTarget.toLowerCase());

		if (!matchedSlot) {
			missingRefs.push(`voiceSlot:${slotTarget}`);
		} else {
			voiceSlot = matchedSlot.slot;
			const readyLines = matchedSlot.lines.filter(
				(line) => line.audioReady && normalizeNonEmpty(line.audioUrl) !== null,
			);
			if (readyLines.length > 0) {
				const idx = Math.floor(normalizeUnitRandom(rng) * readyLines.length);
				const chosen = readyLines[Math.min(idx, readyLines.length - 1)];
				voiceLine = chosen;
				voiceAudioUrl = chosen.audioUrl ? chosen.audioUrl.trim() : null;
				fallbackLineBubble = normalizeNonEmpty(chosen.bubbleText);
			} else {
				missingRefs.push(`voiceSlot:${slotTarget}`);
				const bubbleLines = matchedSlot.lines.filter(
					(line) => normalizeNonEmpty(line.bubbleText) !== null,
				);
				if (bubbleLines.length > 0) {
					const idx = Math.floor(normalizeUnitRandom(rng) * bubbleLines.length);
					const chosen = bubbleLines[Math.min(idx, bubbleLines.length - 1)];
					fallbackLineBubble = normalizeNonEmpty(chosen.bubbleText);
				}
			}
		}
	}

	const bubbleText = rawEffect.bubbleText ?? fallbackLineBubble;

	return {
		performanceId: rawEffect.performanceId,
		performance,
		expression,
		motionGroup,
		motionLoop,
		poseAnimationId,
		poseAnimation,
		stageEffect,
		propOverlayIds,
		propOverlays,
		equipItemIds,
		equipItems,
		voiceSlot,
		voiceLine,
		voiceAudioUrl,
		bubbleText,
		quickAction: rawEffect.quickAction,
		missingRefs,
	};
}
