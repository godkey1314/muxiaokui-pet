import {
	MINIGAME_LANDSCAPE_MAX_HEIGHT,
	MINIGAME_LANDSCAPE_MAX_WIDTH,
	MINIGAME_LANDSCAPE_MIN_HEIGHT,
	MINIGAME_LANDSCAPE_MIN_WIDTH,
	MINIGAME_MAX_SCORE,
	MINIGAME_PORTRAIT_MAX_HEIGHT,
	MINIGAME_PORTRAIT_MAX_WIDTH,
	MINIGAME_PORTRAIT_MIN_HEIGHT,
	MINIGAME_PORTRAIT_MIN_WIDTH,
	MINIGAME_POSTMESSAGE_CHANNEL,
	MinigameEventDispatcher,
	type MinigameView,
	buildMinigameInitMessage,
	computeMinigameFrameBox,
	isRuleSupportedForMinigame,
	parseMinigameInboundDiagnostic,
	parseMinigameInboundMessage,
	resolveMinigameCustomPreview,
	synthesizeMinigameCustomRule,
} from "./minigame.ts";
import { PetRuleRuntimeController } from "./petRuleRuntime.ts";

function assert(condition: unknown, message: string): asserts condition {
	if (!condition) {
		throw new Error(`Assertion failed: ${message}`);
	}
}

function assertEqual<T>(actual: T, expected: T, message: string): void {
	if (actual !== expected) {
		throw new Error(
			`${message}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`,
		);
	}
}

function assertDeepEqual(actual: unknown, expected: unknown, message: string): void {
	if (JSON.stringify(actual) !== JSON.stringify(expected)) {
		throw new Error(
			`${message}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`,
		);
	}
}

function makeDemoGame(): MinigameView {
	return {
		id: "protocol_demo",
		name: "协议联调面板",
		version: "1.0.0",
		description: "demo",
		builtin: true,
		enabled: true,
		entry: "index.html",
		entryUrl: "/minigames/protocol_demo/v1/index.html",
		versionTag: "v1",
		controls: [],
		frame: { orientation: "portrait", baseWidth: 360, baseHeight: 560 },
		events: [
			{ key: "round_start", label: "开局", priority: 1, defaultCooldownMs: 3000 },
			{ key: "catch_goldfish", label: "钓到金鱼", priority: 1, defaultCooldownMs: 5000 },
			{ key: "crisis_alert", label: "危险警报", priority: 0, defaultCooldownMs: 4000 },
			{ key: "treasure_found", label: "发现宝藏", priority: 0, defaultCooldownMs: 5000 },
		],
		overrides: { versionTag: "v1", assets: [], texts: [] },
		bindings: {
			gameId: "protocol_demo",
			modelId: "muxiaokui",
			globalThrottleMs: 4000,
			bindings: [
				{
					eventKey: "round_start",
					enabled: true,
					mode: "rule",
					ruleId: "rule_cheer",
				},
				{
					eventKey: "catch_goldfish",
					enabled: true,
					mode: "custom",
					minScore: 500,
					custom: {
						voiceSlot: "happy_slot",
						performanceId: "perf_cheer",
						bubbleText: "好厉害呀！",
						durationMs: 3000,
					},
				},
				{
					eventKey: "crisis_alert",
					enabled: true,
					mode: "custom",
					custom: {
						voiceSlot: "danger_slot",
						performanceId: "perf_shock",
						bubbleText: "小心血量呀！",
						durationMs: 2600,
					},
				},
				{
					eventKey: "treasure_found",
					enabled: false,
					mode: "custom",
					custom: { bubbleText: "太棒啦！" },
				},
			],
		},
		record: { bestScore: 0, playCount: 0, lastScore: 0 },
		state: {},
		fileCount: 3,
		totalBytes: 2048,
	};
}

