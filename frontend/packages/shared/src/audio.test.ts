import {
	type AudioPlaybackHandle,
	EnergyVadDetector,
	IncrementalSentenceSplitter,
	type StageMediaApi,
	StageMediaController,
	VoiceCallMonitor,
	cleanSpokenText,
	computeSpokenTruncation,
	computeStreamPlaybackProgress,
	hasSpeakableText,
	isPartialSilentMarkerPrefix,
	isSilentTurnText,
	pcm16LeChunkToFloat32,
	sampleAnalyserRms,
	stripDisplayControlMarkers,
} from "./audio.ts";
import type { ClientDiagnosticEvent, SynthesizedVoiceStream } from "./protocol.ts";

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

function testSentenceSplitter(): void {
	const sp = new IncrementalSentenceSplitter();
	const shortOut: string[] = [];
	for (const chunk of ["**今天**风很轻，", "我在这儿陪你聊会儿天。"]) {
		shortOut.push(...sp.push(chunk));
	}
	assertEqual(shortOut.length, 0, "short 16-char companion reply stays cohesive until flush");
	const shortTail = sp.flush();
	if (shortTail) {
		shortOut.push(shortTail);
	}
	assertEqual(shortOut.length, 1, "cohesive short reply segment count");
	assertEqual(shortOut[0], "今天风很轻，我在这儿陪你聊会儿天。", "cohesive short reply text");

	// Longer multi-sentence reply splits at >=24 strong punct (first) and >=28 strong punct (next).
	sp.reset();
	const out: string[] = [];
	for (const chunk of [
		"**今天**风很轻，我在这儿陪你聊会儿天，顺便听你讲讲最近发生的新鲜事儿。",
		"有什么心事都可以慢慢说给我听，反正晚上时间还长着呢，咱们边喝茶边聊也不着急！",
		"尾句无标点",
	]) {
		out.push(...sp.push(chunk));
	}
	const tail = sp.flush();
	if (tail) {
		out.push(tail);
	}
	assertEqual(out.length, 3, "splitter cohesive long reply segment count");
	assertEqual(
		out[0],
		"今天风很轻，我在这儿陪你聊会儿天，顺便听你讲讲最近发生的新鲜事儿。",
		"first cohesive segment",
	);
	assertEqual(
		out[1],
		"有什么心事都可以慢慢说给我听，反正晚上时间还长着呢，咱们边喝茶边聊也不着急！",
		"second cohesive segment",
	);
	assertEqual(out[2], "尾句无标点", "tail segment");

	// Tightened first-phrase thresholds: >=24 strong punct, >=44 weak punct, 58 hard max.
	sp.reset();
	assertEqual(
		sp.push("今天风很轻，我陪你聊聊最近发生的小事吧好吗。").length,
		0,
		"22-char first sentence (<24) stays buffered until flush",
	);
	sp.reset();
	assertEqual(
		sp.push("今天风很轻，我在这儿陪你聊聊最近发生的各种新鲜事儿。").length,
		1,
		">=24-char first sentence splits on strong punctuation",
	);

	sp.reset();
	assertEqual(
		sp.push("今天风很轻我在这儿陪你慢慢聊一聊最近发生的那些好玩又新鲜的小事情一直聊到傍晚时分，")
			.length,
		0,
		"41-char first weak-punct (<44) stays buffered",
	);
	sp.reset();
	const firstWeak = [
		...sp.push(
			"今天风很轻我在这儿陪你慢慢聊一聊最近发生的那些好玩又新鲜的小事情顺便一起散散步聊到傍晚时分，后面接着说。",
		),
	];
	const firstWeakTail = sp.flush();
	if (firstWeakTail) {
		firstWeak.push(firstWeakTail);
	}
	assertEqual(firstWeak.length, 2, "first weak-punct split emits 2 segments");
	const firstWeakLen = Array.from(firstWeak[0]).length;
	assert(
		firstWeakLen >= 44 && firstWeakLen < 58,
		`expected first weak-punct split len in [44, 58), got ${firstWeakLen}`,
	);

	// Unpunctuated text hard-flushes at 58 chars (first) and 72 chars (next).
	sp.reset();
	const unpunct = sp.push(`${"今天咱们先一起去前面看看风景然后再慢慢聊聊天".repeat(8)}。`);
	const unpunctTail = sp.flush();
	if (unpunctTail) {
		unpunct.push(unpunctTail);
	}
	assert(
		unpunct.length >= 3 &&
			Array.from(unpunct[0]).length === 58 &&
			Array.from(unpunct[1]).length === 72,
		`expected hard-flush at 58 (first) and 72 (next), got ${unpunct.map((s) => Array.from(s).length).join(",")}`,
	);

	// Markdown stripping must preserve negative numbers like -5℃.
	const cleaned = cleanSpokenText("# 标题\n- 第一条\n室外温度是\n-5℃ 记得加衣");
	assert(cleaned.includes("-5℃"), `expected -5℃ preserved, got ${cleaned}`);
	assert(!cleaned.includes("# "), `expected heading stripped, got ${cleaned}`);
	assert(!cleaned.startsWith("- "), `expected bullet stripped, got ${cleaned}`);

	// Subsequent long clause without strong punctuation splits on weak comma punctuation once >=48 chars.
	sp.reset();
	const longSegs = [
		...sp.push("先来一句超过二十四个字的完整开场白，这样第一段就会顺滑切出。"),
		...sp.push(
			"这是一段一直没有句号但中间带有逗号停顿的续写内容用来验证四十八字以上的弱标点切分逻辑确保语音连贯，后面紧跟着收尾内容。",
		),
	];
	const longTail = sp.flush();
	if (longTail) {
		longSegs.push(longTail);
	}
	assertEqual(longSegs.length, 3, "intro + long clause soft split");
	const midLen = Array.from(longSegs[1]).length;
	assert(
		midLen >= 48 && midLen < 72,
		`expected subsequent weak-punct split len in [48, 72), got ${midLen}`,
	);
}

function testStageDirectionSilentAndSpeakableHelpers(): void {
	// Pure punctuation / whitespace STT output must be rejected as non-speakable.
	assertEqual(hasSpeakableText("。！？...  "), false, "pure punctuation not speakable");
	assertEqual(hasSpeakableText("  嗯。"), true, "single CJK word is speakable");
	assertEqual(hasSpeakableText("ok!"), true, "ASCII word is speakable");

	// Parenthesized stage directions (full-width, half-width, nested, mixed) are stripped from spoken TTS.
	assertEqual(
		cleanSpokenText("（轻笑一声）哎呀，(凑近屏幕(眨眨眼))这招我早就看穿啦！（叉腰)"),
		"哎呀，这招我早就看穿啦！",
		"stage directions stripped from spoken text",
	);

	// Unclosed stage direction holds splitting during streaming even if punctuation appears inside it.
	const sp = new IncrementalSentenceSplitter();
	const held = sp.push(
		"今天风很轻，我在这儿陪你聊会儿天，顺便听你讲讲最近发生的新鲜事儿（笑着看向你。正准备",
	);
	assertEqual(held.length, 0, "unclosed stage direction holds split");
	const released = [...sp.push("挥挥手）行吧。")];
	const rest = sp.flush();
	if (rest) {
		released.push(rest);
	}
	const combined = released.join("");
	assert(
		!combined.includes("笑着") && !combined.includes("挥挥手") && combined.includes("行吧。"),
		`expected stage direction stripped on close, got ${combined}`,
	);

	// [silent] / 【SILENT】 standby protocol helpers.
	assertEqual(isSilentTurnText("[silent]"), true, "[silent] recognized as silent turn");
	assertEqual(isSilentTurnText(" 【SILENT】 。"), true, "【SILENT】 with punct recognized");
	assertEqual(isSilentTurnText("[silent] 好吧"), false, "[silent] with real text is not silent");
	assertEqual(isPartialSilentMarkerPrefix("[si"), true, "partial [si prefix held");
	assertEqual(isPartialSilentMarkerPrefix("【SI"), true, "partial 【SI prefix held");
	assertEqual(isPartialSilentMarkerPrefix("你好"), false, "normal text not partial silent prefix");
	assertEqual(
		stripDisplayControlMarkers("[silent] 先忙你的吧（轻笑）"),
		"先忙你的吧（轻笑）",
		"stripDisplayControlMarkers strips only control tag while preserving visible text",
	);
	assertEqual(
		stripDisplayControlMarkers("【SILENT】"),
		"",
		"stripDisplayControlMarkers empties pure silent marker",
	);

	// Splitter emits zero TTS segments for streamed [silent].
	sp.reset();
	assertEqual(sp.push("[si").length, 0, "partial [si emits nothing");
	assertEqual(sp.push("lent]").length, 0, "completed [silent] emits nothing");
	assertEqual(sp.flush(), null, "flushed pure [silent] is null");

	// Whitelisted inline stage cues integrate seamlessly with subtitle display, silent checks, and TTS splitting.
	assertEqual(
		stripDisplayControlMarkers("【开心】今天天气真好【害", { trimTrailingPartial: true }),
		"今天天气真好",
		"stripDisplayControlMarkers strips completed stage cues and holds partial cue",
	);
	assertEqual(
		stripDisplayControlMarkers("【重要通知】今晚见", { trimTrailingPartial: true }),
		"【重要通知】今晚见",
		"stripDisplayControlMarkers preserves non-whitelisted brackets",
	);
	assertEqual(
		cleanSpokenText("【开心】今天天气真好！[wink] 【重要通知】"),
		"今天天气真好！ 【重要通知】",
		"cleanSpokenText strips whitelisted cues while preserving normal brackets",
	);
	assertEqual(
		isSilentTurnText("【开心】[silent]"),
		true,
		"cue combined with [silent] still resolves as silent turn",
	);
	assertEqual(
		isSilentTurnText("【开心】"),
		false,
		"standalone stage cue without [silent] is not treated as silent turn",
	);
	assertEqual(
		isPartialSilentMarkerPrefix("【开心】[si"),
		true,
		"partial [si after completed cue is recognized as partial silent prefix",
	);

	sp.reset();
	assertEqual(sp.push("【开").length, 0, "partial 【开 emits nothing");
	assertEqual(sp.push("心】").length, 0, "pure 【开心】 emits nothing");
	assertEqual(sp.flush(), null, "flushed pure 【开心】 is null");

	sp.reset();
	// 57-char prefix before 【开 so chars 58/59 land right inside the unclosed stage cue tag.
	const longPrefixBeforeCue = `${"今天咱们先一起去前面看看风景然后再慢慢聊聊天吧真不错".repeat(2)}刚好五十七【开`;
	assertEqual(
		sp.push(longPrefixBeforeCue).length,
		0,
		"partial trailing whitelisted stage cue holds hard-flush TTS split past 58 chars",
	);
	const cueReleased = [...sp.push("心】太棒啦！")];
	const cueTail = sp.flush();
	if (cueTail) {
		cueReleased.push(cueTail);
	}
	const cueJoined = cueReleased.join("");
	assert(
		!cueJoined.includes("开心") && !cueJoined.includes("【") && cueJoined.includes("太棒啦！"),
		`expected streamed stage cue stripped cleanly from TTS, got ${cueJoined}`,
	);
}

