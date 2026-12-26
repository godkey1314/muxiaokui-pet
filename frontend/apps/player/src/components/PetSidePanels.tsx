import type {
	CompanionCapabilitiesSnapshot,
	CompanionFeatureLocks,
	MinigameView,
	PetItemView,
	PetStageVisualBounds,
} from "@muxiaokui/shared";
import type { KeyboardEvent } from "react";
import { useShallow } from "zustand/react/shallow";
import {
	PET_INTERACTION_PANEL_WIDTH,
	PET_MENU_WIDTH,
	resolveSideDockedPos,
} from "../constants/petLayout.ts";
import type {
	CompanionPanelSyncActions,
	ShellSettingHandlers,
} from "../hooks/companionPanelHelpers.ts";
import { usePlayerRuntime } from "../runtime/playerRuntime.ts";
import { usePlayerStore } from "../store/usePlayerStore.ts";
import { PetContextMenu } from "./PetContextMenu.tsx";
import { PetInteractionPanel } from "./PetInteractionPanel.tsx";
import { PetMinigameDrawer } from "./PetMinigameDrawer.tsx";

export interface PetSidePanelsProps {
	stageVisualBounds: PetStageVisualBounds;
	effectiveStageOffsetX: number;
	effectiveStageOffsetY: number;
	activeMinigame: MinigameView | null;
	minigameDrawerActive: boolean;
	minigameLandscape: boolean;
	minigameDrawerDims: { width: number; height: number };
	quickPanelRules: Parameters<typeof PetInteractionPanel>[0]["quickPanelRules"];
	headwearItems: PetItemView[];
	equippedHeadItemId: string | null;
	capabilities: CompanionCapabilitiesSnapshot;
	featureLocks: CompanionFeatureLocks;
	isSpeakingOrBusy: boolean;
	onKeyDown: (e: KeyboardEvent<HTMLElement>) => void;
	actions: CompanionPanelSyncActions;
	shellHandlers: ShellSettingHandlers;
}

