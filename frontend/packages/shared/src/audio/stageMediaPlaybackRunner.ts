import type {
	ClientDiagnosticEvent,
	PlaybackInterruptionReport,
	StageMediaState,
	SynthesizedVoiceStream,
} from "../protocol.ts";
import type { AudioPlaybackHandle } from "./audioStreamPlayer.ts";
import { type AudioPlaybackProgress, computeSpokenTruncation } from "./spokenText.ts";
import { type PreparedMediaItem, buildPlayDoneDiagnosticEvent } from "./stageMediaSupport.ts";

export interface StagePlaybackRunnerDeps {
	playAudioBlob: (blob: Blob) => AudioPlaybackHandle;
	playPcmStream: (
		streamRes: SynthesizedVoiceStream,
		onRms?: (rms: number) => void,
		onStreamDrained?: () => void,
	) => AudioPlaybackHandle;
	onPlaybackRms?: (rms: number) => void;
	emitState: (patch: Partial<StageMediaState>) => void;
	emitDiagnostic: (event: Omit<ClientDiagnosticEvent, "timestampMs">) => void;
}

/**
 * Encapsulates single-sentence playback execution, autoplay-unlock retry suspension,
 * and spoken-segment progress tracking for accurate Barge-in truncation reports.
 */
export class StagePlaybackItemRunner {
	private readonly deps: StagePlaybackRunnerDeps;
	private completedSegments: string[] = [];
	private completedPlayedMs = 0;
	private activeSegmentText = "";
	private activeSegmentStartedAtMs = 0;
	private activeSegmentTotalMs = 0;
	private activeAudioHandle: AudioPlaybackHandle | null = null;
	private activeRetryCtrl: AbortController | null = null;
	private blockedUnlockResolve: ((unlocked: boolean) => void) | null = null;

	constructor(deps: StagePlaybackRunnerDeps) {
		this.deps = deps;
	}

	hasActiveAudio(): boolean {
		return this.activeAudioHandle !== null;
	}

	resetTurnProgress(): void {
		this.completedSegments = [];
		this.completedPlayedMs = 0;
		this.activeSegmentText = "";
		this.activeSegmentStartedAtMs = 0;
		this.activeSegmentTotalMs = 0;
	}

	unlock(): void {
		const wake = this.blockedUnlockResolve;
		this.blockedUnlockResolve = null;
		wake?.(true);
	}

	abortAndStop(): void {
		if (this.activeRetryCtrl) {
			this.activeRetryCtrl.abort();
			this.activeRetryCtrl = null;
		}
		this.resetTurnProgress();
		this.deps.onPlaybackRms?.(0);
		if (this.blockedUnlockResolve) {
			const wake = this.blockedUnlockResolve;
			this.blockedUnlockResolve = null;
			wake(false);
		}
		if (this.activeAudioHandle) {
			const h = this.activeAudioHandle;
			this.activeAudioHandle = null;
			h.stop();
		}
	}

	snapshotTruncation(params: {
		turnRawText: string;
		queuedTexts: readonly string[];
		pendingTexts: readonly string[];
	}): PlaybackInterruptionReport {
		let activePlayedMs = 0;
		let activeTotalMs = this.activeSegmentTotalMs;
		if (this.activeAudioHandle?.getProgress) {
			const prog = this.activeAudioHandle.getProgress();
			activePlayedMs = prog.playedMs;
			if (prog.totalMs > 0) {
				activeTotalMs = prog.totalMs;
			}
		}
		if (activePlayedMs === 0 && this.activeSegmentStartedAtMs > 0) {
			activePlayedMs = Math.max(0, Date.now() - this.activeSegmentStartedAtMs);
		}

		const fallbackFull =
			params.turnRawText ||
			[
				...this.completedSegments,
				this.activeSegmentText,
				...params.queuedTexts,
				...params.pendingTexts,
			]
				.filter(Boolean)
				.join("");

		return computeSpokenTruncation({
			fullTurnText: fallbackFull,
			completedSegments: this.completedSegments,
			activeSegmentText: this.activeSegmentText,
			activePlayedMs,
			activeTotalMs,
			completedPlayedMs: this.completedPlayedMs,
		});
	}

	async playItem(params: {
		item: PreparedMediaItem;
		isAbortedOrMuted: () => boolean;
		isStale: () => boolean;
		onStreamDrained: () => void;
		refetchForUnlock: (text: string, signal: AbortSignal) => Promise<PreparedMediaItem | null>;
	}): Promise<void> {
		if (params.item.kind === "pcm-stream") {
			await this.playPcmStreamItem(params);
		} else {
			await this.playAudioBlobItem(params.item, params.isAbortedOrMuted, params.isStale);
		}
	}

