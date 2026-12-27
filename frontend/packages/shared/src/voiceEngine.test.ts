import type { ModelView, SensoryConfigView } from "./protocol.ts";
import {
	deriveTtsEngineGate,
	formatBuiltinTtsSpeakerLabel,
	resolveActiveBuiltinTtsSpeaker,
} from "./voiceEngine.ts";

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

function makeModel(overrides: Partial<ModelView> & { id: string }): ModelView {
	return {
		slot: "tts",
		name: overrides.id,
		version: "1.0.0",
		description: "",
		sizeHintMb: 0,
		hardwareTag: "",
		status: "not_installed",
		download: { active: false, bytesDownloaded: 0, totalBytes: 0, percent: 0 },
		...overrides,
	};
}

function makeConfig(overrides: Partial<SensoryConfigView>): SensoryConfigView {
	return {
		slot: "tts",
		mode: "local",
		providerId: "",
		endpoint: "",
		model: "",
		voice: "",
		hasApiKey: false,
		...overrides,
	};
}

function testDeriveTtsEngineGate(): void {
	const base = makeModel({ id: "qwen3-tts-0.6b-base", status: "ready" });
	const custom = makeModel({
		id: "local-tts-custom_voice",
		status: "ready",
		speakers: ["muxiaokui_calm", "muxiaokui_lively"],
	});
	const downloading = makeModel({ id: "qwen3-tts-1.7b-base", status: "downloading" });
	const models = [base, custom, downloading];

	const noConfig = deriveTtsEngineGate(models, null);
	assert(!noConfig.canSynthesize, "null config must block synthesis");
	assert(noConfig.synthBlockedReason.includes("检测"), "null config should explain probing");

	const disabled = deriveTtsEngineGate(
		models,
		makeConfig({ mode: "disabled", providerId: custom.id }),
	);
	assert(!disabled.canSynthesize, "disabled mode must block synthesis");
	assertEqual(disabled.speakers.length, 0, "disabled mode exposes no speakers");

	const noProvider = deriveTtsEngineGate(models, makeConfig({ mode: "local", providerId: " " }));
	assert(!noProvider.canSynthesize, "local mode without providerId must block synthesis");
	assert(
		noProvider.synthBlockedReason.includes("左侧「语音模型」"),
		"local mode without providerId should point at the 语音模型 submenu",
	);

	const notReady = deriveTtsEngineGate(
		models,
		makeConfig({ mode: "local", providerId: downloading.id }),
	);
	assert(!notReady.canSynthesize, "selected model that is not ready must block synthesis");
	assertEqual(notReady.selectedModel, null, "not-ready model is not selectable");
	assertEqual(
		notReady.synthBlockedReason,
		"左侧「语音模型」中选用的模型未下载或已删除，请下载就绪后再合成配音",
		"not-ready model reason should explain the model still needs downloading",
	);

	const baseReady = deriveTtsEngineGate(models, makeConfig({ mode: "local", providerId: base.id }));
	assert(baseReady.canSynthesize, "ready Base model allows synthesis");
	assertEqual(baseReady.speakers.length, 0, "Base model has no speakers");

	const customReady = deriveTtsEngineGate(
		models,
		makeConfig({ mode: "local", providerId: custom.id }),
	);
	assert(customReady.canSynthesize, "ready custom_voice model allows synthesis");
	assertEqual(
		JSON.stringify(customReady.speakers),
		JSON.stringify(["muxiaokui_calm", "muxiaokui_lively"]),
		"custom_voice speakers must be exposed by raw model names without style labels",
	);

	const apiNoEndpoint = deriveTtsEngineGate(models, makeConfig({ mode: "api", endpoint: "  " }));
	assert(!apiNoEndpoint.canSynthesize, "API mode without endpoint must block synthesis");
	assert(
		apiNoEndpoint.synthBlockedReason.includes("API 地址"),
		"API mode without endpoint should explain missing endpoint",
	);

	const apiReady = deriveTtsEngineGate(
		models,
		makeConfig({ mode: "api", providerId: "custom", endpoint: "https://example.test/v1" }),
	);
	assert(apiReady.canSynthesize, "API mode with endpoint allows synthesis");
}

function testBuiltinSpeakerResolutionAndLabels(): void {
	const officialSpeakers = ["serena", "vivian", "ono_anna", "aiden"];
	assertEqual(
		resolveActiveBuiltinTtsSpeaker(officialSpeakers, ""),
		"serena",
		"empty configured voice should default to serena",
	);
	assertEqual(
		resolveActiveBuiltinTtsSpeaker(officialSpeakers, "VIVIAN"),
		"vivian",
		"case-insensitive speaker match should resolve canonical id",
	);
	assertEqual(
		resolveActiveBuiltinTtsSpeaker(["muxiaokui"], "unknown"),
		"muxiaokui",
		"single fine-tuned speaker falls back to first entry",
	);
	assert(
		formatBuiltinTtsSpeakerLabel("serena").includes("Serena"),
		"serena should have friendly Chinese label",
	);
	assertEqual(
		formatBuiltinTtsSpeakerLabel("muxiaokui"),
		"muxiaokui",
		"custom speaker id stays verbatim",
	);
}

testDeriveTtsEngineGate();
testBuiltinSpeakerResolutionAndLabels();
console.log("voiceEngine.test.ts passed");
