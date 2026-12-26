import type {
	InteractiveStepSnapshot,
	PetAnimationView,
	PetInteractionRule,
	PetRuleExecutionState,
} from "@muxiaokui/shared";
import { resolveEffectiveStagePose, resolveSideDockedPos } from "../constants/petLayout.ts";
import {
	createInitialPlayerState,
	createPlayerStore,
	resolveStateUpdater,
} from "./usePlayerStore.ts";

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

function runSuite(name: string, fn: () => void): void {
	try {
		fn();
		passed += 1;
	} catch (err) {
		const detail = err instanceof Error ? err.message : String(err);
		throw new Error(`[${name}] ${detail}`);
	}
}

function makePose(id: string, fps = 12): PetAnimationView {
	return {
		id,
		name: id,
		description: "",
		builtin: false,
		kind: "pose_override",
		fps,
		loop: true,
		fadeMs: 220,
		placement: { offsetX: 0, offsetY: 0, scale: 1, rotation: 0 },
		frameCount: 4,
		frames: [],
		versionTag: "v1",
	};
}

function makeRule(id = "r1"): PetInteractionRule {
	return {
		id,
		name: id,
		enabled: true,
		cooldownMs: 0,
		weight: 1,
		triggers: [{ type: "manual_play" }],
		steps: [{ kind: "perform", durationMs: 1000 }],
	};
}

function makeExec(ruleId = "r1"): PetRuleExecutionState {
	const rule = makeRule(ruleId);
	return {
		ruleId,
		ruleName: ruleId,
		rule,
		phase: "active",
		phaseStepIndex: 0,
		stepIndex: 0,
		totalSteps: 1,
		startedAtMs: 100,
		stepStartedAtMs: 100,
		stepEndsAtMs: 1100,
		interactiveStepDurationMs: 0,
		currentStep: { kind: "perform", durationMs: 1000 },
		currentEffect: {
			performanceId: null,
			equipItemIds: [],
			voiceSlot: null,
			bubbleText: null,
			quickAction: null,
		},
	};
}

function makeInteractive(overrides: Partial<InteractiveStepSnapshot>): InteractiveStepSnapshot {
	return {
		mode: "cursor_chase",
		progress: 0.4,
		locals: {
			elapsed_sec: 1,
			tap_count: 0,
			energy: 0.5,
			catch_count: 0,
		},
		dynamicFps: 18,
		chaseDir: 1,
		chaseSpeedPx: 40,
		chaseDistPx: 120,
		mirrorX: false,
		statusHint: "hint",
		cursorItemId: null,
		triggerItemId: null,
		...overrides,
	};
}

runSuite("resolveStateUpdater handles values and updaters", () => {
	assertEqual(resolveStateUpdater(5, 1), 5, "direct value should win");
	assertEqual(
		resolveStateUpdater((prev) => prev + 3, 2),
		5,
		"updater should receive prev",
	);
});

runSuite("createPlayerStore isolates instances and omits legacy expansion fields", () => {
	const initial = createInitialPlayerState();
	assertEqual(initial.petEdgeState, "normal", "initial edge state");
	assertEqual("particleBurst" in initial, false, "particleBurst field removed from store");
	assertEqual("petInteracted" in initial, false, "petInteracted field removed from store");
	assertEqual("petExpansion" in initial, false, "petExpansion field removed from store");
	assertEqual("expandDispatch" in initial, false, "expandDispatch field removed from store");
	assertEqual(
		"sidePanelFallbackSeq" in initial,
		false,
		"sidePanelFallbackSeq field removed from store",
	);

	const storeA = createPlayerStore();
	const storeB = createPlayerStore();
	assertEqual(
		"bumpParticleBurst" in storeA.getState(),
		false,
		"bumpParticleBurst removed from store",
	);

	storeA.getState().bumpRailCloseSignal();
	storeA.getState().bumpModelsRefreshKey();
	storeA.getState().bumpRuntimeEpoch();
	assertEqual(storeA.getState().railCloseSignal, 1, "railCloseSignal bumped");
	assertEqual(storeA.getState().modelsRefreshKey, 1, "modelsRefreshKey bumped");
	assertEqual(storeA.getState().runtimeEpoch, 1, "runtimeEpoch bumped");
	assertEqual(storeB.getState().railCloseSignal, 0, "storeB railCloseSignal isolated");

	storeA.getState().setField("chatOpen", (v) => !v);
	assertEqual(storeA.getState().chatOpen, true, "setField updater toggled chatOpen");
	assertEqual(storeB.getState().chatOpen, false, "storeB chatOpen isolated");
	storeA.getState().patch({ chatOpen: false, petHovered: true });
	assertEqual(storeA.getState().chatOpen, false, "patch cleared chatOpen");
	assertEqual(storeA.getState().petHovered, true, "patch set petHovered");
});