function testPcmDecoderAndSpokenTruncation(): void {
	// Odd-byte boundary carry must decode PCM16 LE seamlessly across chunk splits.
	const buf = new ArrayBuffer(6);
	const view = new DataView(buf);
	view.setInt16(0, 16384, true); // +0.5
	view.setInt16(2, -16384, true); // -0.5
	view.setInt16(4, 0, true);
	const bytes = new Uint8Array(buf);
	const part1 = pcm16LeChunkToFloat32(bytes.subarray(0, 3), null);
	assertEqual(part1.samples.length, 1, "first odd chunk emits 1 sample");
	assert(part1.nextCarry !== null, "first odd chunk preserves trailing carry byte");
	const part2 = pcm16LeChunkToFloat32(bytes.subarray(3), part1.nextCarry);
	assertEqual(part2.samples.length, 2, "second chunk joins carry byte for 2 samples");
	assertEqual(part2.nextCarry, null, "even completion clears carry byte");
	assert(Math.abs((part1.samples[0] ?? 0) - 0.5) < 1e-4, "sample 0 == +0.5");
	assert(Math.abs((part2.samples[0] ?? 0) + 0.5) < 1e-4, "sample 1 == -0.5");
	assert(part1.rms > 0.49 && part2.rms > 0.3, "RMS computed accurately");

	// Spoken truncation accurately combines finished segments + partial active segment.
	const report = computeSpokenTruncation({
		fullTurnText: "今天风很轻，我在这儿陪你聊会儿天。有什么心事都可以慢慢说！",
		completedSegments: ["今天风很轻，"],
		activeSegmentText: "我在这儿陪你聊会儿天。",
		activePlayedMs: 1000,
		activeTotalMs: 2000,
		completedPlayedMs: 1200,
	});
	assertEqual(report.truncated, true, "partial playback must mark truncated");
	assert(
		report.spokenText.startsWith("今天风很轻，我在这"),
		`unexpected spokenText: ${report.spokenText}`,
	);
	assertEqual(report.playedMs, 2200, "playedMs sums completed + active");
	assert(report.spokenChars < report.totalChars, "spokenChars < totalChars");

	// Regression (P1-3): mid-stream progress must return totalMs=0 (triggering rate fallback) and exclude underrun gaps.
	const spans = [
		{ startSec: 1.0, endSec: 1.4 }, // 400ms spoken
		{ startSec: 2.0, endSec: 2.5 }, // 600ms underrun gap, then 500ms spoken
	];
	const midProg = computeStreamPlaybackProgress(2.2, spans, false);
	assertEqual(midProg.playedMs, 600, "playedMs excludes 600ms underrun gap (400 + 200)");
	assertEqual(midProg.totalMs, 0, "mid-stream totalMs must be 0 so rate estimator is used");
	const midTrunc = computeSpokenTruncation({
		fullTurnText: "这是一段包含二十五个汉字左右用于验证流式打断字数精确估算的完整句子。",
		completedSegments: [],
		activeSegmentText: "这是一段包含二十五个汉字左右用于验证流式打断字数精确估算的完整句子。",
		activePlayedMs: midProg.playedMs,
		activeTotalMs: midProg.totalMs,
	});
	assertEqual(midTrunc.truncated, true, "mid-stream interrupt must mark truncated");
	assert(
		midTrunc.spokenChars >= 2 && midTrunc.spokenChars <= 4,
		`expected ~2-3 spoken chars for 600ms rate fallback, got ${midTrunc.spokenChars}`,
	);
	const doneProg = computeStreamPlaybackProgress(2.6, spans, true);
	assertEqual(doneProg.playedMs, 900, "finished stream playedMs == sum of spans");
	assertEqual(doneProg.totalMs, 900, "finished stream totalMs == sum of spans");
}

function testEnergyVadAndBargeIn(): void {
	const vad = new EnergyVadDetector();

	// Silence stays idle.
	for (let i = 0; i < 10; i++) {
		const d = vad.processFrame(0.005, 50, false);
		assertEqual(d.state, "idle", "silence stays idle");
		assert(!d.triggerBargeIn && !d.commitUtterance, "silence no triggers");
	}

	// Short click burst (<350ms speech) followed by silence is discarded.
	for (let i = 0; i < 4; i++) {
		vad.processFrame(0.04, 50, false); // 200ms onset -> speaking
	}
	let discarded = false;
	for (let i = 0; i < 20; i++) {
		const d = vad.processFrame(0.004, 50, false);
		if (d.discardTooShort) {
			discarded = true;
			break;
		}
	}
	assert(discarded, "short burst must be discarded");

	// Normal speech (600ms) followed by 900ms silence commits utterance.
	let started = false;
	for (let i = 0; i < 12; i++) {
		const d = vad.processFrame(0.045, 50, false);
		if (d.started) {
			started = true;
		}
	}
	assert(started, "normal speech must enter speaking state");
	let committed = false;
	for (let i = 0; i < 20; i++) {
		const d = vad.processFrame(0.003, 50, false);
		if (d.commitUtterance) {
			committed = true;
			break;
		}
	}
	assert(committed, "speech followed by silence must commit utterance");

	// While playback is active with speaker RMS=0.20, acoustic bleed (0.08) must NOT self-trigger,
	// whereas clear human barge-in (0.12 for 160ms < 200ms) MUST trigger barge-in.
	for (let i = 0; i < 10; i++) {
		const d = vad.processFrame(0.08, 40, true, 0.2);
		assert(!d.triggerBargeIn, "speaker bleed below dynamic playbackRms guard must not interrupt");
	}
	let barged = false;
	let bargeElapsed = 0;
	for (let i = 0; i < 5; i++) {
		bargeElapsed += 40;
		const d = vad.processFrame(0.12, 40, true, 0.2);
		if (d.triggerBargeIn) {
			barged = true;
			break;
		}
	}
	assert(
		barged && bargeElapsed <= 200,
		`human barge-in must confirm <200ms (got ${bargeElapsed}ms)`,
	);
	vad.reset();

	// Two-stage Smart Turn semantic probe:
	// 1. Speech (500ms) + 260ms silence triggers probeSemanticTurn; commitFromSemanticTurn commits <300ms.
	for (let i = 0; i < 10; i++) {
		vad.processFrame(0.045, 50, false, 0, true);
	}
	let probeTriggeredAt = -1;
	for (let step = 1; step <= 8; step++) {
		const d = vad.processFrame(0.003, 50, false, 0, true);
		if (d.probeSemanticTurn) {
			probeTriggeredAt = step * 50;
			break;
		}
	}
	assert(
		probeTriggeredAt >= 250 && probeTriggeredAt <= 300,
		`expected semantic probe around 260-300ms, got ${probeTriggeredAt}ms`,
	);
	const semCommit = vad.commitFromSemanticTurn();
	assert(semCommit.commitUtterance, "Smart Turn complete=true must commit immediately");

	// 2. If Smart Turn holds (does not commit), user can pause 1200ms to think without premature cut;
	// if Smart Turn degrades via fallbackToSilenceVad(), VAD falls back cleanly to 850ms silence commit.
	for (let i = 0; i < 10; i++) {
		vad.processFrame(0.045, 50, false, 0, true);
	}
	let prematureCommit = false;
	for (let i = 0; i < 22; i++) {
		// 1100ms thinking pause (> 850ms baseline, < 2200ms semantic hold)
		const d = vad.processFrame(0.003, 50, false, 0, true);
		if (d.commitUtterance) {
			prematureCommit = true;
		}
	}
	assert(!prematureCommit, "Smart Turn hold must allow >1s thinking pause without premature cut");
	vad.fallbackToSilenceVad();
	const fallbackCommit = vad.processFrame(0.003, 50, false, 0, true);
	assert(fallbackCommit.commitUtterance, "fallbackToSilenceVad must seamlessly commit past 850ms");
}

