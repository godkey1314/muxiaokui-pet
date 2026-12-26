export interface EnergyVadConfig {
	speechStartRms?: number;
	speechHoldRms?: number;
	bargeInRms?: number;
	bargeInPlaybackGain?: number;
	minSpeechConfirmMs?: number;
	minBargeInConfirmMs?: number;
	silenceCommitMs?: number;
	semanticProbeSilenceMs?: number;
	semanticReprobeIntervalMs?: number;
	maxSemanticHoldSilenceMs?: number;
	minUtteranceMs?: number;
	maxUtteranceMs?: number;
	turnProbeTimeoutMs?: number;
	micSilentThresholdMs?: number;
}

export interface VadFrameDecision {
	state: "idle" | "speaking";
	started: boolean;
	triggerBargeIn: boolean;
	probeSemanticTurn: boolean;
	commitUtterance: boolean;
	discardTooShort: boolean;
	speechDurationMs: number;
}

export class EnergyVadDetector {
	private readonly speechStartRms: number;
	private readonly speechHoldRms: number;
	private readonly bargeInRms: number;
	private readonly bargeInPlaybackGain: number;
	private readonly minSpeechConfirmMs: number;
	private readonly minBargeInConfirmMs: number;
	private readonly silenceCommitMs: number;
	private readonly semanticProbeSilenceMs: number;
	private readonly semanticReprobeIntervalMs: number;
	private readonly maxSemanticHoldSilenceMs: number;
	private readonly minUtteranceMs: number;
	private readonly maxUtteranceMs: number;

	private speaking = false;
	private aboveMs = 0;
	private silenceMs = 0;
	private speechMs = 0;
	private lastSemanticProbeSilenceMs = -1;
	private semanticFallbackForUtterance = false;
	private noiseFloorRms = 0.004;
	private noiseSamples = 0;
	private utterancePeakRms = 0;

	constructor(cfg: EnergyVadConfig = {}) {
		this.speechStartRms = cfg.speechStartRms ?? 0.024;
		this.speechHoldRms = cfg.speechHoldRms ?? 0.014;
		this.bargeInRms = cfg.bargeInRms ?? 0.064;
		this.bargeInPlaybackGain = cfg.bargeInPlaybackGain ?? 0.35;
		this.minSpeechConfirmMs = cfg.minSpeechConfirmMs ?? 160;
		this.minBargeInConfirmMs = cfg.minBargeInConfirmMs ?? 160;
		this.silenceCommitMs = cfg.silenceCommitMs ?? 700;
		this.semanticProbeSilenceMs = cfg.semanticProbeSilenceMs ?? 260;
		this.semanticReprobeIntervalMs = cfg.semanticReprobeIntervalMs ?? 320;
		this.maxSemanticHoldSilenceMs = cfg.maxSemanticHoldSilenceMs ?? 1450;
		this.minUtteranceMs = cfg.minUtteranceMs ?? 350;
		this.maxUtteranceMs = cfg.maxUtteranceMs ?? 20_000;
	}

	reset(): void {
		this.speaking = false;
		this.aboveMs = 0;
		this.silenceMs = 0;
		this.speechMs = 0;
		this.lastSemanticProbeSilenceMs = -1;
		this.semanticFallbackForUtterance = false;
		this.utterancePeakRms = 0;
	}

	resetNoiseFloor(): void {
		this.noiseFloorRms = 0.004;
		this.noiseSamples = 0;
	}

	isSpeaking(): boolean {
		return this.speaking;
	}

	getSpeechHoldRms(): number {
		return this.speechHoldRms;
	}

	getNoiseFloorRms(): number {
		return this.noiseFloorRms;
	}

	getEffectiveSpeechStartRms(): number {
		return Math.max(this.speechStartRms, this.noiseFloorRms * 2.0 + 0.008);
	}

	getEffectiveSpeechHoldRms(): number {
		const noiseGuard = this.noiseFloorRms * 1.35 + 0.004;
		// When Chromium AGC lifts background gain after loud speech, require energy to stay above
		// a bounded fraction of the utterance peak so constant fan/AGC floor cannot stall silence detection.
		const peakGuard =
			this.utterancePeakRms > 0.06 ? Math.min(0.032, this.utterancePeakRms * 0.24) : 0;
		return Math.max(this.speechHoldRms, noiseGuard, peakGuard);
	}

	/** Invoked when Smart Turn v3.2 is missing or unavailable so the current utterance seamlessly uses silence VAD. */
	fallbackToSilenceVad(): void {
		this.semanticFallbackForUtterance = true;
	}

	/** Invoked when Smart Turn v3.2 confirms the user finished speaking; ends the utterance immediately. */
	commitFromSemanticTurn(): VadFrameDecision {
		if (!this.speaking) {
			return {
				state: "idle",
				started: false,
				triggerBargeIn: false,
				probeSemanticTurn: false,
				commitUtterance: false,
				discardTooShort: false,
				speechDurationMs: 0,
			};
		}
		const spokenMs = Math.max(0, this.speechMs - this.silenceMs);
		this.reset();
		if (spokenMs < this.minUtteranceMs) {
			return {
				state: "idle",
				started: false,
				triggerBargeIn: false,
				probeSemanticTurn: false,
				commitUtterance: false,
				discardTooShort: true,
				speechDurationMs: spokenMs,
			};
		}
		return {
			state: "idle",
			started: false,
			triggerBargeIn: false,
			probeSemanticTurn: false,
			commitUtterance: true,
			discardTooShort: false,
			speechDurationMs: spokenMs,
		};
	}

