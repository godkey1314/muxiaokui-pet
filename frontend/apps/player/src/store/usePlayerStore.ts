import {
	type ActiveLive2DResponse,
	type ChatWSConnectionState,
	type CompanionFeatureFlags,
	type CompanionFeatureKey,
	DEFAULT_BUILTIN_ITEM_CATEGORIES,
	DEFAULT_COMPANION_FEATURES,
	type DSHStatusResponse,
	type EnvReport,
	type Live2DClientRect,
	type Live2DStageStatus,
	type Live2DVisibleFraction,
	type MinigameView,
	type PetAnimationView,
	type PetInteractionRule,
	type PetItemCategory,
	type PetItemCategorySpec,
	type PetItemView,
	type PetRuleRuntimeSnapshot,
	type PetStateVarSpec,
	type RuntimeBootstrapScope,
	type RuntimeBootstrapStatus,
	type StageMediaState,
	type VoiceCallPhase,
	type VoicePackView,
	type VoiceRuntimeStatus,
	formatScheduleDateKey,
} from "@muxiaokui/shared";
import { createContext, useContext } from "react";
import { type StoreApi, createStore, useStore } from "zustand";
import {
	PET_EDGE_PEEK_STORAGE_KEY,
	PET_EDGE_SNAP_STORAGE_KEY,
	PET_FULLSCREEN_FADE_STORAGE_KEY,
	PET_GLOBAL_MUTED_STORAGE_KEY,
	PET_VOICE_CUES_STORAGE_KEY,
	type PetContextMenuState,
	type PetEdgeDockState,
	getDesktopBridgeInfo,
	readStoredBoolean,
} from "../bridge/desktopBridge.ts";
import type { CapabilityKind, SensoryRuntimeSnapshot } from "../components/ModelHubRail.tsx";
import {
	EMPTY_BOOTSTRAP,
	INITIAL_RULE_RUNTIME_SNAPSHOT,
	INITIAL_STAGE_MEDIA,
	PET_INTERACTION_PANEL_ESTIMATED_HEIGHT,
	PET_MENU_ESTIMATED_HEIGHT,
} from "../constants/petLayout.ts";

export interface PetRulesBundleState {
	stateVars: PetStateVarSpec[];
	rules: PetInteractionRule[];
	versionTag: string;
	loaded: boolean;
}

export interface BrowserChaseCursorState {
	x: number;
	y: number;
	imageUrl: string;
	tiltDeg: number;
}

export interface RoamRunState {
	active: boolean;
	dir: -1 | 1;
	speed: number;
}

export interface ModelGeometryState {
	width: number;
	height: number;
	visibleFraction: Live2DVisibleFraction;
}

export type OnboardingNoticeState = {
	hint: string;
	scope: RuntimeBootstrapScope;
} | null;

export type StateUpdater<T> = T | ((prev: T) => T);

