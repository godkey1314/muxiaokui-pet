import type { DSHModelEntry } from "@muxiaokui/shared";
import {
	type ReasoningEffortRow,
	rowsToReasoningEfforts,
	validateReasoningEffortRows,
} from "./modelReasoning.ts";

export const CLOUD_CTX_MIN = 2048;
export const CLOUD_CTX_MAX = 2097152;
export const CLOUD_MAX_TOKENS_MIN = 128;
export const CLOUD_MAX_TOKENS_MAX = 262144;

export interface CloudBrainDraftInput {
	isCustomTarget: boolean;
	chosenModel: string;
	manualModelId: string;
	trimmedBase: string;
	candidateModels: readonly DSHModelEntry[];
	activeCloudModelEntry: DSHModelEntry | null;
	cloudContextWindowInput: string;
	cloudMaxTokensInput: string;
	providerModelCount: number;
	reasoningEffortsDirty: boolean;
	reasoningEffortsDraft: ReasoningEffortRow[] | null;
	reasoningLevelsOnly: boolean;
}

/** Input text for a stored context/maxTokens override; absent or non-positive values show blank. */
export function cloudLimitInputText(value: number | undefined): string {
	return value !== undefined && value > 0 ? String(value) : "";
}

export type CloudBrainDraftResult =
	| { ok: false; error: string }
	| {
			ok: true;
			resetBuiltinLimitsToDefault: boolean;
			modelsPayload: DSHModelEntry[] | undefined;
	  };

/**
 * Validates the cloud brain form draft and assembles the provider `models` payload.
 * Characterization of the previous inline handler plus the three-state reasoningEfforts
 * contract: not dirty leaves the field out (stored override survives), enabling writes the
 * level map, disabling writes null so DSH removes the override and inherits the catalog.
 */
