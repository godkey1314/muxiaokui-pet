import {
	type CompanionCapabilitiesInput,
	resolveCompanionCapabilities,
} from "./companionCapabilities.ts";
import {
	DEFAULT_COMPANION_FEATURES,
	type EnvReport,
	type RuntimeBootstrapStatus,
} from "./protocol.ts";
import {
	CHAT_RUNTIME_IDS,
	RUNTIME_IDS,
	getRequiredRuntimeIdsForFeatures,
} from "./runtimeBootstrap.ts";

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

const readyDsh = {
	state: "ready" as const,
	profile: "companion",
	profileReady: true,
	plugins: [],
	heartbeatEnabled: false,
	localLlm: { state: "stopped" as const, phase: "stopped" as const },
};

const idleBootstrap: RuntimeBootstrapStatus = { active: false, steps: [] };

function makeEnv(missingIds: readonly string[] = []): EnvReport {
	return {
		os: "windows",
		arch: "amd64",
		cpuName: "Ryzen 9",
		cpuCores: 16,
		ramGb: 32,
		gpus: [],
		runtimeDir: ".runtime",
		modelsDir: "models",
		modelsDiskFreeGb: 200,
		runtimes: [
			RUNTIME_IDS.node,
			RUNTIME_IDS.dsh,
			RUNTIME_IDS.llama,
			RUNTIME_IDS.uv,
			RUNTIME_IDS.python,
			RUNTIME_IDS.ffmpeg,
			RUNTIME_IDS.smartTurn,
			RUNTIME_IDS.voiceSttEnv,
			RUNTIME_IDS.voiceTtsEnv,
		].map((id) => ({
			id,
			name: id,
			ready: !missingIds.includes(id),
			version: "1.0.0",
			path: `.runtime/${id}`,
			isolated: true,
			requiredFor: "companion",
		})),
		recommendations: [],
		warnings: [],
	};
}

function baseInput(overrides?: Partial<CompanionCapabilitiesInput>): CompanionCapabilitiesInput {
	return {
		features: DEFAULT_COMPANION_FEATURES,
		featureWriteInFlight: false,
		voiceCallTransitioning: false,
		env: makeEnv(),
		bootstrap: idleBootstrap,
		dshStatus: readyDsh,
		voiceRuntimeStatus: {
			state: "stopped",
			tts: { state: "stopped" },
			stt: { state: "stopped" },
		},
		sensory: {
			sttMode: "local",
			ttsMode: "local",
			sttReady: false,
			ttsReady: false,
			loaded: true,
		},
		...overrides,
	};
}

const speakOnly = { aiChatEnabled: true, voiceSpeakEnabled: true, voiceCallEnabled: false };
const callOnly = { aiChatEnabled: true, voiceSpeakEnabled: false, voiceCallEnabled: true };
const allOn = { aiChatEnabled: true, voiceSpeakEnabled: true, voiceCallEnabled: true };

