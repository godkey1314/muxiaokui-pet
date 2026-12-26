import { CompanionApiClient, StudioApiClient } from "./api.ts";
import type { EnvReport } from "./protocol.ts";
import {
	CHAT_RUNTIME_IDS,
	RUNTIME_IDS,
	VOICE_RUNTIME_IDS,
	calcBootstrapPercent,
	getRequiredRuntimeIdsForFeatures,
	isChatRuntimeBootstrapBlocking,
	isVoiceRuntimeBootstrapActive,
} from "./runtimeBootstrap.ts";
import {
	VOICE_ENV_RUNTIME_IDS,
	checkVoiceSlotEnvStatus,
	formatVoiceEnvSizeMb,
	isVoiceEnvInstalling,
	isVoiceSlotEnvReady,
	resolveVoiceEnvSlotSnapshot,
	scopeCoversVoiceSlot,
	voiceEnvRuntimeIdForSlot,
	voiceEnvStepIdForSlot,
} from "./voiceEnv.ts";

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

interface RecordedFetch {
	url: string;
	method: string;
	body: BodyInit | null | undefined;
}

async function withMockFetch(
	handler: (req: RecordedFetch) => Response,
	fn: (calls: RecordedFetch[]) => Promise<void>,
): Promise<void> {
	const origFetch = globalThis.fetch;
	const calls: RecordedFetch[] = [];
	globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
		const url =
			typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
		const rec: RecordedFetch = {
			url,
			method: init?.method ?? "GET",
			body: init?.body,
		};
		calls.push(rec);
		return handler(rec);
	}) as typeof fetch;
	try {
		await fn(calls);
	} finally {
		globalThis.fetch = origFetch;
	}
}

let passed = 0;

// 1. RUNTIME_IDS splits the local voice env into role-specific STT/TTS runtime IDs.
assertEqual(RUNTIME_IDS.voiceSttEnv, "runtime-voice-stt-env", "RUNTIME_IDS.voiceSttEnv");
assertEqual(RUNTIME_IDS.voiceTtsEnv, "runtime-voice-tts-env", "RUNTIME_IDS.voiceTtsEnv");
assertEqual(VOICE_ENV_RUNTIME_IDS.stt, RUNTIME_IDS.voiceSttEnv, "VOICE_ENV_RUNTIME_IDS.stt");
assertEqual(VOICE_ENV_RUNTIME_IDS.tts, RUNTIME_IDS.voiceTtsEnv, "VOICE_ENV_RUNTIME_IDS.tts");
assertEqual(
	voiceEnvRuntimeIdForSlot("stt"),
	RUNTIME_IDS.voiceSttEnv,
	"voiceEnvRuntimeIdForSlot stt",
);
assertEqual(voiceEnvStepIdForSlot("tts"), RUNTIME_IDS.voiceTtsEnv, "voiceEnvStepIdForSlot tts");
assert(VOICE_RUNTIME_IDS.includes(RUNTIME_IDS.voiceSttEnv), "VOICE_RUNTIME_IDS includes STT env");
assert(VOICE_RUNTIME_IDS.includes(RUNTIME_IDS.voiceTtsEnv), "VOICE_RUNTIME_IDS includes TTS env");
passed += 1;

