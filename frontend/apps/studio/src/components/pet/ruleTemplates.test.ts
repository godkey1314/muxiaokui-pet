import {
	MAX_RULE_STEP_EQUIP_ITEMS,
	type PetInteractionRule,
	type PetStateVarSpec,
} from "@muxiaokui/shared";
import {
	buildPresetRule,
	duplicateEditorRule,
	formatDurationCompact,
	formatDurationSeconds,
	formatMissingRefNotice,
	formatRuleStagesSummary,
	generateUniqueRuleSlug,
	humanizeRuleValidationError,
	normalizeStateVarForWire,
	serializeRuleBundleForDirtyCheck,
	stripEditorRule,
	stripEditorStateVar,
	stripEditorStep,
	switchEditorStepKind,
	toEditorRules,
	toEditorStateVars,
} from "./ruleTemplates.ts";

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

runSuite("normalizeStateVarForWire preserves zero bounds and trims optional fields", () => {
	const zeroBoundsVar: PetStateVarSpec = {
		key: " hunger ",
		label: " 饥饿度 ",
		type: "number",
		defaultValue: 0,
		min: 0,
		max: 0,
		persist: true,
		decayAfterMs: 0,
		hud: {
			category: "food",
			icon: "   ",
			fullFlagKey: " full_flag ",
			fullPromptText: "   ",
		},
	};
	const editorVars = toEditorStateVars([zeroBoundsVar]);
	const wire = stripEditorStateVar(editorVars[0]);

	assertEqual(wire.key, "hunger", "trimmed key");
	assertEqual(wire.label, "饥饿度", "trimmed label");
	assertEqual(wire.defaultValue, 0, "0 defaultValue preserved");
	assertEqual(wire.min, 0, "0 min preserved");
	assertEqual(wire.max, 0, "0 max preserved");
	assertEqual(wire.persist, true, "persist preserved");
	assertEqual(wire.decayAfterMs, undefined, "0 decayAfterMs omitted");
	assertJsonEqual(
		wire.hud,
		{ category: "food", icon: "✨", fullFlagKey: "full_flag" },
		"blank hud icon falls back to sparkles and blank prompt omitted",
	);

	const strVar = normalizeStateVarForWire({
		key: " mood ",
		label: " 心情 ",
		type: "string",
		defaultValue: " calm ",
		decayAfterMs: 3600.4,
	});
	assertEqual(strVar.defaultValue, "calm", "string default trimmed");
	assertEqual(strVar.decayAfterMs, 3600, "positive decayAfterMs rounded");
});

