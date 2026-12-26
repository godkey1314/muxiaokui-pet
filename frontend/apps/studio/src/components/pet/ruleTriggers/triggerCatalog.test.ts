import type { PetItemCategorySpec, PetItemView, PetRuleTrigger } from "@muxiaokui/shared";
import {
	TRIGGER_OPTIONS,
	buildItemCategoryOptions,
	createDefaultTrigger,
	createEditorTrigger,
	formatRuleTriggersSummary,
	formatTriggerSummary,
	getItemTriggerMatchKey,
	getTriggerGroup,
	ruleHasInteractiveStep,
	ruleMatchesFilter,
} from "./triggerCatalog.ts";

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

const sampleCategories: PetItemCategorySpec[] = [
	{ id: "snack", label: "零食", icon: "🍪" },
	{ id: "badge", label: "徽章", icon: "" },
];

const sampleItems: PetItemView[] = [
	{
		id: "item-cake",
		name: "草莓蛋糕",
		description: "",
		builtin: false,
		category: "food",
		enabled: true,
		draggable: true,
		preferredZone: "mouth",
		inventoryOrder: 10,
		fps: 8,
		frameCount: 1,
		frames: [],
		versionTag: "v1",
	},
];

runSuite("buildItemCategoryOptions supports custom categories and includeAny toggle", () => {
	const withAny = buildItemCategoryOptions(sampleCategories, true);
	assertJsonEqual(
		withAny,
		[
			{ value: "", label: "不限分类" },
			{ value: "snack", label: "🍪 零食" },
			{ value: "badge", label: "徽章" },
		],
		"formats custom categories with and without icon",
	);

	const withoutAny = buildItemCategoryOptions(undefined, false);
	assert(withoutAny.length >= 3, "falls back to builtin categories");
	assert(
		withoutAny.every((opt) => opt.value !== ""),
		"includeAny=false omits wildcard option",
	);
});

runSuite("trigger grouping, default factory and ruleMatchesFilter cover all trigger types", () => {
	const seenUids = new Set<string>();
	for (const opt of TRIGGER_OPTIONS) {
		const def = createDefaultTrigger(opt.type);
		assertEqual(def.type, opt.type, `default trigger preserves type ${opt.type}`);
		const ed = createEditorTrigger(def);
		assert(!seenUids.has(ed._uid), "editor trigger uid is unique");
		seenUids.add(ed._uid);
		assertEqual(getTriggerGroup(opt.type), opt.group, `group alignment for ${opt.type}`);
	}

	const desktopRule = {
		triggers: [createEditorTrigger({ type: "desktop_state", desktopState: "edge_peek" })],
		steps: [],
	};
	assertEqual(ruleHasInteractiveStep(desktopRule), false, "no interactive step");
	assertEqual(ruleMatchesFilter(desktopRule, "all"), true, "matches all");
	assertEqual(ruleMatchesFilter(desktopRule, "ai"), true, "desktop_state belongs to ai group");
	assertEqual(ruleMatchesFilter(desktopRule, "gesture"), false, "does not match gesture");
	assertEqual(ruleMatchesFilter(desktopRule, "interactive"), false, "does not match interactive");

	const interactiveRule = {
		triggers: [createEditorTrigger({ type: "poke" })],
		steps: [
			{
				_uid: "s1",
				kind: "interactive" as const,
				interactive: {
					mode: "tap_accelerate" as const,
					exitMode: "any" as const,
					exitConditions: [],
				},
			},
		],
	};
	assertEqual(ruleHasInteractiveStep(interactiveRule), true, "detects interactive step");
	assertEqual(
		ruleMatchesFilter(interactiveRule, "interactive"),
		true,
		"matches interactive filter",
	);
	assertEqual(ruleMatchesFilter(interactiveRule, "gesture"), true, "also matches trigger group");
});

runSuite("getItemTriggerMatchKey normalizes casing, whitespace and implicit any zone", () => {
	assertEqual(
		getItemTriggerMatchKey({ type: "item_drop", itemId: " Item-Cake ", zone: undefined }),
		getItemTriggerMatchKey({ type: "item_tease", itemId: "item-cake", zone: "ANY" as "any" }),
		"trimmed lowercased keys with implicit/explicit any zone match",
	);
	assert(
		getItemTriggerMatchKey({ type: "item_drop", itemCategory: "food", zone: "mouth" }) !==
			getItemTriggerMatchKey({ type: "item_drop", itemCategory: "food", zone: "head" }),
		"distinct zones produce distinct keys",
	);
});

