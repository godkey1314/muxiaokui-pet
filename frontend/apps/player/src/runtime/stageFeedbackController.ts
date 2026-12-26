import {
	type ActiveMoveStepSnapshot,
	type ClientDiagnosticEvent,
	type ClientDiagnosticsReporter,
	type CompanionApiClient,
	type Live2DStageEngine,
	type PetRuleRuntimeController,
	SpringDamper,
	type StageMediaController,
	VoiceCueAuditionPlayer,
	computeSquashStretchTransform,
	createClientDiagnosticsReporter,
} from "@muxiaokui/shared";
import type { StoreApi } from "zustand";
import { postPetBridgeMessage } from "../bridge/desktopBridge.ts";
import { PET_HOVER_LEAVE_MS, PET_TOAST_HIDE_MS } from "../constants/petLayout.ts";
import type { PlayerStore } from "../store/usePlayerStore.ts";

export interface StageFeedbackInteractionState {
	lastInteractionAt: number;
	dragTiltDeg: number;
	activeChaseRunId: string;
	browserChaseImageUrl: string;
}

export interface StageFeedbackDeps {
	api: Pick<CompanionApiClient, "reportDiagnosticEvents">;
	store: StoreApi<PlayerStore>;
	isPetShell: boolean;
	dom: {
		stagePhysicsElRef: { current: HTMLDivElement | null };
		groundShadowElRef: { current: HTMLDivElement | null };
	};
	getLive2DEngine: () => Live2DStageEngine | null;
	getRuleRuntime: () => PetRuleRuntimeController | null;
	getStageMedia: () => StageMediaController | null;
	interaction: StageFeedbackInteractionState;
	postBridge?: typeof postPetBridgeMessage;
	createVoiceCuePlayer?: (opts: {
		onRms: (rms: number) => void;
		onError: () => void;
	}) => VoiceCueAuditionPlayer;
}

export class StageFeedbackController {
	private readonly deps: StageFeedbackDeps;
	private readonly postBridge: typeof postPetBridgeMessage;
	private voiceCuePlayer: VoiceCueAuditionPlayer | null = null;
	private squashSpring: SpringDamper | null = null;
	private squashRaf: number | null = null;
	private chewTimer: ReturnType<typeof globalThis.setInterval> | null = null;
	private diagnostics: ClientDiagnosticsReporter;
	private diagnosticsDisposed = false;
	private toastTimer: ReturnType<typeof globalThis.setTimeout> | null = null;
	private hoverLeaveTimer: ReturnType<typeof globalThis.setTimeout> | null = null;
	private activeMoveBridgeId = "";

	constructor(deps: StageFeedbackDeps) {
		this.deps = deps;
		this.postBridge = deps.postBridge ?? postPetBridgeMessage;
		this.diagnostics = createClientDiagnosticsReporter({
			api: deps.api,
			defaultCategory: "player",
		});
	}

	mount(): void {
		if (this.diagnosticsDisposed) {
			this.diagnostics = createClientDiagnosticsReporter({
				api: this.deps.api,
				defaultCategory: "player",
			});
			this.diagnosticsDisposed = false;
		}
		const createCue =
			this.deps.createVoiceCuePlayer ?? ((opts) => new VoiceCueAuditionPlayer(opts));
		this.voiceCuePlayer = createCue({
			onRms: (rms) => {
				if (
					this.deps.getStageMedia()?.getState().phase === "idle" &&
					!this.deps.store.getState().itemDragging
				) {
					this.deps.getLive2DEngine()?.setTargetRms(rms);
				}
			},
			onError: () => {
				// Gracefully ignore autoplay blocks or missing audio clips.
			},
		});
	}

	dispose(): void {
		this.voiceCuePlayer?.dispose();
		this.voiceCuePlayer = null;
		if (this.squashRaf !== null && typeof window !== "undefined") {
			window.cancelAnimationFrame(this.squashRaf);
			this.squashRaf = null;
		}
		if (this.chewTimer !== null) {
			globalThis.clearInterval(this.chewTimer);
			this.chewTimer = null;
		}
		this.stopChaseOverlayAndBridge();
		this.stopMoveBridge();
		this.diagnostics.dispose();
		this.diagnosticsDisposed = true;
		if (this.toastTimer !== null) {
			globalThis.clearTimeout(this.toastTimer);
			this.toastTimer = null;
		}
		if (this.hoverLeaveTimer !== null) {
			globalThis.clearTimeout(this.hoverLeaveTimer);
			this.hoverLeaveTimer = null;
		}
	}