// 2. StudioApiClient.forCharacter scopes all pet asset & rule queries cleanly via ?modelId=.
await withMockFetch(
	() =>
		new Response(JSON.stringify({ items: [], stateVars: [], rules: [], versionTag: "v1" }), {
			status: 200,
			headers: { "Content-Type": "application/json" },
		}),
	async (calls) => {
		const base = new StudioApiClient("http://127.0.0.1:18080");
		await base.listPetItems();
		await base.forCharacter("local-alice").listPetItems();
		await base.forCharacter("local-alice").listPetAnimations();
		await base.forCharacter("local-alice").getPetRules();
		await base.forCharacter("local-alice").resetStudioPetRules();

		assertEqual(calls[0]?.url, "http://127.0.0.1:18080/api/pet/items", "unscoped listPetItems");
		assertEqual(
			calls[1]?.url,
			"http://127.0.0.1:18080/api/pet/items?modelId=local-alice",
			"scoped listPetItems",
		);
		assertEqual(
			calls[2]?.url,
			"http://127.0.0.1:18080/api/pet/animations?modelId=local-alice",
			"scoped listPetAnimations",
		);
		assertEqual(
			calls[3]?.url,
			"http://127.0.0.1:18080/api/pet/rules?modelId=local-alice",
			"scoped getPetRules",
		);
		assertEqual(
			calls[4]?.url,
			"http://127.0.0.1:18080/api/studio/pet/rules/reset?modelId=local-alice",
			"scoped resetStudioPetRules",
		);
		assertEqual(calls[4]?.method, "POST", "resetStudioPetRules method");
	},
);
passed += 1;

// 3. listStudioDSHPersonas and exportStudioBundleZip parse headers & payloads accurately.
await withMockFetch(
	(req) => {
		if (req.url.endsWith("/api/studio/dsh/personas")) {
			return new Response(
				JSON.stringify({
					dshInstalled: true,
					dshReady: true,
					active: "沐小葵",
					cards: [{ name: "沐小葵", content: "# 人设", active: true }],
				}),
				{ status: 200, headers: { "Content-Type": "application/json" } },
			);
		}
		return new Response(new Uint8Array([0x50, 0x4b, 0x03, 0x04]), {
			status: 200,
			headers: {
				"Content-Type": "application/zip",
				"Content-Disposition": 'attachment; filename="kui-share.zip"',
			},
		});
	},
	async (calls) => {
		const api = new StudioApiClient("http://127.0.0.1:18080");
		const personas = await api.listStudioDSHPersonas();
		assert(personas.dshInstalled && personas.dshReady, "dshInstalled & dshReady");
		assertEqual(personas.cards[0]?.name, "沐小葵", "persona card name");

		const exported = await api.exportStudioBundleZip({
			live2dModelId: "muxiaokui",
			voicePackId: "local-muxiaokui",
			personaName: "沐小葵",
		});
		assertEqual(exported.filename, "kui-share.zip", "Content-Disposition filename");
		assertEqual(exported.blob.size, 4, "exported zip blob size");
		assertEqual(calls[1]?.method, "POST", "exportStudioBundleZip method");
	},
);
passed += 1;

// 4. Required runtime ids & bootstrap helpers keep chat and role-specific voice envs decoupled.
assertEqual(
	getRequiredRuntimeIdsForFeatures({
		aiChatEnabled: true,
		voiceSpeakEnabled: false,
		voiceCallEnabled: false,
	}).join(","),
	CHAT_RUNTIME_IDS.join(","),
	"chat-only mode requires only chat runtimes",
);
assertEqual(
	getRequiredRuntimeIdsForFeatures({
		aiChatEnabled: false,
		voiceSpeakEnabled: true,
		voiceCallEnabled: false,
	}).join(","),
	RUNTIME_IDS.voiceTtsEnv,
	"local voiceSpeak requires only the TTS env",
);
assertEqual(
	getRequiredRuntimeIdsForFeatures(
		{ aiChatEnabled: false, voiceSpeakEnabled: true, voiceCallEnabled: false },
		{ sttMode: "local", ttsMode: "api" },
	).length,
	0,
	"API tts requires no local voice env",
);
assertEqual(
	getRequiredRuntimeIdsForFeatures(
		{ aiChatEnabled: false, voiceSpeakEnabled: false, voiceCallEnabled: true },
		{ sttMode: "api", ttsMode: "local" },
	).length,
	0,
	"API stt voiceCall without AI chat needs zero local runtimes",
);
assertEqual(
	getRequiredRuntimeIdsForFeatures(
		{ aiChatEnabled: true, voiceSpeakEnabled: false, voiceCallEnabled: true },
		{ sttMode: "api", ttsMode: "local" },
	).join(","),
	CHAT_RUNTIME_IDS.join(","),
	"API stt voiceCall with AI chat needs only chat runtimes",
);
assertEqual(
	getRequiredRuntimeIdsForFeatures({
		aiChatEnabled: false,
		voiceSpeakEnabled: false,
		voiceCallEnabled: true,
	}).join(","),
	RUNTIME_IDS.voiceSttEnv,
	"local voiceCall alone needs only the lightweight STT env (never TTS env or chat runtimes)",
);
assertEqual(
	getRequiredRuntimeIdsForFeatures({
		aiChatEnabled: false,
		voiceSpeakEnabled: false,
		voiceCallEnabled: false,
	}).length,
	0,
	"all-off features need no runtimes",
);

