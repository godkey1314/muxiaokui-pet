import type {
	Cubism4InternalModel,
	Live2DModel,
	MotionPriority,
} from "pixi-live2d-display-lipsyncpatch/cubism4";
import type { Container } from "pixi.js";
import {
	LIVE2D_MOTION_PRIORITY_FORCE,
	LIVE2D_MOTION_PRIORITY_IDLE,
	isIdleMotionGroup,
	readActiveMotionGroup,
	resetLive2DExpressionManager,
	stopActiveLive2DMotion,
} from "../live2dMotionControl.ts";
import {
	type Live2DMotionLoopController,
	handleControlledMotionFinish,
	playControlledLive2DMotion,
} from "../live2dMotionLoop.ts";
import {
	type CoreModelWithParams,
	type Cubism4Module,
	type SampledPoseChannels,
	ZERO_SAMPLED_POSE,
	asEventEmitter,
	destroyLive2DModelSafe,
	extractAvailableParameterIds,
	extractExpressionsFromModel,
	extractMotionGroupsFromModel,
	samplePoseChannelsFromCore,
	sharedTextureRefs,
} from "./cubismModelSupport.ts";
import type { Live2DLoadedMetadata, Live2DModelSource } from "./hitRectsAndDom.ts";
import {
	DEFAULT_LIVE2D_BREATH_SPEC,
	type LipSyncSmoother,
	applyCalibratedBreathParameters,
	resolveLipSyncParamIds,
} from "./lipSyncAndBreath.ts";
import {
	DEFAULT_MODEL_VISIBLE_FRACTION,
	type Live2DVisibleFraction,
	type VisibleFractionModelLike,
	clamp,
	extractModelVisibleFraction,
} from "./stageGeometry.ts";

/**
 * Owns the currently mounted Cubism 4 model instance, its texture reference lease,
 * parameter/expression/motion catalogs, frame-locked `beforeModelUpdate` lip-sync & pose sampling,
 * and motion finish hooks.
 */
export class MountedCubismSession {
	private cubismModule: Cubism4Module | null = null;
	private model: Live2DModel<Cubism4InternalModel> | null = null;
	private mountedModelUrl: string | null = null;
	private beforeUpdateHandler: (() => void) | null = null;
	private motionFinishHandler: (() => void) | null = null;
	private visibleFraction: Live2DVisibleFraction = { ...DEFAULT_MODEL_VISIBLE_FRACTION };
	private modelCanvasSize: { width: number; height: number } | null = null;
	private activeLipSyncParams: string[] = [];
	private availableParamIds = new Set<string>();
	private availableExpressions = new Set<string>();
	private availableMotionGroups = new Set<string>();
	private loadedMetadata: Live2DLoadedMetadata | null = null;
	private sampledPose: SampledPoseChannels = { ...ZERO_SAMPLED_POSE };
	private wasDrivingMouth = false;
	private motionRequestSeq = 0;

	getModel(): Live2DModel<Cubism4InternalModel> | null {
		return this.model;
	}

	getSampledPose(): SampledPoseChannels {
		return this.sampledPose;
	}

	getVisibleFraction(): Live2DVisibleFraction {
		return { ...this.visibleFraction };
	}

	getModelCanvasSize(): { width: number; height: number } | null {
		return this.modelCanvasSize ? { ...this.modelCanvasSize } : null;
	}

	getMetadata(): Live2DLoadedMetadata | null {
		if (!this.loadedMetadata) {
			return null;
		}
		return {
			expressions: [...this.loadedMetadata.expressions],
			motionGroups: [...this.loadedMetadata.motionGroups],
			lipSyncParams: [...this.loadedMetadata.lipSyncParams],
		};
	}

	isIdleGroup(group: string): boolean {
		return isIdleMotionGroup(group, this.model?.internalModel?.motionManager?.groups?.idle);
	}

	getActiveMotionGroup(): string | null {
		return readActiveMotionGroup(this.model?.internalModel?.motionManager);
	}

	hasExpression(name: string): boolean {
		const trimmed = name.trim();
		return trimmed.length > 0 && this.availableExpressions.has(trimmed);
	}

	hasMotionGroup(group: string): boolean {
		const trimmed = group.trim();
		return trimmed.length > 0 && this.availableMotionGroups.has(trimmed);
	}