async function waitUntil(predicate: () => boolean, label: string, maxTicks = 80): Promise<void> {
	for (let i = 0; i < maxTicks; i++) {
		if (predicate()) {
			return;
		}
		await Promise.resolve();
		await new Promise((resolve) => setTimeout(resolve, 2));
	}
	throw new Error(`Timed out waiting for: ${label}`);
}

async function testStageMediaControllerAudioQueueAndInterrupt(): Promise<void> {
	const synthCalls: string[] = [];
	const audioPlayed: number[] = [];
	let remoteInterrupts = 0;
	let hangSecondSynth = false;
	let abortedSignals = 0;

	const api: StageMediaApi = {
		async synthesizeVoice(payload, signal) {
			synthCalls.push(payload.text);
			if (hangSecondSynth && synthCalls.length >= 2) {
				await new Promise<void>((_, reject) => {
					signal?.addEventListener("abort", () => {
						abortedSignals += 1;
						reject(new DOMException("aborted", "AbortError"));
					});
				});
			}
			return {
				blob: new Blob([`WAV:${payload.text}`], { type: "audio/wav" }),
				mimeType: "audio/wav",
			};
		},
	};

	const audioResolvers: Array<() => void> = [];
	const controller = new StageMediaController({
		api,
		onInterruptRemote: () => {
			remoteInterrupts += 1;
		},
		playAudioBlob: (blob): AudioPlaybackHandle => {
			audioPlayed.push(blob.size);
			let done: ((r: "ended" | "blocked" | "error") => void) | null = null;
			const promise = new Promise<"ended" | "blocked" | "error">((resolve) => {
				done = resolve;
				audioResolvers.push(() => resolve("ended"));
			});
			return {
				promise,
				stop: () => done?.("ended"),
			};
		},
	});

	// 1. Standard buffered playback transitions idle -> speaking -> idle.
	controller.configure({ ttsEnabled: true });
	controller.beginTurn();
	controller.finishTurn("这是一句纯语音待机演出播报。");
	await waitUntil(() => audioPlayed.length === 1, "audio-only first playback");
	assertEqual(controller.getState().phase, "speaking", "entered speaking phase");
	audioResolvers.shift()?.();
	await waitUntil(() => controller.getState().phase === "idle", "idle after audio completes");

	// 2. Barge-in interrupt aborts in-flight prefetch synthesis and notifies remote once.
	hangSecondSynth = true;
	synthCalls.length = 0;
	controller.beginTurn();
	controller.feedDelta(
		"第一句超过三十二个字的完整口语语音播报内容，确保能在句号处自然切分进入播放。",
	);
	controller.feedDelta("第二句正在后台预取合成。");
	controller.finishTurn();
	await waitUntil(
		() => audioPlayed.length === 2 && synthCalls.length >= 2,
		"first phrase active with second prefetch in-flight",
	);

	controller.interrupt(true);
	await waitUntil(() => abortedSignals === 1, "in-flight prefetch aborted");

	assertEqual(remoteInterrupts, 1, "interrupt triggers remote interrupt callback");
	assertEqual(controller.getState().phase, "idle", "phase reset to idle on interrupt");

	// 3. Regression (P0-2): synchronous beginTurn() + finishTurn() while previous turn is mid-playback
	// must NOT stall the new turn behind the exiting consumer loop.
	hangSecondSynth = false;
	controller.beginTurn();
	controller.finishTurn("上一轮还没播完就被打断。");
	await waitUntil(() => audioPlayed.length === 3, "turn A starts playing");
	controller.beginTurn();
	controller.finishTurn("新一轮必须立刻无缝消费播放。");
	await waitUntil(() => audioPlayed.length === 4, "turn B starts playing immediately");
	assertEqual(
		controller.getState().speakingText,
		"新一轮必须立刻无缝消费播放。",
		"turn B speaking text active",
	);
	audioResolvers.pop()?.();
	await waitUntil(() => controller.getState().phase === "idle", "turn B finishes cleanly to idle");
	controller.dispose();
}

async function testStageMediaAutoplayBlockedUnlockPipeline(): Promise<void> {
	let blockFirstAttempt = true;
	const played: string[] = [];
	const resolvers: Array<() => void> = [];

	const api: StageMediaApi = {
		async synthesizeVoice(payload) {
			return {
				blob: new Blob([payload.text], { type: "audio/wav" }),
				mimeType: "audio/wav",
			};
		},
	};

	const controller = new StageMediaController({
		api,
		playAudioBlob: (blob): AudioPlaybackHandle => {
			let resolveFn: ((res: "ended" | "blocked" | "error") => void) | null = null;
			const promise = new Promise<"ended" | "blocked" | "error">((resolve) => {
				resolveFn = resolve;
				void blob.text().then((txt) => {
					if (blockFirstAttempt) {
						blockFirstAttempt = false;
						resolve("blocked");
						return;
					}
					played.push(txt);
					resolvers.push(() => resolve("ended"));
				});
			});
			return {
				promise,
				stop: () => resolveFn?.("ended"),
			};
		},
	});

	controller.configure({ ttsEnabled: true });
	controller.beginTurn();
	controller.feedDelta(
		"第一句超过三十二个字却被浏览器拦截了自动播放，必须先留在队列里等用户解锁。",
	);
	controller.feedDelta("第二句必须排队等解锁后再播。");
	controller.finishTurn();

	await waitUntil(
		() => controller.getState().autoplayBlocked,
		"autoplayBlocked raised on first sentence",
	);
	assertEqual(played.length, 0, "second sentence must not be dropped while blocked");
	assertEqual(
		controller.getState().phase,
		"speaking",
		"phase remains speaking while awaiting unlock",
	);

	// User clicks unlock: replays first sentence, then continues seamlessly to second sentence, then returns to idle.
	controller.unlockPlayback();
	await waitUntil(() => played.length === 1, "first sentence replays after unlock");
	assertEqual(
		played[0],
		"第一句超过三十二个字却被浏览器拦截了自动播放，必须先留在队列里等用户解锁。",
		"first sentence text matches",
	);
	assertEqual(controller.getState().autoplayBlocked, false, "autoplayBlocked cleared");

	resolvers.shift()?.();
	await waitUntil(() => played.length === 2, "second sentence plays in order");
	assertEqual(played[1], "第二句必须排队等解锁后再播。", "second sentence text matches");

	resolvers.shift()?.();
	await waitUntil(
		() => controller.getState().phase === "idle",
		"returns cleanly to idle after queue drains",
	);
	controller.dispose();
}

async function testStageMediaStreamingPcmAndInterruptionReport(): Promise<void> {
	const streamedTexts: string[] = [];
	const rmsSamples: number[] = [];
	const streamResolvers: Array<() => void> = [];
	let activePlayedMs = 0;

	const api: StageMediaApi = {
		async synthesizeVoice() {
			throw new Error("should use streaming PCM");
		},
		async synthesizeVoiceStream(payload): Promise<SynthesizedVoiceStream> {
			streamedTexts.push(payload.text);
			const stream = new ReadableStream<Uint8Array>({
				start(ctrl) {
					ctrl.enqueue(new Uint8Array([0x00, 0x20, 0x00, 0x20]));
					ctrl.close();
				},
			});
			return {
				stream,
				mimeType: "audio/pcm",
				sampleRate: 24000,
				channels: 1,
				sampleFormat: "s16le",
				device: "rocm-graph",
			};
		},
	};

	const controller = new StageMediaController({
		api,
		onPlaybackRms: (rms) => rmsSamples.push(rms),
		playPcmStream: (_streamRes, onRms): AudioPlaybackHandle => {
			onRms?.(0.18);
			let done: ((r: "ended" | "blocked" | "error") => void) | null = null;
			const promise = new Promise<"ended" | "blocked" | "error">((resolve) => {
				done = resolve;
				streamResolvers.push(() => resolve("ended"));
			});
			return {
				promise,
				stop: () => done?.("ended"),
				getProgress: () => ({ playedMs: activePlayedMs, totalMs: 2000 }),
			};
		},
	});

	controller.configure({ ttsEnabled: true });
	controller.beginTurn();
	controller.feedDelta(
		"今天风很轻，我在这儿陪你聊会儿天，顺便听你讲讲最近发生的新鲜事儿。有什么心事都可以慢慢说！",
	);
	controller.finishTurn();

	await waitUntil(
		() => streamedTexts.length === 1 && streamResolvers.length === 1,
		"first cohesive phrase starts PCM stream playback",
	);
	assertEqual(
		streamedTexts[0],
		"今天风很轻，我在这儿陪你聊会儿天，顺便听你讲讲最近发生的新鲜事儿。",
		"cohesive first phrase streamed immediately",
	);
	assert(
		rmsSamples.some((r) => r >= 0.15),
		"live playback RMS reported to VoiceCallMonitor",
	);

	// Let first phrase complete cleanly, then interrupt mid-way through second phrase.
	activePlayedMs = 1200;
	streamResolvers.shift()?.();
	await waitUntil(
		() => streamedTexts.length === 2 && streamResolvers.length === 1,
		"second phrase starts streaming playback",
	);
	activePlayedMs = 1000; // 50% of 2000ms total

	const report = controller.interrupt(true);
	assertEqual(report.truncated, true, "mid-playback interrupt marks truncated");
	assert(
		report.spokenText.startsWith(
			"今天风很轻，我在这儿陪你聊会儿天，顺便听你讲讲最近发生的新鲜事儿。有什么",
		),
		`expected exact spoken prefix before interrupt, got ${report.spokenText}`,
	);
	assert(report.spokenChars < report.totalChars, "spokenChars strictly less than totalChars");
	assertEqual(rmsSamples[rmsSamples.length - 1], 0, "interrupt resets playback RMS to 0");
	controller.dispose();
}

