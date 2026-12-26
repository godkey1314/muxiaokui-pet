import {
	type Live2DModelView,
	MINIGAME_DEFAULT_GLOBAL_THROTTLE_MS,
	type MinigameEventBinding,
	type MinigameView,
	type PetAnimationView,
	type PetInteractionRule,
	type VoicePackSlotView,
	type VoicePackView,
} from "@muxiaokui/shared";
import {
	buildInitialExpandedEventKeys,
	buildInitialTextOverridesMap,
	createDefaultBindingForEvent,
	evaluateMinigameCompanionEcho,
	mergeBindingsDraft,
	serializeBindingsDraft,
} from "./minigamePageHelpers.ts";

let passed = 0;

function assert(condition: unknown, message: string): asserts condition {
	if (!condition) {
		throw new Error(`Assertion failed: ${message}`);
	}
}

function assertEqual<T>(actual: T, expected: T, message: string): void {
	if (!Object.is(actual, expected)) {
		throw new Error(
			`${message}\n  expected: ${JSON.stringify(expected)}\n  actual:   ${JSON.stringify(actual)}`,
		);
	}
}

function assertJsonEqual(actual: unknown, expected: unknown, message: string): void {
	const a = JSON.stringify(actual);
	const b = JSON.stringify(expected);
	if (a !== b) {
		throw new Error(`${message}\n  expected: ${b}\n  actual:   ${a}`);
	}
}

function runSuite(name: string, fn: () => void): void {
	try {
		fn();
		passed += 1;
	} catch (err) {
		console.error(`FAIL [${name}]:`, err);
		throw err;
	}
}

function makeMinigameView(overrides: Partial<MinigameView> = {}): MinigameView {
	return {
		id: "gomoku",
		name: "五子棋",
		version: "1.0.0",
		description: "测试小游戏",
		builtin: true,
		enabled: true,
		entry: "index.html",
		entryUrl: "/games/gomoku/index.html",
		versionTag: "v1",
		controls: ["pause", "restart"],
		frame: { orientation: "portrait", baseWidth: 360, baseHeight: 560 },
		events: [
			{ key: "win", label: "获胜", priority: 0, defaultCooldownMs: 2500 },
			{ key: "combo", label: "连击", priority: 1 },
		],
		bindings: {
			gameId: "gomoku",
			modelId: "model-1",
			globalThrottleMs: 1200,
			bindings: [
				{
					eventKey: "win",
					enabled: true,
					mode: "custom",
					cooldownMs: 3000,
					custom: { bubbleText: "太厉害啦！", durationMs: 4000 },
				},
				{
					eventKey: "deprecated_event",
					enabled: true,
					mode: "custom",
					cooldownMs: 1000,
					custom: { bubbleText: "旧事件" },
				},
			],
		},
		overrides: {
			versionTag: "ov1",
			texts: [
				{
					key: "title",
					label: "标题",
					default: "五子棋",
					value: "小葵五子棋",
					overridden: true,
				},
			],
			assets: [],
		},
		record: { bestScore: 0, playCount: 0, lastScore: 0 },
		state: {},
		fileCount: 3,
		totalBytes: 4096,
		...overrides,
	};
}

function makeLive2DModel(overrides: Partial<Live2DModelView> = {}): Live2DModelView {
	return {
		id: "model-1",
		name: "测试形象",
		description: "",
		builtin: true,
		active: true,
		entryFile: "model.model3.json",
		expressionCount: 1,
		motionGroupCount: 1,
		expressions: ["exp_happy"],
		motionGroups: ["TapHappy"],
		lipSyncParams: [],
		fileCount: 5,
		totalBytes: 10240,
		versionTag: "m1",
		display: {
			scale: 1,
			offsetX: 0,
			offsetY: 0,
		},
		...overrides,
	};
}

function makeAnimation(overrides: Partial<PetAnimationView> = {}): PetAnimationView {
	return {
		id: "perf_cheer",
		name: "开心欢呼",
		description: "",
		builtin: false,
		kind: "live2d_performance",
		fps: 8,
		loop: false,
		fadeMs: 200,
		placement: { offsetX: 0, offsetY: 0, scale: 1, rotation: 0, motionStyle: "none" },
		live2d: { expression: "exp_happy", motionGroup: "TapHappy", motionLoop: false },
		stageEffect: "bounce",
		frameCount: 0,
		frames: [],
		versionTag: "v1",
		...overrides,
	};
}

