import type { VoiceTurnCheckResponse } from "../protocol.ts";
import { type EnergyVadConfig, EnergyVadDetector } from "./energyVad.ts";
import {
	MicSilenceWatchdog,
	UtteranceSampleBuffer,
	VoiceCallTurnProber,
} from "./voiceCallSupport.ts";
import {
	type RecordedWavAudio,
	concatFloat32Chunks,
	describeMicError,
	encodeMonoSamplesToWavAudio,
} from "./wavCodec.ts";

export interface VoiceCallMonitorCallbacks {
	onLevel?: (level01: number) => void;
	onSpeechStateChange?: (speaking: boolean) => void;
	onMicSilent?: (silent: boolean) => void;
	onBargeIn?: () => void;
	onUtterance?: (audio: RecordedWavAudio) => void;
	onAecStatusChange?: (aecEnabled: boolean) => void;
	checkTurn?: (wavBase64: string, signal: AbortSignal) => Promise<VoiceTurnCheckResponse>;
	onError?: (message: string) => void;
}

const PRE_ROLL_MS = 360;
const MAX_UTTERANCE_SECONDS = 22;
const DEFAULT_SEMANTIC_TURN_TIMEOUT_MS = 900;
const DEFAULT_MIC_SILENT_THRESHOLD_MS = 4500;

/**
 * Headless continuous microphone + energy/silence VAD call monitor.
 * Captures 16kHz mono PCM16 WAV utterances with pre-roll (zero clipped first syllable)
 * and supports full-duplex Barge-in interruption when the user speaks over playback.
 */
export class VoiceCallMonitor {
	private readonly vad: EnergyVadDetector;
	private readonly silenceWatchdog: MicSilenceWatchdog;
	private readonly turnProber: VoiceCallTurnProber;
	private readonly sampleBuf = new UtteranceSampleBuffer();
	private stream: MediaStream | null = null;
	private audioCtx: AudioContext | null = null;
	private sourceNode: MediaStreamAudioSourceNode | null = null;
	private processorNode: ScriptProcessorNode | null = null;
	private silentGainNode: GainNode | null = null;
	private callbacks: VoiceCallMonitorCallbacks = {};

	private active = false;
	private starting = false;
	private paused = false;
	private playbackActive = false;
	private silenceAlertSuppressed = false;
	private playbackRms = 0;
	private aecEnabled = false;
	private sessionSeq = 0;
	private utteranceSeq = 0;
	private sampleRate = 48_000;
	private lastLevelEmitAt = 0;

	constructor(vadConfig?: EnergyVadConfig) {
		this.vad = new EnergyVadDetector(vadConfig);
		const configuredTimeout = vadConfig?.turnProbeTimeoutMs;
		const turnProbeTimeoutMs =
			typeof configuredTimeout === "number" &&
			Number.isFinite(configuredTimeout) &&
			configuredTimeout > 0
				? configuredTimeout
				: DEFAULT_SEMANTIC_TURN_TIMEOUT_MS;
		const configuredMicSilentMs = vadConfig?.micSilentThresholdMs;
		const micSilentThresholdMs =
			typeof configuredMicSilentMs === "number" &&
			Number.isFinite(configuredMicSilentMs) &&
			configuredMicSilentMs > 0
				? configuredMicSilentMs
				: DEFAULT_MIC_SILENT_THRESHOLD_MS;
		this.silenceWatchdog = new MicSilenceWatchdog(micSilentThresholdMs);
		this.turnProber = new VoiceCallTurnProber(turnProbeTimeoutMs);
	}

	isActive(): boolean {
		return this.active;
	}

	isStarting(): boolean {
		return this.starting;
	}

	isSpeaking(): boolean {
		return this.active && this.vad.isSpeaking();
	}

	isAecEnabled(): boolean {
		return this.aecEnabled;
	}

	setPlaybackActive(playing: boolean): void {
		const prev = this.playbackActive;
		this.playbackActive = playing;
		if (!playing) {
			this.playbackRms = 0;
		}
		if (playing) {
			this.pauseMicSilentTracking();
		} else if (prev && this.canTrackMicSilence()) {
			this.resetMicSilentTracking(false, true);
		}
	}