// Regression (P1-2 & P1-5): non-PCM API stream (audio/mpeg or audio/wav with empty sampleFormat) routes to Blob player,
// and PCM stream blocked by browser autoplay replays cleanly after unlockPlayback() without dropping the phrase.
async function testStreamingApiFallbackAndAutoplayBlockedReplay(): Promise<void> {
	let pcmPlayCount = 0;
	let blobPlayCount = 0;
	const blobResolvers: Array<() => void> = [];
	const pcmResolvers: Array<() => void> = [];
	let mode: "api-mp3" | "pcm-blocked-once" = "api-mp3";
	let blockOnce = true;

	const api: StageMediaApi = {
		async synthesizeVoice() {
			throw new Error("unexpected buffered fallback");
		},
		async synthesizeVoiceStream(): Promise<SynthesizedVoiceStream> {
			if (mode === "api-mp3") {
				return {
					stream: new ReadableStream<Uint8Array>({
						start(ctrl) {
							ctrl.enqueue(new Uint8Array([0x49, 0x44, 0x33, 0x04]));
							ctrl.close();
						},
					}),
					mimeType: "audio/mpeg",
					sampleRate: 24000,
					channels: 1,
					sampleFormat: "",
				};
			}
			return {
				stream: new ReadableStream<Uint8Array>({
					start(ctrl) {
						ctrl.enqueue(new Uint8Array([0x00, 0x20, 0x00, 0x20]));
						ctrl.close();
					},
				}),
				mimeType: "audio/pcm",
				sampleRate: 24000,
				channels: 1,
				sampleFormat: "s16le",
			};
		},
	};

	const controller = new StageMediaController({
		api,
		playAudioBlob: (): AudioPlaybackHandle => {
			blobPlayCount += 1;
			let done: ((r: "ended" | "blocked" | "error") => void) | null = null;
			const promise = new Promise<"ended" | "blocked" | "error">((resolve) => {
				done = resolve;
				blobResolvers.push(() => resolve("ended"));
			});
			return { promise, stop: () => done?.("ended") };
		},
		playPcmStream: (): AudioPlaybackHandle => {
			pcmPlayCount += 1;
			if (blockOnce) {
				blockOnce = false;
				return {
					promise: Promise.resolve("blocked"),
					stop: () => {},
				};
			}
			let done: ((r: "ended" | "blocked" | "error") => void) | null = null;
			const promise = new Promise<"ended" | "blocked" | "error">((resolve) => {
				done = resolve;
				pcmResolvers.push(() => resolve("ended"));
			});
			return { promise, stop: () => done?.("ended") };
		},
	});

	// 1. P1-2: audio/mpeg with empty sampleFormat must go to Blob player, never raw PCM decoder.
	controller.configure({ ttsEnabled: true });
	controller.beginTurn();
	controller.finishTurn("云端音频流自动降级播放。");
	await waitUntil(() => blobPlayCount === 1, "API audio/mpeg routed to playAudioBlob");
	assertEqual(pcmPlayCount, 0, "API audio/mpeg must NEVER invoke playPcmStream");
	blobResolvers.shift()?.();
	await waitUntil(() => controller.getState().phase === "idle", "API blob finished to idle");

	// 2. P1-5: PCM stream blocked on first attempt must re-fetch & replay phrase upon unlockPlayback().
	mode = "pcm-blocked-once";
	controller.beginTurn();
	controller.finishTurn("首句被拦截后点击解锁必须补播。");
	await waitUntil(() => controller.getState().autoplayBlocked, "PCM stream raises autoplayBlocked");
	assertEqual(pcmPlayCount, 1, "first blocked attempt counted");

	controller.unlockPlayback();
	await waitUntil(
		() => pcmPlayCount === 2 && pcmResolvers.length === 1,
		"PCM stream re-fetched & replayed after unlock",
	);
	assertEqual(controller.getState().autoplayBlocked, false, "autoplayBlocked cleared on replay");
	pcmResolvers.shift()?.();
	await waitUntil(
		() => controller.getState().phase === "idle",
		"replayed PCM stream completes to idle",
	);

	// 3. Regression (P1-4): same-tick feedDelta followed immediately by interrupt(false)
	// (mirrors chatClient flushing buffered deltas right before cancelled/interrupted) must emit ZERO TTS fetches.
	let strayFetchCount = 0;
	const zeroFetchCtrl = new StageMediaController({
		api: {
			async synthesizeVoice() {
				strayFetchCount += 1;
				return { blob: new Blob(["x"]), mimeType: "audio/wav" };
			},
			async synthesizeVoiceStream() {
				strayFetchCount += 1;
				return {
					stream: new ReadableStream<Uint8Array>({
						start(c) {
							c.close();
						},
					}),
					mimeType: "audio/pcm",
					sampleRate: 24000,
					channels: 1,
					sampleFormat: "s16le",
				};
			},
		},
	});
	zeroFetchCtrl.configure({ ttsEnabled: true });
	zeroFetchCtrl.beginTurn();
	zeroFetchCtrl.feedDelta("不该触发网络的未播尾部句子。");
	zeroFetchCtrl.interrupt(false);
	await Promise.resolve();
	await new Promise((resolve) => setTimeout(resolve, 15));
	assertEqual(strayFetchCount, 0, "same-tick feedDelta + interrupt must emit zero TTS calls");
	zeroFetchCtrl.dispose();

	// 4. Regression (P1-2): HTTP 499 TTS_INTERRUPTED from streaming endpoint must NOT fall back
	// to buffered synthesizeVoice and must NOT populate state.error.
	let fallbackBufferedCalls = 0;
	const interrupted499Ctrl = new StageMediaController({
		api: {
			async synthesizeVoice() {
				fallbackBufferedCalls += 1;
				return { blob: new Blob(["unexpected-fallback"]), mimeType: "audio/wav" };
			},
			async synthesizeVoiceStream() {
				throw Object.assign(new Error("语音合成已打断"), {
					status: 499,
					code: "TTS_INTERRUPTED",
				});
			},
		},
	});
	interrupted499Ctrl.configure({ ttsEnabled: true });
	interrupted499Ctrl.beginTurn();
	interrupted499Ctrl.finishTurn("外部并发打断返回 499 绝不可回落重播。");
	await waitUntil(
		() => interrupted499Ctrl.getState().phase === "idle",
		"499 interrupted stream settles cleanly to idle",
	);
	assertEqual(
		fallbackBufferedCalls,
		0,
		"HTTP 499 TTS_INTERRUPTED must NOT fall back to buffered synthesizeVoice",
	);
	assertEqual(
		interrupted499Ctrl.getState().error,
		null,
		"HTTP 499 TTS_INTERRUPTED must NOT surface error banner",
	);
	interrupted499Ctrl.dispose();

	controller.dispose();
}

function testSampleAnalyserRms(): void {
	const makeStub = (values: number[]) => ({
		getFloatTimeDomainData(array: Float32Array<ArrayBuffer>): void {
			for (let i = 0; i < array.length; i++) {
				array[i] = values[i] ?? 0;
			}
		},
	});

	// Silence buffer -> exact 0.
	const silentBuf = new Float32Array(new ArrayBuffer(16 * 4));
	assertEqual(sampleAnalyserRms(makeStub([]), silentBuf), 0, "silence RMS is 0");

	// Constant DC 0.5 -> exact 0.5.
	const dcBuf = new Float32Array(new ArrayBuffer(8 * 4));
	const dcRms = sampleAnalyserRms(makeStub([0.5, 0.5, 0.5, 0.5, 0.5, 0.5, 0.5, 0.5]), dcBuf);
	assert(Math.abs(dcRms - 0.5) < 1e-6, `expected DC RMS 0.5, got ${dcRms}`);

	// Full-cycle unit sine wave -> 1 / sqrt(2).
	const n = 64;
	const sineVals = Array.from({ length: n }, (_, k) => Math.sin((2 * Math.PI * k) / n));
	const sineBuf = new Float32Array(new ArrayBuffer(n * 4));
	const sineRms = sampleAnalyserRms(makeStub(sineVals), sineBuf);
	assert(Math.abs(sineRms - Math.SQRT1_2) < 1e-4, `expected sine RMS ~0.7071, got ${sineRms}`);

	// Empty buffer -> 0 (no NaN divide-by-zero).
	const emptyBuf = new Float32Array(new ArrayBuffer(0));
	assertEqual(sampleAnalyserRms(makeStub([]), emptyBuf), 0, "empty buffer RMS is 0");
}

