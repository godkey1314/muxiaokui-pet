import { requestJson } from "./apiTransport.ts";
import type {
	AppVersionResponse,
	UpdateApplyRequest,
	UpdateCancelResponse,
	UpdateCheckRequest,
	UpdateConfig,
	UpdateConfigPatch,
	UpdateStatus,
} from "./appUpdateProtocol.ts";

export class AppUpdateClient {
	private readonly baseUrl: string;

	constructor(baseUrl = "") {
		this.baseUrl = baseUrl.replace(/\/+$/, "");
	}

	getBaseUrl = (): string => this.baseUrl;

	private req<T>(path: string, init?: RequestInit): Promise<T> {
		return requestJson<T>(this.baseUrl, path, init);
	}

	private postJson<T>(path: string, key: string, value?: string, signal?: AbortSignal): Promise<T> {
		const v = value?.trim();
		return this.req<T>(path, {
			method: "POST",
			body: v ? JSON.stringify({ [key]: v }) : undefined,
			signal,
		});
	}

	getVersion = (signal?: AbortSignal) =>
		this.req<AppVersionResponse>("/api/app/version", { signal });

	getStatus = (signal?: AbortSignal) =>
		this.req<UpdateStatus>("/api/app/update/status", { signal });

	saveConfig = (config: UpdateConfigPatch, signal?: AbortSignal) =>
		this.req<UpdateConfig>("/api/app/update/config", {
			method: "PUT",
			body: JSON.stringify(config),
			signal,
		});

	check = (req?: UpdateCheckRequest, signal?: AbortSignal) =>
		this.postJson<UpdateStatus>("/api/app/update/check", "manifestUrl", req?.manifestUrl, signal);

	startDownload = (signal?: AbortSignal) =>
		this.req<UpdateStatus>("/api/app/update/download", { method: "POST", signal });

	cancelDownload = (signal?: AbortSignal) =>
		this.req<UpdateCancelResponse>("/api/app/update/cancel", { method: "POST", signal });

	stageLocalPatch = (file: File, signal?: AbortSignal) => {
		const body = new FormData();
		body.append("file", file, file.name);
		return this.req<UpdateStatus>("/api/app/update/stage-local", { method: "POST", body, signal });
	};

	apply = (req?: UpdateApplyRequest, signal?: AbortSignal) =>
		this.postJson<UpdateStatus>("/api/app/update/apply", "relaunchMode", req?.relaunchMode, signal);
}

/** Clipboard fallback for restricted WebView2 contexts where navigator.clipboard is unavailable. */
export function tryLegacyExecCopy(text: string): boolean {
	if (
		typeof document === "undefined" ||
		!document.body ||
		typeof document.execCommand !== "function"
	) {
		return false;
	}
	const textarea = document.createElement("textarea");
	textarea.value = text;
	textarea.setAttribute("readonly", "");
	textarea.style.position = "fixed";
	textarea.style.opacity = "0";
	textarea.style.pointerEvents = "none";
	document.body.appendChild(textarea);
	try {
		textarea.focus();
		textarea.select();
		return document.execCommand("copy");
	} catch {
		return false;
	} finally {
		document.body.removeChild(textarea);
	}
}