function testParseMinigameInboundMessage(): void {
	const allowed = new Set(["round_start", "crisis_alert"]);

	assertEqual(
		parseMinigameInboundMessage({ channel: "wrong", type: "ready" }, allowed),
		null,
		"wrong channel must be rejected",
	);
	assertEqual(
		parseMinigameInboundMessage(
			{ channel: MINIGAME_POSTMESSAGE_CHANNEL, type: "event", eventKey: "typo_undeclared" },
			allowed,
		),
		null,
		"undeclared eventKey must be silently rejected for Player parser",
	);
	assertDeepEqual(
		parseMinigameInboundDiagnostic(
			{
				channel: MINIGAME_POSTMESSAGE_CHANNEL,
				type: "event",
				eventKey: "typo_undeclared",
				payload: { step: 2 },
			},
			allowed,
		),
		{
			kind: "undeclared_event",
			eventKey: "typo_undeclared",
			payload: { step: 2 },
		},
		"diagnostic parser surfaces undeclared eventKey for Studio debugging",
	);
	assertEqual(
		parseMinigameInboundDiagnostic(
			{
				channel: MINIGAME_POSTMESSAGE_CHANNEL,
				type: "event",
				eventKey: "round_start",
				eventId: "crisis_alert",
			},
			allowed,
		),
		null,
		"conflicting eventKey and legacy eventId must fail closed",
	);
	assertEqual(
		parseMinigameInboundDiagnostic(
			{
				channel: MINIGAME_POSTMESSAGE_CHANNEL,
				type: "event",
				eventKey: 123,
				eventId: "round_start",
			},
			allowed,
		),
		null,
		"non-string eventKey mixed with valid eventId must fail closed",
	);
	assertEqual(
		parseMinigameInboundDiagnostic(
			{
				channel: MINIGAME_POSTMESSAGE_CHANNEL,
				type: "event",
				eventKey: "round_start",
				eventId: { bad: true },
			},
			allowed,
		),
		null,
		"non-string legacy eventId mixed with valid eventKey must fail closed",
	);
	assertEqual(
		parseMinigameInboundDiagnostic(
			{
				channel: MINIGAME_POSTMESSAGE_CHANNEL,
				type: "event",
				eventKey: null,
				eventId: "round_start",
			},
			allowed,
		),
		null,
		"null eventKey mixed with valid eventId must fail closed",
	);
	assertDeepEqual(
		parseMinigameInboundMessage(
			{
				channel: MINIGAME_POSTMESSAGE_CHANNEL,
				type: "event",
				eventId: "round_start",
				payload: { legacy: true },
			},
			allowed,
		),
		{
			channel: MINIGAME_POSTMESSAGE_CHANNEL,
			type: "event",
			eventKey: "round_start",
			payload: { legacy: true },
		},
		"legacy offline SDK eventId normalizes to canonical eventKey",
	);
	assertEqual(
		parseMinigameInboundMessage(
			{
				channel: MINIGAME_POSTMESSAGE_CHANNEL,
				type: "event",
				eventKey: "round_start",
				payload: { junk: "a".repeat(5000) },
			},
			allowed,
		),
		null,
		"payload over 4KB must be rejected",
	);
	assertEqual(
		parseMinigameInboundMessage(
			{
				channel: MINIGAME_POSTMESSAGE_CHANNEL,
				type: "event",
				eventKey: "round_start",
				payload: { zh: "鱼".repeat(1500) },
			},
			allowed,
		),
		null,
		"multi-byte UTF-8 payload over 4KB byte budget must be rejected",
	);
	assertEqual(
		parseMinigameInboundMessage(
			{ channel: MINIGAME_POSTMESSAGE_CHANNEL, type: "report_score", score: -10 },
			allowed,
		),
		null,
		"negative score must be rejected",
	);
	assertEqual(
		parseMinigameInboundMessage(
			{ channel: MINIGAME_POSTMESSAGE_CHANNEL, type: "report_score", score: Number.NaN },
			allowed,
		),
		null,
		"NaN score must be rejected",
	);
	assertEqual(
		parseMinigameInboundMessage(
			{
				channel: MINIGAME_POSTMESSAGE_CHANNEL,
				type: "report_score",
				score: Number.POSITIVE_INFINITY,
			},
			allowed,
		),
		null,
		"Infinity score must be rejected",
	);
	const zeroScore = parseMinigameInboundMessage(
		{ channel: MINIGAME_POSTMESSAGE_CHANNEL, type: "report_score", score: 0 },
		allowed,
	);
	assert(
		zeroScore !== null && zeroScore.type === "report_score" && zeroScore.score === 0,
		"zero score must parse cleanly",
	);
	const clampedScore = parseMinigameInboundMessage(
		{
			channel: MINIGAME_POSTMESSAGE_CHANNEL,
			type: "report_score",
			score: MINIGAME_MAX_SCORE + 500,
		},
		allowed,
	);
	assert(
		clampedScore !== null &&
			clampedScore.type === "report_score" &&
			clampedScore.score === MINIGAME_MAX_SCORE,
		"oversized score must clamp to MINIGAME_MAX_SCORE",
	);
	assertEqual(
		parseMinigameInboundMessage(
			{
				channel: MINIGAME_POSTMESSAGE_CHANNEL,
				type: "event",
				eventKey: "round_start",
				payload: new Date(),
			},
			allowed,
		),
		null,
		"non-plain Date object payload must be rejected",
	);

	const validEvent = parseMinigameInboundMessage(
		{
			channel: MINIGAME_POSTMESSAGE_CHANNEL,
			type: "event",
			eventKey: "crisis_alert",
			payload: { hp: 1 },
		},
		allowed,
	);
	assertDeepEqual(
		validEvent,
		{
			channel: MINIGAME_POSTMESSAGE_CHANNEL,
			type: "event",
			eventKey: "crisis_alert",
			payload: { hp: 1 },
		},
		"valid event must parse cleanly",
	);

	const validScore = parseMinigameInboundMessage(
		{
			channel: MINIGAME_POSTMESSAGE_CHANNEL,
			type: "report_score",
			score: 1234.9,
		},
		allowed,
	);
	assert(validScore !== null && validScore.type === "report_score", "valid score must parse");
	assertEqual(validScore.score, 1234, "score should be floored to integer");
}

