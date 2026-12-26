import * as bundleApi from "./bundleApi.ts";
import { ApiClientError, CompanionApiClient } from "./companionApi.ts";
import type { UpdateMinigameBindingsRequest, UpdateMinigameRequest } from "./minigame.ts";
import type {
	BundleExportRequest,
	CreateLive2DPerformanceRequest,
	CreatePackRequest,
	DiagnosticLogLevelFilter,
	DiagnosticLogSource,
	Live2DDisplayConfig,
	PackMediaSlot,
	SynthesizeVoicePackRequest,
	UpdateLive2DLabelsRequest,
	UpdateLive2DModelRequest,
	UpdatePackRequest,
	UpdatePetAnimationRequest,
	UpdatePetItemCategoriesRequest,
	UpdatePetItemRequest,
	UpdatePetRulesRequest,
	UpdateVoicePackRequest,
} from "./protocol.ts";
import * as studioMinigameApi from "./studioMinigameApi.ts";
import * as studioPacksApi from "./studioPacksLive2dApi.ts";
import * as studioPetApi from "./studioPetAssetsApi.ts";

export { ApiClientError, CompanionApiClient };
export type StudioDiagnosticLogQuery = studioPacksApi.StudioDiagnosticLogQuery;
export type StudioCreatePetItemMeta = studioPetApi.StudioCreatePetItemMeta;
export type StudioCreatePetAnimationMeta = studioPetApi.StudioCreatePetAnimationMeta;

export class StudioApiClient extends CompanionApiClient {
	private studioTransport(): studioPacksApi.StudioApiTransport {
		return {
			baseUrl: this.baseUrl,
			request: <T>(path: string, init?: RequestInit) => this.request<T>(path, init),
			parseBinaryError: (res) => this.parseBinaryError(res),
			withPetModelQuery: (path) => this.withPetModelQuery(path),
		};
	}

	forCharacter(modelId?: string | null): StudioApiClient {
		return new StudioApiClient(this.baseUrl, modelId?.trim() ?? "");
	}

	importStudioLocalModel(sourceDir: string, signal?: AbortSignal) {
		return studioPacksApi.importStudioLocalModelRequest(this.studioTransport(), sourceDir, signal);
	}

	installRuntime(id: string, signal?: AbortSignal) {
		return studioPacksApi.installRuntimeRequest(this.studioTransport(), id, signal);
	}

	cancelRuntimeInstall(id: string, signal?: AbortSignal) {
		return studioPacksApi.cancelRuntimeInstallRequest(this.studioTransport(), id, signal);
	}

	getDSHWebSession(signal?: AbortSignal) {
		return studioPacksApi.getDSHWebSessionRequest(this.studioTransport(), signal);
	}

	listStudioPacks(signal?: AbortSignal) {
		return studioPacksApi.listStudioPacksRequest(this.studioTransport(), signal);
	}

	createStudioPack(payload: CreatePackRequest, signal?: AbortSignal) {
		return studioPacksApi.createStudioPackRequest(this.studioTransport(), payload, signal);
	}

	updateStudioPack(id: string, payload: UpdatePackRequest, signal?: AbortSignal) {
		return studioPacksApi.updateStudioPackRequest(this.studioTransport(), id, payload, signal);
	}

	setActiveStudioPack(packId: string, signal?: AbortSignal) {
		return studioPacksApi.setActiveStudioPackRequest(this.studioTransport(), packId, signal);
	}

	deleteStudioPack(id: string, signal?: AbortSignal) {
		return studioPacksApi.deleteStudioPackRequest(this.studioTransport(), id, signal);
	}

	uploadStudioPackMedia(
		id: string,
		slot: PackMediaSlot,
		file: File,
		options?: { refText?: string; signal?: AbortSignal },
	) {
		return studioPacksApi.uploadStudioPackMediaRequest(
			this.studioTransport(),
			id,
			slot,
			file,
			options,
		);
	}

	deleteStudioPackMedia(id: string, slot: PackMediaSlot, options?: { signal?: AbortSignal }) {
		return studioPacksApi.deleteStudioPackMediaRequest(this.studioTransport(), id, slot, options);
	}

	exportStudioPackZip(id: string, signal?: AbortSignal) {
		return studioPacksApi.exportStudioPackZipRequest(this.studioTransport(), id, signal);
	}

	importStudioPackZip(file: File, options?: { id?: string; signal?: AbortSignal }) {
		return studioPacksApi.importStudioPackZipRequest(this.studioTransport(), file, options);
	}

	listStudioLive2D(signal?: AbortSignal) {
		return studioPacksApi.listStudioLive2DRequest(this.studioTransport(), signal);
	}

	importStudioLive2DZip(
		file: File,
		options?: { id?: string; name?: string; description?: string; signal?: AbortSignal },
	) {
		return studioPacksApi.importStudioLive2DZipRequest(this.studioTransport(), file, options);
	}

