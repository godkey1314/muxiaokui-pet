import {
	type BrainBenchmarkResult,
	type CompanionApiClient,
	type DSHProviderView,
	type DSHProvidersResponse,
	type DSHStatusResponse,
	type ModelView,
	type SensoryConfigView,
	type SensoryMode,
	type SensorySlot,
	selectReadyLocalModel,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
	type BrainFeedback,
	type SensoryRuntimeSnapshot,
	sortCloudProviders,
} from "./modelHubTypes";
import { useLocalModelDownloads } from "./useLocalModelDownloads";

export interface DshMutationToken {
	isCurrent: (signal?: AbortSignal) => boolean;
}

export function useModelHubSnapshots(params: {
	api: CompanionApiClient;
	dshStatus: DSHStatusResponse | null;
	onDshStatusSync?: (status: DSHStatusResponse) => void;
	shouldLoadSnapshots: boolean;
	modelsRefreshKey: number;
	useMirror: boolean;
	onRefreshEnv: () => void;
	onSensoryStateChange?: (snapshot: SensoryRuntimeSnapshot) => void;
	onProvidersApplied: (prov: DSHProvidersResponse, preferredId?: string) => void;
	onLlmDownloadFeedback: (feedback: BrainFeedback | null) => void;
	onLocalLlmDeleted: (modelId: string) => void;
}) {
	const {
		api,
		dshStatus,
		onDshStatusSync,
		shouldLoadSnapshots,
		modelsRefreshKey,
		useMirror,
		onRefreshEnv,
		onSensoryStateChange,
		onProvidersApplied,
		onLlmDownloadFeedback,
		onLocalLlmDeleted,
	} = params;

	const [hasLoadedSensory, setHasLoadedSensory] = useState(false);
	const [dshProviders, setDshProviders] = useState<DSHProvidersResponse | null>(null);
	const [localDshStatus, setLocalDshStatus] = useState<DSHStatusResponse | null>(null);
	const [dshStartingSinceMs, setDshStartingSinceMs] = useState(0);
	const [models, setModels] = useState<ModelView[]>([]);
	const [sensoryConfigs, setSensoryConfigs] = useState<SensoryConfigView[]>([]);
	const [benchmarks, setBenchmarks] = useState<Record<string, BrainBenchmarkResult>>({});

	const loadAbortRef = useRef<AbortController | null>(null);
	const staticAbortRef = useRef<AbortController | null>(null);
	const dshProvidersAbortRef = useRef<AbortController | null>(null);
	const unmountAbortRef = useRef<AbortController | null>(null);

	const modelsSeqRef = useRef(0);
	const sensorySeqRef = useRef(0);
	const benchmarksSeqRef = useRef(0);
	const dshStatusSeqRef = useRef(0);
	const dshSeqRef = useRef(0);
	const pollSeqRef = useRef(0);

	const onProvidersAppliedRef = useRef(onProvidersApplied);
	onProvidersAppliedRef.current = onProvidersApplied;

	const getUnmountSignal = useCallback(() => {
		if (!unmountAbortRef.current || unmountAbortRef.current.signal.aborted) {
			unmountAbortRef.current = new AbortController();
		}
		return unmountAbortRef.current.signal;
	}, []);

	useEffect(() => {
		unmountAbortRef.current = new AbortController();
		return () => {
			loadAbortRef.current?.abort();
			staticAbortRef.current?.abort();
			dshProvidersAbortRef.current?.abort();
			unmountAbortRef.current?.abort();
		};
	}, []);

	const effectiveDshStatus = dshStatus ?? localDshStatus;
	const isDshStarting = effectiveDshStatus?.state === "starting";

	useEffect(() => {
		if (isDshStarting) {
			setDshStartingSinceMs((prev) => (prev > 0 ? prev : Date.now()));
		} else {
			setDshStartingSinceMs(0);
		}
	}, [isDshStarting]);

	const syncDshStatus = useCallback(
		(st: DSHStatusResponse) => {
			setLocalDshStatus(st);
			onDshStatusSync?.(st);
		},
		[onDshStatusSync],
	);

	const beginDshMutation = useCallback((): DshMutationToken => {
		const seq = ++dshSeqRef.current;
		return {
			isCurrent: (signal?: AbortSignal) => !signal?.aborted && seq === dshSeqRef.current,
		};
	}, []);

	const bumpModelsPollGeneration = useCallback(() => {
		const pSeq = ++pollSeqRef.current;
		const mSeq = ++modelsSeqRef.current;
		return {
			isCurrentPoll: () => pSeq === pollSeqRef.current,
			isCurrentModels: () => mSeq === modelsSeqRef.current,
		};
	}, []);

	const bumpModelsReadGeneration = useCallback(() => {
		const mSeq = ++modelsSeqRef.current;
		++pollSeqRef.current;
		return {
			isCurrentModels: () => mSeq === modelsSeqRef.current,
		};
	}, []);

	const sortedProviders: DSHProviderView[] = useMemo(
		() => sortCloudProviders(dshProviders),
		[dshProviders],
	);

	const applyProvidersSnapshot = useCallback((prov: DSHProvidersResponse, preferredId?: string) => {
		setDshProviders(prov);
		onProvidersAppliedRef.current(prov, preferredId);
	}, []);

	const fetchStaticSnapshots = useCallback(
		async (includeDshStatus = true) => {
			staticAbortRef.current?.abort();
			const ctrl = new AbortController();
			staticAbortRef.current = ctrl;
			const modelsSeq = ++modelsSeqRef.current;
			const sensorySeq = ++sensorySeqRef.current;
			const benchSeq = ++benchmarksSeqRef.current;

			let anySensoryOrModelsOk = false;
			const tasks: Array<Promise<void>> = [
				api
					.getModels(ctrl.signal)
					.then((res) => {
						if (!ctrl.signal.aborted && modelsSeq === modelsSeqRef.current) {
							anySensoryOrModelsOk = true;
							setModels(res.items ?? []);
						}
					})
					.catch(() => {}),
				api
					.getSensoryConfigs(ctrl.signal)
					.then((res) => {
						if (!ctrl.signal.aborted && sensorySeq === sensorySeqRef.current) {
							anySensoryOrModelsOk = true;
							setSensoryConfigs(res.items ?? []);
						}
					})
					.catch(() => {}),
				api
					.getBrainBenchmarks(ctrl.signal)
					.then((res) => {
						if (!ctrl.signal.aborted && benchSeq === benchmarksSeqRef.current) {
							const map: Record<string, BrainBenchmarkResult> = {};
							for (const item of res.items ?? []) {
								if (item.provider && item.model) {
									map[`${item.provider}/${item.model}`] = item;
								}
							}
							setBenchmarks(map);
						}
					})
					.catch(() => {}),
			];

			if (includeDshStatus) {
				const statusSeq = ++dshStatusSeqRef.current;
				tasks.push(
					api
						.getDSHStatus(ctrl.signal)
						.then((st) => {
							if (!ctrl.signal.aborted && statusSeq === dshStatusSeqRef.current) {
								syncDshStatus(st);
							}
						})
						.catch(() => {}),
				);
			}
			await Promise.all(tasks);
			if (!ctrl.signal.aborted && anySensoryOrModelsOk) {
				setHasLoadedSensory(true);
			}
		},
		[api, syncDshStatus],
	);

	const fetchDshProvidersSnapshot = useCallback(async () => {
		dshProvidersAbortRef.current?.abort();
		const ctrl = new AbortController();
		dshProvidersAbortRef.current = ctrl;
		const dshSeq = ++dshSeqRef.current;
		await api
			.getDSHProviders(ctrl.signal)
			.then((prov) => {
				if (!ctrl.signal.aborted && dshSeq === dshSeqRef.current) {
					applyProvidersSnapshot(prov);
				}
			})
			.catch(() => {});
	}, [api, applyProvidersSnapshot]);

	const fetchAllSnapshots = useCallback(async () => {
		loadAbortRef.current?.abort();
		const ctrl = new AbortController();
		loadAbortRef.current = ctrl;
		const statusSeq = ++dshStatusSeqRef.current;
		++pollSeqRef.current;

		await Promise.all([
			fetchStaticSnapshots(false),
			api
				.getDSHStatus(ctrl.signal)
				.then((st) => {
					if (!ctrl.signal.aborted && statusSeq === dshStatusSeqRef.current) {
						syncDshStatus(st);
					}
				})
				.catch(() => {}),
			fetchDshProvidersSnapshot(),
		]);
	}, [api, fetchDshProvidersSnapshot, fetchStaticSnapshots, syncDshStatus]);

	useEffect(() => {
		void modelsRefreshKey;
		if (!shouldLoadSnapshots) {
			return;
		}
		void fetchStaticSnapshots();
		return () => staticAbortRef.current?.abort();
	}, [fetchStaticSnapshots, modelsRefreshKey, shouldLoadSnapshots]);

	const liveDefaultKey = `${effectiveDshStatus?.defaultModel?.provider ?? ""}/${effectiveDshStatus?.defaultModel?.model ?? ""}`;
	const dshReadyKey = effectiveDshStatus?.state === "ready" ? liveDefaultKey : "";
	useEffect(() => {
		if (!shouldLoadSnapshots || !dshReadyKey) {
			setDshProviders((prev) => (prev?.ready ? { ...prev, ready: false } : prev));
			return;
		}
		void fetchDshProvidersSnapshot();
		return () => dshProvidersAbortRef.current?.abort();
	}, [fetchDshProvidersSnapshot, dshReadyKey, shouldLoadSnapshots]);

	const localLlmModels = useMemo(() => models.filter((m) => m.slot === "llm"), [models]);

	const modelsBySlot = useMemo(() => {
		const map = new Map<SensorySlot, ModelView[]>();
		for (const m of models) {
			if (m.slot === "llm") {
				continue;
			}
			const list = map.get(m.slot);
			if (list) {
				list.push(m);
			} else {
				map.set(m.slot, [m]);
			}
		}
		return map;
	}, [models]);

	const configBySlot = useMemo(() => {
		const map = new Map<SensorySlot, SensoryConfigView>();
		for (const c of sensoryConfigs) {
			map.set(c.slot, c);
		}
		return map;
	}, [sensoryConfigs]);

	useEffect(() => {
		if (!onSensoryStateChange || !hasLoadedSensory) {
			return;
		}
		const sttCfg = configBySlot.get("stt");
		const ttsCfg = configBySlot.get("tts");
		const sttMode: SensoryMode = sttCfg?.mode ?? "local";
		const ttsMode: SensoryMode = ttsCfg?.mode ?? "local";
		const sttModel = selectReadyLocalModel(models, "stt", sttCfg?.providerId);
		const ttsModel = selectReadyLocalModel(models, "tts", ttsCfg?.providerId);
		const sttReady =
			sttMode === "local"
				? sttModel?.status === "ready"
				: sttMode === "api" && Boolean(sttCfg?.endpoint);
		const ttsReady =
			ttsMode === "local"
				? ttsModel?.status === "ready"
				: ttsMode === "api" && Boolean(ttsCfg?.endpoint);
		onSensoryStateChange({
			sttMode,
			ttsMode,
			sttReady,
			ttsReady,
		});
	}, [configBySlot, models, onSensoryStateChange, hasLoadedSensory]);

	const upsertSensoryConfig = useCallback((updated: SensoryConfigView) => {
		++sensorySeqRef.current;
		setHasLoadedSensory(true);
		setSensoryConfigs((prev) =>
			prev.some((c) => c.slot === updated.slot)
				? prev.map((c) => (c.slot === updated.slot ? updated : c))
				: [...prev, updated],
		);
	}, []);

	const upsertBenchmark = useCallback((res: BrainBenchmarkResult) => {
		if (!res.provider || !res.model) {
			return;
		}
		const mapKey = `${res.provider}/${res.model}`;
		setBenchmarks((prev) => {
			const existing = prev[mapKey];
			if (!res.ok && existing?.ok) {
				return prev;
			}
			return { ...prev, [mapKey]: res };
		});
	}, []);

	const downloads = useLocalModelDownloads({
		api,
		models,
		setModels,
		bumpModelsPollGeneration,
		bumpModelsReadGeneration,
		useMirror,
		onRefreshEnv,
		getUnmountSignal,
		beginDshMutation,
		syncDshStatus,
		applyProvidersSnapshot,
		setBenchmarks,
		onLlmDownloadFeedback,
		onLocalLlmDeleted,
	});

	return {
		dshProviders,
		effectiveDshStatus,
		isDshStarting,
		dshStartingSinceMs,
		models,
		localLlmModels,
		modelsBySlot,
		configBySlot,
		benchmarks,
		sortedProviders,
		getUnmountSignal,
		beginDshMutation,
		syncDshStatus,
		applyProvidersSnapshot,
		fetchAllSnapshots,
		upsertSensoryConfig,
		upsertBenchmark,
		...downloads,
	};
}
