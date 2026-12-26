import { clampFloatingRect } from "@muxiaokui/shared";
import type {
	KeyboardEvent as ReactKeyboardEvent,
	MouseEvent as ReactMouseEvent,
	PointerEvent as ReactPointerEvent,
} from "react";
import { useCallback, useEffect, useLayoutEffect, useRef } from "react";
import { useShallow } from "zustand/react/shallow";
import { postPetBridgeMessage } from "../bridge/desktopBridge.ts";
import {
	DRAG_THRESHOLD_PX,
	PET_INTERACTION_PANEL_ESTIMATED_HEIGHT,
	PET_INTERACTION_PANEL_WIDTH,
	PET_MENU_ESTIMATED_HEIGHT,
	PET_MENU_WIDTH,
} from "../constants/petLayout.ts";
import type { PlayerRuntime } from "../runtime/playerRuntime.ts";
import { usePlayerStore } from "../store/usePlayerStore.ts";

export function usePetPointerInteraction(
	runtime: PlayerRuntime,
	params: {
		anyAdvancedEnabled: boolean;
		isSpeakingOrBusy: boolean;
		micActive: boolean;
		activeOnboardingHint: string | null;
		closeMinigameDrawer: () => void;
	},
) {
	const {
		anyAdvancedEnabled,
		isSpeakingOrBusy,
		micActive,
		activeOnboardingHint,
		closeMinigameDrawer,
	} = params;
	const contextMenuSeqRef = useRef(0);
	const interactionPanelSeqRef = useRef(0);
	const {
		contextMenu,
		interactionPanel,
		inventoryOpen,
		minigameTrayOpen,
		chatOpen,
		railPanelOpen,
		minigameOpen,
	} = usePlayerStore(
		useShallow((s) => ({
			contextMenu: s.contextMenu,
			interactionPanel: s.interactionPanel,
			inventoryOpen: s.inventoryOpen,
			minigameTrayOpen: s.minigameTrayOpen,
			chatOpen: s.chatOpen,
			railPanelOpen: s.railPanelOpen,
			minigameOpen: s.minigameOpen,
		})),
	);

	const openContextMenuAt = useCallback(
		(clientX: number, clientY: number) => {
			runtime.feedback.resetActivePetPerformance();
			runtime.feedback.wakePetHover();
			const store = runtime.store.getState();
			store.patch({
				chatOpen: false,
				interactionPanel: null,
				minigameTrayOpen: false,
				railPanelOpen: false,
			});
			closeMinigameDrawer();
			store.bumpRailCloseSignal();
			const pos = clampFloatingRect({
				x: clientX,
				y: clientY,
				width: PET_MENU_WIDTH,
				height: PET_MENU_ESTIMATED_HEIGHT,
				viewportWidth: window.innerWidth,
				viewportHeight: window.innerHeight,
			});
			store.setField("contextMenu", { x: pos.x, y: pos.y, seq: ++contextMenuSeqRef.current });
		},
		[closeMinigameDrawer, runtime],
	);

	const openInteractionPanelAt = useCallback(
		(clientX: number, clientY: number) => {
			runtime.feedback.stopConflictingPetPerformanceForPanel();
			runtime.feedback.wakePetHover();
			const store = runtime.store.getState();
			store.patch({
				chatOpen: false,
				contextMenu: null,
				minigameTrayOpen: false,
				railPanelOpen: false,
			});
			closeMinigameDrawer();
			store.bumpRailCloseSignal();
			const pos = clampFloatingRect({
				x: clientX,
				y: clientY,
				width: PET_INTERACTION_PANEL_WIDTH,
				height: PET_INTERACTION_PANEL_ESTIMATED_HEIGHT,
				viewportWidth: window.innerWidth,
				viewportHeight: window.innerHeight,
			});
			store.setField("interactionPanel", {
				x: pos.x,
				y: pos.y,
				seq: ++interactionPanelSeqRef.current,
			});
		},
		[closeMinigameDrawer, runtime],
	);

	// Dismiss context menu, interaction panel, feeding tray, or chat input on Escape, stage click, or browser blur.
	useEffect(() => {
		const onKey = (e: KeyboardEvent) => {
			if (e.key !== "Escape" || e.isComposing) return;
			const store = runtime.store.getState();
			if (contextMenu) {
				store.setField("contextMenu", null);
				return;
			}
			if (interactionPanel) {
				store.setField("interactionPanel", null);
				return;
			}
			if (inventoryOpen && !railPanelOpen) {
				store.setField("inventoryOpen", false);
				return;
			}
			if (minigameTrayOpen && !railPanelOpen) {
				store.setField("minigameTrayOpen", false);
				return;
			}
			if (chatOpen) {
				store.setField("chatOpen", false);
				return;
			}
			if (minigameOpen) {
				closeMinigameDrawer();
				return;
			}
			const snap = runtime.engines.ruleRuntime?.getSnapshot();
			if (snap?.activeExecution !== null || runtime.interaction.activeChaseRunId !== "") {
				runtime.feedback.resetActivePetPerformance();
			}
		};
		const onPointerDown = (e: PointerEvent) => {
			if (
				runtime.dom.controlsRailRef.current &&
				e.target instanceof Node &&
				runtime.dom.controlsRailRef.current.contains(e.target)
			) {
				return;
			}
			const store = runtime.store.getState();
			if (contextMenu) {
				const menuEl = runtime.dom.contextMenuRef.current;
				if (!menuEl || (e.target instanceof Node && !menuEl.contains(e.target))) {
					store.setField("contextMenu", null);
				}
			}
			if (interactionPanel) {
				const panelEl = runtime.dom.interactionPanelRef.current;
				if (!panelEl || (e.target instanceof Node && !panelEl.contains(e.target))) {
					store.setField("interactionPanel", null);
				}
			}
		};
		const onWindowBlur = () => {
			runtime.interaction.dragState = null;
			// In pet shell mode, opening the owned companion panel HWND transfers foreground focus to panelHwnd;
			// outside-app deactivation dismissal is handled natively by panelHwnd WM_ACTIVATE + __muxiaokuiPetPanelClosed.
			if (!runtime.isPetShell) {
				runtime.store.getState().patch({ contextMenu: null, interactionPanel: null });
			}
		};
		const onWindowPointerUp = () => {
			runtime.interaction.dragState = null;
		};
		window.addEventListener("keydown", onKey);
		window.addEventListener("pointerdown", onPointerDown, true);
		window.addEventListener("blur", onWindowBlur);
		window.addEventListener("pointerup", onWindowPointerUp);
		return () => {
			window.removeEventListener("keydown", onKey);
			window.removeEventListener("pointerdown", onPointerDown, true);
			window.removeEventListener("blur", onWindowBlur);
			window.removeEventListener("pointerup", onWindowPointerUp);
		};
	}, [
		closeMinigameDrawer,
		contextMenu,
		interactionPanel,
		inventoryOpen,
		minigameTrayOpen,
		chatOpen,
		railPanelOpen,
		minigameOpen,
		runtime,
	]);

	const interactionPanelSeq = interactionPanel?.seq ?? 0;
	useLayoutEffect(() => {
		if (runtime.isPetShell || !interactionPanelSeq) return;
		const panelEl = runtime.dom.interactionPanelRef.current;
		if (!panelEl) return;
		const measured = panelEl.getBoundingClientRect();
		const measuredH = Math.ceil(measured.height || PET_INTERACTION_PANEL_ESTIMATED_HEIGHT);
		runtime.store
			.getState()
			.setField("interactionPanelHeight", (prev) => (prev === measuredH ? prev : measuredH));
		panelEl.querySelector<HTMLButtonElement>("button:not(:disabled)")?.focus();
	}, [interactionPanelSeq, runtime]);

	const contextMenuSeq = contextMenu?.seq ?? 0;
	useLayoutEffect(() => {
		if (runtime.isPetShell || !contextMenuSeq) return;
		const menuEl = runtime.dom.contextMenuRef.current;
		if (!menuEl) return;
		const measured = menuEl.getBoundingClientRect();
		const measuredH = Math.ceil(measured.height || PET_MENU_ESTIMATED_HEIGHT);
		runtime.store
			.getState()
			.setField("contextMenuHeight", (prev) => (prev === measuredH ? prev : measuredH));
		menuEl.querySelector<HTMLButtonElement>("button:not(:disabled)")?.focus();
	}, [contextMenuSeq, runtime]);

	const handlePetPointerDown = useCallback(
		(e: ReactPointerEvent<HTMLDivElement>) => {
			if (e.button !== 0) return;
			runtime.interaction.lastInteractionAt = Date.now();
			const store = runtime.store.getState();
			if (store.contextMenu) store.setField("contextMenu", null);
			if (store.interactionPanel) store.setField("interactionPanel", null);
			if (store.railPanelOpen) store.bumpRailCloseSignal();
			runtime.feedback.wakePetHover();
			try {
				e.currentTarget.setPointerCapture(e.pointerId);
			} catch {
				// Ignore synthetic pointer events without an active pointer ID.
			}
			runtime.interaction.dragState = {
				pointerId: e.pointerId,
				startScreenX: e.screenX,
				startScreenY: e.screenY,
				startedDrag: false,
			};
		},
		[runtime],
	);

	const handlePetPointerMove = useCallback(
		(e: ReactPointerEvent<HTMLDivElement>) => {
			runtime.feedback.wakePetHover();
			const drag = runtime.interaction.dragState;
			if (!drag || drag.pointerId !== e.pointerId || drag.startedDrag) return;
			if ((e.buttons & 1) === 0) {
				runtime.interaction.dragState = null;
				return;
			}
			if (
				Math.hypot(e.screenX - drag.startScreenX, e.screenY - drag.startScreenY) >=
				DRAG_THRESHOLD_PX
			) {
				drag.startedDrag = true;
				runtime.feedback.triggerSquashImpulse(-1.15);
				const store = runtime.store.getState();
				if (store.railPanelOpen) store.bumpRailCloseSignal();
				if (store.minigameOpen) closeMinigameDrawer();
				const snap = runtime.engines.ruleRuntime?.getSnapshot() ?? null;
				if (snap !== null && (snap.activeInteractive !== null || snap.activeMove !== null)) {
					runtime.feedback.resetActivePetPerformance();
				}
				store.setField("roamRunState", (prev) =>
					prev.active ? { ...prev, active: false, speed: 0 } : prev,
				);
				postPetBridgeMessage({ type: "pet-drag-start" });
			}
		},
		[closeMinigameDrawer, runtime],
	);

	const handlePetPointerUp = useCallback(
		(e: ReactPointerEvent<HTMLDivElement>) => {
			try {
				if (e.currentTarget.hasPointerCapture(e.pointerId)) {
					e.currentTarget.releasePointerCapture(e.pointerId);
				}
			} catch {
				// Ignore capture release errors.
			}
			const drag = runtime.interaction.dragState;
			runtime.interaction.dragState = null;
			if (!drag || drag.pointerId !== e.pointerId || drag.startedDrag) return;
			const nowMs = Date.now();
			runtime.interaction.lastInteractionAt = nowMs;
			const hitBounds = runtime.engines.live2dEngine?.getModelClientBounds();
			const insideBody =
				hitBounds != null &&
				e.clientX >= hitBounds.x &&
				e.clientX <= hitBounds.x + hitBounds.w &&
				e.clientY >= hitBounds.y &&
				e.clientY <= hitBounds.y + hitBounds.h;

			const ruleRuntime = runtime.engines.ruleRuntime;
			const snap = ruleRuntime?.getSnapshot() ?? null;

			if (ruleRuntime && snap?.activeInteractive !== null) {
				if (!insideBody) return;
				const tapRes = ruleRuntime.feedInteractiveTap(nowMs);
				runtime.feedback.triggerSquashImpulse(
					tapRes.accepted ? (tapRes.comboBurst ? 2.2 : 1.55) : 0.95,
				);
				return;
			}

			if (runtime.engines.live2dEngine?.isClientPointOnModel(e.clientX, e.clientY) !== true) {
				return;
			}

			if (ruleRuntime?.canAcceptActivePoke()) {
				const dispatched = ruleRuntime.dispatchPoke(nowMs);
				runtime.feedback.triggerSquashImpulse(dispatched ? 1.75 : 1.1);
				if (dispatched) return;
			} else {
				runtime.feedback.triggerSquashImpulse(1.1);
			}
			if (anyAdvancedEnabled && (isSpeakingOrBusy || micActive || activeOnboardingHint)) {
				runtime.store.getState().setField("bubbleActive", true);
			}
		},
		[activeOnboardingHint, anyAdvancedEnabled, isSpeakingOrBusy, micActive, runtime],
	);

	const handlePetContextMenu = useCallback(
		(e: ReactMouseEvent<HTMLDivElement>) => {
			if (
				e.target instanceof Element &&
				e.target.closest('input, textarea, [contenteditable="true"]')
			) {
				return;
			}
			e.preventDefault();
			e.stopPropagation();
			openContextMenuAt(e.clientX, e.clientY);
		},
		[openContextMenuAt],
	);

	const handleContextMenuKeyDown = useCallback((e: ReactKeyboardEvent<HTMLElement>) => {
		const items = Array.from(
			e.currentTarget.querySelectorAll<HTMLButtonElement>("button:not(:disabled)"),
		);
		if (items.length === 0) return;
		const activeIdx = items.indexOf(document.activeElement as HTMLButtonElement);
		if (e.key === "ArrowDown") {
			e.preventDefault();
			items[(activeIdx + 1) % items.length]?.focus();
		} else if (e.key === "ArrowUp") {
			e.preventDefault();
			items[(activeIdx - 1 + items.length) % items.length]?.focus();
		} else if (e.key === "Home") {
			e.preventDefault();
			items[0]?.focus();
		} else if (e.key === "End") {
			e.preventDefault();
			items[items.length - 1]?.focus();
		}
	}, []);

	useLayoutEffect(() => {
		runtime.bridge.openContextMenuAt = openContextMenuAt;
	}, [openContextMenuAt, runtime]);

	return {
		openContextMenuAt,
		openInteractionPanelAt,
		handlePetPointerDown,
		handlePetPointerMove,
		handlePetPointerUp,
		handlePetContextMenu,
		handleContextMenuKeyDown,
	};
}
