import type { DSHModelEntry } from "@muxiaokui/shared";

/** Mirrors @deepseek-ai/dsh-llm-pi-ai THINKING_LEVELS in escalation order. */
export const MODEL_THINKING_LEVELS = [
	"off",
	"minimal",
	"low",
	"medium",
	"high",
	"xhigh",
	"max",
] as const;

/** The levels the google-generative-ai protocol accepts; each must send its own name. */
export const GEMINI_THINKING_LEVELS = ["minimal", "low", "medium", "high", "xhigh"] as const;

export const GEMINI_PROTOCOL = "google-generative-ai";

/** Levels a fresh model declares when the editor switch turns on, mirroring the DSH model card. */
const INITIAL_REASONING_LEVELS = ["low", "medium", "high"] as const;

export interface ReasoningEffortRow {
	readonly id?: string;
	level: string;
	wire: string;
}

let reasoningEffortRowSeq = 0;

function createReasoningEffortRow(level: string, wire: string): ReasoningEffortRow {
	reasoningEffortRowSeq += 1;
	return { id: `effort-row-${reasoningEffortRowSeq}`, level, wire };
}

export interface ReasoningLevelConstraints {
	levels: readonly string[];
	levelsOnly: boolean;
}

export function reasoningLevelConstraints(protocol: string): ReasoningLevelConstraints {
	if (protocol === GEMINI_PROTOCOL) {
		return { levels: GEMINI_THINKING_LEVELS, levelsOnly: true };
	}
	return { levels: MODEL_THINKING_LEVELS, levelsOnly: false };
}

/** Converts the stored reasoningEfforts override into editable rows; undefined/false/null mean "not enabled". */
export function reasoningEffortsToRows(
	value: DSHModelEntry["reasoningEfforts"],
): ReasoningEffortRow[] | null {
	if (value === undefined || value === null || value === false || typeof value !== "object") {
		return null;
	}
	const rows: ReasoningEffortRow[] = [];
	for (const level of MODEL_THINKING_LEVELS) {
		if (Object.hasOwn(value, level)) {
			const wire = value[level];
			rows.push(createReasoningEffortRow(level, typeof wire === "string" ? wire : ""));
		}
	}
	return rows;
}

/** Serializes draft rows back into the DSH reasoningEfforts object; a blank off row sends null. */
export function rowsToReasoningEfforts(
	rows: readonly ReasoningEffortRow[],
): Record<string, string | null> {
	const out: Record<string, string | null> = {};
	for (const row of rows) {
		const level = row.level.trim();
		if (!level) {
			continue;
		}
		const wire = row.wire.trim();
		out[level] = level === "off" && wire === "" ? null : wire;
	}
	return out;
}

export function validateReasoningEffortRows(
	rows: readonly ReasoningEffortRow[],
	levelsOnly: boolean,
): string | null {
	if (rows.length === 0) {
		return "至少添加一个 Off 以外的档位";
	}
	const seen = new Set<string>();
	let hasThinkingLevel = false;
	for (const row of rows) {
		if (!row.level) {
			return "请为每一行选择档位";
		}
		if (seen.has(row.level)) {
			return `档位 ${row.level} 重复`;
		}
		seen.add(row.level);
		if (levelsOnly) {
			if (!(GEMINI_THINKING_LEVELS as readonly string[]).includes(row.level)) {
				return "此 API 协议仅接受 minimal、low、medium、high 和 xhigh 档位";
			}
			if (row.wire.trim() !== row.level) {
				return "此 API 协议的 API 参数值须与档位名称相同";
			}
			hasThinkingLevel = true;
			continue;
		}
		if (row.level === "off") {
			continue;
		}
		if (row.wire.trim() === "") {
			return `档位 ${row.level} 必须填写 API 参数值`;
		}
		hasThinkingLevel = true;
	}
	if (!hasThinkingLevel) {
		return "至少添加一个 Off 以外的档位";
	}
	return null;
}

/** Next row to add, mirroring the DSH editor: the first unused level above the highest used one. */
export function nextReasoningEffortRow(
	rows: readonly ReasoningEffortRow[],
	levels: readonly string[],
): ReasoningEffortRow | null {
	const used = rows.map((row) => row.level);
	const highest = used.reduce((max, level) => Math.max(max, levels.indexOf(level)), -1);
	const level =
		levels.find((candidate, index) => index > highest && !used.includes(candidate)) ??
		levels.find((candidate) => !used.includes(candidate));
	if (!level) {
		return null;
	}
	return createReasoningEffortRow(level, level === "off" ? "" : level);
}

/** Rows a model starts with when the editor switch turns on (low / medium / high when offered). */
export function initialReasoningEffortRows(levels: readonly string[]): ReasoningEffortRow[] {
	return INITIAL_REASONING_LEVELS.filter((level) => levels.includes(level)).map((level) =>
		createReasoningEffortRow(level, level),
	);
}

/** Levels usable for one row's dropdown: unused by other rows, plus the row's own current level. */
export function reasoningLevelOptionsForRow(
	rows: readonly ReasoningEffortRow[],
	rowIndex: number,
	levels: readonly string[],
): string[] {
	const usedByOthers = new Set(
		rows.filter((_, index) => index !== rowIndex).map((row) => row.level),
	);
	const options = levels.filter((level) => !usedByOthers.has(level));
	const current = rows[rowIndex]?.level;
	if (current && !options.includes(current)) {
		options.unshift(current);
	}
	return options;
}

/** Level shown when the thinking switch turns on: the catalog default when it thinks, else the first non-off level. */
export function defaultOnReasoningEffort(reasoning: DSHModelEntry["reasoning"]): string {
	const efforts = reasoning?.efforts ?? [];
	if (
		reasoning?.defaultEffort &&
		reasoning.defaultEffort !== "off" &&
		efforts.some((effort) => effort.id === reasoning.defaultEffort)
	) {
		return reasoning.defaultEffort;
	}
	return efforts.find((effort) => effort.id !== "off")?.id ?? "";
}

/**
 * Effective effort shown by the thinking switch and level picker: the user's draft choice
 * (null = untouched), then the stored default-model effort, then off when the catalog offers it
 * (thinking stays off by default), then the catalog default, then the first offered level.
 */
export function effectiveReasoningEffort(
	reasoning: DSHModelEntry["reasoning"],
	draft: string | null,
	selectedEffort: string | undefined,
): string {
	const efforts = reasoning?.efforts ?? [];
	if (efforts.length === 0) {
		return "";
	}
	if (draft !== null && efforts.some((effort) => effort.id === draft)) {
		return draft;
	}
	if (selectedEffort && efforts.some((effort) => effort.id === selectedEffort)) {
		return selectedEffort;
	}
	if (efforts.some((effort) => effort.id === "off")) {
		return "off";
	}
	if (reasoning?.defaultEffort && efforts.some((effort) => effort.id === reasoning.defaultEffort)) {
		return reasoning.defaultEffort;
	}
	return efforts[0]?.id ?? "";
}
