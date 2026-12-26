import type {
	ClientDiagnosticEvent,
	SynthesizedVoiceBlob,
	SynthesizedVoiceStream,
} from "../protocol.ts";
import type { AudioPlaybackProgress } from "./spokenText.ts";

export interface StageMediaApi {
	synthesizeVoice(
		payload: { text: string; language?: string; voice?: string; chunkSize?: number },
		signal?: AbortSignal,
	): Promise<SynthesizedVoiceBlob>;
	synthesizeVoiceStream?(
		payload: { text: string; language?: string; voice?: string; chunkSize?: number },
		signal?: AbortSignal,
	): Promise<SynthesizedVoiceStream>;
}

export interface PreparedMediaItem {
	kind: "audio" | "pcm-stream";
	text: string;
	blob?: Blob;
	streamRes?: SynthesizedVoiceStream;
	estimatedDurationMs?: number;
}

export interface QueuedSentenceSlot {
	id: number;
	text: string;
	ctrl: AbortController;
	ready: Promise<PreparedMediaItem | null>;
	resolvedItem: PreparedMediaItem | null;
}

export const MAX_PREFETCH_INFLIGHT = 2;

export function describeErrorDetail(err: unknown, fallback: string): string {
	if (err instanceof Error && err.message.trim()) {
		return err.message.trim();
	}
	if (typeof err === "string" && err.trim()) {
		return err.trim();
	}
	return fallback;
}

export function isInterruptedSynthesisError(err: unknown): boolean {
	if (!err || typeof err !== "object") {
		return false;
	}
	const rec = err as { status?: unknown; code?: unknown; name?: unknown };
	return rec.status === 499 || rec.code === "TTS_INTERRUPTED" || rec.name === "AbortError";
}

export async function prepareSentenceMedia(params: {
	api: StageMediaApi;
	canUsePcmStreaming: boolean;
	text: string;
	signal: AbortSignal;
	isStale: () => boolean;
	emitDiagnostic: (event: Omit<ClientDiagnosticEvent, "timestampMs">) => void;
	onSynthError: (msg: string) => void;
}): Promise<PreparedMediaItem | null> {
	const { api, canUsePcmStreaming, text, signal, isStale, emitDiagnostic, onSynthError } = params;
	if (canUsePcmStreaming && api.synthesizeVoiceStream) {
		try {
			const streamRes = await api.synthesizeVoiceStream(
				{ text, language: "zh", chunkSize: 4 },
				signal,
			);
			if (signal.aborted || isStale()) {
				void streamRes.stream.cancel().catch(() => {});
				return null;
			}
			const fmt = streamRes.sampleFormat.toLowerCase();
			const isRawPcm = streamRes.mimeType.toLowerCase().startsWith("audio/pcm");
			if (isRawPcm && (fmt === "s16le" || fmt === "pcm_s16le")) {
				return {
					kind: "pcm-stream",
					text,
					streamRes,
				};
			}
			// API TTS fallback returns a single audio/wav or audio/mpeg stream: collect into a Blob cleanly.
			const blob = await new Response(streamRes.stream, {
				headers: { "Content-Type": streamRes.mimeType },
			}).blob();
			if (signal.aborted || isStale() || blob.size === 0) {
				return null;
			}
			return {
				kind: "audio",
				text,
				blob,
			};
		} catch (err) {
			if (signal.aborted || isStale() || isInterruptedSynthesisError(err)) {
				return null;
			}
			emitDiagnostic({
				level: "warn",
				category: "voice",
				event: "tts_stream_fallback",
				detail: describeErrorDetail(err, "streaming TTS failed"),
				meta: {
					chars: Array.from(text).length,
				},
			});
			// Fall through to standard buffered synthesizeVoice so live conversation never breaks.
		}
	}

	let synth: SynthesizedVoiceBlob;
	try {
		synth = await api.synthesizeVoice({ text, language: "zh" }, signal);
	} catch (err) {
		if (signal.aborted || isStale() || isInterruptedSynthesisError(err)) {
			return null;
		}
		const errDetail = describeErrorDetail(err, "语音合成失败，已切换纯字幕展示");
		emitDiagnostic({
			level: "error",
			category: "voice",
			event: "tts_synth_error",
			detail: errDetail,
			meta: {
				chars: Array.from(text).length,
			},
		});
		onSynthError(err instanceof Error ? err.message : "语音合成失败，已切换纯字幕展示");
		return null;
	}

	if (signal.aborted || isStale()) {
		return null;
	}

	return {
		kind: "audio",
		text,
		blob: synth.blob,
		estimatedDurationMs: synth.audioDurationMs,
	};
}

export function buildPlayDoneDiagnosticEvent(params: {
	kind: PreparedMediaItem["kind"];
	text: string;
	outcome: "ended" | "blocked" | "error";
	prog?: AudioPlaybackProgress;
	scheduledMs?: number;
	estimatedDurationMs?: number;
	startedAtMs: number;
	errorDetail: string | null;
}): Omit<ClientDiagnosticEvent, "timestampMs"> {
	const level =
		params.outcome === "ended" ? "info" : params.outcome === "blocked" ? "warn" : "error";
	const playedMs = Math.max(
		0,
		Math.round(
			params.prog?.playedMs ??
				(params.outcome === "ended" ? Math.max(0, Date.now() - params.startedAtMs) : 0),
		),
	);
	const rawTotalMs =
		params.prog?.totalMs && params.prog.totalMs > 0
			? params.prog.totalMs
			: (params.scheduledMs ?? params.estimatedDurationMs ?? 0);
	const totalMs = Math.max(0, Math.round(rawTotalMs));
	const detail =
		params.outcome === "ended"
			? undefined
			: params.errorDetail ||
				(params.outcome === "blocked" ? "autoplay blocked" : "audio playback error");
	return {
		level,
		category: "voice",
		event: "tts_play_done",
		...(detail ? { detail } : {}),
		meta: {
			kind: params.kind,
			chars: Array.from(params.text).length,
			playedMs,
			totalMs,
			outcome: params.outcome,
		},
	};
}