function testVoiceSpeakDecoupledFromLocalModel(): void {
	// Missing local TTS weights must NOT turn the switch into needs_model.
	const lazy = resolveCompanionCapabilities(
		baseInput({
			features: speakOnly,
			sensory: { sttMode: "local", ttsMode: "local", sttReady: false, ttsReady: false },
		}),
	);
	assertEqual(lazy.voiceSpeak.stage, "ready", "stopped local TTS with ready env -> lazy ready");
	assertEqual(lazy.voiceSpeak.canUse, true, "lazy TTS is usable (started on demand)");
	assertEqual(lazy.voiceSpeak.statusText, "语音播报已开启，桌宠说话时按需启动", "lazy TTS wording");
	assertEqual(lazy.locks.voiceSpeak.locked, false, "lazy TTS does not lock switch");

	// Engine already warm with missing weights still reports ready wording.
	const ready = resolveCompanionCapabilities(
		baseInput({
			features: speakOnly,
			voiceRuntimeStatus: { state: "ready", tts: { state: "ready" }, stt: { state: "stopped" } },
		}),
	);
	assertEqual(ready.voiceSpeak.stage, "ready", "ready local TTS stage");
	assertEqual(ready.voiceSpeak.canUse, true, "ready local TTS usable");
	assertEqual(ready.voiceSpeak.statusText, "本地语音播报已就绪", "ready local TTS wording");

	// Missing TTS env keeps the needs_env gate; active voice-tts bootstrap reports installing_env.
	const missingEnv = resolveCompanionCapabilities(
		baseInput({ features: speakOnly, env: makeEnv([RUNTIME_IDS.voiceTtsEnv]) }),
	);
	assertEqual(missingEnv.voiceSpeak.stage, "needs_env", "missing TTS env -> needs_env");
	assertEqual(
		missingEnv.voiceSpeak.statusText,
		"需安装本地语音合成环境（请在桌宠端「模型与环境 → 语音合成」安装）",
		"missing TTS env wording points to model/env panel",
	);
	assertEqual(missingEnv.locks.voiceSpeak.locked, false, "needs_env keeps the switch unlocked");

	// Only the TTS env matters for voiceSpeak; a missing STT env never blocks it.
	const sttMissing = resolveCompanionCapabilities(
		baseInput({ features: speakOnly, env: makeEnv([RUNTIME_IDS.voiceSttEnv]) }),
	);
	assertEqual(sttMissing.voiceSpeak.stage, "ready", "missing STT env does not affect voiceSpeak");
	assertEqual(sttMissing.voiceSpeak.canUse, true, "voiceSpeak usable when only STT env missing");

	const installing = resolveCompanionCapabilities(
		baseInput({
			features: speakOnly,
			env: makeEnv([RUNTIME_IDS.voiceTtsEnv]),
			bootstrap: {
				active: true,
				scope: "voice-tts",
				steps: [{ id: RUNTIME_IDS.voiceTtsEnv, name: "tts-env", status: "running", percent: 10 }],
			},
		}),
	);
	assertEqual(
		installing.voiceSpeak.stage,
		"installing_env",
		"voice-tts bootstrap -> installing_env",
	);
	assertEqual(
		installing.voiceSpeak.statusText,
		"本地语音合成环境安装中…",
		"installing env wording",
	);

	// A voice-stt bootstrap must not report TTS as installing even though TTS step is pending.
	const sttInstallingOnly = resolveCompanionCapabilities(
		baseInput({
			features: speakOnly,
			env: makeEnv([RUNTIME_IDS.voiceTtsEnv]),
			bootstrap: {
				active: true,
				scope: "voice-stt",
				steps: [
					{ id: RUNTIME_IDS.voiceSttEnv, name: "stt-env", status: "running", percent: 20 },
					{ id: RUNTIME_IDS.voiceTtsEnv, name: "tts-env", status: "pending", percent: 0 },
				],
			},
		}),
	);
	assertEqual(
		sttInstallingOnly.voiceSpeak.stage,
		"needs_env",
		"voice-stt scope does not fake TTS installing_env",
	);

	// Unknown env (not probed yet) reports detection instead of a fake ready/needs_model state.
	const unknownEnv = resolveCompanionCapabilities(baseInput({ features: speakOnly, env: null }));
	assertEqual(unknownEnv.voiceSpeak.stage, "starting", "unknown env -> starting");
	assertEqual(unknownEnv.voiceSpeak.statusText, "正在检测本地语音合成环境…", "unknown env wording");

	// Unfetched runtime status (null) must not claim lazy-ready before the engine state is known.
	const speakRuntimeUnknown = resolveCompanionCapabilities(
		baseInput({ features: speakOnly, voiceRuntimeStatus: null }),
	);
	assertEqual(speakRuntimeUnknown.voiceSpeak.stage, "starting", "null runtime status -> starting");
	assertEqual(speakRuntimeUnknown.voiceSpeak.canUse, false, "null runtime status not usable yet");
	assertEqual(
		speakRuntimeUnknown.voiceSpeak.statusText,
		"正在检测语音引擎状态…",
		"null runtime status wording",
	);

	// Engine errors still surface as error state with detail.
	const failed = resolveCompanionCapabilities(
		baseInput({
			features: speakOnly,
			voiceRuntimeStatus: {
				state: "error",
				tts: { state: "error", error: "显存不足" },
				stt: { state: "stopped" },
			},
		}),
	);
	assertEqual(failed.voiceSpeak.stage, "error", "tts error -> error stage");
	assertEqual(failed.voiceSpeak.statusText, "显存不足", "tts error detail surfaced");

	// Config-mode branches (disabled / api) are config concerns and stay as-is.
	const disabled = resolveCompanionCapabilities(
		baseInput({
			features: speakOnly,
			sensory: { sttMode: "local", ttsMode: "disabled", sttReady: false, ttsReady: false },
		}),
	);
	assertEqual(disabled.voiceSpeak.stage, "needs_model", "disabled tts mode keeps config gate");

	const apiMissing = resolveCompanionCapabilities(
		baseInput({
			features: speakOnly,
			sensory: { sttMode: "local", ttsMode: "api", sttReady: false, ttsReady: false },
		}),
	);
	assertEqual(apiMissing.voiceSpeak.stage, "needs_model", "api tts without endpoint blocked");
	assertEqual(
		apiMissing.voiceSpeak.statusText,
		"请先配置语音合成 API 地址",
		"api tts missing endpoint wording",
	);

	const apiReady = resolveCompanionCapabilities(
		baseInput({
			features: speakOnly,
			env: makeEnv([RUNTIME_IDS.voiceTtsEnv]),
			sensory: { sttMode: "local", ttsMode: "api", sttReady: false, ttsReady: true },
		}),
	);
	assertEqual(apiReady.voiceSpeak.stage, "ready", "api tts ready without local env");
	assertEqual(apiReady.voiceSpeak.statusText, "云端语音播报已就绪", "api tts ready wording");

	const apiWhileVoiceBootstrap = resolveCompanionCapabilities(
		baseInput({
			features: speakOnly,
			env: makeEnv([RUNTIME_IDS.voiceTtsEnv]),
			bootstrap: {
				active: true,
				scope: "voice-tts",
				steps: [{ id: RUNTIME_IDS.voiceTtsEnv, name: "tts-env", status: "running", percent: 30 }],
			},
			sensory: { sttMode: "local", ttsMode: "api", sttReady: false, ttsReady: true },
		}),
	);
	assertEqual(
		apiWhileVoiceBootstrap.voiceSpeak.stage,
		"ready",
		"api tts stays ready even while a voice bootstrap runs",
	);
}