function testAdaptiveNoiseFloorAndAgcHold(): void {
	// 1. Sustained ambient noise floor (0.018 > static 0.014) must adapt so speech commits instead of hanging 20s.
	const vad = new EnergyVadDetector();
	for (let i = 0; i < 12; i++) {
		const d = vad.processFrame(0.018, 50, false);
		assertEqual(d.state, "idle", "ambient 0.018 floor stays idle");
	}
	assert(
		vad.getEffectiveSpeechHoldRms() > 0.018,
		`expected adaptive hold threshold > 0.018, got ${vad.getEffectiveSpeechHoldRms()}`,
	);

	let started = false;
	for (let i = 0; i < 10; i++) {
		const d = vad.processFrame(0.09, 50, false);
		if (d.started) {
			started = true;
		}
	}
	assert(started, "clear speech above ambient noise must start");

	let committedAtMs = -1;
	for (let step = 1; step <= 20; step++) {
		const d = vad.processFrame(0.018, 50, false);
		if (d.commitUtterance) {
			committedAtMs = step * 50;
			break;
		}
	}
	assert(
		committedAtMs > 0 && committedAtMs <= 800,
		`expected commit within 800ms after returning to 0.018 floor, got ${committedAtMs}ms`,
	);

	// 2. Quiet room followed by loud speech (0.12) and AGC-boosted post-speech floor (0.020) commits via peak guard.
	const agcVad = new EnergyVadDetector();
	for (let i = 0; i < 8; i++) {
		agcVad.processFrame(0.004, 50, false);
	}
	for (let i = 0; i < 10; i++) {
		agcVad.processFrame(0.12, 50, false);
	}
	assert(
		agcVad.getEffectiveSpeechHoldRms() > 0.02,
		`expected peak-relative hold > 0.020 after 0.12 speech, got ${agcVad.getEffectiveSpeechHoldRms()}`,
	);
	let agcCommitted = false;
	for (let step = 1; step <= 18; step++) {
		if (agcVad.processFrame(0.02, 50, false).commitUtterance) {
			agcCommitted = true;
			break;
		}
	}
	assert(agcCommitted, "post-speech AGC-boosted 0.020 floor must still commit promptly");
}

async function testVoiceCallMonitorSemanticTurnTimeoutFallback(): Promise<void> {
	const origNavigatorDesc = Object.getOwnPropertyDescriptor(globalThis, "navigator");
	const origAudioCtxDesc = Object.getOwnPropertyDescriptor(globalThis, "AudioContext");
	const origCreateObjUrl = URL.createObjectURL;

	let audioProcessCb:
		| ((ev: { inputBuffer: { getChannelData: (ch: number) => Float32Array } }) => void)
		| null = null;

	class FakeMicAudioContext {
		sampleRate = 16_000;
		state: AudioContextState = "running";
		destination = {} as AudioDestinationNode;
		async resume(): Promise<void> {}
		async close(): Promise<void> {}
		createMediaStreamSource(): MediaStreamAudioSourceNode {
			return { connect() {}, disconnect() {} } as unknown as MediaStreamAudioSourceNode;
		}
		createScriptProcessor(): ScriptProcessorNode {
			const node = {
				connect() {},
				disconnect() {},
				set onaudioprocess(fn:
					| ((ev: { inputBuffer: { getChannelData: (ch: number) => Float32Array } }) => void)
					| null) {
					audioProcessCb = fn;
				},
				get onaudioprocess() {
					return audioProcessCb;
				},
			};
			return node as unknown as ScriptProcessorNode;
		}
		createGain(): GainNode {
			return { gain: { value: 0 }, connect() {}, disconnect() {} } as unknown as GainNode;
		}
	}

	const fakeTrack = {
		stop() {},
		getSettings: () => ({ echoCancellation: true }),
	};
	const fakeStream = {
		getTracks: () => [fakeTrack],
		getAudioTracks: () => [fakeTrack],
	};

	Object.defineProperty(globalThis, "navigator", {
		configurable: true,
		value: {
			mediaDevices: {
				getUserMedia: async () => fakeStream,
			},
		},
	});
	Object.defineProperty(globalThis, "AudioContext", {
		configurable: true,
		value: FakeMicAudioContext,
	});
	URL.createObjectURL = () => "blob:fake-utt";

	try {
		const monitor = new VoiceCallMonitor({
			turnProbeTimeoutMs: 60,
			silenceCommitMs: 300,
			semanticProbeSilenceMs: 120,
			maxSemanticHoldSilenceMs: 5000,
			minUtteranceMs: 250,
		});
		let probeAborted = false;
		let probeCalls = 0;
		let emittedUtterances = 0;

		await monitor.start({
			checkTurn: (_wav, signal) => {
				probeCalls += 1;
				return new Promise((_resolve, reject) => {
					signal.addEventListener("abort", () => {
						probeAborted = true;
						reject(new DOMException("aborted", "AbortError"));
					});
				});
			},
			onUtterance: () => {
				emittedUtterances += 1;
			},
		});

		const pushRms = (amp: number) => {
			// 800 samples @ 16kHz = 50ms per frame.
			const buf = new Float32Array(800);
			buf.fill(amp);
			audioProcessCb?.({ inputBuffer: { getChannelData: () => buf } });
		};

		// Speak for 400ms -> monitor enters speaking state.
		for (let i = 0; i < 8; i++) {
			pushRms(0.08);
		}
		assertEqual(monitor.isSpeaking(), true, "monitor.isSpeaking() true during speech");

		// 150ms silence triggers semantic turn probe which hangs indefinitely.
		for (let i = 0; i < 3; i++) {
			pushRms(0.002);
		}
		assertEqual(probeCalls, 1, "semantic turn probe fired once");

		// Wait past the 60ms probe timeout so VoiceCallMonitor aborts and falls back to silence VAD.
		await waitUntil(() => probeAborted, "hanging checkTurn aborted by timeout guard");

		// Next silence frames reach silenceCommitMs (300ms) and commit utterance cleanly.
		for (let i = 0; i < 6 && emittedUtterances === 0; i++) {
			pushRms(0.002);
		}
		assertEqual(emittedUtterances, 1, "timed-out checkTurn fell back to silence VAD and committed");
		assertEqual(monitor.isSpeaking(), false, "monitor.isSpeaking() returns false after commit");
		monitor.stop();
	} finally {
		if (origNavigatorDesc) {
			Object.defineProperty(globalThis, "navigator", origNavigatorDesc);
		} else {
			Reflect.deleteProperty(globalThis, "navigator");
		}
		if (origAudioCtxDesc) {
			Object.defineProperty(globalThis, "AudioContext", origAudioCtxDesc);
		} else {
			Reflect.deleteProperty(globalThis, "AudioContext");
		}
		URL.createObjectURL = origCreateObjUrl;
	}
}

