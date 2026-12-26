import {
	type ActiveMoveStepSnapshot,
	type ClientDiagnosticEvent,
	type CompanionFeatureFlags,
	type CompanionFeatureLocks,
	DEFAULT_COMPANION_FEATURES,
	PetRuleRuntimeController,
	type UpdateCompanionFeaturesRequest,
} from "@muxiaokui/shared";
import {
	type PhysicsLocalRefs,
	handlePetEdgeStateChange,
	handlePetPhysicsEvent,
} from "../hooks/desktopPhysicsEvents.ts";
import { createPlayerStore } from "../store/usePlayerStore.ts";
import {
	CompanionFeatureController,
	shouldRefreshEnvOnRailOpen,
	shouldSyncPlayerRuntimeState,
} from "./companionFeatureController.ts";
import type { PlayerRuntime } from "./playerRuntime.ts";
import { StageCueController } from "./stageCueController.ts";
import { StageFeedbackController } from "./stageFeedbackController.ts";

let passed = 0;

function assert(condition: unknown, message: string): asserts condition {
	if (!condition) {
		throw new Error(`Assertion failed: ${message}`);
	}
}

function assertEqual<T>(actual: T, expected: T, message: string): void {
	if (!Object.is(actual, expected)) {
		throw new Error(
			`${message}\n  expected: ${JSON.stringify(expected)}\n  actual:   ${JSON.stringify(actual)}`,
		);
	}
}

async function runSuite(name: string, fn: () => void | Promise<void>): Promise<void> {
	try {
		await fn();
		passed += 1;
	} catch (err) {
		const detail = err instanceof Error ? err.message : String(err);
		throw new Error(`[${name}] ${detail}`);
	}
}

function deferred<T>() {
	let resolve!: (value: T) => void;
	let reject!: (reason?: unknown) => void;
	const promise = new Promise<T>((res, rej) => {
		resolve = res;
		reject = rej;
	});
	return { promise, resolve, reject };
}

function makeLocks(overrides?: Partial<CompanionFeatureLocks>): CompanionFeatureLocks {
	return {
		aiChat: { locked: false, pendingLabel: null, reason: null, tone: null },
		voiceSpeak: { locked: false, pendingLabel: null, reason: null, tone: null },
		voiceCall: { locked: false, pendingLabel: null, reason: null, tone: null },
		...overrides,
	};
}

