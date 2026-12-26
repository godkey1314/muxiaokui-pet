import {
	type Live2DModelView,
	MINIGAME_DEFAULT_GLOBAL_THROTTLE_MS,
	type MinigameEventBinding,
	type MinigameEventSpec,
	type MinigameView,
	type PetAnimationView,
	type PetInteractionRule,
	type VoicePackSlotView,
	type VoicePackView,
	hasCustomReactionEffect,
	isRuleSupportedForMinigame,
	resolveMinigameCustomPreview,
	resolveStepAssetsGracefully,
} from "@muxiaokui/shared";
import type {
	MinigameCompanionEcho,
	MinigameStagePreviewSignal,
} from "../../components/minigame/MinigameCompanionStage";

export type MinigameRightTabKey = "bindings" | "overrides" | "info";

export type MinigameActivePickerState =
	| { kind: "voice"; eventKey: string }
	| { kind: "performance"; eventKey: string }
	| null;

export const MINIGAME_PRIORITY_META: Record<
	number,
	{ label: string; tone: "danger" | "primary" | "neutral" }
> = {
	0: { label: "紧急 P0", tone: "danger" },
	1: { label: "常规 P1", tone: "primary" },
	2: { label: "低优 P2", tone: "neutral" },
};

export function createDefaultBindingForEvent(ev: MinigameEventSpec): MinigameEventBinding {
	return {
		eventKey: ev.key,
		enabled: false,
		mode: "custom",
		cooldownMs: ev.defaultCooldownMs ?? 0,
		custom: {
			durationMs: 3200,
		},
	};
}

export function serializeBindingsDraft(
	globalThrottleMs: number,
	bindings: readonly MinigameEventBinding[],
): string {
	return JSON.stringify({ globalThrottleMs, bindings });
}

export function mergeBindingsDraft(game: MinigameView): {
	globalThrottleMs: number;
	bindings: MinigameEventBinding[];
} {
	const existing = new Map(game.bindings.bindings.map((b) => [b.eventKey, b]));
	const merged = game.events.map((ev) => {
		const found = existing.get(ev.key);
		if (!found) {
			return createDefaultBindingForEvent(ev);
		}
		return {
			...found,
			custom: found.custom ? { ...found.custom } : { durationMs: 3200 },
		};
	});
	return {
		globalThrottleMs: game.bindings.globalThrottleMs ?? MINIGAME_DEFAULT_GLOBAL_THROTTLE_MS,
		bindings: merged,
	};
}

export function buildInitialTextOverridesMap(game: MinigameView): Record<string, string> {
	const textMap: Record<string, string> = {};
	for (const slot of game.overrides.texts) {
		textMap[slot.key] = slot.value;
	}
	return textMap;
}

export function buildInitialExpandedEventKeys(
	game: MinigameView,
	bindings: readonly MinigameEventBinding[],
): Record<string, boolean> {
	const nextExpanded: Record<string, boolean> = {};
	for (const b of bindings) {
		if (b.enabled) {
			nextExpanded[b.eventKey] = true;
		}
	}
	if (Object.keys(nextExpanded).length === 0 && game.events[0]) {
		nextExpanded[game.events[0].key] = true;
	}
	return nextExpanded;
}

export function triggerMinigameBlobDownload(blob: Blob, filename: string, revokeDelayMs = 1500) {
	const url = URL.createObjectURL(blob);
	try {
		const a = document.createElement("a");
		a.href = url;
		a.download = filename;
		document.body.appendChild(a);
		a.click();
		a.remove();
	} finally {
		window.setTimeout(() => URL.revokeObjectURL(url), revokeDelayMs);
	}
}

export interface EvaluateMinigameEchoParams {
	selectedGame: MinigameView | null;
	draftBindings: readonly MinigameEventBinding[];
	rulesById: ReadonlyMap<string, PetInteractionRule>;
	selectedModel: Live2DModelView | null;
	petAnimations: readonly PetAnimationView[];
	voicePack: VoicePackView | null;
	voiceSlotsByKey: ReadonlyMap<string, VoicePackSlotView>;
	eventKey: string;
	source: "iframe" | "simulate";
	payload?: Record<string, unknown>;
}

function createEmptyEcho(
	eventKey: string,
	eventLabel: string,
	source: "iframe" | "simulate",
	status: MinigameCompanionEcho["status"],
	summary: string,
): MinigameCompanionEcho {
	return {
		eventKey,
		eventLabel,
		source,
		status,
		summary,
		bubbleText: "",
		voiceSlotLabel: "",
		voiceLineText: "",
		voiceAudioUrl: null,
		voiceLineKey: "",
		timestamp: Date.now(),
	};
}

