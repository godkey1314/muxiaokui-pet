import type { InteractiveStepSnapshot, PetConcreteDropZone } from "@muxiaokui/shared";

export interface ItemDragTeaseMoveInput {
	itemCategory: string;
	nearMouth: boolean;
	effectiveZone: PetConcreteDropZone | null;
	farFromPreferred: boolean;
	approachedZone: PetConcreteDropZone | null;
	teasedAfterLastApproach: boolean;
}

export interface ItemDragTeaseMoveResult {
	approachedZone: PetConcreteDropZone | null;
	teasedAfterLastApproach: boolean;
	teaseZoneToEmit: PetConcreteDropZone | null;
}

export interface ItemReleaseActionInput {
	itemCategory: string;
	dropZone: PetConcreteDropZone | null;
	nearMouth: boolean;
	approachedZone: PetConcreteDropZone | null;
	teasedAfterLastApproach: boolean;
}

export type ItemReleaseAction =
	| { kind: "drop"; zone: PetConcreteDropZone }
	| { kind: "tease"; zone: PetConcreteDropZone }
	| { kind: "none" };

/**
 * Advances drag-approach and pull-away tease tracking on pointer move.
 * Food tracks mouth proximity so re-approaching mouth resets the tease latch for continuous teasing.
 */
export function advanceItemDragTeaseState(input: ItemDragTeaseMoveInput): ItemDragTeaseMoveResult {
	let approachedZone = input.approachedZone;
	let teasedAfterLastApproach = input.teasedAfterLastApproach;
	let teaseZoneToEmit: PetConcreteDropZone | null = null;

	if (input.itemCategory === "food") {
		if (input.nearMouth) {
			approachedZone = "mouth";
			teasedAfterLastApproach = false;
		} else if (approachedZone === "mouth" && !teasedAfterLastApproach && input.farFromPreferred) {
			teasedAfterLastApproach = true;
			teaseZoneToEmit = "mouth";
		}
	} else if (input.effectiveZone !== null) {
		approachedZone = input.effectiveZone;
		teasedAfterLastApproach = false;
	} else if (approachedZone !== null && !teasedAfterLastApproach && input.farFromPreferred) {
		teasedAfterLastApproach = true;
		teaseZoneToEmit = approachedZone;
	}

	return {
		approachedZone,
		teasedAfterLastApproach,
		teaseZoneToEmit,
	};
}

/**
 * Computes the highlighted drop zone shown on the drag follower and passed to live drag feedback.
 * Food only highlights `mouth` when `nearMouth` is true, matching actual mouth-only drop eligibility.
 */
export function resolveItemDisplayHitZone(
	itemCategory: string,
	nearMouth: boolean,
	effectiveZone: PetConcreteDropZone | null,
): PetConcreteDropZone | null {
	if (itemCategory === "food") {
		return nearMouth ? "mouth" : null;
	}
	return effectiveZone;
}

/**
 * Decides whether triggering an `item_tease` rule should abort the active drag session
 * and close the inventory tray (only when the rule enters an interactive step such as `cursor_chase`).
 */
export function shouldAbortItemDragOnTease(
	triggered: boolean,
	activeInteractive: InteractiveStepSnapshot | null,
): boolean {
	return triggered && activeInteractive !== null;
}

/**
 * Decides whether releasing a dragged item dispatches `item_drop`, `item_tease`, or nothing.
 * Food drops on `mouth` whenever `nearMouth` or `dropZone === "mouth"`; releasing food elsewhere
 * after approaching mouth dispatches `item_tease` instead of being swallowed as an unmatched `item_drop`.
 */
export function resolveItemReleaseAction(input: ItemReleaseActionInput): ItemReleaseAction {
	if (input.itemCategory === "food") {
		if (input.nearMouth || input.dropZone === "mouth") {
			return { kind: "drop", zone: "mouth" };
		}
		if (input.approachedZone === "mouth" && !input.teasedAfterLastApproach) {
			return { kind: "tease", zone: "mouth" };
		}
		return { kind: "none" };
	}

	if (input.dropZone !== null) {
		return { kind: "drop", zone: input.dropZone };
	}
	if (input.approachedZone !== null && !input.teasedAfterLastApproach) {
		return { kind: "tease", zone: input.approachedZone };
	}
	return { kind: "none" };
}
