import type { CompanionApiClient } from "./companionApi.ts";
import type { ClientDiagnosticEvent } from "./protocol.ts";

const DEFAULT_MAX_QUEUE = 64;
const DEFAULT_BATCH_SIZE = 16;
const DEFAULT_FLUSH_DELAY_MS = 400;
const ERROR_DEDUPE_WINDOW_MS = 2000;
const ERROR_RATE_WINDOW_MS = 5000;
const ERROR_MAX_IMMEDIATE = 5;
const ERROR_DEDUPE_MAX_KEYS = 64;

export interface ClientDiagnosticsReporterOptions {
	api: Pick<CompanionApiClient, "reportDiagnosticEvents">;
	defaultCategory?: string;
	maxQueueSize?: number;
	batchSize?: number;
	flushDelayMs?: number;
}

export interface ClientDiagnosticsReporter {
	enqueue(event: ClientDiagnosticEvent): void;
	flush(drainAll?: boolean): void;
	dispose(): void;
	getQueuedCount(): number;
}

function normalizeErrorDetail(reason: unknown): string {
	if (reason instanceof Error) {
		return reason.message ? `${reason.name}: ${reason.message}` : reason.name;
	}
	if (typeof reason === "string") {
		return reason;
	}
	try {
		return JSON.stringify(reason);
	} catch {
		return String(reason);
	}
}

export function createClientDiagnosticsReporter(
	options: ClientDiagnosticsReporterOptions,
): ClientDiagnosticsReporter {
	const defaultCategory = options.defaultCategory?.trim() || "player";
	const maxQueueSize = Math.max(1, options.maxQueueSize ?? DEFAULT_MAX_QUEUE);
	const batchSize = Math.max(1, Math.min(options.batchSize ?? DEFAULT_BATCH_SIZE, 16));
	const flushDelayMs = Math.max(0, options.flushDelayMs ?? DEFAULT_FLUSH_DELAY_MS);

	const queue: ClientDiagnosticEvent[] = [];
	const recentErrors = new Map<string, number>();
	let immediateErrorWindowStart = 0;
	let immediateErrorCount = 0;
	let flushTimer: ReturnType<typeof globalThis.setTimeout> | null = null;
	let disposed = false;

	const clearTimer = () => {
		if (flushTimer !== null) {
			globalThis.clearTimeout(flushTimer);
			flushTimer = null;
		}
	};

	const sendBatch = (batch: ClientDiagnosticEvent[]) => {
		try {
			void Promise.resolve(options.api.reportDiagnosticEvents(batch)).catch(() => {});
		} catch {
			// Swallow sync transport failures to prevent recursive error-reporting storms.
		}
	};

	const scheduleFlush = () => {
		if (flushTimer === null && queue.length > 0 && !disposed) {
			flushTimer = globalThis.setTimeout(() => {
				flushTimer = null;
				flush();
			}, flushDelayMs);
		}
	};

	const flush = (drainAll = false) => {
		clearTimer();
		if (queue.length === 0) {
			return;
		}
		if (drainAll) {
			const maxBatches = Math.max(1, Math.ceil(maxQueueSize / batchSize));
			for (let i = 0; i < maxBatches && queue.length > 0; i++) {
				sendBatch(queue.splice(0, batchSize));
			}
			return;
		}
		sendBatch(queue.splice(0, batchSize));
		scheduleFlush();
	};

	const shouldSuppressDuplicateError = (ev: ClientDiagnosticEvent, nowMs: number): boolean => {
		const sig = `${ev.category}\0${ev.event}\0${(ev.detail ?? "").slice(0, 120)}`;
		const lastAt = recentErrors.get(sig);
		if (lastAt !== undefined && nowMs - lastAt < ERROR_DEDUPE_WINDOW_MS) {
			return true;
		}
		for (const [k, ts] of recentErrors) {
			if (nowMs - ts >= ERROR_DEDUPE_WINDOW_MS) {
				recentErrors.delete(k);
			}
		}
		if (recentErrors.size >= ERROR_DEDUPE_MAX_KEYS) {
			const oldest = recentErrors.keys().next().value;
			if (oldest !== undefined) {
				recentErrors.delete(oldest);
			}
		}
		recentErrors.set(sig, nowMs);
		return false;
	};

	const allowImmediateErrorFlush = (nowMs: number): boolean => {
		if (nowMs - immediateErrorWindowStart >= ERROR_RATE_WINDOW_MS) {
			immediateErrorWindowStart = nowMs;
			immediateErrorCount = 0;
		}
		if (immediateErrorCount >= ERROR_MAX_IMMEDIATE) {
			return false;
		}
		immediateErrorCount += 1;
		return true;
	};

	const enqueue = (event: ClientDiagnosticEvent) => {
		if (disposed) {
			return;
		}
		const nowMs = Date.now();
		const normalized: ClientDiagnosticEvent = {
			...event,
			category: event.category?.trim() || defaultCategory,
			timestampMs: event.timestampMs ?? nowMs,
		};
		if (normalized.level === "error" && shouldSuppressDuplicateError(normalized, nowMs)) {
			return;
		}
		if (queue.length >= maxQueueSize) {
			queue.shift();
		}
		queue.push(normalized);
		if (
			queue.length >= batchSize ||
			(normalized.level === "error" && allowImmediateErrorFlush(nowMs))
		) {
			flush();
			return;
		}
		scheduleFlush();
	};

	const dispose = () => {
		disposed = true;
		clearTimer();
		queue.length = 0;
		recentErrors.clear();
	};

	return {
		enqueue,
		flush,
		dispose,
		getQueuedCount: () => queue.length,
	};
}

export function installGlobalDiagnosticsHandlers(
	reporter: Pick<ClientDiagnosticsReporter, "enqueue" | "flush">,
	category: string,
): () => void {
	if (typeof window === "undefined") {
		return () => {};
	}
	const onError = (ev: ErrorEvent) => {
		const detail = ev.message || normalizeErrorDetail(ev.error);
		const meta: Record<string, string | number | boolean | null> = {};
		const filename = ev.filename ? ev.filename.split(/[\\/]/).pop() : "";
		if (filename) {
			meta.filename = filename;
		}
		if (ev.lineno > 0) {
			meta.lineno = ev.lineno;
		}
		if (ev.colno > 0) {
			meta.colno = ev.colno;
		}
		reporter.enqueue({
			level: "error",
			category,
			event: "window_error",
			detail: detail.slice(0, 500),
			meta: Object.keys(meta).length > 0 ? meta : undefined,
		});
	};
	const onUnhandledRejection = (ev: PromiseRejectionEvent) => {
		reporter.enqueue({
			level: "error",
			category,
			event: "unhandled_rejection",
			detail: normalizeErrorDetail(ev.reason).slice(0, 500),
		});
	};
	const onPageHide = () => {
		reporter.flush(true);
	};
	window.addEventListener("error", onError);
	window.addEventListener("unhandledrejection", onUnhandledRejection);
	window.addEventListener("pagehide", onPageHide);
	return () => {
		window.removeEventListener("error", onError);
		window.removeEventListener("unhandledrejection", onUnhandledRejection);
		window.removeEventListener("pagehide", onPageHide);
	};
}