runSuite("resolveSideDockedPos handles wide and compact browser viewports", () => {
	const widePos = resolveSideDockedPos({
		stageSize: { width: 460, height: 620 },
		effectiveStageOffsetX: 270,
		effectiveStageOffsetY: 50,
		stageVisualBounds: {
			leftEdgeX: 100,
			rightEdgeX: 360,
			topEdgeY: 120,
			bottomEdgeY: 600,
			centerY: 360,
		},
		avoidOverlayRect: null,
		panelWidth: 268,
		panelEstHeight: 280,
		windowWidth: 1000,
		windowHeight: 720,
	});
	assert(
		widePos.x + widePos.width <= 370 || widePos.x >= 630,
		`expected panel outside centered character bounds [370,630], got x=${widePos.x}`,
	);
	assertEqual(widePos.width, 268, "wide viewport preserves panel width");
	assert(widePos.x >= 0 && widePos.x + widePos.width <= 1000, "panel fits wide viewport");

	const compactPos = resolveSideDockedPos({
		stageSize: { width: 320, height: 500 },
		effectiveStageOffsetX: 0,
		effectiveStageOffsetY: 0,
		stageVisualBounds: {
			leftEdgeX: 40,
			rightEdgeX: 280,
			topEdgeY: 60,
			bottomEdgeY: 460,
			centerY: 260,
		},
		avoidOverlayRect: null,
		panelWidth: 420,
		panelEstHeight: 300,
		windowWidth: 320,
		windowHeight: 500,
	});
	assert(compactPos.width <= 300, "compact panel width clamped");
	assert(compactPos.x >= 0 && compactPos.x + compactPos.width <= 320, "compact panel stays inside");
});

