import { CompanionApiClient, StudioApiClient } from "./api.ts";
import {
	DEFAULT_PET_ANIMATION_FADE_MS,
	clampAnimationFadeMs,
	resolvePetMotionStyleCss,
} from "./petAssets.ts";
import { resolveEffectiveEquippedItems } from "./petEquipSlots.ts";
import {
	PetLocalStateStore,
	type PetLocalStorageLike,
	evaluateRuleConditions,
} from "./petLocalState.ts";
import {
	DEFAULT_MOVE_DURATION_MS,
	DEFAULT_MOVE_SPEED_PX,
	MOVE_STEP_SAFETY_GRACE_MS,
	computeIdlePoolWeightShares,
	normalizeMoveStepConfig,
	validateMoveStepConfig,
} from "./petMoveStep.ts";
import {
	POST_PERFORMANCE_GUARD_MS,
	type PetRuleClearedEvent,
	PetRuleRuntimeController,
	type PetRuleStepAppliedEvent,
	canPreemptActiveExecution,
	isUserActiveTrigger,
	shouldPlayFoodChewMouthAnimation,
} from "./petRuleRuntime.ts";
import {
	CursorOrbitTracker,
	MultiRuleCursorOrbitTracker,
	PET_RULES_MAX_COUNT,
	PET_RULE_DEFAULT_PREVIEW_INTERACTIVE_MS,
	PET_RULE_NAME_MAX_RUNES,
	PET_RULE_PANEL_ICON_MAX_RUNES,
	PET_RULE_PANEL_LABEL_MAX_RUNES,
	PET_RULE_QUICK_ACTION_LABEL_MAX_RUNES,
	PET_RULE_STEP_BUBBLE_MAX_RUNES,
	PET_RULE_WEIGHT_MAX,
	PET_RULE_WEIGHT_MIN,
	PET_STATE_VARS_MAX_COUNT,
	PET_TRIGGER_SPECS,
	type PetAssetCatalog,
	type PetRuleTriggerEvent,
	advanceRuleExecution,
	buildRuleTimeline,
	buildScheduleTriggerKey,
	computeRuleSpecificity,
	countUnicodeRunes,
	formatScheduleDateKey,
	formatScheduleTimeHHMM,
	getPetTriggerSpec,
	invertDesktopShellGazeToStagePoint,
	isRuleOnCooldown,
	isValidItemCategorySlug,
	isValidRuleSlug,
	matchPetRules,
	matchesRuleTrigger,
	normalizeRuleWeight,
	normalizeScheduleHHMM,
	pickWeightedRule,
	reconcileRuleBundleDraftSync,
	resolveStepAssetsGracefully,
	selectQuickPanelRules,
	shouldTriggerScheduleMinute,
	startRuleExecution,
	validatePetRuleBundleForSave,
} from "./petRules.ts";
import type {
	PetAnimationView,
	PetInteractionRule,
	PetItemView,
	PetRuleListResponse,
	PetRuleStep,
	PetStateVarSpec,
	VoicePackView,
} from "./protocol.ts";
import defaultRulesJson from "./testdata/sample-rules.json" with { type: "json" };

function assert(condition: unknown, message: string): asserts condition {
	if (!condition) {
		throw new Error(`Assertion failed: ${message}`);
	}
}

function assertEqual<T>(actual: T, expected: T, message: string): void {
	if (actual !== expected) {
		throw new Error(
			`Assertion failed (${message}): expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`,
		);
	}
}

function makeRule(overrides: Partial<PetInteractionRule> = {}): PetInteractionRule {
	return {
		id: "rule-demo",
		name: "示例规则",
		enabled: true,
		cooldownMs: 0,
		weight: 10,
		triggers: [{ type: "poke" }],
		steps: [
			{ kind: "perform", durationMs: 1200, performanceId: "perf_happy", bubbleText: "嘿嘿！" },
		],
		...overrides,
	};
}

function makeAnimation(overrides: Partial<PetAnimationView> = {}): PetAnimationView {
	return {
		id: "anim-pose-1",
		name: "晕倒姿势",
		description: "",
		builtin: false,
		kind: "pose_override",
		fps: 8,
		loop: true,
		fadeMs: 200,
		placement: { offsetX: 0, offsetY: 0, scale: 1, rotation: 0, motionStyle: "none" },
		frameCount: 1,
		frames: [
			{
				filename: "f1.png",
				url: "/api/pet/animations/anim-pose-1/v1/frames/f1.png",
				mimeType: "image/png",
				width: 256,
				height: 256,
				sizeBytes: 2048,
			},
		],
		versionTag: "v1",
		...overrides,
	};
}

function makeItem(overrides: Partial<PetItemView> = {}): PetItemView {
	return {
		id: "hat_christmas",
		name: "圣诞小红帽",
		description: "",
		builtin: true,
		category: "headwear",
		enabled: true,
		draggable: true,
		preferredZone: "head",
		inventoryOrder: 10,
		equippable: {
			slot: "head",
			anchor: { offsetX: 0, offsetY: -0.35, scale: 0.7, rotation: 0 },
		},
		fps: 8,
		frameCount: 1,
		frames: [
			{
				filename: "frame_001.png",
				url: "/api/pet/items/hat_christmas/v1/frames/frame_001.png",
				mimeType: "image/png",
				width: 256,
				height: 256,
				sizeBytes: 4096,
			},
		],
		versionTag: "v1",
		...overrides,
	};
}

function makeMemoryStorage(): PetLocalStorageLike & { dump(): Record<string, string> } {
	const map = new Map<string, string>();
	return {
		getItem(key: string): string | null {
			return map.has(key) ? (map.get(key) ?? null) : null;
		},
		setItem(key: string, value: string): void {
			map.set(key, value);
		},
		removeItem(key: string): void {
			map.delete(key);
		},
		dump(): Record<string, string> {
			return Object.fromEntries(map.entries());
		},
	};
}

function makeVoicePack(overrides: Partial<VoicePackView> = {}): VoicePackView {
	return {
		packId: "local-pack",
		readonly: false,
		versionTag: "v1",
		slots: [
			{
				slot: "poke_happy",
				label: "戳一戳开心",
				lines: [
					{
						id: "p1",
						text: "别戳啦好痒！",
						bubbleText: "别戳啦好痒呀~",
						speakerSlot: "muxiaokui",
						audioReady: true,
						audioUrl: "/api/pack/active/voice-pack/audio/p1",
					},
					{
						id: "p2",
						text: "再戳我要反击咯",
						bubbleText: "再戳我要反击咯！",
						speakerSlot: "muxiaokui",
						audioReady: true,
						audioUrl: "/api/pack/active/voice-pack/audio/p2",
					},
					{
						id: "p3",
						text: "未合成音频台词",
						bubbleText: "未合成台词",
						speakerSlot: "muxiaokui",
						audioReady: false,
					},
				],
			},
			{
				slot: "silent_slot",
				label: "尚未合成语音",
				lines: [
					{
						id: "s1",
						text: "还没配音但有台词",
						bubbleText: "肚子咕咕叫啦~",
						speakerSlot: "muxiaokui",
						audioReady: false,
					},
				],
			},
		],
		...overrides,
	};
}

function testAllTenTriggerMatchers(): void {
	// 1. item_drop & item_tease
	assertEqual(
		matchesRuleTrigger(
			{ type: "item_drop", itemCategory: "food", zone: "mouth" },
			{
				type: "item_drop",
				itemId: "snack_meat_bun",
				itemCategory: "food",
				zone: "mouth",
			},
		),
		true,
		"item_drop matches category + concrete zone",
	);
	assertEqual(
		matchesRuleTrigger(
			{ type: "item_drop", itemCategory: "food", zone: "mouth" },
			{
				type: "item_drop",
				itemId: "snack_meat_bun",
				itemCategory: "food",
				zone: "head",
			},
		),
		false,
		"item_drop rejects wrong zone",
	);
	assertEqual(
		matchesRuleTrigger(
			{ type: "item_drop", itemId: "hat_christmas", zone: "any" },
			{
				type: "item_drop",
				itemId: "hat_christmas",
				itemCategory: "headwear",
				zone: "head",
			},
		),
		true,
		"item_drop matches exact itemId + zone any",
	);
	assertEqual(
		matchesRuleTrigger(
			{ type: "item_tease", itemCategory: "food", zone: "mouth" },
			{
				type: "item_tease",
				itemId: "snack_tanghulu",
				itemCategory: "food",
				zone: "mouth",
			},
		),
		true,
		"item_tease matches category + zone",
	);
	assertEqual(
		matchesRuleTrigger(
			{ type: "item_drop", itemId: "hat_christmas", zone: "head" },
			{
				type: "item_drop",
				itemId: "hat_birthday",
				itemCategory: "headwear",
				zone: "head",
			},
		),
		false,
		"item_drop rejects mismatched itemId",
	);

	// 2. poke
	assertEqual(matchesRuleTrigger({ type: "poke" }, { type: "poke" }), true, "poke matches poke");
	assertEqual(
		matchesRuleTrigger({ type: "poke" }, { type: "hover_duration", durationMs: 1000 }),
		false,
		"poke rejects non-poke event",
	);

	// 3. cursor_orbit
	assertEqual(
		matchesRuleTrigger({ type: "cursor_orbit" }, { type: "cursor_orbit", turns: 3 }),
		true,
		"cursor_orbit default minTurns=3 matches 3",
	);
	assertEqual(
		matchesRuleTrigger(
			{ type: "cursor_orbit", minTurns: 3 },
			{ type: "cursor_orbit", turns: 2.9999999999 },
		),
		true,
		"cursor_orbit tolerates float epsilon at exact threshold",
	);
	assertEqual(
		matchesRuleTrigger(
			{ type: "cursor_orbit", minTurns: 3 },
			{ type: "cursor_orbit", turns: 2.95 },
		),
		false,
		"cursor_orbit rejects 2.95 < 3",
	);

	// 4. hover_duration
	assertEqual(
		matchesRuleTrigger(
			{ type: "hover_duration", minMs: 3000 },
			{ type: "hover_duration", durationMs: 3000 },
		),
		true,
		"hover_duration exact minMs match",
	);
	assertEqual(
		matchesRuleTrigger(
			{ type: "hover_duration", minMs: 3000 },
			{ type: "hover_duration", durationMs: 2999 },
		),
		false,
		"hover_duration below minMs rejected",
	);
	assertEqual(
		matchesRuleTrigger({ type: "hover_duration" }, { type: "hover_duration", durationMs: 0 }),
		false,
		"hover_duration 0ms rejected",
	);

	// 5. idle_interval
	assertEqual(
		matchesRuleTrigger(
			{ type: "idle_interval", intervalMs: 45000 },
			{ type: "idle_interval", idleMs: 45000 },
		),
		true,
		"idle_interval meets threshold",
	);
	assertEqual(
		matchesRuleTrigger(
			{ type: "idle_interval", intervalMs: 45000 },
			{ type: "idle_interval", idleMs: 12000 },
		),
		false,
		"idle_interval below threshold rejected",
	);

	// 6. schedule_time
	assertEqual(
		matchesRuleTrigger(
			{ type: "schedule_time", times: ["08:00", "12:00", "18:30"] },
			{ type: "schedule_time", timeHHMM: "8:00" },
		),
		true,
		"schedule_time normalizes single-digit hour",
	);
	assertEqual(
		matchesRuleTrigger(
			{ type: "schedule_time", times: ["08:00", "12:00"] },
			{ type: "schedule_time", timeHHMM: "12:01" },
		),
		false,
		"schedule_time non-matching minute",
	);
	assertEqual(
		matchesRuleTrigger(
			{ type: "schedule_time", times: ["24:00", "12:60"] },
			{ type: "schedule_time", timeHHMM: "24:00" },
		),
		false,
		"schedule_time rejects invalid HH:MM",
	);

	// 7. holiday_date (Gregorian + Lunar + leap-month exclusion)
	assertEqual(
		matchesRuleTrigger(
			{ type: "holiday_date", calendar: "gregorian", month: 12, day: 25 },
			{ type: "holiday_date", date: new Date(2026, 11, 25) },
		),
		true,
		"holiday_date Gregorian Christmas matches",
	);
	assertEqual(
		matchesRuleTrigger(
			{ type: "holiday_date", month: 12, day: 25 },
			{ type: "holiday_date", date: new Date(2026, 11, 25) },
		),
		true,
		"holiday_date defaults to Gregorian",
	);
	assertEqual(
		matchesRuleTrigger(
			{ type: "holiday_date", calendar: "lunar", month: 1, day: 1 },
			{ type: "holiday_date", date: new Date(2026, 1, 17) },
		),
		true,
		"holiday_date Lunar 2026 CNY matches",
	);
	assertEqual(
		matchesRuleTrigger(
			{ type: "holiday_date", calendar: "lunar", month: 8, day: 15 },
			{ type: "holiday_date", date: new Date(2025, 9, 6) },
		),
		true,
		"holiday_date Lunar 2025 Mid-Autumn matches",
	);
	assertEqual(
		matchesRuleTrigger(
			{ type: "holiday_date", calendar: "lunar", month: 6, day: 1 },
			{ type: "holiday_date", date: new Date(2025, 6, 25) },
		),
		false,
		"holiday_date Lunar leap month 6-1 must NOT match non-leap 6-1",
	);
	assertEqual(
		matchesRuleTrigger(
			{ type: "holiday_date", calendar: "lunar", month: 1, day: 31 },
			{ type: "holiday_date", date: new Date(2026, 1, 17) },
		),
		false,
		"holiday_date Lunar day 31 rejected",
	);
	assertEqual(
		matchesRuleTrigger(
			{ type: "holiday_date", calendar: "gregorian", month: 12, day: 25 },
			{ type: "holiday_date", date: new Date(Number.NaN) },
		),
		false,
		"holiday_date invalid Date rejected",
	);

	// 8. manual_play is dispatched strictly via dispatchRuleById and never matches trigger events.
	assertEqual(
		matchesRuleTrigger(
			{ type: "manual_play", panelLabel: "傻笑放空", panelIcon: "🤤" },
			{ type: "poke" },
		),
		false,
		"manual_play trigger returns false for event dispatch",
	);
	assertEqual(
		matchesRuleTrigger({ type: "manual_play" }, {
			type: "manual_play",
		} as unknown as PetRuleTriggerEvent),
		false,
		"manual_play trigger returns false even against forged manual_play event payload",
	);

	// 9. ai_chat_state
	assertEqual(
		matchesRuleTrigger(
			{ type: "ai_chat_state", aiState: "thinking" },
			{ type: "ai_chat_state", aiState: "thinking" },
		),
		true,
		"ai_chat_state thinking matches",
	);
	assertEqual(
		matchesRuleTrigger(
			{ type: "ai_chat_state", aiState: "thinking" },
			{ type: "ai_chat_state", aiState: "speaking" },
		),
		false,
		"ai_chat_state mismatch rejected",
	);

	// Cross-type rejection
	assertEqual(
		matchesRuleTrigger({ type: "ai_chat_state", aiState: "thinking" }, { type: "poke" }),
		false,
		"mismatched trigger type rejected",
	);
}

function testMatchPetRulesCooldownAndWeightedSelection(): void {
	const rDisabled = makeRule({ id: "disabled", enabled: false });
	const rEmptySteps = makeRule({ id: "empty-steps", enabled: true, steps: [] });
	const rCoolingSpecific = makeRule({
		id: "cooling-specific",
		cooldownMs: 5000,
		weight: 50,
		conditions: [{ varKey: "mood_flag", op: "eq", value: true }],
	});
	const rBaseA = makeRule({ id: "base-a", cooldownMs: 2000, weight: 10 });
	const rBaseB = makeRule({ id: "base-b", cooldownMs: 0, weight: 90 });

	const rules = [rDisabled, rEmptySteps, rCoolingSpecific, rBaseA, rBaseB];
	const cooldownMap = new Map<string, number>([
		["cooling-specific", 10_000],
		["base-a", 10_000],
	]);
	const stateVals = { mood_flag: true };

	// At t=12_000: cooling-specific is still on cooldown (2000 < 5000); base-a is exactly off cooldown (2000 >= 2000).
	const matched = matchPetRules(rules, { type: "poke" }, cooldownMap, 12_000, stateVals);
	assertEqual(matched.length, 2, "retains all tied highest-specificity off-cooldown rules");
	assertEqual(matched[0].id, "base-a", "base-a ready at exact cooldown boundary");
	assertEqual(matched[1].id, "base-b", "base-b tied at equal specificity");

	// At t=15_000: cooling-specific comes off cooldown and beats equal-trigger unconditioned rules by pure specificity.
	const matchedAfterCooldown = matchPetRules(
		rules,
		{ type: "poke" },
		cooldownMap,
		15_000,
		stateVals,
	);
	assertEqual(
		matchedAfterCooldown.length,
		1,
		"higher specificity beats unconditioned rules once off cooldown",
	);
	assertEqual(matchedAfterCooldown[0].id, "cooling-specific", "specific rule selected");

	// Record-based cooldownMap & backward clock safety.
	assertEqual(
		isRuleOnCooldown(rCoolingSpecific, { "cooling-specific": 10_000 }, 14_999),
		true,
		"Record cooldownMap suppresses before expiry",
	);
	assertEqual(
		isRuleOnCooldown(rCoolingSpecific, { "cooling-specific": 10_000 }, 9_000),
		false,
		"backward wall-clock jump does not deadlock cooldown",
	);

	// Weighted random selection with deterministic rng.
	assertEqual(pickWeightedRule([]), null, "empty candidates returns null");
	assertEqual(pickWeightedRule([rBaseA])?.id, "base-a", "single candidate returns itself");
	assertEqual(
		pickWeightedRule([rBaseA, rBaseB], () => 0)?.id,
		"base-a",
		"rng=0 selects first candidate (weight 10/100)",
	);
	assertEqual(
		pickWeightedRule([rBaseA, rBaseB], () => 0.099)?.id,
		"base-a",
		"rng=0.099 stays within first bucket",
	);
	assertEqual(
		pickWeightedRule([rBaseA, rBaseB], () => 0.1)?.id,
		"base-b",
		"rng=0.1 crosses into second bucket (weight 90/100)",
	);
	assertEqual(
		pickWeightedRule([rBaseA, rBaseB], () => 1)?.id,
		"base-b",
		"rng=1 clamped safely to last bucket",
	);
	assertEqual(
		pickWeightedRule([rBaseA, rBaseB], () => Number.NaN)?.id,
		"base-a",
		"NaN rng falls back to 0",
	);

	// Pure specificity tie-breaking (including multi-trigger OR best score and conditionMode all vs any).
	const genericHat = makeRule({
		id: "generic-hat",
		triggers: [{ type: "item_drop", itemCategory: "headwear", zone: "head" }],
	});
	const xmasHat = makeRule({
		id: "xmas-hat",
		triggers: [
			{ type: "item_drop", itemCategory: "headwear", zone: "any" },
			{ type: "item_drop", itemId: "hat_christmas", zone: "head" },
		],
	});
	assertEqual(computeRuleSpecificity(genericHat), 2, "category + concrete zone = 2");
	assertEqual(computeRuleSpecificity(xmasHat), 5, "multi-trigger picks highest itemId + zone = 5");
	const dropMatched = matchPetRules(
		[genericHat, xmasHat],
		{
			type: "item_drop",
			itemId: "hat_christmas",
			itemCategory: "headwear",
			zone: "head",
		},
		null,
		20_000,
	);
	assertEqual(dropMatched.length, 1, "higher specificity wins deterministically");
	assertEqual(dropMatched[0].id, "xmas-hat", "exact itemId beats category wildcard");

	// Multi-trigger OR: same rule exposes manual_play to quick panel AND matches idle_interval (even when steps is empty and afterSteps non-empty).
	const orSharedRule = makeRule({
		id: "shared-or-rule",
		triggers: [
			{ type: "manual_play", panelLabel: "傻笑放空", panelIcon: "🤤" },
			{ type: "idle_interval", intervalMs: 90_000 },
		],
		steps: [],
		afterSteps: [{ kind: "perform", durationMs: 2500, bubbleText: "放空中" }],
	});
	assertEqual(
		matchPetRules([orSharedRule], { type: "idle_interval", idleMs: 95_000 }, null, 20_000).length,
		1,
		"multi-trigger OR matches idle_interval trigger even when paired with manual_play and afterSteps-only",
	);

	// Global conditionMode: "all" (+conditions.length * 2) beats "any" (+2) when both match.
	const condAnyRule = makeRule({
		id: "cond-any",
		triggers: [{ type: "item_drop", itemCategory: "food", zone: "mouth" }],
		conditionMode: "any",
		conditions: [
			{ varKey: "feed_count", op: "gte", value: 2 },
			{ varKey: "is_full_fat", op: "eq", value: true },
		],
	});
	const condAllRule = makeRule({
		id: "cond-all",
		triggers: [{ type: "item_drop", itemCategory: "food", zone: "mouth" }],
		conditionMode: "all",
		conditions: [
			{ varKey: "feed_count", op: "gte", value: 2 },
			{ varKey: "is_full_fat", op: "eq", value: true },
		],
	});
	assertEqual(computeRuleSpecificity(condAnyRule), 4, "any conditionMode adds +2 (2 + 2)");
	assertEqual(computeRuleSpecificity(condAllRule), 6, "all conditionMode adds +2*len (2 + 4)");
	const foodDropEv = {
		type: "item_drop" as const,
		itemId: "snack_bun",
		itemCategory: "food",
		zone: "mouth" as const,
	};
	// Only one condition true -> cond-any matches, cond-all does not.
	const onlyOneTrue = matchPetRules([condAnyRule, condAllRule], foodDropEv, null, 20_000, {
		feed_count: 2,
		is_full_fat: false,
	});
	assertEqual(
		onlyOneTrue.length,
		1,
		"only conditionMode=any matches when 1 of 2 conditions is true",
	);
	assertEqual(onlyOneTrue[0].id, "cond-any", "cond-any selected");
	// Both conditions true -> cond-all beats cond-any via higher specificity (+4 vs +2).
	const bothTrue = matchPetRules([condAnyRule, condAllRule], foodDropEv, null, 20_000, {
		feed_count: 2,
		is_full_fat: true,
	});
	assertEqual(bothTrue.length, 1, "cond-all beats cond-any when both match");
	assertEqual(bothTrue[0].id, "cond-all", "cond-all selected");

	// Weight clamping bounds [1, 100].
	assertEqual(normalizeRuleWeight(-10), PET_RULE_WEIGHT_MIN, "negative weight clamped to 1");
	assertEqual(normalizeRuleWeight(0), PET_RULE_WEIGHT_MIN, "zero weight clamped to 1");
	assertEqual(normalizeRuleWeight(Number.NaN), PET_RULE_WEIGHT_MIN, "NaN weight defaults to 1");
	assertEqual(normalizeRuleWeight(999), PET_RULE_WEIGHT_MAX, "huge weight clamped to 100");
}

