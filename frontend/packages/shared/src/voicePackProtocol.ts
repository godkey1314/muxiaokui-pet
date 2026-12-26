import type { SensoryMode } from "./protocol.ts";

export interface VoiceTranscribeRequest {
	audioBase64: string;
	audioMime?: string;
	language?: string;
}

export interface VoiceTranscribeResponse {
	text: string;
	language?: string;
	emotion?: string;
	events?: string[];
	latencyMs: number;
	audioDurationMs?: number;
	device?: string;
	mode: SensoryMode;
}

export interface VoiceTurnCheckRequest {
	audioBase64: string;
	audioMime?: string;
	threshold?: number;
}

export interface VoiceTurnCheckResponse {
	complete: boolean;
	probability: number;
	threshold: number;
	inferenceMs?: number;
	audioDurationMs?: number;
	device?: string;
	fallback: boolean;
	reason?: string;
}

export interface VoiceSynthesizeRequest {
	text: string;
	language?: string;
	voice?: string;
	chunkSize?: number;
}

export interface VoiceInterruptResponse {
	interrupted: boolean;
}

export interface VoicePackLineView {
	id: string;
	text: string;
	bubbleText: string;
	speakerSlot: string;
	audioReady: boolean;
	audioFilename?: string;
	audioMime?: string;
	audioUrl?: string;
	durationSec?: number;
	sampleRate?: number;
	sizeBytes?: number;
	versionTag?: string;
	updatedAt?: string;
}

export interface VoicePackGroup {
	id: string;
	label: string;
}

export interface VoicePackSlotView {
	slot: string;
	label: string;
	builtin?: boolean;
	groupIds?: string[];
	lines: VoicePackLineView[];
}

export interface VoicePackView {
	packId: string;
	readonly: boolean;
	versionTag: string;
	groups?: VoicePackGroup[] | null;
	slots: VoicePackSlotView[];
}

export interface VoicePackLineInput {
	id: string;
	text: string;
	bubbleText: string;
	speakerSlot: string;
}

export interface VoicePackSlotInput {
	slot: string;
	label: string;
	groupIds?: string[];
	lines: VoicePackLineInput[];
}

export interface UpdateVoicePackRequest {
	groups?: VoicePackGroup[] | null;
	slots: VoicePackSlotInput[];
}

export interface SynthesizeVoicePackRequest {
	slot?: string;
	lineId?: string;
	synthesizeAll?: boolean;
	force?: boolean;
	speakerSlot?: string;
	language?: string;
}

export interface VoicePackSynthFailure {
	slot: string;
	lineId: string;
	error: string;
}

export interface SynthesizeVoicePackResponse {
	voicePack: VoicePackView;
	synthesized: number;
	skipped: number;
	failed: VoicePackSynthFailure[];
	elapsedMs: number;
}

export interface SynthesizedVoiceBlob {
	blob: Blob;
	mimeType: string;
	sampleRate?: number;
	audioDurationMs?: number;
	latencyMs?: number;
	device?: string;
}

export interface SynthesizedVoiceStream {
	stream: ReadableStream<Uint8Array>;
	mimeType: string;
	sampleRate: number;
	channels: number;
	sampleFormat: string;
	device?: string;
}

export interface PlaybackInterruptionReport {
	truncated: boolean;
	fullText: string;
	spokenText: string;
	spokenChars: number;
	totalChars: number;
	playedMs: number;
}

export type StagePlaybackPhase = "idle" | "synthesizing" | "speaking";
export type VoiceCallPhase = "off" | "starting" | "listening" | "speaking" | "transcribing";

export interface StageMediaState {
	phase: StagePlaybackPhase;
	speakingText: string;
	muted: boolean;
	autoplayBlocked: boolean;
	queueDepth: number;
	error: string | null;
}

export type VoiceRuntimeState = "stopped" | "starting" | "warming" | "ready" | "stopping" | "error";

export interface VoiceEngineRuntimeStatus {
	state: VoiceRuntimeState;
	warmed?: Record<string, boolean>;
	device?: string;
	turnReady?: boolean;
	error?: string;
}

export interface VoiceRuntimeStatus {
	state: VoiceRuntimeState;
	warmed?: Record<string, boolean>;
	ttsDevice?: string;
	error?: string;
	tts?: VoiceEngineRuntimeStatus;
	stt?: VoiceEngineRuntimeStatus;
}
