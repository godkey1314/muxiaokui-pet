import { sampleAnalyserRms } from "./audioStreamPlayer.ts";

export interface VoiceCueAuditionPlayerOptions {
	onRms?: (rms: number) => void;
	onStateChange?: (playing: boolean, lineId: string | null) => void;
	onError?: (msg: string) => void;
}

function isAbortLikeError(err: unknown): boolean {
	if (!err || typeof err !== "object") {
		return false;
	}
	return (err as { name?: unknown }).name === "AbortError";
}

function isNotAllowedError(err: unknown): boolean {
	if (!err || typeof err !== "object") {
		return false;
	}
	return (err as { name?: unknown }).name === "NotAllowedError";
}

/**
 * Headless single-cue audio audition player for pre-recorded or freshly synthesized voice pack clips.
 * Fetches and decodes audio through Web Audio (`AudioContext` + `AnalyserNode`) while pumping
 * live frame-locked RMS telemetry to drive Live2D lip-sync, with graceful `<audio>` fallback.
 */
export class VoiceCueAuditionPlayer {
	private readonly onRms?: (rms: number) => void;
	private readonly onStateChange?: (playing: boolean, lineId: string | null) => void;
	private readonly onError?: (msg: string) => void;

	private playSeq = 0;
	private fetchAbort: AbortController | null = null;
	private audioCtx: AudioContext | null = null;
	private suspendPromise: Promise<void> | null = null;
	private sourceNode: AudioBufferSourceNode | null = null;
	private analyserNode: AnalyserNode | null = null;
	private fallbackAudio: HTMLAudioElement | null = null;
	private rafId: number | null = null;
	private rmsIntervalId: ReturnType<typeof setInterval> | null = null;
	private playing = false;
	private activeLineId: string | null = null;
	private disposed = false;

	constructor(options: VoiceCueAuditionPlayerOptions = {}) {
		this.onRms = options.onRms;
		this.onStateChange = options.onStateChange;
		this.onError = options.onError;
	}

	isPlaying(): boolean {
		return this.playing;
	}

	getActiveLineId(): string | null {
		return this.activeLineId;
	}

	async play(url: string, lineId: string): Promise<boolean> {
		if (this.disposed) {
			return false;
		}
		this.stopInternal(false);

		const trimmedUrl = url.trim();
		if (!trimmedUrl) {
			this.onError?.("试听音频地址为空");
			return false;
		}

		const seq = ++this.playSeq;
		if (typeof AudioContext !== "undefined") {
			return this.playWithWebAudio(trimmedUrl, lineId, seq);
		}
		return this.playWithHtmlAudio(trimmedUrl, lineId, seq, false);
	}

	stop(): void {
		this.stopInternal(true);
	}

	dispose(): void {
		if (this.disposed) {
			return;
		}
		this.disposed = true;
		this.stopInternal(false);
		this.suspendPromise = null;
		if (this.audioCtx) {
			const ctx = this.audioCtx;
			this.audioCtx = null;
			void ctx.close().catch(() => {});
		}
	}

	private stopInternal(suspendIdleContext: boolean): void {
		this.playSeq += 1;
		if (this.fetchAbort) {
			this.fetchAbort.abort();
			this.fetchAbort = null;
		}
		this.cleanupActivePlayback(true);
		if (suspendIdleContext) {
			this.suspendIdleAudioContext();
		}
	}

	private suspendIdleAudioContext(): void {
		const ctx = this.audioCtx;
		if (!ctx || ctx.state === "closed" || typeof ctx.suspend !== "function") {
			return;
		}
		const pending = ctx.suspend().catch(() => {});
		this.suspendPromise = pending;
		void pending.finally(() => {
			if (this.suspendPromise === pending) {
				this.suspendPromise = null;
			}
		});
	}

	private async playWithWebAudio(url: string, lineId: string, seq: number): Promise<boolean> {
		const abortCtrl = new AbortController();
		this.fetchAbort = abortCtrl;
		try {
			const res = await fetch(url, { signal: abortCtrl.signal });
			if (this.fetchAbort === abortCtrl) {
				this.fetchAbort = null;
			}
			if (seq !== this.playSeq || this.disposed) {
				return false;
			}
			if (!res.ok) {
				this.onError?.(`加载试听音频失败（HTTP ${res.status}）`);
				return false;
			}
			const rawBytes = await res.arrayBuffer();
			if (seq !== this.playSeq || this.disposed) {
				return false;
			}
			if (rawBytes.byteLength === 0) {
				this.onError?.("试听音频内容为空");
				return false;
			}

			if (this.suspendPromise) {
				await this.suspendPromise;
				if (seq !== this.playSeq || this.disposed) {
					return false;
				}
			}

			let ctx = this.audioCtx;
			if (!ctx || ctx.state === "closed") {
				ctx = new AudioContext();
				this.audioCtx = ctx;
			}
			if (ctx.state === "suspended") {
				await ctx.resume().catch(() => {});
			}
			if (seq !== this.playSeq || this.disposed) {
				return false;
			}
			if (ctx.state !== "running") {
				this.cleanupActivePlayback(true);
				return this.playWithHtmlAudio(url, lineId, seq, true);
			}

			const decoded = await ctx.decodeAudioData(rawBytes.slice(0));
			if (seq !== this.playSeq || this.disposed) {
				return false;
			}
			if (ctx.state !== "running") {
				this.cleanupActivePlayback(true);
				return this.playWithHtmlAudio(url, lineId, seq, true);
			}

			const source = ctx.createBufferSource();
			source.buffer = decoded;
			const analyser = ctx.createAnalyser();
			analyser.fftSize = 512;
			source.connect(analyser);
			analyser.connect(ctx.destination);

			this.sourceNode = source;
			this.analyserNode = analyser;
			this.playing = true;
			this.activeLineId = lineId;
			this.onStateChange?.(true, lineId);

			source.onended = () => {
				if (seq !== this.playSeq) {
					return;
				}
				this.cleanupActivePlayback(true);
				this.suspendIdleAudioContext();
			};

			this.startAnalyserLoop(analyser, seq);
			source.start(0);
			return true;
		} catch (err: unknown) {
			if (this.fetchAbort === abortCtrl) {
				this.fetchAbort = null;
			}
			if (seq !== this.playSeq || this.disposed || isAbortLikeError(err)) {
				return false;
			}
			this.cleanupActivePlayback(true);
			const message = err instanceof Error && err.message ? err.message : "试听音频播放失败";
			this.onError?.(message);
			return false;
		}
	}