runSuite(
	"toEditorRules, stripEditorRule and stripEditorStep enforce phase & wire invariants",
	() => {
		const rawRule: PetInteractionRule = {
			id: " rule-1 ",
			name: " 测试规则 ",
			enabled: true,
			cooldownMs: 1200.6,
			weight: 55.4,
			triggers: [],
			conditionMode: "any",
			conditions: [
				{ varKey: "   ", op: "eq", value: 1 },
				{ varKey: " mood ", op: "eq", value: " happy " },
			],
			steps: [
				{
					kind: "perform",
					durationMode: "until_state_exit",
					durationMs: 9999,
					performanceId: " perf-1 ",
					equipItemIds: [" hat ", "hat", "", "bag", "a", "b", "c", "d", "e"],
					voiceSlot: " poke ",
					bubbleText: " 嘿嘿 ",
					quickAction: { type: "trigger_rule", ruleId: " next-rule ", label: " 继续 " },
				},
			],
			afterEffects: [
				{ type: "inc_var", varKey: " energy ", delta: Number.NaN },
				{ type: "inc_var", varKey: " score ", delta: 0 },
				{ type: "equip_item", slot: "head", itemId: " crown ", mode: "day" },
			],
			afterSteps: [
				{
					kind: "interactive",
					durationMs: 1800,
					bubbleText: " 收尾 ",
					interactive: {
						mode: "tap_accelerate",
						exitMode: "any",
						exitConditions: [{ metric: "energy", op: "gte", value: 10 }],
					},
				},
			],
		};

		const [editorRule] = toEditorRules([rawRule]);
		assertEqual(editorRule.triggers[0]?.type, "poke", "empty triggers falls back to default poke");
		assertEqual(
			editorRule.afterSteps[0]?.kind,
			"perform",
			"interactive step in afterSteps downgraded to perform",
		);

		const stripped = stripEditorRule(editorRule);
		assertEqual(stripped.id, "rule-1", "trimmed id");
		assertEqual(stripped.cooldownMs, 1201, "rounded cooldownMs");
		assertEqual(stripped.weight, 55, "rounded weight");
		assertEqual(stripped.conditions?.length, 1, "blank varKey condition dropped");
		assertEqual(stripped.conditions?.[0]?.varKey, "mood", "condition varKey trimmed");
		assertEqual(stripped.conditions?.[0]?.value, "happy", "condition string value trimmed");

		const firstStep = stripped.steps?.[0];
		assertEqual(firstStep?.durationMode, "until_state_exit", "until_state_exit preserved");
		assertEqual(firstStep?.durationMs, undefined, "until_state_exit omits durationMs");
		assertEqual(
			firstStep?.equipItemIds?.length,
			Math.min(7, MAX_RULE_STEP_EQUIP_ITEMS),
			"equipItemIds deduplicated, stripped of blanks and capped at MAX_RULE_STEP_EQUIP_ITEMS",
		);
		assertJsonEqual(
			firstStep?.quickAction,
			{ type: "trigger_rule", ruleId: "next-rule", label: "继续" },
			"quickAction trimmed",
		);

		assertEqual(
			stripped.afterEffects?.[0]?.type === "inc_var" ? stripped.afterEffects[0].delta : -1,
			1,
			"NaN delta falls back to 1",
		);
		assertEqual(
			stripped.afterEffects?.[1]?.type === "inc_var" ? stripped.afterEffects[1].delta : -1,
			0,
			"explicit 0 delta is preserved",
		);

		const strippedAfter = stripEditorStep({ kind: "interactive", bubbleText: "不能互动" }, false);
		assertEqual(strippedAfter.kind, "perform", "stripEditorStep honors allowInteractive=false");
		assertEqual(strippedAfter.durationMs, 2500, "default durationMs applied when downgraded");
	},
);

runSuite("serializeRuleBundleForDirtyCheck ignores editor _uid and whitespace noise", () => {
	const vars: PetStateVarSpec[] = [
		{ key: "score", label: "分数", type: "number", defaultValue: 0, min: 0, max: 100 },
	];
	const rules: PetInteractionRule[] = [
		{
			id: "r1",
			name: "规则一",
			enabled: true,
			cooldownMs: 2000,
			weight: 50,
			triggers: [{ type: "poke" }],
			conditionMode: "all",
			steps: [{ kind: "perform", durationMs: 2500, bubbleText: "你好" }],
			afterSteps: [],
		},
	];
	const editorVars = toEditorStateVars(vars);
	const editorRules = toEditorRules(rules);
	editorRules[0].name = "  规则一  ";

	assertEqual(
		serializeRuleBundleForDirtyCheck(vars, rules),
		serializeRuleBundleForDirtyCheck(editorVars, editorRules),
		"wire and editor representations match for dirty check",
	);

	editorRules[0].cooldownMs = 3000;
	assert(
		serializeRuleBundleForDirtyCheck(vars, rules) !==
			serializeRuleBundleForDirtyCheck(editorVars, editorRules),
		"cooldown change invalidates dirty check equality",
	);
});