const makeRuntime = (
	id: string,
	ready: boolean,
	extra: { version?: string; sizeHintMb?: number } = {},
) => ({
	id,
	name: id,
	ready,
	version: extra.version ?? "",
	path: "",
	isolated: true,
	requiredFor: "",
	...(extra.sizeHintMb !== undefined ? { sizeHintMb: extra.sizeHintMb } : {}),
});
const makeEnv = (runtimes: ReturnType<typeof makeRuntime>[]): EnvReport => ({
	os: "windows",
	arch: "amd64",
	cpuName: "cpu",
	cpuCores: 8,
	ramGb: 16,
	gpus: [],
	runtimeDir: "",
	modelsDir: "",
	modelsDiskFreeGb: null,
	runtimes,
	recommendations: [],
	warnings: [],
});

const voiceRunningBootstrap = {
	active: true,
	scope: "all" as const,
	steps: [
		{ id: RUNTIME_IDS.node, name: "node", status: "done" as const, percent: 100 },
		{ id: RUNTIME_IDS.dsh, name: "dsh", status: "done" as const, percent: 100 },
		{ id: RUNTIME_IDS.uv, name: "uv", status: "done" as const, percent: 100 },
		{ id: RUNTIME_IDS.python, name: "python", status: "done" as const, percent: 100 },
		{ id: RUNTIME_IDS.ffmpeg, name: "ffmpeg", status: "done" as const, percent: 100 },
		{ id: RUNTIME_IDS.llama, name: "llama", status: "done" as const, percent: 100 },
		{ id: RUNTIME_IDS.smartTurn, name: "turn", status: "done" as const, percent: 100 },
		{ id: RUNTIME_IDS.voiceSttEnv, name: "stt", status: "done" as const, percent: 100 },
		{ id: RUNTIME_IDS.voiceTtsEnv, name: "tts", status: "running" as const, percent: 20 },
	],
};
assertEqual(
	isChatRuntimeBootstrapBlocking(voiceRunningBootstrap),
	false,
	"active voice-env download does NOT block text chat once node+dsh are done",
);
assertEqual(
	isChatRuntimeBootstrapBlocking({
		active: true,
		scope: "voice-stt",
		steps: [{ id: RUNTIME_IDS.node, name: "node", status: "pending", percent: 0 }],
	}),
	false,
	"voice-stt scope never blocks text chat",
);
assertEqual(
	isVoiceRuntimeBootstrapActive(voiceRunningBootstrap),
	true,
	"active TTS env step reports voice bootstrap active",
);
assertEqual(
	isVoiceRuntimeBootstrapActive({
		active: true,
		scope: "chat",
		steps: voiceRunningBootstrap.steps,
	}),
	false,
	"chat scope never reports voice bootstrap active",
);
assertEqual(
	isVoiceRuntimeBootstrapActive({
		active: true,
		scope: "voice-stt",
		steps: [
			{ id: RUNTIME_IDS.voiceSttEnv, name: "stt", status: "running", percent: 10 },
			{ id: RUNTIME_IDS.voiceTtsEnv, name: "tts", status: "pending", percent: 0 },
		],
	}),
	true,
	"voice-stt scope reports voice bootstrap active",
);
assertEqual(
	calcBootstrapPercent({
		active: true,
		scope: "chat",
		steps: [
			{ id: RUNTIME_IDS.node, name: "node", status: "done", percent: 100 },
			{ id: RUNTIME_IDS.dsh, name: "dsh", status: "running", percent: 50 },
			{ id: RUNTIME_IDS.llama, name: "llama", status: "pending", percent: 0 },
		],
	}),
	50,
	"chat-scoped percent averages only the 3 chat steps (100+50+0)/3=50",
);
assertEqual(
	calcBootstrapPercent({
		active: true,
		scope: "voice-stt",
		steps: [
			{ id: RUNTIME_IDS.uv, name: "uv", status: "skipped", percent: 100 },
			{ id: RUNTIME_IDS.python, name: "python", status: "skipped", percent: 100 },
			{ id: RUNTIME_IDS.voiceSttEnv, name: "stt", status: "running", percent: 20 },
			{ id: RUNTIME_IDS.voiceTtsEnv, name: "tts", status: "pending", percent: 0 },
		],
	}),
	73,
	"voice-stt scoped percent averages uv/python/sttEnv only (100+100+20)/3=73",
);

