import {
	CompanionApiClient,
	type CompanionChatClient,
	type CompanionFeatureFlags,
	type CompanionPetState,
	type Live2DHeadTransform,
	type Live2DStageEngine,
	type PetRuleRuntimeController,
	type StageMediaController,
	type VoiceCallMonitor,
} from "@muxiaokui/shared";
import { createContext, useContext } from "react";
import type { StoreApi } from "zustand";
import { type MuxiaokuiDesktopBridgeInfo, getDesktopBridgeInfo } from "../bridge/desktopBridge.ts";
import { type PlayerStore, createPlayerStore } from "../store/usePlayerStore.ts";
import { CompanionFeatureController } from "./companionFeatureController.ts";
import { StageCueController } from "./stageCueController.ts";
import { StageFeedbackController } from "./stageFeedbackController.ts";

export interface DragState {
	pointerId: number;
	startScreenX: number;
	startScreenY: number;
	startedDrag: boolean;
}

export interface PendingVoicePayload {
	text: string;
	emotion?: string;
	events?: string[];
}

export interface PlayerDomRefs {
	stageRootRef: { current: HTMLDivElement | null };
	live2dHostRef: { current: HTMLDivElement | null };
	stagePhysicsElRef: { current: HTMLDivElement | null };
	groundShadowElRef: { current: HTMLDivElement | null };
	headStackRef: { current: HTMLDivElement | null };
	bubbleRef: { current: HTMLDivElement | null };
	topBannerRef: { current: HTMLDivElement | null };
	chatBarRef: { current: HTMLFormElement | null };
	controlsRailRef: { current: HTMLDivElement | null };
	modelHubCardRef: { current: HTMLElement | null };
	contextMenuRef: { current: HTMLElement | null };
	interactionPanelRef: { current: HTMLElement | null };
	errorCardRef: { current: HTMLDivElement | null };
	inventoryTrayRef: { current: HTMLDivElement | null };
	minigameDrawerRef: { current: HTMLElement | null };
	minigameTrayRef: { current: HTMLDivElement | null };
	userCapsuleRef: { current: HTMLDivElement | null };
	interactivePillRef: { current: HTMLDivElement | null };
}

export interface PlayerEngines {
	live2dEngine: Live2DStageEngine | null;
	ruleRuntime: PetRuleRuntimeController | null;
	stageMedia: StageMediaController | null;
	chatClient: CompanionChatClient | null;
	voiceCall: VoiceCallMonitor | null;
}

export interface PlayerChatTurnState {
	generating: boolean;
	sending: boolean;
	cancelling: boolean;
	awaitingNewTurn: boolean;
	suppressStaleTurn: boolean;
	streamingText: string;
	turnStartedSpeech: boolean;
	turnFinishedSpeech: boolean;
	pendingVoicePayload: PendingVoicePayload | null;
	transcribeAbort: AbortController | null;
	transcribeTimeout: ReturnType<typeof globalThis.setTimeout> | null;
}

export interface PlayerInteractionState {
	lastInteractionAt: number;
	dragState: DragState | null;
	dragTiltDeg: number;
	activeChaseRunId: string;
	browserChaseImageUrl: string;
	live2dHostRect: { left: number; top: number } | null;
	lastDomPointerAt: number;
}

/** Derived runtime flags mirrored exclusively in `useLayoutEffect` (never mutated during render). */
export interface PlayerDerivedFlags {
	companionPetState: CompanionPetState;
	isConversationBusy: boolean;
	orbitBlockedByPanel: boolean;
	suppressMicSilenceAlert: boolean;
}

/** Minimal cyclic back-edges wired exclusively in `useLayoutEffect` (zero dead slots). */
export interface PlayerCyclicBridge {
	scheduleCompanionStateSync: (opts?: { includeSensory?: boolean }) => void;
	syncCompanionStateSnapshot: (opts?: { includeSensory?: boolean }) => Promise<void>;
	syncDerivedUiForFeatures: (flags: CompanionFeatureFlags) => void;
	ensureAdvancedEnvChecked: (opts?: { showOnboardingIfMissing?: boolean }) => Promise<void>;
	loadChatHistory: () => Promise<void>;
	cancelActiveTranscribe: () => void;
	stopVoiceCallSession: () => void;
	handleSetVoiceCallEnabled: (enable: boolean) => Promise<void>;
	refreshActiveLive2D: (surfaceError?: boolean) => void;
	syncPetHitRects: () => void;
	openContextMenuAt: (x: number, y: number) => void;
}

