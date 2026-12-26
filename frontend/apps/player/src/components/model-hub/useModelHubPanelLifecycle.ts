import {
	type Live2DClientRect,
	type PetStageVisualBounds,
	computePetSidePanelLayout,
} from "@muxiaokui/shared";
import { type RefObject, useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import type { CapabilityKind, ModelHubRenderMode } from "./modelHubTypes";

export function useModelHubPanelLifecycle(params: {
	renderMode: ModelHubRenderMode;
	externalOpen?: boolean;
	requestedPanel: CapabilityKind | null;
	onClearRequestedPanel: () => void;
	closeSignal: number;
	onPanelOpenChange?: (open: boolean) => void;
	isPetShell: boolean;
	stageOffsetX: number;
	stageOffsetY: number;
	stageSize?: { width: number; height: number };
	stageVisualBounds?: PetStageVisualBounds;
	avoidOverlayRect?: Live2DClientRect | null;
	panelRef?: RefObject<HTMLElement | null>;
	onRefreshAllSnapshots: () => void;
}) {
	const {
		renderMode,
		externalOpen,
		requestedPanel,
		onClearRequestedPanel,
		closeSignal,
		onPanelOpenChange,
		isPetShell,
		stageOffsetX,
		stageOffsetY,
		stageSize,
		stageVisualBounds,
		avoidOverlayRect,
		panelRef,
		onRefreshAllSnapshots,
	} = params;

	const [internalOpen, setInternalOpen] = useState(renderMode === "card_only");
	const panelOpen = externalOpen !== undefined ? externalOpen : internalOpen;
	const [activeTab, setActiveTab] = useState<CapabilityKind>(requestedPanel ?? "brain");
	const activePanel: CapabilityKind | null =
		renderMode === "orb_only" ? null : panelOpen ? activeTab : null;

	const containerRef = useRef<HTMLDivElement | null>(null);
	const anchorBtnRef = useRef<HTMLButtonElement | null>(null);
	const internalPanelRef = useRef<HTMLElement | null>(null);
	const wasPanelOpenRef = useRef(false);
	const lastCloseSignalRef = useRef(closeSignal);
	const isComposingRef = useRef(false);

	const setMergedPanelRef = useCallback(
		(el: HTMLElement | null) => {
			internalPanelRef.current = el;
			if (panelRef) {
				(panelRef as { current: HTMLElement | null }).current = el;
			}
		},
		[panelRef],
	);

	const [cardPos, setCardPos] = useState<{
		x: number;
		y: number;
		width: number;
		height: number;
	} | null>(null);

	const requestPanelOpen = useCallback(
		(next: boolean) => {
			if (externalOpen === undefined) {
				setInternalOpen(next);
			}
			onPanelOpenChange?.(next);
		},
		[externalOpen, onPanelOpenChange],
	);

	useEffect(() => {
		if (!requestedPanel) {
			return;
		}
		if (renderMode === "orb_only") {
			if (!panelOpen) {
				onPanelOpenChange?.(true);
			}
			return;
		}
		setActiveTab(requestedPanel);
		requestPanelOpen(true);
		onRefreshAllSnapshots();
		onClearRequestedPanel();
	}, [
		requestedPanel,
		renderMode,
		panelOpen,
		onPanelOpenChange,
		requestPanelOpen,
		onClearRequestedPanel,
		onRefreshAllSnapshots,
	]);

	useLayoutEffect(() => {
		if (closeSignal === lastCloseSignalRef.current) {
			return;
		}
		lastCloseSignalRef.current = closeSignal;
		if (closeSignal > 0) {
			requestPanelOpen(false);
		}
	}, [closeSignal, requestPanelOpen]);

	useLayoutEffect(() => {
		if (externalOpen === undefined) {
			onPanelOpenChange?.(internalOpen);
		}
	}, [externalOpen, internalOpen, onPanelOpenChange]);

	useEffect(() => {
		if (!panelOpen || renderMode === "orb_only") {
			return;
		}
		const handleKeyDown = (e: KeyboardEvent) => {
			if (e.key === "Escape" && !e.isComposing && !isComposingRef.current) {
				requestPanelOpen(false);
			}
		};
		document.addEventListener("keydown", handleKeyDown);
		return () => {
			document.removeEventListener("keydown", handleKeyDown);
		};
	}, [panelOpen, renderMode, requestPanelOpen]);

	useLayoutEffect(() => {
		if (!panelOpen || renderMode !== "inline" || !stageVisualBounds) {
			setCardPos(null);
			return;
		}
		const recompute = () => {
			const vpW = typeof window !== "undefined" ? window.innerWidth : stageSize?.width || 460;
			const vpH =
				isPetShell && stageSize && stageSize.height > 0
					? stageSize.height
					: typeof window !== "undefined"
						? window.innerHeight
						: 620;
			const pad = 10;
			const panelH = Math.min(364, Math.max(280, vpH - pad * 2));
			const panelW = Math.min(544, Math.max(320, vpW - pad * 2));
			const next = computePetSidePanelLayout({
				viewportWidth: vpW,
				viewportHeight: vpH,
				panelWidth: panelW,
				panelHeight: panelH,
				expandSide: "none",
				stageOffsetX,
				stageOffsetY,
				stageVisualBounds,
				avoidOverlayRect,
				padPx: pad,
			});
			setCardPos((prev) =>
				prev &&
				prev.x === next.x &&
				prev.y === next.y &&
				prev.width === next.width &&
				prev.height === next.height
					? prev
					: next,
			);
		};
		recompute();
		const rafId = window.requestAnimationFrame(recompute);
		window.addEventListener("resize", recompute);
		return () => {
			window.cancelAnimationFrame(rafId);
			window.removeEventListener("resize", recompute);
		};
	}, [
		panelOpen,
		renderMode,
		isPetShell,
		stageOffsetX,
		stageOffsetY,
		stageSize,
		stageVisualBounds,
		avoidOverlayRect,
	]);

	useEffect(() => {
		if (renderMode === "orb_only") {
			return;
		}
		if (panelOpen) {
			if (!wasPanelOpenRef.current) {
				wasPanelOpenRef.current = true;
				const el = internalPanelRef.current;
				if (el && !el.contains(document.activeElement)) {
					el.focus({ preventScroll: true });
				}
			}
			return;
		}
		if (!panelOpen && wasPanelOpenRef.current) {
			wasPanelOpenRef.current = false;
			if (renderMode === "inline" && typeof document !== "undefined" && document.hasFocus()) {
				const active = document.activeElement;
				if (!active || active === document.body) {
					anchorBtnRef.current?.focus({ preventScroll: true });
				}
			}
		}
	}, [panelOpen, renderMode]);

	const selectCapabilityTab = useCallback(
		(kind: CapabilityKind) => {
			setActiveTab(kind);
			requestPanelOpen(true);
			onRefreshAllSnapshots();
		},
		[requestPanelOpen, onRefreshAllSnapshots],
	);

	const handleToggleHub = useCallback(() => {
		const next = !panelOpen;
		requestPanelOpen(next);
		if (next && renderMode !== "orb_only") {
			onRefreshAllSnapshots();
		}
	}, [panelOpen, renderMode, requestPanelOpen, onRefreshAllSnapshots]);

	return {
		panelOpen,
		activeTab,
		activePanel,
		cardPos,
		containerRef,
		anchorBtnRef,
		isComposingRef,
		setMergedPanelRef,
		requestPanelOpen,
		selectCapabilityTab,
		handleToggleHub,
	};
}
