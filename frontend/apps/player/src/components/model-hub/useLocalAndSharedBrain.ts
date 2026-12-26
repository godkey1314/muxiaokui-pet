import type {
	BrainBenchmarkResult,
	CompanionApiClient,
	DSHProviderView,
	DSHProvidersResponse,
	DSHStatusResponse,
	ModelView,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
	type BrainFeedback,
	type BrainModeTab,
	type BrainOpState,
	type CapabilityKind,
	LOCAL_CTX_MAX,
	LOCAL_CTX_MIN,
	LOCAL_PROVIDER_ID,
	formatContextK,
	resolveDisplayedLocalBenchmark,
} from "./modelHubTypes";
import type { DshMutationToken } from "./useModelHubSnapshots";

export interface BrainWriteOpHandle {
	signal: AbortSignal;
	isAbortedOrStale: () => boolean;
	isCurrentSeq: () => boolean;
	finish: () => void;
}

export function useLocalAndSharedBrain(params: {
	api: CompanionApiClient;
	activePanel: CapabilityKind | null;
	dshProviders: DSHProvidersResponse | null;
	effectiveDshStatus: DSHStatusResponse | null;
	sortedProviders: readonly DSHProviderView[];
	localLlmModels: readonly ModelView[];
	benchmarks: Record<string, BrainBenchmarkResult>;
	onBrainReadinessChange?: (hasKey: boolean | null) => void;
	getUnmountSignal: () => AbortSignal;
	beginDshMutation: () => DshMutationToken;
	syncDshStatus: (st: DSHStatusResponse) => void;
	applyProvidersSnapshot: (prov: DSHProvidersResponse, preferredId?: string) => void;
	upsertBenchmark: (res: BrainBenchmarkResult) => void;
}) {
	const {
		api,
		activePanel,
		dshProviders,
		effectiveDshStatus,
		sortedProviders,
		localLlmModels,
		benchmarks,
		onBrainReadinessChange,
		getUnmountSignal,
		beginDshMutation,
		syncDshStatus,
		applyProvidersSnapshot,
		upsertBenchmark,
	} = params;

	const [brainTab, setBrainTab] = useState<BrainModeTab>("local");
	const brainTabTouchedRef = useRef(false);
	const [brainOp, setBrainOp] = useState<BrainOpState | null>(null);
	const [testingBrainKey, setTestingBrainKey] = useState<string | null>(null);
	const [latestBenchmark, setLatestBenchmark] = useState<BrainBenchmarkResult | null>(null);
	const [localCtxDrafts, setLocalCtxDrafts] = useState<Record<string, string>>({});
	const [restartingDsh, setRestartingDsh] = useState(false);
	const [cancellingLocal, setCancellingLocal] = useState(false);
	const [brainFeedback, setBrainFeedback] = useState<BrainFeedback | null>(null);

	const saveBrainAbortRef = useRef<AbortController | null>(null);
	const restartAbortRef = useRef<AbortController | null>(null);
	const testBrainAbortRef = useRef<AbortController | null>(null);
	const saveBrainSeqRef = useRef(0);
	const restartSeqRef = useRef(0);
	const testBrainSeqRef = useRef(0);

	useEffect(() => {
		return () => {
			saveBrainAbortRef.current?.abort();
			restartAbortRef.current?.abort();
			testBrainAbortRef.current?.abort();
		};
	}, []);

	useEffect(() => {
		if (activePanel !== "brain") {
			setBrainFeedback(null);
			setLatestBenchmark(null);
		}
	}, [activePanel]);

	const syncInitialBrainTabFromProviders = useCallback((prov: DSHProvidersResponse) => {
		if (!brainTabTouchedRef.current && prov.defaultModel?.provider) {
			setBrainTab(prov.defaultModel.provider === LOCAL_PROVIDER_ID ? "local" : "api");
		}
	}, []);

	const handleSelectBrainTab = useCallback((tab: BrainModeTab) => {
		brainTabTouchedRef.current = true;
		setBrainTab(tab);
		setBrainFeedback(null);
		setLatestBenchmark(null);
	}, []);

	const clearLatestBenchmark = useCallback(() => {
		setLatestBenchmark(null);
	}, []);

	const handleLocalLlmDeleted = useCallback((modelId: string) => {
		setLatestBenchmark((prev) => (prev?.mode === "local" && prev.model === modelId ? null : prev));
	}, []);

	const beginBrainWriteOp = useCallback(
		(kind: BrainOpState["kind"], modelId?: string): BrainWriteOpHandle => {
			saveBrainAbortRef.current?.abort();
			const ctrl = new AbortController();
			saveBrainAbortRef.current = ctrl;
			const seq = ++saveBrainSeqRef.current;
			setBrainOp({ kind, modelId });
			setBrainFeedback(null);
			return {
				signal: ctrl.signal,
				isAbortedOrStale: () => ctrl.signal.aborted || seq !== saveBrainSeqRef.current,
				isCurrentSeq: () => seq === saveBrainSeqRef.current,
				finish: () => {
					if (seq === saveBrainSeqRef.current) {
						setBrainOp(null);
					}
				},
			};
		},
		[],
	);

	const brainBusy = brainOp !== null;
	const savingBrain = brainOp?.kind === "save";
	const removingBrain = brainOp?.kind === "remove";
	const activatingLocalId = brainOp?.kind === "activate" ? (brainOp.modelId ?? null) : null;
	const backendLocalStarting = effectiveDshStatus?.localLlm?.state === "starting";
	const backendLocalStopping = effectiveDshStatus?.localLlm?.state === "stopping";
	const backendStartingModelId = backendLocalStarting
		? (effectiveDshStatus?.localLlm?.modelId ?? null)
		: null;
	const startingLocalModelId = activatingLocalId ?? backendStartingModelId;
	const isAnyLocalStarting = Boolean(startingLocalModelId);
	const isLocalTransitioning = isAnyLocalStarting || backendLocalStopping;
	const localStartedAtMs = effectiveDshStatus?.localLlm?.startedAtMs ?? 0;

	const defaultModel = effectiveDshStatus?.defaultModel ?? dshProviders?.defaultModel;
	const isLocalBrainSelected = defaultModel?.provider === LOCAL_PROVIDER_ID;
	const activeLocalModelView = isLocalBrainSelected
		? localLlmModels.find((m) => m.id === defaultModel?.model)
		: undefined;
	const defaultModelProvider =
		defaultModel && !isLocalBrainSelected
			? sortedProviders.find((p) => p.id === defaultModel.provider)
			: undefined;
	const localBrainReady =
		isLocalBrainSelected &&
		effectiveDshStatus?.localLlm?.state === "ready" &&
		effectiveDshStatus?.localLlm?.modelId === defaultModel?.model;
	const cloudBrainReady = Boolean(
		defaultModel && !isLocalBrainSelected && defaultModelProvider?.hasApiKey,
	);
	const brainConfigured =
		effectiveDshStatus?.state === "ready" && (localBrainReady || cloudBrainReady);

	useEffect(() => {
		if (!onBrainReadinessChange) {
			return;
		}
		if (!effectiveDshStatus || effectiveDshStatus.state !== "ready" || !dshProviders?.ready) {
			onBrainReadinessChange(null);
			return;
		}
		const hasAnyCloudKey = sortedProviders.some((p) => p.hasApiKey);
		onBrainReadinessChange(
			localBrainReady || cloudBrainReady || (!isLocalBrainSelected && hasAnyCloudKey),
		);
	}, [
		onBrainReadinessChange,
		dshProviders?.ready,
		effectiveDshStatus,
		sortedProviders,
		localBrainReady,
		cloudBrainReady,
		isLocalBrainSelected,
	]);

	const displayedLocalBenchmark = useMemo(
		() =>
			resolveDisplayedLocalBenchmark({
				latestBenchmark,
				isLocalBrainSelected,
				defaultModelId: defaultModel?.model,
				benchmarks,
				localLlmModels,
			}),
		[latestBenchmark, isLocalBrainSelected, defaultModel?.model, benchmarks, localLlmModels],
	);

	async function handleRestartDsh() {
		if (restartingDsh) {
			return;
		}
		restartAbortRef.current?.abort();
		const ctrl = new AbortController();
		restartAbortRef.current = ctrl;
		const seq = ++restartSeqRef.current;
		const dshMut = beginDshMutation();
		setRestartingDsh(true);
		setBrainFeedback(null);
		try {
			const st = await api.restartDSH(ctrl.signal);
			if (ctrl.signal.aborted || seq !== restartSeqRef.current) {
				return;
			}
			if (dshMut.isCurrent()) {
				syncDshStatus(st);
			}
			const prov = await api.getDSHProviders(ctrl.signal);
			if (dshMut.isCurrent(ctrl.signal)) {
				applyProvidersSnapshot(prov);
			}
			setBrainFeedback({ ok: true, text: "对话引擎已重启就绪" });
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") {
				return;
			}
			if (seq === restartSeqRef.current) {
				setBrainFeedback({
					ok: false,
					text: err instanceof Error ? err.message : "重启对话引擎失败",
				});
			}
		} finally {
			if (seq === restartSeqRef.current) {
				setRestartingDsh(false);
			}
		}
	}

	async function handleActivateLocalLlm(modelId: string, requestedContextWindow?: number) {
		if (brainBusy || Boolean(testingBrainKey) || isAnyLocalStarting) {
			return;
		}
		if (
			requestedContextWindow !== undefined &&
			(!Number.isInteger(requestedContextWindow) ||
				requestedContextWindow < LOCAL_CTX_MIN ||
				requestedContextWindow > LOCAL_CTX_MAX)
		) {
			setBrainFeedback({
				ok: false,
				text: `本地上下文窗口需在 ${LOCAL_CTX_MIN} ~ ${LOCAL_CTX_MAX} tokens 之间（如 16384 / 32768 / 65536）`,
			});
			return;
		}
		const op = beginBrainWriteOp("activate", modelId);
		const dshMut = beginDshMutation();
		try {
			const st = await api.activateLocalLLM(
				{ modelId, contextWindow: requestedContextWindow },
				op.signal,
			);
			if (op.isAbortedOrStale()) {
				return;
			}
			if (dshMut.isCurrent()) {
				syncDshStatus(st);
			}
			const prov = await api.getDSHProviders(op.signal);
			if (dshMut.isCurrent(op.signal)) {
				applyProvidersSnapshot(prov);
			}
			setLocalCtxDrafts((prev) => {
				if (!(modelId in prev)) {
					return prev;
				}
				const next = { ...prev };
				delete next[modelId];
				return next;
			});
			const found = localLlmModels.find((m) => m.id === modelId);
			const effCtx = st.localLlm?.contextWindow;
			setBrainFeedback({
				ok: true,
				text: effCtx
					? `已启用 ${found?.name ?? modelId}（上下文 ${formatContextK(effCtx)}）`
					: `已启用 ${found?.name ?? modelId}`,
			});
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") {
				return;
			}
			const signal = getUnmountSignal();
			void api
				.getDSHStatus(signal)
				.then((st) => {
					if (dshMut.isCurrent(signal)) {
						syncDshStatus(st);
					}
				})
				.catch(() => {});
			if (op.isCurrentSeq()) {
				setBrainFeedback({
					ok: false,
					text: err instanceof Error ? err.message : "启动本地模型失败",
				});
			}
		} finally {
			op.finish();
		}
	}

	async function handleCancelLocalLlm() {
		if (cancellingLocal) {
			return;
		}
		const signal = getUnmountSignal();
		++saveBrainSeqRef.current;
		++testBrainSeqRef.current;
		const dshMut = beginDshMutation();
		saveBrainAbortRef.current?.abort();
		testBrainAbortRef.current?.abort();
		setBrainOp(null);
		setTestingBrainKey(null);
		setCancellingLocal(true);
		try {
			await api.cancelLocalLLM(signal);
			if (signal.aborted) {
				return;
			}
			const st = await api.getDSHStatus(signal);
			if (dshMut.isCurrent(signal)) {
				syncDshStatus(st);
			}
			if (!signal.aborted) {
				setBrainFeedback({ ok: true, text: "已取消加载本地模型" });
			}
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") {
				return;
			}
			if (!signal.aborted) {
				setBrainFeedback({
					ok: false,
					text: err instanceof Error ? err.message : "取消加载失败",
				});
			}
		} finally {
			if (!signal.aborted) {
				setCancellingLocal(false);
			}
		}
	}

	async function handleTestBrain(testParams: {
		mode: "local" | "api";
		provider?: string;
		model?: string;
	}) {
		if (Boolean(testingBrainKey) || brainBusy || isAnyLocalStarting) {
			return;
		}
		const targetProv =
			testParams.mode === "local" ? LOCAL_PROVIDER_ID : (testParams.provider ?? "").trim();
		const targetModel = (testParams.model ?? "").trim();
		if (!targetModel || (testParams.mode === "api" && !targetProv)) {
			setBrainFeedback({
				ok: false,
				text:
					testParams.mode === "local"
						? "请先下载并选择一个本地模型再测速"
						: "请先选择平台与模型并保存配置，再测试真实推理",
			});
			return;
		}

		const key = `${targetProv}/${targetModel}`;
		testBrainAbortRef.current?.abort();
		const ctrl = new AbortController();
		testBrainAbortRef.current = ctrl;
		const seq = ++testBrainSeqRef.current;
		setTestingBrainKey(key);
		setBrainFeedback(null);
		try {
			const res = await api.testBrain(
				{
					mode: testParams.mode,
					provider: targetProv,
					model: targetModel,
				},
				ctrl.signal,
			);
			if (ctrl.signal.aborted || seq !== testBrainSeqRef.current) {
				return;
			}
			if (!res.ok && res.error === "已取消测速") {
				setBrainFeedback({ ok: true, text: "已取消测速" });
				return;
			}
			setLatestBenchmark(res);
			upsertBenchmark(res);
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") {
				return;
			}
			if (seq === testBrainSeqRef.current) {
				setBrainFeedback({
					ok: false,
					text: err instanceof Error ? err.message : "模型真测失败",
				});
			}
		} finally {
			if (seq === testBrainSeqRef.current) {
				setTestingBrainKey(null);
			}
		}
	}

	return {
		brainTab,
		handleSelectBrainTab,
		syncInitialBrainTabFromProviders,
		brainBusy,
		savingBrain,
		removingBrain,
		testingBrainKey,
		latestBenchmark,
		clearLatestBenchmark,
		handleLocalLlmDeleted,
		brainFeedback,
		setBrainFeedback,
		beginBrainWriteOp,
		localCtxDrafts,
		setLocalCtxDrafts,
		restartingDsh,
		cancellingLocal,
		backendLocalStopping,
		startingLocalModelId,
		isAnyLocalStarting,
		isLocalTransitioning,
		localStartedAtMs,
		defaultModel,
		isLocalBrainSelected,
		activeLocalModelView,
		defaultModelProvider,
		localBrainReady,
		cloudBrainReady,
		brainConfigured,
		displayedLocalBenchmark,
		handleRestartDsh,
		handleActivateLocalLlm,
		handleCancelLocalLlm,
		handleTestBrain,
	};
}