function testComputeMinigameFrameBox(): void {
	const portrait = computeMinigameFrameBox(
		{ orientation: "portrait", baseWidth: 360, baseHeight: 560 },
		340,
		520,
	);
	assert(portrait.width <= 340 && portrait.height <= 520, "portrait box fits bounds");
	assert(portrait.scale < 1, "portrait scales down when viewport is tighter");
	assert(
		Math.abs(portrait.width / portrait.height - 360 / 560) < 0.02,
		"portrait aspect ratio preserved",
	);

	// Spacious viewport MUST clamp scale to 1 (never stretch beyond declared baseWidth x baseHeight).
	const fixedPortrait = computeMinigameFrameBox(
		{ orientation: "portrait", baseWidth: 360, baseHeight: 560 },
		1200,
		900,
	);
	assertEqual(fixedPortrait.width, 360, "fixed portrait width does not upscale");
	assertEqual(fixedPortrait.height, 560, "fixed portrait height does not upscale");
	assertEqual(fixedPortrait.scale, 1, "fixed portrait scale stays strictly 1");

	const fixedLandscape = computeMinigameFrameBox(
		{ orientation: "landscape", baseWidth: 600, baseHeight: 360 },
		1200,
		900,
	);
	assertEqual(fixedLandscape.width, 600, "fixed landscape width does not upscale");
	assertEqual(fixedLandscape.height, 360, "fixed landscape height does not upscale");
	assertEqual(fixedLandscape.scale, 1, "fixed landscape scale stays strictly 1");

	const landscape = computeMinigameFrameBox(
		{ orientation: "landscape", baseWidth: 640, baseHeight: 360 },
		560,
		400,
	);
	assertEqual(landscape.width, 560, "landscape width matches bound");
	assertEqual(landscape.height, 315, "landscape height matches 16:9 ratio");

	// Tight short-screen laptop bound (e.g. 14-inch 150% DPI drawer maxHeight=224 -> innerMaxH=144) never overflows.
	const tightShort = computeMinigameFrameBox(
		{ orientation: "landscape", baseWidth: 600, baseHeight: 360 },
		620,
		144,
	);
	assert(
		tightShort.height <= 144 && tightShort.width <= 620,
		"tight short screen clamps without overflow",
	);
	assertEqual(tightShort.height, 144, "tight short screen fills exact available height");
	assertEqual(tightShort.width, 240, "tight short screen preserves 5:3 ratio");

	// Orientation constants stay aligned with backend manifest.go bounds.
	assertEqual(MINIGAME_PORTRAIT_MIN_WIDTH, 240, "portrait min width");
	assertEqual(MINIGAME_PORTRAIT_MAX_WIDTH, 460, "portrait max width");
	assertEqual(MINIGAME_PORTRAIT_MIN_HEIGHT, 320, "portrait min height");
	assertEqual(MINIGAME_PORTRAIT_MAX_HEIGHT, 600, "portrait max height");
	assertEqual(MINIGAME_LANDSCAPE_MIN_WIDTH, 360, "landscape min width");
	assertEqual(MINIGAME_LANDSCAPE_MAX_WIDTH, 640, "landscape max width");
	assertEqual(MINIGAME_LANDSCAPE_MIN_HEIGHT, 220, "landscape min height");
	assertEqual(MINIGAME_LANDSCAPE_MAX_HEIGHT, 420, "landscape max height");
}

