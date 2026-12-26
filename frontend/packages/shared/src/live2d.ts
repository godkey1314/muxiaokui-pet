export {
	Live2DTextureRefRegistry,
	preloadLive2DRenderer,
} from "./live2d/cubismModelSupport.ts";
export {
	buildPetInteractiveRects,
	clampFloatingRect,
	type Live2DGazeSource,
	type Live2DLoadedMetadata,
	type Live2DModelSource,
	type Live2DStagePhase,
	type Live2DStageStatus,
	measureUntransformedClientRect,
	padClientRect,
	type PetInteractiveRectsInput,
	type UntransformedClientRect,
} from "./live2d/hitRectsAndDom.ts";
export {
	applyCalibratedBreathParameters,
	type BreathConfigurableModel,
	type BreathParameterConstructor,
	type BreathParameterLike,
	DEFAULT_LIVE2D_BREATH_SPEC,
	hasHeadTransformChanged,
	LipSyncSmoother,
	type LipSyncSmootherConfig,
	type Live2DBreathWaveSpec,
	resolveLipSyncParamIds,
} from "./live2d/lipSyncAndBreath.ts";
export {
	Live2DStageEngine,
	type Live2DStageEngineOptions,
} from "./live2d/live2dStageEngine.ts";
export {
	computePetChromeLayout,
	computePetStageLogicalSize,
	type PetChromeLayout,
	type PetChromeLayoutInput,
	type PetStageLogicalSizeInput,
	type PetStageVisualBounds,
} from "./live2d/petChromeLayout.ts";
export {
	computePetSidePanelLayout,
	type PetSidePanelLayoutInput,
	type PetSidePanelLayoutResult,
	type PetWindowExpandDirection,
	type PetWindowExpandSide,
	type PetWindowExpansion,
} from "./live2d/petSidePanelLayout.ts";
export {
	computeLive2DLayout,
	computeModelHitRect,
	computeModelVisualRect,
	DEFAULT_LIVE2D_DISPLAY,
	DEFAULT_MODEL_VISIBLE_FRACTION,
	extractModelVisibleFraction,
	LIVE2D_OFFSET_MAX,
	LIVE2D_OFFSET_MIN,
	LIVE2D_SCALE_MAX,
	LIVE2D_SCALE_MIN,
	type Live2DClientRect,
	type Live2DLayoutResult,
	type Live2DVisibleFraction,
	type ModelBoundsParams,
	normalizeLive2DDisplay,
	normalizeVisibleFraction,
	PET_ORBS_GAP_PX,
	PET_REFERENCE_STAGE_HEIGHT,
	PET_REFERENCE_STAGE_WIDTH,
	PET_SIDE_PANEL_GAP_PX,
	PET_STAGE_HEADROOM_PX,
	PET_STAGE_MAX_HEIGHT,
	PET_STAGE_MAX_WIDTH,
	PET_STAGE_MIN_HEIGHT,
	PET_STAGE_MIN_WIDTH,
	type VisibleFractionModelLike,
} from "./live2d/stageGeometry.ts";
export {
	isIdleMotionGroup,
	readActiveMotionGroup,
	resetLive2DExpressionManager,
} from "./live2dMotionControl.ts";
