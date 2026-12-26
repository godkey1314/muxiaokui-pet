import {
	type CompanionPetState,
	type Live2DClientRect,
	Live2DStageEngine,
	PET_REFERENCE_STAGE_HEIGHT,
	PET_REFERENCE_STAGE_WIDTH,
	PET_STAGE_HEADROOM_PX,
	type PetAiChatState,
	computePetStageLogicalSize,
	formatExpressionLabel,
	formatMotionGroupLabel,
	measureUntransformedClientRect,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef } from "react";
import { useShallow } from "zustand/react/shallow";
import { postPetBridgeMessage } from "../bridge/desktopBridge.ts";
import type { PlayerRuntime } from "../runtime/playerRuntime.ts";
import { usePlayerStore } from "../store/usePlayerStore.ts";

function sameRect(a: Live2DClientRect | null, b: Live2DClientRect | null): boolean {
	if (a === b) return true;
	return a !== null && b !== null && a.x === b.x && a.y === b.y && a.w === b.w && a.h === b.h;
}

function toStageLocalRect(
	raw: Live2DClientRect | null,
	rootEl: HTMLElement | null,
): Live2DClientRect | null {
	if (!raw) return null;
	const rootRect = measureUntransformedClientRect(rootEl);
	return {
		x: Math.round(raw.x - (rootRect?.left ?? 0)),
		y: Math.round(raw.y - (rootRect?.top ?? 0)),
		w: Math.round(raw.w),
		h: Math.round(raw.h),
	};
}

