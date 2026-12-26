export { type AudioPlaybackHandle, sampleAnalyserRms } from "./audio/audioStreamPlayer.ts";
export {
	type EnergyVadConfig,
	EnergyVadDetector,
	type VadFrameDecision,
} from "./audio/energyVad.ts";
export { MicWavRecorder } from "./audio/micWavRecorder.ts";
export {
	type AudioPlaybackProgress,
	cleanSpokenText,
	computeSpokenTruncation,
	computeStreamPlaybackProgress,
	hasSpeakableText,
	IncrementalSentenceSplitter,
	isPartialSilentMarkerPrefix,
	isSilentTurnText,
	type StreamAudioSpan,
	stripDisplayControlMarkers,
} from "./audio/spokenText.ts";
export {
	StageMediaController,
	type StageMediaControllerOptions,
} from "./audio/stageMediaController.ts";
export type { StageMediaApi } from "./audio/stageMediaSupport.ts";
export { VoiceCallMonitor, type VoiceCallMonitorCallbacks } from "./audio/voiceCallMonitor.ts";
export {
	VoiceCueAuditionPlayer,
	type VoiceCueAuditionPlayerOptions,
} from "./audio/voiceCueAuditionPlayer.ts";
export {
	arrayBufferToBase64,
	decodeBase64ToBlobUrl,
	encodeMonoPcm16Wav,
	pcm16LeChunkToFloat32,
	type RecordedWavAudio,
} from "./audio/wavCodec.ts";
