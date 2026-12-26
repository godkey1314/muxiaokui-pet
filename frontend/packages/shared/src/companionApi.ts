import { ApiClientError, requestJson } from "./apiTransport.ts";
import {
	type CompanionTransport,
	cancelChatRequest,
	parseCompanionBinaryError,
	sendChatMessageRequest,
	synthesizeVoiceBlobRequest,
	synthesizeVoiceStreamRequest,
	uploadVoiceReferenceAudioRequest,
} from "./companionVoiceChatApi.ts";
import type {
	MinigameListResponse,
	ReportMinigameScoreRequest,
	ReportMinigameScoreResponse,
} from "./minigame.ts";
import * as minigameStateApi from "./minigameState.ts";
import type {
	ActivateLocalLLMRequest,
	ActiveLive2DResponse,
	ActivePackResponse,
	BrainBenchmarkResult,
	BrainBenchmarksResponse,
	CancelLocalLLMResponse,
	CharacterPackView,
	ChatCancelRequest,
	ChatCancelResponse,
	ChatHistoryResponse,
	ChatNewSessionResponse,
	ChatSendRequest,
	ChatSendResponse,
	ClientDiagnosticEvent,
	ClientDiagnosticEventsResponse,
	CompanionFeatureFlags,
	DSHModelSelection,
	DSHProvidersResponse,
	DSHStatusResponse,
	DiscoverDSHModelsRequest,
	DiscoverDSHModelsResponse,
	DownloadCancelResponse,
	DownloadStartedResponse,
	EnvReport,
	HealthResponse,
	ModelDeletedResponse,
	ModelsResponse,
	PetAnimationListResponse,
	PetItemListResponse,
	PetRuleListResponse,
	RuntimeBootstrapScope,
	RuntimeListResponse,
	SensoryConfigView,
	SensoryListResponse,
	SensorySlot,
	SensoryTestRequest,
	SensoryTestResult,
	SetDSHDefaultModelRequest,
	SynthesizedVoiceBlob,
	SynthesizedVoiceStream,
	TestBrainRequest,
	UpdateCompanionFeaturesRequest,
	UpdateDSHProviderRequest,
	UpdateSensoryRequest,
	VoiceInterruptResponse,
	VoicePackView,
	VoiceRuntimeStatus,
	VoiceSynthesizeRequest,
	VoiceTranscribeRequest,
	VoiceTranscribeResponse,
	VoiceTurnCheckRequest,
	VoiceTurnCheckResponse,
} from "./protocol.ts";

export { ApiClientError };

export class CompanionApiClient {
	protected readonly baseUrl: string;
	protected readonly petModelId: string;

	constructor(baseUrl = "", petModelId = "") {
		this.baseUrl = baseUrl.replace(/\/+$/, "");
		this.petModelId = petModelId.trim();
	}

	getBaseUrl(): string {
		return this.baseUrl;
	}

	protected withPetModelQuery(path: string): string {
		if (!this.petModelId) {
			return path;
		}
		const sep = path.includes("?") ? "&" : "?";
		return `${path}${sep}modelId=${encodeURIComponent(this.petModelId)}`;
	}

	protected request<T>(path: string, init?: RequestInit): Promise<T> {
		return requestJson<T>(this.baseUrl, path, init);
	}

	protected parseBinaryError(res: Response): Promise<ApiClientError> {
		return parseCompanionBinaryError(res);
	}

	private companionTransport(): CompanionTransport {
		return {
			baseUrl: this.baseUrl,
			request: <T>(path: string, init?: RequestInit) => this.request<T>(path, init),
			parseBinaryError: (res) => this.parseBinaryError(res),
		};
	}

	getHealth(signal?: AbortSignal): Promise<HealthResponse> {
		return this.request<HealthResponse>("/api/health", { signal });
	}

	getCompanionFeatures(signal?: AbortSignal): Promise<CompanionFeatureFlags> {
		return this.request<CompanionFeatureFlags>("/api/companion/features", { signal });
	}