runSuite(
	"humanizeRuleValidationError, formatMissingRefNotice and duration formatters produce readable output",
	() => {
		const rawErr =
			"rules[0].steps[0].durationMs must be within 200 ~ 15000 ms; invalid desktopState or slug; allowTapCombo requires gregorian or lunar; timeout 500毫秒";
		const human = humanizeRuleValidationError(rawErr);
		assert(human.includes("持续时长"), "replaces durationMs");
		assert(human.includes("0.2~15 秒"), "converts ms range to seconds");
		assert(human.includes("桌面物理状态"), "replaces desktopState");
		assert(human.includes("内部编号"), "replaces slug");
		assert(human.includes("点击加快招式开关"), "replaces allowTapCombo");
		assert(human.includes("公历") && human.includes("农历"), "replaces calendar terms");
		assert(human.includes("0.5 秒"), "converts Chinese millisecond token");

		const labels = {
			expressions: { exp_smile: "开心笑" },
			motionGroups: { TapHead: "摸头动作" },
		};
		assert(
			formatMissingRefNotice("expression:exp_smile", labels).includes("开心笑"),
			"expression notice uses model label",
		);
		assert(
			formatMissingRefNotice("motionGroup:TapHead", labels).includes("摸头动作"),
			"motionGroup notice uses model label",
		);
		assert(
			formatMissingRefNotice("cursorItem:kite").includes("回退到触发物品"),
			"cursorItem fallback hint",
		);
		assert(
			formatMissingRefNotice("voiceSlot:poke").includes("仅显示气泡文案"),
			"voiceSlot fallback hint",
		);
		assert(
			formatMissingRefNotice("unknown_raw").includes("关联素材缺失：unknown_raw"),
			"unknown ref fallback",
		);

		assertEqual(formatDurationSeconds(2500), "2.5 秒", "formatDurationSeconds");
		assertEqual(
			formatDurationCompact(1500),
			"1.5 秒",
			"formatDurationCompact strips trailing zero",
		);
	},
);

runSuite(
	"rulePresets helpers generate unique slugs, preserve accompaniments on kind switch and deep clone",
	() => {
		const existing = new Set(["custom-rule", "custom-rule-1"]);
		assertEqual(
			generateUniqueRuleSlug("Custom Rule", existing),
			"custom-rule-2",
			"unique slug increments around collisions",
		);
		assertEqual(generateUniqueRuleSlug("!!!", new Set()), "rule", "blank slug defaults to rule");

		const preset = buildPresetRule("interactive", new Set(["interactive-play"]), 2);
		assertEqual(preset.id, "interactive-play-1", "preset slug avoids collision");
		assertEqual(
			preset.steps[0]?.kind,
			"interactive",
			"interactive preset creates interactive step",
		);
		assert(
			formatRuleStagesSummary(preset).includes("触发中 1 步(持续)") &&
				formatRuleStagesSummary(preset).includes("触发后 1 步"),
			"stage summary reflects both active interactive and after perform steps",
		);

		const switchedToMove = switchEditorStepKind(
			{
				...preset.steps[0],
				performanceId: "perf_run",
				equipItemIds: ["hat-1"],
				voiceSlot: "run",
				bubbleText: "跑起来",
			},
			"move",
		);
		assertEqual(switchedToMove.kind, "move", "switched to move");
		assertEqual(switchedToMove.performanceId, "perf_run", "preserves performanceId");
		assertJsonEqual(switchedToMove.equipItemIds, ["hat-1"], "preserves equipItemIds");
		assertEqual(switchedToMove.move?.mode, "horizontal", "initializes default move config");

		const switchedToPerform = switchEditorStepKind(switchedToMove, "perform");
		assertEqual(switchedToPerform.kind, "perform", "switched back to perform");
		assertEqual(switchedToPerform.durationMs, 2500, "restores default perform duration");

		const cloned = duplicateEditorRule(preset, new Set([preset.id]));
		assert(cloned._uid !== preset._uid, "duplicate gets fresh rule _uid");
		assert(cloned.steps[0]?._uid !== preset.steps[0]?._uid, "duplicate gets fresh step _uid");
		cloned.steps[0].bubbleText = "只改副本";
		assert(preset.steps[0]?.bubbleText !== "只改副本", "source step not mutated by duplicate edit");
	},
);

console.log(
	`# PASS: studio/src/components/pet/ruleTemplates.test.ts (${passed} test suites passed)`,
);
