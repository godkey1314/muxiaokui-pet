import {
	PET_STAGE_HEADROOM_PX,
	PET_STAGE_MIN_WIDTH,
	invertDesktopShellGazeToStagePoint,
	measureUntransformedClientRect,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useRef } from "react";
import type {
	PetPhysicsBridgeEvent,
	PetShellStatusBridgeEvent,
	PetWindow,
} from "../bridge/desktopBridge.ts";
import { DOM_POINTER_PRIORITY_WINDOW_MS } from "../constants/petLayout.ts";
import type { PlayerRuntime } from "../runtime/playerRuntime.ts";
import {
	type PhysicsLocalRefs,
	handlePetEdgeStateChange,
	handlePetPhysicsEvent,
} from "./desktopPhysicsEvents.ts";

export function useDesktopPhysicsBridge(
	runtime: PlayerRuntime,
	params: { measureModelBoundsInStage: () => void },
) {
	const { measureModelBoundsInStage } = params;
	const localRef = useRef<PhysicsLocalRefs>({
		hopGazeHoldUntil: 0,
		prevCtrlOverride: false,
	});
	const viewportSyncRafRef = useRef<number | null>(null);

	const resolveHeadCenterClientPoint = useCallback((): { x: number; y: number } => {
		const head = runtime.headBus.headTransformRef.current;
		if (head && head.headWidth > 0 && head.headHeight > 0) {
			const hostRect = measureUntransformedClientRect(runtime.dom.live2dHostRef.current);
			const hostLeft = hostRect?.left ?? 0;
			const hostTop = hostRect?.top ?? PET_STAGE_HEADROOM_PX;
			return {
				x: hostLeft + head.centerX,
				y: hostTop + head.centerY - head.headHeight * 0.13,
			};
		}
		const bounds = runtime.engines.live2dEngine?.getModelClientBounds() ?? null;
		if (bounds) {
			return { x: bounds.x + bounds.w * 0.5, y: bounds.y + bounds.h * 0.34 };
		}
		return { x: window.innerWidth * 0.5, y: window.innerHeight * 0.38 };
	}, [runtime]);

	// Register global cross-screen gaze, desktop-shell inverse orbit dizziness, and native hooks.
	useEffect(() => {
		const w = window as PetWindow;
		w.__muxiaokuiPetGaze = (nx: number, ny: number) => {
			const nowMs = Date.now();
			const store = runtime.store.getState();
			if (
				!store.itemDragging &&
				!runtime.interaction.dragState?.startedDrag &&
				!runtime.flags.orbitBlockedByPanel &&
				nowMs - runtime.interaction.lastDomPointerAt >= DOM_POINTER_PRIORITY_WINDOW_MS
			) {
				const rootRect = measureUntransformedClientRect(runtime.dom.stageRootRef.current);
				const stagePt = invertDesktopShellGazeToStagePoint(
					nx,
					ny,
					rootRect?.width || store.stageSize.width || PET_STAGE_MIN_WIDTH,
					rootRect?.height || window.innerHeight,
				);
				const headCenter = resolveHeadCenterClientPoint();
				runtime.engines.ruleRuntime?.feedPointerSample({
					x: stagePt.x + (rootRect?.left ?? 0),
					y: stagePt.y + (rootRect?.top ?? 0),
					anchorX: headCenter.x,
					anchorY: headCenter.y,
					nowMs,
				});
			}
			if (store.itemDragging) {
				return;
			}
			if (
				runtime.engines.ruleRuntime?.getSnapshot().activeStepResolution?.stageEffect ===
				"head_wobble"
			) {
				return;
			}
			const state = runtime.flags.companionPetState;
			if (
				(state !== "idle" && state !== "listening") ||
				nowMs < localRef.current.hopGazeHoldUntil
			) {
				return;
			}
			runtime.engines.live2dEngine?.setExternalLookAt(nx, ny);
		};
		w.__muxiaokuiPetHover = (inside: boolean) => {
			if (!inside) {
				runtime.feedback.schedulePetHoverLeave();
			}
		};
		w.__muxiaokuiPetEdgeState = (rawState: string) => handlePetEdgeStateChange(runtime, rawState);
		w.__muxiaokuiPetViewportSync = () => {
			const syncStageMetrics = () => {
				const rect = measureUntransformedClientRect(runtime.dom.stageRootRef.current);
				if (rect) {
					const wPx = Math.round(rect.width);
					const hPx = Math.round(rect.height);
					const leftPx = Math.round(rect.left);
					const topPx = Math.round(rect.top);
					if (wPx > 0 && hPx > 0) {
						const store = runtime.store.getState();
						store.setField("stageSize", (prev) =>
							prev.width === wPx && prev.height === hPx ? prev : { width: wPx, height: hPx },
						);
						store.setField("stageOrigin", (prev) =>
							prev.left === leftPx && prev.top === topPx ? prev : { left: leftPx, top: topPx },
						);
						const hostRect = measureUntransformedClientRect(runtime.dom.live2dHostRef.current);
						runtime.interaction.live2dHostRect = hostRect
							? { left: hostRect.left, top: hostRect.top }
							: { left: rect.left, top: rect.top + PET_STAGE_HEADROOM_PX };
					}
				}
				runtime.engines.live2dEngine?.resize();
				measureModelBoundsInStage();
				runtime.bridge.syncPetHitRects();
			};
			syncStageMetrics();
			if (viewportSyncRafRef.current !== null) {
				window.cancelAnimationFrame(viewportSyncRafRef.current);
			}
			viewportSyncRafRef.current = window.requestAnimationFrame(() => {
				viewportSyncRafRef.current = null;
				syncStageMetrics();
			});
		};
		w.__muxiaokuiPetPhysics = (ev: PetPhysicsBridgeEvent) =>
			handlePetPhysicsEvent(runtime, localRef.current, ev);
		w.__muxiaokuiPetShellStatus = (st: PetShellStatusBridgeEvent) => {
			if (!st || typeof st !== "object") {
				return;
			}
			const store = runtime.store.getState();
			if (typeof st.fullscreenFade === "boolean") {
				store.setField("fullscreenFaded", st.fullscreenFade);
			}
			if (typeof st.clickThroughLocked === "boolean") {
				store.setField("clickThroughLocked", st.clickThroughLocked);
			}
			if (typeof st.ctrlOverride === "boolean") {
				if (st.ctrlOverride && !localRef.current.prevCtrlOverride && st.clickThroughLocked) {
					runtime.feedback.showPetToast("已按住右 Ctrl · 可临时操作或右键关闭穿透", 2200);
				}
				localRef.current.prevCtrlOverride = st.ctrlOverride;
			}
		};
		return () => {
			if (viewportSyncRafRef.current !== null) {
				window.cancelAnimationFrame(viewportSyncRafRef.current);
				viewportSyncRafRef.current = null;
			}
			w.__muxiaokuiPetGaze = undefined;
			w.__muxiaokuiPetHover = undefined;
			w.__muxiaokuiPetEdgeState = undefined;
			w.__muxiaokuiPetViewportSync = undefined;
			w.__muxiaokuiPetPhysics = undefined;
			w.__muxiaokuiPetShellStatus = undefined;
		};
	}, [measureModelBoundsInStage, resolveHeadCenterClientPoint, runtime]);

	return { resolveHeadCenterClientPoint };
}