export interface PlayerRuntime {
	api: CompanionApiClient;
	store: StoreApi<PlayerStore>;
	desktopInfo: MuxiaokuiDesktopBridgeInfo | undefined;
	isPetShell: boolean;
	dom: PlayerDomRefs;
	engines: PlayerEngines;
	headBus: {
		headTransformRef: { current: Live2DHeadTransform | null };
		listeners: Set<(tf: Live2DHeadTransform | null) => void>;
		subscribe: (listener: (tf: Live2DHeadTransform | null) => void) => () => void;
	};
	chatTurn: PlayerChatTurnState;
	interaction: PlayerInteractionState;
	flags: PlayerDerivedFlags;
	bridge: PlayerCyclicBridge;
	feedback: StageFeedbackController;
	stageCue: StageCueController;
	featureWriter: CompanionFeatureController;
}

export function createPlayerRuntime(): PlayerRuntime {
	const api = new CompanionApiClient();
	const store = createPlayerStore();
	const desktopInfo = getDesktopBridgeInfo();
	const isPetShell = desktopInfo?.mode === "pet";
	const listeners = new Set<(tf: Live2DHeadTransform | null) => void>();
	const headTransformRef: { current: Live2DHeadTransform | null } = { current: null };
	const noopAsync = async () => {};
	const noop = () => {};

	const dom: PlayerDomRefs = {
		stageRootRef: { current: null },
		live2dHostRef: { current: null },
		stagePhysicsElRef: { current: null },
		groundShadowElRef: { current: null },
		headStackRef: { current: null },
		bubbleRef: { current: null },
		topBannerRef: { current: null },
		chatBarRef: { current: null },
		controlsRailRef: { current: null },
		modelHubCardRef: { current: null },
		contextMenuRef: { current: null },
		interactionPanelRef: { current: null },
		errorCardRef: { current: null },
		inventoryTrayRef: { current: null },
		minigameDrawerRef: { current: null },
		minigameTrayRef: { current: null },
		userCapsuleRef: { current: null },
		interactivePillRef: { current: null },
	};
	const engines: PlayerEngines = {
		live2dEngine: null,
		ruleRuntime: null,
		stageMedia: null,
		chatClient: null,
		voiceCall: null,
	};
	const interaction: PlayerInteractionState = {
		lastInteractionAt: Date.now(),
		dragState: null,
		dragTiltDeg: 0,
		activeChaseRunId: "",
		browserChaseImageUrl: "",
		live2dHostRect: null,
		lastDomPointerAt: 0,
	};
	const bridge: PlayerCyclicBridge = {
		scheduleCompanionStateSync: noop,
		syncCompanionStateSnapshot: noopAsync,
		syncDerivedUiForFeatures: noop,
		ensureAdvancedEnvChecked: noopAsync,
		loadChatHistory: noopAsync,
		cancelActiveTranscribe: noop,
		stopVoiceCallSession: noop,
		handleSetVoiceCallEnabled: noopAsync,
		refreshActiveLive2D: noop,
		syncPetHitRects: noop,
		openContextMenuAt: noop,
	};

	const feedback = new StageFeedbackController({
		api,
		store,
		isPetShell,
		dom,
		getLive2DEngine: () => engines.live2dEngine,
		getRuleRuntime: () => engines.ruleRuntime,
		getStageMedia: () => engines.stageMedia,
		interaction,
	});
	const stageCue = new StageCueController({
		store,
		getLive2DEngine: () => engines.live2dEngine,
	});
	const featureWriter = new CompanionFeatureController({
		api,
		store,
		showPetToast: (text, ms) => feedback.showPetToast(text, ms),
		getHooks: () => ({
			syncDerivedUiForFeatures: bridge.syncDerivedUiForFeatures,
			ensureAdvancedEnvChecked: bridge.ensureAdvancedEnvChecked,
			syncCompanionStateSnapshot: bridge.syncCompanionStateSnapshot,
		}),
	});

	return {
		api,
		store,
		desktopInfo,
		isPetShell,
		dom,
		engines,
		headBus: {
			headTransformRef,
			listeners,
			subscribe: (listener) => {
				listeners.add(listener);
				return () => {
					listeners.delete(listener);
				};
			},
		},
		chatTurn: {
			generating: false,
			sending: false,
			cancelling: false,
			awaitingNewTurn: false,
			suppressStaleTurn: false,
			streamingText: "",
			turnStartedSpeech: false,
			turnFinishedSpeech: false,
			pendingVoicePayload: null,
			transcribeAbort: null,
			transcribeTimeout: null,
		},
		interaction,
		flags: {
			companionPetState: "idle",
			isConversationBusy: false,
			orbitBlockedByPanel: false,
			suppressMicSilenceAlert: false,
		},
		bridge,
		feedback,
		stageCue,
		featureWriter,
	};
}

export const PlayerRuntimeContext = createContext<PlayerRuntime | null>(null);

export function usePlayerRuntime(): PlayerRuntime {
	const runtime = useContext(PlayerRuntimeContext);
	if (!runtime) {
		throw new Error("usePlayerRuntime must be used inside PlayerRuntimeContext.Provider");
	}
	return runtime;
}