function testMultiStepExecutionChain(): void {
	const theaterRule = makeRule({
		id: "silly-theater",
		name: "傻笑放空小剧场",
		steps: [
			{
				durationMs: 3000,
				performanceId: "perf_silly_drool",
				voiceSlot: "silly_laugh",
				bubbleText: "嘿嘿嘿……好吃的……",
			},
			{
				durationMs: 2500,
				performanceId: "daze_pose",
				bubbleText: "……刚才我在想啥来着？",
			},
			{
				durationMs: 1200,
				performanceId: "perf_normal_bounce",
				equipItemIds: ["hat_christmas"],
				quickAction: { type: "open_inventory", category: "food", label: "🍙 喂一口" },
			},
		],
	});

	const s0 = startRuleExecution(theaterRule, 1000);
	assertEqual(s0.stepIndex, 0, "starts at step 0");
	assertEqual(s0.totalSteps, 3, "totalSteps = 3");
	assertEqual(s0.stepStartedAtMs, 1000, "step 0 start = 1000");
	assertEqual(s0.stepEndsAtMs, 4000, "step 0 end = 4000");
	assertEqual(s0.currentEffect.performanceId, "perf_silly_drool", "step 0 performanceId");
	assertEqual(s0.currentEffect.quickAction, null, "step 0 has no quickAction");

	// Mid-step tick preserves object reference and reports stepChanged=false.
	const mid = advanceRuleExecution(s0, 3999);
	assertEqual(mid.stepChanged, false, "mid-step stepChanged=false");
	assertEqual(mid.finished, false, "mid-step finished=false");
	assertEqual(mid.next, s0, "mid-step preserves reference");

	// Exact transition to step 1 at t=4000.
	const toStep1 = advanceRuleExecution(s0, 4000);
	assertEqual(toStep1.stepChanged, true, "t=4000 transitions to step 1");
	assertEqual(toStep1.finished, false, "step 1 not finished");
	assert(toStep1.next !== null, "step 1 state non-null");
	assertEqual(toStep1.next.stepIndex, 1, "stepIndex = 1");
	assertEqual(toStep1.next.stepStartedAtMs, 4000, "step 1 start = 4000");
	assertEqual(toStep1.next.stepEndsAtMs, 6500, "step 1 end = 6500");
	assertEqual(toStep1.next.currentEffect.performanceId, "daze_pose", "step 1 performanceId");

	// Frame-skip / backgrounded tab jump: from s0 (t=1000) directly to t=6600 lands on step 2.
	const jumpedToStep2 = advanceRuleExecution(s0, 6600);
	assertEqual(jumpedToStep2.stepChanged, true, "jump triggers stepChanged");
	assertEqual(jumpedToStep2.finished, false, "still inside step 2 (ends at 7700)");
	assert(jumpedToStep2.next !== null, "step 2 non-null");
	assertEqual(jumpedToStep2.next.stepIndex, 2, "landed on step 2");
	assertEqual(jumpedToStep2.next.stepEndsAtMs, 7700, "step 2 ends at 7700");
	assertEqual(
		jumpedToStep2.next.currentEffect.quickAction?.type,
		"open_inventory",
		"step 2 quickAction type preserved",
	);
	assertEqual(
		jumpedToStep2.next.currentEffect.performanceId,
		"perf_normal_bounce",
		"step 2 performanceId preserved",
	);
	assertEqual(
		jumpedToStep2.next.currentEffect.equipItemIds.join(","),
		"hat_christmas",
		"step 2 equipItemIds preserved",
	);

	// Exact finish at t=7700 returns next=null, finished=true.
	const done = advanceRuleExecution(jumpedToStep2.next, 7700);
	assertEqual(done.next, null, "finished returns null state");
	assertEqual(done.stepChanged, true, "finished marks stepChanged=true");
	assertEqual(done.finished, true, "finished=true");

	// Null state and empty steps guards.
	const idleAdvance = advanceRuleExecution(null, 8000);
	assertEqual(idleAdvance.next, null, "null advance stays null");
	assertEqual(idleAdvance.finished, false, "null advance not finished");

	const emptyExec = startRuleExecution(makeRule({ steps: [], afterSteps: [] }), 1000);
	const emptyDone = advanceRuleExecution(emptyExec, 1000);
	assertEqual(emptyDone.next, null, "empty rule terminates cleanly");
	assertEqual(emptyDone.finished, true, "empty rule marks finished");

	// Four-stage linear timeline: active interactive step + after perform step.
	const interactiveRule = makeRule({
		id: "hula-timeline",
		steps: [
			{
				kind: "interactive",
				performanceId: "pose_hula_hoop",
				bubbleText: "点我加速",
				interactive: {
					mode: "tap_accelerate",
					exitMode: "any",
					exitConditions: [{ metric: "energy", op: "gte", value: 18 }],
				},
			},
		],
		afterSteps: [{ kind: "perform", durationMs: 3600, bubbleText: "转累啦" }],
	});
	const timeline = buildRuleTimeline(interactiveRule);
	assertEqual(timeline.length, 2, "timeline flattens steps + afterSteps");
	assertEqual(timeline[0].phase, "active", "index 0 is active");
	assertEqual(timeline[1].phase, "after", "index 1 is after");
	assertEqual(timeline[1].phaseStepIndex, 0, "after phaseStepIndex starts at 0");

	// Default preview mode (Studio): interactive step lasts 4000ms automatically.
	const previewInit = startRuleExecution(interactiveRule, 1000);
	assertEqual(previewInit.phase, "active", "preview starts in active phase");
	assertEqual(
		previewInit.stepEndsAtMs,
		1000 + PET_RULE_DEFAULT_PREVIEW_INTERACTIVE_MS,
		"default previewInteractiveDurationMs is 4000ms",
	);
	const previewAfter = advanceRuleExecution(previewInit, 5000);
	assertEqual(previewAfter.stepChanged, true, "preview advances to after step at 4000ms");
	assertEqual(previewAfter.next?.phase, "after", "entered after phase");
	assertEqual(previewAfter.next?.phaseStepIndex, 0, "after phaseStepIndex=0");
	assertEqual(previewAfter.next?.stepIndex, 1, "timeline stepIndex=1");

	// Runtime mode: previewInteractiveDurationMs = Infinity holds interactive step until forceAdvance.
	const runtimeInit = startRuleExecution(interactiveRule, 1000, {
		previewInteractiveDurationMs: Number.POSITIVE_INFINITY,
	});
	assertEqual(runtimeInit.stepEndsAtMs, Number.POSITIVE_INFINITY, "runtime interactive step holds");
	assertEqual(
		advanceRuleExecution(runtimeInit, 999_999).stepChanged,
		false,
		"time alone never exits Infinity interactive step",
	);
	const forcedNext = advanceRuleExecution(runtimeInit, 8500, { forceAdvance: true });
	assertEqual(forcedNext.stepChanged, true, "forceAdvance transitions out of interactive step");
	assertEqual(forcedNext.next?.phase, "after", "forceAdvance enters after phase");
	assertEqual(forcedNext.next?.stepStartedAtMs, 8500, "after step starts at transition nowMs");
	assertEqual(forcedNext.next?.stepEndsAtMs, 12_100, "after step ends after 3600ms");
}

function testGracefulAssetResolution(): void {
	const live2dPerf = makeAnimation({
		id: "perf-dizzy-loop",
		kind: "live2d_performance",
		frameCount: 0,
		frames: [],
		live2d: { expression: "dizzyeyes", motionGroup: "shakehead", motionLoop: true },
		stageEffect: "head_wobble",
		propOverlayIds: ["sparkle"],
	});
	const live2dPerfMissingInner = makeAnimation({
		id: "perf-broken-inner",
		kind: "live2d_performance",
		frameCount: 0,
		frames: [],
		live2d: { expression: "NonExistentExp", motionGroup: "NonExistentMotion", motionLoop: true },
		propOverlayIds: ["sparkle", "empty-prop", "dizzy-fall", "unknown-prop"],
	});
	const poseAnim = makeAnimation({
		id: "dizzy-fall",
		kind: "pose_override",
		stageEffect: "bounce",
		propOverlayIds: ["sparkle"],
	});
	const emptyPoseAnim = makeAnimation({
		id: "empty-pose",
		kind: "pose_override",
		frameCount: 0,
		frames: [],
	});
	const propSparkle = makeAnimation({ id: "sparkle", kind: "prop_overlay" });
	const propEmpty = makeAnimation({ id: "empty-prop", kind: "prop_overlay", frames: [] });
	const hat = makeItem({ id: "hat_christmas" });
	const brokenHat = makeItem({ id: "broken-hat", frames: [], frameCount: 0 });

	const catalog: PetAssetCatalog = {
		expressions: ["Happy", "DizzyEyes"],
		motionGroups: ["TapBody", "ShakeHead"],
		animations: [
			live2dPerf,
			live2dPerfMissingInner,
			poseAnim,
			emptyPoseAnim,
			propSparkle,
			propEmpty,
		],
		items: [hat, brokenHat],
		voicePack: makeVoicePack(),
	};

	// 1. live2d_performance expands expression, motionGroup, motionLoop, stageEffect, propOverlays.
	const fullStep: PetRuleStep = {
		durationMs: 2000,
		performanceId: "perf-dizzy-loop",
		equipItemIds: ["hat_christmas"],
		voiceSlot: "poke_happy",
	};
	const resolvedFull = resolveStepAssetsGracefully(fullStep, catalog, () => 0.75);
	assertEqual(resolvedFull.missingRefs.length, 0, "no missing refs when all assets exist");
	assertEqual(resolvedFull.performance?.id, "perf-dizzy-loop", "performance attached");
	assertEqual(resolvedFull.expression, "DizzyEyes", "canonical expression name returned");
	assertEqual(resolvedFull.motionGroup, "ShakeHead", "canonical motionGroup name returned");
	assertEqual(resolvedFull.motionLoop, true, "motionLoop propagated from live2d_performance");
	assertEqual(resolvedFull.poseAnimationId, null, "live2d_performance has no poseAnimationId");
	assertEqual(resolvedFull.propOverlayIds.length, 1, "1 prop overlay resolved");
	assertEqual(resolvedFull.equipItems.length, 1, "1 equipItem resolved");
	assertEqual(resolvedFull.equipItems[0]?.id, "hat_christmas", "equipItem resolved");
	assertEqual(resolvedFull.stageEffect, "head_wobble", "stageEffect preserved");
	assertEqual(resolvedFull.voiceLine?.id, "p2", "rng=0.75 selects 2nd audioReady line");
	assertEqual(
		resolvedFull.voiceAudioUrl,
		"/api/pack/active/voice-pack/audio/p2",
		"audioUrl attached",
	);
	assertEqual(
		resolvedFull.bubbleText,
		"再戳我要反击咯！",
		"falls back to selected voice line bubbleText when step.bubbleText omitted",
	);

	// 1b. pose_override expands poseAnimation + bound stageEffect & propOverlays.
	const poseRes = resolveStepAssetsGracefully(
		{ durationMs: 1500, performanceId: "dizzy-fall" },
		catalog,
	);
	assertEqual(poseRes.missingRefs.length, 0, "pose_override has no missing refs");
	assertEqual(poseRes.poseAnimationId, "dizzy-fall", "poseAnimationId resolved");
	assertEqual(poseRes.poseAnimation?.id, "dizzy-fall", "poseAnimation attached");
	assertEqual(poseRes.stageEffect, "bounce", "pose stageEffect propagated");
	assertEqual(poseRes.propOverlayIds.join(","), "sparkle", "pose propOverlays propagated");
	assertEqual(poseRes.motionLoop, false, "pose_override never sets motionLoop");

	// 1c. Empty performanceId gracefully idles with zero missingRefs.
	const idleRes = resolveStepAssetsGracefully({ durationMs: 1000, bubbleText: "发呆中" }, catalog);
	assertEqual(idleRes.missingRefs.length, 0, "empty performanceId has no missing refs");
	assertEqual(idleRes.performance, null, "empty performanceId -> performance null");
	assertEqual(idleRes.expression, null, "empty performanceId -> expression null");
	assertEqual(idleRes.stageEffect, "none", "empty performanceId -> stageEffect none");

	// 1d. Deleted, empty-frame pose, or prop_overlay performanceId safely degrades and reports missingRef.
	for (const badId of ["deleted-perf", "empty-pose", "sparkle"]) {
		const badRes = resolveStepAssetsGracefully({ durationMs: 1000, performanceId: badId }, catalog);
		assertEqual(badRes.performance, null, `${badId} degrades to null performance`);
		assert(badRes.missingRefs.includes(`performance:${badId}`), `${badId} recorded in missingRefs`);
	}

	// 2. Missing inner refs & unsynthesized voice slot degrade silently while preserving bubbleText.
	const degradedStep: PetRuleStep = {
		durationMs: 2000,
		performanceId: "perf-broken-inner",
		equipItemIds: ["hat_christmas", "broken-hat"],
		voiceSlot: "silent_slot",
		bubbleText: "虽然没声音但气泡必须显示！",
		quickAction: {
			type: "trigger_rule",
			ruleId: "rule_hula_hoop_slimming",
			label: "⭕ 转呼啦圈消食",
		},
	};
	const degraded = resolveStepAssetsGracefully(degradedStep, catalog, () => 0);
	assertEqual(degraded.expression, null, "missing expression degrades to null");
	assertEqual(degraded.motionGroup, null, "missing motion degrades to null");
	assertEqual(degraded.motionLoop, false, "missing motion disables motionLoop");
	assertEqual(degraded.propOverlayIds.length, 1, "only valid prop_overlay kept");
	assertEqual(degraded.propOverlayIds[0], "sparkle", "valid sparkle kept");
	assertEqual(
		degraded.equipItemIds.join(","),
		"hat_christmas",
		"valid equipItem kept while broken skipped",
	);
	assertEqual(degraded.equipItems.length, 1, "1 valid equipItem kept");
	assertEqual(degraded.stageEffect, "none", "omitted stageEffect defaults to none");
	assertEqual(degraded.voiceLine, null, "unsynthesized slot skips audio");
	assertEqual(degraded.voiceAudioUrl, null, "unsynthesized slot audioUrl null");
	assertEqual(
		degraded.bubbleText,
		"虽然没声音但气泡必须显示！",
		"explicit step bubbleText strictly preserved despite missing audio",
	);
	assertEqual(degraded.quickAction?.type, "trigger_rule", "quickAction preserved");
	assert(
		degraded.missingRefs.includes("expression:NonExistentExp") &&
			degraded.missingRefs.includes("motionGroup:NonExistentMotion") &&
			degraded.missingRefs.includes("propOverlay:empty-prop") &&
			degraded.missingRefs.includes("propOverlay:dizzy-fall") &&
			degraded.missingRefs.includes("propOverlay:unknown-prop") &&
			degraded.missingRefs.includes("equipItem:broken-hat") &&
			degraded.missingRefs.includes("voiceSlot:silent_slot"),
		`all missing references reported cleanly: ${JSON.stringify(degraded.missingRefs)}`,
	);
	// 3. Missing voicePack entirely still preserves bubbleText and reports missing voiceSlot.
	const noVoiceRes = resolveStepAssetsGracefully(
		{ durationMs: 1000, voiceSlot: "poke_happy", bubbleText: "离线也能冒泡" },
		{ ...catalog, voicePack: null },
	);
	assertEqual(noVoiceRes.voiceAudioUrl, null, "null voicePack skips audio");
	assertEqual(noVoiceRes.bubbleText, "离线也能冒泡", "bubbleText preserved with null voicePack");
	assert(
		noVoiceRes.missingRefs.includes("voiceSlot:poke_happy"),
		"missing voiceSlot reported when voicePack is null",
	);

	// 4. trigger_rule quickAction strictly requires non-empty ruleId (missing/blank ruleId resolves to null).
	const missingRuleIdQa = resolveStepAssetsGracefully(
		{
			durationMs: 1000,
			quickAction: { type: "trigger_rule", ruleId: "   ", label: "缺少规则ID" },
		},
		catalog,
	);
	assertEqual(
		missingRuleIdQa.quickAction,
		null,
		"trigger_rule quickAction with blank ruleId degrades to null",
	);
	const missingFieldQa = resolveStepAssetsGracefully(
		{
			durationMs: 1000,
			quickAction: {
				type: "trigger_rule",
				label: "缺少规则ID字段",
			} as unknown as NonNullable<PetRuleStep["quickAction"]>,
		},
		catalog,
	);
	assertEqual(
		missingFieldQa.quickAction,
		null,
		"trigger_rule quickAction missing ruleId field resolves to null",
	);
}

function testVoiceLineBlankBubbleSuppression(): void {
	const voicePack: VoicePackView = {
		packId: "local-pack",
		readonly: false,
		versionTag: "v1",
		slots: [
			{
				slot: "blank_bubble",
				label: "留空气泡",
				lines: [
					{
						id: "b1",
						text: "朗读文本一",
						bubbleText: "   ",
						speakerSlot: "muxiaokui_calm",
						audioReady: true,
						audioUrl: "/api/pack/active/voice-pack/audio/b1",
					},
					{
						id: "b2",
						text: "朗读文本二",
						bubbleText: "",
						speakerSlot: "muxiaokui_lively",
						audioReady: true,
						audioUrl: "/api/pack/active/voice-pack/audio/b2",
					},
				],
			},
			{
				slot: "mixed_bubble",
				label: "混合气泡",
				lines: [
					{
						id: "m1",
						text: "只有朗读文本",
						bubbleText: "",
						speakerSlot: "muxiaokui_calm",
						audioReady: true,
						audioUrl: "/api/pack/active/voice-pack/audio/m1",
					},
					{
						id: "m2",
						text: "另一句朗读",
						bubbleText: "头顶气泡",
						speakerSlot: "muxiaokui_lively",
						audioReady: true,
						audioUrl: "/api/pack/active/voice-pack/audio/m2",
					},
				],
			},
			{
				slot: "silent_blank",
				label: "未配音且留空",
				lines: [
					{
						id: "s1",
						text: "未配音的朗读文本",
						bubbleText: "",
						speakerSlot: "muxiaokui_calm",
						audioReady: false,
					},
				],
			},
			{
				slot: "silent_bubble",
				label: "未配音有气泡",
				lines: [
					{
						id: "sb1",
						text: "未配音的朗读文本",
						bubbleText: "未配音也能冒泡",
						speakerSlot: "muxiaokui_calm",
						audioReady: false,
					},
				],
			},
		],
	};
	const catalog: PetAssetCatalog = {
		expressions: [],
		motionGroups: [],
		animations: [],
		items: [],
		voicePack,
	};

	// 1) Ready lines with blank/whitespace-only bubbleText never fall back to the spoken text.
	const blankFirst = resolveStepAssetsGracefully(
		{ durationMs: 1000, voiceSlot: "blank_bubble" },
		catalog,
		() => 0,
	);
	assertEqual(
		blankFirst.voiceAudioUrl,
		"/api/pack/active/voice-pack/audio/b1",
		"blank bubble still attaches audio",
	);
	assertEqual(blankFirst.bubbleText, null, "whitespace-only bubbleText suppresses bubble");
	const blankSecond = resolveStepAssetsGracefully(
		{ durationMs: 1000, voiceSlot: "blank_bubble" },
		catalog,
		() => 0.99,
	);
	assertEqual(blankSecond.voiceLine?.id, "b2", "rng=0.99 selects second ready line");
	assertEqual(blankSecond.bubbleText, null, "empty bubbleText suppresses bubble");

	// 2) Mixed slot: bubble follows the selected line's own bubbleText only.
	const mixedBlank = resolveStepAssetsGracefully(
		{ durationMs: 1000, voiceSlot: "mixed_bubble" },
		catalog,
		() => 0,
	);
	assertEqual(mixedBlank.bubbleText, null, "line without bubbleText shows no bubble");
	const mixedBubble = resolveStepAssetsGracefully(
		{ durationMs: 1000, voiceSlot: "mixed_bubble" },
		catalog,
		() => 0.99,
	);
	assertEqual(mixedBubble.bubbleText, "头顶气泡", "line bubbleText still drives the bubble");

	// 3) Explicit step bubbleText keeps top priority over voice lines.
	const stepBubble = resolveStepAssetsGracefully(
		{ durationMs: 1000, voiceSlot: "blank_bubble", bubbleText: "步骤气泡" },
		catalog,
		() => 0,
	);
	assertEqual(stepBubble.bubbleText, "步骤气泡", "step bubbleText overrides blank line bubbleText");

	// 4) Unsynthesized slot: only lines carrying bubbleText can still show a bubble.
	const silentBlank = resolveStepAssetsGracefully(
		{ durationMs: 1000, voiceSlot: "silent_blank" },
		catalog,
		() => 0,
	);
	assertEqual(silentBlank.voiceAudioUrl, null, "unsynthesized slot skips audio");
	assertEqual(
		silentBlank.bubbleText,
		null,
		"unsynthesized slot without bubbleText shows no bubble",
	);
	assert(
		silentBlank.missingRefs.includes("voiceSlot:silent_blank"),
		"unsynthesized slot still reported in missingRefs",
	);
	const silentBubble = resolveStepAssetsGracefully(
		{ durationMs: 1000, voiceSlot: "silent_bubble" },
		catalog,
		() => 0,
	);
	assertEqual(
		silentBubble.bubbleText,
		"未配音也能冒泡",
		"unsynthesized slot keeps line bubbleText",
	);
	assert(
		silentBubble.missingRefs.includes("voiceSlot:silent_bubble"),
		"unsynthesized bubble slot still reported in missingRefs",
	);
}

function testCursorOrbitTracker(): void {
	const cx = 200;
	const cy = 180;
	const radius = 80;

	// Helper: orbit N turns in direction (+1 CW in screen coords, -1 CCW) across `stepsPerTurn`.
	function runOrbit(
		tracker: CursorOrbitTracker,
		startMs: number,
		totalTurns: number,
		direction: 1 | -1,
		stepsPerTurn = 16,
		stepMs = 40,
		r = radius,
	): { triggeredAtStep: number; maxTurns: number; lastMs: number } {
		const totalSteps = Math.round(totalTurns * stepsPerTurn);
		let triggeredAtStep = -1;
		let maxTurns = 0;
		let t = startMs;
		for (let i = 0; i <= totalSteps; i++) {
			const theta = (direction * (i * 2 * Math.PI)) / stepsPerTurn;
			const x = cx + Math.cos(theta) * r;
			const y = cy + Math.sin(theta) * r;
			const res = tracker.recordPoint(x, y, cx, cy, t);
			if (res.turns > maxTurns) {
				maxTurns = res.turns;
			}
			if (res.triggered && triggeredAtStep === -1) {
				triggeredAtStep = i;
			}
			t += stepMs;
		}
		return { triggeredAtStep, maxTurns, lastMs: t };
	}

	// 1. Clockwise 3 full turns inside 4000ms triggers dizziness cleanly.
	const tracker = new CursorOrbitTracker({
		minTurns: 3,
		windowMs: 4000,
		minRadiusPx: 18,
		maxRadiusPx: 420,
		cooldownMs: 8000,
	});
	const cw = runOrbit(tracker, 1000, 3, 1, 16, 40);
	assertEqual(cw.triggeredAtStep, 48, "CW 3 turns triggers exactly at 3rd turn (step 48)");
	assert(cw.maxTurns >= 3 - 1e-6, `CW turns >= 3, got ${cw.maxTurns}`);

	// 2. Immediately during 8000ms cooldown, orbiting again must NOT trigger.
	const duringCooldown = runOrbit(tracker, cw.lastMs + 500, 4, 1, 16, 30);
	assertEqual(duringCooldown.triggeredAtStep, -1, "suppressed during 8000ms cooldown");

	// 3. After cooldown expires, counter-clockwise 3 turns triggers cleanly.
	const ccwStart = 1000 + 48 * 40 + 8000;
	const ccw = runOrbit(tracker, ccwStart, 3, -1, 16, 40);
	assertEqual(ccw.triggeredAtStep, 48, "CCW 3 turns triggers after cooldown expires");

	// 4. Back-and-forth jitter cancels out via signed angular sum -> NEVER triggers.
	tracker.reset();
	let t = 5000;
	for (let i = 0; i < 200; i++) {
		const angle = i % 2 === 0 ? 0.2 : 1.1;
		const res = tracker.recordPoint(
			cx + Math.cos(angle) * radius,
			cy + Math.sin(angle) * radius,
			cx,
			cy,
			t,
		);
		assertEqual(res.triggered, false, `oscillation step ${i} must never trigger`);
		t += 15;
	}

	// 5. 2 CW turns followed by 2 CCW turns cancels back to ~0 turns -> NEVER triggers.
	tracker.reset();
	const twoCw = runOrbit(tracker, 10_000, 2, 1, 12, 30);
	assertEqual(twoCw.triggeredAtStep, -1, "2 CW turns does not trigger 3-turn threshold");
	const twoCcw = runOrbit(tracker, twoCw.lastMs, 2, -1, 12, 30);
	assertEqual(twoCcw.triggeredAtStep, -1, "reversing 2 CCW turns cancels net angle");

	// 6. Radius too small (<18px) or too large (>420px) is ignored.
	tracker.reset();
	const tooClose = runOrbit(tracker, 20_000, 5, 1, 16, 20, 10);
	assertEqual(tooClose.triggeredAtStep, -1, "center jitter (< minRadiusPx) never triggers");
	const tooFar = runOrbit(tracker, 25_000, 5, 1, 16, 20, 500);
	assertEqual(tooFar.triggeredAtStep, -1, "far-away circles (> maxRadiusPx) never trigger");

	// 7. Exact 180-degree antipodal flips across center never synthesize fake turns.
	tracker.reset();
	t = 30_000;
	for (let i = 0; i < 20; i++) {
		const sign = i % 2 === 0 ? 1 : -1;
		const res = tracker.recordPoint(cx + sign * 60, cy, cx, cy, t);
		assertEqual(res.triggered, false, `antipodal jump ${i} must not accumulate turns`);
		assertEqual(res.turns, 0, `antipodal jump ${i} keeps turns=0`);
		t += 40;
	}

	// 8. Slow orbiting exceeding windowMs drops expired deltas and does not trigger.
	tracker.reset();
	// 16 steps/turn * 100ms/step = 1600ms/turn -> in a 4000ms window max ~2.5 turns can fit.
	const slow = runOrbit(tracker, 40_000, 4, 1, 16, 100);
	assertEqual(slow.triggeredAtStep, -1, "too-slow orbit expires before reaching 3 turns");

	// 9. Non-finite inputs are safely ignored and reset() clears cooldown.
	const bad = tracker.recordPoint(Number.NaN, cy, cx, cy, 60_000);
	assertEqual(bad.triggered, false, "NaN coordinate ignored");
	assertEqual(bad.turns, 0, "NaN coordinate turns=0");
}

function testPetLocalStateStorePersistenceDecayAndEquip(): void {
	let nowMs = new Date(2026, 11, 25, 10, 0, 0).getTime();
	const storage = makeMemoryStorage();
	const specs: PetStateVarSpec[] = [
		{
			key: "feed_count",
			label: "饱腹次数",
			type: "number",
			defaultValue: 0,
			min: 0,
			max: 3,
			persist: true,
			decayAfterMs: 60_000,
		},
		{
			key: "is_full_fat",
			label: "吃撑状态",
			type: "boolean",
			defaultValue: false,
			persist: false,
		},
	];

	const store = new PetLocalStateStore({ storage, clock: () => nowMs });
	store.syncSpecs(specs, nowMs);
	assertEqual(store.getValue("feed_count"), 0, "default feed_count=0");
	assertEqual(store.getValue("is_full_fat"), false, "default is_full_fat=false");

	// Evaluate conditions across operators and conditionMode ("all" vs "any").
	assertEqual(
		evaluateRuleConditions([{ varKey: "feed_count", op: "eq", value: 0 }], store.getValues()),
		true,
		"eq 0 matches",
	);
	assertEqual(
		evaluateRuleConditions([{ varKey: "feed_count", op: "gte", value: 1 }], store.getValues()),
		false,
		"gte 1 fails at 0",
	);
	assertEqual(
		evaluateRuleConditions(
			[
				{ varKey: "feed_count", op: "gte", value: 2 },
				{ varKey: "is_full_fat", op: "eq", value: false },
			],
			store.getValues(),
			"all",
		),
		false,
		"conditionMode=all requires every condition",
	);
	assertEqual(
		evaluateRuleConditions(
			[
				{ varKey: "feed_count", op: "gte", value: 2 },
				{ varKey: "is_full_fat", op: "eq", value: false },
			],
			store.getValues(),
			"any",
		),
		true,
		"conditionMode=any passes when at least one condition matches",
	);
	assertEqual(
		store.evaluateConditions(
			[
				{ varKey: "feed_count", op: "gte", value: 2 },
				{ varKey: "is_full_fat", op: "eq", value: true },
			],
			"any",
		),
		false,
		"conditionMode=any fails when zero conditions match",
	);

	// Apply effects: inc_var (clamped to max=3), set_var, equip_item (mode: day).
	store.applyEffects(
		[
			{ type: "inc_var", varKey: "feed_count", delta: 5 },
			{ type: "set_var", varKey: "is_full_fat", value: true },
			{ type: "equip_item", slot: "head", itemId: "hat_christmas", mode: "day" },
		],
		{ now: new Date(nowMs) },
	);
	assertEqual(store.getValue("feed_count"), 3, "inc_var clamped to max=3");
	assertEqual(store.getValue("is_full_fat"), true, "set_var updates boolean");
	assertEqual(store.getEquipped().head?.itemId, "hat_christmas", "head slot equipped");
	assertEqual(store.getEquipped().head?.mode, "day", "mode=day stored");
	assertEqual(store.getEquipped().head?.dateKey, "2026-12-25", "dateKey recorded");

	// Reload from persisted storage on same day: persisted var & equipped headwear survive; non-persisted resets.
	const reloaded = new PetLocalStateStore({ storage, clock: () => nowMs + 10_000 });
	reloaded.syncSpecs(specs, nowMs + 10_000);
	assertEqual(reloaded.getValue("feed_count"), 3, "persisted feed_count restored");
	assertEqual(
		reloaded.getValue("is_full_fat"),
		false,
		"non-persisted is_full_fat resets to default",
	);
	assertEqual(
		reloaded.getEquipped().head?.itemId,
		"hat_christmas",
		"holiday hat persists across reload",
	);

	// Decay resets feed_count after decayAfterMs (60_000ms).
	nowMs += 65_000;
	assertEqual(reloaded.pruneExpired(new Date(nowMs)), true, "decay triggers pruneExpired");
	assertEqual(reloaded.getValue("feed_count"), 0, "feed_count decayed to default 0");
	assertEqual(
		reloaded.getEquipped().head?.itemId,
		"hat_christmas",
		"holiday hat still worn same day",
	);

	// Next calendar day (Dec 26): mode="day" auto-unequips!
	const dec26 = new Date(2026, 11, 26, 8, 0, 0);
	assertEqual(reloaded.pruneExpired(dec26), true, "next day auto-unequips mode=day item");
	assertEqual(reloaded.getEquipped().head, undefined, "head slot cleared on Dec 26");

	// Manual toggleEquipItem persists across days.
	const bdayHat = makeItem({ id: "hat_birthday", name: "生日帽" });
	assertEqual(reloaded.toggleEquipItem(bdayHat, dec26), true, "toggle on returns true");
	assertEqual(reloaded.getEquipped().head?.itemId, "hat_birthday", "birthday hat worn");
	assertEqual(
		reloaded.pruneExpired(new Date(2026, 11, 27, 9, 0, 0)),
		false,
		"manual wear survives day rollover",
	);
	assertEqual(reloaded.toggleEquipItem(bdayHat), false, "toggle off returns false");
	assertEqual(reloaded.getEquipped().head, undefined, "toggled off clears head slot");
}

