import type { Live2DHeadTransform } from "../petAssets.ts";
import { clamp } from "./stageGeometry.ts";

const FALLBACK_LIPSYNC_PARAM_IDS = [
	"ParamMouthOpenY",
	"ParamA",
	"PARAM_MOUTH_OPEN_Y",
	"MouthOpenY",
] as const;

export function resolveLipSyncParamIds(
	declared: readonly string[] | undefined,
	availableIds: readonly string[],
): string[] {
	const availableSet = new Set(availableIds.map((id) => id.trim()).filter((id) => id.length > 0));
	const hasCatalog = availableSet.size > 0;
	const out: string[] = [];
	const pushUnique = (id: string) => {
		const trimmed = id.trim();
		if (trimmed.length > 0 && !out.includes(trimmed)) {
			out.push(trimmed);
		}
	};

	if (declared) {
		for (const id of declared) {
			const trimmed = id.trim();
			if (!trimmed) {
				continue;
			}
			if (!hasCatalog || availableSet.has(trimmed)) {
				pushUnique(trimmed);
			}
		}
	}
	if (out.length > 0) {
		return out;
	}

	if (hasCatalog) {
		for (const candidate of FALLBACK_LIPSYNC_PARAM_IDS) {
			if (availableSet.has(candidate)) {
				pushUnique(candidate);
				return out;
			}
		}
		return [];
	}

	return ["ParamMouthOpenY"];
}

export interface LipSyncSmootherConfig {
	noiseGate?: number;
	gain?: number;
	exponent?: number;
	attackMs?: number;
	releaseMs?: number;
}

export class LipSyncSmoother {
	private readonly noiseGate: number;
	private readonly gain: number;
	private readonly exponent: number;
	private readonly attackMs: number;
	private readonly releaseMs: number;
	private targetOpen = 0;
	private currentOpen = 0;

	constructor(config: LipSyncSmootherConfig = {}) {
		this.noiseGate = config.noiseGate ?? 0.015;
		this.gain = config.gain ?? 4.8;
		this.exponent = config.exponent ?? 0.78;
		this.attackMs = Math.max(1, config.attackMs ?? 42);
		this.releaseMs = Math.max(1, config.releaseMs ?? 115);
	}

	mapRmsToOpenness(rms: number): number {
		if (!Number.isFinite(rms) || rms <= this.noiseGate) {
			return 0;
		}
		const normalized = clamp((rms - this.noiseGate) * this.gain, 0, 1);
		return clamp(normalized ** this.exponent, 0, 1);
	}

	setTargetRms(rms: number): void {
		this.targetOpen = this.mapRmsToOpenness(rms);
	}

	getCurrentValue(): number {
		return this.currentOpen;
	}

	getTargetValue(): number {
		return this.targetOpen;
	}

	reset(): void {
		this.targetOpen = 0;
		this.currentOpen = 0;
	}

	step(dtMs: number): number {
		const dt = Number.isFinite(dtMs) && dtMs > 0 ? Math.min(dtMs, 200) : 0;
		if (dt > 0) {
			const tau = this.targetOpen >= this.currentOpen ? this.attackMs : this.releaseMs;
			const alpha = 1 - Math.exp(-dt / tau);
			this.currentOpen += (this.targetOpen - this.currentOpen) * alpha;
		}
		if (this.targetOpen === 0 && this.currentOpen < 0.002) {
			this.currentOpen = 0;
		}
		return clamp(this.currentOpen, 0, 1);
	}
}

export interface Live2DBreathWaveSpec {
	readonly paramKey:
		| "idParamAngleX"
		| "idParamAngleY"
		| "idParamAngleZ"
		| "idParamBodyAngleX"
		| "idParamBreath";
	readonly offset: number;
	readonly peak: number;
	readonly cycle: number;
	readonly weight: number;
}

export const DEFAULT_LIVE2D_BREATH_SPEC: readonly Live2DBreathWaveSpec[] = [
	{ paramKey: "idParamAngleX", offset: 0, peak: 4.5, cycle: 6.5345, weight: 0.5 },
	{ paramKey: "idParamAngleY", offset: 0, peak: 2.5, cycle: 3.5345, weight: 0.5 },
	{ paramKey: "idParamAngleZ", offset: 0, peak: 3.5, cycle: 5.5345, weight: 0.5 },
	{ paramKey: "idParamBodyAngleX", offset: 0, peak: 2.5, cycle: 11.5345, weight: 0.5 },
	{ paramKey: "idParamBreath", offset: 0, peak: 0.35, cycle: 3.2345, weight: 0.5 },
];

export interface BreathParameterLike {
	parameterId?: string;
	offset: number;
	peak: number;
	cycle: number;
	weight: number;
}

export interface BreathConfigurableModel<T extends BreathParameterLike = BreathParameterLike> {
	breath?: {
		setParameters: (params: T[]) => void;
	} | null;
	idParamAngleX?: string;
	idParamAngleY?: string;
	idParamAngleZ?: string;
	idParamBodyAngleX?: string;
	idParamBreath?: string;
}

