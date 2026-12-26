import type {
	CompanionApiClient,
	DSHModelEntry,
	DSHProviderView,
	DSHProvidersResponse,
	DSHStatusResponse,
} from "@muxiaokui/shared";
import type { Dispatch, MutableRefObject, SetStateAction } from "react";
import { parseCloudBrainDraft, resolveActivationEffort } from "../cloudBrainDraft";
import type { ReasoningEffortRow } from "../modelReasoning";
import { type BrainFeedback, friendlyProviderName } from "./modelHubTypes";
import type { BrainWriteOpHandle } from "./useLocalAndSharedBrain";
import type { DshMutationToken } from "./useModelHubSnapshots";

export async function discoverCloudModelsAction(params: {
	api: CompanionApiClient;
	customMode: boolean;
	selectedProvider: DSHProviderView | null;
	providerBaseUrl: string;
	providerApiProtocol: string;
	providerApiKey: string;
	discoverAbortRef: MutableRefObject<AbortController | null>;
	discoverSeqRef: MutableRefObject<number>;
	setLoadingModels: (loading: boolean) => void;
	setBrainFeedback: (feedback: BrainFeedback | null) => void;
	setCandidateModels: (models: DSHModelEntry[]) => void;
	setSelectedModelId: Dispatch<SetStateAction<string>>;
}): Promise<void> {
	const {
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
	} = params;

	const trimmedBase = providerBaseUrl.trim();
	if (customMode && !trimmedBase) {
		setBrainFeedback({ ok: false, text: "请先填写中转地址 Base URL，再拉取模型列表" });
		return;
	}
	discoverAbortRef.current?.abort();
	const ctrl = new AbortController();
	discoverAbortRef.current = ctrl;
	const seq = ++discoverSeqRef.current;
	setLoadingModels(true);
	setBrainFeedback(null);
	try {
		const useEndpointProbe = customMode || Boolean(trimmedBase);
		const res = await api.discoverDSHModels(
			{
				settingsNs: useEndpointProbe ? "llm-pi-ai" : selectedProvider?.settingsNs || "llm-pi-ai",
				provider: useEndpointProbe ? undefined : selectedProvider?.id,
				baseUrl: trimmedBase || undefined,
				api:
					customMode || selectedProvider?.custom
						? providerApiProtocol || "openai-completions"
						: undefined,
				apiKey: providerApiKey.trim() || undefined,
			},
			ctrl.signal,
		);
		if (ctrl.signal.aborted || seq !== discoverSeqRef.current) {
			return;
		}
		const list = res.models ?? [];
		if (list.length > 0) {
			setCandidateModels(list);
			setSelectedModelId((prev) => (list.some((m) => m.id === prev) ? prev : list[0].id));
			setBrainFeedback({
				ok: true,
				text: `已拉取 ${list.length} 个可用模型，选好后点「保存并启用」`,
			});
		} else {
			setBrainFeedback({
				ok: false,
				text: "远端未返回可用模型列表，可在下方直接选择或手填模型 ID",
			});
		}
	} catch (err) {
		if (err instanceof DOMException && err.name === "AbortError") {
			return;
		}
		if (seq === discoverSeqRef.current) {
			setBrainFeedback({
				ok: false,
				text: err instanceof Error ? err.message : "拉取模型列表失败",
			});
		}
	} finally {
		if (seq === discoverSeqRef.current) {
			setLoadingModels(false);
		}
	}
}