function testVoiceCallDecoupledFromLocalModel(): void {
	// Missing STT weights with a ready env: lazy ready, never needs_model.
	const lazy = resolveCompanionCapabilities(
		baseInput({
			features: callOnly,
			sensory: { sttMode: "local", ttsMode: "local", sttReady: false, ttsReady: false },
		}),
	);
	assertEqual(lazy.voiceCall.stage, "ready", "stopped local STT with ready env -> lazy ready");
	assertEqual(lazy.voiceCall.canUse, true, "lazy voice call usable (judged at call time)");
	assertEqual(lazy.voiceCall.statusText, "语音通话已开启，随时开口", "lazy voice call wording");

	const callRuntimeUnknown = resolveCompanionCapabilities(
		baseInput({ features: callOnly, voiceRuntimeStatus: null }),
	);
	assertEqual(callRuntimeUnknown.voiceCall.stage, "starting", "null runtime status -> starting");
	assertEqual(callRuntimeUnknown.voiceCall.canUse, false, "null runtime status not usable yet");
	assertEqual(
		callRuntimeUnknown.voiceCall.statusText,
		"正在检测语音引擎状态…",
		"null runtime status wording",
	);

	const warm = resolveCompanionCapabilities(
		baseInput({
			features: callOnly,
			voiceRuntimeStatus: { state: "ready", tts: { state: "stopped" }, stt: { state: "ready" } },
		}),
	);
	assertEqual(warm.voiceCall.stage, "ready", "ready local STT stage");
	assertEqual(warm.voiceCall.canUse, true, "ready local STT usable");
	assertEqual(warm.voiceCall.statusText, "语音通话已就绪，随时开口", "ready voice call wording");

	const missingEnv = resolveCompanionCapabilities(
		baseInput({ features: callOnly, env: makeEnv([RUNTIME_IDS.voiceSttEnv]) }),
	);
	assertEqual(missingEnv.voiceCall.stage, "needs_env", "missing STT env -> needs_env");
	assertEqual(missingEnv.voiceCall.canUse, false, "missing STT env blocks mic");
	assertEqual(missingEnv.locks.voiceCall.locked, false, "needs_env does not lock the switch");
	assertEqual(
		missingEnv.voiceCall.statusText,
		"需安装本地语音识别环境（请在桌宠端「模型与环境 → 语音识别」安装）",
		"missing STT env wording points to model/env panel",
	);

	// Install prerequisites like python/uv are not runtime gates; missing TTS env never blocks voiceCall.
	const prereqOnlyMissing = resolveCompanionCapabilities(
		baseInput({
			features: callOnly,
			env: makeEnv([RUNTIME_IDS.python, RUNTIME_IDS.voiceTtsEnv]),
		}),
	);
	assertEqual(
		prereqOnlyMissing.voiceCall.stage,
		"ready",
		"missing python/TTS env does not block voiceCall when STT env is ready",
	);

	const installing = resolveCompanionCapabilities(
		baseInput({
			features: callOnly,
			env: makeEnv([RUNTIME_IDS.voiceSttEnv]),
			bootstrap: {
				active: true,
				scope: "voice-stt",
				steps: [
					{ id: RUNTIME_IDS.python, name: "python", status: "skipped", percent: 100 },
					{ id: RUNTIME_IDS.voiceSttEnv, name: "stt-env", status: "running", percent: 20 },
				],
			},
		}),
	);
	assertEqual(
		installing.voiceCall.stage,
		"installing_env",
		"voice-stt bootstrap -> installing_env",
	);
	assertEqual(
		installing.voiceCall.statusText,
		"本地语音识别环境安装中，装好后自动接入语音",
		"installing STT env wording",
	);

	const failed = resolveCompanionCapabilities(
		baseInput({
			features: callOnly,
			voiceRuntimeStatus: {
				state: "error",
				tts: { state: "stopped" },
				stt: { state: "error", error: "识别进程崩溃" },
			},
		}),
	);
	assertEqual(failed.voiceCall.stage, "error", "stt error -> error stage");
	assertEqual(failed.voiceCall.statusText, "识别进程崩溃", "stt error detail surfaced");

	// AI brain readiness never propagates into voice call: the mic link stays usable by its own
	// STT readiness, and the wording hints that AI replies still wait for「AI 对话」.
	const brainStarting = resolveCompanionCapabilities(
		baseInput({
			features: callOnly,
			dshStatus: { ...readyDsh, state: "starting" },
		}),
	);
	assertEqual(brainStarting.aiChat.stage, "starting", "starting brain still marks aiChat starting");
	assertEqual(brainStarting.voiceCall.stage, "ready", "starting brain does not block voice call");
	assertEqual(brainStarting.voiceCall.canUse, true, "starting brain keeps voice call usable");
	assertEqual(
		brainStarting.voiceCall.statusText,
		"语音输入已就绪 · 等待「AI 对话」就绪",
		"voice call hints AI chat not ready yet",
	);

	// 「语音通话」on with「AI 对话」off: the voice-input link is fully ready on its own.
	const callWithoutAi = resolveCompanionCapabilities(
		baseInput({
			features: { aiChatEnabled: false, voiceSpeakEnabled: false, voiceCallEnabled: true },
		}),
	);
	assertEqual(callWithoutAi.aiChat.stage, "off", "aiChat stays off while voiceCall is on");
	assertEqual(callWithoutAi.voiceCall.stage, "ready", "voiceCall ready without aiChat");
	assertEqual(callWithoutAi.voiceCall.canUse, true, "voiceCall usable without aiChat");
	assertEqual(
		callWithoutAi.voiceCall.statusText,
		"语音输入已就绪 · 开启「AI 对话」后才会回复",
		"voiceCall-only hints enabling AI chat for replies",
	);

	// Warm local STT without「AI 对话」keeps the same hint wording.
	const callWithoutAiWarm = resolveCompanionCapabilities(
		baseInput({
			features: { aiChatEnabled: false, voiceSpeakEnabled: false, voiceCallEnabled: true },
			voiceRuntimeStatus: { state: "ready", tts: { state: "stopped" }, stt: { state: "ready" } },
		}),
	);
	assertEqual(
		callWithoutAiWarm.voiceCall.statusText,
		"语音输入已就绪 · 开启「AI 对话」后才会回复",
		"warm voiceCall-only keeps the hint wording",
	);

	const apiReady = resolveCompanionCapabilities(
		baseInput({
			features: allOn,
			env: makeEnv([
				RUNTIME_IDS.voiceSttEnv,
				RUNTIME_IDS.voiceTtsEnv,
				RUNTIME_IDS.uv,
				RUNTIME_IDS.python,
			]),
			sensory: { sttMode: "api", ttsMode: "api", sttReady: true, ttsReady: true },
		}),
	);
	assertEqual(apiReady.voiceCall.stage, "ready", "api stt ready without local env");
	assertEqual(apiReady.voiceCall.canUse, true, "api stt usable without local env");
	assertEqual(
		apiReady.voiceCall.statusText,
		"云端语音通话已就绪，随时开口",
		"api stt ready wording",
	);
}