	setPlaybackRms(rms: number): void {
		this.playbackRms = Number.isFinite(rms) && rms > 0 ? rms : 0;
	}

	setSilenceAlertSuppressed(suppressed: boolean): void {
		const prev = this.silenceAlertSuppressed;
		this.silenceAlertSuppressed = suppressed;
		if (suppressed) {
			this.pauseMicSilentTracking();
		} else if (prev) {
			this.resetMicSilentTracking(false, this.canTrackMicSilence());
		}
	}

	setPaused(paused: boolean): void {
		const prev = this.paused;
		this.paused = paused;
		if (paused) {
			this.turnProber.abort();
			this.vad.reset();
			this.sampleBuf.clearUtterance();
			this.pauseMicSilentTracking();
			this.callbacks.onSpeechStateChange?.(false);
		} else if (prev && this.canTrackMicSilence()) {
			this.resetMicSilentTracking(false, true);
		}
	}

	async start(callbacks: VoiceCallMonitorCallbacks): Promise<void> {
		if (this.active || this.starting) {
			return;
		}
		if (
			typeof navigator === "undefined" ||
			!navigator.mediaDevices ||
			typeof navigator.mediaDevices.getUserMedia !== "function"
		) {
			throw new Error("当前浏览器不支持实时语音麦克风采集");
		}
		if (typeof AudioContext === "undefined") {
			throw new Error("当前浏览器不支持 Web Audio 实时语音检测");
		}

		this.callbacks = callbacks;
		this.starting = true;
		const seq = ++this.sessionSeq;

		let stream: MediaStream;
		try {
			stream = await navigator.mediaDevices.getUserMedia({
				audio: {
					channelCount: 1,
					echoCancellation: { ideal: true },
					noiseSuppression: { ideal: true },
					autoGainControl: { ideal: true },
				},
			});
		} catch (err) {
			if (seq === this.sessionSeq) {
				this.starting = false;
			}
			throw new Error(describeMicError(err));
		}

		if (seq !== this.sessionSeq) {
			for (const track of stream.getTracks()) {
				track.stop();
			}
			return;
		}

		const audioTrack = stream.getAudioTracks()[0];
		const trackSettings =
			audioTrack && typeof audioTrack.getSettings === "function"
				? audioTrack.getSettings()
				: undefined;
		this.aecEnabled = trackSettings?.echoCancellation === true;
		this.callbacks.onAecStatusChange?.(this.aecEnabled);

		let ctx: AudioContext | null = null;
		try {
			ctx = new AudioContext();
			if (ctx.state === "suspended") {
				await ctx.resume().catch(() => {});
			}
			if (seq !== this.sessionSeq) {
				void ctx.close().catch(() => {});
				for (const track of stream.getTracks()) {
					track.stop();
				}
				return;
			}
			this.sampleRate = ctx.sampleRate || 48_000;
			const source = ctx.createMediaStreamSource(stream);
			const processor = ctx.createScriptProcessor(2048, 1, 1);
			const silentGain = ctx.createGain();
			silentGain.gain.value = 0;

			processor.onaudioprocess = (ev) => {
				if (seq !== this.sessionSeq || !this.active || this.paused) {
					return;
				}
				this.handleAudioChunk(ev.inputBuffer.getChannelData(0));
			};

			source.connect(processor);
			processor.connect(silentGain);
			silentGain.connect(ctx.destination);

			this.stream = stream;
			this.audioCtx = ctx;
			this.sourceNode = source;
			this.processorNode = processor;
			this.silentGainNode = silentGain;
			this.vad.reset();
			this.vad.resetNoiseFloor();
			this.sampleBuf.clearAll();
			this.starting = false;
			this.active = true;
			this.silenceWatchdog.hardReset();
			if (this.canTrackMicSilence()) {
				this.armMicSilentWatchdog(seq);
			}
		} catch (err) {
			this.starting = false;
			this.active = false;
			this.silenceWatchdog.hardReset();
			if (ctx && this.audioCtx !== ctx) {
				void ctx.close().catch(() => {});
			}
			for (const track of stream.getTracks()) {
				track.stop();
			}
			this.cleanupNodes();
			throw new Error(describeMicError(err));
		}
	}