function testDailyScheduleMinuteDeduplication(): void {
	const mealTimes = ["08:00", "12:00", "18:30"];
	const triggeredMap = new Map<string, number>();

	const lunchSec0 = new Date(2026, 11, 21, 12, 0, 5);
	const lunchSec45 = new Date(2026, 11, 21, 12, 0, 45);
	const lunchNextMin = new Date(2026, 11, 21, 12, 1, 0);
	const dinner = new Date(2026, 11, 21, 18, 30, 10);
	const nextDayLunch = new Date(2026, 11, 22, 12, 0, 2);

	assertEqual(formatScheduleDateKey(lunchSec0), "2026-12-21", "date key YYYY-MM-DD");
	assertEqual(formatScheduleTimeHHMM(lunchSec0), "12:00", "time key HH:MM");
	assertEqual(
		buildScheduleTriggerKey("meal-hungry", lunchSec0),
		"meal-hungry:2026-12-21:12:00",
		"dedup key format",
	);

	// Probe mode without marking does not consume slot.
	assertEqual(
		shouldTriggerScheduleMinute("meal-hungry", mealTimes, lunchSec0, triggeredMap, {
			markTriggered: false,
		}),
		true,
		"probe returns true",
	);
	assertEqual(triggeredMap.size, 0, "probe does not mutate map");

	// First real trigger succeeds and records key; second call in same minute is deduped.
	assertEqual(
		shouldTriggerScheduleMinute("meal-hungry", mealTimes, lunchSec0, triggeredMap),
		true,
		"first trigger at 12:00 returns true",
	);
	assertEqual(
		triggeredMap.has("meal-hungry:2026-12-21:12:00"),
		true,
		"exact ruleId:YYYY-MM-DD:HH:MM key recorded",
	);
	assertEqual(
		shouldTriggerScheduleMinute("meal-hungry", mealTimes, lunchSec45, triggeredMap),
		false,
		"second call in same minute deduped",
	);
	assertEqual(
		shouldTriggerScheduleMinute("meal-hungry", mealTimes, lunchNextMin, triggeredMap),
		false,
		"non-scheduled minute 12:01 returns false",
	);
	assertEqual(
		shouldTriggerScheduleMinute("meal-hungry", mealTimes, dinner, triggeredMap),
		true,
		"later meal 18:30 on same day triggers",
	);
	assertEqual(
		shouldTriggerScheduleMinute("meal-hungry", mealTimes, nextDayLunch, triggeredMap),
		true,
		"next day 12:00 triggers again",
	);
	assertEqual(
		shouldTriggerScheduleMinute("other-rule", mealTimes, lunchSec45, triggeredMap),
		true,
		"different ruleId in same minute triggers independently",
	);

	// Supports Set and plain Record containers as well.
	const setStore = new Set<string>();
	assertEqual(
		shouldTriggerScheduleMinute("r1", ["8:00"], new Date(2026, 0, 1, 8, 0, 0), setStore),
		true,
		"Set first trigger",
	);
	assertEqual(
		shouldTriggerScheduleMinute("r1", ["8:00"], new Date(2026, 0, 1, 8, 0, 30), setStore),
		false,
		"Set dedup",
	);

	const recStore: Record<string, number> = {};
	assertEqual(
		shouldTriggerScheduleMinute("r1", ["08:00"], new Date(2026, 0, 1, 8, 0, 0), recStore),
		true,
		"Record first trigger",
	);
	assertEqual(
		shouldTriggerScheduleMinute("r1", ["08:00"], new Date(2026, 0, 1, 8, 0, 30), recStore),
		false,
		"Record dedup",
	);
}

async function testApiClientRuleContracts(): Promise<void> {
	const origFetch = globalThis.fetch;
	const calls: Array<{ url: string; method: string; body: BodyInit | null | undefined }> = [];
	try {
		globalThis.fetch = (async (input: string | URL | Request, init?: RequestInit) => {
			const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
			calls.push({ url, method: init?.method ?? "GET", body: init?.body });
			if (
				url.endsWith("/api/pet/rules") ||
				url.endsWith("/api/studio/pet/rules") ||
				url.endsWith("/api/studio/pet/rules/reset")
			) {
				return new Response(JSON.stringify({ versionTag: "v2", stateVars: [], rules: [] }), {
					status: 200,
					headers: { "Content-Type": "application/json" },
				});
			}
			return new Response(
				JSON.stringify({
					aiChatEnabled: false,
					voiceSpeakEnabled: false,
					voiceCallEnabled: false,
					sessionRolloverMode: "daily",
				}),
				{ status: 200, headers: { "Content-Type": "application/json" } },
			);
		}) as typeof fetch;

		const pub = new CompanionApiClient("http://127.0.0.1:18080");
		const pubRules = await pub.getPetRules();
		assertEqual(pubRules.versionTag, "v2", "getPetRules returns versionTag");
		assertEqual(calls[0].url, "http://127.0.0.1:18080/api/pet/rules", "public pet rules URL");
		assertEqual(calls[0].method, "GET", "public pet rules method");
		assert(
			!calls[0].url.toLowerCase().includes("studio"),
			"CompanionApiClient.getPetRules never references studio",
		);

		const feat = await pub.updateCompanionFeatures({ sessionRolloverMode: "on_launch" });
		assertEqual(feat.sessionRolloverMode, "daily", "sessionRolloverMode typed cleanly");
		assertEqual(
			JSON.parse(String(calls[1].body)).sessionRolloverMode,
			"on_launch",
			"updateCompanionFeatures serializes sessionRolloverMode",
		);

		// Verify CompanionApiClient prototype has zero studio methods.
		const pubMethodNames = Object.getOwnPropertyNames(CompanionApiClient.prototype);
		for (const name of pubMethodNames) {
			assert(
				!name.toLowerCase().includes("studio"),
				`CompanionApiClient must not expose studio method: ${name}`,
			);
		}

		const studio = new StudioApiClient("http://127.0.0.1:18080");
		const rule = makeRule({ id: "dizzy-chain" });
		await studio.updateStudioPetRules({ stateVars: [], rules: [rule] });
		assertEqual(
			calls[2].url,
			"http://127.0.0.1:18080/api/studio/pet/rules",
			"updateStudioPetRules URL",
		);
		assertEqual(calls[2].method, "PUT", "updateStudioPetRules method");
		assertEqual(
			JSON.parse(String(calls[2].body)).rules[0].id,
			"dizzy-chain",
			"updateStudioPetRules serializes rules",
		);

		const resetResp = await studio.resetStudioPetRules();
		assertEqual(resetResp.versionTag, "v2", "resetStudioPetRules returns PetRuleListResponse");
		assertEqual(
			calls[3].url,
			"http://127.0.0.1:18080/api/studio/pet/rules/reset",
			"resetStudioPetRules URL",
		);
		assertEqual(calls[3].method, "POST", "resetStudioPetRules method");
	} finally {
		globalThis.fetch = origFetch;
	}
}

function testDesktopShellGazeInverseAndOrbitPrecision(): void {
	const w = 320;
	const h = 420;
	const originX = w * 0.5;
	const originY = h * 0.52;
	const gazeRadius = Math.max(w, h) * 1.4;

	// Exact round-trip with Go desktopshell/shell.go:computeNormalizedGaze.
	const originPt = invertDesktopShellGazeToStagePoint(0, 0, w, h);
	assert(Math.abs(originPt.x - originX) < 1e-9, "nx=0 maps to viewportWidth*0.5");
	assert(Math.abs(originPt.y - originY) < 1e-9, "ny=0 maps to viewportHeight*0.52");

	const headX = 160;
	const headY = 145;
	const orbitR = 55;
	const tracker = new CursorOrbitTracker({
		minTurns: 3,
		windowMs: 4000,
		minRadiusPx: 18,
		maxRadiusPx: 420,
	});
	let triggered = false;
	for (let i = 0; i <= 48; i++) {
		const theta = (i * 2 * Math.PI) / 16;
		const realX = headX + Math.cos(theta) * orbitR;
		const realY = headY + Math.sin(theta) * orbitR;
		// Forward projection identical to Go computeNormalizedGaze.
		const nx = Math.max(-1, Math.min(1, (realX - originX) / gazeRadius));
		const ny = Math.max(-1, Math.min(1, (realY - originY) / gazeRadius));
		const recovered = invertDesktopShellGazeToStagePoint(nx, ny, w, h);
		assert(Math.abs(recovered.x - realX) < 1e-9, `step ${i} inverse X matches realX`);
		assert(Math.abs(recovered.y - realY) < 1e-9, `step ${i} inverse Y matches realY`);
		const res = tracker.recordPoint(recovered.x, recovered.y, headX, headY, 1000 + i * 40);
		if (res.triggered) {
			triggered = true;
		}
	}
	assertEqual(triggered, true, "reconstructed desktop-shell gaze triggers 3-turn orbit cleanly");

	// Out-of-range & non-finite guards.
	const clamped = invertDesktopShellGazeToStagePoint(5, -5, w, h);
	assert(Math.abs(clamped.x - (originX + gazeRadius)) < 1e-9, "nx clamped to +1");
	assert(Math.abs(clamped.y - (originY - gazeRadius)) < 1e-9, "ny clamped to -1");
	const nanSafe = invertDesktopShellGazeToStagePoint(Number.NaN, Number.POSITIVE_INFINITY, -10, 0);
	assertEqual(nanSafe.x, 0, "invalid viewport/NaN produces 0");
	assertEqual(nanSafe.y, 0, "invalid viewport/Inf produces 0");
}

function testConditionedPokeMultiOrbitAndFallbackGuard(): void {
	// 1. Conditioned poke rule deterministically outranks unconditional poke rule by specificity.
	const pokeBase = makeRule({
		id: "poke-base",
		triggers: [{ type: "poke" }],
	});
	const pokeEscalated = makeRule({
		id: "poke-escalated",
		triggers: [{ type: "poke" }],
		conditions: [{ varKey: "poke_count", op: "gte", value: 2 }],
	});
	const firstHit = matchPetRules([pokeBase, pokeEscalated], { type: "poke" }, null, 1000, {
		poke_count: 1,
	});
	assertEqual(firstHit.length, 1, "poke_count=1 matches only base poke rule");
	assertEqual(firstHit[0].id, "poke-base", "base poke rule selected when poke_count=1");
	const escalatedHit = matchPetRules([pokeBase, pokeEscalated], { type: "poke" }, null, 2000, {
		poke_count: 2,
	});
	assertEqual(escalatedHit.length, 1, "poke_count=2 selects conditioned escalated poke rule");
	assertEqual(escalatedHit[0].id, "poke-escalated", "conditioned poke rule outranks base");

	// 2. MultiRuleCursorOrbitTracker scans rule.triggers[] across multi-trigger rules (and afterSteps-only rules).
	const lowOrbit = makeRule({
		id: "orbit-2",
		cooldownMs: 8000,
		triggers: [{ type: "manual_play" }, { type: "cursor_orbit", minTurns: 2, windowMs: 4000 }],
	});
	const highOrbit = makeRule({
		id: "orbit-4",
		cooldownMs: 8000,
		triggers: [{ type: "cursor_orbit", minTurns: 4, windowMs: 6000 }],
		steps: [],
		afterSteps: [{ kind: "perform", durationMs: 2000, bubbleText: "晕倒了" }],
	});
	const multi = new MultiRuleCursorOrbitTracker();
	multi.syncRules([lowOrbit, highOrbit]);
	assertEqual(
		multi.getTrackedRuleIds().length,
		2,
		"tracks 2 independent orbit rules from triggers[]",
	);

	const cx = 200;
	const cy = 200;
	const hitOrder: string[] = [];
	for (let i = 0; i <= 64; i++) {
		const theta = (i * 2 * Math.PI) / 16;
		const res = multi.recordPoint(
			cx + Math.cos(theta) * 70,
			cy + Math.sin(theta) * 70,
			cx,
			cy,
			1000 + i * 35,
		);
		for (const hit of res.hits) {
			hitOrder.push(hit.ruleId);
		}
	}
	assertEqual(hitOrder.length, 2, "both low-turn and high-turn orbit rules trigger");
	assertEqual(hitOrder[0], "orbit-2", "2-turn rule triggers first");
	assertEqual(hitOrder[1], "orbit-4", "4-turn rule still triggers without being starved");

	// Deleting all orbit rules produces ZERO fallback triggers.
	multi.syncRules([]);
	multi.reset();
	let emptyHit = false;
	for (let i = 0; i <= 48; i++) {
		const theta = (i * 2 * Math.PI) / 16;
		const res = multi.recordPoint(
			cx + Math.cos(theta) * 70,
			cy + Math.sin(theta) * 70,
			cx,
			cy,
			20_000 + i * 35,
		);
		if (res.triggered) {
			emptyHit = true;
		}
	}
	assertEqual(emptyHit, false, "zero hardcoded fallback when no cursor_orbit rules exist");
}

