import {
	MINIGAME_MAX_PAYLOAD_BYTES,
	MINIGAME_MAX_SCORE,
	MINIGAME_POSTMESSAGE_CHANNEL,
	type MinigameControlAction,
	type MinigameCustomReaction,
	type MinigameHostControlMessage,
	type MinigameHostInitMessage,
	type MinigameInboundDiagnostic,
	type MinigameInboundMessage,
	type MinigameView,
} from "./minigameProtocol.ts";
import { isValidMinigameStateKey, minigameStateValueFitsLimit } from "./minigameState.ts";
import type { PetInteractionRule } from "./protocol.ts";

const MAX_EVENT_KEY_LENGTH = 64;

function utf8ByteLength(text: string): number {
	if (typeof TextEncoder !== "undefined") {
		return new TextEncoder().encode(text).length;
	}
	let bytes = 0;
	for (let i = 0; i < text.length; i++) {
		const code = text.charCodeAt(i);
		if (code < 0x80) {
			bytes += 1;
		} else if (code < 0x800) {
			bytes += 2;
		} else if (code >= 0xd800 && code <= 0xdbff) {
			bytes += 4;
			i += 1;
		} else {
			bytes += 3;
		}
	}
	return bytes;
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
	return Object.prototype.toString.call(value) === "[object Object]";
}

function safePayloadObject(raw: unknown): Record<string, unknown> | null {
	if (raw === undefined || raw === null) {
		return {};
	}
	if (!isPlainObject(raw)) {
		return null;
	}
	try {
		const serialized = JSON.stringify(raw);
		if (serialized.length > MINIGAME_MAX_PAYLOAD_BYTES) {
			return null;
		}
		if (utf8ByteLength(serialized) > MINIGAME_MAX_PAYLOAD_BYTES) {
			return null;
		}
		const cloned = JSON.parse(serialized) as unknown;
		return isPlainObject(cloned) ? cloned : null;
	} catch {
		return null;
	}
}

/**
 * Parses and validates an untrusted postMessage payload from a sandboxed minigame iframe,
 * distinguishing declared events (`kind: "message"`) from undeclared event keys
 * (`kind: "undeclared_event"`) for Studio debugging while keeping fail-closed payload checks.
 */
export function parseMinigameInboundDiagnostic(
	raw: unknown,
	allowedEventKeys: ReadonlySet<string>,
): MinigameInboundDiagnostic | null {
	if (!isPlainObject(raw) || raw.channel !== MINIGAME_POSTMESSAGE_CHANNEL) {
		return null;
	}
	const msgType = raw.type;
	if (msgType === "ready") {
		const meta = safePayloadObject(raw.meta);
		if (meta === null) {
			return null;
		}
		return {
			kind: "message",
			message: {
				channel: MINIGAME_POSTMESSAGE_CHANNEL,
				type: "ready",
				meta,
			},
		};
	}
	if (msgType === "event") {
		if (raw.eventKey !== undefined && typeof raw.eventKey !== "string") {
			return null;
		}
		if (raw.eventId !== undefined && typeof raw.eventId !== "string") {
			return null;
		}
		const hasEventKey = typeof raw.eventKey === "string";
		const hasLegacyEventId = typeof raw.eventId === "string";
		if (!hasEventKey && !hasLegacyEventId) {
			return null;
		}
		const trimmedKey = hasEventKey ? (raw.eventKey as string).trim() : "";
		const trimmedLegacy = hasLegacyEventId ? (raw.eventId as string).trim() : "";
		if (trimmedKey.length > 0 && trimmedLegacy.length > 0 && trimmedKey !== trimmedLegacy) {
			return null;
		}
		const eventKey = trimmedKey || trimmedLegacy;
		if (eventKey.length === 0 || eventKey.length > MAX_EVENT_KEY_LENGTH) {
			return null;
		}
		const payload = safePayloadObject(raw.payload);
		if (payload === null) {
			return null;
		}
		if (!allowedEventKeys.has(eventKey)) {
			return {
				kind: "undeclared_event",
				eventKey,
				payload,
			};
		}
		return {
			kind: "message",
			message: {
				channel: MINIGAME_POSTMESSAGE_CHANNEL,
				type: "event",
				eventKey,
				payload,
			},
		};
	}
	if (msgType === "report_score") {
		if (typeof raw.score !== "number" || !Number.isFinite(raw.score) || raw.score < 0) {
			return null;
		}
		const meta = safePayloadObject(raw.meta);
		if (meta === null) {
			return null;
		}
		return {
			kind: "message",
			message: {
				channel: MINIGAME_POSTMESSAGE_CHANNEL,
				type: "report_score",
				score: Math.min(MINIGAME_MAX_SCORE, Math.floor(raw.score)),
				meta,
			},
		};
	}
	if (msgType === "state_set") {
		if (!isValidMinigameStateKey(raw.key)) {
			return null;
		}
		if (raw.value === undefined) {
			return null;
		}
		if (raw.value !== null && !minigameStateValueFitsLimit(raw.value)) {
			return null;
		}
		return {
			kind: "message",
			message: {
				channel: MINIGAME_POSTMESSAGE_CHANNEL,
				type: "state_set",
				key: raw.key,
				value: raw.value,
			},
		};
	}
	return null;
}