	updateCompanionFeatures(
		req: UpdateCompanionFeaturesRequest,
		signal?: AbortSignal,
	): Promise<CompanionFeatureFlags> {
		return this.request<CompanionFeatureFlags>("/api/companion/features", {
			method: "PUT",
			body: JSON.stringify(req),
			signal,
		});
	}

	getVoiceRuntimeStatus(signal?: AbortSignal): Promise<VoiceRuntimeStatus> {
		return this.request<VoiceRuntimeStatus>("/api/voice/status", { signal });
	}

	getEnv(options?: { refresh?: boolean; signal?: AbortSignal }): Promise<EnvReport> {
		const query = options?.refresh ? "?refresh=1" : "";
		return this.request<EnvReport>(`/api/env${query}`, { signal: options?.signal });
	}

	getModels(signal?: AbortSignal): Promise<ModelsResponse> {
		return this.request<ModelsResponse>("/api/models", { signal });
	}

	setModelsDir(modelsDir: string, signal?: AbortSignal): Promise<ModelsResponse> {
		return this.request<ModelsResponse>("/api/models/dir", {
			method: "PUT",
			body: JSON.stringify({ modelsDir }),
			signal,
		});
	}

	startModelDownload(
		id: string,
		useMirror: boolean,
		signal?: AbortSignal,
	): Promise<DownloadStartedResponse> {
		const query = useMirror ? "?mirror=1" : "";
		return this.request<DownloadStartedResponse>(
			`/api/models/${encodeURIComponent(id)}/download${query}`,
			{ method: "POST", signal },
		);
	}

	cancelModelDownload(id: string, signal?: AbortSignal): Promise<DownloadCancelResponse> {
		return this.request<DownloadCancelResponse>(`/api/models/${encodeURIComponent(id)}/cancel`, {
			method: "POST",
			signal,
		});
	}

	deleteModel(id: string, signal?: AbortSignal): Promise<ModelDeletedResponse> {
		return this.request<ModelDeletedResponse>(`/api/models/${encodeURIComponent(id)}`, {
			method: "DELETE",
			signal,
		});
	}

	getRuntimeItems(signal?: AbortSignal): Promise<RuntimeListResponse> {
		return this.request<RuntimeListResponse>("/api/runtime", { signal });
	}

	startRuntimeBootstrap(
		useMirror = true,
		scope?: RuntimeBootstrapScope,
		signal?: AbortSignal,
	): Promise<DownloadStartedResponse> {
		const params = new URLSearchParams();
		params.set("mirror", useMirror ? "1" : "0");
		if (scope) {
			params.set("scope", scope);
		}
		return this.request<DownloadStartedResponse>(`/api/runtime/bootstrap?${params.toString()}`, {
			method: "POST",
			signal,
		});
	}

	cancelRuntimeBootstrap(signal?: AbortSignal): Promise<DownloadCancelResponse> {
		return this.request<DownloadCancelResponse>("/api/runtime/bootstrap/cancel", {
			method: "POST",
			signal,
		});
	}

	getSensoryConfigs(signal?: AbortSignal): Promise<SensoryListResponse> {
		return this.request<SensoryListResponse>("/api/sensory", { signal });
	}

	updateSensoryConfig(
		slot: SensorySlot,
		payload: UpdateSensoryRequest,
		signal?: AbortSignal,
	): Promise<SensoryConfigView> {
		return this.request<SensoryConfigView>(`/api/sensory/${encodeURIComponent(slot)}`, {
			method: "PUT",
			body: JSON.stringify(payload),
			signal,
		});
	}

	testSensorySlot(
		slot: SensorySlot,
		payload?: SensoryTestRequest,
		signal?: AbortSignal,
	): Promise<SensoryTestResult> {
		const hasPayload =
			payload !== undefined &&
			(Boolean(payload.text?.trim()) || Boolean(payload.audioBase64?.trim()));
		return this.request<SensoryTestResult>(`/api/sensory/${encodeURIComponent(slot)}/test`, {
			method: "POST",
			body: hasPayload ? JSON.stringify(payload) : undefined,
			signal,
		});
	}