function testUnicodeRuneValidationAndSaveRules(): void {
	assertEqual("🍙".length, 2, "JS UTF-16 length of 🍙 is 2");
	assertEqual(countUnicodeRunes("🍙"), 1, "Unicode rune count of 🍙 is 1");
	assertEqual(normalizeScheduleHHMM("8:05"), "08:05", "normalizeScheduleHHMM pads hour");
	assertEqual(normalizeScheduleHHMM("24:00"), null, "normalizeScheduleHHMM rejects 24:00");

	assertEqual(isValidRuleSlug("rule_01-a"), true, "valid slug");
	assertEqual(isValidRuleSlug("-bad"), false, "slug cannot start with dash");
	assertEqual(isValidItemCategorySlug("weapon"), true, "custom category slug valid");
	assertEqual(isValidItemCategorySlug("all"), false, "all reserved");
	assertEqual(isValidItemCategorySlug("Bad Slug"), false, "invalid category slug rejected");

	const emojiNameExact = "🍙".repeat(PET_RULE_NAME_MAX_RUNES);
	const emojiBubbleExact = "✨".repeat(PET_RULE_STEP_BUBBLE_MAX_RUNES);
	const emojiLabelExact = "⭕".repeat(PET_RULE_QUICK_ACTION_LABEL_MAX_RUNES);
	const validVar: PetStateVarSpec = {
		key: "feed_count",
		label: "饱腹次数",
		type: "number",
		defaultValue: 0,
		min: 0,
		max: 5,
		hud: {
			category: "food",
			icon: "🍙",
			fullFlagKey: "is_full_fat",
			fullPromptText: "吃撑啦！拿玩具消食吧",
		},
	};
	const validEmojiRule = makeRule({
		id: "emoji-boundary",
		name: emojiNameExact,
		triggers: [{ type: "item_drop", itemCategory: "food", zone: "mouth" }],
		conditionMode: "any",
		conditions: [{ varKey: "feed_count", op: "gte", value: 2 }],
		steps: [
			{
				kind: "perform",
				durationMs: 1200,
				performanceId: "perf_bounce",
				bubbleText: emojiBubbleExact,
				quickAction: { type: "trigger_rule", ruleId: "rule_hula_hoop", label: emojiLabelExact },
			},
		],
		afterEffects: [{ type: "inc_var", varKey: "feed_count", delta: 1 }],
	});
	const validInteractiveRule = makeRule({
		id: "valid-interactive-zero-decay",
		name: "零衰减呼啦圈",
		triggers: [
			{ type: "item_drop", itemId: "toy_hula_hoop", zone: "any" },
			{ type: "item_tease", itemId: "toy_hula_hoop", zone: "any" },
		],
		steps: [
			{
				kind: "interactive",
				performanceId: "pose_hula_hoop",
				interactive: {
					mode: "tap_accelerate",
					exitMode: "all",
					exitConditions: [
						{ metric: "energy", op: "gte", value: 18 },
						{ metric: "tap_count", op: "gte", value: 5 },
					],
					baseFps: 26,
					tapBoost: 3,
					decayPerSec: 0,
				},
			},
		],
		afterEffects: [{ type: "reset_var", varKey: "feed_count" }],
		afterSteps: [{ kind: "perform", durationMs: 3000, bubbleText: "玩完啦" }],
	});
	assertEqual(
		validatePetRuleBundleForSave({
			stateVars: [validVar],
			rules: [validEmojiRule, validInteractiveRule],
		}),
		null,
		"four-stage rules (including interactive decayPerSec=0 and baseFps=26 default maxFps) pass",
	);

	// 1. Triggers bounds & forbidden toy_session_complete.
	assert(
		validatePetRuleBundleForSave({
			rules: [makeRule({ id: "empty-triggers", triggers: [] })],
		}) !== null,
		"empty triggers[] rejected",
	);
	assert(
		validatePetRuleBundleForSave({
			rules: [
				makeRule({
					id: "too-many-triggers",
					triggers: Array.from({ length: 9 }, () => ({ type: "poke" as const })),
				}),
			],
		}) !== null,
		">8 triggers rejected",
	);
	assert(
		validatePetRuleBundleForSave({
			rules: [
				{
					...makeRule({ id: "legacy-toy-trigger" }),
					triggers: [{ type: "toy_session_complete" as "manual_play" }],
				},
			],
		}) !== null,
		"retired toy_session_complete trigger rejected",
	);
	assert(
		validatePetRuleBundleForSave({
			rules: [
				{
					...makeRule({ id: "legacy-poke-count-trigger" }),
					triggers: [{ type: "poke_count" as "poke" }],
				},
			],
		}) !== null,
		"legacy poke_count trigger rejected",
	);
	assert(
		validatePetRuleBundleForSave({
			rules: [
				makeRule({
					id: "poke-with-window-ms",
					triggers: [{ type: "poke", windowMs: 1500 }],
				}),
			],
		}) !== null,
		"poke trigger with non-zero windowMs rejected",
	);
	assertEqual(
		validatePetRuleBundleForSave({
			rules: [
				makeRule({
					id: "poke-valid-bare",
					triggers: [{ type: "poke" }],
				}),
			],
		}),
		null,
		"bare poke trigger passes validation",
	);

	// 1b. manual_play bare `{ type: "manual_play" }` and optional panelLabel/panelIcon pass; overlong panelLabel/panelIcon rejected.
	assertEqual(
		validatePetRuleBundleForSave({
			rules: [
				makeRule({
					id: "bare-manual-play",
					triggers: [{ type: "manual_play" }],
				}),
				makeRule({
					id: "labeled-manual-play",
					triggers: [
						{
							type: "manual_play",
							panelLabel: "笑".repeat(PET_RULE_PANEL_LABEL_MAX_RUNES),
							panelIcon: "🤤".repeat(PET_RULE_PANEL_ICON_MAX_RUNES),
						},
					],
				}),
			],
		}),
		null,
		"bare manual_play and exact panelLabel/panelIcon rune limits pass",
	);
	assert(
		validatePetRuleBundleForSave({
			rules: [
				makeRule({
					id: "overlong-panel-label",
					triggers: [
						{
							type: "manual_play",
							panelLabel: "笑".repeat(PET_RULE_PANEL_LABEL_MAX_RUNES + 1),
						},
					],
				}),
			],
		}) !== null,
		"manual_play panelLabel exceeding 24 runes rejected",
	);
	assert(
		validatePetRuleBundleForSave({
			rules: [
				makeRule({
					id: "overlong-panel-icon",
					triggers: [
						{
							type: "manual_play",
							panelIcon: "🤤".repeat(PET_RULE_PANEL_ICON_MAX_RUNES + 1),
						},
					],
				}),
			],
		}) !== null,
		"manual_play panelIcon exceeding 8 runes rejected",
	);

	// 2. conditionMode validation.
	assert(
		validatePetRuleBundleForSave({
			rules: [{ ...makeRule({ id: "bad-cond-mode" }), conditionMode: "xor" as "all" }],
		}) !== null,
		"invalid conditionMode rejected",
	);

	// 3. steps + afterSteps combined 1..16 & afterSteps forbidding interactive.
	assert(
		validatePetRuleBundleForSave({
			rules: [makeRule({ id: "zero-total-steps", steps: [], afterSteps: [] })],
		}) !== null,
		"steps + afterSteps = 0 rejected",
	);
	assertEqual(
		validatePetRuleBundleForSave({
			rules: [
				makeRule({
					id: "after-only-valid",
					steps: [],
					afterSteps: [{ kind: "perform", durationMs: 1200, bubbleText: "直接触发后" }],
				}),
			],
		}),
		null,
		"empty steps with non-empty afterSteps is valid",
	);
	assert(
		validatePetRuleBundleForSave({
			rules: [
				makeRule({
					id: "too-many-combined-steps",
					steps: Array.from({ length: 10 }, () => ({ kind: "perform" as const, durationMs: 1000 })),
					afterSteps: Array.from({ length: 7 }, () => ({
						kind: "perform" as const,
						durationMs: 1000,
					})),
				}),
			],
		}) !== null,
		"steps + afterSteps = 17 > 16 rejected",
	);
	assert(
		validatePetRuleBundleForSave({
			rules: [
				makeRule({
					id: "interactive-in-after",
					steps: [],
					afterSteps: [
						{
							kind: "interactive",
							interactive: {
								mode: "tap_accelerate",
								exitConditions: [{ metric: "energy", op: "gte", value: 10 }],
							},
						},
					],
				}),
			],
		}) !== null,
		"kind=interactive in afterSteps rejected",
	);
	assert(
		validatePetRuleBundleForSave({
			rules: [
				makeRule({
					id: "interactive-payload-in-after",
					steps: [],
					afterSteps: [
						{
							kind: "perform",
							durationMs: 1200,
							interactive: {
								mode: "tap_accelerate",
								exitConditions: [{ metric: "energy", op: "gte", value: 10 }],
							},
						},
					],
				}),
			],
		}) !== null,
		"afterSteps carrying interactive payload rejected to match Go",
	);

	// 4. Interactive mode metric whitelists & numeric/integer bounds.
	assert(
		validatePetRuleBundleForSave({
			rules: [
				makeRule({
					id: "chase-tap-metric",
					steps: [
						{
							kind: "interactive",
							interactive: {
								mode: "cursor_chase",
								exitConditions: [{ metric: "tap_count", op: "gte", value: 3 }],
							},
						},
					],
				}),
			],
		}) !== null,
		"cursor_chase rejects tap_count metric",
	);
	assert(
		validatePetRuleBundleForSave({
			rules: [
				makeRule({
					id: "timed-energy-metric",
					steps: [
						{
							kind: "interactive",
							interactive: {
								mode: "timed_performance",
								exitConditions: [{ metric: "energy", op: "gte", value: 10 }],
							},
						},
					],
				}),
			],
		}) !== null,
		"timed_performance rejects energy metric",
	);
	assert(
		validatePetRuleBundleForSave({
			rules: [
				makeRule({
					id: "tap-catch-metric",
					steps: [
						{
							kind: "interactive",
							interactive: {
								mode: "tap_accelerate",
								exitConditions: [{ metric: "catch_count", op: "gte", value: 2 }],
							},
						},
					],
				}),
			],
		}) !== null,
		"tap_accelerate rejects catch_count metric",
	);
	assert(
		validatePetRuleBundleForSave({
			rules: [
				makeRule({
					id: "float-tap-count",
					steps: [
						{
							kind: "interactive",
							interactive: {
								mode: "tap_accelerate",
								exitConditions: [{ metric: "tap_count", op: "gte", value: 2.5 }],
							},
						},
					],
				}),
			],
		}) !== null,
		"non-integer tap_count threshold rejected",
	);
	assert(
		validatePetRuleBundleForSave({
			rules: [
				makeRule({
					id: "out-of-range-energy",
					steps: [
						{
							kind: "interactive",
							interactive: {
								mode: "tap_accelerate",
								exitConditions: [{ metric: "energy", op: "gte", value: 101 }],
							},
						},
					],
				}),
			],
		}) !== null,
		"energy > 100 rejected",
	);
	assert(
		validatePetRuleBundleForSave({
			rules: [
				makeRule({
					id: "empty-exit-conds",
					steps: [
						{
							kind: "interactive",
							interactive: {
								mode: "tap_accelerate",
								exitConditions: [],
							},
						},
					],
				}),
			],
		}) !== null,
		"interactive with 0 exitConditions rejected",
	);
	assertEqual(
		validatePetRuleBundleForSave({
			rules: [
				makeRule({
					id: "interactive-zero-duration-ok",
					steps: [
						{
							kind: "interactive",
							durationMs: 0,
							interactive: {
								mode: "tap_accelerate",
								exitConditions: [{ metric: "energy", op: "gte", value: 10 }],
							},
						},
					],
				}),
			],
		}),
		null,
		"interactive with durationMs=0 accepted",
	);
	const errInteractivePositiveDuration = validatePetRuleBundleForSave({
		rules: [
			makeRule({
				id: "interactive-nonzero-duration",
				steps: [
					{
						kind: "interactive",
						durationMs: 1200,
						interactive: {
							mode: "tap_accelerate",
							exitConditions: [{ metric: "energy", op: "gte", value: 10 }],
						},
					},
				],
			}),
		],
	});
	assert(
		errInteractivePositiveDuration?.includes("durationMs 须省略或为 0"),
		"interactive with positive durationMs rejected",
	);
	const errInteractiveNegativeDuration = validatePetRuleBundleForSave({
		rules: [
			makeRule({
				id: "interactive-negative-duration",
				steps: [
					{
						kind: "interactive",
						durationMs: -100,
						interactive: {
							mode: "tap_accelerate",
							exitConditions: [{ metric: "energy", op: "gte", value: 10 }],
						},
					},
				],
			}),
		],
	});
	assert(
		errInteractiveNegativeDuration?.includes("durationMs 须省略或为 0"),
		"interactive with negative durationMs rejected",
	);
	const errInteractiveQuickAction = validatePetRuleBundleForSave({
		rules: [
			makeRule({
				id: "interactive-quick-action",
				steps: [
					{
						kind: "interactive",
						interactive: {
							mode: "timed_performance",
							exitConditions: [{ metric: "elapsed_sec", op: "gte", value: 5 }],
						},
						quickAction: { type: "dismiss", label: "取消" },
					},
				],
			}),
		],
	});
	assert(
		errInteractiveQuickAction?.includes("quickAction"),
		"interactive with quickAction rejected",
	);
	assert(
		validatePetRuleBundleForSave({
			rules: [
				makeRule({
					id: "bad-cursor-item",
					steps: [
						{
							kind: "interactive",
							interactive: {
								mode: "cursor_chase",
								exitConditions: [{ metric: "catch_count", op: "gte", value: 2 }],
								cursorItemId: "Bad Cursor!",
							},
						},
					],
				}),
			],
		}) !== null,
		"invalid cursorItemId slug rejected",
	);

	// 5. Rune boundaries, quickAction, conditions, stateVars, duplicate IDs, >128 rules.
	assert(
		validatePetRuleBundleForSave({
			stateVars: [validVar],
			rules: [{ ...validEmojiRule, name: `${emojiNameExact}🍙` }],
		}) !== null,
		"name > 80 runes rejected",
	);
	const firstEmojiStep = validEmojiRule.steps?.[0] as PetRuleStep;
	assert(
		validatePetRuleBundleForSave({
			stateVars: [validVar],
			rules: [
				{
					...validEmojiRule,
					steps: [{ ...firstEmojiStep, bubbleText: `${emojiBubbleExact}✨` }],
				},
			],
		}) !== null,
		"bubbleText > 240 runes rejected",
	);
	assert(
		validatePetRuleBundleForSave({
			stateVars: [validVar],
			rules: [
				{
					...validEmojiRule,
					steps: [
						{
							...firstEmojiStep,
							quickAction: {
								type: "trigger_rule",
								ruleId: "rule_hula_hoop",
								label: `${emojiLabelExact}⭕`,
							},
						},
					],
				},
			],
		}) !== null,
		"quickAction.label > 40 runes rejected",
	);
	assert(
		validatePetRuleBundleForSave({
			rules: [
				makeRule({
					id: "bad-qa-empty-ruleid",
					steps: [
						{
							durationMs: 1000,
							quickAction: { type: "trigger_rule", ruleId: "", label: "点我" },
						},
					],
				}),
			],
		}) !== null,
		"trigger_rule with empty ruleId rejected",
	);
	assert(
		validatePetRuleBundleForSave({
			rules: [
				makeRule({
					id: "bad-qa-invalid-ruleid",
					steps: [
						{
							durationMs: 1000,
							quickAction: { type: "trigger_rule", ruleId: "Bad Rule!", label: "点我" },
						},
					],
				}),
			],
		}) !== null,
		"trigger_rule with invalid ruleId slug rejected",
	);
	assert(
		validatePetRuleBundleForSave({
			rules: [
				makeRule({
					id: "bad-cond",
					conditions: [{ varKey: "feed_count", op: "gte", value: true }],
				}),
			],
		}) !== null,
		"gte with boolean value rejected",
	);
	assert(
		validatePetRuleBundleForSave({
			stateVars: [validVar, { ...validVar }],
			rules: [],
		}) !== null,
		"duplicate stateVar key rejected",
	);
	const tooManyVars = Array.from({ length: PET_STATE_VARS_MAX_COUNT + 1 }, (_, idx) => ({
		...validVar,
		key: `var_${idx}`,
	}));
	assert(
		validatePetRuleBundleForSave({ stateVars: tooManyVars, rules: [] }) !== null,
		">32 stateVars rejected",
	);
	assert(
		validatePetRuleBundleForSave({ rules: [validEmojiRule, { ...validEmojiRule }] }) !== null,
		"duplicate rule ID rejected",
	);
	assert(
		validatePetRuleBundleForSave({
			rules: [makeRule({ id: "bad-dur", steps: [{ durationMs: 150, bubbleText: "too short" }] })],
		}) !== null,
		"durationMs < 200 rejected",
	);
	assert(
		validatePetRuleBundleForSave({
			rules: [makeRule({ id: "bad-time", triggers: [{ type: "schedule_time", times: ["8:00"] }] })],
		}) !== null,
		"non-HH:MM schedule_time rejected for strict Go alignment",
	);
	const tooMany = Array.from({ length: PET_RULES_MAX_COUNT + 1 }, (_, idx) =>
		makeRule({ id: `rule-${idx}` }),
	);
	assert(validatePetRuleBundleForSave({ rules: tooMany }) !== null, ">128 rules rejected");

	// Untrusted / malformed JSON shapes must return clean validation errors instead of throwing TypeError.
	const malformedPayloads: unknown[] = [
		null,
		{ rules: "not-array" },
		{ stateVars: "not-array", rules: [] },
		{ stateVars: [null], rules: [] },
		{ stateVars: [{ key: 123, label: "x", type: "number", defaultValue: 0 }], rules: [] },
		{ stateVars: [{ ...validVar, hud: "bad-hud" }], rules: [] },
		{ rules: [null] },
		{ rules: [{ ...makeRule(), id: 42 }] },
		{ rules: [{ ...makeRule(), enabled: "yes" }] },
		{ rules: [{ ...makeRule(), triggers: null }] },
		{ rules: [{ ...makeRule(), triggers: [null] }] },
		{ rules: [{ ...makeRule(), steps: "bad" }] },
		{ rules: [{ ...makeRule(), steps: [null] }] },
		{ rules: [{ ...makeRule(), afterSteps: "bad" }] },
		{ rules: [{ ...makeRule(), conditions: "bad" }] },
		{ rules: [{ ...makeRule(), conditions: {} }] },
		{ rules: [{ ...makeRule(), conditions: [null] }] },
		{ rules: [{ ...makeRule(), afterEffects: {} }] },
		{ rules: [{ ...makeRule(), afterEffects: [null] }] },
		{ rules: [{ ...makeRule(), triggers: [{ type: "item_drop", itemId: 123 }] }] },
		{
			rules: [
				{
					...makeRule(),
					triggers: [{ type: "manual_play", panelLabel: 123 }],
				},
			],
		},
		{
			rules: [
				{
					...makeRule(),
					triggers: [{ type: "manual_play", panelIcon: 123 }],
				},
			],
		},
		{ rules: [{ ...makeRule(), steps: [{ durationMs: 1000, performanceId: 123 }] }] },
		{ rules: [{ ...makeRule(), steps: [{ durationMs: 1000, performanceId: "../bad" }] }] },
		{ rules: [{ ...makeRule(), steps: [{ durationMs: 1000, performanceId: "con" }] }] },
		{ rules: [{ ...makeRule(), steps: [{ durationMs: 1000, equipItemId: "hat_christmas" }] }] },
		{ rules: [{ ...makeRule(), steps: [{ durationMs: 1000, equipItemIds: "hat_christmas" }] }] },
		{
			rules: [
				{
					...makeRule(),
					steps: [{ durationMs: 1000, equipItemIds: ["a", "b", "c", "d", "e", "f"] }],
				},
			],
		},
		{ rules: [{ ...makeRule(), steps: [{ durationMs: 1000, equipItemIds: ["  "] }] }] },
		{
			rules: [
				{
					...makeRule(),
					afterEffects: [{ type: "unequip_slot", slot: "hand" }],
				},
			],
		},
		{ rules: [{ ...makeRule(), steps: [{ durationMs: 1000, voiceSlot: 123 }] }] },
		{
			rules: [
				{
					...makeRule(),
					steps: [
						{
							durationMs: 1000,
							quickAction: { type: "trigger_rule", label: "ok" },
						},
					],
				},
			],
		},
		{
			rules: [
				{
					...makeRule(),
					steps: [
						{
							durationMs: 1000,
							quickAction: { type: "trigger_rule", label: "ok", ruleId: 123 },
						},
					],
				},
			],
		},
		{
			rules: [
				{
					...makeRule(),
					steps: [{ kind: "interactive", interactive: null }],
				},
			],
		},
		{
			rules: [
				{
					...makeRule(),
					triggers: [{ type: "holiday_date", calendar: 123, month: 12, day: 25 }],
				},
			],
		},
	];
	for (const [idx, bad] of malformedPayloads.entries()) {
		const errMsg = validatePetRuleBundleForSave(
			bad as unknown as { stateVars?: PetStateVarSpec[]; rules: PetInteractionRule[] },
		);
		assert(
			typeof errMsg === "string" && errMsg.length > 0,
			`malformed payload #${idx} returns validation string without throwing`,
		);
	}
	assertEqual(
		matchesRuleTrigger(
			{ type: "holiday_date", calendar: " LUNAR " as "lunar", month: 1, day: 1 },
			{ type: "holiday_date", date: new Date(2026, 1, 17) },
		),
		true,
		"holiday_date matches uppercase/padded LUNAR consistently with validation",
	);

	// 6. Parity with Go `rules.go` whitespace / empty-string / case normalization across enum fields.
	assertEqual(
		validatePetRuleBundleForSave({
			stateVars: [
				{
					key: "feed_count",
					label: "饱腹次数",
					type: " number " as "number",
					defaultValue: 0,
				},
			],
			rules: [
				makeRule({
					id: "go-parity-normalized-enums",
					triggers: [
						{
							type: " item_drop " as "item_drop",
							itemCategory: "  ",
							zone: "" as "any",
						},
						{
							type: "item_tease",
							itemCategory: " food ",
							zone: " mouth " as "mouth",
						},
						{
							type: " ai_chat_state " as "ai_chat_state",
							aiState: " Thinking " as "thinking",
						},
					],
					conditionMode: "  " as "all",
					conditions: [{ varKey: "feed_count", op: " gte " as "gte", value: 1 }],
					steps: [
						{
							kind: "  " as "perform",
							durationMs: 1200,
							performanceId: "perf_bounce",
							quickAction: {
								type: " open_inventory " as "open_inventory",
								category: "  ",
								label: "打开背包",
							},
						},
						{
							kind: " interactive " as "interactive",
							interactive: {
								mode: " tap_accelerate " as "tap_accelerate",
								exitMode: "  " as "any",
								exitConditions: [
									{
										metric: " energy " as "energy",
										op: " gte " as "gte",
										value: 10,
									},
								],
							},
						},
					],
					afterEffects: [
						{
							type: " equip_dropped_item " as "equip_dropped_item",
							slot: "" as "head",
							mode: "" as "manual",
						},
						{
							type: " equip_item " as "equip_item",
							slot: " head " as "head",
							itemId: " hat_christmas ",
							mode: "   " as "manual",
						},
						{
							type: " unequip_slot " as "unequip_slot",
							slot: " face " as "face",
						},
					],
				}),
			],
		}),
		null,
		"validatePetRuleBundleForSave matches Go trim/empty/case normalization for zone, aiState, equip slot/mode, and enums",
	);
	assert(
		validatePetRuleBundleForSave({
			rules: [
				makeRule({
					id: "go-parity-equip-item-empty-slot",
					afterEffects: [{ type: "equip_item", slot: "" as "head", itemId: "hat_christmas" }],
				}),
			],
		}) !== null,
		"equip_item still rejects empty slot (only equip_dropped_item allows empty slot)",
	);

	// 7. Shared pure helper `selectQuickPanelRules` filters enabled non-empty manual_play rules deterministically.
	const qEnabled = makeRule({
		id: "q-enabled",
		enabled: true,
		triggers: [{ type: "manual_play", panelLabel: "招手" }],
	});
	const qAfterOnly = makeRule({
		id: "q-after-only",
		enabled: true,
		triggers: [{ type: "manual_play" }],
		steps: [],
		afterSteps: [{ kind: "perform", durationMs: 1000, bubbleText: "后段" }],
	});
	const qDisabled = makeRule({
		id: "q-disabled",
		enabled: false,
		triggers: [{ type: "manual_play" }],
	});
	const qEmpty = makeRule({
		id: "q-empty",
		enabled: true,
		triggers: [{ type: "manual_play" }],
		steps: [],
		afterSteps: [],
	});
	const qNonManual = makeRule({
		id: "q-poke",
		enabled: true,
		triggers: [{ type: "poke" }],
	});
	const selectedQuick = selectQuickPanelRules([
		qEnabled,
		qAfterOnly,
		qDisabled,
		qEmpty,
		qNonManual,
	]);
	assertEqual(
		selectedQuick.map((r) => r.id).join(","),
		"q-enabled,q-after-only",
		"selectQuickPanelRules keeps enabled non-empty manual_play rules only",
	);
}

function testSharedOverlayHelpers(): void {
	assertEqual(clampAnimationFadeMs(undefined), DEFAULT_PET_ANIMATION_FADE_MS, "default fade 220");
	assertEqual(clampAnimationFadeMs(Number.NaN), 220, "NaN fade defaults to 220");
	assertEqual(clampAnimationFadeMs(-50), 0, "negative fade clamped to 0");
	assertEqual(clampAnimationFadeMs(9999), 3000, "huge fade clamped to 3000");
	assertEqual(clampAnimationFadeMs(180.6), 181, "fade rounded");

	assertEqual(
		resolvePetMotionStyleCss("float"),
		"pet-prop-float 2.6s ease-in-out infinite",
		"default prefix float animation",
	);
	assertEqual(
		resolvePetMotionStyleCss("orbit", "pet-overlay"),
		"pet-overlay-orbit 3.2s linear infinite",
		"custom prefix orbit animation",
	);
	assertEqual(resolvePetMotionStyleCss("none"), "", "none returns empty string");
	assertEqual(resolvePetMotionStyleCss(undefined), "", "undefined returns empty string");

	const baseHat = makeItem({ id: "hat_birthday", name: "生日帽" });
	const ruleHat = makeItem({ id: "hat_christmas", name: "圣诞小红帽" });
	const withRule = resolveEffectiveEquippedItems([baseHat], [ruleHat]);
	assertEqual(withRule.length, 1, "rule equipItem replaces same-slot equipped item");
	assertEqual(withRule[0].id, "hat_christmas", "rule equipItem wins on head slot");
	const withoutRule = resolveEffectiveEquippedItems([baseHat], null);
	assertEqual(withoutRule.length, 1, "null rule equipItem preserves base");
	assertEqual(withoutRule[0].id, "hat_birthday", "base item preserved");
}

function testDefaultRulesBundleEndToEnd(): void {
	const rawBundle = defaultRulesJson as unknown as Pick<PetRuleListResponse, "stateVars" | "rules">;

	assertEqual(
		validatePetRuleBundleForSave(rawBundle),
		null,
		"sample rules bundle fixture passes validatePetRuleBundleForSave",
	);
	assertEqual(rawBundle.rules.length, 17, "default-rules.json defines 17 unified four-stage rules");

	let nowMs = new Date(2026, 11, 25, 10, 0, 0).getTime();
	const storage = makeMemoryStorage();
	const controller = new PetRuleRuntimeController({
		clock: () => nowMs,
		rng: () => 0.1,
		storage,
		aiChatEnabled: false,
	});

	const meatBun = makeItem({
		id: "snack_meat_bun",
		name: "鲜肉包",
		category: "food",
		preferredZone: "mouth",
		equippable: undefined,
	});
	const hulaHoop = makeItem({
		id: "toy_hula_hoop",
		name: "呼啦圈",
		category: "toy",
		preferredZone: "body",
		equippable: undefined,
	});
	const kite = makeItem({
		id: "toy_kite",
		name: "燕子风筝",
		category: "toy",
		preferredZone: "body",
		equippable: undefined,
	});
	const luanyingSword = makeItem({
		id: "toy_sword_luanying",
		name: "乱莺双剑",
		category: "toy",
		preferredZone: "body",
		equippable: {
			slot: "right_hand",
			anchor: { offsetX: 0, offsetY: 0, scale: 1, rotation: 0 },
		},
	});
	const bdayHat = makeItem({
		id: "hat_birthday",
		name: "生日帽",
		category: "headwear",
		preferredZone: "head",
	});
	const xmasHat = makeItem({
		id: "hat_christmas",
		name: "圣诞小红帽",
		category: "headwear",
		preferredZone: "head",
	});

	controller.setCatalog({
		expressions: ["happy", "curious", "closed_happy", "wink_left", "sleepy"],
		motionGroups: ["TapBody"],
		animations: [
			makeAnimation({ id: "pose_fat_belly", kind: "pose_override" }),
			makeAnimation({ id: "pose_hula_hoop", kind: "pose_override" }),
			makeAnimation({ id: "pose_pout_angry", kind: "pose_override" }),
			makeAnimation({ id: "pose_goofy_drool", kind: "pose_override" }),
			makeAnimation({ id: "pose_dazed", kind: "pose_override" }),
			makeAnimation({ id: "pose_thinking_scratch", kind: "pose_override" }),
			makeAnimation({ id: "prop_angry_vein", kind: "prop_overlay" }),
			makeAnimation({ id: "prop_butterfly", kind: "prop_overlay" }),
			makeAnimation({ id: "prop_question", kind: "prop_overlay" }),
		],
		items: [meatBun, hulaHoop, kite, luanyingSword, bdayHat, xmasHat],
		voicePack: {
			packId: "demo",
			readonly: true,
			versionTag: "v1",
			slots: [
				{
					slot: "feed_eat",
					label: "吃零食",
					lines: [
						{
							id: "fe1",
							text: "唔姆唔姆好好吃！",
							bubbleText: "唔姆唔姆～好香呀！",
							speakerSlot: "default",
							audioReady: true,
							audioUrl: "/api/pack/active/voice-pack/audio/fe1",
						},
					],
				},
				{
					slot: "holiday_xmas",
					label: "圣诞快乐",
					lines: [
						{
							id: "hx1",
							text: "圣诞快乐呀！",
							bubbleText: "圣诞快乐！戴上小红帽啦🎄",
							speakerSlot: "default",
							audioReady: true,
							audioUrl: "/api/pack/active/voice-pack/audio/hx1",
						},
					],
				},
			],
		},
	});
	controller.setRuleBundle({
		stateVars: rawBundle.stateVars,
		rules: rawBundle.rules,
		versionTag: "default-v1",
	});

	// 1. Quick panel rules come directly from enabled manual_play rules.
	const quickRules = controller.getQuickPanelRules();
	assertEqual(quickRules.length, 1, "1 default quick-panel manual_play rule (goofy_drool)");
	assertEqual(quickRules[0].id, "rule_goofy_drool_show", "merged goofy drool rule exposed");

	// 2. Feeding 3 times: feed #1/#2 execute afterEffects ONLY upon natural completion; feed #3 enters after phase immediately!
	assertEqual(controller.dispatchItemDrop(meatBun, "mouth", nowMs), true, "feed #1 triggers");
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_feed_snack_happy",
		"feed #1 runs happy rule",
	);
	assertEqual(
		controller.getSnapshot().activeStepResolution?.bubbleText,
		"唔姆唔姆～好香呀！",
		"empty step bubbleText follows voice pack line bubbleText",
	);
	assertEqual(
		controller.getSnapshot().stateValues.feed_count,
		0,
		"feed_count stays 0 while feed #1 active step is still playing",
	);
	// Poking mid-chew is blocked by global performance mutex lock.
	assertEqual(
		controller.dispatchPoke(nowMs + 500),
		false,
		"poke blocked while chewing animation holds mutex lock",
	);
	nowMs += 3300;
	controller.tick(nowMs);
	assertEqual(controller.getSnapshot().activeExecution, null, "feed #1 finished naturally");
	assertEqual(
		controller.getSnapshot().stateValues.feed_count,
		1,
		"feed_count=1 after feed #1 completes",
	);

	// Active item_drop bypasses the 1500ms passive gesture guard!
	nowMs += 500;
	assertEqual(
		controller.dispatchItemDrop(meatBun, "mouth", nowMs),
		true,
		"feed #2 item_drop allowed during post-performance gesture guard",
	);
	nowMs += 3300;
	controller.tick(nowMs);
	assertEqual(
		controller.getSnapshot().stateValues.feed_count,
		2,
		"feed_count=2 after feed #2 completes",
	);

	// Feed #3 hits overfed rule (steps empty -> immediately enters after phase and commits afterEffects atomically).
	nowMs += 500;
	assertEqual(controller.dispatchItemDrop(meatBun, "mouth", nowMs), true, "feed #3 triggers");
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_feed_overfed_fat",
		"feed #3 deterministically beats generic feed rule via higher specificity",
	);
	assertEqual(
		controller.getSnapshot().activeExecution?.phase,
		"after",
		"empty-steps overfed rule enters after phase immediately",
	);
	assertEqual(
		controller.getSnapshot().stateValues.feed_count,
		3,
		"feed_count=3 committed immediately",
	);
	assertEqual(controller.getSnapshot().stateValues.is_full_fat, true, "is_full_fat=true committed");

	// Player clicks bubble shortcut / opens inventory during overfed afterSteps -> clears playback but preserves committed overfed state!
	controller.clearActiveRule({ reason: "cleared", nowMs: nowMs + 500 });
	assertEqual(
		controller.getSnapshot().stateValues.feed_count,
		3,
		"afterEffects preserved on clear during afterSteps",
	);
	assertEqual(controller.getSnapshot().stateValues.is_full_fat, true, "is_full_fat preserved");

	// 3. Interactive hula hoop (four-stage rule): early cancel grants ZERO free slimming; natural exit clears feed_count & plays afterSteps!
	nowMs += 1000;
	assertEqual(
		controller.dispatchItemDrop(hulaHoop, "body", nowMs),
		true,
		"drop hula hoop starts interactive rule",
	);
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_toy_hula_accelerate",
		"hula hoop rule active",
	);
	assertEqual(
		controller.getSnapshot().activeInteractive?.mode,
		"tap_accelerate",
		"interactive runner active",
	);
	controller.feedInteractiveTap(nowMs + 100);
	assertEqual(
		controller.getSnapshot().activeInteractive?.locals.tap_count,
		1,
		"interactive tap counted",
	);
	// Early cancel via menu reset during active interactive phase -> MUST NOT run afterEffects or afterSteps.
	controller.clearActiveRule({ reason: "cleared", nowMs: nowMs + 200 });
	assertEqual(controller.getSnapshot().activeExecution, null, "hula hoop cleared");
	assertEqual(controller.getSnapshot().activeInteractive, null, "interactive runner disposed");
	assertEqual(
		controller.getSnapshot().stateValues.feed_count,
		3,
		"early cancel must NOT reset feed_count",
	);
	assertEqual(
		controller.getSnapshot().stateValues.is_full_fat,
		true,
		"early cancel must NOT clear is_full_fat",
	);

	// Drop hula hoop again after cooldown: 7 taps spaced 50ms yield 7*2.6 - 6*0.05*1.1 = 17.87 < 18, 8th tap crosses 18 and transitions atomically to after phase!
	nowMs += 1500;
	assertEqual(controller.dispatchItemDrop(hulaHoop, "body", nowMs), true, "hula hoop restarted");
	for (let i = 0; i < 7; i++) {
		nowMs += 50;
		controller.feedInteractiveTap(nowMs);
	}
	const snapBefore8th = controller.getSnapshot().activeInteractive;
	assert(
		snapBefore8th !== null && snapBefore8th.locals.energy < 18,
		"7 taps with 50ms decay stays just below energy=18 threshold",
	);
	nowMs += 50;
	controller.feedInteractiveTap(nowMs);
	assertEqual(controller.getSnapshot().activeInteractive, null, "8th tap exits interactive phase");
	assertEqual(controller.getSnapshot().activeExecution?.phase, "after", "entered afterSteps phase");
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_toy_hula_accelerate",
		"still inside hula hoop rule afterSteps",
	);
	assertEqual(
		controller.getSnapshot().stateValues.feed_count,
		0,
		"feed_count reset by afterEffects",
	);
	assertEqual(
		controller.getSnapshot().stateValues.is_full_fat,
		false,
		"is_full_fat cleared by afterEffects",
	);
	// Finish 3.6s hungry afterStep.
	nowMs += 3700;
	controller.tick(nowMs);
	assertEqual(controller.getSnapshot().activeExecution, null, "hula hoop afterStep completed");

	// 4. Cross-screen kite chase via multi-trigger OR (item_tease OR item_drop) + telemetry catches -> completes to afterSteps!
	nowMs += 2000;
	assertEqual(
		controller.dispatchItemTease(kite, "body", nowMs),
		true,
		"kite triggered by item_tease (2nd OR trigger)",
	);
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_toy_kite_cursor_chase",
		"kite cursor_chase rule active",
	);
	assertEqual(
		controller.getSnapshot().activeInteractive?.cursorItemId,
		"toy_kite",
		"cursorItemId defaults to triggering toy_kite",
	);
	nowMs += 200;
	controller.updateInteractiveChase({ dir: -1, speed: 220, dist: 50, caughtCount: 2 }, nowMs);
	assertEqual(controller.getSnapshot().activeInteractive?.mirrorX, true, "left run sets mirrorX");
	nowMs += 200;
	controller.updateInteractiveChase({ dir: 1, speed: 240, dist: 30, caughtCount: 3 }, nowMs);
	assertEqual(controller.getSnapshot().activeInteractive, null, "3 catches exits kite chase");
	assertEqual(controller.getSnapshot().activeExecution?.phase, "after", "kite enters afterSteps");
	nowMs += 3300;
	controller.tick(nowMs);
	assertEqual(controller.getSnapshot().activeExecution, null, "kite rule completed");

	// 5. Luanying twin swords timed_performance runs 30s -> exits to afterSteps.
	nowMs += 2000;
	assertEqual(
		controller.dispatchItemDrop(luanyingSword, "body", nowMs),
		true,
		"luanying sword dance starts",
	);
	assertEqual(
		controller.getSnapshot().activeInteractive?.mode,
		"timed_performance",
		"sword dance runs timed_performance",
	);
	nowMs += 30_100;
	controller.tick(nowMs);
	assertEqual(
		controller.getSnapshot().activeExecution?.phase,
		"after",
		"sword dance enters afterSteps",
	);
	nowMs += 3500;
	controller.tick(nowMs);
	assertEqual(controller.getSnapshot().activeExecution, null, "sword dance finished");

	// 6. Merged multi-trigger OR rule `rule_goofy_drool_show`: triggers via dispatchRuleById (manual_play) AND idle_interval.
	nowMs += 3000;
	assertEqual(
		controller.dispatchRuleById("rule_goofy_drool_show", { nowMs }),
		true,
		"dispatchRuleById triggers goofy_drool",
	);
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_goofy_drool_show",
		"goofy rule active",
	);
	nowMs += 6000;
	controller.tick(nowMs);
	assertEqual(controller.getSnapshot().activeExecution, null, "goofy 2-step finished");
	nowMs += 3000;
	assertEqual(
		controller.dispatchTrigger({ type: "idle_interval", idleMs: 96_000 }, { nowMs }),
		true,
		"idle_interval triggers the exact same merged goofy_drool rule",
	);
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_goofy_drool_show",
		"same merged rule",
	);
	controller.clearActiveRule({ reason: "cleared", nowMs });

	// 7. Dragging headwear to head: generic hat equips via generic rule; Christmas hat beats by itemId specificity.
	nowMs += 2000;
	assertEqual(
		controller.dispatchItemDrop(bdayHat, "head", nowMs),
		true,
		"drop birthday hat triggers",
	);
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_drop_headwear_equip",
		"birthday hat matches generic headwear rule",
	);
	assertEqual(
		controller.getSnapshot().equippedSlots.head?.itemId,
		"hat_birthday",
		"birthday hat worn immediately",
	);
	nowMs += 2800;
	controller.tick(nowMs);

	nowMs += 2000;
	assertEqual(
		controller.dispatchItemDrop(xmasHat, "head", nowMs),
		true,
		"drop christmas hat triggers",
	);
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_drop_christmas_hat_easter",
		"christmas hat beats generic rule by exact itemId specificity",
	);
	assertEqual(
		controller.getSnapshot().equippedSlots.head?.itemId,
		"hat_christmas",
		"christmas hat worn",
	);
	assertEqual(
		controller.getSnapshot().activeStepResolution?.bubbleText,
		"圣诞快乐！戴上小红帽啦🎄",
		"christmas hat voice bubble resolved",
	);

	// 8. Holiday date Dec 25 equips Christmas hat with mode="day", stays after greeting ends, unloads on Dec 26.
	controller.unequipSlot("head");
	controller.clearActiveRule({ reason: "cleared", nowMs });
	const dec25 = new Date(2026, 11, 25, 11, 0, 0);
	assertEqual(controller.triggerHolidayIfReady(dec25, true), true, "Dec 25 holiday fires");
	assertEqual(controller.getSnapshot().equippedSlots.head?.mode, "day", "holiday wears mode=day");
	controller.tick(dec25.getTime() + 7000);
	assertEqual(controller.getSnapshot().activeExecution, null, "6s greeting finished");
	assertEqual(
		controller.getSnapshot().equippedSlots.head?.itemId,
		"hat_christmas",
		"Christmas hat stays worn all day after greeting finishes",
	);
	const dec26 = new Date(2026, 11, 26, 9, 0, 0);
	assertEqual(controller.triggerHolidayIfReady(dec26, true), false, "Dec 26 is not a holiday");
	assertEqual(
		controller.getSnapshot().equippedSlots.head,
		undefined,
		"Christmas hat auto-unequipped on Dec 26",
	);

	// 9. AI chat isolation & dismissStateBoundRule.
	nowMs = dec26.getTime() + 5000;
	assertEqual(
		controller.dispatchAiChatState("thinking", nowMs),
		false,
		"ai_chat_state blocked while aiChatEnabled=false",
	);
	controller.setAiChatEnabled(true);
	assertEqual(
		controller.dispatchAiChatState("thinking", nowMs),
		true,
		"ai_chat_state runs when aiChatEnabled=true and idle",
	);
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_ai_thinking_scratch",
		"AI thinking rule active",
	);
	assertEqual(
		controller.dismissStateBoundRule("ai_chat_state", "thinking", nowMs + 100),
		false,
		"dismissStateBoundRule keeps matching thinking rule",
	);
	assertEqual(
		controller.dismissStateBoundRule("ai_chat_state", "speaking", nowMs + 200),
		true,
		"dismissStateBoundRule releases pure ai_chat_state rule when state changes",
	);
	assertEqual(controller.getSnapshot().activeExecution, null, "AI thinking rule dismissed cleanly");

	// 10. Teasing food twice near mouth -> #1 enters afterSteps & commits tease_count=1 immediately;
	//     #2 preempts afterSteps continuously, hits angry rule, and resets tease_count.
	nowMs += 2000;
	assertEqual(controller.dispatchItemTease(meatBun, "mouth", nowMs), true, "tease #1 triggers");
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_tease_snack_count",
		"tease #1 runs rule_tease_snack_count",
	);
	assertEqual(
		controller.getSnapshot().activeExecution?.phase,
		"after",
		"tease #1 enters afterSteps immediately for continuous teasing",
	);
	assertEqual(
		controller.getSnapshot().stateValues.tease_count,
		1,
		"tease_count=1 committed immediately on after phase",
	);
	nowMs += 500;
	assertEqual(
		controller.dispatchItemTease(meatBun, "mouth", nowMs),
		true,
		"tease #2 preempts tease #1 afterSteps without waiting 2.6s",
	);
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_tease_snack_angry",
		"tease #2 runs angry easter egg",
	);
	assertEqual(
		controller.getSnapshot().stateValues.tease_count,
		0,
		"tease_count reset immediately on after phase",
	);

	// 11. Pure "poke" + poke_count stateVar (decayAfterMs=5000): 1s-interval pokes trigger 1st -> 2nd -> 3rd angry pout,
	//     bypassing 1500ms guard, and decay cleanly back to 0 after 5s.
	nowMs += 3000;
	controller.tick(nowMs);
	assertEqual(controller.dispatchPoke(nowMs), true, "sample poke #1 triggers immediately");
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_poke_single",
		"sample poke #1 runs rule_poke_single",
	);
	assertEqual(controller.getSnapshot().stateValues.poke_count, 1, "poke_count=1 after poke #1");
	nowMs += 1000;
	assertEqual(controller.dispatchPoke(nowMs), true, "sample poke #2 preempts afterSteps at +1s");
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_poke_single",
		"sample poke #2 runs rule_poke_single",
	);
	assertEqual(controller.getSnapshot().stateValues.poke_count, 2, "poke_count=2 after poke #2");
	nowMs += 1000;
	assertEqual(controller.dispatchPoke(nowMs), true, "sample poke #3 triggers at +2s");
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_poke_rapid_pout",
		"sample poke #3 runs rule_poke_rapid_pout via poke_count>=2 specificity",
	);
	nowMs += 3900;
	controller.tick(nowMs);
	assertEqual(controller.getSnapshot().activeExecution, null, "angry pout finished");
	assertEqual(controller.getSnapshot().stateValues.poke_count, 0, "poke_count reset to 0");
	// Active poke 400ms after finish (inside 1500ms passive guard) MUST NOT be blocked.
	nowMs += 400;
	assertEqual(
		controller.isPostPerformanceGuardActive(nowMs),
		true,
		"passive guard active at +400ms",
	);
	assertEqual(controller.dispatchPoke(nowMs), true, "active poke bypasses 1500ms guard");
	assertEqual(controller.getSnapshot().stateValues.poke_count, 1, "poke_count=1");
	// Finish light poke afterSteps (3000ms) and wait past 5000ms decayAfterMs -> poke_count decays to 0.
	nowMs += 5100;
	controller.tick(nowMs);
	assertEqual(controller.getSnapshot().stateValues.poke_count, 0, "poke_count decayed after 5s");

	controller.dispose();
}

