import type {
	BrainBenchmarkResult,
	DSHProviderView,
	DSHProvidersResponse,
	ModelView,
	SensoryConfigView,
	SensorySlot,
} from "@muxiaokui/shared";
import {
	LOCAL_PROVIDER_ID,
	computeSensorySlotDotClass,
	formatContextK,
	friendlyProviderName,
	resolveDisplayedLocalBenchmark,
	resolveInitialCloudProviderId,
	sortCloudProviders,
} from "./modelHubTypes.ts";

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

function makeProvider(overrides: Partial<DSHProviderView> & { id: string }): DSHProviderView {
	return {
		displayName: overrides.id,
		settingsNs: "llm-pi-ai",
		settingsPath: [],
		custom: false,
		configured: false,
		hasApiKey: false,
		routable: true,
		models: [],
		...overrides,
	};
}

function makeModel(
	overrides: Partial<ModelView> & { id: string; slot: ModelView["slot"] },
): ModelView {
	return {
		name: overrides.id,
		version: "1.0",
		description: "test model",
		sizeHintMb: 500,
		hardwareTag: "cpu",
		recommended: false,
		status: "ready",
		download: {
			active: false,
			percent: 0,
			bytesDownloaded: 0,
			totalBytes: 0,
			bytesPerSec: 0,
		},
		...overrides,
	};
}

runSuite("formatContextK formats context window tokens accurately", () => {
	assertEqual(formatContextK(undefined), "默认", "undefined");
	assertEqual(formatContextK(0), "默认", "zero");
	assertEqual(formatContextK(16384), "16K", "exact K");
	assertEqual(formatContextK(1536), "1.5K", "fractional K");
});

runSuite("sortCloudProviders prioritizes keyed, popular, configured and filters local-llm", () => {
	const snap: DSHProvidersResponse = {
		ready: true,
		modelGroups: [],
		providers: [
			makeProvider({ id: LOCAL_PROVIDER_ID }),
			makeProvider({ id: "zzz-other" }),
			makeProvider({ id: "configured-custom", configured: true }),
			makeProvider({ id: "openai" }),
			makeProvider({ id: "deepseek-official" }),
			makeProvider({ id: "custom-keyed", hasApiKey: true }),
		],
	};
	const sorted = sortCloudProviders(snap);
	assertJsonEqual(
		sorted.map((p) => p.id),
		["custom-keyed", "deepseek-official", "openai", "configured-custom", "zzz-other"],
		"provider sort order",
	);
	assertEqual(friendlyProviderName(sorted[1]), "DeepSeek 官方（推荐）", "friendly label");
});

runSuite(
	"resolveInitialCloudProviderId follows preference, previous, default, keyed, fallback",
	() => {
		const snap: DSHProvidersResponse = {
			ready: true,
			modelGroups: [],
			defaultModel: { provider: "openai", model: "gpt-4o" },
			providers: [
				makeProvider({ id: LOCAL_PROVIDER_ID }),
				makeProvider({ id: "deepseek-official" }),
				makeProvider({ id: "openai" }),
				makeProvider({ id: "anthropic", hasApiKey: true }),
			],
		};
		assertEqual(resolveInitialCloudProviderId(snap, "", "anthropic"), "anthropic", "preferred");
		assertEqual(
			resolveInitialCloudProviderId(snap, "deepseek-official"),
			"deepseek-official",
			"previous",
		);
		assertEqual(resolveInitialCloudProviderId(snap, "non-existent"), "openai", "defaultModel");

		const localDefaultSnap: DSHProvidersResponse = {
			...snap,
			defaultModel: { provider: LOCAL_PROVIDER_ID, model: "qwen" },
		};
		assertEqual(resolveInitialCloudProviderId(localDefaultSnap, ""), "anthropic", "keyed fallback");
	},
);

runSuite("computeSensorySlotDotClass reflects disabled and configured API states", () => {
	const configs = new Map<SensorySlot, SensoryConfigView>([
		[
			"stt",
			{
				slot: "stt",
				mode: "disabled",
				providerId: "",
				endpoint: "",
				model: "",
				hasApiKey: false,
			},
		],
		[
			"tts",
			{
				slot: "tts",
				mode: "api",
				providerId: "",
				endpoint: "https://tts.example",
				model: "",
				hasApiKey: true,
			},
		],
	]);
	assertEqual(
		computeSensorySlotDotClass({
			slot: "stt",
			configBySlot: configs,
			models: [],
			env: null,
		}),
		"bg-neutral-400",
		"disabled stt dot",
	);
	assertEqual(
		computeSensorySlotDotClass({
			slot: "tts",
			configBySlot: configs,
			models: [],
			env: null,
		}),
		"bg-sky-400",
		"api tts dot",
	);
});

runSuite("resolveDisplayedLocalBenchmark hides stale benchmark when local model not ready", () => {
	const bench: BrainBenchmarkResult = {
		ok: true,
		mode: "local",
		provider: LOCAL_PROVIDER_ID,
		model: "qwen-4b",
		summary: "420ms",
		ttftMs: 420,
		totalMs: 900,
		tokensPerSec: 32,
		outputTokens: 16,
		rating: "optimal",
		ratingLabel: "极快",
		testedAt: "2026-12-24T00:00:00Z",
	};
	assertEqual(
		resolveDisplayedLocalBenchmark({
			latestBenchmark: bench,
			isLocalBrainSelected: true,
			defaultModelId: "qwen-4b",
			benchmarks: { "local-llm/qwen-4b": bench },
			localLlmModels: [makeModel({ id: "qwen-4b", slot: "llm", status: "not_installed" })],
		}),
		null,
		"not_installed hides benchmark",
	);
	assertJsonEqual(
		resolveDisplayedLocalBenchmark({
			latestBenchmark: null,
			isLocalBrainSelected: true,
			defaultModelId: "qwen-4b",
			benchmarks: { "local-llm/qwen-4b": bench },
			localLlmModels: [makeModel({ id: "qwen-4b", slot: "llm", status: "ready" })],
		}),
		bench,
		"ready model shows benchmark",
	);
});

console.log(
	`# PASS: player/src/components/model-hub/modelHubTypes.test.ts (${passed} test suites passed)`,
);