export function useLive2DStage(
	runtime: PlayerRuntime,
	params: {
		micActive: boolean;
		suppressMicSilenceAlert: boolean;
		isPreparing: boolean;
	},
) {
	const { micActive, suppressMicSilenceAlert, isPreparing } = params;
	const exprIndexRef = useRef(0);
	const motionIndexRef = useRef(0);
	const lastSentStageSizeRef = useRef<{ width: number; height: number } | null>(null);
	const {
		activeLive2D,
		live2dStatusPhase,
		modelGeometry,
		stageMediaPhase,
		voiceCallPhase,
		subtitle,
		generating,
		sending,
		micSilentAlert,
		aiChatEnabled,
		activePackDouyinUrl,
	} = usePlayerStore(
		useShallow((s) => ({
			activeLive2D: s.activeLive2D,
			live2dStatusPhase: s.live2dStatus.phase,
			modelGeometry: s.modelGeometry,
			stageMediaPhase: s.stageMedia.phase,
			voiceCallPhase: s.voiceCallPhase,
			subtitle: s.subtitle,
			generating: s.generating,
			sending: s.sending,
			micSilentAlert: s.micSilentAlert,
			aiChatEnabled: s.companionFeatures.aiChatEnabled,
			activePackDouyinUrl: s.activePackDouyinUrl,
		})),
	);

	// Mount headless PixiJS + Cubism 4 Live2D stage renderer once.
	useEffect(() => {
		const host = runtime.dom.live2dHostRef.current;
		if (!host) {
			return;
		}
		const engine = new Live2DStageEngine(host, {
			gazeSource: runtime.isPetShell ? "external" : "dom",
			fillRatio: 0.92,
			referenceStageSize: {
				width: PET_REFERENCE_STAGE_WIDTH,
				height: PET_REFERENCE_STAGE_HEIGHT,
			},
			onStatusChange: (status) => {
				const store = runtime.store.getState();
				store.setField("live2dStatus", status);
			},
			onLayoutChange: (raw) => {
				const next = toStageLocalRect(raw, runtime.dom.stageRootRef.current);
				const store = runtime.store.getState();
				store.setField("modelBounds", (prev) => (sameRect(prev, next) ? prev : next));
				const canvasSize = engine.getModelCanvasSize();
				if (canvasSize) {
					const frac = engine.getVisibleFraction();
					store.setField("modelGeometry", (prev) => {
						if (
							prev?.width === canvasSize.width &&
							prev.height === canvasSize.height &&
							prev.visibleFraction.left === frac.left &&
							prev.visibleFraction.top === frac.top &&
							prev.visibleFraction.right === frac.right &&
							prev.visibleFraction.bottom === frac.bottom
						)
							return prev;
						return { width: canvasSize.width, height: canvasSize.height, visibleFraction: frac };
					});
				}
				runtime.bridge.syncPetHitRects();
			},
			onFrameTransform: (tf) => {
				runtime.headBus.headTransformRef.current = tf;
				for (const listener of runtime.headBus.listeners) {
					listener(tf);
				}
			},
		});
		runtime.engines.live2dEngine = engine;
		return () => {
			runtime.headBus.headTransformRef.current = null;
			for (const listener of runtime.headBus.listeners) {
				listener(null);
			}
			engine.dispose();
			if (runtime.engines.live2dEngine === engine) {
				runtime.engines.live2dEngine = null;
			}
		};
	}, [runtime]);

	// Reload Live2D model only when identity/version or URL changes; apply framing seamlessly in place.
	const live2dModelKey = activeLive2D
		? `${activeLive2D.id}:${activeLive2D.versionTag}:${activeLive2D.modelUrl}`
		: "";
	const live2dId = activeLive2D?.id ?? "";
	const live2dUrl = activeLive2D?.modelUrl ?? "";
	const live2dLipSyncKey = (activeLive2D?.lipSyncParams ?? []).join(",");
	const live2dExprKey = (activeLive2D?.expressions ?? []).join("\u0000");
	const live2dMotionKey = (activeLive2D?.motionGroups ?? []).join("\u0000");
	const live2dDisplayRef = useRef(activeLive2D?.display ?? null);
	useLayoutEffect(() => {
		live2dDisplayRef.current = activeLive2D?.display ?? null;
	}, [activeLive2D?.display]);

	useEffect(() => {
		const engine = runtime.engines.live2dEngine;
		if (!engine || !live2dModelKey || !live2dUrl) {
			return;
		}
		void engine.load({
			id: live2dId,
			modelUrl: live2dUrl,
			display: live2dDisplayRef.current,
			lipSyncParams: live2dLipSyncKey ? live2dLipSyncKey.split(",") : [],
		});
	}, [live2dModelKey, live2dId, live2dUrl, live2dLipSyncKey, runtime]);

	const measureModelBoundsInStage = useCallback(() => {
		const raw = runtime.engines.live2dEngine?.getModelVisualBounds() ?? null;
		const next = toStageLocalRect(raw, runtime.dom.stageRootRef.current);
		runtime.store
			.getState()
			.setField("modelBounds", (prev) => (sameRect(prev, next) ? prev : next));
	}, [runtime]);

	// Track actual pet stage dimensions so chrome hugs the character.
	useEffect(() => {
		const root = runtime.dom.stageRootRef.current;
		if (!root) {
			return;
		}
		const updateSize = () => {
			const rect = measureUntransformedClientRect(root);
			if (rect) {
				const w = Math.round(rect.width);
				const h = Math.round(rect.height);
				const left = Math.round(rect.left);
				const top = Math.round(rect.top);
				if (w > 0 && h > 0) {
					const hostRect = measureUntransformedClientRect(runtime.dom.live2dHostRef.current);
					runtime.interaction.live2dHostRect = hostRect
						? { left: hostRect.left, top: hostRect.top }
						: { left: rect.left, top: rect.top + PET_STAGE_HEADROOM_PX };
					const store = runtime.store.getState();
					store.setField("stageSize", (prev) =>
						prev.width === w && prev.height === h ? prev : { width: w, height: h },
					);
					store.setField("stageOrigin", (prev) =>
						prev.left === left && prev.top === top ? prev : { left, top },
					);
				}
			}
			measureModelBoundsInStage();
		};
		updateSize();
		const observer = typeof ResizeObserver !== "undefined" ? new ResizeObserver(updateSize) : null;
		observer?.observe(root);
		window.addEventListener("resize", updateSize);
		return () => {
			observer?.disconnect();
			window.removeEventListener("resize", updateSize);
		};
	}, [measureModelBoundsInStage, runtime]);

	const live2dScale = activeLive2D?.display.scale;
	const live2dOffsetX = activeLive2D?.display.offsetX;
	const live2dOffsetY = activeLive2D?.display.offsetY;
	useEffect(() => {
		if (live2dScale != null && live2dOffsetX != null && live2dOffsetY != null) {
			runtime.engines.live2dEngine?.setDisplay({
				scale: live2dScale,
				offsetX: live2dOffsetX,
				offsetY: live2dOffsetY,
			});
			measureModelBoundsInStage();
			runtime.bridge.syncPetHitRects();
		}
	}, [live2dScale, live2dOffsetX, live2dOffsetY, measureModelBoundsInStage, runtime]);

	// Dynamically adapt transparent desktop-pet base window dimensions for enlarged scales (>= 1.0x).
	useEffect(() => {
		if (!runtime.isPetShell || !modelGeometry) {
			return;
		}
		const target = computePetStageLogicalSize({
			modelWidth: modelGeometry.width,
			modelHeight: modelGeometry.height,
			display:
				live2dScale != null && live2dOffsetX != null && live2dOffsetY != null
					? { scale: live2dScale, offsetX: live2dOffsetX, offsetY: live2dOffsetY }
					: runtime.store.getState().activeLive2D?.display,
			visibleFraction: modelGeometry.visibleFraction,
			fillRatio: 0.92,
			referenceStageWidth: PET_REFERENCE_STAGE_WIDTH,
			referenceStageHeight: PET_REFERENCE_STAGE_HEIGHT,
			headroomPx: PET_STAGE_HEADROOM_PX,
			railButtonCount: activePackDouyinUrl ? 8 : 7,
		});
		const prevSent = lastSentStageSizeRef.current;
		if (prevSent && prevSent.width === target.width && prevSent.height === target.height) {
			return;
		}
		lastSentStageSizeRef.current = target;
		postPetBridgeMessage({
			type: "pet-set-stage-size",
			width: target.width,
			height: target.height,
		});
	}, [modelGeometry, live2dScale, live2dOffsetX, live2dOffsetY, activePackDouyinUrl, runtime]);

	useEffect(() => {
		if (live2dStatusPhase !== "ready") {
			runtime.store.getState().patch({ modelBounds: null, modelGeometry: null });
			return;
		}
		const rafId = window.requestAnimationFrame(() => {
			const engine = runtime.engines.live2dEngine;
			const canvasSize = engine?.getModelCanvasSize() ?? null;
			if (engine && canvasSize) {
				runtime.store.getState().setField("modelGeometry", {
					width: canvasSize.width,
					height: canvasSize.height,
					visibleFraction: engine.getVisibleFraction(),
				});
			}
			measureModelBoundsInStage();
			runtime.bridge.syncPetHitRects();
		});
		return () => window.cancelAnimationFrame(rafId);
	}, [live2dStatusPhase, measureModelBoundsInStage, runtime]);

	const handleRetryLive2D = useCallback(() => {
		runtime.store.getState().setField("live2dStatus", (prev) => ({
			phase: "loading",
			modelId: prev.modelId,
			error: null,
		}));
		runtime.bridge.refreshActiveLive2D(true);
		void runtime.engines.live2dEngine?.reload();
	}, [runtime]);

	const handleCycleExpression = useCallback(() => {
		const exprs = runtime.store.getState().activeLive2D?.expressions ?? [];
		if (exprs.length === 0) {
			runtime.feedback.showPetToast("当前形象未配置表情列表");
			return;
		}
		const idx = exprIndexRef.current % exprs.length;
		exprIndexRef.current = idx + 1;
		const name = exprs[idx];
		if (name) {
			runtime.stageCue.applyManualExpression(name);
			runtime.feedback.showPetToast(
				`已切换表情 · ${formatExpressionLabel(name, runtime.store.getState().activeLive2D?.labels)}`,
			);
		}
	}, [runtime]);

	const handleTriggerMotion = useCallback(() => {
		const groups = runtime.store.getState().activeLive2D?.motionGroups ?? [];
		const interactiveGroups = groups.filter((g) => g.toLowerCase() !== "idle");
		const pool = interactiveGroups.length > 0 ? interactiveGroups : groups;
		if (pool.length > 0) {
			const idx = motionIndexRef.current % pool.length;
			motionIndexRef.current = idx + 1;
			const group = pool[idx];
			if (group) {
				void runtime.engines.live2dEngine?.playMotion(group);
				runtime.feedback.showPetToast(
					`互动动作 · ${formatMotionGroupLabel(group, runtime.store.getState().activeLive2D?.labels)}`,
				);
				return;
			}
		}
		runtime.feedback.showPetToast("当前形象未配置动作组");
	}, [runtime]);

	const companionPetState: CompanionPetState = useMemo(() => {
		if (stageMediaPhase === "speaking") return "speaking";
		if (voiceCallPhase === "speaking") return "hearing";
		const hasVisibleReplyText = subtitle.trim().length > 0;
		if (
			sending ||
			voiceCallPhase === "transcribing" ||
			(generating && !hasVisibleReplyText) ||
			(stageMediaPhase === "synthesizing" && !hasVisibleReplyText)
		) {
			return "thinking";
		}
		if (micActive && micSilentAlert && !suppressMicSilenceAlert) return "mic_silent";
		if (isPreparing) return "preparing";
		if (micActive && voiceCallPhase === "listening") return "listening";
		return "idle";
	}, [
		stageMediaPhase,
		voiceCallPhase,
		subtitle,
		generating,
		sending,
		micActive,
		micSilentAlert,
		suppressMicSilenceAlert,
		isPreparing,
	]);
	const isConversationBusy = Boolean(
		generating ||
			sending ||
			stageMediaPhase !== "idle" ||
			voiceCallPhase === "speaking" ||
			voiceCallPhase === "transcribing",
	);

	useLayoutEffect(() => {
		runtime.flags.companionPetState = companionPetState;
		runtime.flags.isConversationBusy = isConversationBusy;
	}, [companionPetState, isConversationBusy, runtime]);

	// Bind optional AI chat linkage (`ai_chat_state`); visuals stay purely rule-driven.
	useEffect(() => {
		void live2dModelKey;
		void live2dExprKey;
		void live2dMotionKey;
		if (live2dStatusPhase !== "ready") {
			runtime.stageCue.resetOnStageNotReady();
			return;
		}
		const mappedAiState: PetAiChatState | null =
			aiChatEnabled &&
			(companionPetState === "thinking" ||
				companionPetState === "speaking" ||
				companionPetState === "listening")
				? companionPetState
				: null;
		runtime.engines.ruleRuntime?.dismissStateBoundRule("ai_chat_state", mappedAiState);
		if (mappedAiState !== null) {
			runtime.engines.ruleRuntime?.dispatchAiChatState(mappedAiState);
		}
	}, [
		aiChatEnabled,
		companionPetState,
		live2dExprKey,
		live2dModelKey,
		live2dMotionKey,
		live2dStatusPhase,
		runtime,
	]);

	return {
		companionPetState,
		isConversationBusy,
		measureModelBoundsInStage,
		handleRetryLive2D,
		handleCycleExpression,
		handleTriggerMotion,
	};
}
