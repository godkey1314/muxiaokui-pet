import { computeSquashStretchTransform } from "@muxiaokui/shared";
import type { PetPhysicsBridgeEvent } from "../bridge/desktopBridge.ts";
import type { PlayerRuntime } from "../runtime/playerRuntime.ts";

export interface PhysicsLocalRefs {
	hopGazeHoldUntil: number;
	prevCtrlOverride: boolean;
}

export function handlePetEdgeStateChange(runtime: PlayerRuntime, rawState: string): void {
	if (
		rawState !== "normal" &&
		rawState !== "snapped_bottom" &&
		rawState !== "peek_left" &&
		rawState !== "peek_right"
	) {
		return;
	}
	const store = runtime.store.getState();
	const prevState = store.petEdgeState;
	const wasPeek = prevState === "peek_left" || prevState === "peek_right";
	const nowPeek = rawState === "peek_left" || rawState === "peek_right";
	if (wasPeek && !nowPeek) {
		runtime.interaction.lastInteractionAt = Date.now();
	}
	store.setField("petEdgeState", rawState);

	if (rawState === prevState) {
		return;
	}
	const ruleRuntime = runtime.engines.ruleRuntime;
	if (!ruleRuntime) {
		return;
	}
	if (wasPeek && !nowPeek) {
		ruleRuntime.dismissStateBoundRule(
			"desktop_state",
			rawState === "snapped_bottom" ? "snapped_bottom" : null,
			undefined,
			"completed",
			"edge_peek",
		);
	} else if (prevState === "snapped_bottom" && rawState !== "snapped_bottom") {
		ruleRuntime.dismissStateBoundRule(
			"desktop_state",
			nowPeek ? "edge_peek" : null,
			undefined,
			"completed",
			"snapped_bottom",
		);
	}

	if (nowPeek && !wasPeek) {
		ruleRuntime.dispatchTrigger({ type: "desktop_state", desktopState: "edge_peek" });
	} else if (rawState === "snapped_bottom" && prevState !== "snapped_bottom") {
		ruleRuntime.dispatchTrigger({ type: "desktop_state", desktopState: "snapped_bottom" });
	}
}

