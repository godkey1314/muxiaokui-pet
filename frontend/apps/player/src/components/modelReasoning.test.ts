import {
	GEMINI_PROTOCOL,
	GEMINI_THINKING_LEVELS,
	MODEL_THINKING_LEVELS,
	defaultOnReasoningEffort,
	effectiveReasoningEffort,
	initialReasoningEffortRows,
	nextReasoningEffortRow,
	reasoningEffortsToRows,
	reasoningLevelConstraints,
	reasoningLevelOptionsForRow,
	rowsToReasoningEfforts,
	validateReasoningEffortRows,
} from "./modelReasoning.ts";

let passed = 0;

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

runSuite("reasoningLevelConstraints matches the protocol allow-list", () => {
	const gemini = reasoningLevelConstraints(GEMINI_PROTOCOL);
	assertEqual(gemini.levelsOnly, true, "google-generative-ai is levels-only");
	assertJsonEqual(gemini.levels, GEMINI_THINKING_LEVELS, "gemini levels");

	const openai = reasoningLevelConstraints("openai-completions");
	assertEqual(openai.levelsOnly, false, "openai-completions allows custom wire values");
	assertJsonEqual(openai.levels, MODEL_THINKING_LEVELS, "openai levels");
});

function stripRowIds(rows: readonly { level: string; wire: string }[] | null) {
	return rows ? rows.map(({ level, wire }) => ({ level, wire })) : null;
}

function stripRowId(row: { level: string; wire: string } | null) {
	return row ? { level: row.level, wire: row.wire } : null;
}

runSuite("reasoningEffortsToRows maps stored override shapes", () => {
	assertEqual(reasoningEffortsToRows(undefined), null, "undefined is not enabled");
	assertEqual(reasoningEffortsToRows(null), null, "null is not enabled");
	assertEqual(reasoningEffortsToRows(false), null, "false is not enabled");
	const first = reasoningEffortsToRows({ high: "high", low: "low", off: null });
	const second = reasoningEffortsToRows({ high: "high", low: "low", off: null });
	assertJsonEqual(
		stripRowIds(first),
		[
			{ level: "off", wire: "" },
			{ level: "low", wire: "low" },
			{ level: "high", wire: "high" },
		],
		"rows follow THINKING_LEVELS order and null off becomes blank wire",
	);
	const firstIds = (first ?? []).map((row) => row.id);
	const secondIds = (second ?? []).map((row) => row.id);
	assertEqual(
		firstIds.every((id) => typeof id === "string" && id.length > 0),
		true,
		"each row carries a non-empty stable id",
	);
	assertEqual(new Set([...firstIds, ...secondIds]).size, 6, "rebuilding rows yields fresh ids");
});

runSuite("rowsToReasoningEfforts serializes blank off as null and trims wire", () => {
	assertJsonEqual(
		rowsToReasoningEfforts([
			{ level: "off", wire: "  " },
			{ level: " low ", wire: " low " },
			{ level: "high", wire: "HIGH" },
		]),
		{ off: null, low: "low", high: "HIGH" },
		"off blank -> null, non-off wire trimmed",
	);
});

runSuite("rowsToReasoningEfforts(reasoningEffortsToRows(x)) round-trips", () => {
	const stored = { off: null, low: "low", high: "HIGH" };
	assertJsonEqual(
		rowsToReasoningEfforts(reasoningEffortsToRows(stored) ?? []),
		stored,
		"round-trip preserves levels and wire spellings",
	);
});

runSuite("validateReasoningEffortRows reports the DSH refusals in Chinese", () => {
	assertEqual(validateReasoningEffortRows([], false), "至少添加一个 Off 以外的档位", "empty list");
	assertEqual(
		validateReasoningEffortRows([{ level: "off", wire: "" }], false),
		"至少添加一个 Off 以外的档位",
		"off-only list",
	);
	assertEqual(
		validateReasoningEffortRows([{ level: "", wire: "x" }], false),
		"请为每一行选择档位",
		"blank level",
	);
	assertEqual(
		validateReasoningEffortRows([{ level: "low", wire: "  " }], false),
		"档位 low 必须填写 API 参数值",
		"non-off blank wire",
	);
	assertEqual(
		validateReasoningEffortRows(
			[
				{ level: "low", wire: "low" },
				{ level: "low", wire: "lo" },
			],
			false,
		),
		"档位 low 重复",
		"duplicate level",
	);
	assertEqual(
		validateReasoningEffortRows(
			[
				{ level: "low", wire: "low" },
				{ level: "high", wire: "high" },
			],
			false,
		),
		null,
		"valid custom map",
	);
	assertEqual(
		validateReasoningEffortRows(
			[
				{ level: "off", wire: "" },
				{ level: "high", wire: "high" },
			],
			false,
		),
		null,
		"off plus one thinking level is valid",
	);
});

