import type { Cubism4InternalModel, Live2DModel } from "pixi-live2d-display-lipsyncpatch/cubism4";
import type { BreathParameterConstructor, BreathParameterLike } from "./lipSyncAndBreath.ts";

export interface CoreModelWithParams {
	_model?: {
		parameters?: {
			ids?: readonly string[];
		};
	};
	getParameterCount?: () => number;
	getParameterValueById?: (parameterId: string) => number;
	setParameterValueById: (parameterId: string, value: number, weight?: number) => void;
}

export interface EventEmitterLike {
	on: (event: string, listener: () => void) => unknown;
	off: (event: string, listener: () => void) => unknown;
}

export function asEventEmitter(target: unknown): EventEmitterLike | null {
	if (typeof target !== "object" || target === null) {
		return null;
	}
	const candidate = target as Partial<EventEmitterLike>;
	if (typeof candidate.on === "function" && typeof candidate.off === "function") {
		return candidate as EventEmitterLike;
	}
	return null;
}

export type GlobalWithCubism = typeof globalThis & {
	Live2DCubismCore?: unknown;
};

export type Cubism4Module = typeof import("pixi-live2d-display-lipsyncpatch/cubism4") & {
	BreathParameterData?: BreathParameterConstructor<BreathParameterLike>;
};

let rendererPreloadPromise: Promise<void> | null = null;

export function preloadLive2DRenderer(): Promise<void> {
	if (rendererPreloadPromise) {
		return rendererPreloadPromise;
	}
	const task = Promise.all([
		import("pixi.js"),
		import("pixi-live2d-display-lipsyncpatch/cubism4"),
	]).then(
		() => undefined,
		() => {
			if (rendererPreloadPromise === task) {
				rendererPreloadPromise = null;
			}
		},
	);
	rendererPreloadPromise = task;
	return task;
}

export function extractAvailableParameterIds(internalModel: Cubism4InternalModel): string[] {
	const core = internalModel.coreModel as unknown as CoreModelWithParams;
	const ids = core?._model?.parameters?.ids;
	if (Array.isArray(ids) && ids.length > 0) {
		return ids.filter((id): id is string => typeof id === "string" && id.length > 0);
	}
	return [];
}

export function extractExpressionsFromModel(internalModel: Cubism4InternalModel): string[] {
	const defs = internalModel.motionManager.expressionManager?.definitions;
	if (!Array.isArray(defs)) {
		return [];
	}
	const out: string[] = [];
	for (const def of defs) {
		const name =
			typeof def === "object" && def !== null && "Name" in def && typeof def.Name === "string"
				? def.Name.trim()
				: "";
		if (name.length > 0 && !out.includes(name)) {
			out.push(name);
		}
	}
	return out;
}

export function extractMotionGroupsFromModel(internalModel: Cubism4InternalModel): string[] {
	const defs = internalModel.motionManager.definitions;
	if (!defs || typeof defs !== "object") {
		return [];
	}
	return Object.entries(defs)
		.filter(([group, list]) => group.trim().length > 0 && Array.isArray(list) && list.length > 0)
		.map(([group]) => group.trim());
}

export class Live2DTextureRefRegistry {
	private readonly inflight = new Map<string, number>();
	private readonly mounted = new Map<string, number>();

	beginLoad(modelUrl: string): void {
		if (!modelUrl) {
			return;
		}
		this.inflight.set(modelUrl, (this.inflight.get(modelUrl) ?? 0) + 1);
	}

	endLoad(modelUrl: string): void {
		if (!modelUrl) {
			return;
		}
		const next = (this.inflight.get(modelUrl) ?? 0) - 1;
		if (next <= 0) {
			this.inflight.delete(modelUrl);
		} else {
			this.inflight.set(modelUrl, next);
		}
	}

	acquireMounted(modelUrl: string): void {
		if (!modelUrl) {
			return;
		}
		this.mounted.set(modelUrl, (this.mounted.get(modelUrl) ?? 0) + 1);
	}

	releaseMounted(modelUrl: string): boolean {
		if (!modelUrl) {
			return true;
		}
		const next = (this.mounted.get(modelUrl) ?? 0) - 1;
		if (next <= 0) {
			this.mounted.delete(modelUrl);
		} else {
			this.mounted.set(modelUrl, next);
		}
		return this.canDestroyTextures(modelUrl);
	}

	canDestroyTextures(modelUrl: string): boolean {
		if (!modelUrl) {
			return true;
		}
		return (this.mounted.get(modelUrl) ?? 0) === 0 && (this.inflight.get(modelUrl) ?? 0) === 0;
	}
}

export const sharedTextureRefs = new Live2DTextureRefRegistry();

export function destroyLive2DModelSafe(
	model: Live2DModel<Cubism4InternalModel>,
	destroyTextures: boolean,
): void {
	try {
		model.destroy({ children: true, texture: destroyTextures, baseTexture: destroyTextures });
	} catch {
		try {
			if (model.internalModel && !model.internalModel.destroyed) {
				model.internalModel.destroy();
			}
		} catch {
			// Ignore secondary teardown errors when WebGL context is already lost.
		}
	}
}

export interface SampledPoseChannels {
	angleX: number;
	angleY: number;
	angleZ: number;
	breath: number;
	bodyAngleX: number;
	bodyAngleY: number;
	bodyAngleZ: number;
	stand: number;
	armL: number;
	armR: number;
}

export const ZERO_SAMPLED_POSE: SampledPoseChannels = {
	angleX: 0,
	angleY: 0,
	angleZ: 0,
	breath: 0,
	bodyAngleX: 0,
	bodyAngleY: 0,
	bodyAngleZ: 0,
	stand: 0,
	armL: 0,
	armR: 0,
};

function readCoreParameter(
	core: CoreModelWithParams,
	availableParamIds: ReadonlySet<string>,
	paramId: string,
): number {
	if (typeof core.getParameterValueById !== "function") {
		return 0;
	}
	if (availableParamIds.size > 0 && !availableParamIds.has(paramId)) {
		return 0;
	}
	try {
		const val = core.getParameterValueById(paramId);
		return typeof val === "number" && Number.isFinite(val) ? val : 0;
	} catch {
		return 0;
	}
}

export function samplePoseChannelsFromCore(
	core: CoreModelWithParams | undefined,
	availableParamIds: ReadonlySet<string>,
	ids: {
		angleX: string;
		angleY: string;
		angleZ: string;
		breath: string;
		bodyAngleX: string;
	},
): SampledPoseChannels {
	if (!core) {
		return { ...ZERO_SAMPLED_POSE };
	}
	return {
		angleX: readCoreParameter(core, availableParamIds, ids.angleX),
		angleY: readCoreParameter(core, availableParamIds, ids.angleY),
		angleZ: readCoreParameter(core, availableParamIds, ids.angleZ),
		breath: readCoreParameter(core, availableParamIds, ids.breath),
		bodyAngleX: readCoreParameter(core, availableParamIds, ids.bodyAngleX),
		bodyAngleY: readCoreParameter(core, availableParamIds, "ParamBodyAngleY"),
		bodyAngleZ: readCoreParameter(core, availableParamIds, "ParamBodyAngleZ"),
		stand: availableParamIds.has("ParamStand")
			? readCoreParameter(core, availableParamIds, "ParamStand")
			: 0,
		armL: availableParamIds.has("ParamArmL")
			? readCoreParameter(core, availableParamIds, "ParamArmL")
			: 0,
		armR: availableParamIds.has("ParamArmR")
			? readCoreParameter(core, availableParamIds, "ParamArmR")
			: 0,
	};
}