	processFrame(
		rms: number,
		dtMs: number,
		playbackActive: boolean,
		playbackRms = 0,
		semanticEnabled = false,
	): VadFrameDecision {
		const dt = Number.isFinite(dtMs) && dtMs > 0 ? dtMs : 0;
		const safeRms = Number.isFinite(rms) && rms > 0 ? rms : 0;
		const safePlaybackRms = Number.isFinite(playbackRms) && playbackRms > 0 ? playbackRms : 0;
		if (!this.speaking) {
			// Dynamic anti-self-interrupt margin: scale barge-in threshold with live speaker playback energy
			// so acoustic leakage cannot self-trigger while direct human speech confirms in <200ms.
			const dynamicBargeInThreshold = Math.max(
				this.bargeInRms,
				safePlaybackRms * this.bargeInPlaybackGain + 0.022,
			);
			const startThreshold = playbackActive
				? dynamicBargeInThreshold
				: this.getEffectiveSpeechStartRms();
			const confirmMs = playbackActive ? this.minBargeInConfirmMs : this.minSpeechConfirmMs;
			if (safeRms >= startThreshold) {
				this.aboveMs += dt;
				if (safeRms > this.utterancePeakRms) {
					this.utterancePeakRms = safeRms;
				}
				if (this.aboveMs >= confirmMs) {
					this.speaking = true;
					this.speechMs = this.aboveMs;
					this.silenceMs = 0;
					this.aboveMs = 0;
					this.lastSemanticProbeSilenceMs = -1;
					this.semanticFallbackForUtterance = false;
					return {
						state: "speaking",
						started: true,
						triggerBargeIn: playbackActive,
						probeSemanticTurn: false,
						commitUtterance: false,
						discardTooShort: false,
						speechDurationMs: this.speechMs,
					};
				}
			} else {
				this.aboveMs = 0;
				this.utterancePeakRms = 0;
				if (!playbackActive) {
					const clampedSample = Math.min(0.035, Math.max(0.002, safeRms));
					if (this.noiseSamples === 0) {
						this.noiseFloorRms = clampedSample;
					} else {
						const alpha =
							this.noiseSamples < 10 ? 0.25 : clampedSample <= this.noiseFloorRms ? 0.12 : 0.05;
						this.noiseFloorRms = Math.min(
							0.035,
							Math.max(0.002, this.noiseFloorRms * (1 - alpha) + clampedSample * alpha),
						);
					}
					this.noiseSamples += 1;
				}
			}
			return {
				state: "idle",
				started: false,
				triggerBargeIn: false,
				probeSemanticTurn: false,
				commitUtterance: false,
				discardTooShort: false,
				speechDurationMs: 0,
			};
		}

		this.speechMs += dt;
		if (safeRms > this.utterancePeakRms) {
			this.utterancePeakRms = safeRms;
		}
		if (safeRms >= this.getEffectiveSpeechHoldRms()) {
			this.silenceMs = 0;
			this.lastSemanticProbeSilenceMs = -1;
		} else {
			this.silenceMs += dt;
		}

		if (this.speechMs >= this.maxUtteranceMs) {
			const dur = this.speechMs;
			this.reset();
			return {
				state: "idle",
				started: false,
				triggerBargeIn: false,
				probeSemanticTurn: false,
				commitUtterance: true,
				discardTooShort: false,
				speechDurationMs: dur,
			};
		}

		const useSemantic = semanticEnabled && !this.semanticFallbackForUtterance;
		const effectiveCommitSilenceMs = useSemantic
			? this.maxSemanticHoldSilenceMs
			: this.silenceCommitMs;

		if (this.silenceMs >= effectiveCommitSilenceMs) {
			const spokenMs = Math.max(0, this.speechMs - this.silenceMs);
			this.reset();
			if (spokenMs < this.minUtteranceMs) {
				return {
					state: "idle",
					started: false,
					triggerBargeIn: false,
					probeSemanticTurn: false,
					commitUtterance: false,
					discardTooShort: true,
					speechDurationMs: spokenMs,
				};
			}
			return {
				state: "idle",
				started: false,
				triggerBargeIn: false,
				probeSemanticTurn: false,
				commitUtterance: true,
				discardTooShort: false,
				speechDurationMs: spokenMs,
			};
		}

		let probeSemanticTurn = false;
		if (useSemantic && this.silenceMs >= this.semanticProbeSilenceMs) {
			const spokenMs = Math.max(0, this.speechMs - this.silenceMs);
			if (
				spokenMs >= this.minUtteranceMs &&
				(this.lastSemanticProbeSilenceMs < 0 ||
					this.silenceMs - this.lastSemanticProbeSilenceMs >= this.semanticReprobeIntervalMs)
			) {
				this.lastSemanticProbeSilenceMs = this.silenceMs;
				probeSemanticTurn = true;
			}
		}

		return {
			state: "speaking",
			started: false,
			triggerBargeIn: false,
			probeSemanticTurn,
			commitUtterance: false,
			discardTooShort: false,
			speechDurationMs: this.speechMs,
		};
	}
}