	setActiveStudioLive2D(modelId: string, signal?: AbortSignal) {
		return studioPacksApi.setActiveStudioLive2DRequest(this.studioTransport(), modelId, signal);
	}

	updateStudioLive2D(id: string, payload: UpdateLive2DModelRequest, signal?: AbortSignal) {
		return studioPacksApi.updateStudioLive2DRequest(this.studioTransport(), id, payload, signal);
	}

	updateStudioLive2DLabels(id: string, payload: UpdateLive2DLabelsRequest, signal?: AbortSignal) {
		return studioPacksApi.updateStudioLive2DLabelsRequest(
			this.studioTransport(),
			id,
			payload,
			signal,
		);
	}

	previewStudioLive2DDisplay(id: string, display: Live2DDisplayConfig, signal?: AbortSignal) {
		return studioPacksApi.previewStudioLive2DDisplayRequest(
			this.studioTransport(),
			id,
			display,
			signal,
		);
	}

	getStudioMetrics(signal?: AbortSignal) {
		return studioPacksApi.getStudioMetricsRequest(this.studioTransport(), signal);
	}

	getStudioLogs(params?: StudioDiagnosticLogQuery, signal?: AbortSignal) {
		return studioPacksApi.getStudioLogsRequest(this.studioTransport(), params, signal);
	}

	exportStudioLogsText(
		params?: { source?: DiagnosticLogSource; level?: DiagnosticLogLevelFilter; q?: string },
		signal?: AbortSignal,
	) {
		return studioPacksApi.exportStudioLogsTextRequest(this.studioTransport(), params, signal);
	}

	deleteStudioLive2D(id: string, signal?: AbortSignal) {
		return studioPacksApi.deleteStudioLive2DRequest(this.studioTransport(), id, signal);
	}

	createStudioPetItem(files: File[], meta?: StudioCreatePetItemMeta, signal?: AbortSignal) {
		return studioPetApi.createStudioPetItemRequest(this.studioTransport(), files, meta, signal);
	}

	updateStudioPetItem(id: string, payload: UpdatePetItemRequest, signal?: AbortSignal) {
		return studioPetApi.updateStudioPetItemRequest(this.studioTransport(), id, payload, signal);
	}

	replaceStudioPetItemFrames(id: string, files: File[], signal?: AbortSignal) {
		return studioPetApi.replaceStudioPetItemFramesRequest(
			this.studioTransport(),
			id,
			files,
			signal,
		);
	}

	deleteStudioPetItem(id: string, signal?: AbortSignal) {
		return studioPetApi.deleteStudioPetItemRequest(this.studioTransport(), id, signal);
	}

	updateStudioPetItemCategories(payload: UpdatePetItemCategoriesRequest, signal?: AbortSignal) {
		return studioPetApi.updateStudioPetItemCategoriesRequest(
			this.studioTransport(),
			payload,
			signal,
		);
	}

	createStudioLive2DPerformance(payload: CreateLive2DPerformanceRequest, signal?: AbortSignal) {
		return studioPetApi.createStudioLive2DPerformanceRequest(
			this.studioTransport(),
			payload,
			signal,
		);
	}

	createStudioPetAnimation(
		files: File[],
		meta: StudioCreatePetAnimationMeta,
		signal?: AbortSignal,
	) {
		return studioPetApi.createStudioPetAnimationRequest(
			this.studioTransport(),
			files,
			meta,
			signal,
		);
	}

	updateStudioPetAnimation(id: string, payload: UpdatePetAnimationRequest, signal?: AbortSignal) {
		return studioPetApi.updateStudioPetAnimationRequest(
			this.studioTransport(),
			id,
			payload,
			signal,
		);
	}

	replaceStudioPetAnimationFrames(id: string, files: File[], signal?: AbortSignal) {
		return studioPetApi.replaceStudioPetAnimationFramesRequest(
			this.studioTransport(),
			id,
			files,
			signal,
		);
	}

	deleteStudioPetAnimation(id: string, signal?: AbortSignal) {
		return studioPetApi.deleteStudioPetAnimationRequest(this.studioTransport(), id, signal);
	}

	updateStudioPetRules(payload: UpdatePetRulesRequest, signal?: AbortSignal) {
		return studioPetApi.updateStudioPetRulesRequest(this.studioTransport(), payload, signal);
	}

	resetStudioPetRules(signal?: AbortSignal) {
		return studioPetApi.resetStudioPetRulesRequest(this.studioTransport(), signal);
	}

	listStudioDSHPersonas(signal?: AbortSignal) {
		return studioPacksApi.listStudioDSHPersonasRequest(this.studioTransport(), signal);
	}

	exportStudioBundleZip(payload: BundleExportRequest, signal?: AbortSignal) {
		return bundleApi.exportStudioBundleZipRequest(this.studioTransport(), payload, signal);
	}

	importStudioBundleZip(file: File, options?: bundleApi.StudioBundleImportZipOptions) {
		return bundleApi.importStudioBundleZipRequest(this.studioTransport(), file, options);
	}