async function testDefaultPcmStreamDrainedPrefetchAndNoCancelAfterEof(): Promise<void> {
	const origAudioCtxDesc = Object.getOwnPropertyDescriptor(globalThis, "AudioContext");

	class FakePlaybackAudioContext {
		sampleRate: number;
		currentTime = 0;
		state: AudioContextState = "running";
		destination = {} as AudioDestinationNode;
		constructor(opts?: { sampleRate?: number }) {
			this.sampleRate = opts?.sampleRate ?? 24_000;
		}
		async resume(): Promise<void> {}
		async close(): Promise<void> {}
		createAnalyser(): AnalyserNode {
			return {
				fftSize: 512,
				connect() {},
				disconnect() {},
				getFloatTimeDomainData(arr: Float32Array) {
					arr.fill(0.1);
				},
			} as unknown as AnalyserNode;
		}
		createBuffer(_ch: number, length: number, sr: number): AudioBuffer {
			const data = new Float32Array(length);
			return {
				duration: length / sr,
				getChannelData: () => data,
			} as unknown as AudioBuffer;
		}
		createBufferSource(): AudioBufferSourceNode {
			return {
				buffer: null,
				onended: null,
				connect() {},
				disconnect() {},
				start() {},
				stop() {},
			} as unknown as AudioBufferSourceNode;
		}
	}

	Object.defineProperty(globalThis, "AudioContext", {
		configurable: true,
		value: FakePlaybackAudioContext,
	});

	try {
		const requestedTexts: string[] = [];
		const cancelFlags: boolean[] = [];

		const api: StageMediaApi = {
			async synthesizeVoice() {
				throw new Error("expected streaming PCM path");
			},
			async synthesizeVoiceStream(payload): Promise<SynthesizedVoiceStream> {
				const idx = requestedTexts.length;
				requestedTexts.push(payload.text);
				cancelFlags.push(false);
				const stream = new ReadableStream<Uint8Array>({
					start(ctrl) {
						// 12,000 samples (24,000 bytes) @ 24kHz = 500ms of PCM playback buffer.
						const pcm500ms = new Uint8Array(24_000);
						pcm500ms.fill(0x10);
						ctrl.enqueue(pcm500ms);
						if (idx === 0) {
							// Close sentence 1 HTTP stream immediately while 500ms audio is still playing.
							ctrl.close();
						}
					},
					cancel() {
						cancelFlags[idx] = true;
					},
				});
				return {
					stream,
					mimeType: "audio/pcm",
					sampleRate: 24_000,
					channels: 1,
					sampleFormat: "s16le",
					device: "rocm-graph",
				};
			},
		};

		// Omit custom playPcmStream so StageMediaController exercises the real defaultPlayPcmStream implementation.
		const controller = new StageMediaController({ api });
		controller.configure({ ttsEnabled: true });
		controller.beginTurn();
		controller.feedDelta(
			"第一句超过三十二个字的完整流式播报先读完，让系统立刻把下一句的语音预取拉起来。第二句应该立刻预取。",
		);
		controller.finishTurn();

		// Sentence 2 must be prefetched BEFORE sentence 1 finishes its 500ms Web Audio playback.
		await waitUntil(
			() => requestedTexts.length === 2,
			"sentence 2 prefetched immediately upon sentence 1 stream EOF",
		);
		assertEqual(
			controller.getState().speakingText,
			"第一句超过三十二个字的完整流式播报先读完，让系统立刻把下一句的语音预取拉起来。",
			"sentence 1 is still actively playing while sentence 2 prefetches",
		);
		assertEqual(
			cancelFlags[0],
			false,
			"EOF stream must NOT invoke reader.cancel() (avoids net::ERR_ABORTED)",
		);

		// Barge-in interrupt while sentence 2 is prefetched in flight must cancel sentence 2 cleanly.
		controller.interrupt(false);
		await waitUntil(
			() => cancelFlags[1] === true,
			"interrupt cancels prefetched sentence 2 stream",
		);
		controller.dispose();

		// P1-3 regression: autoplay-blocked AudioContext exits BEFORE getReader() and MUST still cancel
		// the underlying HTTP PCM stream so backend GPU TTS lock never leaks/deadlocks on unlock retry.
		let blockedStreamCanceled = false;
		class SuspendedAudioContext extends FakePlaybackAudioContext {
			override state: AudioContextState = "suspended";
			override async resume(): Promise<void> {
				// Remains suspended (simulates browser autoplay gate).
			}
		}
		Object.defineProperty(globalThis, "AudioContext", {
			configurable: true,
			value: SuspendedAudioContext,
		});
		const blockedCtrl = new StageMediaController({
			api: {
				async synthesizeVoice() {
					throw new Error("expected streaming PCM path");
				},
				async synthesizeVoiceStream(): Promise<SynthesizedVoiceStream> {
					return {
						stream: new ReadableStream<Uint8Array>({
							start(ctrl) {
								ctrl.enqueue(new Uint8Array(4096));
							},
							cancel() {
								blockedStreamCanceled = true;
							},
						}),
						mimeType: "audio/pcm",
						sampleRate: 24_000,
						channels: 1,
						sampleFormat: "s16le",
					};
				},
			},
		});
		blockedCtrl.configure({ ttsEnabled: true });
		blockedCtrl.beginTurn();
		blockedCtrl.finishTurn("浏览器拦截自动播放时必须取消底层流释放锁。");
		await waitUntil(
			() => blockedCtrl.getState().autoplayBlocked && blockedStreamCanceled,
			"autoplay-blocked PCM stream canceled before getReader()",
		);
		blockedCtrl.dispose();
	} finally {
		if (origAudioCtxDesc) {
			Object.defineProperty(globalThis, "AudioContext", origAudioCtxDesc);
		} else {
			Reflect.deleteProperty(globalThis, "AudioContext");
		}
	}
}

