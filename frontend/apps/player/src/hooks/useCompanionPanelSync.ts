import {
	type CompanionCapabilitiesSnapshot,
	type CompanionFeatureLocks,
	type MinigameView,
	PET_STAGE_HEADROOM_PX,
	type PetCompanionPanelIntent,
	type PetCompanionPanelKind,
	type PetCompanionStageSnapshot,
	type PetInteractionRule,
	type PetItemView,
	type PetPanelChannelHandle,
	type PetStageVisualBounds,
	createPetPanelChannel,
	measureUntransformedClientRect,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef } from "react";
import { useShallow } from "zustand/react/shallow";
import {
	PET_EDGE_PEEK_STORAGE_KEY,
	PET_EDGE_SNAP_STORAGE_KEY,
	PET_FULLSCREEN_FADE_STORAGE_KEY,
	type PetWindow,
	postPetBridgeMessage,
	writeStoredBoolean,
} from "../bridge/desktopBridge.ts";
import { computePetMinigameDrawerDims } from "../constants/petLayout.ts";
import type { PlayerRuntime } from "../runtime/playerRuntime.ts";
import { usePlayerStore } from "../store/usePlayerStore.ts";
import {
	type CompanionPanelSyncActions,
	dispatchCompanionPanelIntent,
	measureOverlayUnion,
} from "./companionPanelHelpers.ts";
import { handlePetEdgeStateChange } from "./desktopPhysicsEvents.ts";

export interface UseCompanionPanelSyncParams {
	activeMinigame: MinigameView | null;
	minigameDrawerActive: boolean;
	minigameLandscape: boolean;
	overlayKey: string;
	topBannerVisible: boolean;
	effectiveBubbleVisible: boolean;
	inventoryOpen: boolean;
	minigameTrayOpen: boolean;
	hasActiveInteractive: boolean;
	stageSizeWidth: number;
	stageSizeHeight: number;
	stageVisualBounds: PetStageVisualBounds;
	capabilities: CompanionCapabilitiesSnapshot;
	featureLocks: CompanionFeatureLocks;
	isSpeakingOrBusy: boolean;
	allRuntimesReady: boolean;
	quickPanelRules: PetInteractionRule[];
	headwearItems: PetItemView[];
	equippedHeadItemId: string | null;
	actions: CompanionPanelSyncActions;
}

