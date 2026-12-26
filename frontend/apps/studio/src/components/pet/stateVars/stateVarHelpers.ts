import type {
	PetInteractionRule,
	PetStateVarSpec,
	PetStateVarType,
	PetStateVarValue,
} from "@muxiaokui/shared";
import {
	type EditorStateVar,
	formatDurationCompact,
	normalizeStateVarForWire,
} from "../ruleTemplates.ts";

export interface StateVarTypeMeta {
	label: string;
	short: string;
	icon: string;
	tone: "primary" | "warning" | "info";
}

export const STATE_VAR_TYPE_META: Record<PetStateVarType, StateVarTypeMeta> = {
	number: { label: "数字计数", short: "数字", icon: "🔢", tone: "primary" },
	boolean: { label: "是/否开关", short: "开关", icon: "🔀", tone: "warning" },
	string: { label: "文字标记", short: "文字", icon: "🏷️", tone: "info" },
};

export interface StateVarRuleUsageItem {
	id: string;
	name: string;
	enabled: boolean;
}

export function generateUniqueVarKey(existing: readonly PetStateVarSpec[]): string {
	const set = new Set(existing.map((sv) => sv.key.trim().toLowerCase()));
	for (let i = 1; i <= 99; i++) {
		const candidate = `var_${i}`;
		if (!set.has(candidate)) {
			return candidate;
		}
	}
	return `var_${Date.now().toString(36)}`;
}

export function defaultValueForType(type: PetStateVarType): PetStateVarValue {
	switch (type) {
		case "number":
			return 0;
		case "boolean":
			return false;
		case "string":
			return "";
	}
}

export function serializeStateVars(list: readonly PetStateVarSpec[]): string {
	return JSON.stringify(list.map(normalizeStateVarForWire));
}

export function formatOptionalNumericValue(value: number | undefined, decimals: number): string {
	if (value == null || !Number.isFinite(value)) {
		return "";
	}
	return String(Number(value.toFixed(decimals)));
}

export function formatStateVarSummary(
	sv: EditorStateVar,
	categoryMap: Readonly<Record<string, string>>,
): string {
	const parts: string[] = [];
	if (sv.type === "number") {
		const hasMin = sv.min != null && Number.isFinite(sv.min);
		const hasMax = sv.max != null && Number.isFinite(sv.max);
		if (hasMin && hasMax) {
			parts.push(`范围 ${sv.min}~${sv.max}`);
		} else if (hasMin) {
			parts.push(`范围 ${sv.min} ~ 不限`);
		} else if (hasMax) {
			parts.push(`范围 不限 ~ ${sv.max}`);
		} else {
			parts.push("范围 不限");
		}
	} else if (sv.type === "boolean") {
		parts.push(`默认：${sv.defaultValue ? "是" : "否"}`);
	} else {
		const text = String(sv.defaultValue ?? "").trim();
		parts.push(text ? `默认：${text}` : "默认留空");
	}
	if (sv.hud) {
		const catName = categoryMap[sv.hud.category] ?? "物品栏";
		parts.push(`${catName}显示进度`);
	} else if (sv.decayAfterMs && sv.decayAfterMs > 0) {
		parts.push(`${formatDurationCompact(sv.decayAfterMs)}后归零`);
	}
	return parts.join(" · ");
}

export function formatBoolVarOptionLabel(
	sv: EditorStateVar,
	allVars: readonly EditorStateVar[],
): string {
	const base = sv.label.trim() || "未命名状态";
	const same = allVars.filter((item) => (item.label.trim() || "未命名状态") === base);
	if (same.length <= 1) {
		return base;
	}
	const rank = same.findIndex((item) => item._uid === sv._uid) + 1;
	return `${base} #${rank}`;
}

export function buildStateVarUsageMap(
	rules: readonly PetInteractionRule[],
): Map<string, StateVarRuleUsageItem[]> {
	const map = new Map<string, StateVarRuleUsageItem[]>();
	const ensure = (key: string) => {
		const k = key.trim().toLowerCase();
		let entry = map.get(k);
		if (!entry) {
			entry = [];
			map.set(k, entry);
		}
		return entry;
	};
	for (const r of rules) {
		const seen = new Set<string>();
		for (const c of r.conditions ?? []) {
			if (c.varKey.trim()) {
				seen.add(c.varKey.trim().toLowerCase());
			}
		}
		for (const ef of r.afterEffects ?? []) {
			if ("varKey" in ef && ef.varKey.trim()) {
				seen.add(ef.varKey.trim().toLowerCase());
			}
		}
		for (const k of seen) {
			ensure(k).push({ id: r.id, name: r.name || "未命名规则", enabled: r.enabled });
		}
	}
	return map;
}

export function findDuplicateStateVarKeys(draftVars: readonly EditorStateVar[]): Set<string> {
	const counts = new Map<string, number>();
	for (const sv of draftVars) {
		const k = sv.key.trim().toLowerCase();
		if (k) {
			counts.set(k, (counts.get(k) ?? 0) + 1);
		}
	}
	const dups = new Set<string>();
	for (const [k, n] of counts) {
		if (n > 1) {
			dups.add(k);
		}
	}
	return dups;
}
