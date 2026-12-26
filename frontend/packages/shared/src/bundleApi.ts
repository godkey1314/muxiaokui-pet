import { ApiClientError } from "./apiTransport.ts";
import type {
	BundleExportRequest,
	BundleImportResult,
	BundlePreviewResponse,
	BundleSelection,
} from "./protocol.ts";

/** Transport surface needed by bundle endpoints; satisfied by StudioApiClient. */
export interface BundleApiTransport {
	readonly baseUrl: string;
	request<T>(path: string, init?: RequestInit): Promise<T>;
	parseBinaryError(res: Response): Promise<ApiClientError>;
}

export interface StudioBundleImportZipOptions {
	name?: string;
	description?: string;
	overwrite?: boolean;
	activate?: boolean;
	mode?: "incremental" | "overwrite";
	selection?: BundleSelection;
	signal?: AbortSignal;
}

function parseDownloadFilename(header: string | null, fallback: string): string {
	const match = (header ?? "").match(/filename="?([^";\r\n]+)"?/i);
	return match?.[1]?.trim() || fallback;
}

export async function exportStudioBundleZipRequest(
	transport: BundleApiTransport,
	payload: BundleExportRequest,
	signal?: AbortSignal,
): Promise<{ blob: Blob; filename: string }> {
	const res = await fetch(`${transport.baseUrl}/api/studio/bundle/export`, {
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
		throw new ApiClientError(res.status, "EMPTY_EXPORT", "导出的资产压缩包为空");
	}
	const fallbackName = `${payload.archiveName || payload.live2dModelId || payload.voicePackId || payload.personaName || "companion-bundle"}.zip`;
	return {
		blob,
		filename: parseDownloadFilename(res.headers.get("Content-Disposition"), fallbackName),
	};
}

export function importStudioBundleZipRequest(
	transport: BundleApiTransport,
	file: File,
	options?: StudioBundleImportZipOptions,
): Promise<BundleImportResult> {
	const form = new FormData();
	form.append("file", file, file.name);
	if (options?.name?.trim()) {
		form.append("name", options.name.trim());
	}
	if (options?.description?.trim()) {
		form.append("description", options.description.trim());
	}
	if (options?.overwrite) {
		form.append("overwrite", "true");
	}
	if (options?.activate) {
		form.append("activate", "true");
	}
	if (options?.mode) {
		form.append("mode", options.mode);
	}
	if (options?.selection) {
		form.append("selection", JSON.stringify(options.selection));
	}
	return transport.request<BundleImportResult>("/api/studio/bundle/import", {
		method: "POST",
		body: form,
		signal: options?.signal,
	});
}

export function previewStudioBundleZipRequest(
	transport: BundleApiTransport,
	file: File,
	signal?: AbortSignal,
): Promise<BundlePreviewResponse> {
	const form = new FormData();
	form.append("file", file, file.name);
	return transport.request<BundlePreviewResponse>("/api/studio/bundle/preview", {
		method: "POST",
		body: form,
		signal,
	});
}

export async function exportStudioMinigameZipRequest(
	transport: BundleApiTransport,
	id: string,
	signal?: AbortSignal,
): Promise<{ blob: Blob; filename: string }> {
	const cleanId = id.trim();
	const res = await fetch(
		`${transport.baseUrl}/api/studio/minigames/${encodeURIComponent(cleanId)}/export`,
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
		throw new ApiClientError(res.status, "EMPTY_EXPORT", "导出的小游戏压缩包为空");
	}
	return {
		blob,
		filename: parseDownloadFilename(
			res.headers.get("Content-Disposition"),
			`${cleanId || "minigame"}.zip`,
		),
	};
}