	previewStudioBundleZip(file: File, signal?: AbortSignal) {
		return bundleApi.previewStudioBundleZipRequest(this.studioTransport(), file, signal);
	}

	exportStudioMinigameZip(id: string, signal?: AbortSignal) {
		return bundleApi.exportStudioMinigameZipRequest(this.studioTransport(), id, signal);
	}

	getStudioVoicePack(packId: string, signal?: AbortSignal) {
		return studioPacksApi.getStudioVoicePackRequest(this.studioTransport(), packId, signal);
	}

	updateStudioVoicePack(packId: string, payload: UpdateVoicePackRequest, signal?: AbortSignal) {
		return studioPacksApi.updateStudioVoicePackRequest(
			this.studioTransport(),
			packId,
			payload,
			signal,
		);
	}

	synthesizeStudioVoicePack(
		packId: string,
		payload: SynthesizeVoicePackRequest,
		signal?: AbortSignal,
	) {
		return studioPacksApi.synthesizeStudioVoicePackRequest(
			this.studioTransport(),
			packId,
			payload,
			signal,
		);
	}

	uploadStudioVoicePackLineAudio(packId: string, lineId: string, file: File, signal?: AbortSignal) {
		return studioPacksApi.uploadStudioVoicePackLineAudioRequest(
			this.studioTransport(),
			packId,
			lineId,
			file,
			signal,
		);
	}

	deleteStudioVoicePackLineAudio(packId: string, lineId: string, signal?: AbortSignal) {
		return studioPacksApi.deleteStudioVoicePackLineAudioRequest(
			this.studioTransport(),
			packId,
			lineId,
			signal,
		);
	}

	listStudioMinigames(signal?: AbortSignal) {
		return studioMinigameApi.listStudioMinigamesRequest(this.studioTransport(), signal);
	}

	importStudioMinigameZip(
		file: File,
		options?: { id?: string; overwrite?: boolean; signal?: AbortSignal },
	) {
		return studioMinigameApi.importStudioMinigameZipRequest(this.studioTransport(), file, options);
	}

	downloadStudioMinigameTemplateZip(signal?: AbortSignal) {
		return studioMinigameApi.downloadStudioMinigameTemplateZipRequest(
			this.studioTransport(),
			signal,
		);
	}

	updateStudioMinigame(id: string, payload: UpdateMinigameRequest, signal?: AbortSignal) {
		return studioMinigameApi.updateStudioMinigameRequest(
			this.studioTransport(),
			id,
			payload,
			signal,
		);
	}

	deleteStudioMinigame(id: string, signal?: AbortSignal) {
		return studioMinigameApi.deleteStudioMinigameRequest(this.studioTransport(), id, signal);
	}

	uploadStudioMinigameCover(id: string, file: File, signal?: AbortSignal) {
		return studioMinigameApi.uploadStudioMinigameCoverRequest(
			this.studioTransport(),
			id,
			file,
			signal,
		);
	}

	deleteStudioMinigameCover(id: string, signal?: AbortSignal) {
		return studioMinigameApi.deleteStudioMinigameCoverRequest(this.studioTransport(), id, signal);
	}

	getStudioMinigameBindings(id: string, signal?: AbortSignal) {
		return studioMinigameApi.getStudioMinigameBindingsRequest(this.studioTransport(), id, signal);
	}

	saveStudioMinigameBindings(
		id: string,
		payload: UpdateMinigameBindingsRequest,
		signal?: AbortSignal,
	) {
		return studioMinigameApi.saveStudioMinigameBindingsRequest(
			this.studioTransport(),
			id,
			payload,
			signal,
		);
	}

	uploadStudioMinigameOverrideAsset(id: string, slotKey: string, file: File, signal?: AbortSignal) {
		return studioMinigameApi.uploadStudioMinigameOverrideAssetRequest(
			this.studioTransport(),
			id,
			slotKey,
			file,
			signal,
		);
	}

	deleteStudioMinigameOverrideAsset(id: string, slotKey: string, signal?: AbortSignal) {
		return studioMinigameApi.deleteStudioMinigameOverrideAssetRequest(
			this.studioTransport(),
			id,
			slotKey,
			signal,
		);
	}

	updateStudioMinigameOverrideTexts(
		id: string,
		texts: Record<string, string>,
		signal?: AbortSignal,
	) {
		return studioMinigameApi.updateStudioMinigameOverrideTextsRequest(
			this.studioTransport(),
			id,
			texts,
			signal,
		);
	}

	resetStudioMinigameOverrideTexts(id: string, signal?: AbortSignal) {
		return studioMinigameApi.resetStudioMinigameOverrideTextsRequest(
			this.studioTransport(),
			id,
			signal,
		);
	}

	resetStudioMinigameScore(id: string, signal?: AbortSignal) {
		return studioMinigameApi.resetStudioMinigameScoreRequest(this.studioTransport(), id, signal);
	}
}