	/** Immediately commits the currently captured speech utterance (e.g. manual push-to-send). */
	commitCurrentUtterance(): boolean {
		if (!this.active || !this.sampleBuf.hasUtterance()) {
			return false;
		}
		this.turnProber.abort();
		this.utteranceSeq += 1;
		const chunks = this.sampleBuf.drainUtterance();
		this.vad.reset();
		this.resetMicSilentTracking(true, this.canTrackMicSilence());
		this.callbacks.onSpeechStateChange?.(false);
		this.emitEncodedUtterance(chunks);
		return true;
	}

	stop(): void {
		this.sessionSeq += 1;
		this.utteranceSeq += 1;
		this.turnProber.abort();
		this.starting = false;
		this.active = false;
		this.paused = false;
		this.silenceAlertSuppressed = false;
		this.aecEnabled = false;
		this.playbackRms = 0;
		this.vad.reset();
		this.sampleBuf.clearAll();
		this.pauseMicSilentTracking();
		this.cleanupNodes();
		this.callbacks.onAecStatusChange?.(false);
		this.callbacks.onSpeechStateChange?.(false);
		this.callbacks.onLevel?.(0);
	}

	private canTrackMicSilence(): boolean {
		return (
			this.active &&
			!this.paused &&
			!this.playbackActive &&
			!this.silenceAlertSuppressed &&
			!this.vad.isSpeaking()
		);
	}

	private armMicSilentWatchdog(expectedSeq = this.sessionSeq): void {
		this.silenceWatchdog.arm(
			() => expectedSeq === this.sessionSeq && this.canTrackMicSilence(),
			this.callbacks.onMicSilent,
		);
	}

	private pauseMicSilentTracking(): void {
		this.silenceWatchdog.pause(this.callbacks.onMicSilent);
	}

	private resetMicSilentTracking(notifyClear: boolean, rearmWatchdog: boolean): void {
		const seq = this.sessionSeq;
		this.silenceWatchdog.reset(
			notifyClear,
			rearmWatchdog,
			() => seq === this.sessionSeq && this.canTrackMicSilence(),
			this.callbacks.onMicSilent,
		);
	}

	private handleAudioChunk(input: Float32Array): void {
		if (input.length === 0) {
			return;
		}
		let sumSq = 0;
		for (let i = 0; i < input.length; i++) {
			sumSq += input[i] * input[i];
		}
		const rms = Math.sqrt(sumSq / input.length);
		const now = Date.now();
		if (now - this.lastLevelEmitAt >= 60) {
			this.lastLevelEmitAt = now;
			this.callbacks.onLevel?.(Math.min(1, rms * 5));
		}

		const copy = new Float32Array(input.length);
		copy.set(input);
		const dtMs = (input.length / this.sampleRate) * 1000;
		const wasSpeaking = this.vad.isSpeaking();
		const startThreshold = this.vad.getEffectiveSpeechStartRms();
		const semanticEnabled = typeof this.callbacks.checkTurn === "function";
		const decision = this.vad.processFrame(
			rms,
			dtMs,
			this.playbackActive,
			this.playbackRms,
			semanticEnabled,
		);

		if (decision.started) {
			this.turnProber.abort();
			this.pauseMicSilentTracking();
			this.utteranceSeq += 1;
			this.sampleBuf.startFromPreRoll(copy);
			this.callbacks.onSpeechStateChange?.(true);
			if (decision.triggerBargeIn) {
				this.callbacks.onBargeIn?.();
			}
			return;
		}

		if (decision.state === "speaking") {
			this.pauseMicSilentTracking();
			this.sampleBuf.appendSpeaking(copy, this.sampleRate * MAX_UTTERANCE_SECONDS);
			if (rms >= this.vad.getEffectiveSpeechHoldRms() && this.turnProber.isInFlight()) {
				this.turnProber.abort();
			}
			if (decision.probeSemanticTurn && !this.turnProber.isInFlight() && this.callbacks.checkTurn) {
				this.triggerSemanticTurnProbe();
			}
			return;
		}

		if (decision.commitUtterance) {
			this.turnProber.abort();
			this.utteranceSeq += 1;
			const chunks = this.sampleBuf.drainUtterance(copy);
			this.resetMicSilentTracking(true, this.canTrackMicSilence());
			this.callbacks.onSpeechStateChange?.(false);
			this.emitEncodedUtterance(chunks);
			return;
		}

		if (decision.discardTooShort) {
			this.turnProber.abort();
			this.sampleBuf.clearUtterance();
			this.resetMicSilentTracking(true, this.canTrackMicSilence());
			if (wasSpeaking) {
				this.callbacks.onSpeechStateChange?.(false);
			}
		} else if (!this.canTrackMicSilence()) {
			this.pauseMicSilentTracking();
		} else if (rms >= startThreshold) {
			this.resetMicSilentTracking(true, true);
		} else {
			const seq = this.sessionSeq;
			this.silenceWatchdog.advanceIdle(
				dtMs,
				() => seq === this.sessionSeq && this.canTrackMicSilence(),
				this.callbacks.onMicSilent,
			);
		}

		this.sampleBuf.pushIdlePreRoll(copy, Math.round((this.sampleRate * PRE_ROLL_MS) / 1000));
	}