	private async playWithHtmlAudio(
		url: string,
		lineId: string,
		seq: number,
		fromSuspendedContext: boolean,
	): Promise<boolean> {
		if (typeof Audio === "undefined") {
			this.onError?.(
				fromSuspendedContext
					? "浏览器阻止了音频播放，请先点击页面后再试听"
					: "当前环境不支持音频播放",
			);
			return false;
		}
		const audio = new Audio(url);
		this.fallbackAudio = audio;
		audio.onended = () => {
			if (seq !== this.playSeq) {
				return;
			}
			this.cleanupActivePlayback(true);
		};
		audio.onerror = () => {
			if (seq !== this.playSeq) {
				return;
			}
			this.cleanupActivePlayback(true);
			this.onError?.("试听音频加载或播放失败");
		};

		try {
			await audio.play();
			if (seq !== this.playSeq || this.disposed) {
				audio.onended = null;
				audio.onerror = null;
				audio.pause();
				audio.src = "";
				return false;
			}
			this.playing = true;
			this.activeLineId = lineId;
			this.onStateChange?.(true, lineId);
			this.onRms?.(0.14);
			return true;
		} catch (err: unknown) {
			if (seq !== this.playSeq || this.disposed) {
				return false;
			}
			this.cleanupActivePlayback(true);
			if (isNotAllowedError(err)) {
				this.onError?.("浏览器阻止了音频播放，请先点击页面后再试听");
				return false;
			}
			const message = err instanceof Error && err.message ? err.message : "试听音频播放失败";
			this.onError?.(message);
			return false;
		}
	}

	private startAnalyserLoop(analyser: AnalyserNode, seq: number): void {
		const buf = new Float32Array(analyser.fftSize);
		const sampleOnce = () => {
			if (seq !== this.playSeq || !this.playing || this.analyserNode !== analyser) {
				return false;
			}
			this.onRms?.(sampleAnalyserRms(analyser, buf));
			return true;
		};

		if (typeof requestAnimationFrame === "function") {
			const tick = () => {
				this.rafId = null;
				if (!sampleOnce()) {
					return;
				}
				this.rafId = requestAnimationFrame(tick);
			};
			this.rafId = requestAnimationFrame(tick);
		} else {
			this.rmsIntervalId = globalThis.setInterval(() => {
				if (!sampleOnce() && this.rmsIntervalId !== null) {
					globalThis.clearInterval(this.rmsIntervalId);
					this.rmsIntervalId = null;
				}
			}, 25);
		}
	}

	private cleanupActivePlayback(emitZeroRms: boolean): void {
		if (this.rafId !== null) {
			if (typeof cancelAnimationFrame === "function") {
				cancelAnimationFrame(this.rafId);
			}
			this.rafId = null;
		}
		if (this.rmsIntervalId !== null) {
			globalThis.clearInterval(this.rmsIntervalId);
			this.rmsIntervalId = null;
		}
		if (this.sourceNode) {
			const src = this.sourceNode;
			this.sourceNode = null;
			src.onended = null;
			try {
				src.stop();
			} catch {
				// Ignore if AudioBufferSourceNode has already stopped or never started.
			}
			try {
				src.disconnect();
			} catch {
				// Ignore disconnect errors during teardown.
			}
		}
		if (this.analyserNode) {
			const node = this.analyserNode;
			this.analyserNode = null;
			try {
				node.disconnect();
			} catch {
				// Ignore disconnect errors during teardown.
			}
		}
		if (this.fallbackAudio) {
			const audio = this.fallbackAudio;
			this.fallbackAudio = null;
			audio.onended = null;
			audio.onerror = null;
			try {
				audio.pause();
			} catch {
				// Ignore pause errors during teardown.
			}
			audio.src = "";
		}

		const wasPlaying = this.playing || this.activeLineId !== null;
		this.playing = false;
		this.activeLineId = null;
		if (emitZeroRms) {
			this.onRms?.(0);
		}
		if (wasPlaying) {
			this.onStateChange?.(false, null);
		}
	}
}
