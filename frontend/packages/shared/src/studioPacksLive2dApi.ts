import { ApiClientError } from "./apiTransport.ts";
import type { BundleApiTransport } from "./bundleApi.ts";
import type {
	CharacterPackView,
	CreatePackRequest,
	DSHPersonaListResponse,
	DSHWebSessionResponse,
	DiagnosticLogLevelFilter,
	DiagnosticLogSource,
	DiagnosticLogsResponse,
	DownloadCancelResponse,
	DownloadStartedResponse,
	Live2DDeleteResponse,
	Live2DDisplayConfig,
	Live2DListResponse,
	Live2DModelView,
	Live2DPreviewSyncResponse,
	LocalModelImportResponse,
	PackDeleteResponse,
	PackListResponse,
	PackMediaSlot,
	SynthesizeVoicePackRequest,
	SynthesizeVoicePackResponse,
	SystemMetricsSnapshot,
	UpdateLive2DLabelsRequest,
	UpdateLive2DModelRequest,
	UpdatePackRequest,
	UpdateVoicePackRequest,
	VoicePackView,
} from "./protocol.ts";

export interface StudioApiTransport extends BundleApiTransport {
	withPetModelQuery(path: string): string;
}

export interface StudioDiagnosticLogQuery {
	source?: DiagnosticLogSource;
	level?: DiagnosticLogLevelFilter;
	q?: string;
	limit?: number;
}

export function importStudioLocalModelRequest(
	transport: StudioApiTransport,
	sourceDir: string,
	signal?: AbortSignal,
): Promise<LocalModelImportResponse> {
	return transport.request<LocalModelImportResponse>("/api/studio/models/import", {
		method: "POST",
		body: JSON.stringify({ sourceDir }),
		signal,
	});
}

export function installRuntimeRequest(
	transport: StudioApiTransport,
	id: string,
	signal?: AbortSignal,
): Promise<DownloadStartedResponse> {
	return transport.request<DownloadStartedResponse>(
		`/api/studio/runtime/${encodeURIComponent(id)}/install`,
		{ method: "POST", signal },
	);
}

export function cancelRuntimeInstallRequest(
	transport: StudioApiTransport,
	id: string,
	signal?: AbortSignal,
): Promise<DownloadCancelResponse> {
	return transport.request<DownloadCancelResponse>(
		`/api/studio/runtime/${encodeURIComponent(id)}/cancel`,
		{ method: "POST", signal },
	);
}

export function getDSHWebSessionRequest(
	transport: StudioApiTransport,
	signal?: AbortSignal,
): Promise<DSHWebSessionResponse> {
	return transport.request<DSHWebSessionResponse>("/api/studio/dsh/web-session", { signal });
}

export function listStudioDSHPersonasRequest(
	transport: StudioApiTransport,
	signal?: AbortSignal,
): Promise<DSHPersonaListResponse> {
	return transport.request<DSHPersonaListResponse>("/api/studio/dsh/personas", { signal });
}

export function listStudioPacksRequest(
	transport: StudioApiTransport,
	signal?: AbortSignal,
): Promise<PackListResponse> {
	return transport.request<PackListResponse>("/api/studio/packs", { signal });
}

export function createStudioPackRequest(
	transport: StudioApiTransport,
	payload: CreatePackRequest,
	signal?: AbortSignal,
): Promise<CharacterPackView> {
	return transport.request<CharacterPackView>("/api/studio/packs", {
		method: "POST",
		body: JSON.stringify(payload),
		signal,
	});
}

export function updateStudioPackRequest(
	transport: StudioApiTransport,
	id: string,
	payload: UpdatePackRequest,
	signal?: AbortSignal,
): Promise<CharacterPackView> {
	return transport.request<CharacterPackView>(`/api/studio/packs/${encodeURIComponent(id)}`, {
		method: "PUT",
		body: JSON.stringify(payload),
		signal,
	});
}

export function setActiveStudioPackRequest(
	transport: StudioApiTransport,
	packId: string,
	signal?: AbortSignal,
): Promise<CharacterPackView> {
	return transport.request<CharacterPackView>("/api/studio/packs/active", {
		method: "PUT",
		body: JSON.stringify({ packId }),
		signal,
	});
}

export function deleteStudioPackRequest(
	transport: StudioApiTransport,
	id: string,
	signal?: AbortSignal,
): Promise<PackDeleteResponse> {
	return transport.request<PackDeleteResponse>(`/api/studio/packs/${encodeURIComponent(id)}`, {
		method: "DELETE",
		signal,
	});
}