	private async playPcmStreamItem(params: {
		item: PreparedMediaItem;
		isAbortedOrMuted: () => boolean;
		isStale: () => boolean;
		onStreamDrained: () => void;
		refetchForUnlock: (text: string, signal: AbortSignal) => Promise<PreparedMediaItem | null>;
	}): Promise<void> {
		let currentItem: PreparedMediaItem = params.item;
		const maxUnlockRetries = 2;
		for (let attempt = 0; attempt <= maxUnlockRetries; attempt++) {
			if (!currentItem.streamRes) {
				return;
			}
			if (params.isAbortedOrMuted()) {
				void currentItem.streamRes.stream.cancel().catch(() => {});
				return;
			}
			const segStartedAtMs = Date.now();
			this.activeSegmentText = currentItem.text;
			this.activeSegmentStartedAtMs = segStartedAtMs;
			this.activeSegmentTotalMs = currentItem.estimatedDurationMs ?? 0;

			let outcome: "ended" | "blocked" | "error" = "error";
			let prog: AudioPlaybackProgress | undefined;
			let playErrorDetail: string | null = null;
			let scheduledMs: number | undefined;
			try {
				this.deps.emitState({
					phase: "speaking",
					speakingText: currentItem.text,
					autoplayBlocked: false,
					error: null,
				});

				const handle = this.deps.playPcmStream(
					currentItem.streamRes,
					this.deps.onPlaybackRms,
					params.onStreamDrained,
				);
				this.activeAudioHandle = handle;
				outcome = await handle.promise;
				prog = handle.getProgress?.();
				playErrorDetail = handle.getLastError?.() ?? null;
				scheduledMs = handle.getScheduledMs?.();
				if (this.activeAudioHandle === handle) {
					this.activeAudioHandle = null;
				}
			} finally {
				this.deps.onPlaybackRms?.(0);
				if (outcome === "ended" && !params.isStale()) {
					this.completedSegments.push(currentItem.text);
					this.completedPlayedMs += prog?.playedMs ?? Math.max(0, Date.now() - segStartedAtMs);
				}
				this.activeSegmentText = "";
				this.activeSegmentStartedAtMs = 0;
				this.activeSegmentTotalMs = 0;
			}

			if (params.isStale()) {
				return;
			}
			this.deps.emitDiagnostic(
				buildPlayDoneDiagnosticEvent({
					kind: currentItem.kind,
					text: currentItem.text,
					outcome,
					prog,
					scheduledMs,
					estimatedDurationMs: currentItem.estimatedDurationMs,
					startedAtMs: segStartedAtMs,
					errorDetail: playErrorDetail,
				}),
			);
			if (outcome !== "blocked") {
				return;
			}

			this.deps.emitState({ autoplayBlocked: true });
			const unlocked = await new Promise<boolean>((resolve) => {
				this.blockedUnlockResolve = resolve;
			});
			if (!unlocked || params.isAbortedOrMuted() || attempt >= maxUnlockRetries) {
				return;
			}
			const retryCtrl = new AbortController();
			this.activeRetryCtrl = retryCtrl;
			const reFetched = await params.refetchForUnlock(currentItem.text, retryCtrl.signal);
			if (this.activeRetryCtrl === retryCtrl) {
				this.activeRetryCtrl = null;
			}
			if (!reFetched || params.isStale()) {
				return;
			}
			if (reFetched.kind === "audio") {
				await this.playAudioBlobItem(reFetched, params.isAbortedOrMuted, params.isStale);
				return;
			}
			currentItem = reFetched;
		}
	}

	private async playAudioBlobItem(
		item: PreparedMediaItem,
		isAbortedOrMuted: () => boolean,
		isStale: () => boolean,
	): Promise<void> {
		if (!item.blob) {
			return;
		}
		for (;;) {
			if (isAbortedOrMuted()) {
				return;
			}
			const segStartedAtMs = Date.now();
			this.activeSegmentText = item.text;
			this.activeSegmentStartedAtMs = segStartedAtMs;
			this.activeSegmentTotalMs = item.estimatedDurationMs ?? 0;
			this.deps.emitState({
				phase: "speaking",
				speakingText: item.text,
				autoplayBlocked: false,
				error: null,
			});
			const handle = this.deps.playAudioBlob(item.blob);
			this.activeAudioHandle = handle;
			const outcome = await handle.promise;
			const prog = handle.getProgress?.();
			const playErrorDetail = handle.getLastError?.() ?? null;
			const scheduledMs = handle.getScheduledMs?.();
			if (this.activeAudioHandle === handle) {
				this.activeAudioHandle = null;
			}
			this.deps.onPlaybackRms?.(0);
			if (isStale()) {
				return;
			}
			this.deps.emitDiagnostic(
				buildPlayDoneDiagnosticEvent({
					kind: item.kind,
					text: item.text,
					outcome,
					prog,
					scheduledMs,
					estimatedDurationMs: item.estimatedDurationMs,
					startedAtMs: segStartedAtMs,
					errorDetail: playErrorDetail,
				}),
			);
			if (outcome !== "blocked") {
				if (outcome === "ended") {
					this.completedSegments.push(item.text);
					this.completedPlayedMs += prog?.playedMs ?? Math.max(0, Date.now() - segStartedAtMs);
				}
				this.activeSegmentText = "";
				this.activeSegmentStartedAtMs = 0;
				this.activeSegmentTotalMs = 0;
				return;
			}
			this.deps.emitState({ autoplayBlocked: true });
			const unlocked = await new Promise<boolean>((resolve) => {
				this.blockedUnlockResolve = resolve;
			});
			if (!unlocked || isStale()) {
				return;
			}
		}
	}
}