// 4b. Role-specific voice env helpers keep STT/TTS readiness & install activity independent.
const voiceEnvReport = makeEnv([
	makeRuntime(RUNTIME_IDS.voiceSttEnv, true, { version: "sherpa-onnx ready", sizeHintMb: 280 }),
	makeRuntime(RUNTIME_IDS.voiceTtsEnv, false, { sizeHintMb: 5600 }),
]);
assertEqual(checkVoiceSlotEnvStatus(voiceEnvReport, "stt"), "ready", "STT env ready");
assertEqual(checkVoiceSlotEnvStatus(voiceEnvReport, "tts"), "missing", "TTS env missing");
assertEqual(isVoiceSlotEnvReady(voiceEnvReport, "stt"), true, "STT slot env ready");
assertEqual(isVoiceSlotEnvReady(voiceEnvReport, "tts"), false, "TTS slot env missing");
assertEqual(checkVoiceSlotEnvStatus(null, "stt"), "unknown", "null env is unknown");
assertEqual(
	checkVoiceSlotEnvStatus(makeEnv([makeRuntime(RUNTIME_IDS.voiceSttEnv, true)]), "tts"),
	"unknown",
	"missing TTS component entry is unknown, not inherited from STT env",
);
assertEqual(scopeCoversVoiceSlot("voice-stt", "stt"), true, "voice-stt covers STT");
assertEqual(scopeCoversVoiceSlot("voice-stt", "tts"), false, "voice-stt never covers TTS");
assertEqual(scopeCoversVoiceSlot("voice-tts", "stt"), false, "voice-tts never covers STT");
assertEqual(scopeCoversVoiceSlot("voice-tts", "tts"), true, "voice-tts covers TTS");
assertEqual(scopeCoversVoiceSlot("voice", "stt"), true, "voice covers STT");
assertEqual(scopeCoversVoiceSlot("all", "tts"), true, "all covers TTS");
assertEqual(scopeCoversVoiceSlot("chat", "stt"), false, "chat covers no voice env");

