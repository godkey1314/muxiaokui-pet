import { StudioApiClient, type SystemMetricsSnapshot } from "@muxiaokui/shared";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
	MAX_HISTORY_SAMPLES,
	type MetricSample,
	POLL_INTERVAL_MS,
	clampPct,
} from "./runtimeMetricsHelpers";

export function useRuntimeMetricsPolling(visible: boolean) {
	const api = useMemo(() => new StudioApiClient(), []);

	const [snapshot, setSnapshot] = useState<SystemMetricsSnapshot | null>(null);
	const [history, setHistory] = useState<MetricSample[]>([]);
	const [errorMsg, setErrorMsg] = useState<string | null>(null);
	const [sampling, setSampling] = useState(false);
	const [manualRefreshNonce, setManualRefreshNonce] = useState(0);

	const pollAbortRef = useRef<AbortController | null>(null);
	const sampleSeqRef = useRef(0);
	const lastHandledManualNonceRef = useRef(0);

	const fetchSample = useCallback(
		async (manual = false) => {
			if (manual) {
				setSampling(true);
			}
			pollAbortRef.current?.abort();
			const ctrl = new AbortController();
			pollAbortRef.current = ctrl;
			const seq = ++sampleSeqRef.current;

			try {
				const data = await api.getStudioMetrics(ctrl.signal);
				if (ctrl.signal.aborted || seq !== sampleSeqRef.current) {
					return;
				}
				setSnapshot(data);
				setErrorMsg(null);
				setHistory((prev) => {
					const nextSample: MetricSample = {
						timestampMs: data.timestampMs,
						memoryPercent: clampPct(data.ramPercent),
						gpuPercent:
							data.vramAvailable && data.vramTotalGb > 0 ? clampPct(data.vramPercent) : null,
						cpuPercent: clampPct(data.cpuPercent),
						appMemoryMb: Math.max(0, data.appTotalMb),
					};
					const merged = [...prev, nextSample];
					return merged.length > MAX_HISTORY_SAMPLES
						? merged.slice(merged.length - MAX_HISTORY_SAMPLES)
						: merged;
				});
			} catch (err) {
				if (err instanceof DOMException && err.name === "AbortError") {
					return;
				}
				if (seq === sampleSeqRef.current) {
					setErrorMsg(err instanceof Error ? err.message : "暂时无法获取实时资源数据");
				}
			} finally {
				if (seq === sampleSeqRef.current) {
					setSampling(false);
				}
			}
		},
		[api],
	);

	const handleManualRefresh = useCallback(() => {
		setSampling(true);
		setManualRefreshNonce((n) => n + 1);
	}, []);

	useEffect(() => {
		if (!visible) {
			lastHandledManualNonceRef.current = manualRefreshNonce;
			pollAbortRef.current?.abort();
			setSampling(false);
			return;
		}
		const isManualTrigger = manualRefreshNonce > lastHandledManualNonceRef.current;
		lastHandledManualNonceRef.current = manualRefreshNonce;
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
			if (cancelled || document.hidden || expectedTickSeq !== activeTickSeq) {
				return;
			}
			clearTimer();
			timerId = window.setTimeout(() => {
				timerId = null;
				if (!cancelled && !document.hidden && expectedTickSeq === activeTickSeq) {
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
			await fetchSample(manual);
			scheduleNext(tickSeq);
		};

		const handleVisibilityChange = () => {
			if (document.hidden) {
				activeTickSeq += 1;
				clearTimer();
				pollAbortRef.current?.abort();
				setSampling(false);
			} else if (!cancelled) {
				clearTimer();
				void runTick(false);
			}
		};

		document.addEventListener("visibilitychange", handleVisibilityChange);
		if (!document.hidden) {
			void runTick(isManualTrigger);
		}

		return () => {
			cancelled = true;
			activeTickSeq += 1;
			document.removeEventListener("visibilitychange", handleVisibilityChange);
			clearTimer();
			pollAbortRef.current?.abort();
		};
	}, [visible, fetchSample, manualRefreshNonce]);

	return {
		snapshot,
		history,
		errorMsg,
		sampling,
		handleManualRefresh,
	};
}