export type BreathParameterConstructor<T extends BreathParameterLike = BreathParameterLike> = new (
	parameterId: string,
	offset: number,
	peak: number,
	cycle: number,
	weight: number,
) => T;

function resolveValidBreathSpecs(
	internalModel: BreathConfigurableModel<BreathParameterLike>,
	specs: readonly Live2DBreathWaveSpec[],
	availableParamIds?: ReadonlySet<string> | readonly string[],
): Array<{ paramId: string; offset: number; peak: number; cycle: number; weight: number }> {
	const catalog =
		availableParamIds instanceof Set
			? availableParamIds
			: Array.isArray(availableParamIds)
				? new Set(availableParamIds)
				: null;
	const hasCatalog = catalog !== null && catalog.size > 0;
	const resolved: Array<{
		paramId: string;
		offset: number;
		peak: number;
		cycle: number;
		weight: number;
	}> = [];
	for (const spec of specs) {
		if (
			!Number.isFinite(spec.offset) ||
			!Number.isFinite(spec.peak) ||
			!Number.isFinite(spec.cycle) ||
			spec.cycle <= 0 ||
			!Number.isFinite(spec.weight)
		) {
			continue;
		}
		const rawId = internalModel[spec.paramKey];
		const paramId = typeof rawId === "string" ? rawId.trim() : "";
		if (!paramId) {
			continue;
		}
		if (hasCatalog && !catalog.has(paramId)) {
			continue;
		}
		resolved.push({
			paramId,
			offset: spec.offset,
			peak: spec.peak,
			cycle: spec.cycle,
			weight: spec.weight,
		});
	}
	return resolved;
}

export function applyCalibratedBreathParameters<T extends BreathParameterLike>(
	internalModel: BreathConfigurableModel<T> | null | undefined,
	BreathParamCtor: BreathParameterConstructor<T>,
	specs?: readonly Live2DBreathWaveSpec[],
	availableParamIds?: ReadonlySet<string> | readonly string[],
): boolean;
export function applyCalibratedBreathParameters(
	internalModel: BreathConfigurableModel<BreathParameterLike> | null | undefined,
	BreathParamCtor?: BreathParameterConstructor<BreathParameterLike>,
	specs?: readonly Live2DBreathWaveSpec[],
	availableParamIds?: ReadonlySet<string> | readonly string[],
): boolean;
export function applyCalibratedBreathParameters(
	internalModel: BreathConfigurableModel<BreathParameterLike> | null | undefined,
	BreathParamCtor?: BreathParameterConstructor<BreathParameterLike>,
	specs: readonly Live2DBreathWaveSpec[] = DEFAULT_LIVE2D_BREATH_SPEC,
	availableParamIds?: ReadonlySet<string> | readonly string[],
): boolean {
	if (!internalModel?.breath || typeof internalModel.breath.setParameters !== "function") {
		return false;
	}
	const valid = resolveValidBreathSpecs(internalModel, specs, availableParamIds);
	if (valid.length === 0) {
		return false;
	}
	if (typeof BreathParamCtor === "function") {
		internalModel.breath.setParameters(
			valid.map((v) => new BreathParamCtor(v.paramId, v.offset, v.peak, v.cycle, v.weight)),
		);
		return true;
	}
	internalModel.breath.setParameters(
		valid.map((v) => ({
			parameterId: v.paramId,
			offset: v.offset,
			peak: v.peak,
			cycle: v.cycle,
			weight: v.weight,
		})),
	);
	return true;
}

export function hasHeadTransformChanged(
	prev: Live2DHeadTransform | null,
	next: Live2DHeadTransform,
): boolean {
	if (!prev) {
		return true;
	}
	return (
		Math.abs(next.centerX - prev.centerX) >= 0.05 ||
		Math.abs(next.centerY - prev.centerY) >= 0.05 ||
		Math.abs(next.headWidth - prev.headWidth) >= 0.05 ||
		Math.abs(next.headHeight - prev.headHeight) >= 0.05 ||
		Math.abs(next.angleX - prev.angleX) >= 0.01 ||
		Math.abs(next.angleY - prev.angleY) >= 0.01 ||
		Math.abs(next.angleZ - prev.angleZ) >= 0.01 ||
		Math.abs(next.breath - prev.breath) >= 0.002 ||
		Math.abs((next.bodyAngleX ?? 0) - (prev.bodyAngleX ?? 0)) >= 0.01 ||
		Math.abs((next.bodyAngleY ?? 0) - (prev.bodyAngleY ?? 0)) >= 0.01 ||
		Math.abs(next.bodyAngleZ - prev.bodyAngleZ) >= 0.01 ||
		Math.abs((next.stand ?? 0) - (prev.stand ?? 0)) >= 0.005 ||
		Math.abs((next.armL ?? 0) - (prev.armL ?? 0)) >= 0.005 ||
		Math.abs((next.armR ?? 0) - (prev.armR ?? 0)) >= 0.005
	);
}
