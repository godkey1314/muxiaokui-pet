import { ApiClientError } from "./apiTransport.ts";
import type {
	ImportMinigameResponse,
	MinigameBindingsConfig,
	MinigameDeleteResponse,
	MinigameListResponse,
	MinigameRecordView,
	MinigameView,
	UpdateMinigameBindingsRequest,
	UpdateMinigameRequest,
} from "./minigame.ts";
import type { StudioApiTransport } from "./studioPacksLive2dApi.ts";

export function listStudioMinigamesRequest(
	transport: StudioApiTransport,
	signal?: AbortSignal,
): Promise<MinigameListResponse> {
	return transport.request<MinigameListResponse>(
		transport.withPetModelQuery("/api/studio/minigames"),
		{ signal },
	);
}

export function importStudioMinigameZipRequest(
	transport: StudioApiTransport,
	file: File,
	options?: { id?: string; overwrite?: boolean; signal?: AbortSignal },
): Promise<ImportMinigameResponse> {
	const form = new FormData();
	form.append("file", file, file.name);
	if (options?.id && options.id.trim().length > 0) {
		form.append("id", options.id.trim());
	}
	if (options?.overwrite) {
		form.append("overwrite", "true");
	}
	return transport.request<ImportMinigameResponse>(
		transport.withPetModelQuery("/api/studio/minigames/import"),
		{ method: "POST", body: form, signal: options?.signal },
	);
}

export async function downloadStudioMinigameTemplateZipRequest(
	transport: StudioApiTransport,
	signal?: AbortSignal,
): Promise<Blob> {
	const res = await fetch(`${transport.baseUrl}/api/studio/minigames/template.zip`, {
		method: "GET",
		signal,
	});
	if (!res.ok) {
		throw await transport.parseBinaryError(res);
	}
	const blob = await res.blob();
	if (blob.size === 0) {
		throw new ApiClientError(res.status, "EMPTY_EXPORT", "空白小游戏模板文件为空");
	}
	return blob;
}

export function updateStudioMinigameRequest(
	transport: StudioApiTransport,
	id: string,
	payload: UpdateMinigameRequest,
	signal?: AbortSignal,
): Promise<MinigameView> {
	return transport.request<MinigameView>(
		transport.withPetModelQuery(`/api/studio/minigames/${encodeURIComponent(id)}`),
		{ method: "PUT", body: JSON.stringify(payload), signal },
	);
}

export function deleteStudioMinigameRequest(
	transport: StudioApiTransport,
	id: string,
	signal?: AbortSignal,
): Promise<MinigameDeleteResponse> {
	return transport.request<MinigameDeleteResponse>(
		`/api/studio/minigames/${encodeURIComponent(id)}`,
		{ method: "DELETE", signal },
	);
}

export function uploadStudioMinigameCoverRequest(
	transport: StudioApiTransport,
	id: string,
	file: File,
	signal?: AbortSignal,
): Promise<MinigameView> {
	const form = new FormData();
	form.append("file", file, file.name);
	return transport.request<MinigameView>(
		transport.withPetModelQuery(`/api/studio/minigames/${encodeURIComponent(id)}/cover`),
		{ method: "POST", body: form, signal },
	);
}

export function deleteStudioMinigameCoverRequest(
	transport: StudioApiTransport,
	id: string,
	signal?: AbortSignal,
): Promise<MinigameView> {
	return transport.request<MinigameView>(
		transport.withPetModelQuery(`/api/studio/minigames/${encodeURIComponent(id)}/cover`),
		{ method: "DELETE", signal },
	);
}

export function getStudioMinigameBindingsRequest(
	transport: StudioApiTransport,
	id: string,
	signal?: AbortSignal,
): Promise<MinigameBindingsConfig> {
	return transport.request<MinigameBindingsConfig>(
		transport.withPetModelQuery(`/api/studio/minigames/${encodeURIComponent(id)}/bindings`),
		{ signal },
	);
}

export function saveStudioMinigameBindingsRequest(
	transport: StudioApiTransport,
	id: string,
	payload: UpdateMinigameBindingsRequest,
	signal?: AbortSignal,
): Promise<MinigameBindingsConfig> {
	return transport.request<MinigameBindingsConfig>(
		transport.withPetModelQuery(`/api/studio/minigames/${encodeURIComponent(id)}/bindings`),
		{ method: "PUT", body: JSON.stringify(payload), signal },
	);
}

export function uploadStudioMinigameOverrideAssetRequest(
	transport: StudioApiTransport,
	id: string,
	slotKey: string,
	file: File,
	signal?: AbortSignal,
): Promise<MinigameView> {
	const form = new FormData();
	form.append("file", file, file.name);
	return transport.request<MinigameView>(
		transport.withPetModelQuery(
			`/api/studio/minigames/${encodeURIComponent(id)}/overrides/assets/${encodeURIComponent(slotKey)}`,
		),
		{ method: "POST", body: form, signal },
	);
}

export function deleteStudioMinigameOverrideAssetRequest(
	transport: StudioApiTransport,
	id: string,
	slotKey: string,
	signal?: AbortSignal,
): Promise<MinigameView> {
	return transport.request<MinigameView>(
		transport.withPetModelQuery(
			`/api/studio/minigames/${encodeURIComponent(id)}/overrides/assets/${encodeURIComponent(slotKey)}`,
		),
		{ method: "DELETE", signal },
	);
}

export function updateStudioMinigameOverrideTextsRequest(
	transport: StudioApiTransport,
	id: string,
	texts: Record<string, string>,
	signal?: AbortSignal,
): Promise<MinigameView> {
	return transport.request<MinigameView>(
		transport.withPetModelQuery(`/api/studio/minigames/${encodeURIComponent(id)}/overrides/texts`),
		{ method: "PUT", body: JSON.stringify({ texts }), signal },
	);
}

export function resetStudioMinigameOverrideTextsRequest(
	transport: StudioApiTransport,
	id: string,
	signal?: AbortSignal,
): Promise<MinigameView> {
	return transport.request<MinigameView>(
		transport.withPetModelQuery(`/api/studio/minigames/${encodeURIComponent(id)}/overrides/texts`),
		{ method: "DELETE", signal },
	);
}

export function resetStudioMinigameScoreRequest(
	transport: StudioApiTransport,
	id: string,
	signal?: AbortSignal,
): Promise<MinigameRecordView> {
	return transport.request<MinigameRecordView>(
		`/api/studio/minigames/${encodeURIComponent(id)}/score`,
		{ method: "DELETE", signal },
	);
}
