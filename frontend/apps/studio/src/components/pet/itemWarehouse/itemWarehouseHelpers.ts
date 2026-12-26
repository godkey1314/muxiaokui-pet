import {
	DEFAULT_PET_ITEM_ANCHOR,
	PET_ANIMATION_FPS_MAX,
	PET_ANIMATION_FPS_MIN,
	PET_EQUIP_SLOTS,
	type PetDropZone,
	type PetEquipSlot,
	type PetItemAnchor,
	type PetItemCategory,
	type PetItemCategorySpec,
	type PetItemView,
	type StudioApiClient,
	isValidItemCategorySlug,
	normalizePetItemAnchor,
} from "@muxiaokui/shared";
import type { CSSProperties } from "react";
import { EQUIP_SLOT_LABELS } from "../ruleTemplates.ts";

export type ItemCategoryFilter = "all" | PetItemCategory;

export const ITEM_MAX_FRAMES = 32;

export const ITEM_ZONE_OPTIONS: readonly { value: PetDropZone; label: string }[] = [
	{ value: "head", label: "头顶区域" },
	{ value: "mouth", label: "嘴边区域" },
	{ value: "body", label: "身体区域" },
	{ value: "any", label: "全身任意位置" },
];

export const ITEM_EQUIP_SLOT_OPTIONS: readonly { value: PetEquipSlot; label: string }[] =
	PET_EQUIP_SLOTS.map((value) => ({ value, label: EQUIP_SLOT_LABELS[value] }));

export const ITEM_THUMB_CHECKERBOARD_STYLE: CSSProperties = {
	backgroundColor: "#d6d3cb",
	backgroundImage:
		"linear-gradient(45deg, #b8b4aa 25%, transparent 25%), linear-gradient(-45deg, #b8b4aa 25%, transparent 25%), linear-gradient(45deg, transparent 75%, #b8b4aa 75%), linear-gradient(-45deg, transparent 75%, #b8b4aa 75%)",
	backgroundSize: "12px 12px",
	backgroundPosition: "0 0, 0 6px, 6px -6px, -6px 0",
};

export interface ItemEditDraft {
	name: string;
	description: string;
	category: PetItemCategory;
	enabled: boolean;
	draggable: boolean;
	preferredZone: PetDropZone;
	inventoryOrder: number;
	fps: number;
	equippableEnabled: boolean;
	equipSlot: PetEquipSlot;
	anchor: PetItemAnchor;
}

export const INITIAL_ITEM_EDIT_DRAFT: ItemEditDraft = {
	name: "",
	description: "",
	category: "headwear",
	enabled: true,
	draggable: true,
	preferredZone: "head",
	inventoryOrder: 100,
	fps: 8,
	equippableEnabled: false,
	equipSlot: "head",
	anchor: { ...DEFAULT_PET_ITEM_ANCHOR },
};

export function createItemEditDraft(item: PetItemView): ItemEditDraft {
	return {
		name: item.name,
		description: item.description,
		category: item.category,
		enabled: item.enabled,
		draggable: item.draggable,
		preferredZone: item.preferredZone,
		inventoryOrder: item.inventoryOrder,
		fps: Math.max(PET_ANIMATION_FPS_MIN, Math.min(PET_ANIMATION_FPS_MAX, item.fps || 8)),
		equippableEnabled: Boolean(item.equippable),
		equipSlot: item.equippable?.slot ?? "head",
		anchor: normalizePetItemAnchor(item.equippable?.anchor ?? DEFAULT_PET_ITEM_ANCHOR),
	};
}