	mount(params: {
		loaded: Live2DModel<Cubism4InternalModel>;
		source: Live2DModelSource;
		cubismMod: Cubism4Module;
		stage: Container;
		smoother: LipSyncSmoother;
		motionLoop: Live2DMotionLoopController;
		getManualMouthOpen: () => number | null;
		getDeltaMs: () => number;
		isDisposed: () => boolean;
		onMotionFinish?: (group: string | null) => void;
	}): Live2DLoadedMetadata {
		const { loaded, source, cubismMod, stage, smoother, motionLoop } = params;
		this.cubismModule = cubismMod;
		sharedTextureRefs.acquireMounted(source.modelUrl);
		this.mountedModelUrl = source.modelUrl;
		this.model = loaded;
		loaded.anchor.set(0.5, 0.5);

		const internal = loaded.internalModel;
		const availableIds = extractAvailableParameterIds(internal);
		this.availableParamIds = new Set(availableIds);
		applyCalibratedBreathParameters(
			internal,
			cubismMod.BreathParameterData,
			DEFAULT_LIVE2D_BREATH_SPEC,
			this.availableParamIds,
		);
		this.activeLipSyncParams = resolveLipSyncParamIds(
			[...(source.lipSyncParams ?? []), ...(internal.motionManager.lipSyncIds ?? [])],
			availableIds,
		);

		const poseParamIds = {
			angleX: internal.idParamAngleX?.trim() || "ParamAngleX",
			angleY: internal.idParamAngleY?.trim() || "ParamAngleY",
			angleZ: internal.idParamAngleZ?.trim() || "ParamAngleZ",
			breath: internal.idParamBreath?.trim() || "ParamBreath",
			bodyAngleX: internal.idParamBodyAngleX?.trim() || "ParamBodyAngleX",
		};

		const handleBeforeUpdate = () => {
			if (params.isDisposed() || this.model !== loaded) {
				return;
			}
			const dtMs = params.getDeltaMs();
			if (this.activeLipSyncParams.length > 0) {
				const manual = params.getManualMouthOpen();
				const mouthValue = manual !== null ? manual : smoother.step(dtMs);
				if (manual !== null || mouthValue > 0 || this.wasDrivingMouth) {
					for (const paramId of this.activeLipSyncParams) {
						internal.coreModel.setParameterValueById(paramId, mouthValue, 1);
					}
					this.wasDrivingMouth = manual !== null || mouthValue > 0;
				}
			}
			this.sampledPose = samplePoseChannelsFromCore(
				internal.coreModel as unknown as CoreModelWithParams | undefined,
				this.availableParamIds,
				poseParamIds,
			);
		};
		this.beforeUpdateHandler = handleBeforeUpdate;
		asEventEmitter(internal)?.on("beforeModelUpdate", handleBeforeUpdate);

		const handleMotionFinish = () => {
			if (params.isDisposed() || this.model !== loaded) {
				return;
			}
			const finishedGroup = internal.motionManager.state.currentGroup?.trim() || null;
			void handleControlledMotionFinish<MotionPriority>(
				motionLoop,
				this.buildMotionControlContext(loaded, params.isDisposed),
				finishedGroup,
				params.onMotionFinish,
			);
		};
		this.motionFinishHandler = handleMotionFinish;
		asEventEmitter(internal.motionManager)?.on("motionFinish", handleMotionFinish);

		stage.addChild(loaded);
		try {
			internal.pose?.updateParameters(internal.coreModel, 0);
			internal.coreModel.update();
		} catch {
			// Best-effort initial pose update.
		}
		this.visibleFraction = extractModelVisibleFraction(
			internal as unknown as VisibleFractionModelLike,
		);
		const modelCanvasW = internal.width || internal.originalWidth;
		const modelCanvasH = internal.height || internal.originalHeight;
		this.modelCanvasSize =
			modelCanvasW > 0 && modelCanvasH > 0 ? { width: modelCanvasW, height: modelCanvasH } : null;

		const expressions = extractExpressionsFromModel(internal);
		const motionGroups = extractMotionGroupsFromModel(internal);
		this.availableExpressions = new Set(expressions);
		this.availableMotionGroups = new Set(motionGroups);
		const meta: Live2DLoadedMetadata = {
			expressions,
			motionGroups,
			lipSyncParams: [...this.activeLipSyncParams],
		};
		this.loadedMetadata = meta;

		if (this.availableMotionGroups.has("Idle")) {
			void loaded.motion("Idle", 0, cubismMod.MotionPriority.IDLE).catch(() => {});
		}
		return {
			expressions: [...expressions],
			motionGroups: [...motionGroups],
			lipSyncParams: [...this.activeLipSyncParams],
		};
	}

