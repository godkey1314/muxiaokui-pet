import {
	DEFAULT_INTERACTIVE_CATCH_RADIUS_PX,
	DEFAULT_INTERACTIVE_CHASE_SPEED_PX,
	type InteractiveStepSnapshot,
	type PetInteractiveStepConfig,
	extractPetItemFrameRelPath,
	formatScheduleDateKey,
	getPetItemPrimaryImageUrl,
	measureUntransformedClientRect,
} from "@muxiaokui/shared";
import { useEffect, useRef } from "react";
import { useShallow } from "zustand/react/shallow";
import { postPetBridgeMessage } from "../bridge/desktopBridge.ts";
import type { PlayerRuntime } from "../runtime/playerRuntime.ts";
import { usePlayerStore } from "../store/usePlayerStore.ts";
import { computeBrowserChaseTelemetry } from "./browserChaseMath.ts";
import { shouldSuppressIdleInterval } from "./petIdleGuard.ts";

export function usePetGestureTriggers(
	runtime: PlayerRuntime,
	params: {
		activeInteractive: InteractiveStepSnapshot | null;
		activeInteractiveStepKey: string | null;
		activeInteractiveConfig: PetInteractiveStepConfig | null;
		resolveHeadCenterClientPoint: () => { x: number; y: number };
	},
) {
	const {
		activeInteractive,
		activeInteractiveStepKey,
		activeInteractiveConfig,
		resolveHeadCenterClientPoint,
	} = params;
	const hoverStartedAtRef = useRef<number | null>(null);
	const hoverTriggeredRuleIdsRef = useRef<Set<string>>(new Set());
	const chaseRunSeqRef = useRef(0);
	const browserChaseStateRef = useRef({
		lastX: 0,
		lastAtMs: 0,
		lastDir: 1 as -1 | 1,
		caughtCount: 0,
		lastCatchAtMs: 0,
		armed: false,
	});
	const {
		petHovered,
		itemDragging,
		inventoryOpen,
		minigameTrayOpen,
		contextMenu,
		interactionPanel,
		railPanelOpen,
		minigameOpen,
		activeRuleExec,
		petRulesBundleLoaded,
		petRules,
		live2dStatusPhase,
		runtimeEpoch,
		runtimeSnapshotRules,
	} = usePlayerStore(
		useShallow((s) => ({
			petHovered: s.petHovered,
			itemDragging: s.itemDragging,
			inventoryOpen: s.inventoryOpen,
			minigameTrayOpen: s.minigameTrayOpen,
			contextMenu: s.contextMenu,
			interactionPanel: s.interactionPanel,
			railPanelOpen: s.railPanelOpen,
			minigameOpen: s.minigameOpen,
			activeRuleExec: s.runtimeSnapshot.activeExecution,
			petRulesBundleLoaded: s.petRulesBundle.loaded,
			petRules: s.petRulesBundle.rules,
			live2dStatusPhase: s.live2dStatus.phase,
			runtimeEpoch: s.runtimeEpoch,
			runtimeSnapshotRules: s.runtimeSnapshot.rules,
		})),
	);

	// DOM pointermove feeds cursor-orbit rule detection and pointer activity timestamps.
	useEffect(() => {
		const onPointerMove = (e: PointerEvent) => {
			const store = runtime.store.getState();
			if (store.itemDragging || runtime.interaction.dragState?.startedDrag) {
				return;
			}
			const nowMs = Date.now();
			runtime.interaction.lastDomPointerAt = nowMs;
			if (!runtime.flags.orbitBlockedByPanel) {
				const headCenter = resolveHeadCenterClientPoint();
				runtime.engines.ruleRuntime?.feedPointerSample({
					x: e.clientX,
					y: e.clientY,
					anchorX: headCenter.x,
					anchorY: headCenter.y,
					nowMs,
				});
			}
		};
		window.addEventListener("pointermove", onPointerMove, { passive: true });
		return () => {
			window.removeEventListener("pointermove", onPointerMove);
		};
	}, [resolveHeadCenterClientPoint, runtime]);

	// Hover duration rule trigger.
	useEffect(() => {
		if (
			!petHovered ||
			itemDragging ||
			inventoryOpen ||
			minigameTrayOpen ||
			contextMenu !== null ||
			interactionPanel !== null ||
			railPanelOpen ||
			minigameOpen ||
			activeRuleExec !== null
		) {
			hoverStartedAtRef.current = null;
			hoverTriggeredRuleIdsRef.current.clear();
			return;
		}
		const hasHoverRules = petRules.some(
			(r) => r.enabled && r.triggers.some((t) => t.type === "hover_duration"),
		);
		if (!hasHoverRules) return;
		if (hoverStartedAtRef.current === null) {
			hoverStartedAtRef.current = Date.now();
		}
		const timer = window.setInterval(() => {
			if (hoverStartedAtRef.current === null || runtime.store.getState().itemDragging) return;
			const durationMs = Date.now() - hoverStartedAtRef.current;
			const triggered = runtime.engines.ruleRuntime?.dispatchTrigger(
				{ type: "hover_duration", durationMs },
				{ excludeRuleIds: hoverTriggeredRuleIdsRef.current },
			);
			if (triggered) {
				const activeRuleId = runtime.engines.ruleRuntime?.getSnapshot().activeExecution?.ruleId;
				if (activeRuleId) {
					hoverTriggeredRuleIdsRef.current.add(activeRuleId);
				}
			}
		}, 500);
		return () => window.clearInterval(timer);
	}, [
		petHovered,
		itemDragging,
		inventoryOpen,
		minigameTrayOpen,
		contextMenu,
		interactionPanel,
		railPanelOpen,
		minigameOpen,
		activeRuleExec,
		petRules,
		runtime,
	]);

	// Idle interval mini-theater loop (fires only when truly idle and uninterrupted).
	useEffect(() => {
		const hasIdleRules = petRules.some(
			(r) => r.enabled && r.triggers.some((t) => t.type === "idle_interval"),
		);
		if (!hasIdleRules) return;
		const timer = window.setInterval(() => {
			const snap = runtime.engines.ruleRuntime?.getSnapshot();
			const st = runtime.store.getState();
			if (
				!snap ||
				shouldSuppressIdleInterval({
					hasActiveExecution: snap.activeExecution !== null,
					externalLocked: snap.externalLocked,
					conversationBusy: snap.conversationBusy,
					inventoryOpen: st.inventoryOpen,
					minigameTrayOpen: st.minigameTrayOpen,
					itemDragging: st.itemDragging,
					minigameOpen: st.minigameOpen,
					petEdgeState: st.petEdgeState,
				})
			) {
				return;
			}
			const idleMs = Date.now() - runtime.interaction.lastInteractionAt;
			if (runtime.engines.ruleRuntime?.dispatchTrigger({ type: "idle_interval", idleMs })) {
				runtime.interaction.lastInteractionAt = Date.now();
			}
		}, 3000);
		return () => window.clearInterval(timer);
	}, [petRules, runtime]);

	// Trigger holiday greeting & day-scoped headwear once Live2D stage is ready and rules have synced.
	useEffect(() => {
		void runtimeEpoch;
		void runtimeSnapshotRules;
		if (live2dStatusPhase !== "ready" || !petRulesBundleLoaded) return;
		runtime.engines.ruleRuntime?.triggerHolidayIfReady(new Date(), true);
	}, [live2dStatusPhase, petRulesBundleLoaded, runtimeSnapshotRules, runtimeEpoch, runtime]);

	// Daily schedule_time (15s clock check) & midnight rollover holiday check.
	useEffect(() => {
		void runtimeEpoch;
		void runtimeSnapshotRules;
		const runClockChecks = () => {
			const now = new Date();
			const todayKey = formatScheduleDateKey(now);
			runtime.store
				.getState()
				.setField("scheduleDateKey", (prev) => (prev === todayKey ? prev : todayKey));
			runtime.engines.ruleRuntime?.triggerHolidayIfReady(
				now,
				runtime.store.getState().live2dStatus.phase === "ready",
			);
			runtime.engines.ruleRuntime?.checkScheduleTick(now);
		};
		runClockChecks();
		const timer = window.setInterval(runClockChecks, 15_000);
		return () => window.clearInterval(timer);
	}, [runtimeSnapshotRules, runtimeEpoch, runtime]);

	// Synchronize desktop-shell native cursor-chase overlay (or browser dev-mode DOM cursor).
	useEffect(() => {
		if (!activeInteractiveStepKey) return;
		const snap = runtime.engines.ruleRuntime?.getSnapshot();
		const interactiveSnap = snap?.activeInteractive;
		const exec = snap?.activeExecution;
		if (!interactiveSnap || interactiveSnap.mode !== "cursor_chase" || !exec) return;
		const stepConfig =
			exec.currentStep.kind === "interactive" ? (exec.currentStep.interactive ?? null) : null;
		const targetItemId = interactiveSnap.cursorItemId ?? interactiveSnap.triggerItemId;
		const cursorItem = targetItemId
			? (runtime.store.getState().petItems.find((it) => it.id === targetItemId) ?? null)
			: null;
		const primaryUrl = cursorItem ? (getPetItemPrimaryImageUrl(cursorItem) ?? "") : "";
		runtime.interaction.browserChaseImageUrl = primaryUrl;
		browserChaseStateRef.current = {
			lastX: window.innerWidth * 0.5,
			lastAtMs: Date.now(),
			lastDir: 1,
			caughtCount: 0,
			lastCatchAtMs: 0,
			armed: false,
		};
		if (runtime.isPetShell) {
			const runId = `${exec.ruleId.slice(0, 64)}#${++chaseRunSeqRef.current}`;
			runtime.interaction.activeChaseRunId = runId;
			const relPath = extractPetItemFrameRelPath(primaryUrl);
			postPetBridgeMessage({
				type: "pet-set-chase-mode",
				enabled: true,
				sessionId: runId,
				speed: stepConfig?.chaseSpeedPx ?? DEFAULT_INTERACTIVE_CHASE_SPEED_PX,
				catchRadius: stepConfig?.catchRadiusPx ?? DEFAULT_INTERACTIVE_CATCH_RADIUS_PX,
				cursorImage: relPath,
			});
		} else {
			runtime.interaction.activeChaseRunId = "";
			runtime.store.getState().setField("browserChaseCursor", {
				x: window.innerWidth * 0.5,
				y: window.innerHeight * 0.35,
				imageUrl: primaryUrl,
				tiltDeg: 0,
			});
		}
		return () => {
			runtime.feedback.stopChaseOverlayAndBridge();
		};
	}, [activeInteractiveStepKey, runtime]);

	// Browser dev-mode DOM cursor overlay & chase telemetry fallback when desktop shell is absent.
	useEffect(() => {
		if (
			runtime.isPetShell ||
			!activeInteractiveStepKey ||
			activeInteractive?.mode !== "cursor_chase"
		) {
			runtime.store.getState().setField("browserChaseCursor", null);
			return;
		}
		const catchRadius =
			activeInteractiveConfig?.catchRadiusPx ?? DEFAULT_INTERACTIVE_CATCH_RADIUS_PX;
		const maxSpeed = activeInteractiveConfig?.chaseSpeedPx ?? DEFAULT_INTERACTIVE_CHASE_SPEED_PX;
		const onMove = (e: PointerEvent) => {
			const nowMs = Date.now();
			const st = browserChaseStateRef.current;
			const dtSec = Math.max(0.016, Math.min(0.25, (nowMs - st.lastAtMs) / 1000));
			const vx = (e.clientX - st.lastX) / dtSec;
			st.lastX = e.clientX;
			st.lastAtMs = nowMs;
			const tiltDeg = Math.max(-18, Math.min(18, vx * 0.025));
			runtime.store.getState().setField("browserChaseCursor", {
				x: e.clientX,
				y: e.clientY,
				imageUrl: runtime.interaction.browserChaseImageUrl,
				tiltDeg,
			});

			const rootRect = measureUntransformedClientRect(runtime.dom.stageRootRef.current);
			const cx = rootRect ? rootRect.left + rootRect.width * 0.5 : window.innerWidth * 0.5;
			const cy = rootRect ? rootRect.top + rootRect.height * 0.68 : window.innerHeight * 0.68;
			const telemetry = computeBrowserChaseTelemetry({
				cursorX: e.clientX,
				cursorY: e.clientY,
				petAnchorX: cx,
				petAnchorY: cy,
				catchRadius,
				maxSpeed,
				prevDir: st.lastDir,
				armed: st.armed,
				caughtCount: st.caughtCount,
				lastCatchAtMs: st.lastCatchAtMs,
				nowMs,
			});
			st.lastDir = telemetry.dir;
			st.armed = telemetry.armed;
			st.caughtCount = telemetry.caughtCount;
			st.lastCatchAtMs = telemetry.lastCatchAtMs;
			if (telemetry.justCaught) {
				runtime.feedback.triggerSquashImpulse(1.65);
			}
			const nextInteractive = runtime.engines.ruleRuntime?.updateInteractiveChase(
				{
					dir: telemetry.dir,
					speed: telemetry.speed,
					dist: telemetry.dist,
					caughtCount: telemetry.caughtCount,
				},
				nowMs,
			);
			if (nextInteractive?.mode !== "cursor_chase") {
				runtime.store.getState().setField("browserChaseCursor", null);
				return;
			}
		};
		window.addEventListener("pointermove", onMove, { passive: true });
		return () => window.removeEventListener("pointermove", onMove);
	}, [
		activeInteractiveStepKey,
		activeInteractive?.mode,
		activeInteractiveConfig?.catchRadiusPx,
		activeInteractiveConfig?.chaseSpeedPx,
		runtime,
	]);
}