export function uploadStudioPackMediaRequest(
	transport: StudioApiTransport,
	id: string,
	slot: PackMediaSlot,
	file: File,
	options?: { refText?: string; signal?: AbortSignal },
): Promise<CharacterPackView> {
	const form = new FormData();
	form.append("file", file, file.name);
	const trimmedRefText = options?.refText?.trim() ?? "";
	if (trimmedRefText.length > 0) {
		form.append("refText", trimmedRefText);
	}
	return transport.request<CharacterPackView>(
		`/api/studio/packs/${encodeURIComponent(id)}/media/${encodeURIComponent(slot)}`,
		{ method: "POST", body: form, signal: options?.signal },
	);
}

export function deleteStudioPackMediaRequest(
	transport: StudioApiTransport,
	id: string,
	slot: PackMediaSlot,
	options?: { signal?: AbortSignal },
): Promise<CharacterPackView> {
	return transport.request<CharacterPackView>(
		`/api/studio/packs/${encodeURIComponent(id)}/media/${encodeURIComponent(slot)}`,
		{ method: "DELETE", signal: options?.signal },
	);
}

export async function exportStudioPackZipRequest(
	transport: StudioApiTransport,
	id: string,
	signal?: AbortSignal,
): Promise<Blob> {
	const res = await fetch(
		`${transport.baseUrl}/api/studio/packs/${encodeURIComponent(id)}/export`,
		{
			method: "GET",
			signal,
		},
	);
	if (!res.ok) {
		throw await transport.parseBinaryError(res);
	}
	const blob = await res.blob();
	if (blob.size === 0) {
		throw new ApiClientError(res.status, "EMPTY_EXPORT", "导出的角色包压缩文件为空");
	}
	return blob;
}

export function importStudioPackZipRequest(
	transport: StudioApiTransport,
	file: File,
	options?: { id?: string; signal?: AbortSignal },
): Promise<CharacterPackView> {
	const form = new FormData();
	form.append("file", file, file.name);
	if (options?.id && options.id.trim().length > 0) {
		form.append("id", options.id.trim());
	}
	return transport.request<CharacterPackView>("/api/studio/packs/import", {
		method: "POST",
		body: form,
		signal: options?.signal,
	});
}

export function getStudioVoicePackRequest(
	transport: StudioApiTransport,
	packId: string,
	signal?: AbortSignal,
): Promise<VoicePackView> {
	return transport.request<VoicePackView>(
		`/api/studio/packs/${encodeURIComponent(packId)}/voice-pack`,
		{ signal },
	);
}

export function updateStudioVoicePackRequest(
	transport: StudioApiTransport,
	packId: string,
	payload: UpdateVoicePackRequest,
	signal?: AbortSignal,
): Promise<VoicePackView> {
	return transport.request<VoicePackView>(
		`/api/studio/packs/${encodeURIComponent(packId)}/voice-pack`,
		{ method: "PUT", body: JSON.stringify(payload), signal },
	);
}

export function synthesizeStudioVoicePackRequest(
	transport: StudioApiTransport,
	packId: string,
	payload: SynthesizeVoicePackRequest,
	signal?: AbortSignal,
): Promise<SynthesizeVoicePackResponse> {
	return transport.request<SynthesizeVoicePackResponse>(
		`/api/studio/packs/${encodeURIComponent(packId)}/voice-pack/synthesize`,
		{ method: "POST", body: JSON.stringify(payload), signal },
	);
}

export function uploadStudioVoicePackLineAudioRequest(
	transport: StudioApiTransport,
	packId: string,
	lineId: string,
	file: File,
	signal?: AbortSignal,
): Promise<VoicePackView> {
	const form = new FormData();
	form.append("file", file, file.name);
	return transport.request<VoicePackView>(
		`/api/studio/packs/${encodeURIComponent(packId)}/voice-pack/lines/${encodeURIComponent(lineId)}/audio`,
		{ method: "POST", body: form, signal },
	);
}

export function deleteStudioVoicePackLineAudioRequest(
	transport: StudioApiTransport,
	packId: string,
	lineId: string,
	signal?: AbortSignal,
): Promise<VoicePackView> {
	return transport.request<VoicePackView>(
		`/api/studio/packs/${encodeURIComponent(packId)}/voice-pack/lines/${encodeURIComponent(lineId)}/audio`,
		{ method: "DELETE", signal },
	);
}

export function listStudioLive2DRequest(
	transport: StudioApiTransport,
	signal?: AbortSignal,
): Promise<Live2DListResponse> {
	return transport.request<Live2DListResponse>("/api/studio/live2d", { signal });
}