function testAiChatUnchanged(): void {
	const off = resolveCompanionCapabilities(baseInput());
	assertEqual(off.aiChat.stage, "off", "disabled aiChat stays off");
	assertEqual(off.voiceSpeak.stage, "off", "disabled voiceSpeak stays off");
	assertEqual(off.voiceCall.stage, "off", "disabled voiceCall stays off");

	const ready = resolveCompanionCapabilities(
		baseInput({
			features: { aiChatEnabled: true, voiceSpeakEnabled: false, voiceCallEnabled: false },
		}),
	);
	assertEqual(ready.aiChat.stage, "ready", "chat env ready -> aiChat ready");
	assertEqual(ready.aiChat.canUse, true, "chat env ready -> aiChat usable");

	// Text chat still asks for a brain (model or API key) — that is a call-time chat configuration concern.
	const noBrain = resolveCompanionCapabilities(
		baseInput({
			features: { aiChatEnabled: true, voiceSpeakEnabled: false, voiceCallEnabled: false },
			needsBrainSetup: true,
		}),
	);
	assertEqual(noBrain.aiChat.stage, "needs_model", "needsBrainSetup keeps aiChat needs_model");
	assertEqual(noBrain.aiChat.canUse, false, "needsBrainSetup blocks aiChat");

	const chatBootstrap = resolveCompanionCapabilities(
		baseInput({
			features: allOn,
			env: makeEnv([RUNTIME_IDS.node, RUNTIME_IDS.dsh]),
			bootstrap: {
				active: true,
				scope: "chat",
				steps: [
					{ id: RUNTIME_IDS.node, name: "node", status: "running", percent: 30 },
					{ id: RUNTIME_IDS.dsh, name: "dsh", status: "pending", percent: 0 },
				],
			},
		}),
	);
	assertEqual(chatBootstrap.aiChat.stage, "installing_env", "chat bootstrap blocks aiChat");
	assertEqual(
		chatBootstrap.voiceSpeak.stage,
		"ready",
		"chat-only bootstrap never fakes voice env installation",
	);
	assertEqual(
		chatBootstrap.voiceSpeak.statusText,
		"语音播报已开启，桌宠说话时按需启动",
		"voice speak stays lazy ready while chat env installs",
	);
	assertEqual(
		chatBootstrap.voiceCall.stage,
		"ready",
		"chat bootstrap never propagates into voice call",
	);
	assertEqual(
		chatBootstrap.voiceCall.statusText,
		"语音输入已就绪 · 等待「AI 对话」就绪",
		"voice call hints AI chat still installing",
	);

	// Write-in-flight while toggling only locks the touched switch.
	const writing = resolveCompanionCapabilities(
		baseInput({
			features: allOn,
			featureWriteInFlight: true,
			writingFeatures: ["voiceSpeak"],
		}),
	);
	assertEqual(writing.locks.voiceSpeak.locked, true, "writing voiceSpeak locks voiceSpeak");
	assertEqual(writing.locks.voiceCall.locked, false, "writing voiceSpeak does not lock voiceCall");
	assertEqual(writing.locks.aiChat.locked, false, "writing voiceSpeak does not lock aiChat");
	assertEqual(writing.voiceSpeak.statusText, "正在同步功能开关…", "writing voiceSpeak wording");
}

