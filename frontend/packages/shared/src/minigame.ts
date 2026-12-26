import { hasCustomReactionEffect } from "./minigameBridgeValidator.ts";
import { synthesizeMinigameCustomRule } from "./minigameCustomReaction.ts";
import {
	MINIGAME_DEFAULT_GLOBAL_THROTTLE_MS,
	type MinigameBindingMode,
	type MinigameEventBinding,
	type MinigameEventPriority,
	type MinigameEventSpec,
	type MinigameView,
} from "./minigameProtocol.ts";
import type { PetInteractionRule } from "./protocol.ts";

export { MINIGAME_AI_CREATION_PROMPT } from "./minigameCreationPrompt.ts";
export {
	resolveMinigameCustomPreview,
	synthesizeMinigameCustomRule,
} from "./minigameCustomReaction.ts";
export * from "./minigameProtocol.ts";
export * from "./minigameBridgeValidator.ts";

export type MinigameDispatchRejectReason =
	| "unknown_event"
	| "unbound"
	| "disabled"
	| "empty_reaction"
	| "score_below_min"
	| "conversation_busy"
	| "event_cooldown"
	| "global_throttle";

export interface MinigameDispatchAccept {
	accepted: true;
	gameId: string;
	eventSpec: MinigameEventSpec;
	binding: MinigameEventBinding;
	mode: MinigameBindingMode;
	ruleId?: string;
	synthesizedRule?: PetInteractionRule;
	forcePreempt: boolean;
	nowMs: number;
}

export interface MinigameDispatchReject {
	accepted: false;
	reason: MinigameDispatchRejectReason;
}

export type MinigameDispatchDecision = MinigameDispatchAccept | MinigameDispatchReject;

export interface MinigameDispatchInput {
	game: MinigameView;
	eventKey: string;
	payload?: Record<string, unknown>;
	nowMs?: number;
	conversationBusy?: boolean;
}

/** Headless anti-spam and priority dispatcher governing pet reactions during minigame play. */
export class MinigameEventDispatcher {
	private readonly clock: () => number;
	private readonly perEventLastAtMs = new Map<string, number>();
	private lastGlobalAtMs: number | null = null;
	private lastGlobalPriority: MinigameEventPriority = 2;

	constructor(opts?: { clock?: () => number }) {
		this.clock = opts?.clock ?? (() => Date.now());
	}

	reset(): void {
		this.perEventLastAtMs.clear();
		this.lastGlobalAtMs = null;
		this.lastGlobalPriority = 2;
	}

	evaluate(input: MinigameDispatchInput): MinigameDispatchDecision {
		const { game, eventKey, payload, conversationBusy = false } = input;
		const eventSpec = game.events.find((e) => e.key === eventKey);
		if (!eventSpec) return { accepted: false, reason: "unknown_event" };
		const binding = game.bindings.bindings.find((b) => b.eventKey === eventKey);
		if (!binding) return { accepted: false, reason: "unbound" };
		if (!binding.enabled) return { accepted: false, reason: "disabled" };
		if (binding.mode === "rule") {
			if (!binding.ruleId?.trim()) return { accepted: false, reason: "empty_reaction" };
		} else if (!hasCustomReactionEffect(binding.custom)) {
			return { accepted: false, reason: "empty_reaction" };
		}
		if (binding.minScore != null && Number.isFinite(binding.minScore)) {
			const scoreVal = typeof payload?.score === "number" ? payload.score : Number.NaN;
			if (!Number.isFinite(scoreVal) || scoreVal < binding.minScore) {
				return { accepted: false, reason: "score_below_min" };
			}
		}
		if (conversationBusy) return { accepted: false, reason: "conversation_busy" };
		const nowMs = input.nowMs ?? this.clock();
		const scopedEventKey = `${game.id}:${eventKey}`;
		const cooldownMs =
			binding.cooldownMs != null && Number.isFinite(binding.cooldownMs) && binding.cooldownMs >= 0
				? binding.cooldownMs
				: (eventSpec.defaultCooldownMs ?? 0);
		const prevEventAt = this.perEventLastAtMs.get(scopedEventKey);
		if (cooldownMs > 0 && prevEventAt != null && nowMs - prevEventAt < cooldownMs) {
			return { accepted: false, reason: "event_cooldown" };
		}
		const globalThrottleMs =
			Number.isFinite(game.bindings.globalThrottleMs) && game.bindings.globalThrottleMs >= 0
				? game.bindings.globalThrottleMs
				: MINIGAME_DEFAULT_GLOBAL_THROTTLE_MS;

		const withinGlobalThrottle =
			globalThrottleMs > 0 &&
			this.lastGlobalAtMs !== null &&
			nowMs - this.lastGlobalAtMs < globalThrottleMs;

		const isUrgentPreempt = eventSpec.priority === 0 && this.lastGlobalPriority > 0;
		if (withinGlobalThrottle && !isUrgentPreempt) {
			return { accepted: false, reason: "global_throttle" };
		}
		if (binding.mode === "rule") {
			return {
				accepted: true,
				gameId: game.id,
				eventSpec,
				binding,
				mode: "rule",
				ruleId: binding.ruleId?.trim(),
				forcePreempt: eventSpec.priority === 0,
				nowMs,
			};
		}

		const synthesizedRule = synthesizeMinigameCustomRule(game.id, eventSpec, binding.custom ?? {});
		return {
			accepted: true,
			gameId: game.id,
			eventSpec,
			binding,
			mode: "custom",
			synthesizedRule,
			forcePreempt: eventSpec.priority === 0,
			nowMs,
		};
	}

	/** Records cooldown/throttle strictly after caller confirms playback started. */
	commit(decision: MinigameDispatchAccept): void {
		const scopedEventKey = `${decision.gameId}:${decision.eventSpec.key}`;
		this.perEventLastAtMs.set(scopedEventKey, decision.nowMs);
		this.lastGlobalAtMs = decision.nowMs;
		this.lastGlobalPriority = decision.eventSpec.priority;
	}
}
