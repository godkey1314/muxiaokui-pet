import type { SynthesizedVoiceStream } from "../protocol.ts";
import {
	type AudioPlaybackProgress,
	type StreamAudioSpan,
	computeStreamPlaybackProgress,
} from "./spokenText.ts";
import { pcm16LeChunkToFloat32 } from "./wavCodec.ts";

export interface AudioPlaybackHandle {
	promise: Promise<"ended" | "blocked" | "error">;
	stop: () => void;
	getProgress?: () => AudioPlaybackProgress;
	getLastError?: () => string | null;
	getScheduledMs?: () => number;
}

export function sampleAnalyserRms(
	analyser: Pick<AnalyserNode, "getFloatTimeDomainData">,
	buf: Float32Array<ArrayBuffer>,
): number {
	analyser.getFloatTimeDomainData(buf);
	let sumSq = 0;
	for (let i = 0; i < buf.length; i++) {
		const s = buf[i] ?? 0;
		sumSq += s * s;
	}
	return buf.length > 0 ? Math.sqrt(sumSq / buf.length) : 0;
}

export function defaultPlayAudioBlob(
	blob: Blob,
	createUrl: (b: Blob) => string,
	revokeUrl: (u: string) => void,
	onRms?: (rms: number) => void,
): AudioPlaybackHandle {
	const url = createUrl(blob);
	let audio: HTMLAudioElement | null = new Audio(url);
	let audioCtx: AudioContext | null = null;
	let sourceNode: MediaElementAudioSourceNode | null = null;
	let analyser: AnalyserNode | null = null;
	let rmsTimer: number | null = null;
	let settled = false;
	let resolveRef: ((res: "ended" | "blocked" | "error") => void) | null = null;
	let lastPlayedMs = 0;
	let lastTotalMs = 0;
	let lastError: string | null = null;

	const snapshotProgress = (): AudioPlaybackProgress => {
		if (audio) {
			if (Number.isFinite(audio.currentTime) && audio.currentTime >= 0) {
				lastPlayedMs = Math.round(audio.currentTime * 1000);
			}
			if (Number.isFinite(audio.duration) && audio.duration > 0) {
				lastTotalMs = Math.round(audio.duration * 1000);
			}
		}
		return { playedMs: lastPlayedMs, totalMs: lastTotalMs };
	};

	const cleanup = () => {
		snapshotProgress();
		if (rmsTimer !== null) {
			window.clearInterval(rmsTimer);
			rmsTimer = null;
		}
		onRms?.(0);
		if (sourceNode) {
			try {
				sourceNode.disconnect();
			} catch {
				// Ignore disconnect errors during teardown.
			}
			sourceNode = null;
		}
		if (analyser) {
			try {
				analyser.disconnect();
			} catch {
				// Ignore disconnect errors during teardown.
			}
			analyser = null;
		}
		if (audioCtx) {
			const ctx = audioCtx;
			audioCtx = null;
			void ctx.close().catch(() => {});
		}
		if (audio) {
			audio.pause();
			audio.onended = null;
			audio.onerror = null;
			audio.src = "";
			audio = null;
		}
		revokeUrl(url);
	};

	const finish = (outcome: "ended" | "blocked" | "error", errorReason?: string) => {
		if (settled) {
			return;
		}
		if (errorReason) {
			lastError = errorReason;
		}
		settled = true;
		cleanup();
		resolveRef?.(outcome);
	};

	const promise = new Promise<"ended" | "blocked" | "error">((resolve) => {
		resolveRef = resolve;
		if (!audio) {
			finish("error", "HTMLAudioElement unavailable");
			return;
		}
		const activeAudio = audio;
		let useAnalyser = false;
		if (onRms && typeof AudioContext !== "undefined") {
			let createdCtx: AudioContext | null = null;
			try {
				createdCtx = new AudioContext();
				audioCtx = createdCtx;
				const src = createdCtx.createMediaElementSource(activeAudio);
				const node = createdCtx.createAnalyser();
				node.fftSize = 512;
				src.connect(node);
				node.connect(createdCtx.destination);
				sourceNode = src;
				analyser = node;
				useAnalyser = true;
			} catch {
				if (createdCtx) {
					void createdCtx.close().catch(() => {});
				}
				audioCtx = null;
				sourceNode = null;
				analyser = null;
			}
		}
		activeAudio.onended = () => finish("ended");
		activeAudio.onerror = () => {
			const mediaErr = activeAudio.error;
			const reason = mediaErr
				? `audio element error code=${mediaErr.code}${mediaErr.message ? `: ${mediaErr.message}` : ""}`
				: "audio element playback error";
			finish("error", reason);
		};

		void (async () => {
			if (useAnalyser && audioCtx && audioCtx.state === "suspended") {
				await audioCtx.resume().catch(() => {});
				if (settled) {
					return;
				}
				if (audioCtx.state === "suspended") {
					finish("blocked", "AudioContext suspended by autoplay policy");
					return;
				}
			}
			try {
				await activeAudio.play();
				if (settled) {
					return;
				}
				if (useAnalyser && analyser) {
					const activeAnalyser = analyser;
					const buf = new Float32Array(activeAnalyser.fftSize);
					rmsTimer = window.setInterval(() => {
						if (!settled) {
							onRms?.(sampleAnalyserRms(activeAnalyser, buf));
						}
					}, 25);
				} else {
					// Fallback baseline RMS when Web Audio analysis is unavailable.
					onRms?.(0.14);
				}
			} catch (err: unknown) {
				if (err instanceof DOMException && err.name === "NotAllowedError") {
					finish("blocked", err.message || "Audio playback blocked by autoplay policy");
					return;
				}
				const reason = err instanceof Error && err.message ? err.message : "audio play() rejected";
				finish("error", reason);
			}
		})();
	});

	return {
		promise,
		stop: () => finish("ended"),
		getProgress: snapshotProgress,
		getLastError: () => lastError,
	};
}