	transcribeVoice(
		payload: VoiceTranscribeRequest,
		signal?: AbortSignal,
	): Promise<VoiceTranscribeResponse> {
		return this.request<VoiceTranscribeResponse>("/api/voice/transcribe", {
			method: "POST",
			body: JSON.stringify(payload),
			signal,
		});
	}

	checkVoiceTurn(
		payload: VoiceTurnCheckRequest,
		signal?: AbortSignal,
	): Promise<VoiceTurnCheckResponse> {
		return this.request<VoiceTurnCheckResponse>("/api/voice/turn-check", {
			method: "POST",
			body: JSON.stringify(payload),
			signal,
		});
	}

	synthesizeVoiceStream(
		payload: VoiceSynthesizeRequest,
		signal?: AbortSignal,
	): Promise<SynthesizedVoiceStream> {
		return synthesizeVoiceStreamRequest(this.companionTransport(), payload, signal);
	}

	synthesizeVoice(
		payload: VoiceSynthesizeRequest,
		signal?: AbortSignal,
	): Promise<SynthesizedVoiceBlob> {
		return synthesizeVoiceBlobRequest(this.companionTransport(), payload, signal);
	}

	getActivePack(signal?: AbortSignal): Promise<ActivePackResponse> {
		return this.request<ActivePackResponse>("/api/pack/active", { signal });
	}

	getActiveVoicePack(signal?: AbortSignal): Promise<VoicePackView> {
		return this.request<VoicePackView>("/api/pack/active/voice-pack", { signal });
	}

	uploadVoiceReferenceAudio(
		file: Blob,
		filename: string,
		options?: { refText?: string; signal?: AbortSignal },
	): Promise<CharacterPackView> {
		return uploadVoiceReferenceAudioRequest(this.companionTransport(), file, filename, options);
	}

	clearVoiceReferenceAudio(signal?: AbortSignal): Promise<ActivePackResponse> {
		return this.request<ActivePackResponse>("/api/voice/reference-audio", {
			method: "DELETE",
			signal,
		});
	}

	listPetItems(signal?: AbortSignal): Promise<PetItemListResponse> {
		return this.request<PetItemListResponse>(this.withPetModelQuery("/api/pet/items"), { signal });
	}

	listPetAnimations(signal?: AbortSignal): Promise<PetAnimationListResponse> {
		return this.request<PetAnimationListResponse>(this.withPetModelQuery("/api/pet/animations"), {
			signal,
		});
	}

	getPetRules(signal?: AbortSignal): Promise<PetRuleListResponse> {
		return this.request<PetRuleListResponse>(this.withPetModelQuery("/api/pet/rules"), { signal });
	}

	getActiveLive2D(signal?: AbortSignal): Promise<ActiveLive2DResponse> {
		return this.request<ActiveLive2DResponse>("/api/live2d/active", { signal });
	}

	interruptVoice(signal?: AbortSignal): Promise<VoiceInterruptResponse> {
		return this.request<VoiceInterruptResponse>("/api/voice/interrupt", {
			method: "POST",
			signal,
		});
	}

	reportDiagnosticEvents(
		events: readonly ClientDiagnosticEvent[],
		signal?: AbortSignal,
	): Promise<ClientDiagnosticEventsResponse> {
		return this.request<ClientDiagnosticEventsResponse>("/api/diagnostics/events", {
			method: "POST",
			body: JSON.stringify({ events }),
			signal,
		});
	}

	getDSHStatus(signal?: AbortSignal): Promise<DSHStatusResponse> {
		return this.request<DSHStatusResponse>("/api/dsh/status", { signal });
	}

	restartDSH(signal?: AbortSignal): Promise<DSHStatusResponse> {
		return this.request<DSHStatusResponse>("/api/dsh/restart", { method: "POST", signal });
	}