async function main(): Promise<void> {
	await runSuite("StageCueController applies only rule and manual expressions", () => {
		const store = createPlayerStore();
		store.getState().setField("live2dStatus", { phase: "ready", modelId: "m1", error: null });

		const exprCalls: Array<string | null> = [];
		const cueCtrl = new StageCueController({
			store,
			getLive2DEngine: () => ({
				playExpression: async (name) => {
					exprCalls.push(name);
					return true;
				},
			}),
		});

		cueCtrl.applyManualExpression("happy");
		assertEqual(exprCalls.at(-1), "happy", "manual expression plays requested name");

		cueCtrl.applyRuleStepExpression("happy");
		assertEqual(exprCalls.at(-1), "happy", "rule step applies expression");
		cueCtrl.applyRuleStepExpression(null);
		assertEqual(exprCalls.at(-1), null, "rule step null clears owned expression");

		const beforeUnsetNull = exprCalls.length;
		cueCtrl.applyRuleStepExpression(null);
		assertEqual(exprCalls.length, beforeUnsetNull, "rule step null without ownership is a no-op");

		// clearRuleExpressionIfOwned respects non-ready stage.
		cueCtrl.applyRuleStepExpression("sad");
		store.getState().setField("live2dStatus", { phase: "loading", modelId: "m1", error: null });
		const beforeNotReady = exprCalls.length;
		cueCtrl.clearRuleExpressionIfOwned();
		assertEqual(exprCalls.length, beforeNotReady, "skips playExpression when stage not ready");

		store.getState().setField("live2dStatus", { phase: "ready", modelId: "m1", error: null });
		cueCtrl.applyRuleStepExpression("sad");
		cueCtrl.clearRuleExpressionIfOwned();
		assertEqual(exprCalls.at(-1), null, "clearRuleExpressionIfOwned resets rule-owned expression");
		const afterClear = exprCalls.length;
		cueCtrl.clearRuleExpressionIfOwned();
		assertEqual(exprCalls.length, afterClear, "second clear does not replay reset");
		cueCtrl.applyRuleStepExpression("sad");
		cueCtrl.resetOnStageNotReady();
		const beforeResetNull = exprCalls.length;
		cueCtrl.applyRuleStepExpression(null);
		assertEqual(
			exprCalls.length,
			beforeResetNull,
			"resetOnStageNotReady drops rule expression ownership without touching the model",
		);

		assertEqual(
			"applyReactionExpression" in cueCtrl,
			false,
			"stage cue controller no longer guesses reactions from companion state",
		);
		assertEqual(
			"applyStrokeExpression" in cueCtrl,
			false,
			"stage cue controller no longer applies hardcoded stroke expressions",
		);
		assertEqual(
			"applyInlineStageCue" in cueCtrl,
			false,
			"stage cue controller no longer drives inline bracket stage cues",
		);
	});

	await runSuite("Empty rule bundle produces zero reactions on poke and AI states", () => {
		const rt = new PetRuleRuntimeController({ clock: () => 1000, aiChatEnabled: true });
		rt.setRuleBundle({ versionTag: "empty", rules: [] });

		assertEqual(rt.dispatchPoke(1000), false, "poke without matching rule dispatches nothing");
		assertEqual(
			rt.getSnapshot().activeExecution,
			null,
			"unmatched poke leaves no active execution",
		);
		assertEqual(
			rt.getSnapshot().activeStepResolution,
			null,
			"unmatched poke leaves no step resolution",
		);

		assertEqual(
			rt.dispatchAiChatState("thinking", 1000),
			false,
			"AI state without matching rule dispatches nothing",
		);
		assertEqual(
			rt.getSnapshot().activeStepResolution,
			null,
			"unmatched AI state leaves no step resolution",
		);
		rt.dispose();
	});

	await runSuite("StageFeedbackController manages diagnostics, toast, chase, and dispose", () => {
		const store = createPlayerStore();
		const reportedBatches: Array<readonly ClientDiagnosticEvent[]> = [];
		const bridgeMessages: unknown[] = [];
		const mouthCalls: Array<number | null> = [];
		const interaction = {
			lastInteractionAt: 0,
			dragTiltDeg: 0,
			activeChaseRunId: "rule#1",
			browserChaseImageUrl: "/img.png",
		};

		const feedback = new StageFeedbackController({
			api: {
				reportDiagnosticEvents: async (batch) => {
					reportedBatches.push(batch);
					return { accepted: batch.length };
				},
			},
			store,
			isPetShell: true,
			dom: {
				stagePhysicsElRef: { current: null },
				groundShadowElRef: { current: null },
			},
			getLive2DEngine: () =>
				({
					setManualMouthOpen: (v: number | null) => {
						mouthCalls.push(v);
					},
					setTargetRms: () => {},
				}) as never,
			getRuleRuntime: () => null,
			getStageMedia: () => null,
			interaction,
			postBridge: (msg) => {
				bridgeMessages.push(msg);
			},
			createVoiceCuePlayer: () =>
				({ dispose: () => {}, stop: () => {}, play: async () => {} }) as never,
		});

		feedback.mount();
		assertEqual(
			"emitParticleBurst" in feedback,
			false,
			"feedback controller no longer exposes particle bursts",
		);
		assertEqual(
			"playPetSfx" in feedback,
			false,
			"feedback controller no longer plays synthesized sfx",
		);
		assertEqual(
			"triggerPetInteractedWindow" in feedback,
			false,
			"interacted window trigger removed",
		);
		assertEqual("unlockSfx" in feedback, false, "unlockSfx removed");
		assertEqual("setNormalizedScreenX" in feedback, false, "setNormalizedScreenX removed");
		feedback.showPetToast("first", 5000);
		feedback.showPetToast("second", 5000);
		assertEqual(store.getState().petToast, "second", "latest toast overwrites previous");

		for (let i = 0; i < 15; i += 1) {
			feedback.queueDiagnosticEvent({
				timestampMs: i,
				level: "info",
				category: "chat",
				event: `ev-${i}`,
			});
		}
		assertEqual(feedback.getQueuedDiagnosticCount(), 15, "batches below 16 stay queued");
		feedback.queueDiagnosticEvent({
			timestampMs: 99,
			level: "error",
			category: "chat",
			event: "boom",
		});
		assertEqual(reportedBatches.length, 1, "error flushes queue immediately");
		assertEqual(reportedBatches[0]?.length, 16, "flush sends batch of 16");
		assertEqual(feedback.getQueuedDiagnosticCount(), 0, "queue drained after flush");

		feedback.playChewMouthAnimation();
		feedback.wakePetHover();
		feedback.schedulePetHoverLeave();
		assertEqual(feedback.getHasActiveTimers(), true, "timers active before dispose");
		assertEqual(mouthCalls.at(-1), 0.68, "chew animation starts open");

		feedback.dispose();
		assertEqual(
			feedback.getHasActiveTimers(),
			false,
			"dispose clears all timers including chewTimer",
		);
		assertEqual(interaction.activeChaseRunId, "", "dispose clears activeChaseRunId");
		assertEqual(interaction.browserChaseImageUrl, "", "dispose clears browserChaseImageUrl");
		assertEqual(bridgeMessages.length, 1, "dispose sends chase stop bridge event");

		// StrictMode remount must recreate the diagnostics reporter instead of silently dropping events.
		feedback.mount();
		feedback.queueDiagnosticEvent({
			timestampMs: 200,
			level: "info",
			category: "chat",
			event: "after-remount-info",
		});
		assertEqual(feedback.getQueuedDiagnosticCount(), 1, "remounted reporter accepts queued info");
		assertEqual(feedback.getHasActiveTimers(), true, "remounted queued info marks active timer");
		feedback.queueDiagnosticEvent({
			timestampMs: 201,
			level: "error",
			category: "chat",
			event: "after-remount-error",
		});
		assertEqual(reportedBatches.length, 2, "remounted reporter flushes on error");
		assertEqual(reportedBatches[1]?.length, 2, "remounted flush sends both events");
		assertEqual(feedback.getQueuedDiagnosticCount(), 0, "remounted queue drained after flush");
		feedback.dispose();
	});

	await runSuite("StageFeedbackController coordinates shell move bridge and panel cancel", () => {
		const store = createPlayerStore();
		const bridgeMessages: Array<Record<string, unknown>> = [];
		const completedMoves: Array<{ moveId: string; reason: string }> = [];
		let activeMove: ActiveMoveStepSnapshot | null = {
			moveId: "idle_stroll#0#1",
			ruleId: "idle_stroll",
			ruleName: "散步",
			stepIndex: 0,
			startedAtMs: 1000,
			mode: "plane_2d",
			direction: "random",
			motionStyle: "glide",
			speedPx: 120,
			durationMs: 3600,
			minDistancePx: 100,
			maxDistancePx: 320,
		};
		let clearedCalls = 0;

		const feedback = new StageFeedbackController({
			api: { reportDiagnosticEvents: async (b) => ({ accepted: b.length }) },
			store,
			isPetShell: true,
			dom: { stagePhysicsElRef: { current: null }, groundShadowElRef: { current: null } },
			getLive2DEngine: () =>
				({
					setManualMouthOpen: () => {},
					setTargetRms: () => {},
				}) as never,
			getRuleRuntime: () =>
				({
					getSnapshot: () => ({ activeInteractive: null, activeMove }),
					completeActiveMoveStep: (moveId: string, reason: "completed" | "cancelled") => {
						completedMoves.push({ moveId, reason });
						activeMove = null;
						return true;
					},
					clearActiveRule: () => {
						clearedCalls += 1;
						activeMove = null;
					},
				}) as never,
			getStageMedia: () => null,
			interaction: {
				lastInteractionAt: 0,
				dragTiltDeg: 0,
				activeChaseRunId: "",
				browserChaseImageUrl: "",
			},
			postBridge: (msg) => bridgeMessages.push(msg),
		});

		feedback.startMoveBridge(activeMove);
		assertEqual(bridgeMessages.length, 1, "startMoveBridge posts pet-set-move-mode");
		assertEqual(bridgeMessages[0]?.type, "pet-set-move-mode", "bridge type matches");
		assertEqual(bridgeMessages[0]?.enabled, true, "bridge enabled=true");
		assertEqual(bridgeMessages[0]?.moveId, "idle_stroll#0#1", "bridge moveId matches");
		assertEqual(bridgeMessages[0]?.motionStyle, "glide", "bridge motionStyle=glide forwarded");
		assertEqual(bridgeMessages[0]?.minDistance, 100, "bridge minDistance forwarded");
		assertEqual(bridgeMessages[0]?.maxDistance, 320, "bridge maxDistance forwarded");

		store.getState().setField("roamRunState", { active: true, dir: -1, speed: 120 });
		feedback.handleMoveBridgeEnded("idle_stroll#0#1", "completed");
		assertEqual(store.getState().roamRunState.active, false, "move_end clears roamRunState");
		assertEqual(completedMoves.length, 1, "move_end completes move step in runtime");
		assertEqual(completedMoves[0]?.reason, "completed", "move_end preserves completed reason");

		// Subsequent effect cleanup with same moveId must NOT send duplicate disable message.
		feedback.stopMoveBridge("idle_stroll#0#1");
		assertEqual(bridgeMessages.length, 1, "no redundant disable after shell move_end");

		// Panel conflict cancels active move and sends enabled=false once.
		activeMove = {
			moveId: "idle_stroll#0#2",
			ruleId: "idle_stroll",
			ruleName: "散步",
			stepIndex: 0,
			startedAtMs: 5000,
			mode: "horizontal",
			direction: "right",
			motionStyle: "hop",
			speedPx: 115,
			durationMs: 3600,
			minDistancePx: null,
			maxDistancePx: null,
		};
		feedback.startMoveBridge(activeMove);
		assertEqual(bridgeMessages[1]?.motionStyle, "hop", "bridge motionStyle=hop forwarded");

		// Stale move_end and stale stopMoveBridge for superseded m1 must NOT clobber m2.
		store.getState().setField("roamRunState", { active: true, dir: 1, speed: 115 });
		const completedBeforeStale = completedMoves.length;
		const bridgeBeforeStale = bridgeMessages.length;
		feedback.handleMoveBridgeEnded("idle_stroll#0#1", "cancelled");
		assertEqual(
			store.getState().roamRunState.active,
			true,
			"stale move_end does not reset active m2 roamRunState",
		);
		assertEqual(
			completedMoves.length,
			completedBeforeStale,
			"stale move_end does not cancel active m2 in runtime",
		);
		feedback.stopMoveBridge("idle_stroll#0#1");
		assertEqual(
			store.getState().roamRunState.active,
			true,
			"stale stopMoveBridge does not reset active m2 roamRunState",
		);
		assertEqual(
			bridgeMessages.length,
			bridgeBeforeStale,
			"stale stopMoveBridge does not post disable message",
		);
		feedback.stopConflictingPetPerformanceForPanel();
		assertEqual(clearedCalls, 1, "panel opening clears active move rule");
		assertEqual(bridgeMessages.at(-1)?.enabled, false, "panel cancel sends enabled=false");
		assertEqual(
			bridgeMessages.at(-1)?.moveId,
			"idle_stroll#0#2",
			"panel cancel targets active moveId",
		);
		feedback.dispose();
	});

	await runSuite(
		"CompanionFeatureController enforces order, invariants, locks, rollback, and dispose",
		async () => {
			const store = createPlayerStore();
			const toasts: string[] = [];
			const patches: UpdateCompanionFeaturesRequest[] = [];
			const order: string[] = [];
			let fetchedFlags: CompanionFeatureFlags = { ...DEFAULT_COMPANION_FEATURES };
			const firstWrite = deferred<CompanionFeatureFlags>();
			const secondWrite = deferred<CompanionFeatureFlags>();
			let writeCount = 0;

			const ctrl = new CompanionFeatureController({
				api: {
					updateCompanionFeatures: async (patch) => {
						writeCount += 1;
						patches.push(patch);
						order.push(`start-${writeCount}`);
						if (writeCount === 1) {
							const res = await firstWrite.promise;
							order.push("end-1");
							return res;
						}
						if (writeCount === 2) {
							const res = await secondWrite.promise;
							order.push("end-2");
							return res;
						}
						throw new Error("network down");
					},
					getCompanionFeatures: async () => fetchedFlags,
				},
				store,
				showPetToast: (text) => toasts.push(text),
				getHooks: () => ({
					syncDerivedUiForFeatures: () => {},
					ensureAdvancedEnvChecked: async () => {},
					syncCompanionStateSnapshot: async () => {},
				}),
			});
			ctrl.mount();

			// Lock rejection should short-circuit without calling API.
			ctrl.setFeatureLocks(
				makeLocks({
					aiChat: { locked: true, pendingLabel: "切换中", reason: "忙线中", tone: "amber" },
				}),
			);
			const blocked = await ctrl.updateFeatures({ aiChatEnabled: true });
			assertEqual(blocked, null, "locked write returns null");
			assertEqual(writeCount, 0, "locked write skips API");
			assertEqual(toasts.at(-1), "忙线中", "locked write shows toast");

			// Unlock and verify switches stay decoupled + serialized ordering.
			ctrl.setFeatureLocks(makeLocks());
			const p1 = ctrl.updateFeatures({ voiceCallEnabled: true });
			const p2 = ctrl.updateFeatures({ aiChatEnabled: true });
			await Promise.resolve();
			assertEqual(patches.length, 1, "second write waits for first in serial chain");
			assertEqual(patches[0]?.voiceCallEnabled, true, "voiceCall=true sends only voiceCallEnabled");
			assertEqual(patches[0]?.aiChatEnabled, undefined, "voiceCall=true never auto-enables aiChat");

			firstWrite.resolve({
				...DEFAULT_COMPANION_FEATURES,
				voiceCallEnabled: true,
			});
			await p1;
			await Promise.resolve();
			assertEqual(patches.length, 2, "second write starts after first resolves");
			assertEqual(patches[1]?.aiChatEnabled, true, "aiChat=true sends only aiChatEnabled");
			assertEqual(patches[1]?.voiceCallEnabled, undefined, "aiChat toggle never mutates voiceCall");

			secondWrite.resolve({
				...DEFAULT_COMPANION_FEATURES,
				aiChatEnabled: true,
				voiceCallEnabled: true,
			});
			await p2;
			assertEqual(
				order.join(","),
				"start-1,end-1,start-2,end-2",
				"writes execute strictly serially",
			);

			// Failed write rolls back using refetched authoritative flags.
			fetchedFlags = { ...DEFAULT_COMPANION_FEATURES, voiceSpeakEnabled: true };
			ctrl.setSyncedFeatures(DEFAULT_COMPANION_FEATURES);
			const failed = await ctrl.updateFeatures({ aiChatEnabled: false });
			assertEqual(failed, null, "failed write returns null");
			assertEqual(
				patches.at(-1)?.voiceCallEnabled,
				undefined,
				"aiChat=false patch never auto-disables voiceCall",
			);
			assertEqual(
				store.getState().companionFeatures.voiceSpeakEnabled,
				true,
				"rollback restores refetched authoritative snapshot",
			);
			assertEqual(toasts.at(-1), "network down", "failure surfaces error toast");

			// Disposed controller blocks stale catch-branch writeback.
			const failingDeferred = deferred<CompanionFeatureFlags>();
			const refetchDeferred = deferred<CompanionFeatureFlags>();
			const store2 = createPlayerStore();
			const ctrl2 = new CompanionFeatureController({
				api: {
					updateCompanionFeatures: () => failingDeferred.promise,
					getCompanionFeatures: () => refetchDeferred.promise,
				},
				store: store2,
				showPetToast: () => {},
				getHooks: () => ({
					syncDerivedUiForFeatures: () => {},
					ensureAdvancedEnvChecked: async () => {},
					syncCompanionStateSnapshot: async () => {},
				}),
			});
			ctrl2.mount();
			ctrl2.setSyncedFeatures(DEFAULT_COMPANION_FEATURES);
			const stalePromise = ctrl2.updateFeatures({ aiChatEnabled: true });
			ctrl2.dispose();
			failingDeferred.reject(new Error("late failure"));
			refetchDeferred.resolve({ ...DEFAULT_COMPANION_FEATURES, voiceSpeakEnabled: true });
			const staleRes = await stalePromise;
			assertEqual(staleRes, null, "disposed write returns null");
			assertEqual(
				ctrl2.getSyncedFeatures().voiceSpeakEnabled,
				false,
				"disposed catch branch must not overwrite syncedFeatures",
			);
			assert(
				store2.getState().companionFeatures.aiChatEnabled === true,
				"disposed catch skips store rollback",
			);

			// Dispose during refetch window must not overwrite syncedFeatures or store.
			const refetchMid = deferred<CompanionFeatureFlags>();
			const store3 = createPlayerStore();
			const ctrl3 = new CompanionFeatureController({
				api: {
					updateCompanionFeatures: () => Promise.reject(new Error("fail first")),
					getCompanionFeatures: () => refetchMid.promise,
				},
				store: store3,
				showPetToast: () => {},
				getHooks: () => ({
					syncDerivedUiForFeatures: () => {},
					ensureAdvancedEnvChecked: async () => {},
					syncCompanionStateSnapshot: async () => {},
				}),
			});
			ctrl3.mount();
			ctrl3.setSyncedFeatures(DEFAULT_COMPANION_FEATURES);
			const midPromise = ctrl3.updateFeatures({ aiChatEnabled: true });
			await Promise.resolve();
			await Promise.resolve();
			ctrl3.dispose();
			refetchMid.resolve({ ...DEFAULT_COMPANION_FEATURES, voiceSpeakEnabled: true });
			assertEqual(await midPromise, null, "mid-refetch disposed write returns null");
			assertEqual(
				ctrl3.getSyncedFeatures().voiceSpeakEnabled,
				false,
				"mid-refetch dispose must not mutate syncedFeatures",
			);
		},
	);

	await runSuite(
		"desktopPhysicsEvents dispatches desktop_state lifecycle and never fakes cursor_orbit",
		() => {
			const store = createPlayerStore();
			const ruleRuntime = new PetRuleRuntimeController({ clock: () => 10_000 });
			ruleRuntime.setRuleBundle({
				versionTag: "v-phys",
				stateVars: [{ key: "air_landed", label: "落地次数", type: "number", defaultValue: 0 }],
				rules: [
					{
						id: "rule_airborne_hold",
						name: "空中惊慌",
						enabled: true,
						cooldownMs: 0,
						weight: 10,
						triggers: [{ type: "desktop_state", desktopState: "airborne" }],
						steps: [{ kind: "perform", durationMode: "until_state_exit", bubbleText: "哇啊啊" }],
						afterEffects: [{ type: "inc_var", varKey: "air_landed", delta: 1 }],
						afterSteps: [{ kind: "perform", durationMs: 800, bubbleText: "落地缓冲" }],
					},
					{
						id: "rule_landed_hard",
						name: "重摔落地",
						enabled: true,
						cooldownMs: 0,
						weight: 10,
						triggers: [{ type: "desktop_state", desktopState: "landed_hard" }],
						steps: [{ kind: "perform", durationMs: 2000, bubbleText: "摔疼啦" }],
					},
					{
						id: "rule_landed_soft",
						name: "轻落地",
						enabled: true,
						cooldownMs: 0,
						weight: 10,
						triggers: [{ type: "desktop_state", desktopState: "landed" }],
						steps: [{ kind: "perform", durationMs: 1200, bubbleText: "稳稳落地" }],
					},
					{
						id: "rule_cursor_orbit_canary",
						name: "绕圈金丝雀",
						enabled: true,
						cooldownMs: 0,
						weight: 10,
						triggers: [{ type: "cursor_orbit", minTurns: 3 }],
						steps: [{ kind: "perform", durationMs: 2000, bubbleText: "转晕了" }],
					},
					{
						id: "rule_edge_peek",
						name: "侧边偷看",
						enabled: true,
						cooldownMs: 0,
						weight: 10,
						triggers: [{ type: "desktop_state", desktopState: "edge_peek" }],
						steps: [{ kind: "perform", durationMode: "until_state_exit", bubbleText: "偷看中" }],
					},
					{
						id: "rule_snapped_bottom",
						name: "底边坐着",
						enabled: true,
						cooldownMs: 0,
						weight: 10,
						triggers: [{ type: "desktop_state", desktopState: "snapped_bottom" }],
						steps: [{ kind: "perform", durationMode: "until_state_exit", bubbleText: "坐好了" }],
					},
				],
			});

			const fakeRuntime = {
				store,
				engines: { ruleRuntime, live2dEngine: null },
				interaction: {
					lastInteractionAt: 0,
					dragTiltDeg: 0,
					activeChaseRunId: "",
				},
				dom: { stagePhysicsElRef: { current: null } },
				flags: { companionPetState: "idle" },
				feedback: {
					triggerSquashImpulse: () => {},
					isSquashing: () => false,
					handleMoveBridgeEnded: () => {},
					stopChaseOverlayAndBridge: () => {},
					resetActivePetPerformance: () => {},
				},
			} as unknown as PlayerRuntime;
			const local: PhysicsLocalRefs = {
				hopGazeHoldUntil: 0,
				prevCtrlOverride: false,
			};

			// throw_start -> airborne, then air_end -> cancelled without afterEffects.
			handlePetPhysicsEvent(fakeRuntime, local, { kind: "throw_start" });
			assertEqual(
				ruleRuntime.getSnapshot().activeExecution?.ruleId,
				"rule_airborne_hold",
				"throw_start starts airborne rule",
			);
			handlePetPhysicsEvent(fakeRuntime, local, { kind: "air_end", reason: "cancelled" });
			assertEqual(
				ruleRuntime.getSnapshot().activeExecution,
				null,
				"air_end cancels airborne until_state_exit rule cleanly",
			);
			assertEqual(
				ruleRuntime.getSnapshot().stateValues.air_landed,
				0,
				"air_end cancellation does not commit airborne afterEffects",
			);

			// Intermediate floor bounce (reason="bounce") keeps airborne alive and does NOT trigger landed.
			handlePetPhysicsEvent(fakeRuntime, local, { kind: "throw_start" });
			handlePetPhysicsEvent(fakeRuntime, local, { kind: "land", reason: "bounce" });
			assertEqual(
				ruleRuntime.getSnapshot().activeExecution?.ruleId,
				"rule_airborne_hold",
				"intermediate floor bounce keeps airborne until_state_exit rule active",
			);
			assertEqual(
				ruleRuntime.getSnapshot().stateValues.air_landed,
				0,
				"intermediate bounce does not commit airborne afterEffects yet",
			);
			// Final settle land (reason undefined) completes airborne and triggers landed.
			handlePetPhysicsEvent(fakeRuntime, local, { kind: "land" });
			assertEqual(
				ruleRuntime.getSnapshot().stateValues.air_landed,
				1,
				"final land completes airborne and commits afterEffects",
			);
			assertEqual(
				ruleRuntime.getSnapshot().activeExecution?.ruleId,
				"rule_landed_soft",
				"final land triggers landed rule",
			);
			ruleRuntime.clearActiveRule({ reason: "cleared" });

			// throw_start -> land_hard commits airborne afterEffects and fires landed_hard (NOT cursor_orbit),
			// and subsequent snapped_bottom -> normal MUST NOT dismiss landed_hard!
			store.getState().setField("petEdgeState", "snapped_bottom");
			handlePetPhysicsEvent(fakeRuntime, local, { kind: "throw_start" });
			handlePetPhysicsEvent(fakeRuntime, local, { kind: "land_hard" });
			assertEqual(
				ruleRuntime.getSnapshot().stateValues.air_landed,
				2,
				"land_hard completes airborne until_state_exit and commits afterEffects",
			);
			assertEqual(
				ruleRuntime.getSnapshot().activeExecution?.ruleId,
				"rule_landed_hard",
				"land_hard dispatches desktop_state:landed_hard instead of fake cursor_orbit",
			);
			handlePetEdgeStateChange(fakeRuntime, "normal");
			assertEqual(
				ruleRuntime.getSnapshot().activeExecution?.ruleId,
				"rule_landed_hard",
				"snapped_bottom -> normal immediately after landing MUST NOT kill landed_hard",
			);
			ruleRuntime.clearActiveRule({ reason: "cleared" });

			// Edge state transitions: normal -> peek_left -> peek_right -> normal (closing edge peek releases rule)
			// and peek -> snapped_bottom -> normal.
			handlePetEdgeStateChange(fakeRuntime, "peek_left");
			assertEqual(store.getState().petEdgeState, "peek_left", "store updated to peek_left");
			assertEqual(
				ruleRuntime.getSnapshot().activeExecution?.ruleId,
				"rule_edge_peek",
				"peek_left triggers edge_peek rule",
			);
			handlePetEdgeStateChange(fakeRuntime, "peek_right");
			assertEqual(
				ruleRuntime.getSnapshot().activeExecution?.ruleId,
				"rule_edge_peek",
				"peek_left -> peek_right keeps edge_peek rule running seamlessly",
			);
			handlePetEdgeStateChange(fakeRuntime, "normal");
			assertEqual(
				ruleRuntime.getSnapshot().activeExecution,
				null,
				"closing edge peek via handlePetEdgeStateChange(normal) releases edge_peek rule",
			);
			handlePetEdgeStateChange(fakeRuntime, "peek_left");
			handlePetEdgeStateChange(fakeRuntime, "snapped_bottom");
			assertEqual(
				ruleRuntime.getSnapshot().activeExecution?.ruleId,
				"rule_snapped_bottom",
				"peek -> snapped_bottom dismisses edge_peek and triggers snapped_bottom",
			);
			handlePetEdgeStateChange(fakeRuntime, "normal");
			assertEqual(
				ruleRuntime.getSnapshot().activeExecution,
				null,
				"snapped_bottom -> normal dismisses snapped_bottom until_state_exit rule",
			);
			ruleRuntime.dispose();
		},
	);

	await runSuite(
		"player runtime env sync covers open rail panel and first-load env refresh",
		() => {
			const flagsOff = DEFAULT_COMPANION_FEATURES;
			assertEqual(
				shouldSyncPlayerRuntimeState(flagsOff, false, false),
				false,
				"all switches off with closed rail must not trigger runtime sync",
			);
			assertEqual(
				shouldSyncPlayerRuntimeState(flagsOff, false, true),
				true,
				"opening the model hub rail must sync runtime/env even before env is loaded",
			);
			assertEqual(
				shouldSyncPlayerRuntimeState({ ...flagsOff, voiceSpeakEnabled: true }, false, false),
				true,
				"enabled voice switch syncs runtime state",
			);
			assertEqual(
				shouldSyncPlayerRuntimeState(flagsOff, true, false),
				true,
				"active bootstrap syncs runtime state",
			);
			assertEqual(
				shouldRefreshEnvOnRailOpen(true, false),
				true,
				"first rail open with env not loaded must trigger GET /api/env",
			);
			assertEqual(
				shouldRefreshEnvOnRailOpen(true, true),
				false,
				"rail open with env already loaded does not refetch env",
			);
			assertEqual(
				shouldRefreshEnvOnRailOpen(false, false),
				false,
				"closed rail keeps basic pet zero-probe",
			);
		},
	);

	console.log(`PASS: player/src/runtime/controllers.test.ts (${passed} test suites passed)`);
}

void main();
