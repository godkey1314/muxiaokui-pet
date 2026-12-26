import type {
	BrainBenchmarkResult,
	CompanionApiClient,
	DSHProvidersResponse,
	DSHStatusResponse,
	ModelView,
} from "@muxiaokui/shared";
import {
	type Dispatch,
	type SetStateAction,
	useCallback,
	useEffect,
	useMemo,
	useRef,
	useState,
} from "react";
import { type BrainFeedback, LOCAL_PROVIDER_ID } from "./modelHubTypes";
import type { DshMutationToken } from "./useModelHubSnapshots";

export function useLocalModelDownloads(params: {
	api: CompanionApiClient;
	models: ModelView[];
	setModels: Dispatch<SetStateAction<ModelView[]>>;
	bumpModelsPollGeneration: () => {
		isCurrentPoll: () => boolean;
		isCurrentModels: () => boolean;
	};
	bumpModelsReadGeneration: () => {
		isCurrentModels: () => boolean;
	};
	useMirror: boolean;
	onRefreshEnv: () => void;
	getUnmountSignal: () => AbortSignal;
	beginDshMutation: () => DshMutationToken;
	syncDshStatus: (st: DSHStatusResponse) => void;
	applyProvidersSnapshot: (prov: DSHProvidersResponse, preferredId?: string) => void;
	setBenchmarks: Dispatch<SetStateAction<Record<string, BrainBenchmarkResult>>>;
	onLlmDownloadFeedback: (feedback: BrainFeedback | null) => void;
	onLocalLlmDeleted: (modelId: string) => void;
}) {
	const {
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
	} = params;

	const [sensoryError, setSensoryError] = useState<string | null>(null);
	const [busyIds, setBusyIds] = useState<ReadonlySet<string>>(() => new Set());
	const prevActiveDownloadsRef = useRef<Set<string>>(new Set());

	const onLlmDownloadFeedbackRef = useRef(onLlmDownloadFeedback);
	onLlmDownloadFeedbackRef.current = onLlmDownloadFeedback;
	const onLocalLlmDeletedRef = useRef(onLocalLlmDeleted);
	onLocalLlmDeletedRef.current = onLocalLlmDeleted;

	const setBusy = useCallback((id: string, busy: boolean) => {
		setBusyIds((prev) => {
			const next = new Set(prev);
			if (busy) {
				next.add(id);
			} else {
				next.delete(id);
			}
			return next;
		});
	}, []);

	const activeDownloadKey = useMemo(
		() =>
			models
				.filter((m) => m.download.active)
				.map((m) => m.id)
				.sort()
				.join(","),
		[models],
	);
	const hasActiveDownload = activeDownloadKey.length > 0;

	useEffect(() => {
		if (!hasActiveDownload) {
			return;
		}
		let cancelled = false;
		let timerId: number | null = null;
		const ctrl = new AbortController();

		const tick = async () => {
			const gen = bumpModelsPollGeneration();
			try {
				const res = await api.getModels(ctrl.signal);
				if (!cancelled && gen.isCurrentPoll() && gen.isCurrentModels()) {
					setModels(res.items ?? []);
				}
			} catch {
				// Ignore transient poll errors.
			} finally {
				if (!cancelled) {
					timerId = window.setTimeout(() => {
						void tick();
					}, 1000);
				}
			}
		};

		timerId = window.setTimeout(() => {
			void tick();
		}, 1000);

		return () => {
			cancelled = true;
			if (timerId !== null) {
				window.clearTimeout(timerId);
			}
			ctrl.abort();
		};
	}, [api, bumpModelsPollGeneration, hasActiveDownload, setModels]);

	useEffect(() => {
		const currentSet = new Set(activeDownloadKey ? activeDownloadKey.split(",") : []);
		const prevSet = prevActiveDownloadsRef.current;
		prevActiveDownloadsRef.current = currentSet;
		for (const id of prevSet) {
			if (!currentSet.has(id)) {
				onRefreshEnv();
				break;
			}
		}
	}, [activeDownloadKey, onRefreshEnv]);

	const handleLocalDownload = useCallback(
		async (id: string) => {
			if (busyIds.has(id)) {
				return;
			}
			const signal = getUnmountSignal();
			const isLlm = models.some((m) => m.id === id && m.slot === "llm");
			setBusy(id, true);
			if (isLlm) {
				onLlmDownloadFeedbackRef.current(null);
			} else {
				setSensoryError(null);
			}
			try {
				await api.startModelDownload(id, useMirror, signal);
				if (signal.aborted) {
					return;
				}
				const gen = bumpModelsReadGeneration();
				const res = await api.getModels(signal);
				if (!signal.aborted && gen.isCurrentModels()) {
					setModels(res.items ?? []);
					if (!(res.items ?? []).some((m) => m.download.active)) {
						onRefreshEnv();
					}
				}
			} catch (err) {
				if (err instanceof DOMException && err.name === "AbortError") {
					return;
				}
				const msg = err instanceof Error ? err.message : "启动下载失败";
				if (isLlm) {
					onLlmDownloadFeedbackRef.current({ ok: false, text: msg });
				} else {
					setSensoryError(msg);
				}
			} finally {
				if (!signal.aborted) {
					setBusy(id, false);
				}
			}
		},
		[
			api,
			bumpModelsReadGeneration,
			busyIds,
			getUnmountSignal,
			models,
			onRefreshEnv,
			setBusy,
			setModels,
			useMirror,
		],
	);

	const handleLocalCancel = useCallback(
		async (id: string) => {
			if (busyIds.has(id)) {
				return;
			}
			const signal = getUnmountSignal();
			const isLlm = models.some((m) => m.id === id && m.slot === "llm");
			setBusy(id, true);
			if (isLlm) {
				onLlmDownloadFeedbackRef.current(null);
			} else {
				setSensoryError(null);
			}
			try {
				await api.cancelModelDownload(id, signal);
				if (signal.aborted) {
					return;
				}
				const gen = bumpModelsReadGeneration();
				const res = await api.getModels(signal);
				if (!signal.aborted && gen.isCurrentModels()) {
					setModels(res.items ?? []);
				}
			} catch (err) {
				if (err instanceof DOMException && err.name === "AbortError") {
					return;
				}
				const msg = err instanceof Error ? err.message : "取消下载失败";
				if (isLlm) {
					onLlmDownloadFeedbackRef.current({ ok: false, text: msg });
				} else {
					setSensoryError(msg);
				}
			} finally {
				if (!signal.aborted) {
					setBusy(id, false);
				}
			}
		},
		[api, bumpModelsReadGeneration, busyIds, getUnmountSignal, models, setBusy, setModels],
	);

	const handleLocalDelete = useCallback(
		async (id: string) => {
			if (busyIds.has(id)) {
				return;
			}
			const signal = getUnmountSignal();
			const isLlm = models.some((m) => m.id === id && m.slot === "llm");
			setBusy(id, true);
			if (isLlm) {
				onLlmDownloadFeedbackRef.current(null);
			} else {
				setSensoryError(null);
			}
			try {
				await api.deleteModel(id, signal);
				if (signal.aborted) {
					return;
				}
				const gen = bumpModelsReadGeneration();
				const res = await api.getModels(signal);
				if (!signal.aborted && gen.isCurrentModels()) {
					setModels(res.items ?? []);
				}
				if (isLlm && !signal.aborted) {
					setBenchmarks((prev) => {
						const next = { ...prev };
						delete next[`${LOCAL_PROVIDER_ID}/${id}`];
						return next;
					});
					onLocalLlmDeletedRef.current(id);
					const dshMut = beginDshMutation();
					const [st, prov] = await Promise.all([
						api.getDSHStatus(signal).catch(() => null),
						api.getDSHProviders(signal).catch(() => null),
					]);
					if (dshMut.isCurrent(signal)) {
						if (st) {
							syncDshStatus(st);
						}
						if (prov) {
							applyProvidersSnapshot(prov);
						}
					}
				}
				if (!signal.aborted) {
					onRefreshEnv();
				}
			} catch (err) {
				if (err instanceof DOMException && err.name === "AbortError") {
					return;
				}
				const msg = err instanceof Error ? err.message : "删除模型失败";
				if (isLlm) {
					onLlmDownloadFeedbackRef.current({ ok: false, text: msg });
				} else {
					setSensoryError(msg);
				}
			} finally {
				if (!signal.aborted) {
					setBusy(id, false);
				}
			}
		},
		[
			api,
			applyProvidersSnapshot,
			beginDshMutation,
			bumpModelsReadGeneration,
			busyIds,
			getUnmountSignal,
			models,
			onRefreshEnv,
			setBenchmarks,
			setBusy,
			setModels,
			syncDshStatus,
		],
	);

	return {
		sensoryError,
		setSensoryError,
		busyIds,
		handleLocalDownload,
		handleLocalCancel,
		handleLocalDelete,
	};
}