function testPetRuleRuntimeControllerLifecycle(): void {
	let nowMs = 10_000;
	const appliedLog: PetRuleStepAppliedEvent[] = [];
	const clearedLog: PetRuleClearedEvent[] = [];
	let stopVoiceCount = 0;

	const controller = new PetRuleRuntimeController({
		clock: () => nowMs,
		rng: () => 0.1,
		callbacks: {
			onStepApplied: (ev) => appliedLog.push(ev),
			onStopVoiceCue: () => {
				stopVoiceCount += 1;
			},
			onRuleCleared: (ev) => clearedLog.push(ev),
		},
	});

	let notifyCount = 0;
	const unsub = controller.subscribe(() => {
		notifyCount += 1;
	});

	const meatBun = makeItem({
		id: "snack_meat_bun",
		name: "鲜肉包",
		category: "food",
		preferredZone: "mouth",
		equippable: undefined,
	});
	const catalog: PetAssetCatalog = {
		expressions: ["Happy", "Excited", "Angry"],
		motionGroups: ["Idle", "TapBody"],
		animations: [],
		items: [makeItem({ id: "hat_christmas" }), meatBun],
		voicePack: makeVoicePack(),
	};
	controller.setCatalog(catalog);

	const idleNapRule = makeRule({
		id: "idle-nap",
		name: "挂机打盹",
		triggers: [{ type: "idle_interval", intervalMs: 5000 }],
		steps: [
			{ kind: "perform", durationMs: 3000, performanceId: "perf_happy", bubbleText: "打个盹先～" },
		],
	});
	const kiteRule = makeRule({
		id: "custom-kite",
		name: "自定义放风筝",
		cooldownMs: 30_000,
		triggers: [{ type: "manual_play", panelLabel: "放风筝", panelIcon: "🪁" }],
		steps: [
			{
				kind: "perform",
				durationMs: 1000,
				performanceId: "perf_excited",
				bubbleText: "放风筝第一步！",
			},
			{ kind: "perform", durationMs: 1000, bubbleText: "放风筝第二步！" },
		],
	});
	const disabledManualRule = makeRule({
		id: "disabled-manual",
		name: "禁用的手动规则",
		enabled: false,
		triggers: [{ type: "manual_play" }],
	});
	const emptyStepsManualRule = makeRule({
		id: "empty-steps-manual",
		name: "空步骤手动规则",
		triggers: [{ type: "manual_play" }],
		steps: [],
		afterSteps: [],
	});
	const pokeSingleRule = makeRule({
		id: "poke-single",
		name: "轻戳回应",
		cooldownMs: 0,
		triggers: [{ type: "poke" }],
		steps: [],
		afterEffects: [{ type: "inc_var", varKey: "poke_count", delta: 1 }],
		afterSteps: [{ kind: "perform", durationMs: 3000, bubbleText: "轻戳回应" }],
	});
	const pokeRapidRule = makeRule({
		id: "poke-rapid",
		name: "连戳 3 下叉腰",
		cooldownMs: 3000,
		triggers: [{ type: "poke" }],
		conditions: [{ varKey: "poke_count", op: "gte", value: 2 }],
		steps: [{ kind: "perform", durationMs: 3800, bubbleText: "别一直戳我！" }],
		afterEffects: [{ type: "reset_var", varKey: "poke_count" }],
	});
	const orbitRule = makeRule({
		id: "orbit-dizzy",
		name: "鼠标绕圈转晕",
		cooldownMs: 5000,
		triggers: [{ type: "cursor_orbit", minTurns: 2, windowMs: 4000 }],
		steps: [{ kind: "perform", durationMs: 2000, bubbleText: "晕啦" }],
	});
	const hoverRule = makeRule({
		id: "hover-shy",
		name: "鼠标停留害羞",
		cooldownMs: 1000,
		triggers: [{ type: "hover_duration", minMs: 500 }],
		steps: [{ kind: "perform", durationMs: 1500, bubbleText: "别一直盯着我" }],
	});
	const feedRule = makeRule({
		id: "feed-snack",
		name: "喂食测试",
		cooldownMs: 0,
		triggers: [{ type: "item_drop", itemCategory: "food", zone: "mouth" }],
		steps: [{ kind: "perform", durationMs: 2000, bubbleText: "嚼嚼" }],
		afterEffects: [{ type: "inc_var", varKey: "score", delta: 1 }],
	});
	const aiThinkRule = makeRule({
		id: "ai-think",
		name: "AI 思考",
		cooldownMs: 0,
		triggers: [{ type: "ai_chat_state", aiState: "thinking" }],
		steps: [{ kind: "perform", durationMs: 4000, bubbleText: "思考中..." }],
	});
	const christmasRule = makeRule({
		id: "xmas-greet",
		name: "圣诞问候",
		triggers: [{ type: "holiday_date", calendar: "gregorian", month: 12, day: 25 }],
		steps: [
			{
				kind: "perform",
				durationMs: 2000,
				equipItemIds: ["hat_christmas"],
				bubbleText: "圣诞快乐！",
			},
		],
	});

	// 1. Holiday waits for rulesSynced & stageReady before marking today done.
	const xmasDate = new Date(2026, 11, 25, 10, 0, 0);
	assertEqual(
		controller.triggerHolidayIfReady(xmasDate, false),
		false,
		"holiday waits for stageReady",
	);
	assertEqual(
		controller.triggerHolidayIfReady(xmasDate, true),
		false,
		"holiday waits for rulesSynced",
	);

	// 2. setRuleBundle versionTag idempotency & getQuickPanelRules auto-exposes all enabled non-empty manual_play rules.
	const allRules = [
		idleNapRule,
		kiteRule,
		disabledManualRule,
		emptyStepsManualRule,
		pokeSingleRule,
		pokeRapidRule,
		orbitRule,
		hoverRule,
		feedRule,
		aiThinkRule,
		christmasRule,
	];
	assertEqual(
		controller.setRuleBundle({
			stateVars: [
				{ key: "score", label: "积分", type: "number", defaultValue: 0, min: 0, max: 10 },
				{
					key: "poke_count",
					label: "连戳计数",
					type: "number",
					defaultValue: 0,
					min: 0,
					max: 5,
					decayAfterMs: 5000,
				},
			],
			rules: allRules,
			versionTag: "rules-v1",
		}),
		true,
		"initial setRuleBundle returns true",
	);
	const quickPanel = controller.getQuickPanelRules();
	assertEqual(
		quickPanel.length,
		1,
		"getQuickPanelRules exposes all enabled non-empty manual_play rules automatically",
	);
	assertEqual(quickPanel[0].id, "custom-kite", "custom-kite exposed in quick panel");
	const notifiesAfterLoad = notifyCount;
	assertEqual(
		controller.setRuleBundle({ stateVars: [], rules: [...allRules], versionTag: "rules-v1" }),
		false,
		"identical versionTag is strictly idempotent",
	);
	assertEqual(notifyCount, notifiesAfterLoad, "identical versionTag triggers zero re-renders");

	// 3. Single global mutex lock + AI independence:
	// Once idle-nap holds the lock, dispatchRuleById (without forcePreempt), poke, orbit, item_drop, AI chat, AND setConversationBusy(true) MUST NOT preempt it!
	nowMs = 50_000;
	controller.setAiChatEnabled(true);
	assertEqual(
		controller.dispatchTrigger({ type: "idle_interval", idleMs: 6000 }, { nowMs }),
		true,
		"idle-nap acquires lock",
	);
	assertEqual(
		controller.dispatchRuleById("custom-kite", { nowMs: nowMs + 100 }),
		false,
		"global mutex blocks manual rule dispatchRuleById while another rule is active",
	);
	assertEqual(
		controller.dispatchItemDrop(meatBun, "mouth", nowMs + 120),
		false,
		"global mutex blocks item_drop while rule is active",
	);
	assertEqual(
		controller.dispatchPoke(nowMs + 140),
		false,
		"global mutex blocks poke while rule is active",
	);
	assertEqual(
		controller.dispatchAiChatState("thinking", nowMs + 160),
		false,
		"global mutex blocks ai_chat_state while rule is active",
	);
	controller.setConversationBusy(true);
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"idle-nap",
		"setConversationBusy(true) MUST NOT kill active P2 rule",
	);
	assertEqual(
		controller.dismissStateBoundRule("ai_chat_state", null, nowMs + 200),
		false,
		"dismissStateBoundRule MUST NOT interrupt non-AI performance",
	);
	controller.setConversationBusy(false);

	// Only explicit forcePreempt: true can preempt an active lock (e.g. minigame companion reaction).
	const stopBeforeForce = stopVoiceCount;
	const clearedBeforeForce = clearedLog.length;
	assertEqual(
		controller.dispatchRuleById("custom-kite", { nowMs: nowMs + 300, forcePreempt: true }),
		true,
		"forcePreempt=true can preempt active lock",
	);
	assertEqual(clearedLog.length, clearedBeforeForce + 1, "forcePreempt fires onRuleCleared");
	assertEqual(
		clearedLog[clearedLog.length - 1].reason,
		"preempted",
		"forcePreempt emits cleared reason=preempted",
	);
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"custom-kite",
		"custom-kite active",
	);
	assert(stopVoiceCount > stopBeforeForce, "preemption stops prior voice cue");

	// Step transition without new voiceSlot preserves cue; natural finish preserves cue & starts 1500ms guard.
	const stopBeforeStep = stopVoiceCount;
	controller.tick(nowMs + 1300);
	assertEqual(controller.getSnapshot().activeExecution?.stepIndex, 1, "advanced to step 1");
	assertEqual(stopVoiceCount, stopBeforeStep, "step transition without new voiceSlot keeps cue");
	assertEqual(appliedLog[appliedLog.length - 1].isStepTransition, true, "isStepTransition=true");

	const finishAt = nowMs + 2400;
	const stopBeforeFinish = stopVoiceCount;
	controller.tick(finishAt);
	assertEqual(controller.getSnapshot().activeExecution, null, "custom-kite completed");
	assertEqual(stopVoiceCount, stopBeforeFinish, "natural finish keeps cue");
	assertEqual(clearedLog[clearedLog.length - 1].reason, "finished", "cleared reason=finished");

	// 4. Hard 1500ms post-performance passive-gesture guard: blocks passive gestures (orbit/hover)
	//    while active clicks (poke) and active item_drop bypass it!
	assertEqual(
		controller.isPostPerformanceGuardActive(finishAt + 500),
		true,
		"post-performance guard active at +500ms",
	);
	assertEqual(
		controller.canAcceptActivePoke(),
		true,
		"active poke remains accepted during 1500ms passive-gesture guard",
	);
	assertEqual(
		controller.dispatchTrigger(
			{ type: "hover_duration", durationMs: 2000 },
			{ nowMs: finishAt + 800 },
		),
		false,
		"hover_duration blocked during 1500ms guard",
	);
	for (let i = 0; i <= 36; i++) {
		const theta = (i * 2 * Math.PI) / 16;
		const orbit = controller.feedPointerSample({
			x: 200 + Math.cos(theta) * 70,
			y: 200 + Math.sin(theta) * 70,
			anchorX: 200,
			anchorY: 200,
			nowMs: finishAt + 100 + i * 25,
		});
		assertEqual(orbit.ruleTriggered, false, `orbit step ${i} blocked during 1500ms guard`);
	}
	// Active item_drop IS allowed during the 1500ms passive gesture guard!
	assertEqual(
		controller.dispatchItemDrop(meatBun, "mouth", finishAt + 900),
		true,
		"explicit item_drop bypasses 1500ms passive gesture guard",
	);
	// Large frame-skip jump past entire active step still commits afterEffects exactly once!
	const feedDoneAt = finishAt + 900 + 5000;
	controller.tick(feedDoneAt);
	assertEqual(controller.getSnapshot().activeExecution, null, "feed finished on jump tick");
	assertEqual(
		controller.getSnapshot().stateValues.score,
		1,
		"afterEffects committed once on jump tick",
	);

	// 5. Pure "poke" zero-delay dispatch + poke_count accumulation (1s intervals & 5s decay):
	// Case A: Active poke inside 1500ms guard after feed finishes triggers poke-single immediately with zero delay.
	const pokeBase = feedDoneAt + 300;
	assertEqual(
		controller.isPostPerformanceGuardActive(pokeBase),
		true,
		"passive guard still active at +300ms after feed",
	);
	assertEqual(controller.dispatchPoke(pokeBase), true, "poke #1 triggers immediately inside guard");
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"poke-single",
		"poke #1 activates poke-single immediately",
	);
	assertEqual(controller.getSnapshot().stateValues.poke_count, 1, "poke_count=1 after poke #1");

	// Case B: 1-second-interval pokes (#2 at +1s, #3 at +2s) escalate cleanly into poke-rapid and reset poke_count on finish.
	assertEqual(controller.dispatchPoke(pokeBase + 1000), true, "poke #2 preempts afterSteps at +1s");
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"poke-single",
		"poke #2 runs poke-single",
	);
	assertEqual(controller.getSnapshot().stateValues.poke_count, 2, "poke_count=2 after poke #2");

	assertEqual(controller.dispatchPoke(pokeBase + 2000), true, "poke #3 triggers at +2s");
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"poke-rapid",
		"poke #3 triggers poke-rapid immediately",
	);
	// During poke-rapid active step, another poke is blocked by the performance mutex lock.
	assertEqual(
		controller.dispatchPoke(pokeBase + 2200),
		false,
		"poke blocked during poke-rapid active step",
	);
	const afterRapidFinish = pokeBase + 2000 + 3900;
	controller.tick(afterRapidFinish);
	assertEqual(controller.getSnapshot().activeExecution, null, "poke-rapid finished");
	assertEqual(
		controller.getSnapshot().stateValues.poke_count,
		0,
		"poke_count reset after poke-rapid",
	);

	// Case C: poke_count decays back to 0 after 5000ms idle so a later poke starts fresh.
	const decayBase = afterRapidFinish + 200;
	assertEqual(controller.dispatchPoke(decayBase), true, "fresh poke #1");
	assertEqual(controller.getSnapshot().stateValues.poke_count, 1, "poke_count=1");
	controller.tick(decayBase + 5100);
	assertEqual(controller.getSnapshot().stateValues.poke_count, 0, "poke_count decayed back to 0");
	assertEqual(controller.dispatchPoke(decayBase + 5200), true, "post-decay poke triggers single");
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"poke-single",
		"post-decay poke stays on poke-single",
	);
	const finalPokeAt = decayBase + 5200;
	unsub();
	controller.dispose();
	assertEqual(
		controller.dispatchRuleById("custom-kite", { nowMs: finalPokeAt + 5000 }),
		false,
		"disposed controller ignores subsequent calls",
	);
}