export function defaultPlayPcmStream(
	streamRes: SynthesizedVoiceStream,
	onRms?: (rms: number) => void,
	onStreamDrained?: () => void,
): AudioPlaybackHandle {
	const sampleRate = streamRes.sampleRate > 0 ? streamRes.sampleRate : 24_000;
	let stopped = false;
	let settled = false;
	let resolveRef: ((res: "ended" | "blocked" | "error") => void) | null = null;
	let ctx: AudioContext | null = null;
	let analyser: AnalyserNode | null = null;
	let rmsTimer: ReturnType<typeof setInterval> | null = null;
	let reader: ReadableStreamDefaultReader<Uint8Array> | null = null;
	const activeSources = new Set<AudioBufferSourceNode>();
	const scheduledSpans: StreamAudioSpan[] = [];
	let streamDone = false;
	let nextScheduleTime = 0;
	let scheduledDurationSec = 0;
	let endTimer: ReturnType<typeof setTimeout> | null = null;
	let frozenProgress: AudioPlaybackProgress = { playedMs: 0, totalMs: 0 };
	let lastError: string | null = null;

	const getProgress = (): AudioPlaybackProgress => {
		if (ctx && scheduledSpans.length > 0 && !stopped) {
			frozenProgress = computeStreamPlaybackProgress(ctx.currentTime, scheduledSpans, streamDone);
		}
		return { ...frozenProgress };
	};

	const cleanup = () => {
		getProgress();
		stopped = true;
		if (rmsTimer !== null) {
			globalThis.clearInterval(rmsTimer);
			rmsTimer = null;
		}
		onRms?.(0);
		if (endTimer !== null) {
			globalThis.clearTimeout(endTimer);
			endTimer = null;
		}
		for (const src of activeSources) {
			try {
				src.onended = null;
				src.stop();
				src.disconnect();
			} catch {
				// Ignore stop errors during teardown.
			}
		}
		activeSources.clear();
		if (analyser) {
			try {
				analyser.disconnect();
			} catch {
				// Ignore disconnect errors during teardown.
			}
			analyser = null;
		}
		if (reader) {
			const r = reader;
			reader = null;
			if (!streamDone) {
				void r.cancel().catch(() => {});
			} else {
				try {
					r.releaseLock();
				} catch {
					// Ignore release errors during teardown.
				}
			}
		} else if (!streamDone) {
			// Early teardown before getReader() (e.g. autoplay blocked or stop during resume) must still cancel
			// the underlying HTTP PCM stream so the backend GPU TTS lock is released immediately.
			void streamRes.stream.cancel().catch(() => {});
		}
		if (ctx) {
			const c = ctx;
			ctx = null;
			void c.close().catch(() => {});
		}
	};

	const finish = (outcome: "ended" | "blocked" | "error", errorReason?: string) => {
		if (settled) {
			return;
		}
		if (errorReason) {
			lastError = errorReason;
		}
		settled = true;
		cleanup();
		resolveRef?.(outcome);
	};

	const promise = new Promise<"ended" | "blocked" | "error">((resolve) => {
		resolveRef = resolve;
		if (typeof AudioContext === "undefined") {
			finish("error", "AudioContext unavailable");
			return;
		}
		void (async () => {
			try {
				const audioCtx = new AudioContext({ sampleRate });
				ctx = audioCtx;
				if (audioCtx.state === "suspended") {
					await audioCtx.resume().catch(() => {});
				}
				if (stopped) {
					return;
				}
				if (audioCtx.state === "suspended") {
					finish("blocked", "AudioContext suspended by autoplay policy");
					return;
				}

				let outputTarget: AudioNode = audioCtx.destination;
				if (onRms && typeof audioCtx.createAnalyser === "function") {
					const node = audioCtx.createAnalyser();
					node.fftSize = 512;
					node.connect(audioCtx.destination);
					analyser = node;
					outputTarget = node;
					const rmsBuf = new Float32Array(node.fftSize);
					// Sample the actual audio reaching speakers so Live2D lip-sync stays frame-locked even when synthesis outpaces realtime.
					rmsTimer = globalThis.setInterval(() => {
						if (!stopped) {
							onRms(sampleAnalyserRms(node, rmsBuf));
						}
					}, 25);
				}

				const streamReader = streamRes.stream.getReader();
				reader = streamReader;
				let carryByte: number | null = null;
				let receivedAnySample = false;

				for (;;) {
					const { done, value } = await streamReader.read();
					if (stopped) {
						return;
					}
					if (done) {
						break;
					}
					if (!value || value.length === 0) {
						continue;
					}
					const decoded = pcm16LeChunkToFloat32(value, carryByte);
					carryByte = decoded.nextCarry;
					if (decoded.samples.length === 0) {
						continue;
					}
					receivedAnySample = true;
					if (!analyser) {
						onRms?.(decoded.rms);
					}

					const buf = audioCtx.createBuffer(1, decoded.samples.length, sampleRate);
					buf.getChannelData(0).set(decoded.samples);
					const src = audioCtx.createBufferSource();
					src.buffer = buf;
					src.connect(outputTarget);

					const now = audioCtx.currentTime;
					const startAt = Math.max(now + 0.015, nextScheduleTime);
					nextScheduleTime = startAt + buf.duration;
					scheduledDurationSec += buf.duration;
					scheduledSpans.push({ startSec: startAt, endSec: nextScheduleTime });
					activeSources.add(src);
					src.onended = () => {
						activeSources.delete(src);
					};
					src.start(startAt);
				}

				streamDone = true;
				if (reader) {
					try {
						reader.releaseLock();
					} catch {
						// Ignore release errors when stream already closed.
					}
					reader = null;
				}
				if (stopped) {
					return;
				}
				if (!receivedAnySample) {
					finish("error", "PCM stream ended with zero audio samples");
					return;
				}
				// Backend HTTP PCM stream has closed and released the GPU TTS lock; allow next sentence prefetch now.
				onStreamDrained?.();

				const outputLatencyMs =
					typeof audioCtx.outputLatency === "number" &&
					Number.isFinite(audioCtx.outputLatency) &&
					audioCtx.outputLatency > 0
						? Math.min(400, Math.round(audioCtx.outputLatency * 1000))
						: 0;
				const tailDrainPadMs = Math.max(160, outputLatencyMs + 80);
				const remainingMs = Math.max(
					0,
					Math.round((nextScheduleTime - audioCtx.currentTime) * 1000),
				);
				endTimer = globalThis.setTimeout(() => {
					endTimer = null;
					finish("ended");
				}, remainingMs + tailDrainPadMs);
			} catch (err: unknown) {
				if (!stopped) {
					const reason =
						err instanceof Error && err.message
							? err.message
							: String(err || "PCM stream playback failed");
					finish("error", reason);
				}
			}
		})();
	});

	return {
		promise,
		stop: () => finish("ended"),
		getProgress,
		getLastError: () => lastError,
		getScheduledMs: () => Math.round(scheduledDurationSec * 1000),
	};
}
