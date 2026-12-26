import type {
	ClientDiagnosticEvent,
	PlaybackInterruptionReport,
	StageMediaState,
	SynthesizedVoiceStream,
} from "../protocol.ts";
import {
	type AudioPlaybackHandle,
	defaultPlayAudioBlob,
	defaultPlayPcmStream,
} from "./audioStreamPlayer.ts";
import { IncrementalSentenceSplitter } from "./spokenText.ts";
import { StagePlaybackItemRunner } from "./stageMediaPlaybackRunner.ts";
import {
	MAX_PREFETCH_INFLIGHT,
	type PreparedMediaItem,
	type QueuedSentenceSlot,
	type StageMediaApi,
	prepareSentenceMedia,
} from "./stageMediaSupport.ts";

export interface StageMediaControllerOptions {
	api: StageMediaApi;
	onStateChange?: (state: StageMediaState) => void;
	onInterruptRemote?: () => void;
	onPlaybackRms?: (rms: number) => void;
	onDiagnostic?: (event: ClientDiagnosticEvent) => void;
	playAudioBlob?: (blob: Blob) => AudioPlaybackHandle;
	playPcmStream?: (
		streamRes: SynthesizedVoiceStream,
		onRms?: (rms: number) => void,
		onStreamDrained?: () => void,
	) => AudioPlaybackHandle;
	createObjectUrl?: (blob: Blob) => string;
	revokeObjectUrl?: (url: string) => void;
}

/**
 * Headless realtime speech & Live2D lip-sync audio playback engine.
 * - Splits streaming assistant deltas into natural spoken phrases (24/44/58 first, 28/48/72 subsequent, mirroring Go `engine/voice.go`);
 * - Uses chunked PCM16 streaming (`/api/voice/synthesize/stream`) with real-time playback RMS telemetry
 *   to drive both Live2D mouth movement and VoiceCallMonitor anti-self-interrupt guards;
 * - Tracks exact spoken text progress so Barge-in returns a precise `PlaybackInterruptionReport` for DSH truncation sync.
 */
export class StageMediaController {
	private readonly api: StageMediaApi;
	private readonly onStateChange?: (state: StageMediaState) => void;
	private readonly onInterruptRemote?: () => void;
	private readonly onPlaybackRms?: (rms: number) => void;
	private readonly onDiagnostic?: (event: ClientDiagnosticEvent) => void;
	private readonly playPcmStreamFn: (
		streamRes: SynthesizedVoiceStream,
		onRms?: (rms: number) => void,
		onStreamDrained?: () => void,
	) => AudioPlaybackHandle;
	private readonly runner: StagePlaybackItemRunner;

	private readonly splitter = new IncrementalSentenceSplitter();
	private ttsEnabled = true;
	private muted = false;

	private generation = 0;
	private slotSeq = 0;
	private fedDeltaInTurn = false;
	private turnRawText = "";
	private pendingTexts: string[] = [];
	private queue: QueuedSentenceSlot[] = [];
	private activeConsumerGen: number | null = null;
	private activeSlotBusy = false;
	private prefetchScheduledGen: number | null = null;
	private disposed = false;

	private state: StageMediaState = {
		phase: "idle",
		speakingText: "",
		muted: false,
		autoplayBlocked: false,
		queueDepth: 0,
		error: null,
	};

	constructor(options: StageMediaControllerOptions) {
		this.api = options.api;
		this.onStateChange = options.onStateChange;
		this.onInterruptRemote = options.onInterruptRemote;
		this.onPlaybackRms = options.onPlaybackRms;
		this.onDiagnostic = options.onDiagnostic;
		const createObjectUrl = options.createObjectUrl ?? ((b) => URL.createObjectURL(b));
		const revokeObjectUrl = options.revokeObjectUrl ?? ((u) => URL.revokeObjectURL(u));
		const playAudioBlob =
			options.playAudioBlob ??
			((b) => defaultPlayAudioBlob(b, createObjectUrl, revokeObjectUrl, this.onPlaybackRms));
		this.playPcmStreamFn =
			options.playPcmStream ??
			((s, onRms, onDrained) => defaultPlayPcmStream(s, onRms ?? this.onPlaybackRms, onDrained));
		this.runner = new StagePlaybackItemRunner({
			playAudioBlob,
			playPcmStream: this.playPcmStreamFn,
			onPlaybackRms: this.onPlaybackRms,
			emitState: (patch) => this.emitState(patch),
			emitDiagnostic: (ev) => this.emitDiagnostic(ev),
		});
	}

	getState(): StageMediaState {
		return { ...this.state };
	}

	isSpeakingOrSynthesizing(): boolean {
		return this.state.phase !== "idle";
	}