/**
 * Strictly validates an untrusted postMessage payload coming from a sandboxed minigame iframe.
 * Rejects wrong channel, undeclared event keys, oversized payloads (> 4 KB), and malformed scores.
 */
export function parseMinigameInboundMessage(
	raw: unknown,
	allowedEventKeys: ReadonlySet<string>,
): MinigameInboundMessage | null {
	const result = parseMinigameInboundDiagnostic(raw, allowedEventKeys);
	return result?.kind === "message" ? result.message : null;
}

export function buildMinigameOverrideMaps(game: MinigameView): {
	assets: Record<string, string>;
	texts: Record<string, string>;
} {
	const assets: Record<string, string> = {};
	for (const slot of game.overrides.assets) {
		assets[slot.key] = slot.effectiveUrl;
	}
	const texts: Record<string, string> = {};
	for (const slot of game.overrides.texts) {
		texts[slot.key] = slot.value;
	}
	return { assets, texts };
}

export function buildMinigameInitMessage(
	game: MinigameView,
	opts: { theme: string; muted: boolean; petAvatarUrl?: string },
): MinigameHostInitMessage {
	const { assets, texts } = buildMinigameOverrideMaps(game);
	return {
		channel: MINIGAME_POSTMESSAGE_CHANNEL,
		type: "init",
		gameId: game.id,
		theme: opts.theme,
		highScore: game.record.bestScore,
		muted: opts.muted,
		assets,
		texts,
		state: game.state,
		petAvatarUrl: opts.petAvatarUrl ?? "",
	};
}

export function buildMinigameControlMessage(
	action: MinigameControlAction,
	extra?: Omit<MinigameHostControlMessage, "channel" | "type" | "action">,
): MinigameHostControlMessage {
	return {
		channel: MINIGAME_POSTMESSAGE_CHANNEL,
		type: "control",
		action,
		...extra,
	};
}

export function hasCustomReactionEffect(custom?: MinigameCustomReaction | null): boolean {
	if (!custom) {
		return false;
	}
	return Boolean(
		custom.performanceId?.trim() || custom.voiceSlot?.trim() || custom.bubbleText?.trim(),
	);
}

/** Rules bound to minigames must contain only pure perform steps (no interactive or desktop move steps). */
export function isRuleSupportedForMinigame(
	rule: Pick<PetInteractionRule, "steps" | "afterSteps">,
): boolean {
	return ![...(rule.steps ?? []), ...(rule.afterSteps ?? [])].some(
		(step) => step.kind === "interactive" || step.kind === "move",
	);
}
