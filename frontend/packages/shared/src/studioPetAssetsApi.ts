import type {
	CreateLive2DPerformanceRequest,
	PetAnimationKind,
	PetAnimationPlacement,
	PetAnimationView,
	PetAssetDeleteResponse,
	PetDropZone,
	PetItemCategory,
	PetItemEquippable,
	PetItemListResponse,
	PetItemView,
	PetRuleListResponse,
	PetStageEffect,
	UpdatePetAnimationRequest,
	UpdatePetItemCategoriesRequest,
	UpdatePetItemRequest,
	UpdatePetRulesRequest,
} from "./protocol.ts";
import type { StudioApiTransport } from "./studioPacksLive2dApi.ts";

export interface StudioCreatePetItemMeta {
	id?: string;
	name?: string;
	description?: string;
	category?: PetItemCategory;
	draggable?: boolean;
	preferredZone?: PetDropZone;
	inventoryOrder?: number;
	equippable?: PetItemEquippable;
	enabled?: boolean;
	fps?: number;
}

export interface StudioCreatePetAnimationMeta {
	id?: string;
	name?: string;
	description?: string;
	kind: PetAnimationKind;
	fps?: number;
	loop?: boolean;
	fadeMs?: number;
	placement?: PetAnimationPlacement;
	stageEffect?: PetStageEffect;
	propOverlayIds?: string[];
	mirrorOnMove?: boolean;
}

export function createStudioPetItemRequest(
	transport: StudioApiTransport,
	files: File[],
	meta?: StudioCreatePetItemMeta,
	signal?: AbortSignal,
): Promise<PetItemView> {
	const form = new FormData();
	for (const file of files) {
		form.append("files", file, file.name);
	}
	if (meta?.id && meta.id.trim().length > 0) {
		form.append("id", meta.id.trim());
	}
	if (meta?.name && meta.name.trim().length > 0) {
		form.append("name", meta.name.trim());
	}
	if (meta?.description && meta.description.trim().length > 0) {
		form.append("description", meta.description.trim());
	}
	if (meta?.category) {
		form.append("category", meta.category);
	}
	if (meta?.draggable != null) {
		form.append("draggable", String(meta.draggable));
	}
	if (meta?.preferredZone) {
		form.append("preferredZone", meta.preferredZone);
	}
	if (meta?.inventoryOrder != null && Number.isFinite(meta.inventoryOrder)) {
		form.append("inventoryOrder", String(Math.round(meta.inventoryOrder)));
	}
	if (meta?.equippable != null) {
		form.append("equippable", JSON.stringify(meta.equippable));
	}
	if (meta?.enabled != null) {
		form.append("enabled", String(meta.enabled));
	}
	if (meta?.fps != null && Number.isFinite(meta.fps)) {
		form.append("fps", String(meta.fps));
	}
	return transport.request<PetItemView>(transport.withPetModelQuery("/api/studio/pet/items"), {
		method: "POST",
		body: form,
		signal,
	});
}

export function updateStudioPetItemRequest(
	transport: StudioApiTransport,
	id: string,
	payload: UpdatePetItemRequest,
	signal?: AbortSignal,
): Promise<PetItemView> {
	return transport.request<PetItemView>(
		transport.withPetModelQuery(`/api/studio/pet/items/${encodeURIComponent(id)}`),
		{ method: "PUT", body: JSON.stringify(payload), signal },
	);
}

export function replaceStudioPetItemFramesRequest(
	transport: StudioApiTransport,
	id: string,
	files: File[],
	signal?: AbortSignal,
): Promise<PetItemView> {
	const form = new FormData();
	for (const file of files) {
		form.append("files", file, file.name);
	}
	return transport.request<PetItemView>(
		transport.withPetModelQuery(`/api/studio/pet/items/${encodeURIComponent(id)}/frames`),
		{ method: "PUT", body: form, signal },
	);
}

export function deleteStudioPetItemRequest(
	transport: StudioApiTransport,
	id: string,
	signal?: AbortSignal,
): Promise<PetAssetDeleteResponse> {
	return transport.request<PetAssetDeleteResponse>(
		transport.withPetModelQuery(`/api/studio/pet/items/${encodeURIComponent(id)}`),
		{ method: "DELETE", signal },
	);
}

