import { type PetChromeLayout, buildPetInteractiveRects, padClientRect } from "@muxiaokui/shared";
import { useCallback, useEffect, useLayoutEffect, useRef } from "react";
import { useShallow } from "zustand/react/shallow";
import { padUnscaledElementHitRect, postPetBridgeMessage } from "../bridge/desktopBridge.ts";
import type { PlayerRuntime } from "../runtime/playerRuntime.ts";
import { usePlayerStore } from "../store/usePlayerStore.ts";

export function usePetHitRectsSync(
	runtime: PlayerRuntime,
	params: {
		minigameDrawerActive: boolean;
		topBannerVisible: boolean;
		effectiveBubbleVisible: boolean;
		chatBarVisible: boolean;
		controlsVisible: boolean;
		hasActiveInteractive: boolean;
		chromeLayout: PetChromeLayout;
	},
) {
	const {
		minigameDrawerActive,
		topBannerVisible,
		effectiveBubbleVisible,
		chatBarVisible,
		controlsVisible,
		hasActiveInteractive,
		chromeLayout,
	} = params;
	const lastHitRectSigRef = useRef("");
	const {
		railPanelOpen,
		contextMenu,
		interactionPanel,
		itemDragging,
		inventoryOpen,
		minigameTrayOpen,
		userCapsuleVisible,
		live2dStatusPhase,
		activeMinigameId,
	} = usePlayerStore(
		useShallow((s) => ({
			railPanelOpen: s.railPanelOpen,
			contextMenu: s.contextMenu,
			interactionPanel: s.interactionPanel,
			itemDragging: s.itemDragging,
			inventoryOpen: s.inventoryOpen,
			minigameTrayOpen: s.minigameTrayOpen,
			userCapsuleVisible: s.userCapsuleVisible,
			live2dStatusPhase: s.live2dStatus.phase,
			activeMinigameId: s.activeMinigameId,
		})),
	);

	// Synchronize stage interactive hit-rects to the fixed-size pet shell so empty space clicks through.
	// Companion panels live in their own non-click-through HWND and no longer need cross-seam hit-rect patches.
	const syncPetHitRects = useCallback(() => {
		if (!runtime.isPetShell) {
			return;
		}
		const rects = buildPetInteractiveRects({
			viewportWidth: window.innerWidth,
			viewportHeight: window.innerHeight,
			captureFullViewport: itemDragging,
			live2dPhase: live2dStatusPhase,
			modelRect:
				live2dStatusPhase === "ready"
					? (runtime.engines.live2dEngine?.getModelClientBounds() ?? null)
					: null,
			errorCardRect:
				live2dStatusPhase === "error" && runtime.dom.errorCardRef.current
					? padClientRect(runtime.dom.errorCardRef.current.getBoundingClientRect(), 6)
					: null,
			topBannerRect:
				topBannerVisible && runtime.dom.topBannerRef.current
					? padClientRect(runtime.dom.topBannerRef.current.getBoundingClientRect(), 6)
					: null,
			bubbleRect: effectiveBubbleVisible
				? padUnscaledElementHitRect(runtime.dom.bubbleRef.current, 8)
				: null,
			chatBarRect:
				chatBarVisible && runtime.dom.chatBarRef.current
					? padClientRect(runtime.dom.chatBarRef.current.getBoundingClientRect(), 6)
					: null,
			controlsRailRect:
				controlsVisible && runtime.dom.controlsRailRef.current
					? padClientRect(runtime.dom.controlsRailRef.current.getBoundingClientRect(), 8)
					: null,
		});

		if (!itemDragging && inventoryOpen && runtime.dom.inventoryTrayRef.current) {
			const trayRect = padUnscaledElementHitRect(runtime.dom.inventoryTrayRef.current, 8);
			if (trayRect) rects.push(trayRect);
		}
		if (!itemDragging && minigameTrayOpen && runtime.dom.minigameTrayRef.current) {
			const gameTrayRect = padUnscaledElementHitRect(runtime.dom.minigameTrayRef.current, 8);
			if (gameTrayRect) rects.push(gameTrayRect);
		}
		if (!itemDragging && userCapsuleVisible && runtime.dom.userCapsuleRef.current) {
			const capsuleRect = padClientRect(
				runtime.dom.userCapsuleRef.current.getBoundingClientRect(),
				6,
			);
			if (capsuleRect) rects.push(capsuleRect);
		}
		if (!itemDragging && hasActiveInteractive && runtime.dom.interactivePillRef.current) {
			const pillRect = padClientRect(
				runtime.dom.interactivePillRef.current.getBoundingClientRect(),
				6,
			);
			if (pillRect) rects.push(pillRect);
		}

		const lockExpand =
			railPanelOpen ||
			minigameDrawerActive ||
			contextMenu !== null ||
			interactionPanel !== null ||
			itemDragging ||
			inventoryOpen ||
			minigameTrayOpen ||
			chatBarVisible;
		const vb = chromeLayout.stageVisualBounds;
		const vbSig = `${vb.leftEdgeX},${vb.rightEdgeX},${vb.topEdgeY},${vb.bottomEdgeY},${vb.centerY}`;
		const sig = `${lockExpand ? "1" : "0"}|${vbSig}|${rects.map((r) => `${r.x},${r.y},${r.w},${r.h}`).join("|")}`;
		if (sig === lastHitRectSigRef.current) {
			return;
		}
		lastHitRectSigRef.current = sig;
		postPetBridgeMessage({ type: "pet-hit-rects", rects, lockExpand, visualBounds: vb });
	}, [
		runtime,
		chromeLayout.stageVisualBounds,
		railPanelOpen,
		minigameDrawerActive,
		contextMenu,
		interactionPanel,
		itemDragging,
		inventoryOpen,
		minigameTrayOpen,
		userCapsuleVisible,
		live2dStatusPhase,
		topBannerVisible,
		effectiveBubbleVisible,
		chatBarVisible,
		controlsVisible,
		hasActiveInteractive,
	]);

	useLayoutEffect(() => {
		void chromeLayout;
		void activeMinigameId;
		if (!runtime.isPetShell) return;
		syncPetHitRects();
		const rafId = window.requestAnimationFrame(() => syncPetHitRects());
		return () => window.cancelAnimationFrame(rafId);
	}, [runtime, syncPetHitRects, chromeLayout, activeMinigameId]);

	useEffect(() => {
		if (!runtime.isPetShell) return;
		const rafId = window.requestAnimationFrame(() => syncPetHitRects());
		const onResize = () => syncPetHitRects();
		window.addEventListener("resize", onResize);
		const observer =
			typeof ResizeObserver !== "undefined" ? new ResizeObserver(() => syncPetHitRects()) : null;
		for (const el of [
			runtime.dom.live2dHostRef.current,
			runtime.dom.topBannerRef.current,
			runtime.dom.bubbleRef.current,
			runtime.dom.interactivePillRef.current,
			runtime.dom.inventoryTrayRef.current,
			runtime.dom.minigameTrayRef.current,
			runtime.dom.userCapsuleRef.current,
			runtime.dom.chatBarRef.current,
			runtime.dom.controlsRailRef.current,
		]) {
			if (el) observer?.observe(el);
		}
		const stackEl = runtime.dom.headStackRef.current;
		const onStackAnimationEnd = () => syncPetHitRects();
		stackEl?.addEventListener("animationend", onStackAnimationEnd);
		return () => {
			window.cancelAnimationFrame(rafId);
			window.removeEventListener("resize", onResize);
			observer?.disconnect();
			stackEl?.removeEventListener("animationend", onStackAnimationEnd);
		};
	}, [runtime, syncPetHitRects]);

	useLayoutEffect(() => {
		runtime.bridge.syncPetHitRects = syncPetHitRects;
	}, [runtime, syncPetHitRects]);

	return { syncPetHitRects };
}