	configure(opts: { ttsEnabled: boolean }): void {
		this.ttsEnabled = opts.ttsEnabled;
	}

	/** Clears any stale synthesis/playback error without interrupting ongoing speech. */
	clearError(): void {
		if (this.disposed || this.state.error === null) {
			return;
		}
		this.emitState({ error: null });
	}

	setMuted(muted: boolean): void {
		if (this.muted === muted) {
			return;
		}
		this.muted = muted;
		if (muted) {
			this.interrupt(true);
		} else {
			this.emitState({ muted: false });
		}
	}

	beginTurn(): void {
		if (this.disposed) {
			return;
		}
		this.interrupt(false);
		this.fedDeltaInTurn = false;
		this.turnRawText = "";
		this.runner.resetTurnProgress();
		this.splitter.reset();
	}

	feedDelta(delta: string): void {
		if (this.disposed || !delta) {
			return;
		}
		this.fedDeltaInTurn = true;
		this.turnRawText += delta;
		if (this.muted || !this.ttsEnabled) {
			return;
		}
		const sentences = this.splitter.push(delta);
		for (const s of sentences) {
			this.enqueueSentence(s);
		}
	}

	finishTurn(fallbackFullText?: string): void {
		if (this.disposed) {
			return;
		}
		if (!this.fedDeltaInTurn && fallbackFullText) {
			this.feedDelta(fallbackFullText);
		} else if (fallbackFullText && fallbackFullText.length > this.turnRawText.length) {
			if (this.turnRawText.length > 0 && fallbackFullText.startsWith(this.turnRawText)) {
				// Feed any trailing text that arrived only in the final message payload so TTS never drops the ending.
				this.feedDelta(fallbackFullText.slice(this.turnRawText.length));
			} else {
				this.turnRawText = fallbackFullText;
			}
		}
		if (this.muted || !this.ttsEnabled) {
			this.splitter.reset();
			return;
		}
		const tail = this.splitter.flush();
		if (tail) {
			this.enqueueSentence(tail);
		}
	}

	/** Resumes a blocked audio playback item inside the active consumer loop after a user gesture. */
	unlockPlayback(): void {
		if (!this.state.autoplayBlocked || this.disposed) {
			return;
		}
		this.emitState({ autoplayBlocked: false });
		this.runner.unlock();
	}

	/** Computes exact spoken progress before teardown, aborts all in-flight TTS work, and returns truncation report. */
	interrupt(notifyRemote = true): PlaybackInterruptionReport {
		const hadWork =
			this.state.phase !== "idle" ||
			this.runner.hasActiveAudio() ||
			this.queue.length > 0 ||
			this.pendingTexts.length > 0 ||
			this.turnRawText.length > 0;
		const report = this.runner.snapshotTruncation({
			turnRawText: this.turnRawText,
			queuedTexts: this.queue.map((s) => s.text),
			pendingTexts: this.pendingTexts,
		});

		this.generation += 1;
		this.activeConsumerGen = null;
		this.activeSlotBusy = false;
		this.prefetchScheduledGen = null;
		this.fedDeltaInTurn = false;
		this.splitter.reset();
		this.pendingTexts = [];
		this.turnRawText = "";

		for (const slot of this.queue) {
			slot.ctrl.abort();
			if (slot.resolvedItem?.streamRes) {
				void slot.resolvedItem.streamRes.stream.cancel().catch(() => {});
			}
		}
		this.queue = [];
		this.runner.abortAndStop();

		this.emitState({
			phase: "idle",
			speakingText: "",
			muted: this.muted,
			autoplayBlocked: false,
			queueDepth: 0,
			error: null,
		});

		if (hadWork || notifyRemote || report.totalChars > 0) {
			this.emitDiagnostic({
				level: "info",
				category: "voice",
				event: "tts_turn_interrupted",
				meta: {
					spokenChars: report.spokenChars,
					totalChars: report.totalChars,
					playedMs: report.playedMs,
					truncated: report.truncated,
					notifyRemote,
				},
			});
		}

		if (notifyRemote) {
			this.onInterruptRemote?.();
		}
		return report;
	}

	dispose(): void {
		this.disposed = true;
		this.interrupt(false);
	}

	private canUsePcmStreaming(): boolean {
		return (
			typeof this.api.synthesizeVoiceStream === "function" &&
			(typeof AudioContext !== "undefined" || this.playPcmStreamFn !== defaultPlayPcmStream)
		);
	}

