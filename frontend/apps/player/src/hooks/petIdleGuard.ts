import type { PetEdgeDockState } from "../bridge/desktopBridge.ts";

export interface IdleIntervalGuardInput {
	hasActiveExecution: boolean;
	externalLocked: boolean;
	conversationBusy: boolean;
	inventoryOpen: boolean;
	minigameTrayOpen: boolean;
	itemDragging: boolean;
	minigameOpen: boolean;
	petEdgeState: PetEdgeDockState;
}

export function shouldSuppressIdleInterval(input: IdleIntervalGuardInput): boolean {
	return (
		input.hasActiveExecution ||
		input.externalLocked ||
		input.conversationBusy ||
		input.inventoryOpen ||
		input.minigameTrayOpen ||
		input.itemDragging ||
		input.minigameOpen ||
		input.petEdgeState === "peek_left" ||
		input.petEdgeState === "peek_right"
	);
}