runSuite("validateReasoningEffortRows enforces levels-only protocols", () => {
	assertEqual(
		validateReasoningEffortRows([{ level: "high", wire: "high" }], true),
		null,
		"level name as wire value is valid",
	);
	assertEqual(
		validateReasoningEffortRows([{ level: "max", wire: "max" }], true),
		"此 API 协议仅接受 minimal、low、medium、high 和 xhigh 档位",
		"max is rejected",
	);
	assertEqual(
		validateReasoningEffortRows([{ level: "high", wire: "HIGH" }], true),
		"此 API 协议的 API 参数值须与档位名称相同",
		"wire value must equal level",
	);
	assertEqual(
		validateReasoningEffortRows([{ level: "off", wire: "" }], true),
		"此 API 协议仅接受 minimal、low、medium、high 和 xhigh 档位",
		"off is rejected",
	);
});

runSuite("nextReasoningEffortRow picks the first unused level", () => {
	const firstAdded = nextReasoningEffortRow([], MODEL_THINKING_LEVELS);
	assertJsonEqual(
		stripRowId(firstAdded),
		{ level: "off", wire: "" },
		"first row starts at off with blank wire",
	);
	assertEqual(
		typeof firstAdded?.id === "string" && firstAdded.id.length > 0,
		true,
		"added row receives stable id",
	);
	assertJsonEqual(
		stripRowId(nextReasoningEffortRow([{ level: "off", wire: "" }], MODEL_THINKING_LEVELS)),
		{ level: "minimal", wire: "minimal" },
		"next row is minimal with matching wire",
	);
	assertJsonEqual(
		stripRowId(nextReasoningEffortRow([{ level: "low", wire: "low" }], GEMINI_THINKING_LEVELS)),
		{ level: "medium", wire: "medium" },
		"gemini picks the first unused level above the highest used one",
	);
	assertJsonEqual(
		stripRowId(
			nextReasoningEffortRow([{ level: "medium", wire: "medium" }], MODEL_THINKING_LEVELS),
		),
		{ level: "high", wire: "high" },
		"gap below the highest used level stays unfilled first",
	);
	assertJsonEqual(
		stripRowId(
			nextReasoningEffortRow(
				[
					{ level: "low", wire: "low" },
					{ level: "medium", wire: "medium" },
					{ level: "high", wire: "high" },
				],
				MODEL_THINKING_LEVELS,
			),
		),
		{ level: "xhigh", wire: "xhigh" },
		"after the trio the next higher level is added",
	);
	const all = MODEL_THINKING_LEVELS.map((level) => ({ level, wire: level }));
	assertEqual(nextReasoningEffortRow(all, MODEL_THINKING_LEVELS), null, "no level left");
});

runSuite("initialReasoningEffortRows mirrors the DSH model card trio", () => {
	const openaiInitial = initialReasoningEffortRows(MODEL_THINKING_LEVELS);
	assertJsonEqual(
		stripRowIds(openaiInitial),
		[
			{ level: "low", wire: "low" },
			{ level: "medium", wire: "medium" },
			{ level: "high", wire: "high" },
		],
		"openai-compatible levels start with low/medium/high",
	);
	assertEqual(
		new Set(openaiInitial.map((row) => row.id)).size,
		3,
		"initial rows receive unique ids",
	);
	assertJsonEqual(
		stripRowIds(initialReasoningEffortRows(GEMINI_THINKING_LEVELS)),
		[
			{ level: "low", wire: "low" },
			{ level: "medium", wire: "medium" },
			{ level: "high", wire: "high" },
		],
		"gemini levels also start with the trio",
	);
	assertJsonEqual(
		stripRowIds(initialReasoningEffortRows(["minimal", "high"])),
		[{ level: "high", wire: "high" }],
		"only offered initial levels are kept",
	);
});