export function PetSidePanels(p: PetSidePanelsProps) {
	const runtime = usePlayerRuntime();
	const s = usePlayerStore(
		useShallow((st) => ({
			interactionPanel: st.interactionPanel,
			contextMenu: st.contextMenu,
			stageSize: st.stageSize,
			avoidOverlayRect: st.avoidOverlayRect,
			interactionPanelHeight: st.interactionPanelHeight,
			contextMenuHeight: st.contextMenuHeight,
			inventoryOpen: st.inventoryOpen,
			petVoiceCuesEnabled: st.petVoiceCuesEnabled,
			globalMuted: st.globalMuted,
			companionFeatures: st.companionFeatures,
			topmost: st.topmost,
			edgeSnapEnabled: st.edgeSnapEnabled,
			edgePeekEnabled: st.edgePeekEnabled,
			fullscreenFadeEnabled: st.fullscreenFadeEnabled,
			clickThroughLocked: st.clickThroughLocked,
			expressionCount: st.activeLive2D?.expressions?.length ?? 0,
		})),
	);
	const { setField } = runtime.store.getState();

	const dock = (
		w: number,
		h: number,
		opts?: { ignoreAvoidOverlay?: boolean; preferVerticalDock?: boolean },
	) =>
		resolveSideDockedPos({
			stageSize: s.stageSize,
			effectiveStageOffsetX: p.effectiveStageOffsetX,
			effectiveStageOffsetY: p.effectiveStageOffsetY,
			stageVisualBounds: p.stageVisualBounds,
			avoidOverlayRect: s.avoidOverlayRect,
			panelWidth: w,
			panelEstHeight: h,
			...opts,
		});

	const interactionPanelPos = s.interactionPanel
		? dock(PET_INTERACTION_PANEL_WIDTH, s.interactionPanelHeight)
		: null;
	const minigameDrawerPos = p.minigameDrawerActive
		? dock(p.minigameDrawerDims.width, p.minigameDrawerDims.height, {
				ignoreAvoidOverlay: true,
				preferVerticalDock: p.minigameLandscape,
			})
		: null;
	const contextMenuPos = s.contextMenu ? dock(PET_MENU_WIDTH, s.contextMenuHeight) : null;

	return (
		<>
			{s.interactionPanel && interactionPanelPos && (
				<PetInteractionPanel
					panelRef={runtime.dom.interactionPanelRef}
					x={interactionPanelPos.x}
					y={interactionPanelPos.y}
					width={interactionPanelPos.width}
					quickPanelRules={p.quickPanelRules}
					inventoryOpen={s.inventoryOpen}
					headwearItems={p.headwearItems}
					equippedHeadItemId={p.equippedHeadItemId}
					expressionCount={s.expressionCount}
					petVoiceCuesEnabled={s.petVoiceCuesEnabled}
					globalMuted={s.globalMuted}
					onKeyDown={p.onKeyDown}
					onClose={() => setField("interactionPanel", null)}
					onToggleInventory={p.actions.onToggleInventory}
					onTriggerRule={p.actions.onTriggerRule}
					onCycleExpression={p.actions.onCycleExpression}
					onTriggerMotion={p.actions.onTriggerMotion}
					onToggleHeadwear={p.actions.onToggleHeadwear}
					onUnequipHeadwear={p.actions.onUnequipHeadwear}
					onToggleVoiceCues={p.actions.onToggleVoiceCues}
				/>
			)}
			{p.minigameDrawerActive && p.activeMinigame && minigameDrawerPos && (
				<PetMinigameDrawer
					drawerRef={runtime.dom.minigameDrawerRef}
					x={minigameDrawerPos.x}
					y={minigameDrawerPos.y}
					width={minigameDrawerPos.width}
					maxHeight={minigameDrawerPos.height}
					game={p.activeMinigame}
					globalMuted={s.globalMuted}
					onBackToTray={p.actions.onBackToMinigameTray}
					onToggleMute={p.actions.onToggleGlobalMute}
					onClose={p.actions.closeMinigameDrawer}
					onGameEvent={p.actions.onMinigameEvent}
					onReportScore={p.actions.onMinigameReportScore}
					onSaveState={p.actions.onMinigameSaveState}
				/>
			)}
			{s.contextMenu && contextMenuPos && (
				<PetContextMenu
					menuRef={runtime.dom.contextMenuRef}
					isPetShell={runtime.isPetShell}
					pos={contextMenuPos}
					companionFeatures={s.companionFeatures}
					globalMuted={s.globalMuted}
					topmost={s.topmost}
					edgeSnapEnabled={s.edgeSnapEnabled}
					edgePeekEnabled={s.edgePeekEnabled}
					fullscreenFadeEnabled={s.fullscreenFadeEnabled}
					clickThroughLocked={s.clickThroughLocked}
					capabilities={p.capabilities}
					featureLocks={p.featureLocks}
					isSpeakingOrBusy={p.isSpeakingOrBusy}
					onClose={() => setField("contextMenu", null)}
					onKeyDown={p.onKeyDown}
					onToggleAiChat={(next) => {
						if (next) setField("bubbleActive", true);
						void p.actions.onUpdateFeatures({ aiChatEnabled: next });
					}}
					onToggleVoiceSpeak={(next) => {
						if (next && runtime.store.getState().globalMuted) {
							runtime.feedback.showPetToast("已开启对话语音（记得取消右侧静音哦～）", 3200);
						}
						void p.actions.onUpdateFeatures({ voiceSpeakEnabled: next });
					}}
					onToggleVoiceCall={(next) => void p.actions.onSetVoiceCallEnabled(next)}
					onInterruptChat={p.actions.onInterruptChat}
					onChangeTopmost={p.shellHandlers.handleChangeTopmost}
					onChangeEdgeSnap={p.shellHandlers.handleChangeEdgeSnap}
					onChangeEdgePeek={p.shellHandlers.handleChangeEdgePeek}
					onChangeFullscreenFade={p.shellHandlers.handleChangeFullscreenFade}
					onChangeClickThroughLock={p.shellHandlers.handleChangeClickThroughLock}
				/>
			)}
		</>
	);
}