const sttRunningBootstrap = {
	active: true,
	scope: "voice-stt" as const,
	steps: [
		{ id: RUNTIME_IDS.uv, name: "uv", status: "skipped" as const, percent: 100 },
		{ id: RUNTIME_IDS.python, name: "python", status: "skipped" as const, percent: 100 },
		{
			id: RUNTIME_IDS.voiceSttEnv,
			name: "stt",
			status: "running" as const,
			percent: 42,
			detail: "已写入 120 MB",
		},
		{ id: RUNTIME_IDS.voiceTtsEnv, name: "tts", status: "pending" as const, percent: 0 },
	],
};
assertEqual(isVoiceEnvInstalling(sttRunningBootstrap, "stt"), true, "voice-stt installing STT");
assertEqual(
	isVoiceEnvInstalling(sttRunningBootstrap, "tts"),
	false,
	"pending TTS step outside voice-stt scope must not report installing",
);
assertEqual(
	isVoiceEnvInstalling({ ...sttRunningBootstrap, active: false }, "stt"),
	false,
	"inactive bootstrap is not installing",
);
const sttInstallSnapshot = resolveVoiceEnvSlotSnapshot(voiceEnvReport, sttRunningBootstrap, "stt");
assertEqual(sttInstallSnapshot.status, "installing", "snapshot installing status");
assertEqual(sttInstallSnapshot.percent, 42, "snapshot installing percent");
assertEqual(sttInstallSnapshot.estimateInstallMb, 280, "snapshot size hint from env");
const ttsMissingSnapshot = resolveVoiceEnvSlotSnapshot(
	voiceEnvReport,
	{ active: false, scope: "voice-stt", steps: sttRunningBootstrap.steps },
	"tts",
);
assertEqual(ttsMissingSnapshot.status, "missing", "TTS snapshot missing when env not installed");
assertEqual(ttsMissingSnapshot.estimateInstallMb, 5600, "TTS snapshot estimate size");
const ttsCanceledSnapshot = resolveVoiceEnvSlotSnapshot(
	voiceEnvReport,
	{
		active: false,
		cancelled: true,
		scope: "voice-tts",
		steps: [
			{
				id: RUNTIME_IDS.voiceTtsEnv,
				name: "tts",
				status: "cancelled",
				percent: 30,
				detail: "用户已取消",
			},
		],
	},
	"tts",
);
assertEqual(ttsCanceledSnapshot.status, "stopped", "cancelled TTS env snapshot stopped");
assertEqual(ttsCanceledSnapshot.detail, "用户已取消", "stopped snapshot detail");
const ttsFailedSnapshot = resolveVoiceEnvSlotSnapshot(
	voiceEnvReport,
	{
		active: false,
		scope: "voice-tts",
		steps: [
			{
				id: RUNTIME_IDS.voiceTtsEnv,
				name: "tts",
				status: "failed",
				percent: 15,
				error: "disk full",
			},
		],
	},
	"tts",
);
assertEqual(ttsFailedSnapshot.status, "failed", "failed TTS env snapshot");
assertEqual(ttsFailedSnapshot.error, "disk full", "failed snapshot error");
assertEqual(
	resolveVoiceEnvSlotSnapshot(
		makeEnv([
			makeRuntime(RUNTIME_IDS.voiceTtsEnv, true, { version: "torch 2.9.1+cpu", sizeHintMb: 5600 }),
		]),
		{ active: false, steps: [] },
		"tts",
	).status,
	"ready",
	"ready TTS snapshot",
);
assertEqual(
	resolveVoiceEnvSlotSnapshot(null, { active: false, steps: [] }, "stt").status,
	"unknown",
	"null env snapshot unknown",
);
assertEqual(formatVoiceEnvSizeMb(280), "280 MB", "size hint MB formatting");
assertEqual(formatVoiceEnvSizeMb(5600), "5.6 GB", "size hint GB formatting");
assertEqual(formatVoiceEnvSizeMb(undefined), "", "missing size hint formatting");

await withMockFetch(
	() =>
		new Response(JSON.stringify({ status: "started", id: "runtime-bootstrap" }), {
			status: 202,
			headers: { "Content-Type": "application/json" },
		}),
	async (calls) => {
		const api = new StudioApiClient("http://127.0.0.1:18080");
		await api.startRuntimeBootstrap(true, "chat");
		await api.startRuntimeBootstrap(false, "voice-stt");
		await api.startRuntimeBootstrap(true, "voice-tts");
		assertEqual(
			calls[0]?.url,
			"http://127.0.0.1:18080/api/runtime/bootstrap?mirror=1&scope=chat",
			"startRuntimeBootstrap chat URL",
		);
		assertEqual(
			calls[1]?.url,
			"http://127.0.0.1:18080/api/runtime/bootstrap?mirror=0&scope=voice-stt",
			"startRuntimeBootstrap voice-stt URL",
		);
		assertEqual(
			calls[2]?.url,
			"http://127.0.0.1:18080/api/runtime/bootstrap?mirror=1&scope=voice-tts",
			"startRuntimeBootstrap voice-tts URL",
		);
	},
);
passed += 1;