runSuite(
	"defaultOnReasoningEffort picks the catalog default when it thinks, else the first level",
	() => {
		const deepseek = {
			efforts: [
				{ id: "off", name: "Off" },
				{ id: "low", name: "Low" },
				{ id: "high", name: "High" },
				{ id: "max", name: "Max" },
			],
			defaultEffort: "high",
		};
		assertEqual(defaultOnReasoningEffort(deepseek), "high", "catalog default high is preselected");
		assertEqual(
			defaultOnReasoningEffort({ ...deepseek, defaultEffort: "off" }),
			"low",
			"off default falls to the first thinking level",
		);
		assertEqual(
			defaultOnReasoningEffort({ efforts: deepseek.efforts }),
			"low",
			"missing default falls to the first thinking level",
		);
		assertEqual(
			defaultOnReasoningEffort({ efforts: deepseek.efforts, defaultEffort: "bogus" }),
			"low",
			"default outside the efforts falls to the first thinking level",
		);
		assertEqual(
			defaultOnReasoningEffort({
				efforts: [
					{ id: "off", name: "Off" },
					{ id: "max", name: "Max" },
				],
			}),
			"max",
			"the only thinking level is picked",
		);
		assertEqual(
			defaultOnReasoningEffort({ efforts: [{ id: "off", name: "Off" }] }),
			"",
			"off-only catalog has no level to turn on",
		);
		assertEqual(defaultOnReasoningEffort(undefined), "", "no reasoning metadata -> empty");
	},
);

runSuite("reasoningLevelOptionsForRow hides levels used by other rows", () => {
	const rows = [
		{ level: "off", wire: "" },
		{ level: "minimal", wire: "minimal" },
		{ level: "low", wire: "low" },
	];
	assertJsonEqual(
		reasoningLevelOptionsForRow(rows, 0, MODEL_THINKING_LEVELS),
		["off", "medium", "high", "xhigh", "max"],
		"row 0 keeps its own level and drops others' levels",
	);
	assertJsonEqual(
		reasoningLevelOptionsForRow(rows, 1, MODEL_THINKING_LEVELS),
		["minimal", "medium", "high", "xhigh", "max"],
		"row 1 drops off and low",
	);
	assertJsonEqual(
		reasoningLevelOptionsForRow(
			[
				{ level: "max", wire: "max" },
				{ level: "low", wire: "low" },
			],
			0,
			GEMINI_THINKING_LEVELS,
		),
		["max", "minimal", "medium", "high", "xhigh"],
		"current level stays selectable even when outside the constraint list",
	);
});

runSuite("effectiveReasoningEffort resolves draft, stored effort, then off by default", () => {
	const reasoning = {
		efforts: [
			{ id: "off", name: "Off" },
			{ id: "low", name: "Low" },
			{ id: "high", name: "High" },
		],
		defaultEffort: "high",
	};
	assertEqual(effectiveReasoningEffort(undefined, null, undefined), "", "no reasoning metadata");
	assertEqual(
		effectiveReasoningEffort(reasoning, null, undefined),
		"off",
		"untouched defaults to off instead of the catalog default",
	);
	assertEqual(effectiveReasoningEffort(reasoning, "high", undefined), "high", "draft wins");
	assertEqual(effectiveReasoningEffort(reasoning, "off", undefined), "off", "draft off wins");
	assertEqual(
		effectiveReasoningEffort(reasoning, "bogus", undefined),
		"off",
		"invalid draft falls back to off",
	);
	assertEqual(
		effectiveReasoningEffort(reasoning, "", undefined),
		"off",
		"blank draft is treated as invalid and falls back to off",
	);
	assertEqual(
		effectiveReasoningEffort(reasoning, null, "high"),
		"high",
		"stored default-model effort beats off",
	);
	assertEqual(
		effectiveReasoningEffort(reasoning, null, "bogus"),
		"off",
		"invalid stored effort falls back to off",
	);
	assertEqual(
		effectiveReasoningEffort(reasoning, "low", "high"),
		"low",
		"draft beats stored effort",
	);
	const noOff = {
		efforts: [
			{ id: "low", name: "Low" },
			{ id: "medium", name: "Medium" },
		],
		defaultEffort: "medium",
	};
	assertEqual(
		effectiveReasoningEffort(noOff, null, undefined),
		"medium",
		"without off the catalog default is shown",
	);
	assertEqual(
		effectiveReasoningEffort(noOff, null, "low"),
		"low",
		"stored effort beats the catalog default",
	);
	assertEqual(
		effectiveReasoningEffort({ efforts: noOff.efforts }, null, undefined),
		"low",
		"no default -> first offered level",
	);
	assertEqual(
		effectiveReasoningEffort({ efforts: noOff.efforts, defaultEffort: "bogus" }, null, undefined),
		"low",
		"default outside the efforts -> first offered level",
	);
});

console.log(`PASS: player/src/components/modelReasoning.test.ts (${passed} test suites passed)`);
