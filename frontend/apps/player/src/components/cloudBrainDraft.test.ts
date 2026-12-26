import type { DSHModelEntry } from "@muxiaokui/shared";
import {
	CLOUD_CTX_MAX,
	CLOUD_CTX_MIN,
	CLOUD_MAX_TOKENS_MAX,
	CLOUD_MAX_TOKENS_MIN,
	type CloudBrainDraftInput,
	parseCloudBrainDraft,
	resolveActivationEffort,
} from "./cloudBrainDraft.ts";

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

function baseInput(overrides: Partial<CloudBrainDraftInput> = {}): CloudBrainDraftInput {
	return {
		isCustomTarget: false,
		chosenModel: "",
		manualModelId: "",
		trimmedBase: "",
		candidateModels: [],
		activeCloudModelEntry: null,
		cloudContextWindowInput: "",
		cloudMaxTokensInput: "",
		providerModelCount: 0,
		reasoningEffortsDirty: false,
		reasoningEffortsDraft: null,
		reasoningLevelsOnly: false,
		...overrides,
	};
}

const TWO_MODELS: DSHModelEntry[] = [
	{ id: "m1", name: "Model One", reasoning: { efforts: [{ id: "low", name: "Low" }] } },
	{ id: "m2", name: "Model Two" },
];

runSuite("built-in provider with default catalog omits models", () => {
	const result = parseCloudBrainDraft(
		baseInput({ chosenModel: "m1", candidateModels: TWO_MODELS }),
	);
	assert(result.ok, "draft should be valid");
	if (!result.ok) {
		return;
	}
	assertEqual(result.modelsPayload, undefined, "no models payload for untouched catalog");
	assertEqual(result.resetBuiltinLimitsToDefault, false, "nothing to reset");
});

runSuite("built-in provider with stored models clears overrides when form is clean", () => {
	const result = parseCloudBrainDraft(baseInput({ providerModelCount: 2 }));
	assert(result.ok, "draft should be valid");
	if (!result.ok) {
		return;
	}
	assertEqual(result.modelsPayload, undefined, "no models payload");
	assertEqual(
		result.resetBuiltinLimitsToDefault,
		true,
		"reset built-in limits to catalog defaults",
	);
});

runSuite("custom contextWindow / maxTokens overrides land on the chosen model", () => {
	const result = parseCloudBrainDraft(
		baseInput({
			chosenModel: "m1",
			candidateModels: TWO_MODELS,
			cloudContextWindowInput: "65536",
			cloudMaxTokensInput: "4096",
		}),
	);
	assert(result.ok, "draft should be valid");
	if (!result.ok) {
		return;
	}
	assertJsonEqual(
		result.modelsPayload,
		[
			{
				id: "m1",
				name: "Model One",
				reasoning: { efforts: [{ id: "low", name: "Low" }] },
				contextWindow: 65536,
				maxTokens: 4096,
			},
			{ id: "m2", name: "Model Two" },
		],
		"limits applied only to chosen model",
	);
	assertEqual(result.resetBuiltinLimitsToDefault, false, "no reset when limits set");
});

runSuite("limit validation errors match the previous inline handler", () => {
	const badCtx = parseCloudBrainDraft(baseInput({ cloudContextWindowInput: "1000" }));
	assert(!badCtx.ok, "ctx below minimum rejected");
	if (!badCtx.ok) {
		assertEqual(
			badCtx.error,
			`上下文窗口需为 ${CLOUD_CTX_MIN} ~ ${CLOUD_CTX_MAX} 之间的整数（如 65536 / 128000）`,
			"ctx error text",
		);
	}
	const badCtxFloat = parseCloudBrainDraft(baseInput({ cloudContextWindowInput: "65536.5" }));
	assert(!badCtxFloat.ok, "ctx non-integer rejected");

	const badMt = parseCloudBrainDraft(baseInput({ cloudMaxTokensInput: "64" }));
	assert(!badMt.ok, "maxTokens below minimum rejected");
	if (!badMt.ok) {
		assertEqual(
			badMt.error,
			`最大输出上限需为 ${CLOUD_MAX_TOKENS_MIN} ~ ${CLOUD_MAX_TOKENS_MAX} 之间的整数（如 4096 / 8192）`,
			"maxTokens error text",
		);
	}
	const overMt = parseCloudBrainDraft(
		baseInput({ cloudMaxTokensInput: String(CLOUD_MAX_TOKENS_MAX + 1) }),
	);
	assert(!overMt.ok, "maxTokens above maximum rejected");

	const inverted = parseCloudBrainDraft(
		baseInput({ cloudContextWindowInput: "4096", cloudMaxTokensInput: "4096" }),
	);
	assert(!inverted.ok, "maxTokens >= ctx rejected");
	if (!inverted.ok) {
		assertEqual(inverted.error, "最大输出上限必须小于上下文窗口", "ordering error text");
	}
});

runSuite("unchanged built-in catalog limit is accepted even outside the range", () => {
	const result = parseCloudBrainDraft(
		baseInput({
			chosenModel: "m1",
			candidateModels: TWO_MODELS,
			activeCloudModelEntry: { id: "m1", name: "Model One", contextWindow: 1000 },
			cloudContextWindowInput: "1000",
		}),
	);
	assert(result.ok, "unchanged saved builtin limit should not be re-validated");
});

