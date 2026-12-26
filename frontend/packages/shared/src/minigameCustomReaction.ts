import type { MinigameCustomReaction, MinigameEventSpec } from "./minigame.ts";
import {
	type GracefulPetStepResolution,
	type PetAssetCatalog,
	resolveStepAssetsGracefully,
} from "./petRules.ts";
import type { PetInteractionRule } from "./protocol.ts";

/**
 * Synthesizes a pure `performanceId`-based 1-step `PetInteractionRule` from a custom
 * minigame reaction so Player and Studio preview share the exact same resolution chain.
 */
export function synthesizeMinigameCustomRule(
	gameId: string,
	eventSpec: MinigameEventSpec,
	custom: MinigameCustomReaction,
): PetInteractionRule {
	const durationMs =
		custom.durationMs != null && Number.isFinite(custom.durationMs)
			? Math.max(500, Math.min(30000, Math.round(custom.durationMs)))
			: 3200;
	return {
		id: `minigame:${gameId}:${eventSpec.key}`,
		name: `小游戏陪玩 · ${eventSpec.label}`,
		enabled: true,
		cooldownMs: 0,
		weight: 100,
		triggers: [{ type: "manual_play" }],
		steps: [
			{
				kind: "perform",
				durationMs,
				performanceId: custom.performanceId?.trim() || undefined,
				voiceSlot: custom.voiceSlot?.trim() || undefined,
				bubbleText: custom.bubbleText?.trim() || undefined,
			},
		],
	};
}

/**
 * Resolves a custom minigame reaction against the active asset catalog for Studio preview
 * using the same `performanceId` step resolution as the Player runtime.
 */
export function resolveMinigameCustomPreview(
	custom: MinigameCustomReaction,
	catalog: PetAssetCatalog,
	rng: () => number = Math.random,
): GracefulPetStepResolution {
	const rule = synthesizeMinigameCustomRule(
		"preview",
		{ key: "preview", label: "预览", priority: 1 },
		custom,
	);
	return resolveStepAssetsGracefully(rule.steps?.[0] ?? {}, catalog, rng);
}
