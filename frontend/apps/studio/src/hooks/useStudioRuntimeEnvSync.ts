import {
	ApiClientError,
	type CompanionApiClient,
	type EnvReport,
	type HealthResponse,
	type PetSyncEvent,
	type RuntimeBootstrapStatus,
	type RuntimeItemView,
	type SensoryConfigView,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";

const EMPTY_BOOTSTRAP: RuntimeBootstrapStatus = {
	active: false,
	steps: [],
};

export function useStudioRuntimeEnvSync(api: CompanionApiClient) {
	const [health, setHealth] = useState<HealthResponse | null>(null);
	const [env, setEnv] = useState<EnvReport | null>(null);
	const [runtimeItems, setRuntimeItems] = useState<RuntimeItemView[]>([]);
	const [bootstrap, setBootstrap] = useState<RuntimeBootstrapStatus>(EMPTY_BOOTSTRAP);
	const [sensoryConfigs, setSensoryConfigs] = useState<SensoryConfigView[]>([]);
	const [loading, setLoading] = useState(true);
	const [useMirror, setUseMirror] = useState(true);
	const [bootstrapBusy, setBootstrapBusy] = useState(false);
	const [errorMsg, setErrorMsg] = useState<string | null>(null);

	const loadAllSeqRef = useRef(0);
	const loadAllForceInFlightRef = useRef(false);
	const envSeqRef = useRef(0);
	const runtimeSeqRef = useRef(0);
	const pollSeqRef = useRef(0);
	const loadAbortRef = useRef<AbortController | null>(null);
	const envRefreshAbortRef = useRef<AbortController | null>(null);
	const runtimeSyncAbortRef = useRef<AbortController | null>(null);
	const envSyncTimerRef = useRef<number | null>(null);
	const prevActiveKeyRef = useRef("");

	const refreshEnvSilent = useCallback(
		(forceRefresh = false, opts?: { surfaceError?: boolean }) => {
			if (!forceRefresh && loadAllForceInFlightRef.current) {
				return;
			}
			if (envSyncTimerRef.current !== null) {
				window.clearTimeout(envSyncTimerRef.current);
				envSyncTimerRef.current = null;
			}
			envRefreshAbortRef.current?.abort();
			const ctrl = new AbortController();
			envRefreshAbortRef.current = ctrl;
			const envSeq = ++envSeqRef.current;
			void api
				.getEnv({ refresh: forceRefresh, signal: ctrl.signal })
				.then((envData) => {
					if (!ctrl.signal.aborted && envSeq === envSeqRef.current) {
						setEnv(envData);
					}
				})
				.catch((err) => {
					if (err instanceof DOMException && err.name === "AbortError") {
						return;
					}
					if (opts?.surfaceError && !ctrl.signal.aborted && envSeq === envSeqRef.current) {
						setErrorMsg(err instanceof Error ? err.message : "刷新环境状态失败");
					}
				});
		},
		[api],
	);

	const scheduleEnvRefreshSilent = useCallback(
		(delayMs = 180) => {
			if (loadAllForceInFlightRef.current) {
				return;
			}
			if (envSyncTimerRef.current !== null) {
				window.clearTimeout(envSyncTimerRef.current);
			}
			envSyncTimerRef.current = window.setTimeout(() => {
				envSyncTimerRef.current = null;
				refreshEnvSilent(false);
			}, delayMs);
		},
		[refreshEnvSilent],
	);

	const refreshRuntimeAndEnvSilent = useCallback(
		(forceRefresh = false) => {
			runtimeSyncAbortRef.current?.abort();
			const ctrl = new AbortController();
			runtimeSyncAbortRef.current = ctrl;
			const rtSeq = ++runtimeSeqRef.current;
			++pollSeqRef.current;
			void api
				.getRuntimeItems(ctrl.signal)
				.then((rtData) => {
					if (!ctrl.signal.aborted && rtSeq === runtimeSeqRef.current) {
						setRuntimeItems(rtData.items);
						setBootstrap(rtData.bootstrap);
					}
				})
				.catch((err) => {
					if (err instanceof DOMException && err.name === "AbortError") {
						return;
					}
				});
			if (forceRefresh) {
				refreshEnvSilent(true);
			} else {
				scheduleEnvRefreshSilent(180);
			}
		},
		[api, refreshEnvSilent, scheduleEnvRefreshSilent],
	);

	const loadAll = useCallback(
		async (forceRefresh = false) => {
			if (envSyncTimerRef.current !== null) {
				window.clearTimeout(envSyncTimerRef.current);
				envSyncTimerRef.current = null;
			}
			loadAbortRef.current?.abort();
			envRefreshAbortRef.current?.abort();
			runtimeSyncAbortRef.current?.abort();
			const ctrl = new AbortController();
			loadAbortRef.current = ctrl;

			const loadSeq = ++loadAllSeqRef.current;
			const envSeq = ++envSeqRef.current;
			const rtSeq = ++runtimeSeqRef.current;
			++pollSeqRef.current;
			if (forceRefresh) {
				loadAllForceInFlightRef.current = true;
			}

			setLoading(true);
			setErrorMsg(null);
			try {
				await Promise.all([
					api.getHealth(ctrl.signal).then((healthData) => {
						if (!ctrl.signal.aborted && loadSeq === loadAllSeqRef.current) {
							setHealth(healthData);
						}
					}),
					api.getEnv({ refresh: forceRefresh, signal: ctrl.signal }).then((envData) => {
						if (!ctrl.signal.aborted && envSeq === envSeqRef.current) {
							setEnv(envData);
						}
					}),
					api.getRuntimeItems(ctrl.signal).then((rtData) => {
						if (!ctrl.signal.aborted && rtSeq === runtimeSeqRef.current) {
							setRuntimeItems(rtData.items);
							setBootstrap(rtData.bootstrap);
						}
					}),
					api.getSensoryConfigs(ctrl.signal).then((sensoryData) => {
						if (!ctrl.signal.aborted && loadSeq === loadAllSeqRef.current) {
							setSensoryConfigs(sensoryData.items);
						}
					}),
				]);
			} catch (err) {
				if (err instanceof DOMException && err.name === "AbortError") {
					return;
				}
				if (loadSeq === loadAllSeqRef.current) {
					setErrorMsg(err instanceof Error ? err.message : "加载后台监控数据失败");
				}
			} finally {
				if (loadSeq === loadAllSeqRef.current) {
					loadAllForceInFlightRef.current = false;
					setLoading(false);
				}
			}
		},
		[api],
	);

	useEffect(() => {
		void loadAll(false);
		return () => {
			loadAbortRef.current?.abort();
			envRefreshAbortRef.current?.abort();
			runtimeSyncAbortRef.current?.abort();
			if (envSyncTimerRef.current !== null) {
				window.clearTimeout(envSyncTimerRef.current);
				envSyncTimerRef.current = null;
			}
		};
	}, [loadAll]);

	useEffect(() => {
		if (typeof EventSource === "undefined") {
			return;
		}
		const es = new EventSource("/api/pet/events");
		let hadOpen = false;
		es.onopen = () => {
			if (hadOpen) {
				refreshRuntimeAndEnvSilent(false);
			}
			hadOpen = true;
		};
		es.onmessage = (event: MessageEvent<string>) => {
			if (!event.data) {
				return;
			}
			let parsed: PetSyncEvent;
			try {
				parsed = JSON.parse(event.data) as PetSyncEvent;
			} catch {
				return;
			}
			if (parsed.type === "runtime_changed") {
				refreshRuntimeAndEnvSilent(false);
			}
		};
		return () => {
			es.close();
		};
	}, [refreshRuntimeAndEnvSilent]);

	useEffect(() => {
		const onVis = () => {
			if (!document.hidden) {
				refreshRuntimeAndEnvSilent(false);
			}
		};
		document.addEventListener("visibilitychange", onVis);
		return () => {
			document.removeEventListener("visibilitychange", onVis);
		};
	}, [refreshRuntimeAndEnvSilent]);

	const activeRuntimeKey = useMemo(() => {
		const parts: string[] = [];
		if (bootstrap.active) {
			parts.push(`bootstrap:${bootstrap.currentStep ?? "running"}`);
		}
		for (const item of runtimeItems) {
			if (item.download.active) {
				parts.push(`item:${item.id}`);
			}
		}
		return parts.join(",");
	}, [bootstrap.active, bootstrap.currentStep, runtimeItems]);

	const hasActiveRuntimeJob = activeRuntimeKey.length > 0;

	useEffect(() => {
		if (!hasActiveRuntimeJob) {
			return;
		}
		let cancelled = false;
		let timerId: number | null = null;
		const ctrl = new AbortController();

		const tick = async () => {
			const seq = ++pollSeqRef.current;
			const rtSeq = ++runtimeSeqRef.current;
			try {
				const rtData = await api.getRuntimeItems(ctrl.signal);
				if (!cancelled && seq === pollSeqRef.current && rtSeq === runtimeSeqRef.current) {
					setRuntimeItems(rtData.items);
					setBootstrap(rtData.bootstrap);
				}
			} catch {
				// Ignore transient poll errors.
			} finally {
				if (!cancelled) {
					timerId = window.setTimeout(() => {
						void tick();
					}, 900);
				}
			}
		};

		timerId = window.setTimeout(() => {
			void tick();
		}, 900);

		return () => {
			cancelled = true;
			if (timerId !== null) {
				window.clearTimeout(timerId);
			}
			ctrl.abort();
		};
	}, [api, hasActiveRuntimeJob]);

	useEffect(() => {
		const prev = prevActiveKeyRef.current;
		prevActiveKeyRef.current = activeRuntimeKey;
		if (!prev || prev === activeRuntimeKey) {
			return;
		}
		scheduleEnvRefreshSilent(180);
	}, [scheduleEnvRefreshSilent, activeRuntimeKey]);

	async function handleStartBootstrap() {
		if (bootstrapBusy) return;
		setBootstrapBusy(true);
		setErrorMsg(null);
		try {
			let conflictErr: ApiClientError | null = null;
			try {
				await api.startRuntimeBootstrap(useMirror);
			} catch (startErr) {
				if (startErr instanceof ApiClientError && startErr.status === 409) {
					conflictErr = startErr;
				} else {
					throw startErr;
				}
			}
			runtimeSyncAbortRef.current?.abort();
			const ctrl = new AbortController();
			runtimeSyncAbortRef.current = ctrl;
			const rtSeq = ++runtimeSeqRef.current;
			++pollSeqRef.current;
			const rtData = await api.getRuntimeItems(ctrl.signal);
			if (!ctrl.signal.aborted && rtSeq === runtimeSeqRef.current) {
				setRuntimeItems(rtData.items);
				setBootstrap(rtData.bootstrap);
				if (!rtData.bootstrap.active) {
					scheduleEnvRefreshSilent(180);
					if (conflictErr && !rtData.items.some((i) => i.download.active)) {
						throw conflictErr;
					}
				}
			}
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") return;
			setErrorMsg(err instanceof Error ? err.message : "启动一键环境补齐失败");
		} finally {
			setBootstrapBusy(false);
		}
	}

	async function handleCancelBootstrap() {
		if (bootstrapBusy) return;
		setBootstrapBusy(true);
		setErrorMsg(null);
		try {
			await api.cancelRuntimeBootstrap();
			runtimeSyncAbortRef.current?.abort();
			const ctrl = new AbortController();
			runtimeSyncAbortRef.current = ctrl;
			const rtSeq = ++runtimeSeqRef.current;
			++pollSeqRef.current;
			const rtData = await api.getRuntimeItems(ctrl.signal);
			if (!ctrl.signal.aborted && rtSeq === runtimeSeqRef.current) {
				setRuntimeItems(rtData.items);
				setBootstrap(rtData.bootstrap);
				if (!rtData.bootstrap.active) {
					scheduleEnvRefreshSilent(180);
				}
			}
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") return;
			setErrorMsg(err instanceof Error ? err.message : "停止补齐失败");
		} finally {
			setBootstrapBusy(false);
		}
	}

	return {
		health,
		env,
		runtimeItems,
		bootstrap,
		sensoryConfigs,
		loading,
		useMirror,
		setUseMirror,
		bootstrapBusy,
		errorMsg,
		loadAll,
		refreshRuntimeAndEnvSilent,
		handleStartBootstrap,
		handleCancelBootstrap,
	};
}