runSuite("clean reasoning draft leaves reasoningEfforts out of the payload", () => {
	const withStored: DSHModelEntry[] = [
		{ id: "m1", name: "Model One", reasoningEfforts: { low: "low" } },
		{ id: "m2", name: "Model Two" },
	];
	const untouched = parseCloudBrainDraft(
		baseInput({ chosenModel: "m1", candidateModels: withStored }),
	);
	assert(untouched.ok, "draft valid");
	if (untouched.ok) {
		assertEqual(untouched.modelsPayload, undefined, "not dirty -> models omitted");
	}
	const manual = parseCloudBrainDraft(
		baseInput({ chosenModel: "m1", manualModelId: "m1", candidateModels: withStored }),
	);
	assert(manual.ok, "draft valid");
	if (manual.ok) {
		assertJsonEqual(
			manual.modelsPayload,
			[
				{ id: "m1", name: "Model One", reasoningEfforts: { low: "low" } },
				{ id: "m2", name: "Model Two" },
			],
			"stored reasoningEfforts survives untouched in a rebuilt payload",
		);
	}
});

runSuite("disabling reasoningEfforts sends null for the chosen model only", () => {
	const result = parseCloudBrainDraft(
		baseInput({
			chosenModel: "m1",
			candidateModels: TWO_MODELS,
			reasoningEffortsDirty: true,
			reasoningEffortsDraft: null,
		}),
	);
	assert(result.ok, "draft valid");
	if (!result.ok) {
		return;
	}
	assertJsonEqual(
		result.modelsPayload,
		[
			{
				id: "m1",
				name: "Model One",
				reasoning: { efforts: [{ id: "low", name: "Low" }] },
				reasoningEfforts: null,
			},
			{ id: "m2", name: "Model Two" },
		],
		"null delete state applied to chosen model",
	);
});

runSuite("enabled reasoningEfforts rows serialize into the chosen model entry", () => {
	const result = parseCloudBrainDraft(
		baseInput({
			chosenModel: "m1",
			candidateModels: TWO_MODELS,
			reasoningEffortsDirty: true,
			reasoningEffortsDraft: [
				{ level: "low", wire: "low" },
				{ level: "high", wire: "HIGH" },
				{ level: "off", wire: "" },
			],
		}),
	);
	assert(result.ok, "draft valid");
	if (!result.ok) {
		return;
	}
	const first = result.modelsPayload?.[0];
	assert(first !== undefined, "models payload present");
	assertJsonEqual(
		first?.reasoningEfforts,
		{ low: "low", high: "HIGH", off: null },
		"rows serialized with blank off -> null",
	);
});

runSuite("invalid reasoning rows block the save with a prefixed error", () => {
	const empty = parseCloudBrainDraft(
		baseInput({
			chosenModel: "m1",
			candidateModels: TWO_MODELS,
			reasoningEffortsDirty: true,
			reasoningEffortsDraft: [],
		}),
	);
	assert(!empty.ok, "empty rows rejected");
	if (!empty.ok) {
		assertEqual(empty.error, "推理等级配置无效：至少添加一个 Off 以外的档位", "empty rows error");
	}

	const missingWire = parseCloudBrainDraft(
		baseInput({
			chosenModel: "m1",
			candidateModels: TWO_MODELS,
			reasoningEffortsDirty: true,
			reasoningEffortsDraft: [{ level: "high", wire: "" }],
		}),
	);
	assert(!missingWire.ok, "blank non-off wire rejected");
	if (!missingWire.ok) {
		assertEqual(missingWire.error, "推理等级配置无效：档位 high 必须填写 API 参数值", "wire error");
	}

	const gemini = parseCloudBrainDraft(
		baseInput({
			isCustomTarget: true,
			chosenModel: "gemini-x",
			reasoningEffortsDirty: true,
			reasoningEffortsDraft: [{ level: "max", wire: "max" }],
			reasoningLevelsOnly: true,
		}),
	);
	assert(!gemini.ok, "levels-only protocol rejects max");
	if (!gemini.ok) {
		assertEqual(
			gemini.error,
			"推理等级配置无效：此 API 协议仅接受 minimal、low、medium、high 和 xhigh 档位",
			"gemini error",
		);
	}
});

runSuite("manual model not in candidates gets reasoningEfforts on a new entry", () => {
	const result = parseCloudBrainDraft(
		baseInput({
			isCustomTarget: true,
			chosenModel: "qwen4",
			manualModelId: "qwen4",
			reasoningEffortsDirty: true,
			reasoningEffortsDraft: [{ level: "medium", wire: "medium" }],
			reasoningLevelsOnly: true,
		}),
	);
	assert(result.ok, "draft valid");
	if (result.ok) {
		assertJsonEqual(
			result.modelsPayload,
			[{ id: "qwen4", name: "qwen4", reasoningEfforts: { medium: "medium" } }],
			"new manual entry carries reasoningEfforts",
		);
		assertEqual(result.resetBuiltinLimitsToDefault, false, "custom target never resets builtin");
	}
});