runSuite("resolveEffectiveStagePose resolves interactive, move, perform, and idle tiers", () => {
	const runPose = makePose("pose_run", 10);
	const hulaPose = makePose("pose_hula", 12);
	const walkPose = makePose("pose_walk", 8);

	const chaseRes = resolveEffectiveStagePose({
		activeInteractive: makeInteractive({
			mode: "cursor_chase",
			dynamicFps: 18,
			mirrorX: true,
			chaseSpeedPx: 40,
		}),
		activeRuleExec: makeExec("r_chase"),
		stepPoseAnimation: runPose,
		stepPropOverlays: [],
		roamRunState: { active: true, dir: 1, speed: 60 },
	});
	assertEqual(chaseRes.animation?.id, "pose_run", "chase uses step poseAnimation");
	assertEqual(chaseRes.fpsOverride, 18, "chase applies dynamic fps");
	assertEqual(chaseRes.mirrorX, true, "chase preserves mirrorX");
	assert(chaseRes.playKey?.startsWith("chase:"), "chase playKey prefixed");

	const chaseNoPose = resolveEffectiveStagePose({
		activeInteractive: makeInteractive({
			mode: "cursor_chase",
			dynamicFps: 18,
			mirrorX: true,
			chaseSpeedPx: 60,
		}),
		activeRuleExec: makeExec("r_chase_live2d"),
		stepPoseAnimation: null,
		stepPropOverlays: [],
		roamRunState: { active: true, dir: 1, speed: 60 },
	});
	assertEqual(chaseNoPose.animation, null, "chase without step pose falls back to Live2D");

	const chaseIdle = resolveEffectiveStagePose({
		activeInteractive: makeInteractive({
			mode: "cursor_chase",
			dynamicFps: 0,
			mirrorX: false,
			chaseSpeedPx: 5,
		}),
		activeRuleExec: makeExec("r_chase_idle"),
		stepPoseAnimation: runPose,
		stepPropOverlays: [],
		roamRunState: { active: true, dir: 1, speed: 60 },
	});
	assertEqual(chaseIdle.animation, null, "slow cursor_chase suppresses run pose");
	assertEqual(chaseIdle.playKey, null, "slow cursor_chase clears playKey");

	const tapRes = resolveEffectiveStagePose({
		activeInteractive: makeInteractive({
			mode: "tap_accelerate",
			dynamicFps: 24,
			mirrorX: false,
			chaseSpeedPx: 0,
		}),
		activeRuleExec: makeExec("r_tap"),
		stepPoseAnimation: hulaPose,
		stepPropOverlays: [],
		roamRunState: { active: true, dir: -1, speed: 60 },
	});
	assertEqual(tapRes.animation?.id, "pose_hula", "tap_accelerate uses step pose");
	assertEqual(tapRes.fpsOverride, 24, "tap_accelerate uses dynamic fps");
	assertEqual(tapRes.mirrorX, false, "tap_accelerate mirrorX");

	const performRes = resolveEffectiveStagePose({
		activeInteractive: null,
		activeRuleExec: makeExec("r_perform"),
		stepPoseAnimation: hulaPose,
		stepPropOverlays: [],
		roamRunState: { active: true, dir: -1, speed: 60 },
	});
	assertEqual(performRes.animation?.id, "pose_hula", "perform uses step pose");
	assertEqual(performRes.fpsOverride, null, "perform keeps native fps");
	assertEqual(performRes.mirrorX, false, "perform does not mirror");

	const moveExec = makeExec("r_move");
	moveExec.currentStep = { kind: "move", move: { mode: "horizontal" } };
	const moveLeftRes = resolveEffectiveStagePose({
		activeInteractive: null,
		activeRuleExec: moveExec,
		stepPoseAnimation: walkPose,
		stepPropOverlays: [],
		roamRunState: { active: true, dir: -1, speed: 140 },
	});
	assertEqual(moveLeftRes.animation?.id, "pose_walk", "move step plays configured step pose");
	assertEqual(moveLeftRes.mirrorX, true, "leftward move mirrors pose horizontally");
	assertEqual(moveLeftRes.fpsOverride, 8, "move step maps speed to dynamic fps");
	assert(moveLeftRes.playKey?.startsWith("move:"), "move playKey prefixed");

	const moveRightRes = resolveEffectiveStagePose({
		activeInteractive: null,
		activeRuleExec: moveExec,
		stepPoseAnimation: walkPose,
		stepPropOverlays: [],
		roamRunState: { active: true, dir: 1, speed: 210 },
	});
	assertEqual(moveRightRes.animation?.id, "pose_walk", "rightward move plays step pose");
	assertEqual(moveRightRes.mirrorX, false, "rightward move does not mirror");
	assert(
		(moveRightRes.fpsOverride ?? 0) > 8,
		"faster move speed increases fpsOverride above baseFps",
	);

	const moveStoppedRes = resolveEffectiveStagePose({
		activeInteractive: null,
		activeRuleExec: moveExec,
		stepPoseAnimation: walkPose,
		stepPropOverlays: [],
		roamRunState: { active: false, dir: 1, speed: 0 },
	});
	assertEqual(moveStoppedRes.animation, null, "stationary move step suppresses walk pose");

	const moveLive2DRes = resolveEffectiveStagePose({
		activeInteractive: null,
		activeRuleExec: moveExec,
		stepPoseAnimation: null,
		stepPropOverlays: [],
		roamRunState: { active: true, dir: 1, speed: 115 },
	});
	assertEqual(moveLive2DRes.animation, null, "move step without step pose falls back to Live2D");

	const noMirrorPose = { ...walkPose, id: "pose_front_glide", mirrorOnMove: false };
	const chaseNoMirrorRes = resolveEffectiveStagePose({
		activeInteractive: makeInteractive({
			mode: "cursor_chase",
			dynamicFps: 20,
			mirrorX: true,
			chaseSpeedPx: 50,
		}),
		activeRuleExec: makeExec("r_chase_nomirror"),
		stepPoseAnimation: noMirrorPose,
		stepPropOverlays: [],
		roamRunState: { active: true, dir: -1, speed: 120 },
	});
	assertEqual(
		chaseNoMirrorRes.animation?.id,
		"pose_front_glide",
		"mirrorOnMove=false chase still plays pose",
	);
	assertEqual(
		chaseNoMirrorRes.mirrorX,
		false,
		"mirrorOnMove=false suppresses cursor_chase mirrorX",
	);
	assertEqual(
		chaseNoMirrorRes.fpsOverride,
		null,
		"mirrorOnMove=false suppresses cursor_chase fpsOverride",
	);

	const moveNoMirrorRes = resolveEffectiveStagePose({
		activeInteractive: null,
		activeRuleExec: moveExec,
		stepPoseAnimation: noMirrorPose,
		stepPropOverlays: [],
		roamRunState: { active: true, dir: -1, speed: 180 },
	});
	assertEqual(
		moveNoMirrorRes.animation?.id,
		"pose_front_glide",
		"mirrorOnMove=false move still plays pose",
	);
	assertEqual(moveNoMirrorRes.mirrorX, false, "mirrorOnMove=false suppresses move mirrorX");
	assertEqual(moveNoMirrorRes.fpsOverride, null, "mirrorOnMove=false suppresses move fpsOverride");

	const idleRes = resolveEffectiveStagePose({
		activeInteractive: null,
		activeRuleExec: null,
		stepPoseAnimation: null,
		stepPropOverlays: [],
		roamRunState: { active: true, dir: -1, speed: 115 },
	});
	assertEqual(idleRes.animation, null, "idle state never triggers legacy implicit roam pose");
});

console.log(`PASS: player/src/store/usePlayerStore.test.ts (${passed} test suites passed)`);