export function handlePetPhysicsEvent(
	runtime: PlayerRuntime,
	local: PhysicsLocalRefs,
	ev: PetPhysicsBridgeEvent,
): void {
	if (!ev || typeof ev !== "object" || typeof ev.kind !== "string") {
		return;
	}
	const reducedMotion =
		typeof window !== "undefined" &&
		typeof window.matchMedia === "function" &&
		window.matchMedia("(prefers-reduced-motion: reduce)").matches;
	const store = runtime.store.getState();
	const stopRoam = () =>
		store.setField("roamRunState", (prev) =>
			prev.active ? { ...prev, active: false, speed: 0 } : prev,
		);
	const isActiveChase = () =>
		Boolean(
			runtime.interaction.activeChaseRunId && ev.sessionId === runtime.interaction.activeChaseRunId,
		);
	const isStaleMove = () =>
		Boolean(ev.sessionId) &&
		ev.sessionId !== (runtime.engines.ruleRuntime?.getSnapshot().activeMove?.moveId ?? "");

	switch (ev.kind) {
		case "drag_sway": {
			stopRoam();
			const tilt =
				!reducedMotion && typeof ev.tiltDeg === "number" && Number.isFinite(ev.tiltDeg)
					? Math.max(-16, Math.min(16, ev.tiltDeg))
					: 0;
			runtime.interaction.dragTiltDeg = tilt;
			const el = runtime.dom.stagePhysicsElRef.current;
			if (el && !runtime.feedback.isSquashing()) {
				el.style.transform =
					Math.abs(tilt) < 0.05
						? ""
						: computeSquashStretchTransform({ squash: 0, tiltDeg: tilt }).cssTransform;
			}
			break;
		}
		case "throw_start":
			stopRoam();
			runtime.interaction.dragTiltDeg = 0;
			runtime.feedback.triggerSquashImpulse(-1.4);
			runtime.engines.ruleRuntime?.dispatchTrigger({
				type: "desktop_state",
				desktopState: "airborne",
			});
			break;
		case "air_end":
			runtime.interaction.dragTiltDeg = 0;
			runtime.engines.ruleRuntime?.dismissStateBoundRule(
				"desktop_state",
				null,
				undefined,
				"cancelled",
				"airborne",
			);
			break;
		case "wall_bounce":
			runtime.feedback.triggerSquashImpulse(1.5);
			break;
		case "land":
			runtime.interaction.dragTiltDeg = 0;
			runtime.feedback.triggerSquashImpulse(1.6);
			if (ev.reason !== "bounce") {
				runtime.engines.ruleRuntime?.dismissStateBoundRule(
					"desktop_state",
					null,
					undefined,
					"completed",
					"airborne",
				);
				runtime.engines.ruleRuntime?.dispatchTrigger({
					type: "desktop_state",
					desktopState: "landed",
				});
			}
			break;
		case "land_hard":
			runtime.interaction.dragTiltDeg = 0;
			runtime.feedback.triggerSquashImpulse(2.4);
			runtime.engines.ruleRuntime?.dismissStateBoundRule(
				"desktop_state",
				null,
				undefined,
				"completed",
				"airborne",
			);
			runtime.engines.ruleRuntime?.dispatchTrigger({
				type: "desktop_state",
				desktopState: "landed_hard",
			});
			break;
		case "roam_start": {
			if (isStaleMove()) break;
			const dir =
				typeof ev.dir === "number" && Number.isFinite(ev.dir) && ev.dir !== 0 ? ev.dir : 1;
			const spd = typeof ev.speed === "number" && Number.isFinite(ev.speed) ? ev.speed : 110;
			store.setField("roamRunState", { active: true, dir: dir < 0 ? -1 : 1, speed: spd });
			if (runtime.flags.companionPetState === "idle") {
				local.hopGazeHoldUntil = Date.now() + 800;
				runtime.engines.live2dEngine?.setExternalLookAt(dir > 0 ? 0.5 : -0.5, 0.04);
			}
			break;
		}
		case "walk_step": {
			if (isStaleMove()) break;
			const dir =
				typeof ev.dir === "number" && Number.isFinite(ev.dir) && ev.dir !== 0 ? ev.dir : 1;
			const spd = typeof ev.speed === "number" && Number.isFinite(ev.speed) ? ev.speed : 110;
			const normDir: -1 | 1 = dir < 0 ? -1 : 1;
			store.setField("roamRunState", (prev) =>
				prev.active && prev.dir === normDir && Math.abs(prev.speed - spd) < 8
					? prev
					: { active: true, dir: normDir, speed: spd },
			);
			if (runtime.flags.companionPetState === "idle") {
				local.hopGazeHoldUntil = Date.now() + 550;
				runtime.engines.live2dEngine?.setExternalLookAt(dir > 0 ? 0.45 : -0.45, 0.04);
			}
			break;
		}
		case "move_end":
			runtime.feedback.handleMoveBridgeEnded(ev.sessionId, ev.reason);
			break;
		case "chase_start": {
			if (!isActiveChase()) break;
			const dir =
				typeof ev.dir === "number" && Number.isFinite(ev.dir) && ev.dir !== 0 ? ev.dir : 1;
			runtime.engines.ruleRuntime?.updateInteractiveChase(
				{ dir, speed: ev.speed ?? 0 },
				Date.now(),
			);
			break;
		}
		case "chase_step": {
			if (!isActiveChase()) break;
			const dir =
				typeof ev.dir === "number" && Number.isFinite(ev.dir) && ev.dir !== 0 ? ev.dir : 1;
			const spd = typeof ev.speed === "number" && Number.isFinite(ev.speed) ? ev.speed : 0;
			const nextInteractive = runtime.engines.ruleRuntime?.updateInteractiveChase(
				{ dir, speed: spd, dist: ev.dist, caughtCount: ev.caughtCount },
				Date.now(),
			);
			if (nextInteractive?.mode !== "cursor_chase") {
				runtime.feedback.stopChaseOverlayAndBridge();
				break;
			}
			break;
		}
		case "chase_caught": {
			if (!isActiveChase()) break;
			runtime.feedback.triggerSquashImpulse(1.65);
			const nextInteractive = runtime.engines.ruleRuntime?.updateInteractiveChase(
				{ dir: ev.dir, speed: ev.speed, dist: ev.dist, caughtCount: ev.caughtCount },
				Date.now(),
			);
			if (nextInteractive?.mode !== "cursor_chase") {
				runtime.feedback.stopChaseOverlayAndBridge();
			}
			break;
		}
		case "chase_end": {
			if (!isActiveChase()) break;
			runtime.interaction.activeChaseRunId = "";
			if (runtime.engines.ruleRuntime?.getSnapshot().activeInteractive?.mode === "cursor_chase") {
				runtime.feedback.resetActivePetPerformance();
			}
			break;
		}
	}
}