await withMockFetch(
	() =>
		new Response(
			JSON.stringify({
				id: "muxiaokui",
				labels: { expressions: { happy: "微笑" }, motionGroups: { TapBody: "轻戳" } },
			}),
			{
				status: 200,
				headers: { "Content-Type": "application/json" },
			},
		),
	async (calls) => {
		const api = new StudioApiClient("http://127.0.0.1:18080");
		const updated = await api.updateStudioLive2DLabels("muxiaokui", {
			expressions: { happy: "微笑" },
			motionGroups: { TapBody: "轻戳" },
		});
		assertEqual(
			calls[0]?.url,
			"http://127.0.0.1:18080/api/studio/live2d/muxiaokui/labels",
			"updateStudioLive2DLabels URL",
		);
		assertEqual(calls[0]?.method, "PUT", "updateStudioLive2DLabels method");
		assertEqual(updated.labels?.expressions.happy, "微笑", "updateStudioLive2DLabels response");
	},
);
passed += 1;

await withMockFetch(
	() =>
		new Response(
			JSON.stringify({
				id: "happy-loop",
				name: "开心循环",
				description: "",
				builtin: false,
				kind: "live2d_performance",
				fps: 0,
				loop: false,
				fadeMs: 0,
				placement: { offsetX: 0, offsetY: 0, scale: 1, rotation: 0 },
				frameCount: 0,
				frames: [],
				versionTag: "v1",
				live2d: { expression: "happy", motionGroup: "TapBody", motionLoop: true },
				stageEffect: "bounce",
				propOverlayIds: ["stars"],
			}),
			{
				status: 201,
				headers: { "Content-Type": "application/json" },
			},
		),
	async (calls) => {
		const api = new StudioApiClient("http://127.0.0.1:18080");
		const created = await api.createStudioLive2DPerformance({
			name: "开心循环",
			kind: "live2d_performance",
			live2d: { expression: "happy", motionGroup: "TapBody", motionLoop: true },
			stageEffect: "bounce",
			propOverlayIds: ["stars"],
		});
		assertEqual(
			calls[0]?.url,
			"http://127.0.0.1:18080/api/studio/pet/animations",
			"createStudioLive2DPerformance URL",
		);
		assertEqual(calls[0]?.method, "POST", "createStudioLive2DPerformance method");
		assert(
			typeof calls[0]?.body === "string",
			"createStudioLive2DPerformance sends JSON string body",
		);
		const sentJson = JSON.parse(calls[0]?.body as string) as Record<string, unknown>;
		assertEqual(sentJson.kind, "live2d_performance", "sent JSON kind");
		assertEqual(sentJson.name, "开心循环", "sent JSON name");
		assertEqual(sentJson.stageEffect, "bounce", "sent JSON stageEffect");
		assertEqual(
			JSON.stringify(sentJson.live2d),
			JSON.stringify({ expression: "happy", motionGroup: "TapBody", motionLoop: true }),
			"sent JSON live2d spec",
		);
		assertEqual(
			JSON.stringify(sentJson.propOverlayIds),
			JSON.stringify(["stars"]),
			"sent JSON propOverlayIds",
		);
		assertEqual(created.kind, "live2d_performance", "createStudioLive2DPerformance kind");
		assertEqual(created.live2d?.motionLoop, true, "createStudioLive2DPerformance motionLoop");
	},
);
passed += 1;

