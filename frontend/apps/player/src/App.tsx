import { useCallback, useEffect, useState } from "react";
import { useShallow } from "zustand/react/shallow";
import { ModelHubRail } from "./components/ModelHubRail.tsx";
import { PetChatComposer } from "./components/PetChatComposer.tsx";
import { PetComicBubble } from "./components/PetComicBubble.tsx";
import { PetControlsRail } from "./components/PetControlsRail.tsx";
import { PetSidePanels } from "./components/PetSidePanels.tsx";
import {
	ConnectedPetBrowserChaseCursor,
	ConnectedPetInventoryTray,
	ConnectedPetMinigameTray,
	PetStageViewport,
} from "./components/PetStageViewport.tsx";
import { PetTopBanner } from "./components/PetTopBanner.tsx";
import { PET_INTERACTION_PANEL_WIDTH, PET_MENU_WIDTH } from "./constants/petLayout.ts";
import type { CompanionPanelSyncActions } from "./hooks/companionPanelHelpers.ts";
import { useCompanionChatActions } from "./hooks/useCompanionChatActions.ts";
import { useCompanionChatStream } from "./hooks/useCompanionChatStream.ts";
import { useCompanionFeatures } from "./hooks/useCompanionFeatures.ts";
import { useCompanionPanelSync } from "./hooks/useCompanionPanelSync.ts";
import { useDesktopPhysicsBridge } from "./hooks/useDesktopPhysicsBridge.ts";
import { useLive2DStage } from "./hooks/useLive2DStage.ts";
import { useMinigames } from "./hooks/useMinigames.ts";
import { usePetAssetsSync } from "./hooks/usePetAssetsSync.ts";
import { usePetChromeLayout } from "./hooks/usePetChromeLayout.ts";
import { usePetGestureTriggers } from "./hooks/usePetGestureTriggers.ts";
import { usePetHitRectsSync } from "./hooks/usePetHitRectsSync.ts";
import { usePetPointerInteraction } from "./hooks/usePetPointerInteraction.ts";
import { usePetRuleRuntime } from "./hooks/usePetRuleRuntime.ts";
import { useRuntimeEnv } from "./hooks/useRuntimeEnv.ts";
import { useVoiceCallSession } from "./hooks/useVoiceCallSession.ts";
import {
	type PlayerRuntime,
	PlayerRuntimeContext,
	createPlayerRuntime,
} from "./runtime/playerRuntime.ts";
import { PlayerStoreContext, usePlayerStore } from "./store/usePlayerStore.ts";

export function App() {
	const [runtime] = useState(() => createPlayerRuntime());
	return (
		<PlayerStoreContext.Provider value={runtime.store}>
			<PlayerRuntimeContext.Provider value={runtime}>
				<PlayerAppShell runtime={runtime} />
			</PlayerRuntimeContext.Provider>
		</PlayerStoreContext.Provider>
	);
}

