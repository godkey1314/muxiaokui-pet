import type { PetInteractionRule, PetStateVarSpec } from "@muxiaokui/shared";
import type { EditorStateVar } from "../ruleEditorTypes.ts";
import {
	buildStateVarUsageMap,
	defaultValueForType,
	findDuplicateStateVarKeys,
	formatBoolVarOptionLabel,
	formatOptionalNumericValue,
	formatStateVarSummary,
	generateUniqueVarKey,
	serializeStateVars,
} from "./stateVarHelpers.ts";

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

function makeEditorVar(overrides: Partial<EditorStateVar> = {}): EditorStateVar {
	return {
		_uid: "sv-1",
		key: "satiety",
		label: "饱腹感",
		type: "number",
		defaultValue: 0,
		...overrides,
	};
}

runSuite(
	"generateUniqueVarKey, defaultValueForType and formatOptionalNumericValue handle zero and empty bounds",
	() => {
		const existing: PetStateVarSpec[] = [
			{ key: " VAR_1 ", label: "一", type: "number", defaultValue: 0 },
			{ key: "var_2", label: "二", type: "boolean", defaultValue: false },
		];
		assertEqual(
			generateUniqueVarKey(existing),
			"var_3",
			"skips case-insensitive trimmed existing keys",
		);

		assertEqual(defaultValueForType("number"), 0, "number default 0");
		assertEqual(defaultValueForType("boolean"), false, "boolean default false");
		assertEqual(defaultValueForType("string"), "", "string default empty");

		assertEqual(formatOptionalNumericValue(undefined, 2), "", "undefined -> empty");
		assertEqual(formatOptionalNumericValue(Number.NaN, 2), "", "NaN -> empty");
		assertEqual(formatOptionalNumericValue(Number.POSITIVE_INFINITY, 2), "", "Infinity -> empty");
		assertEqual(formatOptionalNumericValue(0, 2), "0", "explicit 0 preserved as '0'");
		assertEqual(formatOptionalNumericValue(1.5, 2), "1.5", "strips trailing decimal zero");
		assertEqual(formatOptionalNumericValue(-0.256, 2), "-0.26", "rounds negative decimals");
	},
);

runSuite("serializeStateVars normalizes whitespace and preserves zero min/max bounds", () => {
	const rawA: PetStateVarSpec[] = [
		{
			key: " mood_lvl ",
			label: " 心情 ",
			type: "number",
			defaultValue: 0,
			min: 0,
			max: 100,
			decayAfterMs: 0,
		},
	];
	const rawB: PetStateVarSpec[] = [
		{
			key: "mood_lvl",
			label: "心情",
			type: "number",
			defaultValue: 0,
			min: 0,
			max: 100,
		},
	];
	assertEqual(
		serializeStateVars(rawA),
		serializeStateVars(rawB),
		"trimmed fields and 0 decayAfterMs serialize identically to omitted decayAfterMs",
	);
	assert(
		serializeStateVars(rawA).includes('"min":0'),
		"serialized output explicitly retains min: 0",
	);
});

runSuite(
	"formatStateVarSummary renders all nullable bound combinations, hud priority and decay",
	() => {
		const cats = { food: "食物", toy: "玩具" };

		assertEqual(
			formatStateVarSummary(makeEditorVar({ min: 0, max: 0 }), cats),
			"范围 0~0",
			"both bounds zero preserved",
		);
		assertEqual(
			formatStateVarSummary(makeEditorVar({ min: 0, max: undefined }), cats),
			"范围 0 ~ 不限",
			"min-only zero preserved",
		);
		assertEqual(
			formatStateVarSummary(makeEditorVar({ min: undefined, max: 0 }), cats),
			"范围 不限 ~ 0",
			"max-only zero preserved",
		);
		assertEqual(
			formatStateVarSummary(makeEditorVar({ min: undefined, max: undefined }), cats),
			"范围 不限",
			"unbounded number",
		);
		assertEqual(
			formatStateVarSummary(
				makeEditorVar({
					min: 0,
					max: 100,
					decayAfterMs: 30000,
					hud: { category: "food", icon: "🍙" },
				}),
				cats,
			),
			"范围 0~100 · 食物显示进度",
			"hud display takes precedence over decay summary",
		);
		assertEqual(
			formatStateVarSummary(
				makeEditorVar({
					min: 0,
					max: 100,
					hud: { category: "unknown_cat" as "food", icon: "✨" },
				}),
				cats,
			),
			"范围 0~100 · 物品栏显示进度",
			"unknown hud category falls back to 物品栏",
		);
		assertEqual(
			formatStateVarSummary(makeEditorVar({ decayAfterMs: 15000 }), cats),
			"范围 不限 · 15 秒后归零",
			"shows decay duration when hud is absent",
		);
		assertEqual(
			formatStateVarSummary(makeEditorVar({ type: "boolean", defaultValue: true }), cats),
			"默认：是",
			"boolean true summary",
		);
		assertEqual(
			formatStateVarSummary(makeEditorVar({ type: "string", defaultValue: "   " }), cats),
			"默认留空",
			"blank string summary",
		);
	},
);