	private triggerSemanticTurnProbe(): void {
		const checkTurn = this.callbacks.checkTurn;
		if (!checkTurn || !this.active || !this.sampleBuf.hasUtterance()) {
			return;
		}
		const seq = this.sessionSeq;
		const uttSeq = this.utteranceSeq;
		this.turnProber.probe({
			chunks: this.sampleBuf.getUtteranceChunks(),
			sampleRate: this.sampleRate,
			checkTurn,
			isCurrentSpeaking: () =>
				seq === this.sessionSeq &&
				uttSeq === this.utteranceSeq &&
				this.active &&
				this.vad.isSpeaking(),
			isCurrentActive: () => seq === this.sessionSeq && uttSeq === this.utteranceSeq && this.active,
			onFallback: () => this.vad.fallbackToSilenceVad(),
			onComplete: () => {
				const commitDecision = this.vad.commitFromSemanticTurn();
				this.utteranceSeq += 1;
				const chunks = this.sampleBuf.drainUtterance();
				this.resetMicSilentTracking(true, this.canTrackMicSilence());
				this.callbacks.onSpeechStateChange?.(false);
				if (commitDecision.commitUtterance && chunks.length > 0) {
					this.emitEncodedUtterance(chunks);
				}
			},
		});
	}

	private emitEncodedUtterance(chunks: Float32Array[]): void {
		if (chunks.length === 0 || !this.callbacks.onUtterance) {
			return;
		}
		const merged = concatFloat32Chunks(chunks);
		this.callbacks.onUtterance?.(encodeMonoSamplesToWavAudio(merged, this.sampleRate));
	}

	private cleanupNodes(): void {
		if (this.processorNode) {
			this.processorNode.onaudioprocess = null;
			try {
				this.processorNode.disconnect();
			} catch {
				// Ignore disconnect errors.
			}
			this.processorNode = null;
		}
		if (this.sourceNode) {
			try {
				this.sourceNode.disconnect();
			} catch {
				// Ignore disconnect errors.
			}
			this.sourceNode = null;
		}
		if (this.silentGainNode) {
			try {
				this.silentGainNode.disconnect();
			} catch {
				// Ignore disconnect errors.
			}
			this.silentGainNode = null;
		}
		if (this.audioCtx) {
			void this.audioCtx.close().catch(() => {});
			this.audioCtx = null;
		}
		if (this.stream) {
			for (const track of this.stream.getTracks()) {
				track.stop();
			}
			this.stream = null;
		}
	}
}
