import {
	type InteractiveStepSnapshot,
	type Live2DClientRect,
	type MinigameFrameBox,
	type MinigameFrameSpec,
	PET_STAGE_MIN_HEIGHT,
	PET_STAGE_MIN_WIDTH,
	type PetAnimationView,
	type PetRuleExecutionState,
	type PetRuleRuntimeSnapshot,
	type PetStageVisualBounds,
	type RuntimeBootstrapStatus,
	type StageMediaState,
	computeMinigameFrameBox,
	computePetSidePanelLayout,
	computeSideRunFps,
} from "@muxiaokui/shared";

export const EMPTY_BOOTSTRAP: RuntimeBootstrapStatus = {
	active: false,
	steps: [],
};

export const INITIAL_STAGE_MEDIA: StageMediaState = {
	phase: "idle",
	speakingText: "",
	muted: false,
	autoplayBlocked: false,
	queueDepth: 0,
	error: null,
};

export const INITIAL_RULE_RUNTIME_SNAPSHOT: PetRuleRuntimeSnapshot = {
	versionTag: "",
	stateVars: [],
	stateValues: {},
	equippedSlots: {},
	rules: [],
	activeExecution: null,
	activeTriggerType: null,
	activeStateBinding: null,
	activeAiTriggerState: null,
	activeStepResolution: null,
	activeStepFallbackProps: [],
	activeInteractive: null,
	activeMove: null,
	aiChatEnabled: false,
	conversationBusy: false,
	externalLocked: false,
};

export const BUBBLE_IDLE_HIDE_MS = 10000;
export const PET_TOAST_HIDE_MS = 3600;
export const PET_HOVER_LEAVE_MS = 320;
export const DRAG_THRESHOLD_PX = 5;
export const PET_MENU_WIDTH = 240;
export const PET_MENU_ESTIMATED_HEIGHT = 330;
export const PET_INTERACTION_PANEL_WIDTH = 268;
export const PET_INTERACTION_PANEL_ESTIMATED_HEIGHT = 276;
export const PET_MODEL_HUB_PANEL_WIDTH = 544;
export const PET_MODEL_HUB_PANEL_HEIGHT = 364;
// Exact CSS box-model budget for PetMinigameDrawer (iframe wrapper uses `box-content` + `border-2`):
//   Width:  4px (`.pet-menu` border) + 20px (`p-2.5`) + 4px (iframe `border-2`) = 28px
//   Height: 28px (borders+padding) + 32px (fixed topbar `h-6 mb-2`) = 60px compact
//           60px + 30px (`gap-1.5` 6px + fixed controls hint `h-6` 24px) = 90px with hint
export const PET_MINIGAME_DRAWER_CHROME_W = 28;
export const PET_MINIGAME_DRAWER_CHROME_H = 90;
export const PET_MINIGAME_DRAWER_COMPACT_H = 60;
export const PET_ASSETS_REFRESH_MIN_INTERVAL_MS = 3000;
export const DOM_POINTER_PRIORITY_WINDOW_MS = 90;

export interface PetMinigameDrawerLayout {
	showControlsHint: boolean;
	frameBox: MinigameFrameBox;
	effectiveDrawerWidth: number;
}

export function computePetMinigameDrawerDims(
	frame: MinigameFrameSpec,
	hasControls: boolean,
): { width: number; height: number } {
	const chromeH = hasControls ? PET_MINIGAME_DRAWER_CHROME_H : PET_MINIGAME_DRAWER_COMPACT_H;
	return {
		width: Math.max(240, frame.baseWidth + PET_MINIGAME_DRAWER_CHROME_W),
		height: Math.max(200, frame.baseHeight + chromeH),
	};
}

export function computePetMinigameDrawerLayout(
	frame: MinigameFrameSpec,
	hasControls: boolean,
	width: number,
	maxHeight: number,
): PetMinigameDrawerLayout {
	const showControlsHint = hasControls && maxHeight >= 220;
	const headerFooterReserve = showControlsHint
		? PET_MINIGAME_DRAWER_CHROME_H
		: PET_MINIGAME_DRAWER_COMPACT_H;
	const innerMaxW = Math.max(120, width - PET_MINIGAME_DRAWER_CHROME_W);
	const innerMaxH = Math.max(120, maxHeight - headerFooterReserve);
	const frameBox = computeMinigameFrameBox(frame, innerMaxW, innerMaxH);
	const effectiveDrawerWidth = Math.min(
		width,
		Math.max(Math.min(width, 240), frameBox.width + PET_MINIGAME_DRAWER_CHROME_W),
	);
	return { showControlsHint, frameBox, effectiveDrawerWidth };
}

export interface SideDockedPosInput {
	stageSize: { width: number; height: number };
	effectiveStageOffsetX: number;
	effectiveStageOffsetY: number;
	stageVisualBounds: PetStageVisualBounds;
	avoidOverlayRect: Live2DClientRect | null;
	panelWidth: number;
	panelEstHeight: number;
	windowWidth?: number;
	windowHeight?: number;
	ignoreAvoidOverlay?: boolean;
	preferVerticalDock?: boolean;
}