async function testVoiceCallMonitorMicSilentDetection(): Promise<void> {
	const origNavigatorDesc = Object.getOwnPropertyDescriptor(globalThis, "navigator");
	const origAudioCtxDesc = Object.getOwnPropertyDescriptor(globalThis, "AudioContext");
	const origCreateObjUrl = URL.createObjectURL;

	let audioProcessCb:
		| ((ev: { inputBuffer: { getChannelData: (ch: number) => Float32Array } }) => void)
		| null = null;

	class FakeMicAudioContext {
		sampleRate = 16_000;
		state: AudioContextState = "running";
		destination = {} as AudioDestinationNode;
		async resume(): Promise<void> {}
		async close(): Promise<void> {}
		createMediaStreamSource(): MediaStreamAudioSourceNode {
			return { connect() {}, disconnect() {} } as unknown as MediaStreamAudioSourceNode;
		}
		createScriptProcessor(): ScriptProcessorNode {
			const node = {
				connect() {},
				disconnect() {},
				set onaudioprocess(fn:
					| ((ev: { inputBuffer: { getChannelData: (ch: number) => Float32Array } }) => void)
					| null) {
					audioProcessCb = fn;
				},
				get onaudioprocess() {
					return audioProcessCb;
				},
			};
			return node as unknown as ScriptProcessorNode;
		}
		createGain(): GainNode {
			return { gain: { value: 0 }, connect() {}, disconnect() {} } as unknown as GainNode;
		}
	}

	const fakeTrack = {
		stop() {},
		getSettings: () => ({ echoCancellation: true }),
	};
	const fakeStream = {
		getTracks: () => [fakeTrack],
		getAudioTracks: () => [fakeTrack],
	};

	Object.defineProperty(globalThis, "navigator", {
		configurable: true,
		value: {
			mediaDevices: {
				getUserMedia: async () => fakeStream,
			},
		},
	});
	Object.defineProperty(globalThis, "AudioContext", {
		configurable: true,
		value: FakeMicAudioContext,
	});
	URL.createObjectURL = () => "blob:fake-silent-test";

	const pushRms = (amp: number) => {
		// 800 samples @ 16kHz = 50ms per frame.
		const buf = new Float32Array(800);
		buf.fill(amp);
		audioProcessCb?.({ inputBuffer: { getChannelData: () => buf } });
	};

	try {
		// 1. Sustained silence past micSilentThresholdMs triggers onMicSilent(true) once,
		//    human voice immediately clears it with onMicSilent(false),
		//    and playbackActive / silenceAlertSuppressed / paused suppress false silence alerts and restart timer cleanly.
		const events: boolean[] = [];
		const speechStates: boolean[] = [];
		const monitor = new VoiceCallMonitor({
			micSilentThresholdMs: 250,
			silenceCommitMs: 200,
			minUtteranceMs: 150,
		});
		await monitor.start({
			onMicSilent: (silent) => {
				events.push(silent);
			},
			onSpeechStateChange: (speaking) => {
				speechStates.push(speaking);
			},
		});

		// 200ms silence (< 250ms) -> no alert yet.
		for (let i = 0; i < 4; i++) {
			pushRms(0);
		}
		assertEqual(events.length, 0, "silence below threshold must not trigger alert");

		// 250ms silence -> triggers true exactly once even with extra silent frames.
		pushRms(0);
		pushRms(0.001);
		pushRms(0);
		assertEqual(events.length, 1, "alert triggers once when threshold reached");
		assertEqual(events[0], true, "first alert event is true");

		// Human voice arrives -> immediately clears alert with false.
		pushRms(0.08);
		assertEqual(events.length, 2, "voice arrival immediately emits clear event");
		assertEqual(events[1], false, "voice arrival clears mic silent alert");

		// Complete a brief utterance -> returning to idle restarts silence timer from 0.
		for (let i = 0; i < 5; i++) {
			pushRms(0.08);
		}
		for (let i = 0; i < 5; i++) {
			pushRms(0.001);
		}
		assertEqual(monitor.isSpeaking(), false, "utterance finished back to idle");
		assertEqual(events.length, 2, "no false silent alert during or immediately after utterance");

		// Trigger silent alert again, then enter playbackActive(true) -> clears alert & blocks new ones.
		for (let i = 0; i < 5; i++) {
			pushRms(0);
		}
		assertEqual(events.length, 3, "re-alerts after 250ms post-utterance silence");
		assertEqual(events[2], true, "post-utterance alert is true");

		monitor.setPlaybackActive(true);
		assertEqual(events.length, 4, "setPlaybackActive(true) clears active silence alert");
		assertEqual(events[3], false, "setPlaybackActive(true) emits false");

		// 600ms of silence frames during playback must NEVER raise micSilent.
		for (let i = 0; i < 12; i++) {
			pushRms(0);
		}
		await new Promise((resolve) => setTimeout(resolve, 40));
		assertEqual(events.length, 4, "playbackActive suppresses mic silent alerts");

		// Leaving playback restarts timer from 0: 200ms stays quiet, 250ms raises alert.
		monitor.setPlaybackActive(false);
		for (let i = 0; i < 4; i++) {
			pushRms(0);
		}
		assertEqual(events.length, 4, "post-playback 200ms stays below threshold");
		pushRms(0);
		assertEqual(events.length, 5, "post-playback 250ms triggers alert");
		assertEqual(events[4], true, "post-playback alert is true");

		// Pausing clears active alert and suppresses silence tracking until unpaused.
		monitor.setPaused(true);
		assertEqual(events.length, 6, "setPaused(true) clears active silence alert");
		assertEqual(events[5], false, "setPaused(true) emits false");
		for (let i = 0; i < 8; i++) {
			pushRms(0);
		}
		assertEqual(events.length, 6, "paused monitor ignores silent frames");

		monitor.setPaused(false);
		for (let i = 0; i < 5; i++) {
			pushRms(0);
		}
		assertEqual(events.length, 7, "unpaused monitor re-alerts at threshold");
		assertEqual(events[6], true, "unpaused alert is true");

		// setSilenceAlertSuppressed(true) immediately clears active alert and blocks silence alerts
		// during transcribing/generating/synthesizing WITHOUT impairing normal speech / barge-in VAD.
		monitor.setSilenceAlertSuppressed(true);
		assertEqual(events.length, 8, "setSilenceAlertSuppressed(true) clears active silence alert");
		assertEqual(events[7], false, "setSilenceAlertSuppressed(true) emits false");

		// 600ms of silence frames (> 250ms threshold) while suppressed must NOT trigger onMicSilent(true).
		for (let i = 0; i < 12; i++) {
			pushRms(0);
		}
		await new Promise((resolve) => setTimeout(resolve, 40));
		assertEqual(events.length, 8, "silenceAlertSuppressed suppresses mic silent alerts");

		// Speech frames while suppressed must still trigger onSpeechStateChange(true) normally.
		const prevSpeechLen = speechStates.length;
		for (let i = 0; i < 5; i++) {
			pushRms(0.08);
		}
		assertEqual(
			monitor.isSpeaking(),
			true,
			"silenceAlertSuppressed does not block normal speech detection",
		);
		assert(
			speechStates.slice(prevSpeechLen).includes(true),
			"onSpeechStateChange(true) still fires while silence alert is suppressed",
		);
		// Finish utterance back to idle while still suppressed -> still no silence alert.
		for (let i = 0; i < 10; i++) {
			pushRms(0.001);
		}
		assertEqual(monitor.isSpeaking(), false, "suppressed speech finishes cleanly to idle");
		assertEqual(events.length, 8, "post-speech silence while still suppressed does not alert");

		// Unsuppressing restarts silence timer from 0: 200ms stays quiet, 250ms raises alert.
		monitor.setSilenceAlertSuppressed(false);
		for (let i = 0; i < 4; i++) {
			pushRms(0);
		}
		assertEqual(events.length, 8, "post-unsuppress 200ms stays below threshold");
		// Redundant setSilenceAlertSuppressed(false) must not starve accumulated silence.
		monitor.setSilenceAlertSuppressed(false);
		pushRms(0);
		assertEqual(events.length, 9, "post-unsuppress 250ms triggers alert");
		assertEqual(events[8], true, "post-unsuppress alert is true");

		// stop() while alerted clears timer/state/suppression and emits onMicSilent(false).
		monitor.setSilenceAlertSuppressed(true);
		assertEqual(events.length, 10, "re-suppressing active alert clears it");
		assertEqual(events[9], false, "re-suppress emits false");
		monitor.stop();
		assertEqual(events.length, 10, "stop() after alert already cleared emits no extra false");

		// Verify stop() reset silenceAlertSuppressed so a subsequent session tracks silence normally.
		const nextSessionEvents: boolean[] = [];
		await monitor.start({
			onMicSilent: (silent) => {
				nextSessionEvents.push(silent);
			},
		});
		for (let i = 0; i < 5; i++) {
			pushRms(0);
		}
		assertEqual(
			nextSessionEvents.length,
			1,
			"new session after stop() tracks silence without leaked suppression",
		);
		assertEqual(nextSessionEvents[0], true, "new session silence alert is true");
		monitor.stop();
		assertEqual(nextSessionEvents.length, 2, "stop() while alerted emits clear callback");
		assertEqual(nextSessionEvents[1], false, "stop() clears active mic silent alert");

		// 2. Watchdog fallback: stalled driver emitting zero onaudioprocess frames still triggers onMicSilent(true),
		//    and stop() cancels pending watchdog cleanly with no stray callbacks.
		const stalledEvents: boolean[] = [];
		const stalledMonitor = new VoiceCallMonitor({ micSilentThresholdMs: 70 });
		await stalledMonitor.start({
			onMicSilent: (silent) => {
				stalledEvents.push(silent);
			},
		});
		await waitUntil(
			() => stalledEvents.length === 1 && stalledEvents[0] === true,
			"watchdog triggers onMicSilent(true) when audio callback stalls",
		);
		stalledMonitor.stop();
		assertEqual(stalledEvents.length, 2, "stop() after watchdog alert emits false");
		assertEqual(stalledEvents[1], false, "stop() emits false after watchdog alert");

		// Stop before threshold must cancel watchdog and never fire true or spurious false.
		const cancelledEvents: boolean[] = [];
		const cancelledMonitor = new VoiceCallMonitor({ micSilentThresholdMs: 60 });
		await cancelledMonitor.start({
			onMicSilent: (silent) => {
				cancelledEvents.push(silent);
			},
		});
		cancelledMonitor.stop();
		await new Promise((resolve) => setTimeout(resolve, 110));
		assertEqual(
			cancelledEvents.length,
			0,
			"stop() before threshold cancels watchdog without emitting stray callbacks",
		);
	} finally {
		if (origNavigatorDesc) {
			Object.defineProperty(globalThis, "navigator", origNavigatorDesc);
		} else {
			Reflect.deleteProperty(globalThis, "navigator");
		}
		if (origAudioCtxDesc) {
			Object.defineProperty(globalThis, "AudioContext", origAudioCtxDesc);
		} else {
			Reflect.deleteProperty(globalThis, "AudioContext");
		}
		URL.createObjectURL = origCreateObjUrl;
	}
}