export interface PlayerStateData {
	topmost: boolean;
	edgeSnapEnabled: boolean;
	edgePeekEnabled: boolean;
	fullscreenFadeEnabled: boolean;
	clickThroughLocked: boolean;
	fullscreenFaded: boolean;
	petEdgeState: PetEdgeDockState;
	petHovered: boolean;
	bubbleActive: boolean;
	petToast: string | null;
	contextMenu: PetContextMenuState | null;
	interactionPanel: PetContextMenuState | null;
	globalMuted: boolean;
	stageSize: { width: number; height: number };
	stageOrigin: { left: number; top: number };
	modelBounds: Live2DClientRect | null;
	modelGeometry: ModelGeometryState | null;
	avoidOverlayRect: Live2DClientRect | null;
	useMirror: boolean;
	railPanelOpen: boolean;
	railCloseSignal: number;
	minigameOpen: boolean;
	minigameTrayOpen: boolean;
	minigames: MinigameView[];
	minigamesLoading: boolean;
	activeMinigameId: string | null;
	requestedRailPanel: CapabilityKind | null;
	modelsRefreshKey: number;
	chatOpen: boolean;
	companionFeatures: CompanionFeatureFlags;
	voiceRuntimeStatus: VoiceRuntimeStatus | null;
	initialFeaturesLoaded: boolean;
	featureWriteInFlight: boolean;
	writingFeatures: CompanionFeatureKey[];
	voiceCallTransitioning: boolean;
	micSilentAlert: boolean;
	onboardingNotice: OnboardingNoticeState;
	voiceCallPhase: VoiceCallPhase;
	voiceNotice: string | null;
	stageMedia: StageMediaState;
	sensoryState: SensoryRuntimeSnapshot;
	sensoryLoaded: boolean;
	draftText: string;
	userEcho: string;
	subtitle: string;
	subtitleProactive: boolean;
	activeLive2D: ActiveLive2DResponse | null;
	live2dStatus: Live2DStageStatus;
	petRulesBundle: PetRulesBundleState;
	petItems: PetItemView[];
	petItemCategories: PetItemCategorySpec[];
	petAnimations: PetAnimationView[];
	activeVoicePack: VoicePackView | null;
	activePackDouyinUrl: string;
	browserChaseCursor: BrowserChaseCursorState | null;
	roamRunState: RoamRunState;
	petVoiceCuesEnabled: boolean;
	inventoryOpen: boolean;
	inventoryCategory: PetItemCategory;
	itemDragging: boolean;
	userCapsuleVisible: boolean;
	runtimeEpoch: number;
	runtimeSnapshot: PetRuleRuntimeSnapshot;
	scheduleDateKey: string;
	poseCanvasFade: { hidden: boolean; fadeMs: number };
	interactionPanelHeight: number;
	contextMenuHeight: number;
	wsState: ChatWSConnectionState;
	dshStatus: DSHStatusResponse | null;
	brainHasKey: boolean | null;
	needsBrainSetup: boolean;
	hasConversation: boolean;
	sending: boolean;
	generating: boolean;
	chatError: string | null;
	switchingSession: boolean;
	env: EnvReport | null;
	envChecking: boolean;
	bootstrap: RuntimeBootstrapStatus;
	bootstrapBusy: boolean;
	runtimeError: string | null;
}

export interface PlayerStore extends PlayerStateData {
	setField: <K extends keyof PlayerStateData>(
		key: K,
		updater: StateUpdater<PlayerStateData[K]>,
	) => void;
	patch: (partial: Partial<PlayerStateData>) => void;
	bumpRailCloseSignal: () => void;
	bumpModelsRefreshKey: () => void;
	bumpRuntimeEpoch: () => void;
}

export function resolveStateUpdater<T>(updater: StateUpdater<T>, prev: T): T {
	return typeof updater === "function" ? (updater as (p: T) => T)(prev) : updater;
}

