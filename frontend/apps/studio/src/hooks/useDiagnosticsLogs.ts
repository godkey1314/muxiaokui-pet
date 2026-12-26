import {
	type DiagnosticLogEntry,
	type DiagnosticLogEntrySource,
	type DiagnosticLogLevel,
	type DiagnosticLogLevelFilter,
	type DiagnosticLogSource,
	type DiagnosticLogSourceInfo,
	type DiagnosticLogsResponse,
	StudioApiClient,
} from "@muxiaokui/shared";
import { type FormEvent, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { formatFileSize } from "../utils/format";

const POLL_INTERVAL_MS = 3000;
const SEARCH_DEBOUNCE_MS = 250;
const DEFAULT_LOG_LIMIT = 200;

export const SOURCE_OPTIONS: ReadonlyArray<{ id: DiagnosticLogSource; label: string }> = [
	{ id: "all", label: "全部" },
	{ id: "server", label: "后端服务" },
	{ id: "voice", label: "语音引擎" },
	{ id: "player", label: "桌宠播放" },
	{ id: "desktop", label: "桌面壳" },
];

export const SOURCE_LABELS: Record<DiagnosticLogEntrySource, string> = {
	server: "后端服务",
	voice: "语音引擎",
	player: "桌宠播放",
	desktop: "桌面壳",
};

export const LEVEL_OPTIONS: ReadonlyArray<{ id: DiagnosticLogLevelFilter; label: string }> = [
	{ id: "all", label: "全部级别" },
	{ id: "warn", label: "警告与错误" },
	{ id: "error", label: "仅错误" },
];

export const LEVEL_BADGE_STYLE: Record<
	DiagnosticLogLevel,
	{ label: string; background: string; color: string; border: string; accent: string }
> = {
	error: {
		label: "ERROR",
		background: "var(--color-danger-light)",
		color: "var(--color-danger-text)",
		border: "var(--color-danger)",
		accent: "var(--color-danger)",
	},
	warn: {
		label: "WARN",
		background: "var(--color-warning-light)",
		color: "var(--color-warning-text)",
		border: "var(--color-amber-400)",
		accent: "var(--color-amber-400)",
	},
	info: {
		label: "INFO",
		background: "var(--color-info-light)",
		color: "var(--color-info-text)",
		border: "var(--color-info)",
		accent: "transparent",
	},
};

export interface DisplayLogRow {
	key: string;
	entry: DiagnosticLogEntry;
}

export function formatLogClockMs(timestampMs: number, fallbackTimestamp: string): string {
	if (Number.isFinite(timestampMs) && timestampMs > 0) {
		const d = new Date(timestampMs);
		const hh = String(d.getHours()).padStart(2, "0");
		const mm = String(d.getMinutes()).padStart(2, "0");
		const ss = String(d.getSeconds()).padStart(2, "0");
		const ms = String(d.getMilliseconds()).padStart(3, "0");
		return `${hh}:${mm}:${ss}.${ms}`;
	}
	return fallbackTimestamp.trim() || "--:--:--.---";
}

export function formatLogFullDateTime(timestampMs: number, fallbackTimestamp: string): string {
	if (Number.isFinite(timestampMs) && timestampMs > 0) {
		const d = new Date(timestampMs);
		const y = d.getFullYear();
		const m = String(d.getMonth() + 1).padStart(2, "0");
		const day = String(d.getDate()).padStart(2, "0");
		return `${y}-${m}-${day} ${formatLogClockMs(timestampMs, fallbackTimestamp)}`;
	}
	return fallbackTimestamp.trim() || "未知时间";
}

function sortEntriesNewestFirst(entries: readonly DiagnosticLogEntry[]): DisplayLogRow[] {
	const blocks: DiagnosticLogEntry[][] = [];
	for (const entry of entries) {
		const hasTimestamp = Number.isFinite(entry.timestampMs) && entry.timestampMs > 0;
		if (hasTimestamp) {
			blocks.push([entry]);
			continue;
		}
		const currentBlock = blocks[blocks.length - 1];
		if (currentBlock && currentBlock[0]?.source === entry.source) {
			currentBlock.push(entry);
		} else {
			blocks.push([entry]);
		}
	}

	blocks.reverse();

	const seenCounts = new Map<string, number>();
	const rows: DisplayLogRow[] = [];
	for (const block of blocks) {
		for (const entry of block) {
			const baseKey = `${entry.source}|${entry.timestampMs}|${entry.level}|${entry.module ?? ""}|${entry.message}`;
			const dupIndex = seenCounts.get(baseKey) ?? 0;
			seenCounts.set(baseKey, dupIndex + 1);
			rows.push({
				key: dupIndex === 0 ? baseKey : `${baseKey}#${dupIndex}`,
				entry,
			});
		}
	}
	return rows;
}

function formatEntryForClipboard(entry: DiagnosticLogEntry): string {
	const timeStr = formatLogFullDateTime(entry.timestampMs, entry.timestamp);
	const levelStr = entry.level.toUpperCase();
	const sourceStr = SOURCE_LABELS[entry.source] ?? entry.source;
	const modPart = entry.module ? ` [${entry.module}]` : "";
	const body = entry.message || entry.raw || "";
	return `[${timeStr}] [${levelStr}] [${sourceStr}]${modPart} ${body}`;
}

async function copyTextToClipboard(text: string): Promise<void> {
	if (navigator.clipboard && typeof navigator.clipboard.writeText === "function") {
		try {
			await navigator.clipboard.writeText(text);
			return;
		} catch {
			// Fallback to textarea copy below for restricted WebView contexts.
		}
	}
	const textarea = document.createElement("textarea");
	textarea.value = text;
	textarea.setAttribute("readonly", "true");
	textarea.style.position = "fixed";
	textarea.style.left = "-9999px";
	textarea.style.opacity = "0";
	document.body.appendChild(textarea);
	textarea.select();
	try {
		const copied = document.execCommand("copy");
		if (!copied) {
			throw new Error("浏览器拒绝写入剪贴板");
		}
	} finally {
		textarea.remove();
	}
}

export function useDiagnosticsLogs(visible: boolean) {
	const api = useMemo(() => new StudioApiClient(), []);

	const [source, setSource] = useState<DiagnosticLogSource>("all");
	const [level, setLevel] = useState<DiagnosticLogLevelFilter>("all");
	const [searchInput, setSearchInput] = useState("");
	const [debouncedQuery, setDebouncedQuery] = useState("");
	const [autoRefresh, setAutoRefresh] = useState(true);

	const [data, setData] = useState<DiagnosticLogsResponse | null>(null);
	const [errorMsg, setErrorMsg] = useState<string | null>(null);
	const [refreshing, setRefreshing] = useState(false);
	const [exporting, setExporting] = useState(false);
	const [feedback, setFeedback] = useState<{ ok: boolean; text: string } | null>(null);
	const [manualRefreshNonce, setManualRefreshNonce] = useState(0);

	const pollAbortRef = useRef<AbortController | null>(null);
	const exportAbortRef = useRef<AbortController | null>(null);
	const fetchSeqRef = useRef(0);
	const lastHandledManualNonceRef = useRef(0);
	const lastPollFetchRef = useRef<((manual?: boolean) => Promise<void>) | null>(null);
	const wasVisibleRef = useRef(false);
	const hasLoadedDataRef = useRef(false);
	const feedbackTimerRef = useRef<number | null>(null);
	const exportRevokeTimersRef = useRef<Array<{ timerId: number; url: string }>>([]);

	const showTransientFeedback = useCallback((ok: boolean, text: string) => {
		if (feedbackTimerRef.current !== null) {
			window.clearTimeout(feedbackTimerRef.current);
			feedbackTimerRef.current = null;
		}
		setFeedback({ ok, text });
		feedbackTimerRef.current = window.setTimeout(() => {
			feedbackTimerRef.current = null;
			setFeedback(null);
		}, 3000);
	}, []);

	// Debounce keyword input (250ms) before triggering log fetch.
	useEffect(() => {
		const trimmed = searchInput.trim();
		if (trimmed === debouncedQuery) {
			return;
		}
		const timerId = window.setTimeout(() => {
			setDebouncedQuery(trimmed);
		}, SEARCH_DEBOUNCE_MS);
		return () => {
			window.clearTimeout(timerId);
		};
	}, [searchInput, debouncedQuery]);

	// Cleanup non-poll resources on unmount.
	useEffect(() => {
		return () => {
			exportAbortRef.current?.abort();
			if (feedbackTimerRef.current !== null) {
				window.clearTimeout(feedbackTimerRef.current);
				feedbackTimerRef.current = null;
			}
			for (const entry of exportRevokeTimersRef.current) {
				window.clearTimeout(entry.timerId);
				URL.revokeObjectURL(entry.url);
			}
			exportRevokeTimersRef.current = [];
		};
	}, []);

	const fetchLogs = useCallback(
		async (manual = false) => {
			if (manual) {
				setRefreshing(true);
			}
			pollAbortRef.current?.abort();
			const ctrl = new AbortController();
			pollAbortRef.current = ctrl;
			const seq = ++fetchSeqRef.current;

			try {
				const res = await api.getStudioLogs(
					{
						source,
						level,
						q: debouncedQuery || undefined,
						limit: DEFAULT_LOG_LIMIT,
					},
					ctrl.signal,
				);
				if (ctrl.signal.aborted || seq !== fetchSeqRef.current) {
					return;
				}
				hasLoadedDataRef.current = true;
				setData(res);
				setErrorMsg(null);
			} catch (err) {
				if (err instanceof DOMException && err.name === "AbortError") {
					return;
				}
				if (seq === fetchSeqRef.current) {
					setErrorMsg(err instanceof Error ? err.message : "暂时无法读取排障日志");
				}
			} finally {
				if (seq === fetchSeqRef.current) {
					setRefreshing(false);
				}
			}
		},
		[api, source, level, debouncedQuery],
	);

	const handleManualRefresh = useCallback(() => {
		setRefreshing(true);
		setManualRefreshNonce((n) => n + 1);
	}, []);

	// Serial non-overlapping 3s polling strictly gated by tab visibility, autoRefresh & document.hidden.
	useEffect(() => {
		if (!visible) {
			wasVisibleRef.current = false;
			lastHandledManualNonceRef.current = manualRefreshNonce;
			pollAbortRef.current?.abort();
			setRefreshing(false);
			return;
		}
		const isManualTrigger = manualRefreshNonce > lastHandledManualNonceRef.current;
		const isFilterOrMountChange = !wasVisibleRef.current || lastPollFetchRef.current !== fetchLogs;
		wasVisibleRef.current = true;
		lastPollFetchRef.current = fetchLogs;
		lastHandledManualNonceRef.current = manualRefreshNonce;

		// Pausing auto-refresh should freeze the current log view without triggering an extra fetch.
		const pausedOnly = !autoRefresh && !isManualTrigger && !isFilterOrMountChange;

		let cancelled = false;
		let timerId: number | null = null;
		let activeTickSeq = 0;

		const clearTimer = () => {
			if (timerId !== null) {
				window.clearTimeout(timerId);
				timerId = null;
			}
		};

		const scheduleNext = (expectedTickSeq: number) => {
			if (cancelled || !autoRefresh || document.hidden || expectedTickSeq !== activeTickSeq) {
				return;
			}
			clearTimer();
			timerId = window.setTimeout(() => {
				timerId = null;
				if (!cancelled && autoRefresh && !document.hidden && expectedTickSeq === activeTickSeq) {
					void runTick(false);
				}
			}, POLL_INTERVAL_MS);
		};

		const runTick = async (manual: boolean) => {
			if (cancelled || document.hidden) {
				return;
			}
			clearTimer();
			const tickSeq = ++activeTickSeq;
			await fetchLogs(manual);
			scheduleNext(tickSeq);
		};

		const handleVisibilityChange = () => {
			if (document.hidden) {
				activeTickSeq += 1;
				clearTimer();
				pollAbortRef.current?.abort();
				setRefreshing(false);
			} else if (!cancelled && (autoRefresh || !hasLoadedDataRef.current)) {
				clearTimer();
				void runTick(false);
			}
		};

		document.addEventListener("visibilitychange", handleVisibilityChange);
		if (!document.hidden && !pausedOnly) {
			void runTick(isManualTrigger);
		}

		return () => {
			cancelled = true;
			activeTickSeq += 1;
			document.removeEventListener("visibilitychange", handleVisibilityChange);
			clearTimer();
			pollAbortRef.current?.abort();
		};
	}, [visible, autoRefresh, fetchLogs, manualRefreshNonce]);

	const sourceInfoMap = useMemo(() => {
		const map = new Map<DiagnosticLogEntrySource, DiagnosticLogSourceInfo>();
		for (const item of data?.sources ?? []) {
			map.set(item.id, item);
		}
		return map;
	}, [data?.sources]);

	const totalSourcesBytes = useMemo(
		() =>
			(data?.sources ?? []).reduce((sum, s) => sum + (s.exists ? Math.max(0, s.sizeBytes) : 0), 0),
		[data?.sources],
	);

	const displayRows = useMemo(() => sortEntriesNewestFirst(data?.entries ?? []), [data?.entries]);

	const handleSearchSubmit = useCallback(
		(e: FormEvent<HTMLFormElement>) => {
			e.preventDefault();
			const trimmed = searchInput.trim();
			if (trimmed !== debouncedQuery) {
				setDebouncedQuery(trimmed);
			} else {
				handleManualRefresh();
			}
		},
		[searchInput, debouncedQuery, handleManualRefresh],
	);

	const handleClearSearch = useCallback(() => {
		setSearchInput("");
		setDebouncedQuery("");
	}, []);

	const handleResetFilters = useCallback(() => {
		setSource("all");
		setLevel("all");
		setSearchInput("");
		setDebouncedQuery("");
	}, []);

	const handleCopyCurrentLogs = useCallback(async () => {
		if (displayRows.length === 0) {
			return;
		}
		const content = displayRows.map((row) => formatEntryForClipboard(row.entry)).join("\n");
		try {
			await copyTextToClipboard(content);
			showTransientFeedback(true, `已复制当前 ${displayRows.length} 条日志到剪贴板`);
		} catch (err) {
			showTransientFeedback(
				false,
				err instanceof Error ? `复制失败：${err.message}` : "复制日志到剪贴板失败",
			);
		}
	}, [displayRows, showTransientFeedback]);

	const handleExportBundle = useCallback(async () => {
		if (exporting) {
			return;
		}
		exportAbortRef.current?.abort();
		const ctrl = new AbortController();
		exportAbortRef.current = ctrl;
		setExporting(true);
		try {
			const { blob, filename } = await api.exportStudioLogsText(
				{ source, level, q: debouncedQuery || undefined },
				ctrl.signal,
			);
			if (ctrl.signal.aborted) {
				return;
			}
			const url = URL.createObjectURL(blob);
			try {
				const link = document.createElement("a");
				link.href = url;
				link.download = filename;
				document.body.appendChild(link);
				link.click();
				link.remove();
			} finally {
				const timerId = window.setTimeout(() => {
					URL.revokeObjectURL(url);
					exportRevokeTimersRef.current = exportRevokeTimersRef.current.filter(
						(item) => item.timerId !== timerId,
					);
				}, 1000);
				exportRevokeTimersRef.current.push({ timerId, url });
			}
			showTransientFeedback(true, `已导出脱敏排障包 ${filename}（${formatFileSize(blob.size)}）`);
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") {
				return;
			}
			showTransientFeedback(
				false,
				err instanceof Error ? `导出排障包失败：${err.message}` : "导出排障包失败",
			);
		} finally {
			if (exportAbortRef.current === ctrl) {
				exportAbortRef.current = null;
				setExporting(false);
			}
		}
	}, [api, exporting, source, level, debouncedQuery, showTransientFeedback]);

	const hasActiveFilters = source !== "all" || level !== "all" || debouncedQuery.length > 0;
	const isWarnOrErrorOnly = (level === "warn" || level === "error") && debouncedQuery.length === 0;

	return {
		source,
		setSource,
		level,
		setLevel,
		searchInput,
		setSearchInput,
		autoRefresh,
		setAutoRefresh,
		data,
		errorMsg,
		refreshing,
		exporting,
		feedback,
		setFeedback,
		sourceInfoMap,
		totalSourcesBytes,
		displayRows,
		hasActiveFilters,
		isWarnOrErrorOnly,
		handleManualRefresh,
		handleSearchSubmit,
		handleClearSearch,
		handleResetFilters,
		handleCopyCurrentLogs,
		handleExportBundle,
	};
}