function testRuntimeInteractiveIntegrationAndPreemption(): void {
	const storage = makeMemoryStorage();
	let nowMs = new Date(2026, 11, 22, 16, 0, 0).getTime();

	const kiteItem = makeItem({
		id: "toy_kite",
		name: "风筝",
		category: "toy",
		equippable: undefined,
	});
	const stateVars: PetStateVarSpec[] = [
		{ key: "tap_done", label: "点按完成", type: "number", defaultValue: 0, min: 0, max: 10 },
		{ key: "chase_done", label: "追逐完成", type: "number", defaultValue: 0, min: 0, max: 10 },
		{ key: "timed_done", label: "计时完成", type: "number", defaultValue: 0, min: 0, max: 10 },
	];

	const tapRule = makeRule({
		id: "interactive-tap-full",
		name: "连点呼啦圈",
		triggers: [{ type: "manual_play" }],
		steps: [
			{
				kind: "interactive",
				performanceId: "perf_happy",
				interactive: {
					mode: "tap_accelerate",
					exitMode: "any",
					exitConditions: [{ metric: "tap_count", op: "gte", value: 3 }],
					baseFps: 8,
					maxFps: 20,
					tapBoost: 10,
					decayPerSec: 0,
				},
			},
		],
		afterEffects: [{ type: "inc_var", varKey: "tap_done", delta: 1 }],
		afterSteps: [
			{
				kind: "perform",
				durationMs: 600,
				performanceId: "perf_happy",
				bubbleText: "呼啦圈转完啦！",
			},
			{ kind: "perform", durationMs: 500, performanceId: "perf_calm", bubbleText: "歇一口气～" },
		],
	});

	const chaseRule = makeRule({
		id: "interactive-chase-full",
		name: "追风筝",
		triggers: [{ type: "item_drop", itemId: "toy_kite", zone: "any" }],
		steps: [
			{
				kind: "interactive",
				interactive: {
					mode: "cursor_chase",
					exitMode: "any",
					exitConditions: [{ metric: "catch_count", op: "gte", value: 2 }],
					baseFps: 10,
					catchRadiusPx: 50,
				},
			},
		],
		afterEffects: [{ type: "inc_var", varKey: "chase_done", delta: 1 }],
		afterSteps: [
			{ kind: "perform", durationMs: 700, performanceId: "perf_happy", bubbleText: "抓到风筝啦！" },
			{ kind: "perform", durationMs: 500, performanceId: "perf_calm", bubbleText: "好开心～" },
		],
	});

	const timedRule = makeRule({
		id: "interactive-timed-full",
		name: "定时舞剑",
		triggers: [{ type: "manual_play" }],
		steps: [
			{
				kind: "interactive",
				interactive: {
					mode: "timed_performance",
					exitMode: "any",
					exitConditions: [{ metric: "elapsed_sec", op: "gte", value: 2 }],
				},
			},
		],
		afterEffects: [{ type: "inc_var", varKey: "timed_done", delta: 1 }],
		afterSteps: [
			{ kind: "perform", durationMs: 600, performanceId: "perf_happy", bubbleText: "收剑行礼！" },
		],
	});

	const preemptRule = makeRule({
		id: "minigame-preempt-react",
		name: "小游戏强切反馈",
		triggers: [{ type: "manual_play" }],
		steps: [
			{ kind: "perform", durationMs: 900, performanceId: "perf_surprised", bubbleText: "接招！" },
		],
	});

	const eventOrder: string[] = [];
	let snapshotDuringPreemptCleared: {
		activeExecution: unknown;
		activeInteractive: unknown;
	} | null = null;
	let stopVoiceCount = 0;

	const controller = new PetRuleRuntimeController({
		storage,
		clock: () => nowMs,
		rng: () => 0,
		callbacks: {
			onStepApplied: (ev) => {
				eventOrder.push(
					`applied:${ev.execution.ruleId}:${ev.execution.phase}:${ev.execution.stepIndex}`,
				);
			},
			onRuleCleared: (ev) => {
				eventOrder.push(`cleared:${ev.reason}`);
				if (ev.reason === "preempted") {
					const snap = controller.getSnapshot();
					snapshotDuringPreemptCleared = {
						activeExecution: snap.activeExecution,
						activeInteractive: snap.activeInteractive,
					};
				}
			},
			onStopVoiceCue: () => {
				stopVoiceCount += 1;
			},
		},
	});
	controller.setRuleBundle({
		stateVars,
		rules: [tapRule, chaseRule, timedRule, preemptRule],
		versionTag: "interactive-int-v1",
	});

	// 1. tap_accelerate -> feedInteractiveTap completes -> atomic afterEffects -> sequential afterSteps -> finished.
	assertEqual(
		controller.dispatchRuleById("interactive-tap-full", { nowMs }),
		true,
		"start tap interactive rule",
	);
	assertEqual(
		controller.getSnapshot().activeInteractive?.mode,
		"tap_accelerate",
		"activeInteractive exposed on interactive step",
	);
	assertEqual(
		controller.getSnapshot().stateValues.tap_done,
		0,
		"afterEffects not committed before interactive finishes",
	);

	nowMs += 100;
	assertEqual(controller.feedInteractiveTap(nowMs).completed, false, "tap 1 does not complete");
	nowMs += 100;
	assertEqual(controller.feedInteractiveTap(nowMs).completed, false, "tap 2 does not complete");
	assertEqual(controller.getSnapshot().stateValues.tap_done, 0, "still 0 after 2 taps");

	nowMs += 100;
	const tap3 = controller.feedInteractiveTap(nowMs);
	assertEqual(tap3.completed, true, "tap 3 completes tap_accelerate step");
	assertEqual(
		controller.getSnapshot().activeInteractive,
		null,
		"activeInteractive cleared upon entering after phase",
	);
	assertEqual(
		controller.getSnapshot().activeExecution?.phase,
		"after",
		"entered after phase after interactive completes",
	);
	assertEqual(
		controller.getSnapshot().activeExecution?.stepIndex,
		1,
		"advanced to first afterStep (timeline index 1)",
	);
	assertEqual(
		controller.getSnapshot().stateValues.tap_done,
		1,
		"afterEffects committed atomically once on entering after phase",
	);

	nowMs += 600;
	controller.tick(nowMs);
	assertEqual(
		controller.getSnapshot().activeExecution?.stepIndex,
		2,
		"advanced to second afterStep (timeline index 2)",
	);
	assertEqual(
		controller.getSnapshot().stateValues.tap_done,
		1,
		"afterEffects not re-applied across afterSteps",
	);

	nowMs += 500;
	controller.tick(nowMs);
	assertEqual(controller.getSnapshot().activeExecution, null, "tap rule naturally finished");
	assertEqual(
		controller.getSnapshot().stateValues.tap_done,
		1,
		"afterEffects remains 1 on natural finish",
	);
	assertEqual(
		eventOrder[eventOrder.length - 1],
		"cleared:finished",
		"tap rule emits cleared:finished",
	);

	// 2. cursor_chase -> updateInteractiveChase catches -> atomic afterEffects -> sequential afterSteps.
	nowMs += 200;
	assertEqual(
		controller.dispatchItemDrop(kiteItem, "body", nowMs),
		true,
		"item_drop starts cursor_chase rule",
	);
	assertEqual(
		controller.getSnapshot().activeInteractive?.mode,
		"cursor_chase",
		"activeInteractive is cursor_chase",
	);
	assertEqual(
		controller.getSnapshot().activeInteractive?.triggerItemId,
		"toy_kite",
		"triggerItemId propagated to InteractiveStepRunner",
	);
	assertEqual(
		controller.getSnapshot().activeInteractive?.cursorItemId,
		"toy_kite",
		"cursorItemId defaults to triggerItemId",
	);

	// Catch #1 (caughtCount=1), then continue chasing, then Catch #2 (caughtCount=2) completes step.
	nowMs += 100;
	controller.updateInteractiveChase({ dir: 1, speed: 180, dist: 30, caughtCount: 1 }, nowMs);
	assertEqual(
		controller.getSnapshot().activeInteractive?.locals.catch_count,
		1,
		"catch_count=1 after first catch",
	);
	assertEqual(controller.getSnapshot().stateValues.chase_done, 0, "afterEffects not yet committed");

	nowMs += 100;
	controller.updateInteractiveChase({ dir: -1, speed: 160, dist: 160, caughtCount: 1 }, nowMs);
	nowMs += 100;
	const chaseAfter2 = controller.updateInteractiveChase(
		{ dir: -1, speed: 200, dist: 25, caughtCount: 2 },
		nowMs,
	);
	assertEqual(
		chaseAfter2,
		null,
		"updateInteractiveChase returns null once transitioning out of interactive",
	);
	assertEqual(
		controller.getSnapshot().activeExecution?.phase,
		"after",
		"chase rule transitioned into after phase",
	);
	assertEqual(
		controller.getSnapshot().stateValues.chase_done,
		1,
		"chase afterEffects committed once",
	);

	// 3. Mid-after-phase clearActiveRule preserves already-committed afterEffects.
	nowMs += 200;
	controller.clearActiveRule({ reason: "cleared", nowMs });
	assertEqual(controller.getSnapshot().activeExecution, null, "cleared mid-after phase");
	assertEqual(
		controller.getSnapshot().stateValues.chase_done,
		1,
		"mid-after clear preserves already committed afterEffects",
	);
	assertEqual(
		eventOrder[eventOrder.length - 1],
		"cleared:cleared",
		"mid-after clear emits cleared:cleared",
	);

	// 4. timed_performance -> tick completes -> atomic afterEffects -> afterSteps finish.
	nowMs += 200;
	assertEqual(
		controller.dispatchRuleById("interactive-timed-full", { nowMs }),
		true,
		"start timed_performance",
	);
	assertEqual(
		controller.getSnapshot().activeInteractive?.mode,
		"timed_performance",
		"timed_performance runner active",
	);
	nowMs += 1000;
	controller.tick(nowMs);
	assertEqual(
		controller.getSnapshot().activeExecution?.phase,
		"active",
		"still active at 1s (< 2s)",
	);
	assertEqual(controller.getSnapshot().stateValues.timed_done, 0, "timed_done still 0 at 1s");

	nowMs += 1000;
	controller.tick(nowMs);
	assertEqual(
		controller.getSnapshot().activeExecution?.phase,
		"after",
		"timed_performance transitions to after phase at 2s",
	);
	assertEqual(controller.getSnapshot().activeInteractive, null, "interactive runner disposed");
	assertEqual(controller.getSnapshot().stateValues.timed_done, 1, "timed afterEffects committed");

	nowMs += 600;
	controller.tick(nowMs);
	assertEqual(controller.getSnapshot().activeExecution, null, "timed rule finished");
	assertEqual(controller.getSnapshot().stateValues.timed_done, 1, "timed_done stays 1");

	// 5. Mid-interactive clearActiveRule({ reason: "cleared" }) MUST NOT commit afterEffects or enter afterSteps.
	nowMs += 200;
	assertEqual(
		controller.dispatchRuleById("interactive-tap-full", { nowMs }),
		true,
		"restart tap interactive",
	);
	nowMs += 100;
	controller.feedInteractiveTap(nowMs);
	const eventsBeforeCancel = eventOrder.length;
	nowMs += 100;
	controller.clearActiveRule({ reason: "cleared", nowMs });
	assertEqual(controller.getSnapshot().activeExecution, null, "interactive cancelled cleanly");
	assertEqual(controller.getSnapshot().activeInteractive, null, "interactive snapshot cleared");
	assertEqual(
		controller.getSnapshot().stateValues.tap_done,
		1,
		"mid-interactive cancel MUST NOT commit afterEffects",
	);
	assertEqual(
		eventOrder.slice(eventsBeforeCancel).join(","),
		"cleared:cleared",
		"mid-interactive cancel does not apply any afterSteps",
	);

	// 6. forcePreempt: true preempting an active interactive step MUST emit onRuleCleared({ reason: "preempted" })
	//    with empty snapshot BEFORE applying the new rule, and MUST NOT commit the preempted rule's afterEffects.
	nowMs += 200;
	assertEqual(
		controller.dispatchRuleById("interactive-timed-full", { nowMs }),
		true,
		"start timed before preempt",
	);
	nowMs += 500;
	controller.tick(nowMs);
	assertEqual(
		controller.getSnapshot().activeInteractive?.mode,
		"timed_performance",
		"timed interactive running prior to preempt",
	);
	const eventsBeforePreempt = eventOrder.length;
	const stopsBeforePreempt = stopVoiceCount;
	snapshotDuringPreemptCleared = null;

	nowMs += 100;
	assertEqual(
		controller.dispatchRuleById("minigame-preempt-react", { nowMs, forcePreempt: true }),
		true,
		"forcePreempt preempts active interactive step",
	);
	assert(stopVoiceCount > stopsBeforePreempt, "preempt stops previous voice cue");
	assertEqual(
		eventOrder.slice(eventsBeforePreempt).join(","),
		"cleared:preempted,applied:minigame-preempt-react:active:0",
		"preempt emits onRuleCleared(preempted) strictly before new onStepApplied",
	);
	assert(
		snapshotDuringPreemptCleared !== null,
		"captured snapshot during onRuleCleared(preempted)",
	);
	const preemptSnap = snapshotDuringPreemptCleared as {
		activeExecution: unknown;
		activeInteractive: unknown;
	};
	assertEqual(
		preemptSnap.activeExecution,
		null,
		"activeExecution is null during onRuleCleared(preempted)",
	);
	assertEqual(
		preemptSnap.activeInteractive,
		null,
		"activeInteractive is null during onRuleCleared(preempted)",
	);
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"minigame-preempt-react",
		"new preempting rule is now active",
	);
	assertEqual(
		controller.getSnapshot().activeInteractive,
		null,
		"preempting perform rule has activeInteractive=null",
	);
	assertEqual(
		controller.getSnapshot().stateValues.timed_done,
		1,
		"preempted interactive rule MUST NOT commit afterEffects",
	);

	controller.dispose();
}

function testAfterPhaseActivePreemptionAndFeedingFlow(): void {
	// 1. Pure trigger classification & preemption matrix.
	for (const activeType of [
		"poke",
		"item_drop",
		"item_tease",
		"manual_play",
		"cursor_orbit",
	] as const) {
		assertEqual(isUserActiveTrigger(activeType), true, `${activeType} is an active user trigger`);
	}
	for (const passiveType of [
		"idle_interval",
		"hover_duration",
		"schedule_time",
		"holiday_date",
		"ai_chat_state",
	] as const) {
		assertEqual(isUserActiveTrigger(passiveType), false, `${passiveType} is a passive trigger`);
	}

	const storage = makeMemoryStorage();
	let nowMs = new Date(2026, 11, 25, 12, 0, 0).getTime();
	let voiceStops = 0;
	const clearedReasons: string[] = [];

	const foodItem = makeItem({
		id: "snack_meat_bun",
		name: "大肉包",
		category: "food",
		equippable: undefined,
	});
	const toyItem = makeItem({
		id: "toy_ball",
		name: "皮球",
		category: "toy",
		equippable: undefined,
	});

	const stateVars: PetStateVarSpec[] = [
		{ key: "feed_count", label: "饱腹次数", type: "number", defaultValue: 0, min: 0, max: 3 },
		{ key: "is_full_fat", label: "吃撑状态", type: "boolean", defaultValue: false },
		{ key: "tease_count", label: "逗食计数", type: "number", defaultValue: 0, min: 0, max: 5 },
		{
			key: "poke_count",
			label: "连戳计数",
			type: "number",
			defaultValue: 0,
			min: 0,
			max: 5,
			decayAfterMs: 5000,
		},
	];

	const feedNormalRule = makeRule({
		id: "rule_feed_normal",
		name: "正常喂食",
		cooldownMs: 0,
		triggers: [{ type: "item_drop", itemCategory: "food", zone: "mouth" }],
		steps: [
			{ kind: "perform", durationMs: 3200, performanceId: "perf_happy", voiceSlot: "feed_eat" },
		],
		afterEffects: [{ type: "inc_var", varKey: "feed_count", delta: 1 }],
		afterSteps: [
			{ kind: "perform", durationMs: 4000, bubbleText: "吃完啦～", voiceSlot: "after_cue" },
		],
	});
	const feedOverfedRule = makeRule({
		id: "rule_feed_overfed",
		name: "吃撑变胖",
		cooldownMs: 0,
		triggers: [{ type: "item_drop", itemCategory: "food", zone: "mouth" }],
		conditions: [
			{ varKey: "feed_count", op: "gte", value: 2 },
			{ varKey: "is_full_fat", op: "eq", value: false },
		],
		steps: [],
		afterEffects: [
			{ type: "inc_var", varKey: "feed_count", delta: 1 },
			{ type: "set_var", varKey: "is_full_fat", value: true },
		],
		afterSteps: [
			{ kind: "perform", durationMs: 10000, bubbleText: "吃撑啦！", voiceSlot: "feed_fat" },
		],
	});
	const toyDropRule = makeRule({
		id: "rule_toy_drop",
		name: "玩皮球",
		cooldownMs: 0,
		triggers: [{ type: "item_drop", itemId: "toy_ball", zone: "any" }],
		steps: [{ kind: "perform", durationMs: 1000, bubbleText: "抛皮球！" }],
	});
	const teaseRule = makeRule({
		id: "rule_tease",
		name: "逗食",
		cooldownMs: 0,
		triggers: [{ type: "item_tease", itemCategory: "food", zone: "mouth" }],
		steps: [{ kind: "perform", durationMs: 1000, bubbleText: "别逗我啦" }],
	});
	const manualRule = makeRule({
		id: "rule_manual_dance",
		name: "手动跳舞",
		cooldownMs: 0,
		triggers: [{ type: "manual_play", panelLabel: "跳舞" }],
		steps: [{ kind: "perform", durationMs: 1000, bubbleText: "跳支舞！" }],
	});
	const pokeSingleRule = makeRule({
		id: "rule_poke_1",
		name: "轻戳",
		cooldownMs: 0,
		triggers: [{ type: "poke" }],
		steps: [],
		afterEffects: [{ type: "inc_var", varKey: "poke_count", delta: 1 }],
		afterSteps: [{ kind: "perform", durationMs: 1000, bubbleText: "轻戳一下" }],
	});
	const pokeRapidRule = makeRule({
		id: "rule_poke_3",
		name: "连戳",
		cooldownMs: 0,
		triggers: [{ type: "poke" }],
		conditions: [{ varKey: "poke_count", op: "gte", value: 2 }],
		steps: [{ kind: "perform", durationMs: 1000, bubbleText: "连戳三次" }],
		afterEffects: [{ type: "reset_var", varKey: "poke_count" }],
	});
	const orbitRule = makeRule({
		id: "rule_orbit_2",
		name: "转晕",
		cooldownMs: 0,
		triggers: [{ type: "cursor_orbit", minTurns: 2, windowMs: 4000 }],
		steps: [{ kind: "perform", durationMs: 1000, bubbleText: "晕啦" }],
	});
	const passiveIdleRule = makeRule({
		id: "rule_passive_idle",
		name: "发呆",
		cooldownMs: 0,
		triggers: [{ type: "idle_interval", intervalMs: 1000 }],
		steps: [{ kind: "perform", durationMs: 1000, bubbleText: "发呆" }],
	});
	const passiveHoverRule = makeRule({
		id: "rule_passive_hover",
		name: "悬停",
		cooldownMs: 0,
		triggers: [{ type: "hover_duration", minMs: 1000 }],
		steps: [{ kind: "perform", durationMs: 1000, bubbleText: "悬停" }],
	});
	const passiveScheduleRule = makeRule({
		id: "rule_passive_schedule",
		name: "正午报时",
		cooldownMs: 0,
		triggers: [{ type: "schedule_time", times: ["12:00"] }],
		steps: [{ kind: "perform", durationMs: 1000, bubbleText: "吃饭啦" }],
	});
	const passiveHolidayRule = makeRule({
		id: "rule_passive_holiday",
		name: "圣诞问候",
		cooldownMs: 0,
		triggers: [{ type: "holiday_date", calendar: "gregorian", month: 12, day: 25 }],
		steps: [{ kind: "perform", durationMs: 1000, bubbleText: "圣诞快乐" }],
	});
	const passiveAiRule = makeRule({
		id: "rule_passive_ai",
		name: "AI 思考",
		cooldownMs: 0,
		triggers: [{ type: "ai_chat_state", aiState: "thinking" }],
		steps: [{ kind: "perform", durationMs: 1000, bubbleText: "思考中" }],
	});

	const controller = new PetRuleRuntimeController({
		clock: () => nowMs,
		rng: () => 0,
		storage,
		aiChatEnabled: true,
		callbacks: {
			onStopVoiceCue: () => {
				voiceStops += 1;
			},
			onRuleCleared: (ev) => {
				clearedReasons.push(ev.reason);
			},
		},
	});
	controller.setRuleBundle({
		stateVars,
		rules: [
			feedNormalRule,
			feedOverfedRule,
			toyDropRule,
			teaseRule,
			manualRule,
			pokeSingleRule,
			pokeRapidRule,
			orbitRule,
			passiveIdleRule,
			passiveHoverRule,
			passiveScheduleRule,
			passiveHolidayRule,
			passiveAiRule,
		],
		versionTag: "after-preempt-v1",
	});

	// 2. Active phase (`steps`) MUST block all 5 active triggers, and mid-active cancel MUST NOT commit afterEffects.
	assertEqual(controller.dispatchItemDrop(foodItem, "mouth", nowMs), true, "start feed #1");
	assertEqual(controller.getSnapshot().activeExecution?.phase, "active", "in active phase");
	assertEqual(
		canPreemptActiveExecution(controller.getSnapshot().activeExecution, "item_drop"),
		false,
		"cannot preempt active phase",
	);
	assertEqual(
		controller.dispatchItemDrop(toyItem, "body", nowMs + 100),
		false,
		"item_drop blocked in active",
	);
	assertEqual(
		controller.dispatchItemTease(foodItem, "mouth", nowMs + 120),
		false,
		"item_tease blocked in active",
	);
	assertEqual(
		controller.dispatchRuleById("rule_manual_dance", { nowMs: nowMs + 140 }),
		false,
		"manual_play blocked in active",
	);
	assertEqual(controller.dispatchPoke(nowMs + 160), false, "poke blocked in active");
	assertEqual(
		controller.feedPointerSample({
			x: 160,
			y: 100,
			anchorX: 100,
			anchorY: 100,
			nowMs: nowMs + 180,
		}).ruleTriggered,
		false,
		"cursor_orbit blocked in active",
	);
	// Mid-active explicit cancel skips afterEffects!
	controller.clearActiveRule({ reason: "cleared", nowMs: nowMs + 200 });
	assertEqual(
		controller.getSnapshot().stateValues.feed_count,
		0,
		"mid-active cancel must not increment feed_count",
	);

	// Helper to drive feedNormalRule into phase === "after".
	const enterAfterPhase = (expectedFeedCount: number) => {
		nowMs += POST_PERFORMANCE_GUARD_MS + 100;
		assertEqual(
			controller.dispatchItemDrop(foodItem, "mouth", nowMs),
			true,
			"start feed to enter after",
		);
		nowMs += 3200;
		controller.tick(nowMs);
		assertEqual(controller.getSnapshot().activeExecution?.phase, "after", "entered after phase");
		assertEqual(
			controller.getSnapshot().stateValues.feed_count,
			expectedFeedCount,
			`feed_count settled to ${expectedFeedCount} on entering after phase`,
		);
	};

	// 3. Enter phase === "after" -> ALL 5 passive triggers MUST stay blocked!
	enterAfterPhase(1);
	assertEqual(
		canPreemptActiveExecution(controller.getSnapshot().activeExecution, "poke"),
		true,
		"active trigger can preempt after phase",
	);
	assertEqual(
		canPreemptActiveExecution(controller.getSnapshot().activeExecution, "idle_interval"),
		false,
		"passive trigger cannot preempt after phase",
	);
	assertEqual(
		controller.dispatchTrigger({ type: "idle_interval", idleMs: 5000 }, { nowMs: nowMs + 100 }),
		false,
		"idle_interval blocked during after phase",
	);
	assertEqual(
		controller.dispatchTrigger(
			{ type: "hover_duration", durationMs: 5000 },
			{ nowMs: nowMs + 120 },
		),
		false,
		"hover_duration blocked during after phase",
	);
	assertEqual(
		controller.checkScheduleTick(new Date(2026, 11, 25, 12, 0, 10)),
		false,
		"schedule_time blocked during after phase",
	);
	assertEqual(
		controller.triggerHolidayIfReady(new Date(2026, 11, 25, 12, 0, 10), true),
		false,
		"holiday_date blocked during after phase",
	);
	assertEqual(
		controller.dispatchAiChatState("thinking", nowMs + 140),
		false,
		"ai_chat_state blocked during after phase",
	);
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_feed_normal",
		"after step still running",
	);

	// 4. All 5 active triggers MUST preempt phase === "after" seamlessly (stopping voice, zero double afterEffects).
	// 4a. item_drop
	const stopsBeforeDrop = voiceStops;
	assertEqual(
		controller.dispatchItemDrop(toyItem, "body", nowMs + 200),
		true,
		"item_drop preempts after phase",
	);
	assert(voiceStops > stopsBeforeDrop, "preempting after stops old voice cue");
	assertEqual(clearedReasons[clearedReasons.length - 1], "preempted", "emits cleared:preempted");
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_toy_drop",
		"switched to toy_drop",
	);
	assertEqual(
		controller.getSnapshot().stateValues.feed_count,
		1,
		"feed_count NOT double-incremented on preempt",
	);
	nowMs += 1300;
	controller.tick(nowMs);

	// 4b. item_tease (also bumps feed_count to 2 -> next food drop triggers zero-steps feedOverfedRule!)
	enterAfterPhase(2);
	assertEqual(
		controller.dispatchItemTease(foodItem, "mouth", nowMs + 100),
		true,
		"item_tease preempts after phase",
	);
	assertEqual(controller.getSnapshot().activeExecution?.ruleId, "rule_tease", "switched to tease");
	assertEqual(controller.getSnapshot().stateValues.feed_count, 2, "feed_count stays 2");
	nowMs += 1200;
	controller.tick(nowMs);
	assertEqual(
		controller.getSnapshot().activeExecution,
		null,
		"rule_tease finished -> 1500ms guard now active",
	);

	// 5. Zero-steps rule (feedOverfedRule) triggered inside previous rule's 1500ms guard window:
	// enters after phase immediately with feed_count=3, is_full_fat=true, and MUST be immediately preemptible
	// by poke (zero delay), manual_play, and cursor_orbit WITHOUT stale guard blocking!
	nowMs += 300; // < POST_PERFORMANCE_GUARD_MS (1500ms) since rule_tease finished!
	assertEqual(
		controller.dispatchItemDrop(foodItem, "mouth", nowMs),
		true,
		"food #3 triggers zero-steps overfed rule",
	);
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_feed_overfed",
		"overfed rule running",
	);
	assertEqual(
		controller.getSnapshot().activeExecution?.phase,
		"after",
		"zero-steps rule starts in after phase",
	);
	assertEqual(
		controller.getSnapshot().stateValues.feed_count,
		3,
		"feed_count reached 3 immediately",
	);
	assertEqual(
		controller.getSnapshot().stateValues.is_full_fat,
		true,
		"is_full_fat set true immediately",
	);

	// 5a. Single poke during after phase (still within old 1500ms window!) preempts immediately with zero delay.
	nowMs += 100;
	assertEqual(
		controller.dispatchPoke(nowMs),
		true,
		"single poke during after phase preempts immediately",
	);
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_poke_1",
		"single poke preempted 10s overfed afterStep",
	);
	assertEqual(
		controller.getSnapshot().stateValues.feed_count,
		3,
		"feed_count stays 3 (no duplicate inc)",
	);
	nowMs += 1100;
	controller.tick(nowMs);

	// Reset is_full_fat to test manual_play, cursor_orbit, and externalLock during after phase.
	controller.getStateStore().setValue("is_full_fat", false, nowMs);
	nowMs += 100;
	assertEqual(
		controller.dispatchItemDrop(foodItem, "mouth", nowMs),
		true,
		"re-enter overfed after phase for manual_play",
	);
	assertEqual(
		controller.dispatchRuleById("rule_manual_dance", { nowMs: nowMs + 100 }),
		true,
		"manual_play preempts after phase",
	);
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_manual_dance",
		"switched to manual_dance",
	);
	assertEqual(
		controller.getSnapshot().activeTriggerType,
		null,
		"dispatchRuleById keeps activeTriggerType=null",
	);
	nowMs += 1200;
	controller.tick(nowMs);

	// 5b. cursor_orbit preempts after phase.
	controller.getStateStore().setValue("is_full_fat", false, nowMs);
	nowMs += 100;
	assertEqual(
		controller.dispatchItemDrop(foodItem, "mouth", nowMs),
		true,
		"re-enter overfed after phase for cursor_orbit",
	);
	let orbitTriggered = false;
	for (let step = 0; step <= 48; step++) {
		const angle = (step / 20) * Math.PI * 2;
		const res = controller.feedPointerSample({
			x: 100 + Math.cos(angle) * 60,
			y: 100 + Math.sin(angle) * 60,
			anchorX: 100,
			anchorY: 100,
			nowMs: nowMs + 100 + step * 35,
		});
		if (res.ruleTriggered) {
			orbitTriggered = true;
			break;
		}
	}
	assertEqual(orbitTriggered, true, "cursor_orbit preempts after phase seamlessly");
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_orbit_2",
		"switched to orbit rule",
	);
	nowMs += 3000;
	controller.tick(nowMs);

	// 5c. externalLocked = true STILL blocks all 5 active triggers during after phase.
	controller.getStateStore().setValue("is_full_fat", false, nowMs);
	assertEqual(
		controller.dispatchItemDrop(foodItem, "mouth", nowMs),
		true,
		"re-enter overfed after phase for externalLock",
	);
	controller.setExternalLock(true);
	assertEqual(
		controller.dispatchItemDrop(toyItem, "body", nowMs + 100),
		false,
		"externalLock blocks item_drop in after phase",
	);
	assertEqual(
		controller.dispatchItemTease(foodItem, "mouth", nowMs + 110),
		false,
		"externalLock blocks item_tease in after phase",
	);
	assertEqual(
		controller.dispatchRuleById("rule_manual_dance", { nowMs: nowMs + 120 }),
		false,
		"externalLock blocks manual_play in after phase",
	);
	assertEqual(
		controller.dispatchPoke(nowMs + 140),
		false,
		"externalLock blocks poke in after phase",
	);
	assertEqual(
		controller.feedPointerSample({
			x: 160,
			y: 100,
			anchorX: 100,
			anchorY: 100,
			nowMs: nowMs + 160,
		}).ruleTriggered,
		false,
		"externalLock blocks cursor_orbit in after phase",
	);
	controller.setExternalLock(false);

	// 5d. Active trigger during after phase with NO matching rule must NOT cancel or disturb running afterSteps.
	const unmatchedItem = makeItem({
		id: "unmatched_rock",
		name: "石头",
		category: "custom",
		equippable: undefined,
	});
	assertEqual(
		controller.dispatchItemDrop(unmatchedItem, "body", nowMs + 200),
		false,
		"unmatched active trigger returns false during after phase",
	);
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_feed_overfed",
		"unmatched active trigger preserves running afterSteps",
	);

	// 5e. Clicking right after natural `after` expiry (inside 1500ms passive-gesture guard) MUST trigger poke immediately,
	//     while passive cursor_orbit remains blocked by the 1500ms guard.
	const tailExpiryAt = nowMs + 10000;
	controller.tick(tailExpiryAt);
	assertEqual(controller.getSnapshot().activeExecution, null, "after step expired naturally");
	assertEqual(
		controller.isPostPerformanceGuardActive(tailExpiryAt + 50),
		true,
		"post-performance passive guard armed on natural after expiry",
	);
	assertEqual(
		controller.feedPointerSample({
			x: 160,
			y: 100,
			anchorX: 100,
			anchorY: 100,
			nowMs: tailExpiryAt + 50,
		}).ruleTriggered,
		false,
		"cursor_orbit remains blocked during 1500ms passive guard",
	);
	assertEqual(
		controller.canAcceptActivePoke(),
		true,
		"canAcceptActivePoke=true immediately after natural expiry despite passive guard",
	);
	assertEqual(
		controller.dispatchPoke(tailExpiryAt + 50),
		true,
		"active poke fires immediately inside 1500ms passive guard",
	);
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_poke_1",
		"poke triggers rule_poke_1 immediately",
	);
	nowMs = tailExpiryAt + 50 + 1100;
	controller.tick(nowMs);

	// 5f. Multi-step afterSteps: transition from after step 0 -> after step 1 and preempt on step 1 with zero duplicate afterEffects.
	const multiAfterRule = makeRule({
		id: "rule_multi_after",
		name: "两步收尾",
		cooldownMs: 0,
		triggers: [{ type: "manual_play" }],
		steps: [],
		afterEffects: [{ type: "inc_var", varKey: "tease_count", delta: 1 }],
		afterSteps: [
			{ kind: "perform", durationMs: 600, bubbleText: "收尾1" },
			{ kind: "perform", durationMs: 2000, bubbleText: "收尾2" },
		],
	});
	controller.setRuleBundle({
		stateVars,
		rules: [multiAfterRule, toyDropRule, pokeSingleRule, pokeRapidRule, orbitRule],
		versionTag: "multi-after-v2",
	});
	nowMs += POST_PERFORMANCE_GUARD_MS + 100;
	assertEqual(
		controller.dispatchRuleById("rule_multi_after", { nowMs }),
		true,
		"start multi-step after rule",
	);
	assertEqual(controller.getSnapshot().stateValues.tease_count, 1, "tease_count=1 on after step 0");
	nowMs += 600;
	controller.tick(nowMs);
	assertEqual(
		controller.getSnapshot().activeExecution?.phaseStepIndex,
		1,
		"advanced to after step 1",
	);
	assertEqual(
		controller.getSnapshot().stateValues.tease_count,
		1,
		"tease_count still 1 on after step 1",
	);
	assertEqual(
		controller.dispatchItemDrop(toyItem, "body", nowMs + 100),
		true,
		"preempt after step 1",
	);
	assertEqual(
		controller.getSnapshot().stateValues.tease_count,
		1,
		"no duplicate afterEffects on step 1 preempt",
	);
	nowMs += 1200;
	controller.tick(nowMs);

	// 5g. Interactive gameplay isolates clicks: while activeInteractive is running, canAcceptActivePoke & dispatchPoke
	//     return false so taps route strictly to feedInteractiveTap without leaking into outer poke rules.
	const interactiveTapRule = makeRule({
		id: "rule_interactive_tap_iso",
		name: "互动拍打隔离测试",
		cooldownMs: 0,
		triggers: [{ type: "manual_play" }],
		steps: [
			{
				kind: "interactive",
				performanceId: "anim-pose-1",
				interactive: {
					mode: "tap_accelerate",
					exitConditions: [{ metric: "tap_count", op: "gte", value: 2 }],
				},
			},
		],
	});
	controller.setRuleBundle({
		stateVars,
		rules: [interactiveTapRule, pokeSingleRule, pokeRapidRule],
		versionTag: "interactive-poke-iso-v3",
	});
	assertEqual(
		controller.dispatchRuleById("rule_interactive_tap_iso", { nowMs }),
		true,
		"start interactive tap rule",
	);
	assertEqual(
		controller.canAcceptActivePoke(),
		false,
		"canAcceptActivePoke=false during interactive gameplay",
	);
	assertEqual(
		controller.dispatchPoke(nowMs + 50),
		false,
		"dispatchPoke blocked during interactive gameplay",
	);
	assertEqual(
		controller.feedInteractiveTap(nowMs + 80).accepted,
		true,
		"feedInteractiveTap accepts tap during interactive gameplay",
	);
	controller.dispose();
}