export function importStudioLive2DZipRequest(
	transport: StudioApiTransport,
	file: File,
	options?: { id?: string; name?: string; description?: string; signal?: AbortSignal },
): Promise<Live2DModelView> {
	const form = new FormData();
	form.append("file", file, file.name);
	if (options?.id && options.id.trim().length > 0) {
		form.append("id", options.id.trim());
	}
	if (options?.name && options.name.trim().length > 0) {
		form.append("name", options.name.trim());
	}
	if (options?.description && options.description.trim().length > 0) {
		form.append("description", options.description.trim());
	}
	return transport.request<Live2DModelView>("/api/studio/live2d/import", {
		method: "POST",
		body: form,
		signal: options?.signal,
	});
}

export function setActiveStudioLive2DRequest(
	transport: StudioApiTransport,
	modelId: string,
	signal?: AbortSignal,
): Promise<Live2DModelView> {
	return transport.request<Live2DModelView>("/api/studio/live2d/active", {
		method: "PUT",
		body: JSON.stringify({ modelId }),
		signal,
	});
}

export function updateStudioLive2DRequest(
	transport: StudioApiTransport,
	id: string,
	payload: UpdateLive2DModelRequest,
	signal?: AbortSignal,
): Promise<Live2DModelView> {
	return transport.request<Live2DModelView>(`/api/studio/live2d/${encodeURIComponent(id)}`, {
		method: "PUT",
		body: JSON.stringify(payload),
		signal,
	});
}

export function updateStudioLive2DLabelsRequest(
	transport: StudioApiTransport,
	id: string,
	payload: UpdateLive2DLabelsRequest,
	signal?: AbortSignal,
): Promise<Live2DModelView> {
	return transport.request<Live2DModelView>(`/api/studio/live2d/${encodeURIComponent(id)}/labels`, {
		method: "PUT",
		body: JSON.stringify(payload),
		signal,
	});
}

export function previewStudioLive2DDisplayRequest(
	transport: StudioApiTransport,
	id: string,
	display: Live2DDisplayConfig,
	signal?: AbortSignal,
): Promise<Live2DPreviewSyncResponse> {
	return transport.request<Live2DPreviewSyncResponse>(
		`/api/studio/live2d/${encodeURIComponent(id)}/preview`,
		{ method: "POST", body: JSON.stringify({ display }), signal },
	);
}

export function deleteStudioLive2DRequest(
	transport: StudioApiTransport,
	id: string,
	signal?: AbortSignal,
): Promise<Live2DDeleteResponse> {
	return transport.request<Live2DDeleteResponse>(`/api/studio/live2d/${encodeURIComponent(id)}`, {
		method: "DELETE",
		signal,
	});
}

export function getStudioMetricsRequest(
	transport: StudioApiTransport,
	signal?: AbortSignal,
): Promise<SystemMetricsSnapshot> {
	return transport.request<SystemMetricsSnapshot>("/api/studio/metrics", { signal });
}

function buildDiagnosticLogsSearch(params?: StudioDiagnosticLogQuery): string {
	const search = new URLSearchParams();
	if (params?.source && params.source !== "all") {
		search.set("source", params.source);
	}
	if (params?.level && params.level !== "all") {
		search.set("level", params.level);
	}
	if (params?.q && params.q.trim().length > 0) {
		search.set("q", params.q.trim());
	}
	if (params?.limit != null && Number.isFinite(params.limit) && params.limit > 0) {
		search.set("limit", String(Math.round(params.limit)));
	}
	const qs = search.toString();
	return qs ? `?${qs}` : "";
}

export function getStudioLogsRequest(
	transport: StudioApiTransport,
	params?: StudioDiagnosticLogQuery,
	signal?: AbortSignal,
): Promise<DiagnosticLogsResponse> {
	return transport.request<DiagnosticLogsResponse>(
		`/api/studio/logs${buildDiagnosticLogsSearch(params)}`,
		{ signal },
	);
}

export async function exportStudioLogsTextRequest(
	transport: StudioApiTransport,
	params?: Omit<StudioDiagnosticLogQuery, "limit">,
	signal?: AbortSignal,
): Promise<{ blob: Blob; filename: string }> {
	const res = await fetch(
		`${transport.baseUrl}/api/studio/logs/export${buildDiagnosticLogsSearch(params)}`,
		{ method: "GET", signal },
	);
	if (!res.ok) {
		throw await transport.parseBinaryError(res);
	}
	const blob = await res.blob();
	const cd = res.headers.get("Content-Disposition") ?? "";
	const match = cd.match(/filename="?([^";\r\n]+)"?/i);
	const filename = match?.[1]?.trim() || "companion-diagnostics.txt";
	return { blob, filename };
}