function makeVoicePack(): { view: VoicePackView; slotsByKey: Map<string, VoicePackSlotView> } {
	const slot: VoicePackSlotView = {
		slot: "cheer",
		label: "加油欢呼",
		lines: [
			{
				id: "cheer-01",
				text: "好耶赢了！",
				bubbleText: "好耶！",
				speakerSlot: "",
				audioReady: true,
				audioUrl: "/api/voice/cheer-01.wav",
			},
		],
	};
	const view: VoicePackView = {
		packId: "pack-1",
		readonly: false,
		versionTag: "vp1",
		slots: [slot],
	};
	return { view, slotsByKey: new Map([[slot.slot, slot]]) };
}

runSuite(
	"createDefaultBindingForEvent and mergeBindingsDraft preserve zero throttle and prune orphans",
	() => {
		const defWithCooldown = createDefaultBindingForEvent({
			key: "win",
			label: "获胜",
			priority: 0,
			defaultCooldownMs: 2500,
		});
		assertEqual(defWithCooldown.cooldownMs, 2500, "inherits event defaultCooldownMs");
		assertEqual(defWithCooldown.enabled, false, "disabled by default");

		const defWithoutCooldown = createDefaultBindingForEvent({
			key: "combo",
			label: "连击",
			priority: 1,
		});
		assertEqual(defWithoutCooldown.cooldownMs, 0, "falls back to explicit 0 cooldown");

		const game = makeMinigameView();
		const merged = mergeBindingsDraft(game);
		assertEqual(merged.globalThrottleMs, 1200, "preserves saved throttle");
		assertJsonEqual(
			merged.bindings.map((b) => b.eventKey),
			["win", "combo"],
			"merges missing events and drops deprecated orphan bindings",
		);
		assertEqual(merged.bindings[0]?.custom?.durationMs, 4000, "keeps existing custom config");
		assertEqual(
			merged.bindings[1]?.enabled,
			false,
			"missing event filled with default disabled binding",
		);

		if (merged.bindings[0]?.custom) {
			merged.bindings[0].custom.bubbleText = "被改动";
		}
		assertEqual(
			game.bindings.bindings[0]?.custom?.bubbleText,
			"太厉害啦！",
			"deep copies custom object so source game view is untouched",
		);

		const zeroThrottleGame = makeMinigameView({
			bindings: { gameId: "gomoku", modelId: "model-1", globalThrottleMs: 0, bindings: [] },
		});
		assertEqual(
			mergeBindingsDraft(zeroThrottleGame).globalThrottleMs,
			0,
			"explicit 0 globalThrottleMs is preserved instead of falling back",
		);

		const missingThrottleGame = makeMinigameView({
			bindings: {
				gameId: "gomoku",
				modelId: "model-1",
				globalThrottleMs: undefined as unknown as number,
				bindings: [],
			},
		});
		assertEqual(
			mergeBindingsDraft(missingThrottleGame).globalThrottleMs,
			MINIGAME_DEFAULT_GLOBAL_THROTTLE_MS,
			"undefined globalThrottleMs falls back to shared default",
		);

		assert(
			serializeBindingsDraft(1200, merged.bindings) !== serializeBindingsDraft(0, merged.bindings),
			"serializeBindingsDraft reflects globalThrottleMs changes",
		);
	},
);

runSuite(
	"buildInitialTextOverridesMap and buildInitialExpandedEventKeys compute UI defaults",
	() => {
		const game = makeMinigameView();
		assertJsonEqual(
			buildInitialTextOverridesMap(game),
			{ title: "小葵五子棋" },
			"maps text overrides",
		);

		const merged = mergeBindingsDraft(game);
		assertJsonEqual(
			buildInitialExpandedEventKeys(game, merged.bindings),
			{ win: true },
			"expands only enabled bindings when at least one is enabled",
		);

		const allDisabled = merged.bindings.map((b) => ({ ...b, enabled: false }));
		assertJsonEqual(
			buildInitialExpandedEventKeys(game, allDisabled),
			{ win: true },
			"falls back to expanding first event when all bindings are disabled",
		);

		const noEvents = makeMinigameView({
			events: [],
			bindings: { gameId: "gomoku", modelId: "model-1", globalThrottleMs: 1000, bindings: [] },
		});
		assertJsonEqual(
			buildInitialExpandedEventKeys(noEvents, []),
			{},
			"empty events list expands nothing",
		);
	},
);