function testMultiRuleOrbitZeroCooldown(): void {
	const tracker = new MultiRuleCursorOrbitTracker();
	const zeroCdRule = makeRule({
		id: "orbit-zero-cd",
		name: "零冷却绕圈",
		cooldownMs: 0,
		triggers: [{ type: "cursor_orbit", minTurns: 2, windowMs: 4000 }],
		steps: [{ kind: "perform", durationMs: 1000, bubbleText: "再转！" }],
	});
	tracker.syncRules([zeroCdRule]);

	const runFullOrbit = (startMs: number): number => {
		for (let step = 0; step <= 48; step++) {
			const t = startMs + step * 35;
			const angle = (step / 20) * Math.PI * 2;
			const sample = tracker.recordPoint(
				100 + Math.cos(angle) * 60,
				100 + Math.sin(angle) * 60,
				100,
				100,
				t,
			);
			if (sample.triggered) {
				return t;
			}
		}
		return -1;
	};

	const firstHitAt = runFullOrbit(1000);
	assert(firstHitAt > 1000, "first orbit hit succeeds");
	// Immediately start a second orbit 200ms later (well below default 8000ms cooldown): MUST trigger because cooldownMs === 0!
	const secondHitAt = runFullOrbit(firstHitAt + 200);
	assert(
		secondHitAt > firstHitAt && secondHitAt - firstHitAt < 4000,
		`explicit cooldownMs=0 must not fall back to default 8000ms cooldown (first=${firstHitAt}, second=${secondHitAt})`,
	);

	// End-to-end PetRuleRuntimeController zero-cooldown orbit rule triggers twice within < 6s (below default 8s).
	const rtNow = 10_000;
	const rt = new PetRuleRuntimeController({ clock: () => rtNow, rng: () => 0 });
	rt.setRuleBundle({
		rules: [
			makeRule({
				id: "rt-orbit-zero",
				name: "运行态零冷却绕圈",
				cooldownMs: 0,
				triggers: [{ type: "cursor_orbit", minTurns: 2, windowMs: 4000 }],
				steps: [],
				afterSteps: [{ kind: "perform", durationMs: 1000, bubbleText: "继续转！" }],
			}),
		],
		versionTag: "orbit-zero-e2e",
	});
	const driveRuntimeOrbit = (startMs: number): number => {
		for (let step = 0; step <= 48; step++) {
			const t = startMs + step * 35;
			const angle = (step / 20) * Math.PI * 2;
			const res = rt.feedPointerSample({
				x: 100 + Math.cos(angle) * 60,
				y: 100 + Math.sin(angle) * 60,
				anchorX: 100,
				anchorY: 100,
				nowMs: t,
			});
			if (res.ruleTriggered) {
				return t;
			}
		}
		return -1;
	};
	const rtHit1 = driveRuntimeOrbit(rtNow);
	assert(rtHit1 > rtNow, "runtime first zero-cd orbit hit");
	// Immediately orbit again during afterSteps -> triggers 2nd time well under default 8000ms!
	const rtHit2 = driveRuntimeOrbit(rtHit1 + 100);
	assert(
		rtHit2 > rtHit1 && rtHit2 - rtHit1 < 4000,
		`runtime zero-cd orbit triggers twice without 8000ms fallback (hit1=${rtHit1}, hit2=${rtHit2})`,
	);
	rt.dispose();
}

function testFoodChewMouthConflictAndRuleBundleDraftSync(): void {
	// 1. Food chew mouth animation conflict truth table.
	const base = {
		itemCategory: "food",
		zone: "mouth" as const,
		ruleTriggered: true,
		hasPoseAnimation: false,
		stepHasVoiceAudio: false,
		voiceCuesEnabled: true,
		globalMuted: false,
		stageMediaMuted: false,
		stageMediaPhase: "idle",
	};
	assertEqual(
		shouldPlayFoodChewMouthAnimation(base),
		true,
		"silent food drop plays chew animation",
	);
	assertEqual(
		shouldPlayFoodChewMouthAnimation({ ...base, ruleTriggered: false }),
		false,
		"rejected drop never plays fake chew",
	);
	assertEqual(
		shouldPlayFoodChewMouthAnimation({ ...base, hasPoseAnimation: true }),
		false,
		"poseAnimation step suppresses manual mouth chew",
	);
	assertEqual(
		shouldPlayFoodChewMouthAnimation({ ...base, stepHasVoiceAudio: true }),
		false,
		"active rule voice cue lip-sync suppresses manual mouth chew",
	);
	assertEqual(
		shouldPlayFoodChewMouthAnimation({ ...base, stepHasVoiceAudio: true, globalMuted: true }),
		true,
		"muted voice cue falls back to visual chew",
	);
	assertEqual(
		shouldPlayFoodChewMouthAnimation({ ...base, stageMediaPhase: "speaking" }),
		false,
		"AI speaking unmuted MUST suppress manual chew so AI lip-sync is never hijacked",
	);
	assertEqual(
		shouldPlayFoodChewMouthAnimation({ ...base, stageMediaPhase: "speaking", globalMuted: true }),
		true,
		"AI speaking while muted allows visual chew",
	);

	// 2. Two-way rule bundle draft sync: external stateVars save must not clobber unsaved rule drafts.
	const afterExternalVars = reconcileRuleBundleDraftSync({
		prevSavedStateVars: "vars_v1",
		prevSavedRules: "rules_v1",
		nextSavedStateVars: "vars_v2",
		nextSavedRules: "rules_v1",
		draftStateVars: "vars_v1",
		draftRules: "rules_edited_draft",
	});
	assertEqual(afterExternalVars.syncRules, false, "preserves unsaved rule drafts");
	assertEqual(
		afterExternalVars.syncStateVars,
		true,
		"syncs externally updated stateVars even while rules have unsaved drafts",
	);

	// If user later undoes rule edits back to rules_v1 and an external rule update rules_v2 arrives:
	const afterUndoRules = reconcileRuleBundleDraftSync({
		prevSavedStateVars: "vars_v2",
		prevSavedRules: "rules_v1",
		nextSavedStateVars: "vars_v2",
		nextSavedRules: "rules_v2",
		draftStateVars: "vars_v2",
		draftRules: "rules_v1",
	});
	assertEqual(
		afterUndoRules.syncRules,
		true,
		"clean rules baseline survives earlier external stateVars merge and accepts new rules_v2",
	);
}

function testMoveStepValidationLifecycleAndIdlePoolAntiRepeat(): void {
	// 1. Move step config normalization and validation (1:1 contract with Go backend).
	const normDefault = normalizeMoveStepConfig(null);
	assertEqual(normDefault.mode, "horizontal", "default move mode is horizontal");
	assertEqual(normDefault.direction, "random", "default move direction is random");
	assertEqual(normDefault.motionStyle, "glide", "default move motionStyle is glide");
	assertEqual(normDefault.speedPx, DEFAULT_MOVE_SPEED_PX, "default speedPx is 115");
	assertEqual(normDefault.durationMs, DEFAULT_MOVE_DURATION_MS, "default durationMs is 3600");
	assertEqual(normDefault.minDistancePx, null, "default minDistancePx is null");
	assertEqual(normDefault.maxDistancePx, null, "default maxDistancePx is null");

	const normPlane = normalizeMoveStepConfig({
		mode: "plane_2d",
		direction: "left",
		motionStyle: "hop",
		speedPx: 999,
		durationMs: 500,
		minDistancePx: 500,
		maxDistancePx: 200,
	});
	assertEqual(normPlane.mode, "plane_2d", "plane_2d preserved");
	assertEqual(normPlane.direction, "random", "plane_2d normalizes direction to random");
	assertEqual(normPlane.motionStyle, "hop", "plane_2d preserves hop motionStyle");
	assertEqual(normPlane.speedPx, 420, "speedPx clamped to 420");
	assertEqual(normPlane.durationMs, 1000, "durationMs clamped to 1000");
	assertEqual(normPlane.minDistancePx, 500, "minDistancePx preserved");
	assertEqual(normPlane.maxDistancePx, 500, "maxDistancePx raised to minDistancePx");

	assertEqual(
		validateMoveStepConfig(
			{ mode: "horizontal", direction: "left", speedPx: 120, durationMs: 0 },
			"s",
		),
		null,
		"horizontal with durationMs=0 is valid",
	);
	assertEqual(
		validateMoveStepConfig({ mode: "horizontal", motionStyle: "glide" }, "s"),
		null,
		"horizontal with motionStyle=glide is valid",
	);
	assertEqual(
		validateMoveStepConfig({ mode: "horizontal", motionStyle: "hop" }, "s"),
		null,
		"horizontal with motionStyle=hop is valid",
	);
	assertEqual(
		validateMoveStepConfig({ mode: "horizontal", motionStyle: "" }, "s"),
		null,
		"horizontal with empty motionStyle is valid",
	);
	assertEqual(
		validateMoveStepConfig(
			{ mode: "plane_2d", direction: "random", minDistancePx: 80, maxDistancePx: 400 },
			"s",
		),
		null,
		"plane_2d with random direction and valid distance bounds is valid",
	);
	assert(
		validateMoveStepConfig({ mode: "plane_2d", direction: "left" }, "s") !== null,
		"plane_2d rejects left direction",
	);
	assert(
		validateMoveStepConfig({ mode: "vertical" }, "s") !== null,
		"rejects unsupported move mode",
	);
	assert(
		validateMoveStepConfig({ mode: "horizontal", speedPx: 39 }, "s") !== null,
		"rejects speedPx below 40",
	);
	assert(
		validateMoveStepConfig({ mode: "horizontal", speedPx: 421 }, "s") !== null,
		"rejects speedPx above 420",
	);
	assert(
		validateMoveStepConfig({ mode: "horizontal", durationMs: 999 }, "s") !== null,
		"rejects non-zero durationMs below 1000",
	);
	assert(
		validateMoveStepConfig({ mode: "horizontal", durationMs: 30001 }, "s") !== null,
		"rejects durationMs above 30000",
	);
	assert(
		validateMoveStepConfig({ mode: "horizontal", minDistancePx: 500, maxDistancePx: 300 }, "s") !==
			null,
		"rejects minDistancePx > maxDistancePx",
	);
	assert(
		validateMoveStepConfig({ mode: "horizontal", motionStyle: "fly" }, "s") !== null,
		"rejects unsupported motionStyle",
	);
	assert(
		validateMoveStepConfig({ mode: "horizontal", motionStyle: 123 }, "s") !== null,
		"rejects non-string motionStyle",
	);

	// 2. Bundle save validation allows move in both active steps and afterSteps, rejects malformed shapes.
	const validMoveBundleErr = validatePetRuleBundleForSave({
		stateVars: [],
		rules: [
			makeRule({
				id: "idle_stroll",
				triggers: [{ type: "idle_interval", intervalMs: 25000 }],
				steps: [
					{
						kind: "move",
						move: { mode: "horizontal", direction: "right", speedPx: 130, durationMs: 4000 },
						performanceId: "perf_happy",
						bubbleText: "溜达一下~",
					},
				],
				afterSteps: [
					{
						kind: "move",
						move: { mode: "plane_2d", speedPx: 95, minDistancePx: 100, maxDistancePx: 350 },
					},
				],
			}),
		],
	});
	assertEqual(validMoveBundleErr, null, "move steps valid in both active steps and afterSteps");

	assert(
		validatePetRuleBundleForSave({
			stateVars: [],
			rules: [
				makeRule({
					id: "bad_move_dur",
					steps: [{ kind: "move", durationMs: 2000, move: { mode: "horizontal" } }],
				}),
			],
		}) !== null,
		"rejects non-zero outer durationMs on move step",
	);
	assert(
		validatePetRuleBundleForSave({
			stateVars: [],
			rules: [
				makeRule({
					id: "bad_move_qa",
					steps: [
						{
							kind: "move",
							move: { mode: "horizontal" },
							quickAction: { type: "dismiss", label: "关闭" },
						},
					],
				}),
			],
		}) !== null,
		"rejects quickAction on move step",
	);
	assert(
		validatePetRuleBundleForSave({
			stateVars: [],
			rules: [
				makeRule({
					id: "bad_perform_move",
					steps: [{ kind: "perform", durationMs: 1200, move: { mode: "horizontal" } }],
				}),
			],
		}) !== null,
		"rejects move payload on perform step",
	);

	// Timeline uses normalized move duration (default 3600ms) for previews.
	const previewExec = startRuleExecution(
		makeRule({
			id: "preview_move",
			steps: [{ kind: "move", move: { mode: "horizontal" } }],
		}),
		1000,
	);
	assertEqual(
		previewExec.stepEndsAtMs - previewExec.stepStartedAtMs,
		DEFAULT_MOVE_DURATION_MS,
		"startRuleExecution uses normalized move durationMs",
	);

	// 3. computeIdlePoolWeightShares groups enabled idle_interval rules by exact intervalMs.
	const shares = computeIdlePoolWeightShares([
		makeRule({
			id: "idle_a",
			enabled: true,
			weight: 30,
			triggers: [{ type: "idle_interval", intervalMs: 30000 }],
		}),
		makeRule({
			id: "idle_b",
			enabled: true,
			weight: 70,
			triggers: [
				{ type: "idle_interval", intervalMs: 30000 },
				{ type: "idle_interval", intervalMs: 60000 },
			],
		}),
		makeRule({
			id: "idle_disabled",
			enabled: false,
			weight: 100,
			triggers: [{ type: "idle_interval", intervalMs: 30000 }],
		}),
		makeRule({
			id: "idle_other",
			enabled: true,
			weight: 50,
			triggers: [{ type: "idle_interval", intervalMs: 45000 }],
		}),
		makeRule({
			id: "poke_only",
			enabled: true,
			weight: 50,
			triggers: [{ type: "poke" }],
		}),
	]);
	assertEqual(shares.size, 3, "only enabled idle_interval rules included");
	assertEqual(shares.get("idle_a")?.poolSize, 2, "30s pool size is 2");
	assertEqual(shares.get("idle_a")?.totalWeight, 100, "30s pool totalWeight is 100");
	assertEqual(shares.get("idle_a")?.sharePct, 30, "idle_a sharePct is 30");
	assertEqual(shares.get("idle_b")?.sharePct, 70, "idle_b sharePct is 70");
	assertEqual(shares.get("idle_other")?.poolSize, 1, "45s pool size is 1");
	assertEqual(shares.get("idle_other")?.sharePct, 100, "singleton pool sharePct is 100");

	// 4. pickWeightedRule & PetRuleRuntimeController anti-repeat across multi-rule idle_interval pool.
	const idlePoolA = makeRule({
		id: "idle_pool_a",
		weight: 90,
		cooldownMs: 0,
		triggers: [{ type: "idle_interval", intervalMs: 20000 }],
		steps: [{ kind: "perform", durationMs: 1000 }],
	});
	const idlePoolB = makeRule({
		id: "idle_pool_b",
		weight: 10,
		cooldownMs: 0,
		triggers: [{ type: "idle_interval", intervalMs: 20000 }],
		steps: [{ kind: "perform", durationMs: 1000 }],
	});
	assertEqual(
		pickWeightedRule([idlePoolA, idlePoolB], () => 0, "idle_pool_a")?.id,
		"idle_pool_b",
		"pickWeightedRule excludes previous rule id when pool has 2+ rules",
	);
	assertEqual(
		pickWeightedRule([idlePoolA], () => 0, "idle_pool_a")?.id,
		"idle_pool_a",
		"pickWeightedRule still returns sole candidate even if excluded",
	);

	let now = 10_000;
	const poolRt = new PetRuleRuntimeController({
		clock: () => now,
		rng: () => 0,
	});
	poolRt.setRuleBundle({ stateVars: [], rules: [idlePoolA, idlePoolB], versionTag: "v1" });
	const pickedSeq: string[] = [];
	for (let i = 0; i < 4; i++) {
		assertEqual(
			poolRt.dispatchTrigger({ type: "idle_interval", idleMs: 25000 }, { nowMs: now }),
			true,
			`idle dispatch #${i + 1} succeeds`,
		);
		pickedSeq.push(poolRt.getSnapshot().activeExecution?.ruleId ?? "");
		now += 1100;
		poolRt.tick(now);
		now += 2000;
	}
	assertEqual(
		pickedSeq.join(","),
		"idle_pool_a,idle_pool_b,idle_pool_a,idle_pool_b",
		"multi-rule idle pool never repeats back-to-back even with constant rng=0",
	);

	// Single-rule idle pool still triggers repeatedly.
	poolRt.setRuleBundle({ stateVars: [], rules: [idlePoolA], versionTag: "v2" });
	assertEqual(
		poolRt.dispatchTrigger({ type: "idle_interval", idleMs: 25000 }, { nowMs: now }),
		true,
		"single-rule idle pool fires first time",
	);
	now += 1100;
	poolRt.tick(now);
	now += 2000;
	assertEqual(
		poolRt.dispatchTrigger({ type: "idle_interval", idleMs: 25000 }, { nowMs: now }),
		true,
		"single-rule idle pool fires again cleanly",
	);
	poolRt.dispose();

	// 5. PetRuleRuntimeController move step lifecycle: activeMove, complete/cancel, safety timeout, preemption.
	let moveNow = 50_000;
	const moveRt = new PetRuleRuntimeController({
		clock: () => moveNow,
		rng: () => 0.25,
	});
	const activeMoveRule = makeRule({
		id: "rule_move_active",
		cooldownMs: 0,
		triggers: [{ type: "idle_interval", intervalMs: 10000 }],
		steps: [
			{
				kind: "move",
				move: {
					mode: "horizontal",
					direction: "left",
					speedPx: 140,
					durationMs: 3000,
					minDistancePx: 100,
					maxDistancePx: 300,
				},
			},
		],
		afterEffects: [{ type: "inc_var", varKey: "steps_done", delta: 1 }],
		afterSteps: [{ kind: "perform", durationMs: 1000, bubbleText: "走完啦" }],
	});
	const afterMoveRule = makeRule({
		id: "rule_move_after",
		cooldownMs: 0,
		triggers: [{ type: "manual_play", panelLabel: "散步" }],
		steps: [],
		afterEffects: [{ type: "inc_var", varKey: "steps_done", delta: 10 }],
		afterSteps: [
			{
				kind: "move",
				move: { mode: "plane_2d", speedPx: 100, durationMs: 4000 },
			},
		],
	});
	const pokeRule = makeRule({
		id: "rule_poke_interrupt",
		cooldownMs: 0,
		triggers: [{ type: "poke" }],
		steps: [{ kind: "perform", durationMs: 800, bubbleText: "别戳!" }],
	});
	moveRt.setRuleBundle({
		stateVars: [{ key: "steps_done", label: "次数", type: "number", defaultValue: 0 }],
		rules: [activeMoveRule, afterMoveRule, pokeRule],
		versionTag: "move_v1",
	});

	// 5a. Completed move step advances into afterSteps and commits afterEffects; activeInteractive stays null.
	assertEqual(
		moveRt.dispatchTrigger({ type: "idle_interval", idleMs: 15000 }, { nowMs: moveNow }),
		true,
		"starts active move rule",
	);
	const snapStart = moveRt.getSnapshot();
	assert(snapStart.activeMove !== null, "activeMove populated");
	assertEqual(snapStart.activeInteractive, null, "activeInteractive stays null during move step");
	assertEqual(snapStart.activeMove.mode, "horizontal", "activeMove mode matches");
	assertEqual(snapStart.activeMove.direction, "left", "activeMove direction matches");
	assertEqual(snapStart.activeMove.speedPx, 140, "activeMove speedPx matches");
	assertEqual(snapStart.activeMove.durationMs, 3000, "activeMove durationMs matches");
	assertEqual(
		moveRt.completeActiveMoveStep("wrong#id", "completed", moveNow + 500),
		false,
		"mismatched moveId is rejected",
	);
	const firstMoveId = snapStart.activeMove.moveId;
	assertEqual(
		moveRt.completeActiveMoveStep(firstMoveId, "completed", moveNow + 2500),
		true,
		"matching moveId completes move step",
	);
	assertEqual(moveRt.getSnapshot().activeMove, null, "activeMove cleared after completion");
	assertEqual(moveRt.getSnapshot().activeExecution?.phase, "after", "advanced to afterSteps");
	assertEqual(
		moveRt.getSnapshot().stateValues.steps_done,
		1,
		"afterEffects committed on completion",
	);
	moveNow += 4000;
	moveRt.tick(moveNow);
	assertEqual(moveRt.getSnapshot().activeExecution, null, "rule finished after afterSteps");

	// 5b. Cancelled move step in active phase aborts with ZERO free afterEffects.
	moveNow += 2000;
	assertEqual(
		moveRt.dispatchTrigger({ type: "idle_interval", idleMs: 15000 }, { nowMs: moveNow }),
		true,
		"starts second active move rule",
	);
	const secondMoveId = moveRt.getSnapshot().activeMove?.moveId ?? "";
	assert(secondMoveId !== firstMoveId, "moveId is strictly monotonic");
	assertEqual(
		moveRt.completeActiveMoveStep(secondMoveId, "cancelled", moveNow + 600),
		true,
		"cancelled moveId aborts active move",
	);
	assertEqual(moveRt.getSnapshot().activeMove, null, "activeMove cleared on cancel");
	assertEqual(moveRt.getSnapshot().activeExecution, null, "active execution cleared on cancel");
	assertEqual(
		moveRt.getSnapshot().stateValues.steps_done,
		1,
		"cancelled active move commits ZERO free afterEffects",
	);

	// 5c. Safety timeout (durationMs + 1500ms) unlocks even if desktop shell never reports back.
	moveNow += 3000;
	assertEqual(
		moveRt.dispatchTrigger({ type: "idle_interval", idleMs: 15000 }, { nowMs: moveNow }),
		true,
		"starts third active move rule for timeout test",
	);
	moveRt.tick(moveNow + 3000 + MOVE_STEP_SAFETY_GRACE_MS - 1);
	assert(moveRt.getSnapshot().activeMove !== null, "move stays active 1ms before safety deadline");
	moveRt.tick(moveNow + 3000 + MOVE_STEP_SAFETY_GRACE_MS);
	assertEqual(moveRt.getSnapshot().activeMove, null, "safety deadline unlocks activeMove");
	assertEqual(
		moveRt.getSnapshot().activeExecution?.phase,
		"after",
		"safety deadline advances into afterSteps cleanly",
	);
	moveNow += 3000 + MOVE_STEP_SAFETY_GRACE_MS + 1200;
	moveRt.tick(moveNow);
	assertEqual(moveRt.getSnapshot().activeExecution, null, "third rule finishes cleanly");

	// 5d. Active poke immediately preempts after-phase move step!
	moveNow += 3000;
	assertEqual(
		moveRt.dispatchRuleById("rule_move_after", { nowMs: moveNow }),
		true,
		"starts after-phase move rule",
	);
	assert(moveRt.getSnapshot().activeMove !== null, "after-phase move populates activeMove");
	assertEqual(moveRt.getSnapshot().activeExecution?.phase, "after", "running in after phase");
	assertEqual(
		moveRt.getSnapshot().stateValues.steps_done,
		12,
		"afterEffects committed atomically upon entering after phase",
	);
	assertEqual(
		moveRt.dispatchPoke(moveNow + 300),
		true,
		"active poke immediately preempts after-phase move step",
	);
	assertEqual(moveRt.getSnapshot().activeMove, null, "preemption clears activeMove immediately");
	assertEqual(
		moveRt.getSnapshot().activeExecution?.ruleId,
		"rule_poke_interrupt",
		"poke rule takes over stage immediately",
	);
	moveRt.dispose();
}