runSuite("formatBoolVarOptionLabel disambiguates duplicate labels and handles blank names", () => {
	const vars: EditorStateVar[] = [
		makeEditorVar({ _uid: "u1", label: "满状态", type: "boolean", defaultValue: false }),
		makeEditorVar({ _uid: "u2", label: "  满状态  ", type: "boolean", defaultValue: true }),
		makeEditorVar({ _uid: "u3", label: "唯一开关", type: "boolean", defaultValue: false }),
		makeEditorVar({ _uid: "u4", label: "   ", type: "boolean", defaultValue: false }),
	];
	assertEqual(formatBoolVarOptionLabel(vars[0], vars), "满状态 #1", "first duplicate gets #1");
	assertEqual(formatBoolVarOptionLabel(vars[1], vars), "满状态 #2", "second duplicate gets #2");
	assertEqual(formatBoolVarOptionLabel(vars[2], vars), "唯一开关", "unique label stays unadorned");
	assertEqual(formatBoolVarOptionLabel(vars[3], vars), "未命名状态", "blank label uses fallback");
});

runSuite(
	"buildStateVarUsageMap deduplicates per rule and findDuplicateStateVarKeys detects case-insensitive conflicts",
	() => {
		const rules: PetInteractionRule[] = [
			{
				id: "r1",
				name: "喂食规则",
				enabled: true,
				cooldownMs: 0,
				weight: 50,
				triggers: [{ type: "poke" }],
				conditions: [
					{ varKey: " Satiety ", op: "lt", value: 100 },
					{ varKey: "satiety", op: "gte", value: 0 },
				],
				afterEffects: [
					{ type: "inc_var", varKey: "SATIETY", delta: 20 },
					{ type: "set_var", varKey: "is_full", value: true },
					{ type: "unequip_slot", slot: "head" },
				],
			},
			{
				id: "r2",
				name: "",
				enabled: false,
				cooldownMs: 0,
				weight: 10,
				triggers: [{ type: "poke" }],
				afterEffects: [{ type: "reset_var", varKey: "is_full" }],
			},
		];

		const usage = buildStateVarUsageMap(rules);
		assertJsonEqual(
			usage.get("satiety"),
			[{ id: "r1", name: "喂食规则", enabled: true }],
			"multiple references inside same rule are deduplicated",
		);
		assertJsonEqual(
			usage.get("is_full"),
			[
				{ id: "r1", name: "喂食规则", enabled: true },
				{ id: "r2", name: "未命名规则", enabled: false },
			],
			"collects cross-rule usage and provides fallback rule name",
		);

		const dups = findDuplicateStateVarKeys([
			makeEditorVar({ _uid: "1", key: " Mood " }),
			makeEditorVar({ _uid: "2", key: "mood" }),
			makeEditorVar({ _uid: "3", key: "unique_key" }),
			makeEditorVar({ _uid: "4", key: "   " }),
			makeEditorVar({ _uid: "5", key: "" }),
		]);
		assertJsonEqual([...dups], ["mood"], "detects case-insensitive conflict and ignores blanks");
	},
);

console.log(
	`# PASS: studio/src/components/pet/stateVars/stateVarHelpers.test.ts (${passed} test suites passed)`,
);