export async function saveAndActivateCloudBrainAction(params: {
	api: CompanionApiClient;
	customMode: boolean;
	customRouteId: string;
	selectedProviderId: string;
	selectedProvider: DSHProviderView | null;
	providerApiProtocol: string;
	providerBaseUrl: string;
	providerApiKey: string;
	providerClearKey: boolean;
	candidateModels: DSHModelEntry[];
	selectedModelId: string;
	manualModelId: string;
	activeCloudModelEntry: DSHModelEntry | null;
	cloudContextWindowInput: string;
	cloudMaxTokensInput: string;
	reasoningEffortsDirty: boolean;
	reasoningEffortsDraft: ReasoningEffortRow[] | null;
	reasoningLevelsOnly: boolean;
	reasoningEffortDraft: string | null;
	selectedDefaultEffort: string | undefined;
	syncedProviderKeyRef: MutableRefObject<string>;
	setBrainFeedback: (feedback: BrainFeedback | null) => void;
	setProviderApiKey: (key: string) => void;
	setProviderClearKey: (clear: boolean) => void;
	setCustomMode: (custom: boolean) => void;
	setSelectedProviderId: (id: string) => void;
	setCustomRouteId: (id: string) => void;
	setCandidateModels: (models: DSHModelEntry[]) => void;
	setSelectedModelId: (id: string) => void;
	setManualModelId: (id: string) => void;
	beginBrainWriteOp: (kind: "save" | "remove") => BrainWriteOpHandle;
	beginDshMutation: () => DshMutationToken;
	applyProvidersSnapshot: (prov: DSHProvidersResponse, preferredId?: string) => void;
	syncDshStatus: (st: DSHStatusResponse) => void;
}): Promise<void> {
	const {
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
		reasoningLevelsOnly,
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
	} = params;

	const targetId = customMode ? customRouteId.trim() : selectedProviderId.trim();
	if (!targetId) {
		setBrainFeedback({ ok: false, text: "请先填写自定义接口标识（如 siliconflow）" });
		return;
	}
	const trimmedBase = providerBaseUrl.trim();
	if (customMode && !trimmedBase) {
		setBrainFeedback({ ok: false, text: "自定义中转接口必须填写 Base URL" });
		return;
	}

	const chosenModel = manualModelId.trim() || selectedModelId.trim();
	const isCustomTarget = customMode || Boolean(selectedProvider?.custom);
	if (isCustomTarget && !chosenModel && candidateModels.length === 0) {
		setBrainFeedback({ ok: false, text: "请先拉取模型列表或填写至少一个模型 ID" });
		return;
	}

	const draft = parseCloudBrainDraft({
		isCustomTarget,
		chosenModel,
		manualModelId,
		trimmedBase,
		candidateModels,
		activeCloudModelEntry,
		cloudContextWindowInput,
		cloudMaxTokensInput,
		providerModelCount: selectedProvider?.models?.length ?? 0,
		reasoningEffortsDirty,
		reasoningEffortsDraft,
		reasoningLevelsOnly,
	});
	if (!draft.ok) {
		setBrainFeedback({ ok: false, text: draft.error });
		return;
	}

	const op = beginBrainWriteOp("save");
	const dshMut = beginDshMutation();

	try {
		const updated = await api.updateDSHProvider(
			targetId,
			{
				api: isCustomTarget ? providerApiProtocol || "openai-completions" : undefined,
				baseUrl: trimmedBase || undefined,
				apiKeyEnv: selectedProvider?.apiKeyEnv || undefined,
				apiKey: providerApiKey.trim() || undefined,
				clearApiKey: providerClearKey || undefined,
				models: draft.modelsPayload,
				clearModels: draft.resetBuiltinLimitsToDefault || undefined,
			},
			op.signal,
		);
		if (op.isAbortedOrStale()) {
			return;
		}

		if (dshMut.isCurrent()) {
			applyProvidersSnapshot(updated, targetId);
		}
		setProviderApiKey("");
		setProviderClearKey(false);
		if (customMode) {
			syncedProviderKeyRef.current = targetId;
			setCustomMode(false);
			setSelectedProviderId(targetId);
			setCustomRouteId("");
		}

		const savedProviderEntry = (updated.providers ?? []).find((p) => p.id === targetId);
		const savedProviderModels = savedProviderEntry?.models ?? [];
		const savedGroupModels =
			(updated.modelGroups ?? []).find((g) => g.id === targetId)?.models ?? [];
		const mergedSavedModels =
			savedProviderModels.length > 0 ? savedProviderModels : savedGroupModels;
		const finalModelToActivate = chosenModel || mergedSavedModels[0]?.id || "";

		if (!providerClearKey && finalModelToActivate && savedGroupModels.length > 0) {
			const modelExistsInGroup = savedGroupModels.some((m) => m.id === finalModelToActivate);
			const activateId = modelExistsInGroup ? finalModelToActivate : savedGroupModels[0].id;
			const effortForActivate = resolveActivationEffort(
				updated,
				targetId,
				activateId,
				chosenModel,
				reasoningEffortDraft,
				selectedDefaultEffort,
			);
			const sel = await api.setDSHDefaultModel(
				{ provider: targetId, model: activateId, reasoningEffort: effortForActivate },
				op.signal,
			);
			if (op.isAbortedOrStale()) {
				return;
			}
			const refreshedProv: DSHProvidersResponse = { ...updated, defaultModel: sel };
			if (dshMut.isCurrent()) {
				applyProvidersSnapshot(refreshedProv, targetId);
			}
			if (mergedSavedModels.length > 0) {
				setCandidateModels(mergedSavedModels);
			}
			setSelectedModelId(sel.model);
			setManualModelId("");
			const st = await api.getDSHStatus(op.signal);
			if (dshMut.isCurrent(op.signal)) {
				syncDshStatus(st);
			}
			const savedView = (updated.providers ?? []).find((p) => p.id === targetId);
			const nameText = savedView ? friendlyProviderName(savedView) : targetId;
			setBrainFeedback({ ok: true, text: `已启用 ${nameText} · ${sel.model}` });
			return;
		}

		const st = await api.getDSHStatus(op.signal);
		if (dshMut.isCurrent(op.signal)) {
			syncDshStatus(st);
		}
		setBrainFeedback({
			ok: true,
			text: providerClearKey ? "已清除该平台本地密钥" : `已保存平台配置（${targetId}）`,
		});
	} catch (err) {
		if (err instanceof DOMException && err.name === "AbortError") {
			return;
		}
		if (op.isCurrentSeq()) {
			setBrainFeedback({
				ok: false,
				text: err instanceof Error ? err.message : "保存对话模型失败",
			});
		}
	} finally {
		op.finish();
	}
}