function testDesktopStateTriggersAndUntilStateExitLifecycle(): void {
	// 1. desktop_state trigger matching for all 5 enum values.
	const allDesktopStates = [
		"edge_peek",
		"snapped_bottom",
		"airborne",
		"landed",
		"landed_hard",
	] as const;
	for (const st of allDesktopStates) {
		assertEqual(
			matchesRuleTrigger(
				{ type: "desktop_state", desktopState: st },
				{ type: "desktop_state", desktopState: st },
			),
			true,
			`desktop_state=${st} matches exact state`,
		);
		const other = st === "edge_peek" ? "airborne" : "edge_peek";
		assertEqual(
			matchesRuleTrigger(
				{ type: "desktop_state", desktopState: st },
				{ type: "desktop_state", desktopState: other },
			),
			false,
			`desktop_state=${st} rejects mismatched state ${other}`,
		);
		assertEqual(
			matchesRuleTrigger({ type: "desktop_state", desktopState: st }, { type: "poke" }),
			false,
			`desktop_state=${st} rejects poke event`,
		);
	}

	// 2. Save validation: desktop_state triggers & until_state_exit matrix.
	const mkRule = (
		id: string,
		triggers: PetInteractionRule["triggers"],
		steps: PetInteractionRule["steps"],
	): PetInteractionRule => ({
		id,
		name: id,
		enabled: true,
		cooldownMs: 0,
		weight: 10,
		triggers,
		steps,
	});

	// Valid sustained desktop_state + until_state_exit (durationMs omitted or 0).
	for (const st of ["edge_peek", "snapped_bottom", "airborne"] as const) {
		assertEqual(
			validatePetRuleBundleForSave({
				stateVars: [],
				rules: [
					mkRule(
						`valid_${st}`,
						[{ type: "desktop_state", desktopState: st }],
						[{ kind: "perform", durationMode: "until_state_exit", bubbleText: "ok" }],
					),
				],
			}),
			null,
			`until_state_exit accepted for sustained desktop_state=${st}`,
		);
	}
	// Valid ai_chat_state + until_state_exit with durationMs=0.
	assertEqual(
		validatePetRuleBundleForSave({
			stateVars: [],
			rules: [
				mkRule(
					"valid_ai_hold",
					[{ type: "ai_chat_state", aiState: "thinking" }],
					[{ kind: "perform", durationMode: "until_state_exit", durationMs: 0 }],
				),
			],
		}),
		null,
		"until_state_exit accepted for ai_chat_state with durationMs=0",
	);
	// Valid instantaneous desktop states with fixed durationMs.
	for (const st of ["landed", "landed_hard"] as const) {
		assertEqual(
			validatePetRuleBundleForSave({
				stateVars: [],
				rules: [
					mkRule(
						`valid_fixed_${st}`,
						[{ type: "desktop_state", desktopState: st }],
						[{ kind: "perform", durationMode: "fixed", durationMs: 1800 }],
					),
				],
			}),
			null,
			`fixed durationMode accepted for instantaneous desktop_state=${st}`,
		);
	}
	// Rejected: invalid or missing desktopState on desktop_state trigger.
	assert(
		validatePetRuleBundleForSave({
			stateVars: [],
			rules: [
				mkRule(
					"bad_desktop_state",
					[{ type: "desktop_state", desktopState: "flying" as "airborne" }],
					[{ kind: "perform", durationMs: 1000 }],
				),
			],
		}) !== null,
		"invalid desktopState enum rejected",
	);
	assert(
		validatePetRuleBundleForSave({
			stateVars: [],
			rules: [mkRule("missing_desktop_state", [{ type: "desktop_state" }], [{ durationMs: 1000 }])],
		}) !== null,
		"missing desktopState on desktop_state trigger rejected",
	);
	// Rejected: desktopState set on non-desktop_state trigger.
	assert(
		validatePetRuleBundleForSave({
			stateVars: [],
			rules: [
				mkRule(
					"poke_with_desktop_state",
					[{ type: "poke", desktopState: "edge_peek" }],
					[{ durationMs: 1000 }],
				),
			],
		}) !== null,
		"desktopState on non-desktop_state trigger rejected",
	);
	// Rejected: until_state_exit on landed / landed_hard.
	for (const st of ["landed", "landed_hard"] as const) {
		assert(
			validatePetRuleBundleForSave({
				stateVars: [],
				rules: [
					mkRule(
						`bad_until_${st}`,
						[{ type: "desktop_state", desktopState: st }],
						[{ kind: "perform", durationMode: "until_state_exit" }],
					),
				],
			}) !== null,
			`until_state_exit rejected on instantaneous desktop_state=${st}`,
		);
	}
	// Rejected: mixed sustained + non-state trigger with until_state_exit.
	assert(
		validatePetRuleBundleForSave({
			stateVars: [],
			rules: [
				mkRule(
					"bad_mixed_triggers",
					[{ type: "desktop_state", desktopState: "edge_peek" }, { type: "manual_play" }],
					[{ kind: "perform", durationMode: "until_state_exit" }],
				),
			],
		}) !== null,
		"until_state_exit rejected when ANY trigger is non-state",
	);
	// Rejected: until_state_exit with non-zero durationMs.
	assert(
		validatePetRuleBundleForSave({
			stateVars: [],
			rules: [
				mkRule(
					"bad_until_nonzero_dur",
					[{ type: "desktop_state", desktopState: "edge_peek" }],
					[{ kind: "perform", durationMode: "until_state_exit", durationMs: 2000 }],
				),
			],
		}) !== null,
		"until_state_exit with non-zero durationMs rejected",
	);
	// Rejected: durationMode on move / interactive step.
	assert(
		validatePetRuleBundleForSave({
			stateVars: [],
			rules: [
				mkRule(
					"bad_move_dur_mode",
					[{ type: "desktop_state", desktopState: "edge_peek" }],
					[
						{
							kind: "move",
							durationMode: "until_state_exit",
							move: { mode: "horizontal", durationMs: 3000 },
						},
					],
				),
			],
		}) !== null,
		"durationMode on move step rejected",
	);
	assert(
		validatePetRuleBundleForSave({
			stateVars: [],
			rules: [
				mkRule(
					"bad_interactive_dur_mode",
					[{ type: "desktop_state", desktopState: "edge_peek" }],
					[
						{
							kind: "interactive",
							durationMode: "fixed",
							interactive: {
								mode: "timed_performance",
								exitMode: "any",
								exitConditions: [{ metric: "elapsed_sec", op: "gte", value: 3 }],
							},
						},
					],
				),
			],
		}) !== null,
		"durationMode on interactive step rejected",
	);

	// 3. Runtime multi-step chain [fixed 2s peek] -> [fixed 1.5s bubble] -> [until_state_exit peek].
	let nowMs = 1_000_000;
	const rt = new PetRuleRuntimeController({ clock: () => nowMs, rng: () => 0.25 });
	rt.setRuleBundle({
		versionTag: "pkg61-v1",
		stateVars: [
			{ key: "peek_done", label: "偷看完成", type: "number", defaultValue: 0 },
			{ key: "air_done", label: "落地完成", type: "number", defaultValue: 0 },
		],
		rules: [
			{
				id: "rule_peek_chain",
				name: "多步偷看",
				enabled: true,
				cooldownMs: 0,
				weight: 10,
				triggers: [{ type: "desktop_state", desktopState: "edge_peek" }],
				steps: [
					{ kind: "perform", durationMs: 2000, bubbleText: "探头1" },
					{ kind: "perform", durationMs: 1500, bubbleText: "小声嘀咕" },
					{ kind: "perform", durationMode: "until_state_exit", bubbleText: "继续偷看" },
				],
				afterEffects: [{ type: "inc_var", varKey: "peek_done", delta: 1 }],
			},
			{
				id: "rule_idle_blocker",
				name: "发呆",
				enabled: true,
				cooldownMs: 0,
				weight: 10,
				triggers: [{ type: "idle_interval", intervalMs: 5000 }],
				steps: [{ kind: "perform", durationMs: 1500, bubbleText: "好无聊" }],
			},
			{
				id: "rule_airborne_flight",
				name: "抛飞空中",
				enabled: true,
				cooldownMs: 0,
				weight: 10,
				triggers: [{ type: "desktop_state", desktopState: "airborne" }],
				steps: [{ kind: "perform", durationMode: "until_state_exit", bubbleText: "飞起来了" }],
				afterEffects: [{ type: "inc_var", varKey: "air_done", delta: 1 }],
				afterSteps: [{ kind: "perform", durationMs: 1200, bubbleText: "站稳了" }],
			},
			{
				id: "rule_land_hard_ouch",
				name: "摔重了",
				enabled: true,
				cooldownMs: 0,
				weight: 10,
				triggers: [{ type: "desktop_state", desktopState: "landed_hard" }],
				steps: [{ kind: "perform", durationMs: 2000, bubbleText: "好痛呀" }],
			},
		],
	});

	// Start peek chain, advance through step 0 -> step 1 -> step 2 (until_state_exit).
	assertEqual(
		rt.dispatchTrigger({ type: "desktop_state", desktopState: "edge_peek" }, { nowMs }),
		true,
		"edge_peek triggers multi-step peek chain",
	);
	assertEqual(
		rt.getSnapshot().activeStateBinding?.triggerType,
		"desktop_state",
		"activeStateBinding records desktop_state",
	);
	assertEqual(
		rt.getSnapshot().activeStateBinding?.stateValue,
		"edge_peek",
		"activeStateBinding records edge_peek",
	);
	assertEqual(
		rt.getSnapshot().activeAiTriggerState,
		null,
		"desktop_state keeps activeAiTriggerState=null",
	);

	nowMs += 2000;
	rt.tick(nowMs);
	assertEqual(rt.getSnapshot().activeExecution?.stepIndex, 1, "advances to step 1 (bubble)");
	nowMs += 1500;
	rt.tick(nowMs);
	assertEqual(
		rt.getSnapshot().activeExecution?.stepIndex,
		2,
		"advances to step 2 (until_state_exit)",
	);
	assertEqual(
		rt.getSnapshot().activeExecution?.stepEndsAtMs,
		Number.POSITIVE_INFINITY,
		"until_state_exit step has Infinity stepEndsAtMs",
	);

	// Huge time jump while still peeking -> never expires and still holds global mutex.
	nowMs += 600_000;
	rt.tick(nowMs);
	assertEqual(
		rt.getSnapshot().activeExecution?.ruleId,
		"rule_peek_chain",
		"until_state_exit survives 10 minutes of tick() without expiring",
	);
	assertEqual(
		rt.dispatchTrigger({ type: "idle_interval", idleMs: 60_000 }, { nowMs }),
		false,
		"global mutex blocks idle_interval while peeking",
	);
	assertEqual(
		rt.dismissStateBoundRule("desktop_state", "edge_peek", nowMs),
		false,
		"same desktop_state keeps rule active",
	);
	assertEqual(
		rt.dismissStateBoundRule("ai_chat_state", null, nowMs),
		false,
		"ai_chat_state dismiss does NOT affect desktop_state rule",
	);

	// Exit edge_peek -> completes step 2, commits afterEffects, clears execution.
	assertEqual(
		rt.dismissStateBoundRule("desktop_state", null, nowMs),
		true,
		"exiting edge_peek finishes until_state_exit rule",
	);
	assertEqual(rt.getSnapshot().activeExecution, null, "peek chain finished cleanly");
	assertEqual(
		rt.getSnapshot().stateValues.peek_done,
		1,
		"afterEffects committed on completed exit",
	);

	// Early exit during fixed step 0 -> clears immediately WITHOUT committing afterEffects!
	// Also proves desktop_state is NOT blocked by 1500ms POST_PERFORMANCE_GUARD_MS.
	nowMs += 50;
	assertEqual(
		rt.dispatchTrigger({ type: "desktop_state", desktopState: "edge_peek" }, { nowMs }),
		true,
		"desktop_state ignores 1500ms passive post-performance guard",
	);
	assertEqual(rt.getSnapshot().activeExecution?.stepIndex, 0, "started at fixed step 0");
	assertEqual(
		rt.dismissStateBoundRule("desktop_state", null, nowMs + 100),
		true,
		"exiting state during fixed step 0 clears immediately",
	);
	assertEqual(rt.getSnapshot().activeExecution, null, "cleared on early exit");
	assertEqual(
		rt.getSnapshot().stateValues.peek_done,
		1,
		"early exit during fixed step does NOT award unearned afterEffects",
	);

	// 4. Airborne until_state_exit + afterSteps: completed vs cancelled, and landed_hard preemption.
	nowMs += 200;
	assertEqual(
		rt.dispatchTrigger({ type: "desktop_state", desktopState: "airborne" }, { nowMs }),
		true,
		"airborne rule starts",
	);
	nowMs += 3000;
	rt.tick(nowMs);
	assertEqual(
		rt.getSnapshot().activeExecution?.ruleId,
		"rule_airborne_flight",
		"airborne stays active indefinitely while flying",
	);
	// Cancelled (e.g. air_end from grabbing mid-air): skips afterEffects & afterSteps.
	assertEqual(
		rt.dismissStateBoundRule("desktop_state", null, nowMs, "cancelled"),
		true,
		"cancelled airborne exits cleanly",
	);
	assertEqual(
		rt.getSnapshot().activeExecution,
		null,
		"cancelled airborne does not play afterSteps",
	);
	assertEqual(rt.getSnapshot().stateValues.air_done, 0, "cancelled airborne skips afterEffects");

	// Completed (landing): commits afterEffects, enters afterSteps, then landed_hard preempts afterSteps!
	nowMs += 100;
	assertEqual(
		rt.dispatchTrigger({ type: "desktop_state", desktopState: "airborne" }, { nowMs }),
		true,
		"second airborne starts",
	);
	assertEqual(
		rt.dismissStateBoundRule("desktop_state", null, nowMs + 500, "completed"),
		true,
		"completed airborne advances to afterSteps",
	);
	assertEqual(
		rt.getSnapshot().activeStateBinding,
		null,
		"completed airborne clears activeStateBinding before entering afterSteps",
	);
	assertEqual(rt.getSnapshot().stateValues.air_done, 1, "completed airborne commits afterEffects");
	assertEqual(
		rt.getSnapshot().activeExecution?.phase,
		"after",
		"completed airborne enters afterSteps phase",
	);
	assertEqual(
		rt.dispatchTrigger(
			{ type: "desktop_state", desktopState: "landed_hard" },
			{ nowMs: nowMs + 500 },
		),
		true,
		"landed_hard immediately preempts airborne afterSteps",
	);
	assertEqual(
		rt.getSnapshot().activeExecution?.ruleId,
		"rule_land_hard_ouch",
		"landed_hard rule takes over stage cleanly",
	);
	assertEqual(
		rt.getSnapshot().activeStateBinding,
		null,
		"instantaneous landed_hard NEVER binds activeStateBinding",
	);
	assertEqual(
		rt.dismissStateBoundRule("desktop_state", null, nowMs + 600, "completed", "snapped_bottom"),
		false,
		"snapped_bottom exit MUST NOT kill active landed_hard rule",
	);
	assertEqual(
		rt.dismissStateBoundRule("desktop_state", null, nowMs + 600),
		false,
		"unscoped desktop_state dismiss MUST NOT kill instantaneous landed_hard rule",
	);
	assertEqual(
		rt.getSnapshot().activeExecution?.ruleId,
		"rule_land_hard_ouch",
		"landed_hard remains active across desktop edge dismisses",
	);
	rt.dispose();

	// 5. P0-1 validation: until_state_exit rejected on afterSteps & non-final steps.
	const afterStepsUntilErr = validatePetRuleBundleForSave({
		stateVars: [],
		rules: [
			{
				id: "bad_after_until",
				name: "bad_after_until",
				enabled: true,
				cooldownMs: 0,
				weight: 10,
				triggers: [{ type: "desktop_state", desktopState: "edge_peek" }],
				steps: [{ kind: "perform", durationMs: 1000 }],
				afterSteps: [{ kind: "perform", durationMode: "until_state_exit" }],
			},
		],
	});
	assert(
		afterStepsUntilErr?.includes("最后一个步骤"),
		"until_state_exit in afterSteps rejected with position error",
	);
	const nonFinalStepUntilErr = validatePetRuleBundleForSave({
		stateVars: [],
		rules: [
			mkRule(
				"bad_nonfinal_until",
				[{ type: "ai_chat_state", aiState: "thinking" }],
				[
					{ kind: "perform", durationMode: "until_state_exit" },
					{ kind: "perform", durationMs: 1000 },
				],
			),
		],
	});
	assert(
		nonFinalStepUntilErr?.includes("最后一个步骤"),
		"until_state_exit on non-final active step rejected with position error",
	);

	// 6. P1-4: ai_chat_state thinking (until_state_exit + afterSteps) -> speaking preemption,
	//    while ai_chat_state STILL never preempts non-AI afterSteps.
	let aiNow = 2_000_000;
	const aiRt = new PetRuleRuntimeController({
		clock: () => aiNow,
		rng: () => 0.1,
		aiChatEnabled: true,
	});
	aiRt.setRuleBundle({
		versionTag: "pkg61-ai-v1",
		stateVars: [{ key: "think_cnt", label: "思考次数", type: "number", defaultValue: 0 }],
		rules: [
			{
				id: "rule_ai_think_hold",
				name: "AI思考",
				enabled: true,
				cooldownMs: 0,
				weight: 10,
				triggers: [{ type: "ai_chat_state", aiState: "thinking" }],
				steps: [{ kind: "perform", durationMode: "until_state_exit", bubbleText: "思考中" }],
				afterEffects: [{ type: "inc_var", varKey: "think_cnt", delta: 1 }],
				afterSteps: [{ kind: "perform", durationMs: 1200, bubbleText: "想好了" }],
			},
			{
				id: "rule_ai_speak_reply",
				name: "AI回复",
				enabled: true,
				cooldownMs: 0,
				weight: 10,
				triggers: [{ type: "ai_chat_state", aiState: "speaking" }],
				steps: [{ kind: "perform", durationMs: 1800, bubbleText: "回复中" }],
			},
			{
				id: "rule_poke_after",
				name: "戳一戳",
				enabled: true,
				cooldownMs: 0,
				weight: 10,
				triggers: [{ type: "poke" }],
				steps: [],
				afterSteps: [{ kind: "perform", durationMs: 1500, bubbleText: "戳后余韵" }],
			},
		],
	});
	assertEqual(aiRt.dispatchAiChatState("thinking", aiNow), true, "thinking hold rule starts");
	assertEqual(
		aiRt.dismissStateBoundRule("ai_chat_state", "speaking", aiNow + 400, "completed"),
		true,
		"leaving thinking advances to afterSteps",
	);
	assertEqual(aiRt.getSnapshot().stateValues.think_cnt, 1, "thinking afterEffects committed");
	assertEqual(
		aiRt.getSnapshot().activeStateBinding,
		null,
		"activeStateBinding cleared when thinking enters afterSteps",
	);
	assertEqual(
		aiRt.getSnapshot().activeExecution?.phase,
		"after",
		"thinking is in after phase before speaking dispatch",
	);
	assertEqual(
		aiRt.dispatchAiChatState("speaking", aiNow + 400),
		true,
		"speaking immediately preempts thinking afterSteps",
	);
	assertEqual(
		aiRt.getSnapshot().activeExecution?.ruleId,
		"rule_ai_speak_reply",
		"speaking rule runs seamlessly after thinking",
	);
	aiRt.clearActiveRule({ reason: "cleared", nowMs: aiNow + 500 });

	// Non-AI poke rule in after phase MUST NOT be preempted by ai_chat_state.
	aiNow += 3000;
	assertEqual(aiRt.dispatchPoke(aiNow), true, "poke enters afterSteps immediately");
	assertEqual(aiRt.getSnapshot().activeExecution?.phase, "after", "poke in after phase");
	assertEqual(
		aiRt.dispatchAiChatState("speaking", aiNow + 100),
		false,
		"ai_chat_state MUST NOT preempt non-AI rule afterSteps",
	);
	assertEqual(
		aiRt.getSnapshot().activeExecution?.ruleId,
		"rule_poke_after",
		"non-AI poke afterSteps remains intact",
	);
	aiRt.dispose();
}

function testDesktopStateSpecValidateForSaveContract(): void {
	const spec = getPetTriggerSpec("desktop_state");
	assert(spec !== null, "desktop_state spec exists");
	assertEqual(spec, PET_TRIGGER_SPECS.desktop_state, "getPetTriggerSpec matches PET_TRIGGER_SPECS");

	assertEqual(
		spec.validateForSave("测试前缀", { type: "desktop_state", desktopState: "edge_peek" }),
		null,
		"direct spec.validateForSave accepts valid desktopState",
	);
	assertEqual(
		spec.validateForSave("测试前缀", { type: "desktop_state", desktopState: "landed_hard" }),
		null,
		"direct spec.validateForSave accepts landed_hard",
	);
	const missingErr = spec.validateForSave("测试前缀", { type: "desktop_state" });
	assert(
		missingErr?.includes("桌面物理状态"),
		"direct spec.validateForSave rejects missing desktopState",
	);
	const invalidErr = spec.validateForSave("测试前缀", {
		type: "desktop_state",
		desktopState: "floating_unknown" as unknown as "edge_peek",
	});
	assert(
		invalidErr?.includes("桌面物理状态"),
		"direct spec.validateForSave rejects invalid desktopState",
	);

	// Cross-field guard in validatePetRuleBundleForSave still blocks non-desktop_state with desktopState.
	const crossFieldErr = validatePetRuleBundleForSave({
		stateVars: [],
		rules: [
			makeRule({
				id: "bad_cross_desktop",
				triggers: [{ type: "poke", desktopState: "airborne" }],
			}),
		],
	});
	assert(
		crossFieldErr?.includes("不支持配置 desktopState"),
		"non-desktop_state trigger with desktopState remains rejected",
	);
}

async function main(): Promise<void> {
	testAllTenTriggerMatchers();
	testMatchPetRulesCooldownAndWeightedSelection();
	testMultiStepExecutionChain();
	testGracefulAssetResolution();
	testVoiceLineBlankBubbleSuppression();
	testCursorOrbitTracker();
	testPetLocalStateStorePersistenceDecayAndEquip();
	testDailyScheduleMinuteDeduplication();
	await testApiClientRuleContracts();
	testDesktopShellGazeInverseAndOrbitPrecision();
	testConditionedPokeMultiOrbitAndFallbackGuard();
	testUnicodeRuneValidationAndSaveRules();
	testSharedOverlayHelpers();
	testDefaultRulesBundleEndToEnd();
	testPetRuleRuntimeControllerLifecycle();
	testRuntimeInteractiveIntegrationAndPreemption();
	testAfterPhaseActivePreemptionAndFeedingFlow();
	testMultiRuleOrbitZeroCooldown();
	testFoodChewMouthConflictAndRuleBundleDraftSync();
	testMoveStepValidationLifecycleAndIdlePoolAntiRepeat();
	testDesktopStateTriggersAndUntilStateExitLifecycle();
	testDesktopStateSpecValidateForSaveContract();
	console.log("PASS: shared/src/petRules.test.ts (22 test suites passed)");
}

await main();