export function isItemDraftDirty(selected: PetItemView | null, draft: ItemEditDraft): boolean {
	if (!selected) return false;
	const hadEquippable = Boolean(selected.equippable);
	const savedAnchor = normalizePetItemAnchor(
		selected.equippable?.anchor ?? DEFAULT_PET_ITEM_ANCHOR,
	);
	const equipChanged =
		draft.equippableEnabled !== hadEquippable ||
		(draft.equippableEnabled &&
			(draft.equipSlot !== (selected.equippable?.slot ?? "head") ||
				!anchorEquals(draft.anchor, savedAnchor)));

	return (
		draft.name.trim() !== selected.name ||
		draft.description.trim() !== selected.description ||
		draft.category !== selected.category ||
		draft.enabled !== selected.enabled ||
		draft.draggable !== selected.draggable ||
		draft.preferredZone !== selected.preferredZone ||
		Math.round(draft.inventoryOrder) !== Math.round(selected.inventoryOrder) ||
		Math.abs(draft.fps - (selected.fps || 8)) > 0.01 ||
		equipChanged
	);
}

export function buildItemUpdatePayload(
	draft: ItemEditDraft,
	trimmedName: string,
): Parameters<StudioApiClient["updateStudioPetItem"]>[1] {
	return {
		name: trimmedName,
		description: draft.description.trim(),
		category: draft.category,
		enabled: draft.enabled,
		draggable: draft.draggable,
		preferredZone: draft.preferredZone,
		inventoryOrder: Math.round(draft.inventoryOrder),
		fps: Math.max(PET_ANIMATION_FPS_MIN, Math.min(PET_ANIMATION_FPS_MAX, draft.fps)),
		...(draft.equippableEnabled
			? {
					equippable: {
						slot: draft.equipSlot,
						anchor: normalizePetItemAnchor(draft.anchor),
					},
				}
			: { clearEquippable: true }),
	};
}

export function generateCategorySlug(
	label: string,
	existing: readonly PetItemCategorySpec[],
): string {
	const existingIds = new Set(existing.map((c) => c.id.toLowerCase()));
	const ascii = label
		.trim()
		.toLowerCase()
		.replace(/[^a-z0-9_-]+/g, "_")
		.replace(/^[^a-z0-9]+/, "")
		.slice(0, 24);
	if (ascii && isValidItemCategorySlug(ascii) && !existingIds.has(ascii)) {
		return ascii;
	}
	for (let i = 1; i <= 99; i++) {
		const candidate = `cat_${i}`;
		if (!existingIds.has(candidate)) {
			return candidate;
		}
	}
	return `cat_${Date.now().toString(36).slice(-6)}`;
}

export function defaultZoneForCategory(category: PetItemCategory): PetDropZone {
	switch (category) {
		case "headwear":
			return "head";
		case "food":
			return "mouth";
		case "toy":
			return "body";
		default:
			return "any";
	}
}

export function sortItemFilesByName(files: readonly File[]): File[] {
	return [...files].sort((a, b) =>
		a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: "base" }),
	);
}

export function isSupportedItemImageFile(file: File): boolean {
	const lower = file.name.toLowerCase();
	return lower.endsWith(".png") || lower.endsWith(".webp") || lower.endsWith(".gif");
}

export function validateItemImageFiles(
	fileList: FileList | null,
	maxFramesText: string,
): { files: File[] } | { error: string } | null {
	if (!fileList || fileList.length === 0) {
		return null;
	}
	const incoming = Array.from(fileList);
	const invalid = incoming.find((f) => !isSupportedItemImageFile(f));
	if (invalid) {
		return { error: `文件「${invalid.name}」格式不支持，仅支持 PNG / WebP / GIF` };
	}
	const sorted = sortItemFilesByName(incoming);
	if (sorted.length > ITEM_MAX_FRAMES) {
		return { error: maxFramesText };
	}
	return { files: sorted };
}

export function anchorEquals(a: PetItemAnchor, b: PetItemAnchor): boolean {
	return (
		Math.abs(a.offsetX - b.offsetX) < 0.001 &&
		Math.abs(a.offsetY - b.offsetY) < 0.001 &&
		Math.abs(a.scale - b.scale) < 0.001 &&
		Math.abs(a.rotation - b.rotation) < 0.01
	);
}

export function totalItemBytes(item: PetItemView): number {
	return item.frames.reduce((acc, f) => acc + (f.sizeBytes || 0), 0);
}