	detach(stage: Container | null, motionLoop: Live2DMotionLoopController): void {
		this.motionRequestSeq += 1;
		motionLoop.stop();
		this.availableExpressions.clear();
		this.availableMotionGroups.clear();
		this.availableParamIds.clear();
		this.loadedMetadata = null;
		this.visibleFraction = { ...DEFAULT_MODEL_VISIBLE_FRACTION };
		this.modelCanvasSize = null;
		this.activeLipSyncParams = [];
		this.wasDrivingMouth = false;
		this.sampledPose = { ...ZERO_SAMPLED_POSE };

		if (!this.model) {
			return;
		}
		const current = this.model;
		const prevUrl = this.mountedModelUrl ?? "";
		this.model = null;
		this.mountedModelUrl = null;
		if (this.beforeUpdateHandler) {
			asEventEmitter(current.internalModel)?.off("beforeModelUpdate", this.beforeUpdateHandler);
			this.beforeUpdateHandler = null;
		}
		if (this.motionFinishHandler) {
			asEventEmitter(current.internalModel?.motionManager)?.off(
				"motionFinish",
				this.motionFinishHandler,
			);
			this.motionFinishHandler = null;
		}
		if (stage && current.parent === stage) {
			stage.removeChild(current);
		}
		destroyLive2DModelSafe(current, sharedTextureRefs.releaseMounted(prevUrl));
	}

	async playExpression(name: string | null): Promise<boolean> {
		if (!this.model) {
			return false;
		}
		try {
			if (name === null) {
				return resetLive2DExpressionManager(
					this.model.internalModel.motionManager.expressionManager,
				);
			}
			const trimmed = name.trim();
			if (!trimmed || !this.availableExpressions.has(trimmed)) {
				return false;
			}
			return await this.model.expression(trimmed);
		} catch {
			return false;
		}
	}

	stopActiveMotion(isDisposed: boolean): void {
		this.motionRequestSeq += 1;
		if (!isDisposed && this.model) {
			stopActiveLive2DMotion(this.model, this.availableParamIds);
		}
	}

	async playMotion(
		motionLoop: Live2DMotionLoopController,
		isDisposed: () => boolean,
		group: string,
		index?: number,
		options?: { loop?: boolean },
	): Promise<boolean> {
		const trimmed = group.trim();
		const targetModel = this.model;
		if (isDisposed() || !targetModel) {
			if (!options?.loop || isIdleMotionGroup(trimmed)) {
				motionLoop.stop();
			}
			return false;
		}
		if (!trimmed || !this.availableMotionGroups.has(trimmed)) {
			if (
				!options?.loop ||
				isIdleMotionGroup(trimmed, targetModel.internalModel.motionManager.groups?.idle)
			) {
				motionLoop.stop();
			}
			return false;
		}
		return playControlledLive2DMotion<MotionPriority>(
			motionLoop,
			this.buildMotionControlContext(targetModel, isDisposed),
			trimmed,
			index,
			options,
		);
	}

	focusNormalized(normX: number, normY: number): void {
		if (!this.model || !Number.isFinite(normX) || !Number.isFinite(normY)) {
			return;
		}
		this.model.internalModel.focusController.focus(clamp(normX, -1, 1), clamp(-normY, -1, 1));
	}

	focusLocalPoint(x: number, y: number): void {
		this.model?.focus(x, y);
	}

	resetFocus(): void {
		this.model?.internalModel.focusController.focus(0, 0);
	}

	private buildMotionControlContext(
		targetModel: Live2DModel<Cubism4InternalModel>,
		isDisposed: () => boolean,
	) {
		const idlePriority: MotionPriority =
			this.cubismModule?.MotionPriority.IDLE ?? (LIVE2D_MOTION_PRIORITY_IDLE as MotionPriority);
		const forcePriority: MotionPriority =
			this.cubismModule?.MotionPriority.FORCE ?? (LIVE2D_MOTION_PRIORITY_FORCE as MotionPriority);
		return {
			model: targetModel,
			availableParamIds: this.availableParamIds,
			priorities: { idle: idlePriority, force: forcePriority },
			allocateRequestSeq: () => ++this.motionRequestSeq,
			isRequestSeqCurrent: (seq: number) =>
				!isDisposed() && this.model === targetModel && seq === this.motionRequestSeq,
		};
	}
}
