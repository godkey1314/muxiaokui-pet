import type { MinigameDiagnosticIssue } from "./minigame";
import type { ErrorResponse } from "./protocol";

export class ApiClientError extends Error {
	readonly status: number;
	readonly code: string;
	readonly diagnostics?: MinigameDiagnosticIssue[];

	constructor(
		status: number,
		code: string,
		message: string,
		diagnostics?: MinigameDiagnosticIssue[],
	) {
		super(message);
		this.name = "ApiClientError";
		this.status = status;
		this.code = code;
		this.diagnostics = diagnostics;
	}
}

export async function requestJson<T>(
	baseUrl: string,
	path: string,
	init?: RequestInit,
): Promise<T> {
	const headers = new Headers(init?.headers);
	const isFormData = typeof FormData !== "undefined" && init?.body instanceof FormData;
	if (init?.body !== undefined && !isFormData && !headers.has("Content-Type")) {
		headers.set("Content-Type", "application/json");
	}
	const res = await fetch(`${baseUrl}${path}`, {
		...init,
		headers,
	});

	const text = await res.text();
	let parsed: unknown = null;
	let parseFailed = false;
	if (text.trim().length > 0) {
		try {
			parsed = JSON.parse(text);
		} catch {
			parseFailed = true;
		}
	}

	if (!res.ok) {
		const errBody = parsed as
			| (Partial<ErrorResponse> & { diagnostics?: MinigameDiagnosticIssue[] })
			| null;
		const code = errBody?.error?.code ?? `HTTP_${res.status}`;
		const msg = errBody?.error?.message ?? (text || `请求失败（HTTP ${res.status}）`);
		const diagnostics = Array.isArray(errBody?.diagnostics) ? errBody.diagnostics : undefined;
		throw new ApiClientError(res.status, code, msg, diagnostics);
	}

	if (parseFailed) {
		throw new ApiClientError(res.status, "INVALID_JSON_RESPONSE", "服务端返回了非 JSON 响应");
	}
	if (res.status === 204) {
		return undefined as T;
	}
	if (text.trim().length === 0) {
		throw new ApiClientError(res.status, "EMPTY_JSON_RESPONSE", "服务端返回了空响应体");
	}

	return parsed as T;
}
