import type { PetEquipSlot, PetItemView } from "./protocol.ts";

export const PET_EQUIP_SLOTS: readonly PetEquipSlot[] = [
	"head",
	"face",
	"back",
	"left_hand",
	"right_hand",
];

export const MAX_RULE_STEP_EQUIP_ITEMS = 5;

export interface ToggleSlotExclusiveEquipResult {
	nextIds: string[];
	replacedId: string | null;
	limitReached: boolean;
}

export function resolveItemEquipSlot(item?: PetItemView | null): PetEquipSlot | null {
	return item?.equippable?.slot ?? (item?.category === "headwear" ? "head" : null);
}

/**
 * Unifies rule-step equippable item overlay semantics across Studio and Player:
 * keeps all base-equipped items whose slot is not overridden, then appends effective
 * rule override items (if multiple override items share a slot, the later one wins).
 */
export function resolveEffectiveEquippedItems(
	baseEquipped: readonly PetItemView[],
	ruleOverrideItems?: readonly PetItemView[] | null,
): PetItemView[] {
	if (ruleOverrideItems == null || ruleOverrideItems.length === 0) {
		return [...baseEquipped];
	}
	const overrideBySlot = new Map<PetEquipSlot, PetItemView>();
	for (const item of ruleOverrideItems) {
		const slot: PetEquipSlot = item.equippable?.slot ?? "head";
		overrideBySlot.delete(slot);
		overrideBySlot.set(slot, item);
	}
	const overriddenSlots = new Set<PetEquipSlot>(overrideBySlot.keys());
	const effectiveOverrides = Array.from(overrideBySlot.values());
	const overrideIds = new Set(effectiveOverrides.map((item) => item.id));
	const preserved = baseEquipped.filter((item) => {
		const slot: PetEquipSlot = item.equippable?.slot ?? "head";
		return !overriddenSlots.has(slot) && !overrideIds.has(item.id);
	});
	return [...preserved, ...effectiveOverrides];
}

/**
 * Toggles an equippable item ID in a multi-select list with per-slot mutual exclusion:
 * - Already selected -> removes it.
 * - Same `equippable.slot` as an existing selection -> replaces it without hitting `maxSelect`.
 * - New slot -> appends up to `maxSelect`.
 */
export function toggleSlotExclusiveEquipItems(
	prevIds: readonly string[],
	toggledId: string,
	items: readonly PetItemView[],
	maxSelect = MAX_RULE_STEP_EQUIP_ITEMS,
): ToggleSlotExclusiveEquipResult {
	if (prevIds.includes(toggledId)) {
		return {
			nextIds: prevIds.filter((id) => id !== toggledId),
			replacedId: null,
			limitReached: false,
		};
	}
	const itemById = new Map<string, PetItemView>();
	for (const item of items) {
		itemById.set(item.id, item);
	}
	const toggledSlot = resolveItemEquipSlot(itemById.get(toggledId));
	if (toggledSlot !== null) {
		let replacedId: string | null = null;
		const filtered: string[] = [];
		for (const id of prevIds) {
			if (resolveItemEquipSlot(itemById.get(id)) === toggledSlot) {
				if (replacedId === null) {
					replacedId = id;
				}
				continue;
			}
			filtered.push(id);
		}
		if (replacedId !== null) {
			return {
				nextIds: [...filtered, toggledId],
				replacedId,
				limitReached: false,
			};
		}
	}
	if (prevIds.length >= maxSelect) {
		return {
			nextIds: [...prevIds],
			replacedId: null,
			limitReached: true,
		};
	}
	return {
		nextIds: [...prevIds, toggledId],
		replacedId: null,
		limitReached: false,
	};
}