runSuite("custom target without overrides still sends the candidate list", () => {
	const result = parseCloudBrainDraft(
		baseInput({
			isCustomTarget: true,
			chosenModel: "qwen4",
			manualModelId: "qwen4",
		}),
	);
	assert(result.ok, "draft valid");
	if (result.ok) {
		assertJsonEqual(result.modelsPayload, [{ id: "qwen4", name: "qwen4" }], "manual entry built");
	}
});

runSuite("limit validation runs before reasoning validation", () => {
	const result = parseCloudBrainDraft(
		baseInput({
			cloudContextWindowInput: "1",
			reasoningEffortsDirty: true,
			reasoningEffortsDraft: [],
		}),
	);
	assert(!result.ok, "invalid draft");
	if (!result.ok) {
		assert(result.error.startsWith("上下文窗口需为"), "ctx error reported first");
	}
});

runSuite("reasoning edit without a chosen model is rejected instead of dropped", () => {
	const result = parseCloudBrainDraft(
		baseInput({
			reasoningEffortsDirty: true,
			reasoningEffortsDraft: [{ level: "high", wire: "high" }],
		}),
	);
	assert(!result.ok, "dirty reasoning without a model rejected");
	if (!result.ok) {
		assertEqual(result.error, "请先选择或填写模型后再配置推理等级", "missing model error");
	}
});

runSuite(
	"resolveActivationEffort prefers the draft, keeps the stored effort, else defaults off",
	() => {
		const fresh = {
			providers: [],
			modelGroups: [
				{
					id: "gw",
					models: [
						{
							id: "m1",
							name: "Model One",
							reasoning: {
								efforts: [
									{ id: "off", name: "Off" },
									{ id: "low", name: "Low" },
									{ id: "high", name: "High" },
								],
							},
						},
						{ id: "m2", name: "Model Two" },
					],
				},
			],
		};
		assertEqual(
			resolveActivationEffort(fresh, "gw", "m1", "m1", "high", "low"),
			"high",
			"draft effort present in fresh catalog efforts is sent and beats the stored effort",
		);
		assertEqual(
			resolveActivationEffort(fresh, "gw", "m1", "m1", "off", "high"),
			"off",
			"explicit off draft turns thinking off",
		);
		assertEqual(
			resolveActivationEffort(fresh, "gw", "m1", "m1", "max", undefined),
			undefined,
			"stale draft whose level was just removed is omitted",
		);
		assertEqual(
			resolveActivationEffort(fresh, "gw", "m1", "m1", null, "high"),
			"high",
			"untouched form keeps the effort stored on the default model",
		);
		assertEqual(
			resolveActivationEffort(fresh, "gw", "m1", "m1", null, "max"),
			"off",
			"invalid stored effort falls back to off when the catalog offers it",
		);
		assertEqual(
			resolveActivationEffort(fresh, "gw", "m1", "m1", null, undefined),
			"off",
			"untouched form without a stored effort defaults to off",
		);
		assertEqual(
			resolveActivationEffort(fresh, "gw", "m1", "m1", null, "off"),
			"off",
			"stored off effort is kept as is",
		);
		assertEqual(
			resolveActivationEffort(fresh, "gw", "m2", "m1", "high", undefined),
			undefined,
			"fallback activation of another model carries no effort",
		);
		assertEqual(
			resolveActivationEffort(fresh, "gw", "m2", "m2", "high", undefined),
			undefined,
			"model without reasoning metadata carries no effort",
		);
		const noOff = {
			providers: [
				{
					id: "gw",
					models: [
						{
							id: "m1",
							name: "Model One",
							reasoning: {
								efforts: [
									{ id: "low", name: "Low" },
									{ id: "medium", name: "Medium" },
								],
								defaultEffort: "medium",
							},
						},
					],
				},
			],
			modelGroups: [],
		};
		assertEqual(
			resolveActivationEffort(noOff, "gw", "m1", "m1", null, undefined),
			undefined,
			"catalog without off and no stored effort sends nothing instead of the catalog default",
		);
		assertEqual(
			resolveActivationEffort(noOff, "gw", "m1", "m1", null, "low"),
			"low",
			"catalog without off still keeps a stored effort",
		);
		assertEqual(
			resolveActivationEffort(noOff, "gw", "m1", "m1", "medium", undefined),
			"medium",
			"provider models are used when the catalog group is absent and the chosen draft is sent",
		);
		assertEqual(
			resolveActivationEffort(noOff, "gw", "m1", "m1", "off", "low"),
			undefined,
			"off draft is omitted when the catalog no longer offers off",
		);
		assertEqual(
			resolveActivationEffort(noOff, "gw", "m1", "m1", "max", undefined),
			undefined,
			"stale draft is omitted on a catalog without off",
		);
		assertEqual(
			resolveActivationEffort(noOff, "gw", "m1", "m1", null, "max"),
			undefined,
			"invalid stored effort is omitted on a catalog without off",
		);
	},
);

console.log(`PASS: player/src/components/cloudBrainDraft.test.ts (${passed} test suites passed)`);
