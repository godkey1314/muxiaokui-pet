import { ApiClientError } from "./apiTransport.ts";
import type {
	CharacterPackView,
	ChatCancelRequest,
	ChatCancelResponse,
	ChatSendRequest,
	ChatSendResponse,
	ErrorResponse,
	SynthesizedVoiceBlob,
	SynthesizedVoiceStream,
	VoiceSynthesizeRequest,
} from "./protocol.ts";

export interface CompanionTransport {
	readonly baseUrl: string;
	request<T>(path: string, init?: RequestInit): Promise<T>;
	parseBinaryError(res: Response): Promise<ApiClientError>;
}

export async function parseCompanionBinaryError(res: Response): Promise<ApiClientError> {
	const text = await res.text().catch(() => "");
	let parsed: Partial<ErrorResponse> | null = null;
	if (text.trim().length > 0) {
		try {
			parsed = JSON.parse(text) as Partial<ErrorResponse>;
		} catch {
			parsed = null;
		}
	}
	const code = parsed?.error?.code ?? `HTTP_${res.status}`;
	const msg = parsed?.error?.message ?? (text.trim() || `请求失败（HTTP ${res.status}）`);
	return new ApiClientError(res.status, code, msg);
}

function parseOptionalNumberHeader(headers: Headers, name: string): number | undefined {
	const raw = headers.get(name);
	if (!raw) {
		return undefined;
	}
	const num = Number(raw);
	return Number.isFinite(num) ? num : undefined;
}

export async function synthesizeVoiceStreamRequest(
	transport: CompanionTransport,
	payload: VoiceSynthesizeRequest,
	signal?: AbortSignal,
): Promise<SynthesizedVoiceStream> {
	const res = await fetch(`${transport.baseUrl}/api/voice/synthesize/stream`, {
		method: "POST",
		headers: { "Content-Type": "application/json" },
		body: JSON.stringify(payload),
		signal,
	});
	if (!res.ok) {
		throw await transport.parseBinaryError(res);
	}
	if (!res.body) {
		throw new ApiClientError(res.status, "EMPTY_STREAM", "语音流式合成未返回可读音频流");
	}
	const mimeType = res.headers.get("Content-Type") || "audio/pcm";
	const isRawPcm = mimeType.toLowerCase().startsWith("audio/pcm");
	return {
		stream: res.body,
		mimeType,
		sampleRate: parseOptionalNumberHeader(res.headers, "X-Sample-Rate") ?? 24000,
		channels: parseOptionalNumberHeader(res.headers, "X-Channels") ?? 1,
		sampleFormat: res.headers.get("X-Sample-Format") || (isRawPcm ? "s16le" : ""),
		device: res.headers.get("X-Inference-Device") || undefined,
	};
}

export async function synthesizeVoiceBlobRequest(
	transport: CompanionTransport,
	payload: VoiceSynthesizeRequest,
	signal?: AbortSignal,
): Promise<SynthesizedVoiceBlob> {
	const res = await fetch(`${transport.baseUrl}/api/voice/synthesize`, {
		method: "POST",
		headers: { "Content-Type": "application/json" },
		body: JSON.stringify(payload),
		signal,
	});
	if (!res.ok) {
		throw await transport.parseBinaryError(res);
	}
	const blob = await res.blob();
	if (blob.size === 0) {
		throw new ApiClientError(res.status, "EMPTY_AUDIO", "语音合成返回空音频");
	}
	return {
		blob,
		mimeType: res.headers.get("Content-Type") || blob.type || "audio/wav",
		sampleRate: parseOptionalNumberHeader(res.headers, "X-Sample-Rate"),
		audioDurationMs: parseOptionalNumberHeader(res.headers, "X-Audio-Duration-Ms"),
		latencyMs: parseOptionalNumberHeader(res.headers, "X-Latency-Ms"),
		device: res.headers.get("X-Inference-Device") || undefined,
	};
}

export function uploadVoiceReferenceAudioRequest(
	transport: Pick<CompanionTransport, "request">,
	file: Blob,
	filename: string,
	options?: { refText?: string; signal?: AbortSignal },
): Promise<CharacterPackView> {
	const form = new FormData();
	form.append("file", file, filename);
	const trimmedRefText = options?.refText?.trim() ?? "";
	if (trimmedRefText.length > 0) {
		form.append("refText", trimmedRefText);
	}
	return transport.request<CharacterPackView>("/api/voice/reference-audio", {
		method: "POST",
		body: form,
		signal: options?.signal,
	});
}

export function sendChatMessageRequest(
	transport: Pick<CompanionTransport, "request">,
	text: string,
	optionsOrSignal?: AbortSignal | (Omit<ChatSendRequest, "text"> & { signal?: AbortSignal }),
): Promise<ChatSendResponse> {
	let signal: AbortSignal | undefined;
	const body: ChatSendRequest = { text };
	if (optionsOrSignal instanceof AbortSignal) {
		signal = optionsOrSignal;
	} else if (optionsOrSignal) {
		signal = optionsOrSignal.signal;
		if (optionsOrSignal.emotion) {
			body.emotion = optionsOrSignal.emotion;
		}
		if (optionsOrSignal.events && optionsOrSignal.events.length > 0) {
			body.events = optionsOrSignal.events;
		}
	}
	return transport.request<ChatSendResponse>("/api/chat/send", {
		method: "POST",
		body: JSON.stringify(body),
		signal,
	});
}

export function cancelChatRequest(
	transport: Pick<CompanionTransport, "request">,
	optionsOrSignal?: AbortSignal | (ChatCancelRequest & { signal?: AbortSignal }),
): Promise<ChatCancelResponse> {
	let signal: AbortSignal | undefined;
	let payload: ChatCancelRequest | undefined;
	if (optionsOrSignal instanceof AbortSignal) {
		signal = optionsOrSignal;
	} else if (optionsOrSignal) {
		const { signal: sig, ...rest } = optionsOrSignal;
		signal = sig;
		if (
			rest.fullText !== undefined ||
			rest.spokenText !== undefined ||
			rest.spokenChars !== undefined ||
			rest.totalChars !== undefined ||
			rest.playedMs !== undefined
		) {
			payload = rest;
		}
	}
	return transport.request<ChatCancelResponse>("/api/chat/cancel", {
		method: "POST",
		body: payload ? JSON.stringify(payload) : undefined,
		signal,
	});
}