	getDSHProviders(signal?: AbortSignal): Promise<DSHProvidersResponse> {
		return this.request<DSHProvidersResponse>("/api/dsh/providers", { signal });
	}

	updateDSHProvider(
		id: string,
		payload: UpdateDSHProviderRequest,
		signal?: AbortSignal,
	): Promise<DSHProvidersResponse> {
		return this.request<DSHProvidersResponse>(`/api/dsh/providers/${encodeURIComponent(id)}`, {
			method: "PUT",
			body: JSON.stringify(payload),
			signal,
		});
	}

	discoverDSHModels(
		payload: DiscoverDSHModelsRequest,
		signal?: AbortSignal,
	): Promise<DiscoverDSHModelsResponse> {
		return this.request<DiscoverDSHModelsResponse>("/api/dsh/models/discover", {
			method: "POST",
			body: JSON.stringify(payload),
			signal,
		});
	}

	setDSHDefaultModel(
		payload: SetDSHDefaultModelRequest,
		signal?: AbortSignal,
	): Promise<DSHModelSelection> {
		return this.request<DSHModelSelection>("/api/dsh/default-model", {
			method: "PUT",
			body: JSON.stringify(payload),
			signal,
		});
	}

	activateLocalLLM(
		payload: ActivateLocalLLMRequest,
		signal?: AbortSignal,
	): Promise<DSHStatusResponse> {
		return this.request<DSHStatusResponse>("/api/dsh/local/activate", {
			method: "POST",
			body: JSON.stringify(payload),
			signal,
		});
	}

	cancelLocalLLM(signal?: AbortSignal): Promise<CancelLocalLLMResponse> {
		return this.request<CancelLocalLLMResponse>("/api/dsh/local/cancel", {
			method: "POST",
			signal,
		});
	}

	testBrain(payload: TestBrainRequest, signal?: AbortSignal): Promise<BrainBenchmarkResult> {
		return this.request<BrainBenchmarkResult>("/api/dsh/test", {
			method: "POST",
			body: JSON.stringify(payload),
			signal,
		});
	}

	getBrainBenchmarks(signal?: AbortSignal): Promise<BrainBenchmarksResponse> {
		return this.request<BrainBenchmarksResponse>("/api/dsh/benchmarks", { signal });
	}

	getChatHistory(limit = 60, signal?: AbortSignal): Promise<ChatHistoryResponse> {
		return this.request<ChatHistoryResponse>(`/api/chat/history?limit=${limit}`, { signal });
	}

	sendChatMessage(
		text: string,
		optionsOrSignal?: AbortSignal | (Omit<ChatSendRequest, "text"> & { signal?: AbortSignal }),
	): Promise<ChatSendResponse> {
		return sendChatMessageRequest(this.companionTransport(), text, optionsOrSignal);
	}

	cancelChat(
		optionsOrSignal?: AbortSignal | (ChatCancelRequest & { signal?: AbortSignal }),
	): Promise<ChatCancelResponse> {
		return cancelChatRequest(this.companionTransport(), optionsOrSignal);
	}

	newChatSession(signal?: AbortSignal): Promise<ChatNewSessionResponse> {
		return this.request<ChatNewSessionResponse>("/api/chat/new-session", {
			method: "POST",
			signal,
		});
	}

	listMinigames(signal?: AbortSignal): Promise<MinigameListResponse> {
		return minigameStateApi.listMinigamesRequest(this.baseUrl, this.petModelId, signal);
	}

	reportMinigameScore(
		id: string,
		payload: ReportMinigameScoreRequest,
		signal?: AbortSignal,
	): Promise<ReportMinigameScoreResponse> {
		return minigameStateApi.reportMinigameScoreRequest(this.baseUrl, id, payload, signal);
	}

	saveMinigameState(
		id: string,
		payload: minigameStateApi.MinigameSetStateRequest,
		signal?: AbortSignal,
	): Promise<minigameStateApi.MinigameSetStateResponse> {
		return minigameStateApi.saveMinigameStateRequest(this.baseUrl, id, payload, signal);
	}
}