export function updateStudioPetItemCategoriesRequest(
	transport: StudioApiTransport,
	payload: UpdatePetItemCategoriesRequest,
	signal?: AbortSignal,
): Promise<PetItemListResponse> {
	return transport.request<PetItemListResponse>(
		transport.withPetModelQuery("/api/studio/pet/item-categories"),
		{ method: "PUT", body: JSON.stringify(payload), signal },
	);
}

export function createStudioLive2DPerformanceRequest(
	transport: StudioApiTransport,
	payload: CreateLive2DPerformanceRequest,
	signal?: AbortSignal,
): Promise<PetAnimationView> {
	return transport.request<PetAnimationView>(
		transport.withPetModelQuery("/api/studio/pet/animations"),
		{ method: "POST", body: JSON.stringify(payload), signal },
	);
}

export function createStudioPetAnimationRequest(
	transport: StudioApiTransport,
	files: File[],
	meta: StudioCreatePetAnimationMeta,
	signal?: AbortSignal,
): Promise<PetAnimationView> {
	const form = new FormData();
	for (const file of files) {
		form.append("files", file, file.name);
	}
	if (meta.id && meta.id.trim().length > 0) {
		form.append("id", meta.id.trim());
	}
	if (meta.name && meta.name.trim().length > 0) {
		form.append("name", meta.name.trim());
	}
	if (meta.description && meta.description.trim().length > 0) {
		form.append("description", meta.description.trim());
	}
	form.append("kind", meta.kind);
	if (meta.fps != null && Number.isFinite(meta.fps)) {
		form.append("fps", String(meta.fps));
	}
	if (meta.loop != null) {
		form.append("loop", String(meta.loop));
	}
	if (meta.fadeMs != null && Number.isFinite(meta.fadeMs)) {
		form.append("fadeMs", String(Math.round(meta.fadeMs)));
	}
	if (meta.placement != null) {
		form.append("placement", JSON.stringify(meta.placement));
	}
	if (meta.stageEffect != null) {
		form.append("stageEffect", meta.stageEffect);
	}
	if (meta.propOverlayIds != null) {
		form.append("propOverlayIds", JSON.stringify(meta.propOverlayIds));
	}
	if (meta.mirrorOnMove != null) {
		form.append("mirrorOnMove", String(meta.mirrorOnMove));
	}
	return transport.request<PetAnimationView>(
		transport.withPetModelQuery("/api/studio/pet/animations"),
		{ method: "POST", body: form, signal },
	);
}

export function updateStudioPetAnimationRequest(
	transport: StudioApiTransport,
	id: string,
	payload: UpdatePetAnimationRequest,
	signal?: AbortSignal,
): Promise<PetAnimationView> {
	return transport.request<PetAnimationView>(
		transport.withPetModelQuery(`/api/studio/pet/animations/${encodeURIComponent(id)}`),
		{ method: "PUT", body: JSON.stringify(payload), signal },
	);
}

export function replaceStudioPetAnimationFramesRequest(
	transport: StudioApiTransport,
	id: string,
	files: File[],
	signal?: AbortSignal,
): Promise<PetAnimationView> {
	const form = new FormData();
	for (const file of files) {
		form.append("files", file, file.name);
	}
	return transport.request<PetAnimationView>(
		transport.withPetModelQuery(`/api/studio/pet/animations/${encodeURIComponent(id)}/frames`),
		{ method: "PUT", body: form, signal },
	);
}

export function deleteStudioPetAnimationRequest(
	transport: StudioApiTransport,
	id: string,
	signal?: AbortSignal,
): Promise<PetAssetDeleteResponse> {
	return transport.request<PetAssetDeleteResponse>(
		transport.withPetModelQuery(`/api/studio/pet/animations/${encodeURIComponent(id)}`),
		{ method: "DELETE", signal },
	);
}

export function updateStudioPetRulesRequest(
	transport: StudioApiTransport,
	payload: UpdatePetRulesRequest,
	signal?: AbortSignal,
): Promise<PetRuleListResponse> {
	return transport.request<PetRuleListResponse>(
		transport.withPetModelQuery("/api/studio/pet/rules"),
		{ method: "PUT", body: JSON.stringify(payload), signal },
	);
}

export function resetStudioPetRulesRequest(
	transport: StudioApiTransport,
	signal?: AbortSignal,
): Promise<PetRuleListResponse> {
	return transport.request<PetRuleListResponse>(
		transport.withPetModelQuery("/api/studio/pet/rules/reset"),
		{ method: "POST", signal },
	);
}