await withMockFetch(
	() =>
		new Response(
			JSON.stringify({
				id: "walk-2d",
				name: "走路",
				description: "",
				builtin: false,
				kind: "pose_override",
				fps: 12,
				loop: true,
				fadeMs: 120,
				placement: { offsetX: 0, offsetY: 0, scale: 1, rotation: 0 },
				frameCount: 1,
				frames: [],
				versionTag: "v1",
				stageEffect: "shake",
				propOverlayIds: ["sweat"],
				mirrorOnMove: false,
			}),
			{
				status: 201,
				headers: { "Content-Type": "application/json" },
			},
		),
	async (calls) => {
		const api = new StudioApiClient("http://127.0.0.1:18080");
		const created = await api.createStudioPetAnimation([], {
			name: "走路",
			kind: "pose_override",
			stageEffect: "shake",
			propOverlayIds: ["sweat"],
			mirrorOnMove: false,
		});
		assertEqual(calls[0]?.method, "POST", "createStudioPetAnimation method");
		assert(calls[0]?.body instanceof FormData, "createStudioPetAnimation sends FormData body");
		const sentForm = calls[0]?.body as FormData;
		assertEqual(sentForm.get("name"), "走路", "FormData name");
		assertEqual(sentForm.get("kind"), "pose_override", "FormData kind");
		assertEqual(sentForm.get("stageEffect"), "shake", "FormData stageEffect");
		assertEqual(
			sentForm.get("propOverlayIds"),
			JSON.stringify(["sweat"]),
			"FormData propOverlayIds",
		);
		assertEqual(sentForm.get("mirrorOnMove"), "false", "FormData mirrorOnMove");
		assertEqual(created.mirrorOnMove, false, "createStudioPetAnimation mirrorOnMove");
	},
);
passed += 1;

await withMockFetch(
	() =>
		new Response(
			JSON.stringify({
				id: "local-default-voice",
				name: "默认音色",
				version: "0.1.0",
				description: "",
				systemPrompt: "",
				refText: "你好呀",
				active: true,
				backdrop: {
					exists: false,
					filename: "",
					mimeType: "",
					kind: "",
					sizeBytes: 0,
					versionTag: "",
					previewUrl: "",
				},
				refAudio: {
					exists: true,
					filename: "ref.wav",
					mimeType: "audio/wav",
					kind: "audio",
					sizeBytes: 32044,
					versionTag: "v1",
					previewUrl: "",
				},
			}),
			{ status: 200, headers: { "Content-Type": "application/json" } },
		),
	async (calls) => {
		const api = new CompanionApiClient("http://127.0.0.1:18080");
		const saved = await api.uploadVoiceReferenceAudio(
			new Blob(["RIFF"], { type: "audio/wav" }),
			"voice.wav",
			{ refText: " 你好呀 " },
		);
		assertEqual(
			calls[0]?.url,
			"http://127.0.0.1:18080/api/voice/reference-audio",
			"uploadVoiceReferenceAudio URL",
		);
		assertEqual(calls[0]?.method, "POST", "uploadVoiceReferenceAudio method");
		assert(calls[0]?.body instanceof FormData, "uploadVoiceReferenceAudio sends FormData body");
		const sent = calls[0]?.body as FormData;
		assert(sent.get("file") instanceof Blob, "uploadVoiceReferenceAudio attaches audio file");
		assertEqual(sent.get("refText"), "你好呀", "uploadVoiceReferenceAudio trims refText");
		assertEqual(saved.id, "local-default-voice", "uploadVoiceReferenceAudio returns saved pack");

		await api.uploadVoiceReferenceAudio(new Blob(["RIFF"], { type: "audio/wav" }), "voice.wav", {
			refText: "   ",
		});
		const blankForm = calls[1]?.body as FormData;
		assertEqual(blankForm.get("refText"), null, "blank refText is omitted from FormData");
	},
);
passed += 1;

console.log(`PASS: shared/src/api.test.ts (${passed} test suites passed)`);