	private enqueueSentence(text: string): void {
		const trimmed = text.trim();
		if (!trimmed) {
			return;
		}
		this.pendingTexts.push(trimmed);
		this.updateQueueDepth();
		const gen = this.generation;
		if (this.prefetchScheduledGen === gen) {
			return;
		}
		this.prefetchScheduledGen = gen;
		queueMicrotask(() => {
			if (this.prefetchScheduledGen === gen) {
				this.prefetchScheduledGen = null;
			}
			if (this.disposed || gen !== this.generation) {
				return;
			}
			this.pumpPrefetch();
			if (this.activeConsumerGen !== this.generation && this.queue.length > 0) {
				void this.consumeLoop(this.generation);
			}
		});
	}

	private pumpPrefetch(): void {
		const gen = this.generation;
		const streaming = this.canUsePcmStreaming();
		if (streaming && this.activeSlotBusy) {
			this.updateQueueDepth();
			return;
		}
		const maxInflight = streaming ? 1 : MAX_PREFETCH_INFLIGHT;
		while (this.queue.length < maxInflight && this.pendingTexts.length > 0) {
			const nextText = this.pendingTexts.shift();
			if (!nextText) {
				break;
			}
			const ctrl = new AbortController();
			const slot: QueuedSentenceSlot = {
				id: ++this.slotSeq,
				text: nextText,
				ctrl,
				resolvedItem: null,
				ready: Promise.resolve(null),
			};
			slot.ready = this.prepareMediaForSentence(nextText, ctrl.signal, gen).then((item) => {
				if (gen !== this.generation || this.disposed) {
					if (item?.streamRes) {
						void item.streamRes.stream.cancel().catch(() => {});
					}
					return null;
				}
				slot.resolvedItem = item;
				return item;
			});
			this.queue.push(slot);
		}
		this.updateQueueDepth();
	}

	private prepareMediaForSentence(
		text: string,
		signal: AbortSignal,
		gen: number,
	): Promise<PreparedMediaItem | null> {
		return prepareSentenceMedia({
			api: this.api,
			canUsePcmStreaming: this.canUsePcmStreaming(),
			text,
			signal,
			isStale: () => gen !== this.generation || this.disposed,
			emitDiagnostic: (ev) => this.emitDiagnostic(ev),
			onSynthError: (error) => this.emitState({ error }),
		});
	}

	private async consumeLoop(gen: number): Promise<void> {
		if (this.activeConsumerGen === gen) {
			return;
		}
		this.activeConsumerGen = gen;
		try {
			while (!this.disposed && gen === this.generation) {
				this.pumpPrefetch();
				const slot = this.queue.shift();
				if (!slot) {
					break;
				}
				this.activeSlotBusy = true;
				if (this.state.phase === "idle") {
					this.emitState({ phase: "synthesizing", speakingText: slot.text, error: null });
				}
				if (!this.canUsePcmStreaming()) {
					this.pumpPrefetch();
				}

				const item = await slot.ready;
				if (this.disposed || gen !== this.generation) {
					break;
				}
				if (!item) {
					this.activeSlotBusy = false;
					continue;
				}

				await this.runner.playItem({
					item,
					isAbortedOrMuted: () => gen !== this.generation || this.disposed || this.muted,
					isStale: () => gen !== this.generation || this.disposed,
					onStreamDrained: () => {
						if (gen === this.generation && !this.disposed && !this.muted) {
							this.activeSlotBusy = false;
							this.pumpPrefetch();
						}
					},
					refetchForUnlock: (text, sig) => this.prepareMediaForSentence(text, sig, gen),
				});
				if (gen === this.generation) {
					this.activeSlotBusy = false;
					this.pumpPrefetch();
				}
			}
		} finally {
			if (this.activeConsumerGen === gen) {
				this.activeConsumerGen = null;
				this.activeSlotBusy = false;
				if (!this.disposed && gen === this.generation) {
					this.onPlaybackRms?.(0);
					this.emitState({
						phase: "idle",
						speakingText: "",
						autoplayBlocked: false,
						queueDepth: 0,
					});
				}
			}
		}
	}

	private updateQueueDepth(): void {
		const depth = this.queue.length + this.pendingTexts.length;
		if (depth !== this.state.queueDepth) {
			this.emitState({ queueDepth: depth });
		}
	}

	private emitDiagnostic(event: Omit<ClientDiagnosticEvent, "timestampMs">): void {
		if (!this.onDiagnostic) {
			return;
		}
		try {
			this.onDiagnostic({
				timestampMs: Date.now(),
				...event,
			});
		} catch {
			// Never allow diagnostic telemetry hooks to break audio playback state transitions.
		}
	}

	private emitState(patch: Partial<StageMediaState>): void {
		this.state = { ...this.state, ...patch };
		this.onStateChange?.({ ...this.state });
	}
}