runSuite(
	"evaluateMinigameCompanionEcho handles null, unknown, unbound, disabled and minScore gates",
	() => {
		const game = makeMinigameView();
		const emptyRules = new Map<string, PetInteractionRule>();
		const { view: voicePack, slotsByKey } = makeVoicePack();
		const baseParams = {
			selectedGame: game,
			rulesById: emptyRules,
			selectedModel: null,
			petAnimations: [makeAnimation()],
			voicePack,
			voiceSlotsByKey: slotsByKey,
		};

		assertEqual(
			evaluateMinigameCompanionEcho({
				...baseParams,
				selectedGame: null,
				draftBindings: [],
				eventKey: "win",
				source: "iframe",
			}),
			null,
			"null game returns null",
		);
		assertEqual(
			evaluateMinigameCompanionEcho({
				...baseParams,
				draftBindings: [],
				eventKey: "not_exist",
				source: "iframe",
			}),
			null,
			"unknown eventKey returns null",
		);

		const unbound = evaluateMinigameCompanionEcho({
			...baseParams,
			draftBindings: [],
			eventKey: "win",
			source: "iframe",
		});
		assertEqual(unbound?.echo.status, "unbound", "missing binding -> unbound");
		assertEqual(unbound?.preview, undefined, "unbound produces no preview");

		const disabledBinding: MinigameEventBinding = {
			eventKey: "win",
			enabled: false,
			mode: "custom",
			cooldownMs: 0,
			custom: { bubbleText: "赢了" },
		};
		const disabled = evaluateMinigameCompanionEcho({
			...baseParams,
			draftBindings: [disabledBinding],
			eventKey: "win",
			source: "iframe",
		});
		assertEqual(disabled?.echo.status, "disabled", "disabled binding -> disabled");

		const gatedBinding: MinigameEventBinding = {
			eventKey: "combo",
			enabled: true,
			mode: "custom",
			cooldownMs: 0,
			minScore: 100,
			custom: { bubbleText: "破百连击！" },
		};
		const belowThreshold = evaluateMinigameCompanionEcho({
			...baseParams,
			draftBindings: [gatedBinding],
			eventKey: "combo",
			source: "iframe",
			payload: { score: 99 },
		});
		assertEqual(belowThreshold?.echo.status, "disabled", "iframe score < minScore blocked");
		assert(belowThreshold?.echo.summary.includes("100"), "summary states minScore threshold");

		const missingScore = evaluateMinigameCompanionEcho({
			...baseParams,
			draftBindings: [gatedBinding],
			eventKey: "combo",
			source: "iframe",
			payload: {},
		});
		assertEqual(missingScore?.echo.status, "disabled", "iframe missing score blocked");

		const exactThreshold = evaluateMinigameCompanionEcho({
			...baseParams,
			draftBindings: [gatedBinding],
			eventKey: "combo",
			source: "iframe",
			payload: { score: 100 },
		});
		assertEqual(exactThreshold?.echo.status, "matched", "iframe score === minScore passes");
		assertEqual(exactThreshold?.echo.bubbleText, "破百连击！", "bubble text propagated");

		const simulatedBypass = evaluateMinigameCompanionEcho({
			...baseParams,
			draftBindings: [gatedBinding],
			eventKey: "combo",
			source: "simulate",
		});
		assertEqual(
			simulatedBypass?.echo.status,
			"matched",
			"manual simulate bypasses iframe minScore gate",
		);
	},
);

