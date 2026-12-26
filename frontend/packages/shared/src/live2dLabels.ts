import type { Live2DModelLabels } from "./protocol.ts";

export const LIVE2D_LABELS_MAX_PER_GROUP = 128;
export const LIVE2D_LABEL_KEY_MAX_RUNES = 128;
export const LIVE2D_LABEL_VALUE_MAX_RUNES = 64;

export const EMPTY_LIVE2D_MODEL_LABELS: Live2DModelLabels = {
	expressions: {},
	motionGroups: {},
};

function normalizeLabelRecord(
	raw?: Readonly<Record<string, string>> | null,
): Record<string, string> {
	const result: Record<string, string> = {};
	if (!raw || typeof raw !== "object") {
		return result;
	}
	for (const [key, value] of Object.entries(raw)) {
		const cleanKey = key.trim();
		const cleanValue = typeof value === "string" ? value.trim() : "";
		if (!cleanKey || !cleanValue) {
			continue;
		}
		result[cleanKey] = cleanValue;
	}
	return result;
}

export function normalizeLive2DModelLabels(
	raw?: Partial<Live2DModelLabels> | null,
): Live2DModelLabels {
	return {
		expressions: normalizeLabelRecord(raw?.expressions),
		motionGroups: normalizeLabelRecord(raw?.motionGroups),
	};
}

function isLive2DModelLabelsObject(value: unknown): value is Live2DModelLabels {
	if (typeof value !== "object" || value === null || Array.isArray(value)) {
		return false;
	}
	const candidate = value as Record<string, unknown>;
	return (
		typeof candidate.expressions === "object" &&
		candidate.expressions !== null &&
		!Array.isArray(candidate.expressions) &&
		typeof candidate.motionGroups === "object" &&
		candidate.motionGroups !== null &&
		!Array.isArray(candidate.motionGroups)
	);
}

/**
 * Resolves a raw Live2D expression or motion group key against a per-model label map:
 * exact trimmed key match -> case-insensitive trimmed key match -> trimmed raw key verbatim.
 */
export function resolveLive2DLabel(
	raw: string,
	map?: Readonly<Record<string, string>> | null,
): string {
	const clean = raw.trim();
	if (!clean) {
		return "";
	}
	if (!map) {
		return clean;
	}
	const exact = map[clean];
	if (typeof exact === "string" && exact.trim().length > 0) {
		return exact.trim();
	}
	const lower = clean.toLowerCase();
	for (const [key, value] of Object.entries(map)) {
		if (
			key.trim().toLowerCase() === lower &&
			typeof value === "string" &&
			value.trim().length > 0
		) {
			return value.trim();
		}
	}
	return clean;
}

export function formatExpressionLabel(
	raw: string,
	labels?: Readonly<Record<string, string>> | Live2DModelLabels | null,
): string {
	const map = isLive2DModelLabelsObject(labels) ? labels.expressions : labels;
	return resolveLive2DLabel(raw, map);
}

export function formatMotionGroupLabel(
	raw: string,
	labels?: Readonly<Record<string, string>> | Live2DModelLabels | null,
): string {
	const map = isLive2DModelLabelsObject(labels) ? labels.motionGroups : labels;
	return resolveLive2DLabel(raw, map);
}

export function countLive2DModelLabels(labels?: Partial<Live2DModelLabels> | null): number {
	const normalized = normalizeLive2DModelLabels(labels);
	return Object.keys(normalized.expressions).length + Object.keys(normalized.motionGroups).length;
}