export function createInitialPlayerState(): PlayerStateData {
	const desktopInfo = getDesktopBridgeInfo();
	return {
		topmost: desktopInfo?.topmost ?? true,
		edgeSnapEnabled: readStoredBoolean(PET_EDGE_SNAP_STORAGE_KEY, true),
		edgePeekEnabled: readStoredBoolean(PET_EDGE_PEEK_STORAGE_KEY, true),
		fullscreenFadeEnabled: readStoredBoolean(PET_FULLSCREEN_FADE_STORAGE_KEY, true),
		clickThroughLocked: false,
		fullscreenFaded: false,
		petEdgeState: "normal",
		petHovered: false,
		bubbleActive: false,
		petToast: null,
		contextMenu: null,
		interactionPanel: null,
		globalMuted: readStoredBoolean(PET_GLOBAL_MUTED_STORAGE_KEY, false),
		stageSize: {
			width: 460,
			height: typeof window !== "undefined" && window.innerHeight > 0 ? window.innerHeight : 620,
		},
		stageOrigin: { left: 0, top: 0 },
		modelBounds: null,
		modelGeometry: null,
		avoidOverlayRect: null,
		useMirror: true,
		railPanelOpen: false,
		railCloseSignal: 0,
		minigameOpen: false,
		minigameTrayOpen: false,
		minigames: [],
		minigamesLoading: false,
		activeMinigameId: null,
		requestedRailPanel: null,
		modelsRefreshKey: 0,
		chatOpen: false,
		companionFeatures: DEFAULT_COMPANION_FEATURES,
		voiceRuntimeStatus: null,
		initialFeaturesLoaded: false,
		featureWriteInFlight: false,
		writingFeatures: [],
		voiceCallTransitioning: false,
		micSilentAlert: false,
		onboardingNotice: null,
		voiceCallPhase: "off",
		voiceNotice: null,
		stageMedia: INITIAL_STAGE_MEDIA,
		sensoryState: {
			sttMode: "local",
			ttsMode: "local",
			sttReady: false,
			ttsReady: false,
		},
		sensoryLoaded: false,
		draftText: "",
		userEcho: "",
		subtitle: "",
		subtitleProactive: false,
		activeLive2D: null,
		live2dStatus: { phase: "idle", modelId: null, error: null },
		petRulesBundle: {
			stateVars: [],
			rules: [],
			versionTag: "",
			loaded: false,
		},
		petItems: [],
		petItemCategories: [...DEFAULT_BUILTIN_ITEM_CATEGORIES],
		petAnimations: [],
		activeVoicePack: null,
		activePackDouyinUrl: "",
		browserChaseCursor: null,
		roamRunState: { active: false, dir: 1, speed: 0 },
		petVoiceCuesEnabled: readStoredBoolean(PET_VOICE_CUES_STORAGE_KEY, true),
		inventoryOpen: false,
		inventoryCategory: "food",
		itemDragging: false,
		userCapsuleVisible: false,
		runtimeEpoch: 0,
		runtimeSnapshot: INITIAL_RULE_RUNTIME_SNAPSHOT,
		scheduleDateKey: formatScheduleDateKey(new Date()),
		poseCanvasFade: { hidden: false, fadeMs: 220 },
		interactionPanelHeight: PET_INTERACTION_PANEL_ESTIMATED_HEIGHT,
		contextMenuHeight: PET_MENU_ESTIMATED_HEIGHT,
		wsState: "disconnected",
		dshStatus: null,
		brainHasKey: null,
		needsBrainSetup: false,
		hasConversation: false,
		sending: false,
		generating: false,
		chatError: null,
		switchingSession: false,
		env: null,
		envChecking: false,
		bootstrap: EMPTY_BOOTSTRAP,
		bootstrapBusy: false,
		runtimeError: null,
	};
}

export function createPlayerStore(): StoreApi<PlayerStore> {
	return createStore<PlayerStore>()((set) => ({
		...createInitialPlayerState(),
		setField: (key, updater) =>
			set((state) => {
				const next = resolveStateUpdater(updater, state[key]);
				if (Object.is(state[key], next)) {
					return state;
				}
				return { [key]: next } as Partial<PlayerStateData>;
			}),
		patch: (partial) => set(partial),
		bumpRailCloseSignal: () => set((state) => ({ railCloseSignal: state.railCloseSignal + 1 })),
		bumpModelsRefreshKey: () => set((state) => ({ modelsRefreshKey: state.modelsRefreshKey + 1 })),
		bumpRuntimeEpoch: () => set((state) => ({ runtimeEpoch: state.runtimeEpoch + 1 })),
	}));
}

export const PlayerStoreContext = createContext<StoreApi<PlayerStore> | null>(null);

export function usePlayerStore<T>(selector: (state: PlayerStore) => T): T {
	const store = useContext(PlayerStoreContext);
	if (!store) {
		throw new Error("usePlayerStore must be used inside PlayerStoreContext.Provider");
	}
	return useStore(store, selector);
}