async function testStageMediaControllerDiagnosticsAndRedaction(): Promise<void> {
	const origAudioCtxDesc = Object.getOwnPropertyDescriptor(globalThis, "AudioContext");
	const events: ClientDiagnosticEvent[] = [];
	const secretPhrases = [
		"绝密流式回退测试台词ALPHA",
		"绝密合成报错台词BETA",
		"绝密自动播放拦截台词GAMMA",
		"绝密播放错误台词DELTA",
		"绝密打断截断台词EPSILON",
	];

	// 1. Streaming fallback -> buffered play ended + buffered synth error.
	let failBuffered = false;
	const fallbackCtrl = new StageMediaController({
		api: {
			async synthesizeVoiceStream() {
				throw new Error("stream endpoint 503 unavailable");
			},
			async synthesizeVoice(payload) {
				if (failBuffered) {
					throw new Error("buffered synth 500 boom");
				}
				return {
					blob: new Blob([`WAV:${payload.text}`], { type: "audio/wav" }),
					mimeType: "audio/wav",
					audioDurationMs: 1200,
				};
			},
		},
		onDiagnostic: (ev) => events.push(ev),
		playAudioBlob: (): AudioPlaybackHandle => ({
			promise: Promise.resolve("ended"),
			stop: () => {},
			getProgress: () => ({ playedMs: 1180, totalMs: 1200 }),
		}),
		playPcmStream: (): AudioPlaybackHandle => ({
			promise: Promise.resolve("ended"),
			stop: () => {},
		}),
	});
	fallbackCtrl.configure({ ttsEnabled: true });
	fallbackCtrl.beginTurn();
	fallbackCtrl.finishTurn(secretPhrases[0]);
	await waitUntil(
		() => events.some((e) => e.event === "tts_play_done" && e.meta?.outcome === "ended"),
		"fallback buffered playback ended diagnostic emitted",
	);
	const fallbackEv = events.find((e) => e.event === "tts_stream_fallback");
	assert(fallbackEv, "expected tts_stream_fallback diagnostic");
	assertEqual(fallbackEv.level, "warn", "tts_stream_fallback level is warn");
	assertEqual(fallbackEv.category, "voice", "tts_stream_fallback category is voice");
	assert(
		fallbackEv.detail?.includes("503"),
		`expected fallback detail to carry error reason, got ${fallbackEv.detail}`,
	);
	assertEqual(
		fallbackEv.meta?.chars,
		Array.from(secretPhrases[0]).length,
		"tts_stream_fallback records exact char count",
	);

	const endedEv = events.find((e) => e.event === "tts_play_done" && e.meta?.outcome === "ended");
	assert(endedEv, "expected ended tts_play_done diagnostic");
	assertEqual(endedEv.level, "info", "ended tts_play_done level is info");
	assertEqual(endedEv.meta?.kind, "audio", "ended tts_play_done kind is audio");
	assertEqual(endedEv.meta?.playedMs, 1180, "ended tts_play_done playedMs");
	assertEqual(endedEv.meta?.totalMs, 1200, "ended tts_play_done totalMs");

	// Buffered synth failure emits tts_synth_error.
	failBuffered = true;
	fallbackCtrl.beginTurn();
	fallbackCtrl.finishTurn(secretPhrases[1]);
	await waitUntil(
		() => events.some((e) => e.event === "tts_synth_error"),
		"tts_synth_error diagnostic emitted",
	);
	const synthErrEv = events.find((e) => e.event === "tts_synth_error");
	assert(synthErrEv, "expected tts_synth_error diagnostic");
	assertEqual(synthErrEv.level, "error", "tts_synth_error level is error");
	assertEqual(synthErrEv.category, "voice", "tts_synth_error category is voice");
	assert(
		synthErrEv.detail?.includes("500 boom"),
		`expected synth error detail, got ${synthErrEv.detail}`,
	);
	assertEqual(
		synthErrEv.meta?.chars,
		Array.from(secretPhrases[1]).length,
		"tts_synth_error records char count",
	);
	fallbackCtrl.dispose();

	// 2. Real defaultPlayPcmStream autoplay-blocked & zero-sample playback error diagnostics.
	class SuspendedDiagAudioContext {
		sampleRate = 24_000;
		currentTime = 0;
		state: AudioContextState = "suspended";
		destination = {} as AudioDestinationNode;
		async resume(): Promise<void> {}
		async close(): Promise<void> {}
	}
	class RunningDiagAudioContext {
		sampleRate = 24_000;
		currentTime = 0;
		state: AudioContextState = "running";
		destination = {} as AudioDestinationNode;
		async resume(): Promise<void> {}
		async close(): Promise<void> {}
	}
	try {
		Object.defineProperty(globalThis, "AudioContext", {
			configurable: true,
			value: SuspendedDiagAudioContext,
		});
		const blockedCtrl = new StageMediaController({
			api: {
				async synthesizeVoice() {
					throw new Error("unexpected buffered");
				},
				async synthesizeVoiceStream(): Promise<SynthesizedVoiceStream> {
					return {
						stream: new ReadableStream<Uint8Array>({
							start(ctrl) {
								ctrl.enqueue(new Uint8Array(1024));
								ctrl.close();
							},
						}),
						mimeType: "audio/pcm",
						sampleRate: 24_000,
						channels: 1,
						sampleFormat: "s16le",
					};
				},
			},
			onDiagnostic: (ev) => events.push(ev),
		});
		blockedCtrl.configure({ ttsEnabled: true });
		blockedCtrl.beginTurn();
		blockedCtrl.finishTurn(secretPhrases[2]);
		await waitUntil(
			() => events.some((e) => e.event === "tts_play_done" && e.meta?.outcome === "blocked"),
			"blocked tts_play_done diagnostic emitted",
		);
		const blockedEv = events.find(
			(e) => e.event === "tts_play_done" && e.meta?.outcome === "blocked",
		);
		assert(blockedEv, "expected blocked tts_play_done event");
		assertEqual(blockedEv.level, "warn", "blocked tts_play_done level is warn");
		assertEqual(blockedEv.meta?.kind, "pcm-stream", "blocked kind is pcm-stream");
		assert(
			blockedEv.detail?.includes("autoplay"),
			`expected blocked detail reason, got ${blockedEv.detail}`,
		);
		blockedCtrl.dispose();

		Object.defineProperty(globalThis, "AudioContext", {
			configurable: true,
			value: RunningDiagAudioContext,
		});
		const emptyPcmCtrl = new StageMediaController({
			api: {
				async synthesizeVoice() {
					throw new Error("unexpected buffered");
				},
				async synthesizeVoiceStream(): Promise<SynthesizedVoiceStream> {
					return {
						stream: new ReadableStream<Uint8Array>({
							start(ctrl) {
								ctrl.close();
							},
						}),
						mimeType: "audio/pcm",
						sampleRate: 24_000,
						channels: 1,
						sampleFormat: "s16le",
					};
				},
			},
			onDiagnostic: (ev) => events.push(ev),
		});
		emptyPcmCtrl.configure({ ttsEnabled: true });
		emptyPcmCtrl.beginTurn();
		emptyPcmCtrl.finishTurn(secretPhrases[3]);
		await waitUntil(
			() => events.some((e) => e.event === "tts_play_done" && e.meta?.outcome === "error"),
			"error tts_play_done diagnostic emitted for empty PCM stream",
		);
		const errPlayEv = events.find(
			(e) => e.event === "tts_play_done" && e.meta?.outcome === "error",
		);
		assert(errPlayEv, "expected error tts_play_done event");
		assertEqual(errPlayEv.level, "error", "error tts_play_done level is error");
		assertEqual(errPlayEv.meta?.kind, "pcm-stream", "error kind is pcm-stream");
		assert(
			errPlayEv.detail?.includes("zero audio samples"),
			`expected detailed empty-stream error reason, got ${errPlayEv.detail}`,
		);
		emptyPcmCtrl.dispose();
	} finally {
		if (origAudioCtxDesc) {
			Object.defineProperty(globalThis, "AudioContext", origAudioCtxDesc);
		} else {
			Reflect.deleteProperty(globalThis, "AudioContext");
		}
	}

	// 3. Turn interruption emits tts_turn_interrupted with truncation stats and zero plaintext.
	let pendingStop: (() => void) | null = null;
	const interruptCtrl = new StageMediaController({
		api: {
			async synthesizeVoice(payload) {
				return {
					blob: new Blob([payload.text], { type: "audio/wav" }),
					mimeType: "audio/wav",
					audioDurationMs: 2000,
				};
			},
		},
		onDiagnostic: (ev) => events.push(ev),
		playAudioBlob: (): AudioPlaybackHandle => {
			let resolveFn: ((r: "ended" | "blocked" | "error") => void) | null = null;
			const promise = new Promise<"ended" | "blocked" | "error">((resolve) => {
				resolveFn = resolve;
				pendingStop = () => resolve("ended");
			});
			return {
				promise,
				stop: () => resolveFn?.("ended"),
				getProgress: () => ({ playedMs: 600, totalMs: 2000 }),
			};
		},
	});
	interruptCtrl.configure({ ttsEnabled: true });
	interruptCtrl.beginTurn();
	interruptCtrl.finishTurn(secretPhrases[4]);
	await waitUntil(() => pendingStop !== null, "interruptible playback active");
	interruptCtrl.interrupt(true);
	const intEv = events.find(
		(e) => e.event === "tts_turn_interrupted" && e.meta?.notifyRemote === true,
	);
	assert(intEv, "expected tts_turn_interrupted diagnostic");
	assertEqual(intEv.level, "info", "tts_turn_interrupted level is info");
	assertEqual(intEv.category, "voice", "tts_turn_interrupted category is voice");
	assertEqual(intEv.meta?.truncated, true, "interrupted mid-way marks truncated");
	assertEqual(intEv.meta?.playedMs, 600, "interrupted playedMs matches progress");
	assertEqual(
		intEv.meta?.totalChars,
		Array.from(secretPhrases[4]).length,
		"interrupted totalChars matches phrase length",
	);
	assert(
		typeof intEv.meta?.spokenChars === "number" &&
			intEv.meta.spokenChars > 0 &&
			intEv.meta.spokenChars < Array.from(secretPhrases[4]).length,
		`expected partial spokenChars, got ${String(intEv.meta?.spokenChars)}`,
	);
	interruptCtrl.dispose();

	// 4. Privacy invariant: serialized diagnostics must NEVER contain raw spoken dialogue text.
	const serialized = JSON.stringify(events);
	for (const phrase of secretPhrases) {
		assert(
			!serialized.includes(phrase),
			`diagnostic events leaked raw spoken plaintext: ${phrase}`,
		);
	}
	for (const token of ["ALPHA", "BETA", "GAMMA", "DELTA", "EPSILON", "绝密"]) {
		assert(!serialized.includes(token), `diagnostic events leaked plaintext fragment: ${token}`);
	}
}

async function testStageMediaControllerClearError(): Promise<void> {
	let lastError: string | null = null;
	const ctrl = new StageMediaController({
		api: {
			async synthesizeVoice() {
				throw new Error("TTS 合成失败");
			},
		},
		onStateChange: (st) => {
			lastError = st.error;
		},
	});
	ctrl.configure({ ttsEnabled: true });
	ctrl.beginTurn();
	ctrl.finishTurn("测试出错后可清除。");
	await waitUntil(() => ctrl.getState().error !== null, "synthesis failure sets error state");
	assertEqual(lastError, "TTS 合成失败", "error state propagated to listener");

	ctrl.clearError();
	assertEqual(ctrl.getState().error, null, "clearError clears controller error state");
	assertEqual(lastError, null, "clearError emits cleared error to listener");
	// Calling clearError again while already null is a safe no-op.
	ctrl.clearError();
	ctrl.dispose();
}

async function main(): Promise<void> {
	testSentenceSplitter();
	testStageDirectionSilentAndSpeakableHelpers();
	testPcmDecoderAndSpokenTruncation();
	testSampleAnalyserRms();
	testEnergyVadAndBargeIn();
	testAdaptiveNoiseFloorAndAgcHold();
	await testVoiceCallMonitorSemanticTurnTimeoutFallback();
	await testVoiceCallMonitorMicSilentDetection();
	await testStageMediaControllerAudioQueueAndInterrupt();
	await testStageMediaAutoplayBlockedUnlockPipeline();
	await testStageMediaStreamingPcmAndInterruptionReport();
	await testStreamingApiFallbackAndAutoplayBlockedReplay();
	await testDefaultPcmStreamDrainedPrefetchAndNoCancelAfterEof();
	await testStageMediaControllerDiagnosticsAndRedaction();
	await testStageMediaControllerClearError();
	console.log("PASS: shared/src/audio.test.ts (15 test suites passed)");
}

await main();