export function evaluateMinigameCompanionEcho(params: EvaluateMinigameEchoParams): {
	echo: MinigameCompanionEcho;
	preview?: Omit<MinigameStagePreviewSignal, "seq">;
} | null {
	const {
		selectedGame,
		draftBindings,
		rulesById,
		selectedModel,
		petAnimations,
		voicePack,
		voiceSlotsByKey,
		eventKey,
		source,
		payload,
	} = params;

	if (!selectedGame) return null;
	const eventSpec = selectedGame.events.find((e) => e.key === eventKey);
	if (!eventSpec) return null;

	const binding = draftBindings.find((b) => b.eventKey === eventKey);
	if (!binding) {
		return {
			echo: createEmptyEcho(eventKey, eventSpec.label, source, "unbound", "该事件尚未配置陪玩绑定"),
		};
	}
	if (!binding.enabled) {
		return {
			echo: createEmptyEcho(
				eventKey,
				eventSpec.label,
				source,
				"disabled",
				"已收到事件，但右侧绑定开关未启用",
			),
		};
	}
	if (source === "iframe" && binding.minScore != null && Number.isFinite(binding.minScore)) {
		const scoreVal = typeof payload?.score === "number" ? payload.score : Number.NaN;
		if (!Number.isFinite(scoreVal) || scoreVal < binding.minScore) {
			return {
				echo: createEmptyEcho(
					eventKey,
					eventSpec.label,
					source,
					"disabled",
					`未达最低分数门槛（需 ≥ ${binding.minScore}，当前 ${Number.isFinite(scoreVal) ? scoreVal : "未上报"}）`,
				),
			};
		}
	}

	let targetRule: PetInteractionRule | null = null;
	if (binding.mode === "rule") {
		targetRule = binding.ruleId ? (rulesById.get(binding.ruleId) ?? null) : null;
		if (targetRule && !isRuleSupportedForMinigame(targetRule)) {
			return {
				echo: createEmptyEcho(
					eventKey,
					eventSpec.label,
					source,
					"empty",
					`关联规则「${targetRule.name}」包含持续互动或桌面移动步骤，无法作为小游戏陪玩反应，请改选纯播片规则`,
				),
			};
		}
		if (targetRule && !targetRule.enabled) {
			return {
				echo: createEmptyEcho(
					eventKey,
					eventSpec.label,
					source,
					"empty",
					`关联规则「${targetRule.name}」当前已停用（桌宠端不会触发）`,
				),
			};
		}
	}

	const previewCatalog = {
		expressions: selectedModel?.expressions ?? [],
		motionGroups: selectedModel?.motionGroups ?? [],
		animations: [...petAnimations],
		items: [],
		voicePack,
	};
	const firstStep = targetRule?.steps?.[0] ?? targetRule?.afterSteps?.[0];
	const resolved =
		binding.mode === "rule"
			? targetRule && firstStep
				? resolveStepAssetsGracefully(firstStep, previewCatalog)
				: null
			: hasCustomReactionEffect(binding.custom) && binding.custom
				? resolveMinigameCustomPreview(binding.custom, previewCatalog)
				: null;

	if (!resolved) {
		return {
			echo: createEmptyEcho(
				eventKey,
				eventSpec.label,
				source,
				"empty",
				binding.mode === "rule"
					? "关联的互动规则不存在或为空步骤"
					: "自定义反应尚未选择演出、语音或气泡",
			),
		};
	}

	const parts = [
		binding.mode === "rule" && targetRule ? `规则：${targetRule.name}` : "",
		resolved.performance ? `演出：${resolved.performance.name}` : "",
	].filter(Boolean);
	const slotView = resolved.voiceSlot ? voiceSlotsByKey.get(resolved.voiceSlot) : null;
	const audioUrl = resolved.voiceAudioUrl ?? null;
	const lineKey = resolved.voiceLine?.id ?? `${eventKey}:${Date.now()}`;

	return {
		echo: {
			eventKey,
			eventLabel: eventSpec.label,
			source,
			status: "matched",
			summary: parts.length > 0 ? parts.join(" · ") : "已触发陪玩反应",
			bubbleText: resolved.bubbleText ?? "",
			voiceSlotLabel: slotView ? slotView.label || slotView.slot : (resolved.voiceSlot ?? ""),
			voiceLineText: resolved.voiceLine?.text ?? "",
			voiceAudioUrl: audioUrl,
			voiceLineKey: lineKey,
			timestamp: Date.now(),
		},
		preview: {
			kind: "reaction",
			expression: resolved.expression,
			motionGroup: resolved.motionGroup,
			motionLoop: resolved.motionLoop,
			poseAnimation: resolved.poseAnimation,
			propOverlays: resolved.propOverlays,
			stageEffect: resolved.stageEffect ?? "none",
			durationMs: binding.mode === "rule" ? firstStep?.durationMs : binding.custom?.durationMs,
			voiceAudioUrl: audioUrl,
			voiceLineKey: lineKey,
		},
	};
}