function testRoleSpecificRuntimeNeeds(): void {
	const voiceOn = {
		...DEFAULT_COMPANION_FEATURES,
		voiceSpeakEnabled: true,
		voiceCallEnabled: true,
	};
	const ttsOnly = { ...DEFAULT_COMPANION_FEATURES, voiceSpeakEnabled: true };
	const callOnly = { ...DEFAULT_COMPANION_FEATURES, voiceCallEnabled: true };
	const chatOnly = { ...DEFAULT_COMPANION_FEATURES, aiChatEnabled: true };

	// Missing sensory snapshot falls back to local semantics (conservative default).
	const localIds = getRequiredRuntimeIdsForFeatures(voiceOn, null);
	assert(localIds.includes(RUNTIME_IDS.voiceTtsEnv), "local default requires TTS env");
	assert(localIds.includes(RUNTIME_IDS.voiceSttEnv), "local default requires STT env");
	assert(
		!localIds.includes(RUNTIME_IDS.uv) &&
			!localIds.includes(RUNTIME_IDS.python) &&
			!localIds.includes(RUNTIME_IDS.ffmpeg),
		"install prerequisites are not capability runtime requirements",
	);
	assert(
		(localIds as readonly string[]).every(
			(id) =>
				CHAT_RUNTIME_IDS.includes(id as never) ||
				id === RUNTIME_IDS.voiceTtsEnv ||
				id === RUNTIME_IDS.voiceSttEnv,
		),
		"voice keys require only chat runtimes plus role envs",
	);

	const mixed = { sttMode: "api" as const, ttsMode: "local" as const };
	const mixedIds = getRequiredRuntimeIdsForFeatures(voiceOn, mixed);
	assert(mixedIds.includes(RUNTIME_IDS.voiceTtsEnv), "local tts requires TTS env");
	assert(!mixedIds.includes(RUNTIME_IDS.voiceSttEnv), "API stt exempts STT env");
	assert(
		!mixedIds.includes(RUNTIME_IDS.node),
		"voice switches without AI chat require no chat runtimes",
	);

	const callApiIds = getRequiredRuntimeIdsForFeatures(callOnly, mixed);
	assertEqual(
		callApiIds.length,
		0,
		"API stt voiceCall requires no local voice env or chat runtimes",
	);

	const voiceWithChat = { ...voiceOn, aiChatEnabled: true };
	const voiceWithChatIds = getRequiredRuntimeIdsForFeatures(voiceWithChat, mixed);
	assert(voiceWithChatIds.includes(RUNTIME_IDS.node), "AI chat brings chat runtime requirement");
	assert(voiceWithChatIds.includes(RUNTIME_IDS.voiceTtsEnv), "mixed local tts keeps TTS env");
	assert(!voiceWithChatIds.includes(RUNTIME_IDS.voiceSttEnv), "API stt still exempts STT env");

	const allApi = { sttMode: "api" as const, ttsMode: "api" as const };
	assertEqual(
		getRequiredRuntimeIdsForFeatures(voiceOn, allApi).length,
		0,
		"voice switches without AI chat need zero runtimes on API slots",
	);
	assertEqual(
		getRequiredRuntimeIdsForFeatures(voiceWithChat, allApi).join(","),
		CHAT_RUNTIME_IDS.join(","),
		"AI chat on API slots needs only chat runtime ids",
	);
	const disabled = { sttMode: "disabled" as const, ttsMode: "disabled" as const };
	assertEqual(
		getRequiredRuntimeIdsForFeatures(voiceOn, disabled).length,
		0,
		"voice switches without AI chat need zero runtimes on disabled slots",
	);
	assertEqual(
		getRequiredRuntimeIdsForFeatures(ttsOnly, allApi).length,
		0,
		"tts-only on API slot requires zero local runtimes",
	);
	assertEqual(
		getRequiredRuntimeIdsForFeatures(ttsOnly, mixed).join(","),
		RUNTIME_IDS.voiceTtsEnv,
		"tts-only with local tts requires only TTS env",
	);
	assertEqual(
		getRequiredRuntimeIdsForFeatures(chatOnly, allApi).join(","),
		CHAT_RUNTIME_IDS.join(","),
		"chat-only ids unaffected by sensory modes",
	);
	assertEqual(
		getRequiredRuntimeIdsForFeatures(DEFAULT_COMPANION_FEATURES, mixed).length,
		0,
		"all-off features require zero runtimes",
	);

	// Capabilities themselves are unaffected by slot modes: local voice lazy-ready still holds.
	const caps = resolveCompanionCapabilities(
		baseInput({
			features: allOn,
			env: makeEnv(),
			sensory: { sttMode: "api", ttsMode: "api", sttReady: true, ttsReady: true, loaded: true },
		}),
	);
	assertEqual(caps.voiceSpeak.stage, "ready", "api tts slot stays ready");
	assertEqual(caps.voiceCall.stage, "ready", "api stt slot stays ready");
}

testVoiceSpeakDecoupledFromLocalModel();
testVoiceCallDecoupledFromLocalModel();
testAiChatUnchanged();
testRoleSpecificRuntimeNeeds();
console.log("companionCapabilities.test.ts passed");