export function resolveSideDockedPos(input: SideDockedPosInput): {
	x: number;
	y: number;
	width: number;
	height: number;
} {
	const fallbackW =
		typeof window !== "undefined" && window.innerWidth > 0
			? window.innerWidth
			: input.stageSize.width > 0
				? input.stageSize.width
				: PET_STAGE_MIN_WIDTH;
	const fallbackH =
		typeof window !== "undefined" && window.innerHeight > 0
			? window.innerHeight
			: input.stageSize.height > 0
				? input.stageSize.height
				: PET_STAGE_MIN_HEIGHT;
	const vpW = input.windowWidth != null && input.windowWidth > 0 ? input.windowWidth : fallbackW;
	const vpH = input.windowHeight != null && input.windowHeight > 0 ? input.windowHeight : fallbackH;
	const targetW = Math.min(input.panelWidth, Math.max(200, vpW - 20));
	const pos = computePetSidePanelLayout({
		viewportWidth: vpW,
		viewportHeight: vpH,
		panelWidth: targetW,
		panelHeight: input.panelEstHeight,
		expandSide: "none",
		stageOffsetX: input.effectiveStageOffsetX,
		stageOffsetY: input.effectiveStageOffsetY,
		stageVisualBounds: input.stageVisualBounds,
		avoidOverlayRect: input.avoidOverlayRect,
		ignoreAvoidOverlay: input.ignoreAvoidOverlay,
		preferVerticalDock: input.preferVerticalDock,
		padPx: 10,
	});
	return { x: pos.x, y: pos.y, width: pos.width, height: pos.height };
}

export interface EffectiveStagePoseInput {
	activeInteractive: InteractiveStepSnapshot | null;
	activeRuleExec: PetRuleExecutionState | null;
	stepPoseAnimation: PetAnimationView | null;
	stepPropOverlays: PetAnimationView[];
	roamRunState: { active: boolean; dir: -1 | 1; speed: number };
}

export interface EffectiveStagePose {
	animation: PetAnimationView | null;
	playKey: string | null;
	fpsOverride: number | null;
	mirrorX: boolean;
	propOverlays: PetAnimationView[];
}

/**
 * Resolves effective stage pose override + dynamic FPS + horizontal mirror across:
 * 1) active interactive rule step (`tap_accelerate` dynamic FPS or `cursor_chase` step pose),
 * 2) rule-driven desktop `move` step with optional step pose (auto-mirror + speed-mapped FPS),
 * 3) standard `perform` rule step pose override.
 */
export function resolveEffectiveStagePose(input: EffectiveStagePoseInput): EffectiveStagePose {
	const rulePlayKey = input.activeRuleExec
		? `${input.activeRuleExec.ruleId}:${input.activeRuleExec.startedAtMs}:${input.activeRuleExec.stepIndex}:${input.activeRuleExec.stepStartedAtMs}`
		: null;
	const resolvedProps = input.stepPropOverlays;

	if (input.activeInteractive) {
		if (input.activeInteractive.mode === "cursor_chase") {
			const runPose = input.stepPoseAnimation;
			if (runPose && input.activeInteractive.chaseSpeedPx > 14) {
				const allowMirrorAndPace = runPose.mirrorOnMove !== false;
				return {
					animation: runPose,
					playKey: rulePlayKey ? `chase:${rulePlayKey}` : null,
					fpsOverride: allowMirrorAndPace ? input.activeInteractive.dynamicFps : null,
					mirrorX: allowMirrorAndPace ? input.activeInteractive.mirrorX : false,
					propOverlays: resolvedProps,
				};
			}
			return {
				animation: null,
				playKey: null,
				fpsOverride: null,
				mirrorX: false,
				propOverlays: resolvedProps,
			};
		}
		const interactivePose = input.stepPoseAnimation;
		return {
			animation: interactivePose,
			playKey: interactivePose ? rulePlayKey : null,
			fpsOverride:
				input.activeInteractive.mode === "tap_accelerate"
					? input.activeInteractive.dynamicFps
					: null,
			mirrorX: input.activeInteractive.mirrorX,
			propOverlays: resolvedProps,
		};
	}

	if (input.activeRuleExec?.currentStep.kind === "move") {
		if (input.stepPoseAnimation && input.roamRunState.active && input.roamRunState.speed > 14) {
			const allowMirrorAndPace = input.stepPoseAnimation.mirrorOnMove !== false;
			return {
				animation: input.stepPoseAnimation,
				playKey: rulePlayKey ? `move:${rulePlayKey}` : null,
				fpsOverride: allowMirrorAndPace
					? computeSideRunFps(input.roamRunState.speed, input.stepPoseAnimation.fps)
					: null,
				mirrorX: allowMirrorAndPace ? input.roamRunState.dir < 0 : false,
				propOverlays: resolvedProps,
			};
		}
		return {
			animation: null,
			playKey: null,
			fpsOverride: null,
			mirrorX: false,
			propOverlays: resolvedProps,
		};
	}

	if (input.stepPoseAnimation) {
		return {
			animation: input.stepPoseAnimation,
			playKey: rulePlayKey,
			fpsOverride: null,
			mirrorX: false,
			propOverlays: resolvedProps,
		};
	}

	return {
		animation: null,
		playKey: null,
		fpsOverride: null,
		mirrorX: false,
		propOverlays: resolvedProps,
	};
}