runSuite(
	"evaluateMinigameCompanionEcho validates rule mode restrictions and resolves custom/rule previews",
	() => {
		const game = makeMinigameView();
		const anim = makeAnimation();
		const { view: voicePack, slotsByKey } = makeVoicePack();

		const interactiveRule: PetInteractionRule = {
			id: "rule-chase",
			name: "追鼠标",
			enabled: true,
			cooldownMs: 0,
			weight: 50,
			triggers: [{ type: "poke" }],
			steps: [
				{
					kind: "interactive",
					interactive: {
						mode: "cursor_chase",
						exitMode: "any",
						exitConditions: [{ metric: "elapsed_sec", op: "gte", value: 10 }],
					},
				},
			],
		};
		const disabledRule: PetInteractionRule = {
			id: "rule-off",
			name: "已停用规则",
			enabled: false,
			cooldownMs: 0,
			weight: 50,
			triggers: [{ type: "poke" }],
			steps: [{ kind: "perform", durationMs: 2000, bubbleText: "停用中" }],
		};
		const activeAfterOnlyRule: PetInteractionRule = {
			id: "rule-win",
			name: "胜利庆祝",
			enabled: true,
			cooldownMs: 0,
			weight: 80,
			triggers: [{ type: "manual_play" }],
			steps: [],
			afterSteps: [
				{
					kind: "perform",
					durationMs: 3500,
					performanceId: "perf_cheer",
					voiceSlot: "cheer",
					bubbleText: "漂亮的一步！",
				},
			],
		};

		const rulesById = new Map<string, PetInteractionRule>([
			[interactiveRule.id, interactiveRule],
			[disabledRule.id, disabledRule],
			[activeAfterOnlyRule.id, activeAfterOnlyRule],
		]);

		const baseParams = {
			selectedGame: game,
			rulesById,
			selectedModel: makeLive2DModel(),
			petAnimations: [anim],
			voicePack,
			voiceSlotsByKey: slotsByKey,
			eventKey: "win",
			source: "simulate" as const,
		};

		const rejectedInteractive = evaluateMinigameCompanionEcho({
			...baseParams,
			draftBindings: [
				{ eventKey: "win", enabled: true, mode: "rule", ruleId: "rule-chase", cooldownMs: 0 },
			],
		});
		assertEqual(rejectedInteractive?.echo.status, "empty", "unsupported interactive rule rejected");
		assert(rejectedInteractive?.echo.summary.includes("追鼠标"), "names unsupported rule");

		const rejectedDisabled = evaluateMinigameCompanionEcho({
			...baseParams,
			draftBindings: [
				{ eventKey: "win", enabled: true, mode: "rule", ruleId: "rule-off", cooldownMs: 0 },
			],
		});
		assertEqual(rejectedDisabled?.echo.status, "empty", "disabled rule rejected");
		assert(rejectedDisabled?.echo.summary.includes("已停用"), "notes rule is disabled");

		const missingRule = evaluateMinigameCompanionEcho({
			...baseParams,
			draftBindings: [
				{ eventKey: "win", enabled: true, mode: "rule", ruleId: "missing", cooldownMs: 0 },
			],
		});
		assertEqual(missingRule?.echo.status, "empty", "missing rule rejected");

		const matchedRule = evaluateMinigameCompanionEcho({
			...baseParams,
			draftBindings: [
				{ eventKey: "win", enabled: true, mode: "rule", ruleId: "rule-win", cooldownMs: 0 },
			],
		});
		assertEqual(
			matchedRule?.echo.status,
			"matched",
			"valid perform rule matches even from afterSteps",
		);
		assert(matchedRule?.echo.summary.includes("规则：胜利庆祝"), "summary includes rule name");
		assert(
			matchedRule?.echo.summary.includes("演出：开心欢呼"),
			"summary includes performance name",
		);
		assertEqual(matchedRule?.echo.voiceSlotLabel, "加油欢呼", "resolves friendly voice slot label");
		assertEqual(
			matchedRule?.echo.voiceAudioUrl,
			"/api/voice/cheer-01.wav",
			"resolves voice audio url",
		);
		assertEqual(
			matchedRule?.preview?.expression,
			"exp_happy",
			"preview resolves Live2D expression",
		);
		assertEqual(matchedRule?.preview?.motionGroup, "TapHappy", "preview resolves motionGroup");
		assertEqual(matchedRule?.preview?.stageEffect, "bounce", "preview resolves stageEffect");
		assertEqual(matchedRule?.preview?.durationMs, 3500, "preview inherits step durationMs");

		const degradedWithoutModel = evaluateMinigameCompanionEcho({
			...baseParams,
			selectedModel: null,
			draftBindings: [
				{ eventKey: "win", enabled: true, mode: "rule", ruleId: "rule-win", cooldownMs: 0 },
			],
		});
		assertEqual(
			degradedWithoutModel?.preview?.expression,
			null,
			"gracefully skips unavailable Live2D expression when selectedModel is null",
		);

		const emptyCustom = evaluateMinigameCompanionEcho({
			...baseParams,
			draftBindings: [
				{
					eventKey: "win",
					enabled: true,
					mode: "custom",
					cooldownMs: 0,
					custom: { durationMs: 3000 },
				},
			],
		});
		assertEqual(emptyCustom?.echo.status, "empty", "empty custom reaction returns empty status");

		const matchedCustom = evaluateMinigameCompanionEcho({
			...baseParams,
			draftBindings: [
				{
					eventKey: "win",
					enabled: true,
					mode: "custom",
					cooldownMs: 0,
					custom: { performanceId: "perf_cheer", voiceSlot: "cheer", durationMs: 2800 },
				},
			],
		});
		assertEqual(
			matchedCustom?.echo.status,
			"matched",
			"custom reaction with performance + voice matches",
		);
		assertEqual(matchedCustom?.echo.bubbleText, "好耶！", "falls back to voice line bubbleText");
		assertEqual(matchedCustom?.preview?.durationMs, 2800, "custom preview uses custom durationMs");
	},
);

console.log(
	`# PASS: studio/src/pages/minigames/minigamePageHelpers.test.ts (${passed} test suites passed)`,
);