function testMinigameEventDispatcher(): void {
	const game = makeDemoGame();
	let now = 10_000;
	const dispatcher = new MinigameEventDispatcher({ clock: () => now });

	// Score threshold blocks milestone below 500.
	assertDeepEqual(
		dispatcher.evaluate({ game, eventKey: "catch_goldfish", payload: { score: 200 } }),
		{ accepted: false, reason: "score_below_min" },
		"minScore gate rejects below threshold",
	);

	// Disabled binding rejected.
	assertDeepEqual(
		dispatcher.evaluate({ game, eventKey: "treasure_found" }),
		{ accepted: false, reason: "disabled" },
		"disabled binding rejected",
	);

	// Active AI voice call / conversation blocks even priority-0 crisis.
	assertDeepEqual(
		dispatcher.evaluate({ game, eventKey: "crisis_alert", conversationBusy: true }),
		{ accepted: false, reason: "conversation_busy" },
		"conversationBusy protects AI voice call",
	);

	// Normal priority-1 custom event accepted at score >= 500 and synthesizes custom rule.
	const first = dispatcher.evaluate({
		game,
		eventKey: "catch_goldfish",
		payload: { score: 600 },
	});
	assert(first.accepted, "catch_goldfish >= 500 accepted");
	assertEqual(first.mode, "custom", "catch_goldfish mode is custom");
	assertDeepEqual(
		first.synthesizedRule?.triggers,
		[{ type: "manual_play" }],
		"synthesized rule uses bare manual_play trigger",
	);
	assertEqual(first.synthesizedRule?.steps?.[0]?.voiceSlot, "happy_slot", "voiceSlot synthesized");
	dispatcher.commit(first);

	// 1 second later: another priority-1 event is throttled by 4000ms global window.
	now += 1000;
	assertDeepEqual(
		dispatcher.evaluate({ game, eventKey: "round_start" }),
		{ accepted: false, reason: "global_throttle" },
		"normal event blocked during global throttle",
	);

	// Still within 4000ms window: urgent priority-0 crisis preempts prior priority-1 event!
	now += 500;
	const urgent = dispatcher.evaluate({ game, eventKey: "crisis_alert", payload: { hp: 1 } });
	assert(urgent.accepted, "priority-0 crisis preempts priority-1 within global throttle");
	assertEqual(urgent.forcePreempt, true, "urgent crisis sets forcePreempt");
	assertEqual(
		urgent.synthesizedRule?.steps?.[0]?.performanceId,
		"perf_shock",
		"crisis synthesized rule keeps configured performanceId",
	);
	assertEqual(
		urgent.synthesizedRule?.steps?.[0]?.voiceSlot,
		"danger_slot",
		"crisis synthesized rule keeps voiceSlot",
	);
	dispatcher.commit(urgent);

	// Repeat crisis within 4000ms cooldown is rejected by event_cooldown.
	now += 1000;
	assertDeepEqual(
		dispatcher.evaluate({ game, eventKey: "crisis_alert" }),
		{ accepted: false, reason: "event_cooldown" },
		"repeat urgent event blocked by per-event cooldown",
	);

	// After global throttle elapses, rule-mode binding forwards ruleId cleanly.
	now += 4500;
	const ruleHit = dispatcher.evaluate({ game, eventKey: "round_start" });
	assert(ruleHit.accepted, "rule-mode event accepted after throttle");
	assertEqual(ruleHit.mode, "rule", "rule mode returned");
	assertEqual(ruleHit.ruleId, "rule_cheer", "ruleId forwarded");

	// Uncommitted failed playback (e.g. deleted rule returning false) must NOT lock subsequent valid events.
	const runtime = new PetRuleRuntimeController({ clock: () => now });
	runtime.setRuleBundle({ rules: [], versionTag: "empty" });
	const missingPlayed = ruleHit.ruleId ? runtime.dispatchRuleById(ruleHit.ruleId) : false;
	assertEqual(missingPlayed, false, "missing rule should fail to play");
	// Do NOT commit because playback returned false -> immediate next valid event succeeds!
	const immediateNext = dispatcher.evaluate({
		game,
		eventKey: "catch_goldfish",
		payload: { score: 800 },
	});
	assert(immediateNext.accepted, "uncommitted failed rule must not lock global throttle");
	assert(
		immediateNext.synthesizedRule != null &&
			runtime.playRuleDirect(immediateNext.synthesizedRule, {
				forcePreempt: immediateNext.forcePreempt,
			}),
		"synthesized rule plays cleanly on PetRuleRuntimeController",
	);
	dispatcher.commit(immediateNext);
	// While minigame drawer holds externalLock, passive/normal triggers are blocked while forcePreempt companion rules play cleanly.
	runtime.setRuleBundle({
		rules: [
			{
				id: "rule_poke_blocked",
				name: "戳一戳",
				enabled: true,
				cooldownMs: 0,
				weight: 10,
				triggers: [{ type: "poke" }],
				steps: [{ kind: "perform", durationMs: 2000, bubbleText: "戳到啦" }],
			},
			{
				id: "rule_cheer",
				name: "开局加油",
				enabled: true,
				cooldownMs: 0,
				weight: 10,
				triggers: [{ type: "manual_play" }],
				steps: [{ kind: "perform", durationMs: 2000, bubbleText: "加油加油！" }],
			},
		],
		versionTag: "lock-test",
	});
	runtime.clearActiveRule({ reason: "cleared", nowMs: now });
	runtime.setExternalLock(true);
	assertEqual(runtime.getSnapshot().externalLocked, true, "externalLocked reflected in snapshot");
	assertEqual(
		runtime.dispatchPoke(now + 2000),
		false,
		"normal poke blocked while externalLocked=true",
	);
	assertEqual(
		runtime.dispatchRuleById("rule_cheer", { nowMs: now + 2000 }),
		false,
		"dispatchRuleById without forcePreempt blocked while externalLocked=true",
	);
	assertEqual(
		runtime.dispatchRuleById("rule_cheer", { nowMs: now + 2000, forcePreempt: true }),
		true,
		"minigame companion rule with forcePreempt=true allowed while externalLocked=true",
	);
	assertEqual(
		runtime.getSnapshot().activeExecution?.ruleId,
		"rule_cheer",
		"forcePreempt rule_cheer active",
	);
	assert(
		immediateNext.synthesizedRule != null &&
			runtime.playRuleDirect(immediateNext.synthesizedRule, {
				nowMs: now + 2100,
				forcePreempt: true,
			}),
		"minigame synthesized rule plays cleanly via forcePreempt while externalLocked=true",
	);
	runtime.setExternalLock(false);
	runtime.dispose();

	// Explicit cooldownMs = 0 overrides non-zero defaultCooldownMs (value semantics check).
	const zeroCdGame: MinigameView = {
		...game,
		bindings: {
			...game.bindings,
			globalThrottleMs: 0,
			bindings: [
				{
					eventKey: "crisis_alert",
					enabled: true,
					mode: "custom",
					cooldownMs: 0,
					custom: { bubbleText: "连续提醒" },
				},
			],
		},
	};
	const zeroDispatcher = new MinigameEventDispatcher({ clock: () => now });
	const z1 = zeroDispatcher.evaluate({ game: zeroCdGame, eventKey: "crisis_alert" });
	assert(z1.accepted, "first cooldownMs=0 hit accepted");
	zeroDispatcher.commit(z1);
	now += 100;
	const z2 = zeroDispatcher.evaluate({ game: zeroCdGame, eventKey: "crisis_alert" });
	assert(z2.accepted, "explicit cooldownMs=0 must not fall back to defaultCooldownMs=4000");

	// Explicit minScore = 0 allows score 0; empty events:[] rejects cleanly as undeclared.
	const minScoreZeroGame: MinigameView = {
		...game,
		bindings: {
			...game.bindings,
			globalThrottleMs: 0,
			bindings: [
				{
					eventKey: "catch_goldfish",
					enabled: true,
					mode: "custom",
					minScore: 0,
					custom: { bubbleText: "零分也鼓励" },
				},
			],
		},
	};
	const msDispatcher = new MinigameEventDispatcher({ clock: () => now });
	assert(
		msDispatcher.evaluate({
			game: minScoreZeroGame,
			eventKey: "catch_goldfish",
			payload: { score: 0 },
		}).accepted,
		"explicit minScore=0 must accept score 0",
	);
	const emptyEventsGame: MinigameView = { ...game, events: [] };
	assertDeepEqual(
		msDispatcher.evaluate({ game: emptyEventsGame, eventKey: "round_start" }),
		{ accepted: false, reason: "unknown_event" },
		"empty events game rejects eventKey as unknown_event",
	);
}