export async function removeCloudBrainProviderAction(params: {
	api: CompanionApiClient;
	selectedProvider: DSHProviderView;
	syncedProviderKeyRef: MutableRefObject<string>;
	setBrainFeedback: (feedback: BrainFeedback | null) => void;
	beginBrainWriteOp: (kind: "save" | "remove") => BrainWriteOpHandle;
	beginDshMutation: () => DshMutationToken;
	applyProvidersSnapshot: (prov: DSHProvidersResponse, preferredId?: string) => void;
	syncDshStatus: (st: DSHStatusResponse) => void;
}): Promise<void> {
	const {
		api,
		selectedProvider,
		syncedProviderKeyRef,
		setBrainFeedback,
		beginBrainWriteOp,
		beginDshMutation,
		applyProvidersSnapshot,
		syncDshStatus,
	} = params;

	const targetId = selectedProvider.id;
	const op = beginBrainWriteOp("remove");
	const dshMut = beginDshMutation();
	try {
		const updated = await api.updateDSHProvider(
			targetId,
			{
				apiKeyEnv: selectedProvider.apiKeyEnv || undefined,
				remove: true,
				clearApiKey: true,
			},
			op.signal,
		);
		if (op.isAbortedOrStale()) {
			return;
		}
		syncedProviderKeyRef.current = "";
		if (dshMut.isCurrent()) {
			applyProvidersSnapshot(updated);
		}
		const st = await api.getDSHStatus(op.signal);
		if (dshMut.isCurrent(op.signal)) {
			syncDshStatus(st);
		}
		setBrainFeedback({ ok: true, text: `已移除 ${targetId} 配置` });
	} catch (err) {
		if (err instanceof DOMException && err.name === "AbortError") {
			return;
		}
		if (op.isCurrentSeq()) {
			setBrainFeedback({
				ok: false,
				text: err instanceof Error ? err.message : "移除平台配置失败",
			});
		}
	} finally {
		op.finish();
	}
}