	setMuted(muted: boolean): void {
		this.deps.getStageMedia()?.setMuted(muted);
		if (muted) {
			this.stopCueAudio();
		}
	}

	setVoiceCuesEnabled(enabled: boolean): void {
		if (!enabled) {
			this.stopCueAudio();
		}
	}

	unlockAudio(): void {
		this.deps.getStageMedia()?.unlockPlayback();
	}

	isSquashing(): boolean {
		return this.squashRaf !== null;
	}

	stopCueAudio(): void {
		this.voiceCuePlayer?.stop();
	}

	playCueAudio(url: string, cueKey: string): void {
		void this.voiceCuePlayer?.play(url, cueKey);
	}

	clearChewAnimation(): void {
		if (this.chewTimer !== null) {
			globalThis.clearInterval(this.chewTimer);
			this.chewTimer = null;
		}
		if (!this.deps.store.getState().itemDragging) {
			this.deps.getLive2DEngine()?.setManualMouthOpen(null);
		}
	}

	playChewMouthAnimation(): void {
		this.clearChewAnimation();
		let tick = 0;
		const pattern = [0.68, 0.14, 0.58, 0.12, 0.48, 0.08];
		this.deps.getLive2DEngine()?.setManualMouthOpen(pattern[0]);
		this.chewTimer = globalThis.setInterval(() => {
			tick += 1;
			if (tick >= pattern.length || this.deps.store.getState().itemDragging) {
				if (this.chewTimer !== null) {
					globalThis.clearInterval(this.chewTimer);
					this.chewTimer = null;
				}
				if (!this.deps.store.getState().itemDragging) {
					this.deps.getLive2DEngine()?.setManualMouthOpen(null);
				}
				return;
			}
			this.deps.getLive2DEngine()?.setManualMouthOpen(pattern[tick]);
		}, 125);
	}

	stopChaseOverlayAndBridge(): void {
		if (this.deps.interaction.activeChaseRunId !== "") {
			this.deps.interaction.activeChaseRunId = "";
			this.postBridge({ type: "pet-set-chase-mode", enabled: false });
		}
		this.deps.interaction.browserChaseImageUrl = "";
		this.deps.store.getState().setField("browserChaseCursor", null);
	}

	startMoveBridge(move: ActiveMoveStepSnapshot): void {
		if (this.deps.isPetShell) {
			this.activeMoveBridgeId = move.moveId;
			const payload: Record<string, unknown> = {
				type: "pet-set-move-mode",
				enabled: true,
				moveId: move.moveId,
				mode: move.mode,
				direction: move.direction,
				motionStyle: move.motionStyle,
				speed: move.speedPx,
				durationMs: move.durationMs,
			};
			if (move.minDistancePx != null) {
				payload.minDistance = move.minDistancePx;
			}
			if (move.maxDistancePx != null) {
				payload.maxDistance = move.maxDistancePx;
			}
			this.postBridge(payload);
			return;
		}
		const dir: -1 | 1 =
			move.direction === "left"
				? -1
				: move.direction === "right"
					? 1
					: Math.random() < 0.5
						? -1
						: 1;
		this.deps.store.getState().setField("roamRunState", {
			active: true,
			dir,
			speed: move.speedPx,
		});
	}

	stopMoveBridge(moveId?: string): void {
		if (this.deps.isPetShell && moveId != null && this.activeMoveBridgeId !== moveId) {
			return;
		}
		if (this.deps.isPetShell && this.activeMoveBridgeId !== "") {
			const targetMoveId = moveId ?? this.activeMoveBridgeId;
			this.activeMoveBridgeId = "";
			this.postBridge({
				type: "pet-set-move-mode",
				enabled: false,
				moveId: targetMoveId,
			});
		}
		this.deps.store
			.getState()
			.setField("roamRunState", (prev) =>
				prev.active || prev.speed !== 0 ? { active: false, dir: 1, speed: 0 } : prev,
			);
	}

	handleMoveBridgeEnded(sessionId?: string, reason?: string): void {
		if (typeof sessionId === "string" && sessionId.length > 0) {
			const activeRuntimeMoveId =
				this.deps.getRuleRuntime()?.getSnapshot().activeMove?.moveId ?? "";
			if (sessionId !== this.activeMoveBridgeId && sessionId !== activeRuntimeMoveId) {
				return;
			}
			if (this.activeMoveBridgeId === sessionId) {
				this.activeMoveBridgeId = "";
			}
		}
		this.deps.store
			.getState()
			.setField("roamRunState", (prev) =>
				prev.active || prev.speed !== 0 ? { active: false, dir: 1, speed: 0 } : prev,
			);
		if (typeof sessionId === "string" && sessionId.length > 0) {
			this.deps
				.getRuleRuntime()
				?.completeActiveMoveStep(sessionId, reason === "cancelled" ? "cancelled" : "completed");
		}
	}

