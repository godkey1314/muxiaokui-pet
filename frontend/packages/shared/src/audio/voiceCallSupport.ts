import type { VoiceTurnCheckResponse } from "../protocol.ts";
import {
	TARGET_SAMPLE_RATE,
	arrayBufferToBase64,
	concatFloat32Chunks,
	downsampleMono,
	encodeMonoPcm16Wav,
} from "./wavCodec.ts";

export class UtteranceSampleBuffer {
	private preRollChunks: Float32Array[] = [];
	private preRollSamples = 0;
	private utteranceChunks: Float32Array[] = [];
	private utteranceSamples = 0;

	clearAll(): void {
		this.preRollChunks = [];
		this.preRollSamples = 0;
		this.utteranceChunks = [];
		this.utteranceSamples = 0;
	}

	clearUtterance(): void {
		this.utteranceChunks = [];
		this.utteranceSamples = 0;
	}

	hasUtterance(): boolean {
		return this.utteranceChunks.length > 0;
	}

	getUtteranceChunks(): readonly Float32Array[] {
		return this.utteranceChunks;
	}

	startFromPreRoll(firstChunk: Float32Array): void {
		this.utteranceChunks = [...this.preRollChunks, firstChunk];
		this.utteranceSamples = this.preRollSamples + firstChunk.length;
		this.preRollChunks = [];
		this.preRollSamples = 0;
	}

	appendSpeaking(chunk: Float32Array, maxSamples: number): void {
		if (this.utteranceSamples + chunk.length <= maxSamples) {
			this.utteranceChunks.push(chunk);
			this.utteranceSamples += chunk.length;
		}
	}

	drainUtterance(trailingChunk?: Float32Array): Float32Array[] {
		if (trailingChunk) {
			this.utteranceChunks.push(trailingChunk);
		}
		const chunks = this.utteranceChunks;
		this.utteranceChunks = [];
		this.utteranceSamples = 0;
		return chunks;
	}

	pushIdlePreRoll(chunk: Float32Array, maxPreRollSamples: number): void {
		this.preRollChunks.push(chunk);
		this.preRollSamples += chunk.length;
		while (this.preRollChunks.length > 1 && this.preRollSamples > maxPreRollSamples) {
			const dropped = this.preRollChunks.shift();
			if (dropped) {
				this.preRollSamples -= dropped.length;
			}
		}
	}
}

export class MicSilenceWatchdog {
	private readonly thresholdMs: number;
	private idleSilentMs = 0;
	private alerted = false;
	private timer: ReturnType<typeof setTimeout> | null = null;

	constructor(thresholdMs: number) {
		this.thresholdMs = thresholdMs;
	}

	clearTimer(): void {
		if (this.timer !== null) {
			globalThis.clearTimeout(this.timer);
			this.timer = null;
		}
	}

	hardReset(): void {
		this.clearTimer();
		this.idleSilentMs = 0;
		this.alerted = false;
	}

	arm(canTrack: () => boolean, onSilentChange?: (silent: boolean) => void): void {
		this.clearTimer();
		if (!canTrack() || this.alerted) {
			return;
		}
		const remainingMs = Math.max(16, Math.ceil(this.thresholdMs - this.idleSilentMs));
		this.timer = globalThis.setTimeout(() => {
			this.timer = null;
			if (!canTrack() || this.alerted) {
				return;
			}
			this.idleSilentMs = Math.max(this.idleSilentMs, this.thresholdMs);
			this.alerted = true;
			onSilentChange?.(true);
		}, remainingMs);
	}

	pause(onSilentChange?: (silent: boolean) => void): void {
		this.reset(true, false, () => false, onSilentChange);
	}

	reset(
		notifyClear: boolean,
		rearm: boolean,
		canTrack: () => boolean,
		onSilentChange?: (silent: boolean) => void,
	): void {
		this.clearTimer();
		this.idleSilentMs = 0;
		if (this.alerted) {
			this.alerted = false;
			if (notifyClear) {
				onSilentChange?.(false);
			}
		}
		if (rearm) {
			this.arm(canTrack, onSilentChange);
		}
	}

	advanceIdle(
		dtMs: number,
		canTrack: () => boolean,
		onSilentChange?: (silent: boolean) => void,
	): void {
		this.idleSilentMs += dtMs;
		if (this.idleSilentMs >= this.thresholdMs) {
			this.clearTimer();
			if (!this.alerted) {
				this.alerted = true;
				onSilentChange?.(true);
			}
		} else if (!this.alerted && this.timer === null) {
			this.arm(canTrack, onSilentChange);
		}
	}
}

export class VoiceCallTurnProber {
	private readonly timeoutMs: number;
	private abortCtrl: AbortController | null = null;
	private timer: ReturnType<typeof setTimeout> | null = null;
	private inFlight = false;

	constructor(timeoutMs: number) {
		this.timeoutMs = timeoutMs;
	}

	isInFlight(): boolean {
		return this.inFlight;
	}

	abort(): void {
		if (this.timer !== null) {
			globalThis.clearTimeout(this.timer);
			this.timer = null;
		}
		if (this.abortCtrl) {
			this.abortCtrl.abort();
			this.abortCtrl = null;
		}
		this.inFlight = false;
	}

	probe(params: {
		chunks: readonly Float32Array[];
		sampleRate: number;
		checkTurn: (wavBase64: string, signal: AbortSignal) => Promise<VoiceTurnCheckResponse>;
		isCurrentSpeaking: () => boolean;
		isCurrentActive: () => boolean;
		onFallback: () => void;
		onComplete: () => void;
	}): void {
		if (params.chunks.length === 0) {
			return;
		}
		// Smart Turn v3.2 inspects at most the trailing 8 seconds of 16kHz audio.
		const merged = concatFloat32Chunks(params.chunks);
		const maxWindowSamples = Math.round(params.sampleRate * 8);
		const tailSlice =
			merged.length > maxWindowSamples ? merged.subarray(merged.length - maxWindowSamples) : merged;
		const resampled = downsampleMono(tailSlice, params.sampleRate, TARGET_SAMPLE_RATE);
		const wavBuf = encodeMonoPcm16Wav(resampled, TARGET_SAMPLE_RATE);
		const wavBase64 = arrayBufferToBase64(wavBuf);

		const ctrl = new AbortController();
		this.abortCtrl = ctrl;
		this.inFlight = true;
		const timer = globalThis.setTimeout(() => {
			if (this.abortCtrl !== ctrl) {
				return;
			}
			this.timer = null;
			this.abortCtrl = null;
			this.inFlight = false;
			ctrl.abort();
			if (params.isCurrentSpeaking()) {
				params.onFallback();
			}
		}, this.timeoutMs);
		this.timer = timer;

		void params
			.checkTurn(wavBase64, ctrl.signal)
			.then((res) => {
				if (ctrl.signal.aborted || !params.isCurrentSpeaking()) {
					return;
				}
				if (res.fallback) {
					params.onFallback();
					return;
				}
				if (res.complete) {
					params.onComplete();
				}
			})
			.catch(() => {
				if (ctrl.signal.aborted || !params.isCurrentActive()) {
					return;
				}
				params.onFallback();
			})
			.finally(() => {
				globalThis.clearTimeout(timer);
				if (this.timer === timer) {
					this.timer = null;
				}
				if (this.abortCtrl === ctrl) {
					this.abortCtrl = null;
					this.inFlight = false;
				}
			});
	}
}