export function useCompanionPanelSync(runtime: PlayerRuntime, params: UseCompanionPanelSyncParams) {
	const channelRef = useRef<PetPanelChannelHandle | null>(null);
	// 以时间戳起步保证跨主窗重载单调递增，面板页按 seq 丢弃旧快照，归零会让面板永久忽略后续快照
	const seqRef = useRef(Date.now());
	const latestSnapshotRef = useRef<PetCompanionStageSnapshot | null>(null);
	const wasPanelActiveRef = useRef(false);
	const paramsRef = useRef(params);
	paramsRef.current = params;

	const s = usePlayerStore(
		useShallow((st) => ({
			railPanelOpen: st.railPanelOpen,
			railCloseSignal: st.railCloseSignal,
			requestedRailPanel: st.requestedRailPanel,
			modelsRefreshKey: st.modelsRefreshKey,
			interactionPanel: st.interactionPanel,
			contextMenu: st.contextMenu,
			companionFeatures: st.companionFeatures,
			globalMuted: st.globalMuted,
			petVoiceCuesEnabled: st.petVoiceCuesEnabled,
			topmost: st.topmost,
			edgeSnapEnabled: st.edgeSnapEnabled,
			edgePeekEnabled: st.edgePeekEnabled,
			fullscreenFadeEnabled: st.fullscreenFadeEnabled,
			clickThroughLocked: st.clickThroughLocked,
			expressionCount: st.activeLive2D?.expressions?.length ?? 0,
			dshStatus: st.dshStatus,
			useMirror: st.useMirror,
			env: st.env,
			envChecking: s_envChecking(st),
			bootstrap: st.bootstrap,
			bootstrapBusy: st.bootstrapBusy,
			runtimeError: st.runtimeError,
		})),
	);

	const activePanel: PetCompanionPanelKind = s.railPanelOpen
		? "hub"
		: params.minigameDrawerActive
			? "minigame"
			: s.interactionPanel !== null
				? "interaction"
				: s.contextMenu !== null
					? "menu"
					: "none";

	const minigameDrawerDims = useMemo(() => {
		if (!params.activeMinigame) return { width: 0, height: 0 };
		return computePetMinigameDrawerDims(
			params.activeMinigame.frame,
			params.activeMinigame.controls.length > 0,
		);
	}, [params.activeMinigame]);

	const handleChangeTopmost = useCallback(
		(next: boolean) => {
			runtime.store.getState().setField("topmost", next);
			postPetBridgeMessage({ type: "pet-set-topmost", value: next });
		},
		[runtime],
	);

	const handleChangeEdgeSnap = useCallback(
		(next: boolean) => {
			runtime.store.getState().setField("edgeSnapEnabled", next);
			writeStoredBoolean(PET_EDGE_SNAP_STORAGE_KEY, next);
		},
		[runtime],
	);

	const handleChangeEdgePeek = useCallback(
		(next: boolean) => {
			const store = runtime.store.getState();
			store.setField("edgePeekEnabled", next);
			writeStoredBoolean(PET_EDGE_PEEK_STORAGE_KEY, next);
			if (!next && (store.petEdgeState === "peek_left" || store.petEdgeState === "peek_right")) {
				handlePetEdgeStateChange(runtime, "normal");
			}
		},
		[runtime],
	);

	const handleChangeFullscreenFade = useCallback(
		(next: boolean) => {
			const store = runtime.store.getState();
			store.setField("fullscreenFadeEnabled", next);
			writeStoredBoolean(PET_FULLSCREEN_FADE_STORAGE_KEY, next);
			if (!next) store.setField("fullscreenFaded", false);
		},
		[runtime],
	);

	const handleChangeClickThroughLock = useCallback(
		(next: boolean) => {
			const store = runtime.store.getState();
			store.setField("clickThroughLocked", next);
			if (next) {
				store.patch({
					contextMenu: null,
					interactionPanel: null,
					railPanelOpen: false,
					minigameTrayOpen: false,
					inventoryOpen: false,
					chatOpen: false,
				});
				paramsRef.current.actions.closeMinigameDrawer();
				runtime.feedback.showPetToast("已开启鼠标穿透 · 按住右 Ctrl 可临时操作或右键关闭", 3800);
			}
		},
		[runtime],
	);

	const executePanelIntent = useCallback(
		(intent: PetCompanionPanelIntent) => {
			dispatchCompanionPanelIntent(
				runtime,
				intent,
				paramsRef.current.activeMinigame,
				paramsRef.current.actions,
				{
					handleChangeTopmost,
					handleChangeEdgeSnap,
					handleChangeEdgePeek,
					handleChangeFullscreenFade,
					handleChangeClickThroughLock,
				},
			);
		},
		[
			handleChangeClickThroughLock,
			handleChangeEdgePeek,
			handleChangeEdgeSnap,
			handleChangeFullscreenFade,
			handleChangeTopmost,
			runtime,
		],
	);

	useEffect(() => {
		if (!runtime.isPetShell) return;
		const ch = createPetPanelChannel();
		channelRef.current = ch;
		const unsub = ch.subscribe((msg) => {
			if (msg.type === "panel_ready" && latestSnapshotRef.current) {
				ch.post({ type: "stage_snapshot", snapshot: latestSnapshotRef.current });
			} else if (msg.type === "panel_intent") {
				executePanelIntent(msg.intent);
			}
		});
		const w = window as PetWindow;
		w.__muxiaokuiPetPanelClosed = () => {
			const store = runtime.store.getState();
			if (store.contextMenu || store.interactionPanel || store.railPanelOpen) {
				store.patch({ contextMenu: null, interactionPanel: null, railPanelOpen: false });
			}
			if (store.minigameOpen) paramsRef.current.actions.closeMinigameDrawer();
		};
		return () => {
			w.__muxiaokuiPetPanelClosed = undefined;
			unsub();
			ch.close();
			channelRef.current = null;
			postPetBridgeMessage({ type: "pet-panel-close", seq: ++seqRef.current });
		};
	}, [executePanelIntent, runtime]);

	const snapshotBase = useMemo<Omit<PetCompanionStageSnapshot, "seq">>(
		() => ({
			activePanel,
			anchorY: null,
			preferSide: "auto",
			stageVisualBounds: params.stageVisualBounds,
			requestedHubTab: s.requestedRailPanel,
			hubCloseSignal: s.railCloseSignal,
			modelsRefreshKey: s.modelsRefreshKey,
			companionFeatures: s.companionFeatures,
			capabilities: params.capabilities,
			featureLocks: params.featureLocks,
			isSpeakingOrBusy: params.isSpeakingOrBusy,
			globalMuted: s.globalMuted,
			petVoiceCuesEnabled: s.petVoiceCuesEnabled,
			topmost: s.topmost,
			edgeSnapEnabled: s.edgeSnapEnabled,
			edgePeekEnabled: s.edgePeekEnabled,
			fullscreenFadeEnabled: s.fullscreenFadeEnabled,
			clickThroughLocked: s.clickThroughLocked,
			inventoryOpen: params.inventoryOpen,
			expressionCount: s.expressionCount,
			quickPanelRules: params.quickPanelRules,
			headwearItems: params.headwearItems,
			equippedHeadItemId: params.equippedHeadItemId,
			activeMinigame: params.activeMinigame,
			minigameLandscape: params.minigameLandscape,
			minigameDrawerDims,
			dshStatus: s.dshStatus,
			useMirror: s.useMirror,
			env: s.env,
			envChecking: s.envChecking,
			bootstrap: s.bootstrap,
			bootstrapBusy: s.bootstrapBusy,
			runtimeError: s.runtimeError,
			allRuntimesReady: params.allRuntimesReady,
		}),
		[
			activePanel,
			minigameDrawerDims,
			params.activeMinigame,
			params.allRuntimesReady,
			params.capabilities,
			params.equippedHeadItemId,
			params.featureLocks,
			params.headwearItems,
			params.inventoryOpen,
			params.isSpeakingOrBusy,
			params.minigameLandscape,
			params.quickPanelRules,
			params.stageVisualBounds,
			s,
		],
	);

	useLayoutEffect(() => {
		if (!runtime.isPetShell) return;
		const seq = ++seqRef.current;
		const snapshot: PetCompanionStageSnapshot = { seq, ...snapshotBase };
		latestSnapshotRef.current = snapshot;
		channelRef.current?.post({ type: "stage_snapshot", snapshot });
		if (snapshotBase.activePanel === "none") {
			if (wasPanelActiveRef.current) {
				wasPanelActiveRef.current = false;
				postPetBridgeMessage({ type: "pet-panel-close", seq });
			}
		} else {
			wasPanelActiveRef.current = true;
		}
	}, [runtime.isPetShell, snapshotBase]);

	useEffect(() => {
		if (!runtime.isPetShell) return;
		postPetBridgeMessage({
			type: "pet-set-edge-habits",
			edgeSnap: s.edgeSnapEnabled,
			edgePeek: s.edgePeekEnabled,
		});
	}, [runtime.isPetShell, s.edgePeekEnabled, s.edgeSnapEnabled]);

	useEffect(() => {
		if (!runtime.isPetShell) return;
		postPetBridgeMessage({
			type: "pet-set-shell-behaviors",
			fullscreenFadeEnabled: s.fullscreenFadeEnabled,
			clickThroughLocked: s.clickThroughLocked,
		});
	}, [runtime.isPetShell, s.clickThroughLocked, s.fullscreenFadeEnabled]);

	useLayoutEffect(() => {
		void params.stageSizeWidth;
		void params.stageSizeHeight;
		const rect = measureUntransformedClientRect(runtime.dom.stageRootRef.current);
		if (rect && rect.width > 0 && rect.height > 0) {
			const left = Math.round(rect.left);
			const top = Math.round(rect.top);
			runtime.store
				.getState()
				.setField("stageOrigin", (prev) =>
					prev.left === left && prev.top === top ? prev : { left, top },
				);
		}
		const hostRect = measureUntransformedClientRect(runtime.dom.live2dHostRef.current);
		if (hostRect && hostRect.width > 0 && hostRect.height > 0) {
			runtime.interaction.live2dHostRect = { left: hostRect.left, top: hostRect.top };
		} else if (rect && rect.width > 0 && rect.height > 0) {
			runtime.interaction.live2dHostRect = {
				left: rect.left,
				top: rect.top + PET_STAGE_HEADROOM_PX,
			};
		}
	}, [params.stageSizeHeight, params.stageSizeWidth, runtime]);

	useLayoutEffect(() => {
		if (runtime.isPetShell || activePanel === "none") {
			runtime.store
				.getState()
				.setField("avoidOverlayRect", (prev) => (prev === null ? prev : null));
			return;
		}
		void params.overlayKey;
		const els = [
			params.topBannerVisible ? runtime.dom.topBannerRef.current : null,
			params.effectiveBubbleVisible ? runtime.dom.bubbleRef.current : null,
			params.hasActiveInteractive ? runtime.dom.interactivePillRef.current : null,
			params.inventoryOpen ? runtime.dom.inventoryTrayRef.current : null,
			params.minigameTrayOpen ? runtime.dom.minigameTrayRef.current : null,
		];
		const apply = () => {
			const next = measureOverlayUnion(runtime.dom.stageRootRef.current, els);
			runtime.store
				.getState()
				.setField("avoidOverlayRect", (prev) =>
					prev &&
					next &&
					prev.x === next.x &&
					prev.y === next.y &&
					prev.w === next.w &&
					prev.h === next.h
						? prev
						: prev === next
							? prev
							: next,
				);
		};
		apply();
		const rafId = window.requestAnimationFrame(apply);
		return () => window.cancelAnimationFrame(rafId);
	}, [
		activePanel,
		params.effectiveBubbleVisible,
		params.hasActiveInteractive,
		params.inventoryOpen,
		params.minigameTrayOpen,
		params.overlayKey,
		params.topBannerVisible,
		runtime,
	]);

	return {
		activePanel,
		minigameDrawerDims,
		handleChangeTopmost,
		handleChangeEdgeSnap,
		handleChangeEdgePeek,
		handleChangeFullscreenFade,
		handleChangeClickThroughLock,
	};
}

function s_envChecking(st: { envChecking: boolean }): boolean {
	return st.envChecking;
}
