import type {
	BrainBenchmarkResult,
	CompanionApiClient,
	DSHModelEntry,
	DSHProviderView,
	DSHProvidersResponse,
	DSHStatusResponse,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { cloudLimitInputText } from "../cloudBrainDraft";
import {
	type ReasoningEffortRow,
	effectiveReasoningEffort,
	reasoningEffortsToRows,
	reasoningLevelConstraints,
} from "../modelReasoning";
import {
	discoverCloudModelsAction,
	removeCloudBrainProviderAction,
	saveAndActivateCloudBrainAction,
} from "./cloudBrainActions";
import {
	type BrainFeedback,
	type BrainModeTab,
	type CapabilityKind,
	resolveInitialCloudProviderId,
} from "./modelHubTypes";
import type { BrainWriteOpHandle } from "./useLocalAndSharedBrain";
import type { DshMutationToken } from "./useModelHubSnapshots";

export function useCloudBrainController(params: {
	api: CompanionApiClient;
	activePanel: CapabilityKind | null;
	brainTab: BrainModeTab;
	dshProviders: DSHProvidersResponse | null;
	sortedProviders: readonly DSHProviderView[];
	benchmarks: Record<string, BrainBenchmarkResult>;
	latestBenchmark: BrainBenchmarkResult | null;
	clearLatestBenchmark: () => void;
	brainBusy: boolean;
	testingBrainKey: string | null;
	isAnyLocalStarting: boolean;
	setBrainFeedback: (feedback: BrainFeedback | null) => void;
	beginBrainWriteOp: (kind: "save" | "remove") => BrainWriteOpHandle;
	beginDshMutation: () => DshMutationToken;
	syncDshStatus: (st: DSHStatusResponse) => void;
	applyProvidersSnapshot: (prov: DSHProvidersResponse, preferredId?: string) => void;
}) {
	const {
		api,
		activePanel,
		brainTab,
		dshProviders,
		sortedProviders,
		benchmarks,
		latestBenchmark,
		clearLatestBenchmark,
		brainBusy,
		testingBrainKey,
		isAnyLocalStarting,
		setBrainFeedback,
		beginBrainWriteOp,
		beginDshMutation,
		syncDshStatus,
		applyProvidersSnapshot,
	} = params;

	const [selectedProviderId, setSelectedProviderId] = useState("");
	const [customMode, setCustomMode] = useState(false);
	const [customRouteId, setCustomRouteId] = useState("");
	const [providerApiProtocol, setProviderApiProtocol] = useState("openai-completions");
	const [providerBaseUrl, setProviderBaseUrl] = useState("");
	const [providerApiKey, setProviderApiKey] = useState("");
	const [providerClearKey, setProviderClearKey] = useState(false);
	const [candidateModels, setCandidateModels] = useState<DSHModelEntry[]>([]);
	const [selectedModelId, setSelectedModelId] = useState("");
	const [manualModelId, setManualModelId] = useState("");
	const [cloudContextWindowInput, setCloudContextWindowInput] = useState("");
	const [cloudMaxTokensInput, setCloudMaxTokensInput] = useState("");
	const [reasoningEffortDraft, setReasoningEffortDraft] = useState<string | null>(null);
	const [reasoningEffortsDraft, setReasoningEffortsDraft] = useState<ReasoningEffortRow[] | null>(
		null,
	);
	const [reasoningEffortsDirty, setReasoningEffortsDirty] = useState(false);
	const [loadingModels, setLoadingModels] = useState(false);

	const discoverAbortRef = useRef<AbortController | null>(null);
	const discoverSeqRef = useRef(0);
	const syncedProviderKeyRef = useRef("");

	useEffect(() => {
		return () => {
			discoverAbortRef.current?.abort();
		};
	}, []);

	const selectedProvider = useMemo(
		() => (customMode ? null : (sortedProviders.find((p) => p.id === selectedProviderId) ?? null)),
		[customMode, sortedProviders, selectedProviderId],
	);
	const selectedProviderRef = useRef(selectedProvider);
	selectedProviderRef.current = selectedProvider;
	const dshProvidersRef = useRef(dshProviders);
	dshProvidersRef.current = dshProviders;

	const syncSelectedProviderFromSnapshot = useCallback(
		(prov: DSHProvidersResponse, preferredId?: string) => {
			setSelectedProviderId((prev) => {
				const resolved = resolveInitialCloudProviderId(prov, prev, preferredId);
				return resolved ?? prev;
			});
		},
		[],
	);

	useEffect(() => {
		if (activePanel !== "brain" || brainTab !== "api") {
			return;
		}
		const targetKey = customMode ? "__custom__" : (selectedProvider?.id ?? "");
		if (targetKey === syncedProviderKeyRef.current) {
			return;
		}
		syncedProviderKeyRef.current = targetKey;

		discoverAbortRef.current?.abort();
		const discoverSeq = ++discoverSeqRef.current;
		setLoadingModels(false);
		setProviderApiKey("");
		setProviderClearKey(false);
		setManualModelId("");
		setCloudContextWindowInput("");
		setCloudMaxTokensInput("");
		setBrainFeedback(null);

		if (customMode) {
			setProviderApiProtocol("openai-completions");
			setProviderBaseUrl("");
			setCandidateModels([]);
			setSelectedModelId("");
			return;
		}
		const current = selectedProviderRef.current;
		if (!current) {
			setCandidateModels([]);
			setSelectedModelId("");
			return;
		}

		setProviderApiProtocol(current.api || "openai-completions");
		setProviderBaseUrl(current.baseUrl || "");

		const snap = dshProvidersRef.current;
		const groupModels = (snap?.modelGroups ?? []).find((g) => g.id === current.id)?.models ?? [];
		const initialModels = (current.models ?? []).length > 0 ? current.models : groupModels;
		const preferredModel =
			snap?.defaultModel?.provider === current.id ? snap.defaultModel.model : "";

		if (initialModels.length > 0) {
			setCandidateModels(initialModels);
			setSelectedModelId(
				preferredModel && initialModels.some((m) => m.id === preferredModel)
					? preferredModel
					: initialModels[0].id,
			);
			return;
		}

		setCandidateModels([]);
		setSelectedModelId("");
		if (!current.custom && current.settingsNs === "llm-pi-ai" && snap?.ready) {
			const ctrl = new AbortController();
			discoverAbortRef.current = ctrl;
			setLoadingModels(true);
			void api
				.discoverDSHModels({ settingsNs: "llm-pi-ai", provider: current.id }, ctrl.signal)
				.then((res) => {
					if (ctrl.signal.aborted || discoverSeq !== discoverSeqRef.current) {
						return;
					}
					const list = res.models ?? [];
					setCandidateModels(list);
					setSelectedModelId(list[0]?.id ?? "");
				})
				.catch(() => {})
				.finally(() => {
					if (discoverSeq === discoverSeqRef.current) {
						setLoadingModels(false);
					}
				});
		}
	}, [activePanel, brainTab, customMode, selectedProvider?.id, api, setBrainFeedback]);

	const activeCloudModelEntry = useMemo(() => {
		const targetId = manualModelId.trim() || selectedModelId.trim();
		if (!targetId) {
			return null;
		}
		return (
			candidateModels.find((m) => m.id === targetId) ??
			selectedProvider?.models?.find((m) => m.id === targetId) ??
			null
		);
	}, [manualModelId, selectedModelId, candidateModels, selectedProvider]);

	const activeCloudModelEntryRef = useRef(activeCloudModelEntry);
	activeCloudModelEntryRef.current = activeCloudModelEntry;
	const activeCloudLimitsKey = `${customMode ? "__custom__" : (selectedProvider?.id ?? "")}:${manualModelId.trim() || selectedModelId.trim()}:${activeCloudModelEntry?.contextWindow ?? ""}:${activeCloudModelEntry?.maxTokens ?? ""}:${activeCloudModelEntry?.reasoning?.efforts?.map((e) => e.id).join(",") ?? ""}:${JSON.stringify(activeCloudModelEntry?.reasoningEfforts ?? null)}`;

	useEffect(() => {
		if (activePanel !== "brain" || brainTab !== "api" || activeCloudLimitsKey.length === 0) {
			return;
		}
		const entry = activeCloudModelEntryRef.current;
		setCloudContextWindowInput(cloudLimitInputText(entry?.contextWindow));
		setCloudMaxTokensInput(cloudLimitInputText(entry?.maxTokens));
		setReasoningEffortDraft(null);
		setReasoningEffortsDraft(reasoningEffortsToRows(entry?.reasoningEfforts));
		setReasoningEffortsDirty(false);
	}, [activePanel, brainTab, activeCloudLimitsKey]);

	useEffect(() => {
		if (activePanel !== "brain") {
			syncedProviderKeyRef.current = "";
			setCustomMode(false);
		}
	}, [activePanel]);

	const reasoningMeta = activeCloudModelEntry?.reasoning;
	const reasoningConstraints = reasoningLevelConstraints(
		customMode ? providerApiProtocol : selectedProvider?.api || providerApiProtocol,
	);
	const selectedCloudTargetId = customMode ? customRouteId.trim() : selectedProviderId;
	const selectedCloudModelId = manualModelId.trim() || selectedModelId.trim();
	const selectedDefaultEffort =
		dshProviders?.defaultModel?.provider === selectedCloudTargetId &&
		dshProviders.defaultModel.model === selectedCloudModelId
			? dshProviders.defaultModel.reasoningEffort
			: undefined;
	const effortSelectValue = effectiveReasoningEffort(
		reasoningMeta,
		reasoningEffortDraft,
		selectedDefaultEffort,
	);

	const activeCloudModelForTest = manualModelId.trim() || selectedModelId.trim();
	const activeCloudTargetProvider = customMode ? customRouteId.trim() : selectedProviderId.trim();
	const savedCloudCwStr =
		activeCloudModelEntry?.contextWindow && activeCloudModelEntry.contextWindow > 0
			? String(activeCloudModelEntry.contextWindow)
			: "";
	const savedCloudMtStr =
		activeCloudModelEntry?.maxTokens && activeCloudModelEntry.maxTokens > 0
			? String(activeCloudModelEntry.maxTokens)
			: "";
	const isCloudDraftDirty = Boolean(
		customMode ||
			providerApiKey.trim().length > 0 ||
			providerClearKey ||
			cloudContextWindowInput.trim() !== savedCloudCwStr ||
			cloudMaxTokensInput.trim() !== savedCloudMtStr ||
			(selectedProvider != null &&
				providerBaseUrl.trim() !== (selectedProvider.baseUrl ?? "").trim()),
	);
	const activeCloudBenchmark =
		activeCloudTargetProvider && activeCloudModelForTest
			? (benchmarks[`${activeCloudTargetProvider}/${activeCloudModelForTest}`] ?? null)
			: null;
	const displayedCloudBenchmark =
		latestBenchmark &&
		latestBenchmark.mode === "api" &&
		latestBenchmark.provider === activeCloudTargetProvider &&
		latestBenchmark.model === activeCloudModelForTest
			? latestBenchmark
			: activeCloudBenchmark;

	async function handleFetchBrainModels() {
		if (loadingModels) {
			return;
		}
		await discoverCloudModelsAction({
			api,
			customMode,
			selectedProvider,
			providerBaseUrl,
			providerApiProtocol,
			providerApiKey,
			discoverAbortRef,
			discoverSeqRef,
			setLoadingModels,
			setBrainFeedback,
			setCandidateModels,
			setSelectedModelId,
		});
	}

	async function handleSaveAndActivateBrain(e: React.FormEvent<HTMLFormElement>) {
		e.preventDefault();
		if (brainBusy || Boolean(testingBrainKey) || isAnyLocalStarting) {
			return;
		}
		await saveAndActivateCloudBrainAction({
			api,
			customMode,
			customRouteId,
			selectedProviderId,
			selectedProvider,
			providerApiProtocol,
			providerBaseUrl,
			providerApiKey,
			providerClearKey,
			candidateModels,
			selectedModelId,
			manualModelId,
			activeCloudModelEntry,
			cloudContextWindowInput,
			cloudMaxTokensInput,
			reasoningEffortsDirty,
			reasoningEffortsDraft,
			reasoningLevelsOnly: reasoningConstraints.levelsOnly,
			reasoningEffortDraft,
			selectedDefaultEffort,
			syncedProviderKeyRef,
			setBrainFeedback,
			setProviderApiKey,
			setProviderClearKey,
			setCustomMode,
			setSelectedProviderId,
			setCustomRouteId,
			setCandidateModels,
			setSelectedModelId,
			setManualModelId,
			beginBrainWriteOp,
			beginDshMutation,
			applyProvidersSnapshot,
			syncDshStatus,
		});
	}

	async function handleRemoveBrainProvider() {
		if (
			brainBusy ||
			Boolean(testingBrainKey) ||
			isAnyLocalStarting ||
			customMode ||
			!selectedProvider ||
			(selectedProvider.settingsPath ?? []).length === 0
		) {
			return;
		}
		await removeCloudBrainProviderAction({
			api,
			selectedProvider,
			syncedProviderKeyRef,
			setBrainFeedback,
			beginBrainWriteOp,
			beginDshMutation,
			applyProvidersSnapshot,
			syncDshStatus,
		});
	}

	const toggleCustomMode = useCallback(() => {
		setCustomMode((v) => !v);
		clearLatestBenchmark();
	}, [clearLatestBenchmark]);

	const selectCloudProvider = useCallback(
		(providerId: string) => {
			setSelectedProviderId(providerId);
			clearLatestBenchmark();
		},
		[clearLatestBenchmark],
	);

	const selectCloudModel = useCallback(
		(modelId: string) => {
			setSelectedModelId(modelId);
			clearLatestBenchmark();
		},
		[clearLatestBenchmark],
	);

	const updateReasoningEffortsRows = useCallback((rows: ReasoningEffortRow[] | null) => {
		setReasoningEffortsDraft(rows);
		setReasoningEffortsDirty(true);
	}, []);

	return {
		selectedProviderId,
		selectedProvider,
		customMode,
		toggleCustomMode,
		selectCloudProvider,
		customRouteId,
		setCustomRouteId,
		providerApiProtocol,
		setProviderApiProtocol,
		providerBaseUrl,
		setProviderBaseUrl,
		providerApiKey,
		setProviderApiKey,
		providerClearKey,
		setProviderClearKey,
		candidateModels,
		selectedModelId,
		selectCloudModel,
		manualModelId,
		setManualModelId,
		cloudContextWindowInput,
		setCloudContextWindowInput,
		cloudMaxTokensInput,
		setCloudMaxTokensInput,
		reasoningMeta,
		reasoningConstraints,
		effortSelectValue,
		setReasoningEffortDraft,
		reasoningEffortsDraft,
		updateReasoningEffortsRows,
		loadingModels,
		activeCloudTargetProvider,
		activeCloudModelForTest,
		isCloudDraftDirty,
		displayedCloudBenchmark,
		syncSelectedProviderFromSnapshot,
		handleFetchBrainModels,
		handleSaveAndActivateBrain,
		handleRemoveBrainProvider,
	};
}