	// Single authoritative interruption / reset entrypoint for all menus, quick actions, and safety fallbacks.
	resetActivePetPerformance(): void {
		this.stopChaseOverlayAndBridge();
		this.stopMoveBridge();
		this.stopCueAudio();
		this.clearChewAnimation();
		this.deps.getRuleRuntime()?.clearActiveRule({ reason: "cleared" });
		this.deps.interaction.lastInteractionAt = Date.now();
	}

	stopConflictingPetPerformanceForPanel(): void {
		const snap = this.deps.getRuleRuntime()?.getSnapshot() ?? null;
		if (snap?.activeInteractive !== null || snap?.activeMove !== null) {
			this.resetActivePetPerformance();
		}
	}

	triggerSquashImpulse(deltaVelocity: number): void {
		const edgeState = this.deps.store.getState().petEdgeState;
		if (
			typeof window === "undefined" ||
			edgeState === "peek_left" ||
			edgeState === "peek_right" ||
			(typeof window.matchMedia === "function" &&
				window.matchMedia("(prefers-reduced-motion: reduce)").matches)
		) {
			return;
		}
		if (this.squashSpring === null) {
			this.squashSpring = new SpringDamper({ stiffness: 270, damping: 14 });
		}
		const spring = this.squashSpring;
		spring.impulse(deltaVelocity);
		if (this.squashRaf !== null) {
			return;
		}
		let lastMs = performance.now();
		const stepFrame = (nowMs: number) => {
			const dtSec = Math.max(0.001, Math.min((nowMs - lastMs) / 1000, 0.08));
			lastMs = nowMs;
			const sq = spring.step(0, dtSec);
			const tiltDeg = this.deps.interaction.dragTiltDeg;
			const settled = spring.isSettled(0) && Math.abs(tiltDeg) < 0.05;
			const el = this.deps.dom.stagePhysicsElRef.current;
			if (el) {
				el.style.transform = settled
					? ""
					: computeSquashStretchTransform({ squash: sq, tiltDeg }).cssTransform;
			}
			const shadowEl = this.deps.dom.groundShadowElRef.current;
			if (shadowEl) {
				shadowEl.style.transform = spring.isSettled(0)
					? ""
					: `scale(${(1 + sq * 0.32).toFixed(4)}, ${(1 + sq * 0.16).toFixed(4)})`;
			}
			if (spring.isSettled(0)) {
				this.squashRaf = null;
				return;
			}
			this.squashRaf = window.requestAnimationFrame(stepFrame);
		};
		this.squashRaf = window.requestAnimationFrame(stepFrame);
	}

	queueDiagnosticEvent(event: ClientDiagnosticEvent): void {
		this.diagnostics.enqueue(event);
	}

	getQueuedDiagnosticCount(): number {
		return this.diagnostics.getQueuedCount();
	}

	showPetToast(text: string, durationMs = PET_TOAST_HIDE_MS): void {
		if (this.toastTimer !== null) {
			globalThis.clearTimeout(this.toastTimer);
		}
		this.deps.store.getState().setField("petToast", text);
		this.toastTimer = globalThis.setTimeout(() => {
			this.toastTimer = null;
			this.deps.store.getState().setField("petToast", null);
		}, durationMs);
	}

	wakePetHover(): void {
		if (this.hoverLeaveTimer !== null) {
			globalThis.clearTimeout(this.hoverLeaveTimer);
			this.hoverLeaveTimer = null;
		}
		this.deps.store.getState().setField("petHovered", true);
	}

	schedulePetHoverLeave(): void {
		if (this.hoverLeaveTimer !== null) {
			globalThis.clearTimeout(this.hoverLeaveTimer);
		}
		this.hoverLeaveTimer = globalThis.setTimeout(() => {
			this.hoverLeaveTimer = null;
			this.deps.store.getState().setField("petHovered", false);
		}, PET_HOVER_LEAVE_MS);
	}

	getHasActiveTimers(): boolean {
		return (
			this.chewTimer !== null ||
			this.toastTimer !== null ||
			this.hoverLeaveTimer !== null ||
			this.diagnostics.getQueuedCount() > 0
		);
	}
}