runSuite(
	"formatTriggerSummary renders accurate Chinese descriptions across all trigger types",
	() => {
		assertEqual(
			formatTriggerSummary({ type: "item_drop", itemId: "item-cake", zone: "mouth" }, sampleItems),
			"拖放「草莓蛋糕」 → 嘴边",
			"item_drop resolves item name and zone",
		);
		assertEqual(
			formatTriggerSummary(
				{ type: "item_tease", itemCategory: "snack" as "custom", zone: "head" },
				sampleItems,
				sampleCategories,
			),
			"晃逗零食类物品 → 头顶",
			"item_tease resolves custom category label",
		);
		assertEqual(
			formatTriggerSummary({ type: "item_drop" }),
			"拖放任意物品 → 任意部位",
			"wildcard item and default zone",
		);
		assertEqual(
			formatTriggerSummary({ type: "cursor_orbit", minTurns: 3, windowMs: 0 }),
			"鼠标绕头 3 圈以上（4 秒内）",
			"zero windowMs falls back to default 4s",
		);
		assertEqual(
			formatTriggerSummary({ type: "hover_duration", minMs: 1500 }),
			"鼠标停留超过 1.5 秒",
			"hover_duration converts ms to compact seconds",
		);
		assertEqual(
			formatTriggerSummary({ type: "idle_interval", intervalMs: 60000 }),
			"无操作每 60 秒触发",
			"idle_interval converts ms to seconds",
		);
		assertEqual(
			formatTriggerSummary({ type: "schedule_time", times: [] }),
			"每日定时（未设时间）",
			"empty schedule_time",
		);
		assertEqual(
			formatTriggerSummary({ type: "schedule_time", times: ["12:00", "18:30"] }),
			"每天 12:00 / 18:30",
			"multi-time schedule",
		);
		assertEqual(
			formatTriggerSummary({ type: "holiday_date", calendar: "lunar", month: 8, day: 15 }),
			"农历 8月15日",
			"lunar holiday",
		);
		assertEqual(
			formatTriggerSummary({ type: "holiday_date", calendar: "gregorian", month: 1, day: 1 }),
			"公历 1月1日",
			"gregorian holiday",
		);
		assertEqual(
			formatTriggerSummary({ type: "manual_play", panelLabel: " 转圈 " }),
			"互动面板按钮「转圈」",
			"manual_play with trimmed label",
		);
		assertEqual(
			formatTriggerSummary({ type: "manual_play" }),
			"互动面板快捷按钮",
			"manual_play without label",
		);
		assertEqual(
			formatTriggerSummary({ type: "ai_chat_state", aiState: "thinking" }),
			"AI 正在思考（仅开启 AI 生效）",
			"ai_chat_state summary",
		);
		assertEqual(
			formatTriggerSummary({ type: "desktop_state", desktopState: "landed_hard" }),
			"重摔落地（瞬时事件）",
			"desktop_state summary",
		);
	},
);

runSuite(
	"formatRuleTriggersSummary folds matching item_drop+item_tease pairs without over-folding",
	() => {
		assertEqual(formatRuleTriggersSummary([]), "未配置触发来源", "empty list summary");

		const pairedNonAdjacent: PetRuleTrigger[] = [
			{ type: "item_tease", itemId: "item-cake", zone: "mouth" },
			{ type: "poke" },
			{ type: "item_drop", itemId: "ITEM-CAKE", zone: "mouth" },
		];
		assertEqual(
			formatRuleTriggersSummary(pairedNonAdjacent, sampleItems),
			"拖放或晃逗「草莓蛋糕」 → 嘴边 或 鼠标戳一戳角色",
			"folds non-adjacent reverse pair with case-insensitive itemId",
		);

		const mismatchedZone: PetRuleTrigger[] = [
			{ type: "item_drop", itemId: "item-cake", zone: "mouth" },
			{ type: "item_tease", itemId: "item-cake", zone: "head" },
		];
		assertEqual(
			formatRuleTriggersSummary(mismatchedZone, sampleItems),
			"拖放「草莓蛋糕」 → 嘴边 或 晃逗「草莓蛋糕」 → 头顶",
			"does NOT fold entries with different zones",
		);

		const extraDuplicateDrop: PetRuleTrigger[] = [
			{ type: "item_drop", itemCategory: "food", zone: "mouth" },
			{ type: "item_tease", itemCategory: "food", zone: "mouth" },
			{ type: "item_drop", itemCategory: "food", zone: "mouth" },
		];
		assertEqual(
			formatRuleTriggersSummary(extraDuplicateDrop),
			"拖放或晃逗食物类物品 → 嘴边 或 拖放食物类物品 → 嘴边",
			"consumes each pair once and leaves unpaired third trigger intact",
		);
	},
);

console.log(
	`# PASS: studio/src/components/pet/ruleTriggers/triggerCatalog.test.ts (${passed} test suites passed)`,
);