export function parseCloudBrainDraft(input: CloudBrainDraftInput): CloudBrainDraftResult {
	const {
		isCustomTarget,
		chosenModel,
		manualModelId,
		trimmedBase,
		candidateModels,
		activeCloudModelEntry,
		cloudContextWindowInput,
		cloudMaxTokensInput,
		providerModelCount,
		reasoningEffortsDirty,
		reasoningEffortsDraft,
		reasoningLevelsOnly,
	} = input;

	const savedCw =
		activeCloudModelEntry?.contextWindow && activeCloudModelEntry.contextWindow > 0
			? activeCloudModelEntry.contextWindow
			: undefined;
	const savedMt =
		activeCloudModelEntry?.maxTokens && activeCloudModelEntry.maxTokens > 0
			? activeCloudModelEntry.maxTokens
			: undefined;
	const rawCw = cloudContextWindowInput.trim();
	const rawMt = cloudMaxTokensInput.trim();
	let parsedCw: number | undefined;
	let parsedMt: number | undefined;
	if (rawCw !== "") {
		const n = Number(rawCw);
		const unchangedBuiltinCw = !isCustomTarget && savedCw !== undefined && n === savedCw;
		if (!unchangedBuiltinCw && (!Number.isInteger(n) || n < CLOUD_CTX_MIN || n > CLOUD_CTX_MAX)) {
			return {
				ok: false,
				error: `上下文窗口需为 ${CLOUD_CTX_MIN} ~ ${CLOUD_CTX_MAX} 之间的整数（如 65536 / 128000）`,
			};
		}
		parsedCw = n;
	}
	if (rawMt !== "") {
		const n = Number(rawMt);
		const unchangedBuiltinMt = !isCustomTarget && savedMt !== undefined && n === savedMt;
		if (
			!unchangedBuiltinMt &&
			(!Number.isInteger(n) || n < CLOUD_MAX_TOKENS_MIN || n > CLOUD_MAX_TOKENS_MAX)
		) {
			return {
				ok: false,
				error: `最大输出上限需为 ${CLOUD_MAX_TOKENS_MIN} ~ ${CLOUD_MAX_TOKENS_MAX} 之间的整数（如 4096 / 8192）`,
			};
		}
		parsedMt = n;
	}
	const limitsChanged = parsedCw !== savedCw || parsedMt !== savedMt;
	if (limitsChanged && parsedCw !== undefined && parsedMt !== undefined && parsedMt >= parsedCw) {
		return { ok: false, error: "最大输出上限必须小于上下文窗口" };
	}
	const resetBuiltinLimitsToDefault =
		!isCustomTarget &&
		!manualModelId.trim() &&
		!trimmedBase &&
		parsedCw === undefined &&
		parsedMt === undefined &&
		(savedCw !== undefined || savedMt !== undefined || providerModelCount > 0);
	const hasCustomLimits = limitsChanged && (parsedCw !== undefined || parsedMt !== undefined);

	let reasoningEffortsPayload: Record<string, string | null> | null | undefined;
	if (reasoningEffortsDirty) {
		if (!chosenModel) {
			return { ok: false, error: "请先选择或填写模型后再配置推理等级" };
		}
		if (reasoningEffortsDraft !== null) {
			const issue = validateReasoningEffortRows(reasoningEffortsDraft, reasoningLevelsOnly);
			if (issue) {
				return { ok: false, error: `推理等级配置无效：${issue}` };
			}
			reasoningEffortsPayload = rowsToReasoningEfforts(reasoningEffortsDraft);
		} else {
			reasoningEffortsPayload = null;
		}
	}

	// For built-in providers using their default catalog (no manual model/baseUrl/limit override), omit `models`
	// so DSH registers the full built-in catalog with native compat/reasoning metadata intact.
	let modelsPayload: DSHModelEntry[] | undefined;
	const manual = manualModelId.trim();
	if (
		isCustomTarget ||
		manual ||
		trimmedBase ||
		hasCustomLimits ||
		reasoningEffortsPayload !== undefined
	) {
		const merged: DSHModelEntry[] = candidateModels.map((m) => ({ ...m }));
		if (chosenModel && !merged.some((m) => m.id === chosenModel)) {
			merged.unshift({ id: chosenModel, name: chosenModel });
		}
		if (chosenModel && (hasCustomLimits || isCustomTarget)) {
			for (let i = 0; i < merged.length; i++) {
				if (merged[i].id === chosenModel) {
					merged[i] = {
						...merged[i],
						contextWindow: parsedCw,
						maxTokens: parsedMt,
					};
					break;
				}
			}
		}
		if (chosenModel && reasoningEffortsPayload !== undefined) {
			for (let i = 0; i < merged.length; i++) {
				if (merged[i].id === chosenModel) {
					merged[i] = { ...merged[i], reasoningEfforts: reasoningEffortsPayload };
					break;
				}
			}
		}
		if (merged.length > 0) {
			modelsPayload = merged;
		}
	}
	return { ok: true, resetBuiltinLimitsToDefault, modelsPayload };
}

/**
 * Picks the reasoningEffort sent with the default-model activation after a provider save. The
 * user's draft choice wins when the freshly saved model still offers it; an untouched form keeps
 * the effort DSH already stored on its default model; otherwise thinking turns off when the
 * catalog offers off, and a catalog without off gets no effort at all.
 */
export function resolveActivationEffort(
	updated: {
		providers?: readonly { id: string; models: DSHModelEntry[] }[];
		modelGroups?: readonly { id: string; models: DSHModelEntry[] }[];
	},
	targetId: string,
	activateId: string,
	chosenModel: string,
	draft: string | null,
	storedEffort: string | undefined,
): string | undefined {
	if (activateId !== chosenModel) {
		return undefined;
	}
	const entry = (updated.modelGroups ?? [])
		.find((g) => g.id === targetId)
		?.models.find((m) => m.id === activateId);
	const providerEntry = (updated.providers ?? [])
		.find((p) => p.id === targetId)
		?.models?.find((m) => m.id === activateId);
	const efforts = (entry ?? providerEntry)?.reasoning?.efforts ?? [];
	const offers = (id: string | undefined) => id !== undefined && efforts.some((e) => e.id === id);
	if (draft !== null) {
		return offers(draft) ? draft : undefined;
	}
	if (offers(storedEffort)) {
		return storedEffort;
	}
	return efforts.some((effort) => effort.id === "off") ? "off" : undefined;
}