function PlayerAppShell({ runtime }: { runtime: PlayerRuntime }) {
	const s = usePlayerStore(
		useShallow((st) => ({
			stageSize: st.stageSize,
			stageOrigin: st.stageOrigin,
			avoidOverlayRect: st.avoidOverlayRect,
			useMirror: st.useMirror,
			railPanelOpen: st.railPanelOpen,
			railCloseSignal: st.railCloseSignal,
			minigameOpen: st.minigameOpen,
			minigameTrayOpen: st.minigameTrayOpen,
			requestedRailPanel: st.requestedRailPanel,
			modelsRefreshKey: st.modelsRefreshKey,
			companionFeatures: st.companionFeatures,
			autoplayBlocked: st.stageMedia.autoplayBlocked,
			inventoryOpen: st.inventoryOpen,
			dshStatus: st.dshStatus,
			generating: st.generating,
			env: st.env,
			envChecking: st.envChecking,
			bootstrap: st.bootstrap,
			bootstrapBusy: st.bootstrapBusy,
			runtimeError: st.runtimeError,
			globalMuted: st.globalMuted,
			petVoiceCuesEnabled: st.petVoiceCuesEnabled,
		})),
	);
	const { setField, patch } = runtime.store.getState();

	useEffect(() => {
		runtime.feedback.mount();
		runtime.featureWriter.mount();
		return () => {
			runtime.featureWriter.dispose();
			runtime.feedback.dispose();
		};
	}, [runtime]);

	useEffect(() => {
		runtime.feedback.setMuted(s.globalMuted);
	}, [runtime, s.globalMuted]);

	useEffect(() => {
		runtime.feedback.setVoiceCuesEnabled(s.petVoiceCuesEnabled);
	}, [runtime, s.petVoiceCuesEnabled]);

	const envApi = useRuntimeEnv(runtime);
	const featuresApi = useCompanionFeatures(runtime, {
		ensureAdvancedEnvChecked: envApi.ensureAdvancedEnvChecked,
		refreshSensorySnapshot: envApi.refreshSensorySnapshot,
	});
	const chatStreamApi = useCompanionChatStream(runtime, {
		anyChatWsEnabled: featuresApi.anyChatWsEnabled,
		voiceSpeakCanUse: featuresApi.capabilities.voiceSpeak.canUse,
		voiceSpeakEnabled: s.companionFeatures.voiceSpeakEnabled,
		applyDshStatus: featuresApi.applyDshStatus,
	});
	const chatActionsApi = useCompanionChatActions(runtime, {
		canShowChatBar: featuresApi.canShowChatBar,
		activeOnboardingHint: featuresApi.activeOnboardingHint,
		ensureAdvancedEnvChecked: envApi.ensureAdvancedEnvChecked,
	});
	const voiceCallApi = useVoiceCallSession(runtime, {
		voiceCallCanUse: featuresApi.capabilities.voiceCall.canUse,
		suppressMicSilenceAlert: featuresApi.suppressMicSilenceAlert,
		cancelActiveTranscribe: chatActionsApi.cancelActiveTranscribe,
		sendChatText: chatActionsApi.sendChatText,
		interruptAll: chatActionsApi.handleInterruptChat,
	});
	const stageApi = useLive2DStage(runtime, {
		micActive: featuresApi.micActive,
		suppressMicSilenceAlert: featuresApi.suppressMicSilenceAlert,
		isPreparing: featuresApi.isPreparing,
	});
	const minigamesApi = useMinigames(runtime);
	const assetsApi = usePetAssetsSync(runtime, {
		shouldSyncRuntimeState: envApi.shouldSyncRuntimeState,
		syncRuntimeFromEvent: envApi.syncRuntimeFromEvent,
		applyDshStatus: featuresApi.applyDshStatus,
		scheduleCompanionStateSync: featuresApi.scheduleCompanionStateSync,
		refreshMinigames: minigamesApi.refreshMinigames,
		closeMinigameDrawer: minigamesApi.closeMinigameDrawer,
	});
	const activeMinigame = minigamesApi.activeMinigame;
	const minigameDrawerActive = s.minigameOpen && activeMinigame !== null;
	const minigameLandscape =
		minigameDrawerActive && activeMinigame.frame.orientation === "landscape";

	const physicsApi = useDesktopPhysicsBridge(runtime, {
		measureModelBoundsInStage: stageApi.measureModelBoundsInStage,
	});
	const ruleApi = usePetRuleRuntime(runtime, {
		isConversationBusy: stageApi.isConversationBusy,
		minigameDrawerActive,
		closeMinigameDrawer: minigamesApi.closeMinigameDrawer,
	});
	usePetGestureTriggers(runtime, {
		activeInteractive: ruleApi.activeInteractive,
		activeInteractiveStepKey: ruleApi.activeInteractiveStepKey,
		activeInteractiveConfig: ruleApi.activeInteractiveConfig,
		resolveHeadCenterClientPoint: physicsApi.resolveHeadCenterClientPoint,
	});

	const layout = usePetChromeLayout(runtime, {
		anyAdvancedEnabled: featuresApi.anyAdvancedEnabled,
		anyChatWsEnabled: featuresApi.anyChatWsEnabled,
		anyVoiceFeatureEnabled: featuresApi.anyVoiceFeatureEnabled,
		canShowChatBar: featuresApi.canShowChatBar,
		chatBootstrapBlocking: featuresApi.chatBootstrapBlocking,
		showBootstrapBanner: featuresApi.showBootstrapBanner,
		topBannerVisible: featuresApi.topBannerVisible,
		activeOnboardingHint: featuresApi.activeOnboardingHint,
		activeNeedsBrainSetup: featuresApi.activeNeedsBrainSetup,
		effectiveVoiceState: featuresApi.capabilities.effectiveVoiceState,
		effectiveVoiceError: featuresApi.capabilities.effectiveVoiceError,
		aiChatLocked: featuresApi.featureLocks.aiChat.locked,
		voiceSpeakLocked: featuresApi.featureLocks.voiceSpeak.locked,
		voiceCallLocked: featuresApi.featureLocks.voiceCall.locked,
		micActive: featuresApi.micActive,
		suppressMicSilenceAlert: featuresApi.suppressMicSilenceAlert,
		minigameDrawerActive,
		activeRuleExec: ruleApi.activeRuleExec,
		activeStepResolution: ruleApi.activeStepResolution,
		activeInteractive: ruleApi.activeInteractive,
		hasActiveInteractive: ruleApi.hasActiveInteractive,
		activeStageEffect: ruleApi.activeStageEffect,
		equippedItemsCount: ruleApi.equippedItems.length,
	});

	const handleInterruptQuiet = useCallback(() => {
		void chatActionsApi.handleInterruptChat({ stopCall: false, quietHint: true });
	}, [chatActionsApi]);

	const panelActions: CompanionPanelSyncActions = {
		closeMinigameDrawer: minigamesApi.closeMinigameDrawer,
		onUpdateFeatures: featuresApi.handleUpdateFeatures,
		onSetVoiceCallEnabled: voiceCallApi.handleSetVoiceCallEnabled,
		onInterruptChat: handleInterruptQuiet,
		onToggleInventory: ruleApi.handleToggleInventory,
		onTriggerRule: ruleApi.handleTriggerRule,
		onCycleExpression: stageApi.handleCycleExpression,
		onTriggerMotion: stageApi.handleTriggerMotion,
		onToggleHeadwear: ruleApi.handleToggleEquipItem,
		onUnequipHeadwear: ruleApi.handleUnequipHead,
		onToggleVoiceCues: chatActionsApi.handleToggleVoiceCues,
		onToggleGlobalMute: chatActionsApi.handleToggleGlobalMute,
		onBackToMinigameTray: minigamesApi.handleBackToMinigameTray,
		onMinigameEvent: minigamesApi.handleMinigameEvent,
		onMinigameReportScore: minigamesApi.handleMinigameReportScore,
		onMinigameSaveState: minigamesApi.handleMinigameSaveState,
		onDshStatusSync: assetsApi.handleDshStatusSync,
		onRepairRuntime: envApi.handleRepairRuntime,
		onCancelRuntimeBootstrap: envApi.handleCancelRuntimeBootstrap,
		onModelsDirChanged: assetsApi.handleModelsDirChanged,
		onRefreshEnv: envApi.refreshEnvSilent,
		onClearRequestedPanel: assetsApi.handleClearRequestedPanel,
		onBrainReadinessChange: assetsApi.handleBrainReadinessChange,
		onSensoryStateChange: assetsApi.handleSensoryStateChange,
	};
	const overlayKey = `${s.stageSize.width}x${s.stageSize.height}:${layout.chromeLayout.bubbleAnchorMode}:${layout.chromeLayout.bubbleBottomPx}:${layout.chromeLayout.bubbleCenterXPx}`;
	const panelSyncApi = useCompanionPanelSync(runtime, {
		activeMinigame,
		minigameDrawerActive,
		minigameLandscape,
		overlayKey,
		topBannerVisible: featuresApi.topBannerVisible,
		effectiveBubbleVisible: layout.effectiveBubbleVisible,
		inventoryOpen: s.inventoryOpen,
		minigameTrayOpen: s.minigameTrayOpen,
		hasActiveInteractive: ruleApi.hasActiveInteractive,
		stageSizeWidth: s.stageSize.width,
		stageSizeHeight: s.stageSize.height,
		stageVisualBounds: layout.chromeLayout.stageVisualBounds,
		capabilities: featuresApi.capabilities,
		featureLocks: featuresApi.featureLocks,
		isSpeakingOrBusy: featuresApi.isSpeakingOrBusy,
		allRuntimesReady: featuresApi.allRuntimesReady,
		quickPanelRules: ruleApi.quickPanelRules,
		headwearItems: ruleApi.headwearItems,
		equippedHeadItemId: ruleApi.equippedHeadItemId,
		actions: panelActions,
	});
	usePetHitRectsSync(runtime, {
		minigameDrawerActive,
		topBannerVisible: featuresApi.topBannerVisible,
		effectiveBubbleVisible: layout.effectiveBubbleVisible,
		chatBarVisible: layout.chatBarVisible,
		controlsVisible: layout.controlsVisible,
		hasActiveInteractive: ruleApi.hasActiveInteractive,
		chromeLayout: layout.chromeLayout,
	});
	const pointerApi = usePetPointerInteraction(runtime, {
		anyAdvancedEnabled: featuresApi.anyAdvancedEnabled,
		isSpeakingOrBusy: featuresApi.isSpeakingOrBusy,
		micActive: featuresApi.micActive,
		activeOnboardingHint: featuresApi.activeOnboardingHint,
		closeMinigameDrawer: minigamesApi.closeMinigameDrawer,
	});

	const handlePoseCanvasFadeChange = useCallback(
		(hidden: boolean, fadeMs: number) => setField("poseCanvasFade", { hidden, fadeMs }),
		[setField],
	);
	const effectiveStageOffsetX = runtime.isPetShell ? 0 : s.stageOrigin.left;
	const effectiveStageOffsetY = runtime.isPetShell ? 0 : s.stageOrigin.top;

	const topBannerNode = featuresApi.topBannerVisible ? (
		<PetTopBanner
			showWsExhaustedBanner={featuresApi.showWsExhaustedBanner}
			showBootstrapBanner={featuresApi.showBootstrapBanner}
			showRuntimeErrorBanner={featuresApi.showRuntimeErrorBanner}
			bootstrapBannerLabel={featuresApi.bootstrapBannerLabel}
			bootstrapPercent={featuresApi.bootstrapPercent}
			onRetryRuntime={(mirror) => void envApi.handleRepairRuntime(mirror)}
		/>
	) : null;

	const comicBubbleNode = layout.effectiveBubbleVisible ? (
		<PetComicBubble
			bubbleRef={runtime.dom.bubbleRef}
			compact={layout.chromeLayout.compact}
			presentation={layout.bubblePresentation}
			ruleBubbleText={layout.activeRuleBubbleText}
			ruleQuickAction={layout.activeRuleQuickAction}
			isSpeakingOrBusy={featuresApi.isSpeakingOrBusy}
			activeOnboardingHint={featuresApi.activeOnboardingHint}
			activeNeedsBrainSetup={featuresApi.activeNeedsBrainSetup}
			activeBubbleError={layout.activeBubbleError}
			generating={s.generating}
			bootstrapBusy={s.bootstrapBusy}
			autoplayBlocked={s.autoplayBlocked}
			onClose={() => {
				const showingAi =
					s.generating ||
					layout.bubblePresentation.showThinkingPulse ||
					featuresApi.isSpeakingOrBusy;
				if (
					layout.hasRuleBubble &&
					!showingAi &&
					!featuresApi.activeOnboardingHint &&
					!featuresApi.activeNeedsBrainSetup
				) {
					runtime.feedback.resetActivePetPerformance();
				}
				runtime.engines.stageMedia?.clearError();
				patch({
					chatError: null,
					voiceNotice: null,
					needsBrainSetup: false,
					onboardingNotice: null,
					bubbleActive: false,
				});
			}}
			onInterrupt={handleInterruptQuiet}
			onRepairRuntime={() => {
				const scope = runtime.store.getState().onboardingNotice?.scope ?? undefined;
				setField("onboardingNotice", null);
				void envApi.handleRepairRuntime(s.useMirror, scope);
			}}
			onDismissOnboarding={() => patch({ onboardingNotice: null, bubbleActive: false })}
			onDismissBrainSetup={() => patch({ needsBrainSetup: false, bubbleActive: false })}
			onOpenBrainSetup={() => setField("requestedRailPanel", "brain")}
			onUnlockAudio={chatActionsApi.handleUnlockAudio}
			onQuickAction={ruleApi.handleQuickAction}
		/>
	) : null;

	const controlsRailNode = (
		<PetControlsRail
			controlsVisible={layout.controlsVisible}
			chromeLayout={layout.chromeLayout}
			activeHudAlertPrompt={ruleApi.activeHudAlertPrompt}
			capabilities={featuresApi.capabilities}
			featureLocks={featuresApi.featureLocks}
			canShowChatBar={featuresApi.canShowChatBar}
			chatBarVisible={layout.chatBarVisible}
			micActive={featuresApi.micActive}
			onToggleInteractionPanel={(rect, preferRight) => {
				runtime.interaction.lastInteractionAt = Date.now();
				if (runtime.store.getState().interactionPanel) {
					setField("interactionPanel", null);
					return;
				}
				pointerApi.openInteractionPanelAt(
					preferRight ? rect.right + 8 : rect.left - PET_INTERACTION_PANEL_WIDTH - 8,
					rect.top,
				);
			}}
			onToggleMinigameTray={minigamesApi.handleToggleMinigameTray}
			onOpenOrToggleChat={chatActionsApi.handleOpenOrToggleChat}
			onSetVoiceCallEnabled={(next) => void voiceCallApi.handleSetVoiceCallEnabled(next)}
			onToggleGlobalMute={chatActionsApi.handleToggleGlobalMute}
			onToggleContextMenu={(rect, preferRight) => {
				if (runtime.store.getState().contextMenu) {
					setField("contextMenu", null);
					return;
				}
				pointerApi.openContextMenuAt(
					preferRight ? rect.right + 8 : rect.left - PET_MENU_WIDTH - 8,
					rect.top,
				);
			}}
			modelHubNode={
				<ModelHubRail
					api={runtime.api}
					renderMode={runtime.isPetShell ? "orb_only" : "inline"}
					externalOpen={runtime.isPetShell ? s.railPanelOpen : undefined}
					features={s.companionFeatures}
					capabilities={featuresApi.capabilities}
					onToggleFeature={featuresApi.handleToggleFeatureForRail}
					dshStatus={s.dshStatus}
					onDshStatusSync={assetsApi.handleDshStatusSync}
					isPetShell={runtime.isPetShell}
					stageOffsetX={effectiveStageOffsetX}
					stageOffsetY={effectiveStageOffsetY}
					stageSize={s.stageSize}
					stageVisualBounds={layout.chromeLayout.stageVisualBounds}
					avoidOverlayRect={s.avoidOverlayRect}
					panelRef={runtime.dom.modelHubCardRef}
					useMirror={s.useMirror}
					onChangeUseMirror={(next) => setField("useMirror", next)}
					env={s.env}
					envChecking={s.envChecking}
					bootstrap={s.bootstrap}
					bootstrapBusy={s.bootstrapBusy}
					runtimeError={s.runtimeError}
					onRepairRuntime={(mirror) => envApi.handleRepairRuntime(mirror, "all")}
					onCancelRuntimeBootstrap={envApi.handleCancelRuntimeBootstrap}
					onModelsDirChanged={assetsApi.handleModelsDirChanged}
					allRuntimesReady={featuresApi.allRuntimesReady}
					requestedPanel={s.requestedRailPanel}
					onClearRequestedPanel={assetsApi.handleClearRequestedPanel}
					closeSignal={s.railCloseSignal}
					modelsRefreshKey={s.modelsRefreshKey}
					onRefreshEnv={envApi.refreshEnvSilent}
					onBrainReadinessChange={assetsApi.handleBrainReadinessChange}
					onSensoryStateChange={assetsApi.handleSensoryStateChange}
					onPanelOpenChange={assetsApi.handleRailPanelOpenChange}
					orbSizePx={layout.chromeLayout.orbSizePx}
				/>
			}
		/>
	);

	return (
		<main
			className={
				runtime.isPetShell
					? "relative h-screen w-screen overflow-hidden bg-transparent"
					: "pet-browser-backdrop flex h-screen w-screen items-center justify-center overflow-hidden"
			}
		>
			<div
				className={
					runtime.isPetShell
						? "relative h-full w-full"
						: "relative h-[min(640px,100vh)] w-[min(460px,100vw)]"
				}
			>
				<PetStageViewport
					companionPetState={stageApi.companionPetState}
					chromeLayout={layout.chromeLayout}
					isEdgePeeking={layout.isEdgePeeking}
					peekStageTiltClass={layout.peekStageTiltClass}
					stageEffectClass={layout.stageEffectClass}
					live2dCanvasOpacity={layout.live2dCanvasOpacity}
					equippedItems={ruleApi.equippedItems}
					effectiveStagePose={layout.effectiveStagePose}
					activeStepFallbackProps={ruleApi.activeStepFallbackProps}
					activeInteractive={ruleApi.activeInteractive}
					userCapsuleText={layout.userCapsuleText}
					userCapsuleLiveStatus={layout.userCapsuleLiveStatus}
					userCapsulePinned={layout.userCapsulePinned}
					chatBarVisible={layout.chatBarVisible}
					onContextMenu={pointerApi.handlePetContextMenu}
					onPointerDown={pointerApi.handlePetPointerDown}
					onPointerMove={pointerApi.handlePetPointerMove}
					onPointerUp={pointerApi.handlePetPointerUp}
					onPoseCanvasFadeChange={handlePoseCanvasFadeChange}
					onRetryLive2D={stageApi.handleRetryLive2D}
					topBannerNode={topBannerNode}
					comicBubbleNode={comicBubbleNode}
					inventoryTrayNode={
						<ConnectedPetInventoryTray
							compact={layout.chromeLayout.compact}
							getModelBounds={ruleApi.getModelBoundsSafe}
							onDragStateChange={ruleApi.handleItemDragStateChange}
							onItemMove={ruleApi.handleItemMove}
							onDropItem={ruleApi.handleDropItem}
							onTeaseItem={ruleApi.handleTeaseItem}
							onToggleEquipItem={ruleApi.handleToggleEquipItem}
							onUnequipHead={ruleApi.handleUnequipHead}
						/>
					}
					minigameTrayNode={
						<ConnectedPetMinigameTray
							compact={layout.chromeLayout.compact}
							onSelectGame={minigamesApi.handleLaunchMinigame}
						/>
					}
					chatComposerNode={
						layout.chatBarVisible ? (
							<PetChatComposer
								compactChrome={layout.chromeLayout.compact}
								inline={layout.chromeLayout.bottomAnchorTopPx !== null}
								isSpeakingOrBusy={featuresApi.isSpeakingOrBusy}
								onSubmit={chatActionsApi.handleSendChat}
								onNewSession={() => void chatStreamApi.handleNewSession()}
								onInterrupt={handleInterruptQuiet}
							/>
						) : null
					}
					controlsRailNode={controlsRailNode}
				/>
			</div>
			{!runtime.isPetShell && (
				<PetSidePanels
					stageVisualBounds={layout.chromeLayout.stageVisualBounds}
					effectiveStageOffsetX={effectiveStageOffsetX}
					effectiveStageOffsetY={effectiveStageOffsetY}
					activeMinigame={activeMinigame}
					minigameDrawerActive={minigameDrawerActive}
					minigameLandscape={minigameLandscape}
					minigameDrawerDims={panelSyncApi.minigameDrawerDims}
					quickPanelRules={ruleApi.quickPanelRules}
					headwearItems={ruleApi.headwearItems}
					equippedHeadItemId={ruleApi.equippedHeadItemId}
					capabilities={featuresApi.capabilities}
					featureLocks={featuresApi.featureLocks}
					isSpeakingOrBusy={featuresApi.isSpeakingOrBusy}
					onKeyDown={pointerApi.handleContextMenuKeyDown}
					actions={panelActions}
					shellHandlers={panelSyncApi}
				/>
			)}
			<ConnectedPetBrowserChaseCursor />
		</main>
	);
}