function testMinigameCustomReactionRulesAndAdmission(): void {
	const live2dPerf = {
		id: "perf_cheer",
		name: "欢呼演出",
		description: "",
		builtin: false,
		kind: "live2d_performance" as const,
		fps: 0,
		loop: false,
		fadeMs: 0,
		placement: { offsetX: 0, offsetY: 0, scale: 1, rotation: 0 },
		frameCount: 0,
		frames: [],
		versionTag: "v1",
		live2d: { expression: "Happy", motionGroup: "TapBody", motionLoop: true },
		stageEffect: "bounce" as const,
		propOverlayIds: ["prop_star"],
	};
	const pose = {
		id: "pose_cheer",
		name: "加油",
		description: "",
		builtin: false,
		kind: "pose_override" as const,
		fps: 8,
		loop: true,
		fadeMs: 120,
		placement: { offsetX: 0, offsetY: 0, scale: 1, rotation: 0 },
		frameCount: 1,
		frames: [
			{
				filename: "1.png",
				url: "/1.png",
				mimeType: "image/png",
				width: 100,
				height: 100,
				sizeBytes: 10,
			},
		],
		versionTag: "v1",
	};
	const prop = {
		...pose,
		id: "prop_star",
		name: "星星",
		kind: "prop_overlay" as const,
	};
	const catalog = {
		expressions: ["Happy"],
		motionGroups: ["TapBody"],
		animations: [live2dPerf, pose, prop],
		items: [],
		voicePack: null,
	};

	// Pure performanceId rule synthesis: trims optional fields and clamps duration.
	const rule = synthesizeMinigameCustomRule(
		"goldfish",
		{ key: "win", label: "胜利", priority: 0 },
		{
			performanceId: " perf_cheer ",
			voiceSlot: " happy_slot ",
			bubbleText: " 漂亮！ ",
			durationMs: 100,
		},
	);
	assertEqual(rule.id, "minigame:goldfish:win", "synthesized rule id encodes game and event");
	assertEqual(rule.name, "小游戏陪玩 · 胜利", "synthesized rule name uses event label");
	assertDeepEqual(
		rule.triggers,
		[{ type: "manual_play" }],
		"synthesized rule triggers manual_play",
	);
	assertEqual(rule.steps?.length, 1, "synthesized rule has exactly one perform step");
	assertEqual(rule.steps?.[0]?.kind, "perform", "synthesized step kind is perform");
	assertEqual(rule.steps?.[0]?.performanceId, "perf_cheer", "performanceId is trimmed");
	assertEqual(rule.steps?.[0]?.voiceSlot, "happy_slot", "voiceSlot is trimmed");
	assertEqual(rule.steps?.[0]?.bubbleText, "漂亮！", "bubbleText is trimmed");
	assertEqual(rule.steps?.[0]?.durationMs, 500, "durationMs below 500 clamps to 500");
	const longRule = synthesizeMinigameCustomRule(
		"goldfish",
		{ key: "long", label: "长演出", priority: 1 },
		{ durationMs: 999999 },
	);
	assertEqual(longRule.steps?.[0]?.durationMs, 30000, "durationMs above 30000 clamps to 30000");
	assertEqual(longRule.steps?.[0]?.performanceId, undefined, "empty performanceId omitted");
	const defaultRule = synthesizeMinigameCustomRule(
		"goldfish",
		{ key: "default", label: "默认", priority: 1 },
		{},
	);
	assertEqual(defaultRule.steps?.[0]?.durationMs, 3200, "missing durationMs defaults to 3200");
	assertEqual(defaultRule.steps?.[0]?.voiceSlot, undefined, "missing voiceSlot omitted");
	assertEqual(defaultRule.steps?.[0]?.bubbleText, undefined, "missing bubbleText omitted");

	// Live2D performance preview resolves through the shared step asset chain.
	const preview = resolveMinigameCustomPreview(
		{ performanceId: "perf_cheer", bubbleText: "漂亮！", durationMs: 1000 },
		catalog,
	);
	assertEqual(preview.performanceId, "perf_cheer", "preview carries performanceId");
	assertEqual(preview.performance?.id, "perf_cheer", "preview resolves live2d performance");
	assertEqual(preview.expression, "Happy", "preview resolves performance expression");
	assertEqual(preview.motionGroup, "TapBody", "preview resolves performance motionGroup");
	assertEqual(preview.motionLoop, true, "preview preserves motionLoop");
	assertEqual(preview.stageEffect, "bounce", "preview resolves performance stageEffect");
	assertEqual(preview.propOverlayIds.join(","), "prop_star", "preview resolves propOverlays");
	assertEqual(preview.bubbleText, "漂亮！", "preview preserves bubbleText");

	// Pose override performance preview resolves poseAnimation with usable frames.
	const posePreview = resolveMinigameCustomPreview({ performanceId: "pose_cheer" }, catalog);
	assertEqual(posePreview.performance?.id, "pose_cheer", "pose preview resolves performance");
	assertEqual(posePreview.poseAnimation?.id, "pose_cheer", "pose preview resolves poseAnimation");

	// Missing performanceId degrades gracefully to bubble/voice only.
	const missingPreview = resolveMinigameCustomPreview(
		{ performanceId: "perf_deleted", bubbleText: "还在" },
		catalog,
	);
	assertEqual(missingPreview.performance, null, "deleted performance does not resolve");
	assert(
		missingPreview.missingRefs.includes("performance:perf_deleted"),
		"missing performance recorded",
	);
	assertEqual(missingPreview.bubbleText, "还在", "missing performance keeps bubbleText");

	// Player runtime resolves synthesized rule through the catalog only (no inline channel remains).
	const runtime = new PetRuleRuntimeController({ clock: () => 1000 });
	runtime.setCatalog(catalog);
	const played = runtime.playRuleDirect(rule, { nowMs: 1000 });
	assertEqual(played, true, "playRuleDirect plays synthesized performance rule");
	assertEqual(
		runtime.getSnapshot().activeStepResolution?.performance?.id,
		"perf_cheer",
		"runtime resolves catalog performance",
	);
	assertEqual(
		runtime.getSnapshot().activeStepResolution?.expression,
		"Happy",
		"runtime resolves performance expression",
	);
	assertEqual(
		runtime.getSnapshot().activeStepResolution?.motionLoop,
		true,
		"runtime preserves motionLoop",
	);
	runtime.tick(5000);
	assertEqual(
		runtime.getSnapshot().activeExecution,
		null,
		"rule finishes after clamped 500ms duration",
	);

	const missingRuntimeRule = synthesizeMinigameCustomRule(
		"goldfish",
		{ key: "gone", label: "失效演出", priority: 1 },
		{ performanceId: "perf_not_in_catalog", bubbleText: "安全降级" },
	);
	assertEqual(
		runtime.playRuleDirect(missingRuntimeRule, { nowMs: 3000 }),
		true,
		"rule with missing performance still plays",
	);
	assertEqual(
		runtime.getSnapshot().activeStepResolution?.performance,
		null,
		"runtime degrades missing performance to null",
	);
	assertEqual(
		runtime.getSnapshot().activeStepResolution?.bubbleText,
		"安全降级",
		"runtime keeps bubbleText when performance missing",
	);
	runtime.dispose();

	// Shared rule admission: only pure perform steps (steps + afterSteps) may bind to minigames.
	assertEqual(
		isRuleSupportedForMinigame({ steps: [{ kind: "perform", durationMs: 1000 }] }),
		true,
		"perform-only rule supported",
	);
	assertEqual(
		isRuleSupportedForMinigame({
			steps: [{ kind: "perform", durationMs: 1000 }],
			afterSteps: [{ kind: "perform", durationMs: 500 }],
		}),
		true,
		"perform-only steps and afterSteps supported",
	);
	assertEqual(
		isRuleSupportedForMinigame({ steps: [{ kind: "interactive" }] }),
		false,
		"interactive step rejected",
	);
	assertEqual(
		isRuleSupportedForMinigame({ steps: [{ kind: "move" }] }),
		false,
		"move step rejected",
	);
	assertEqual(
		isRuleSupportedForMinigame({
			steps: [{ kind: "perform", durationMs: 1000 }],
			afterSteps: [{ kind: "interactive" }],
		}),
		false,
		"interactive afterStep rejected",
	);
	assertEqual(
		isRuleSupportedForMinigame({
			steps: [{ kind: "perform", durationMs: 1000 }],
			afterSteps: [{ kind: "move" }],
		}),
		false,
		"move afterStep rejected",
	);
	assertEqual(isRuleSupportedForMinigame({}), true, "rule without steps is vacuously supported");
}

function testBuildMinigameInitMessageCarriesState(): void {
	const game: MinigameView = { ...makeDemoGame(), state: { save: { level: 3 }, flag: true } };
	const init = buildMinigameInitMessage(game, { theme: "cream", muted: true });
	assertEqual(init.type, "init", "init message type");
	assertEqual(init.muted, true, "init message muted flag");
	assertDeepEqual(
		init.state,
		{ save: { level: 3 }, flag: true },
		"init message carries the game's persisted state map",
	);
	const empty = buildMinigameInitMessage(makeDemoGame(), { theme: "cream", muted: false });
	assertDeepEqual(empty.state, {}, "init message state is an empty object when nothing is saved");
}

testParseMinigameInboundMessage();
testBuildMinigameInitMessageCarriesState();
testComputeMinigameFrameBox();
testMinigameEventDispatcher();
testMinigameCustomReactionRulesAndAdmission();
console.log("minigame.test.ts passed");
