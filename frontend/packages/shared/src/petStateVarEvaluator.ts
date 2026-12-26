import { PET_EQUIP_SLOTS } from "./petEquipSlots.ts";
import type {
	PetEquipMode,
	PetEquipSlot,
	PetItemView,
	PetRuleCondition,
	PetRuleConditionMode,
	PetRuleEffect,
	PetStateVarSpec,
	PetStateVarValue,
} from "./protocol.ts";

export interface PetLocalStorageLike {
	getItem(key: string): string | null;
	setItem(key: string, value: string): void;
	removeItem?(key: string): void;
}

export interface PetEquippedSlotEntry {
	itemId: string;
	mode: PetEquipMode;
	dateKey?: string;
}

export type PetEquippedSlotMap = Partial<Record<PetEquipSlot, PetEquippedSlotEntry>>;

export interface PetLocalStateSnapshot {
	specs: readonly PetStateVarSpec[];
	values: Readonly<Record<string, PetStateVarValue>>;
	equipped: Readonly<PetEquippedSlotMap>;
}

export interface PetLocalStateStoreOptions {
	storage?: PetLocalStorageLike | null;
	storageKey?: string;
	clock?: () => number;
}

export interface PetEffectContext {
	droppedItem?: PetItemView | null;
	now?: Date;
}

export interface PersistedPetLocalState {
	version: 1;
	vars: Record<string, { value: PetStateVarValue; updatedAtMs: number }>;
	equipped: PetEquippedSlotMap;
}

export const DEFAULT_PET_LOCAL_STORAGE_KEY = "companion.petLocalState.v1";
export const VALID_PET_EQUIP_SLOTS = new Set<PetEquipSlot>(PET_EQUIP_SLOTS);

export function formatLocalDateKey(date: Date): string {
	const y = date.getFullYear();
	const m = String(date.getMonth() + 1).padStart(2, "0");
	const d = String(date.getDate()).padStart(2, "0");
	return `${y}-${m}-${d}`;
}

export function clampSpecNumber(value: number, spec?: PetStateVarSpec): number {
	if (!Number.isFinite(value)) {
		return typeof spec?.defaultValue === "number" && Number.isFinite(spec.defaultValue)
			? spec.defaultValue
			: 0;
	}
	let out = value;
	if (spec?.min != null && Number.isFinite(spec.min) && out < spec.min) {
		out = spec.min;
	}
	if (spec?.max != null && Number.isFinite(spec.max) && out > spec.max) {
		out = spec.max;
	}
	return out === 0 ? 0 : out;
}

export function coerceValueForSpec(
	raw: PetStateVarValue | undefined,
	spec: PetStateVarSpec,
): PetStateVarValue {
	switch (spec.type) {
		case "number": {
			const fallback =
				typeof spec.defaultValue === "number" && Number.isFinite(spec.defaultValue)
					? spec.defaultValue
					: 0;
			const num = typeof raw === "number" && Number.isFinite(raw) ? raw : fallback;
			return clampSpecNumber(num, spec);
		}
		case "boolean": {
			const fallback = typeof spec.defaultValue === "boolean" ? spec.defaultValue : false;
			return typeof raw === "boolean" ? raw : fallback;
		}
		case "string": {
			const fallback = typeof spec.defaultValue === "string" ? spec.defaultValue : "";
			return typeof raw === "string" ? raw : fallback;
		}
	}
}

function matchesCondition(actual: PetStateVarValue | undefined, cond: PetRuleCondition): boolean {
	if (actual === undefined) {
		return false;
	}
	switch (cond.op) {
		case "eq":
			return actual === cond.value;
		case "neq":
			return actual !== cond.value;
		case "gte":
			return typeof actual === "number" && typeof cond.value === "number" && actual >= cond.value;
		case "lte":
			return typeof actual === "number" && typeof cond.value === "number" && actual <= cond.value;
		case "gt":
			return typeof actual === "number" && typeof cond.value === "number" && actual > cond.value;
		case "lt":
			return typeof actual === "number" && typeof cond.value === "number" && actual < cond.value;
		default:
			return false;
	}
}

export function evaluateRuleConditions(
	conditions: readonly PetRuleCondition[] | undefined,
	values: Readonly<Record<string, PetStateVarValue>>,
	mode: PetRuleConditionMode = "all",
): boolean {
	if (!conditions || conditions.length === 0) {
		return true;
	}
	if (mode === "any") {
		for (const cond of conditions) {
			const key = cond.varKey.trim();
			if (!key) {
				continue;
			}
			if (matchesCondition(values[key], cond)) {
				return true;
			}
		}
		return false;
	}
	for (const cond of conditions) {
		const key = cond.varKey.trim();
		if (!key) {
			return false;
		}
		if (!matchesCondition(values[key], cond)) {
			return false;
		}
	}
	return true;
}

export function parsePersistedPetLocalState(raw: string): {
	vars: Record<string, { value: PetStateVarValue; updatedAtMs: number }>;
	equipped: PetEquippedSlotMap;
} {
	const vars: Record<string, { value: PetStateVarValue; updatedAtMs: number }> = {};
	const equipped: PetEquippedSlotMap = {};
	const parsed = JSON.parse(raw) as Partial<PersistedPetLocalState>;
	if (!parsed || typeof parsed !== "object") {
		return { vars, equipped };
	}
	if (parsed.vars && typeof parsed.vars === "object") {
		for (const [key, entry] of Object.entries(parsed.vars)) {
			if (
				entry &&
				typeof entry === "object" &&
				(typeof entry.value === "number" ||
					typeof entry.value === "boolean" ||
					typeof entry.value === "string") &&
				typeof entry.updatedAtMs === "number" &&
				Number.isFinite(entry.updatedAtMs)
			) {
				vars[key] = { value: entry.value, updatedAtMs: entry.updatedAtMs };
			}
		}
	}
	if (parsed.equipped && typeof parsed.equipped === "object") {
		for (const [rawSlot, entry] of Object.entries(parsed.equipped)) {
			if (!VALID_PET_EQUIP_SLOTS.has(rawSlot as PetEquipSlot)) {
				continue;
			}
			if (
				entry &&
				typeof entry === "object" &&
				typeof entry.itemId === "string" &&
				entry.itemId.trim().length > 0 &&
				(entry.mode === "manual" || entry.mode === "day")
			) {
				equipped[rawSlot as PetEquipSlot] = {
					itemId: entry.itemId.trim(),
					mode: entry.mode,
					dateKey: typeof entry.dateKey === "string" ? entry.dateKey : undefined,
				};
			}
		}
	}
	return { vars, equipped };
}

export interface PetRuleEffectsTarget {
	specMap: ReadonlyMap<string, PetStateVarSpec>;
	values: Record<string, PetStateVarValue>;
	updatedAtMs: Record<string, number>;
	equipped: PetEquippedSlotMap;
}

export function applyPetRuleEffectsInPlace(
	target: PetRuleEffectsTarget,
	effects: readonly PetRuleEffect[],
	now: Date,
	ctx?: PetEffectContext,
): { changed: boolean; persistNeeded: boolean } {
	const nowMs = now.getTime();
	const todayKey = formatLocalDateKey(now);
	let changed = false;
	let persistNeeded = false;

	for (const eff of effects) {
		switch (eff.type) {
			case "set_var": {
				const key = eff.varKey.trim();
				if (!key) break;
				const spec = target.specMap.get(key);
				const nextVal = spec ? coerceValueForSpec(eff.value, spec) : eff.value;
				if (target.values[key] !== nextVal) changed = true;
				target.values[key] = nextVal;
				target.updatedAtMs[key] = nowMs;
				if (spec?.persist) persistNeeded = true;
				break;
			}
			case "inc_var": {
				const key = eff.varKey.trim();
				if (!key || !Number.isFinite(eff.delta)) break;
				const spec = target.specMap.get(key);
				const curRaw = target.values[key];
				const curNum =
					typeof curRaw === "number" && Number.isFinite(curRaw)
						? curRaw
						: typeof spec?.defaultValue === "number" && Number.isFinite(spec.defaultValue)
							? spec.defaultValue
							: 0;
				const nextVal = clampSpecNumber(curNum + eff.delta, spec);
				if (target.values[key] !== nextVal) changed = true;
				target.values[key] = nextVal;
				target.updatedAtMs[key] = nowMs;
				if (spec?.persist) persistNeeded = true;
				break;
			}
			case "reset_var": {
				const key = eff.varKey.trim();
				const spec = target.specMap.get(key);
				if (!spec) break;
				const defVal = coerceValueForSpec(spec.defaultValue, spec);
				if (target.values[key] !== defVal) changed = true;
				target.values[key] = defVal;
				target.updatedAtMs[key] = nowMs;
				if (spec.persist) persistNeeded = true;
				break;
			}
			case "equip_dropped_item": {
				const dropped = ctx?.droppedItem;
				if (!dropped) break;
				const slot = eff.slot ?? dropped.equippable?.slot ?? "head";
				if (!VALID_PET_EQUIP_SLOTS.has(slot)) break;
				const mode: PetEquipMode = eff.mode === "day" ? "day" : "manual";
				const dateKey = mode === "day" ? todayKey : undefined;
				target.equipped[slot] = { itemId: dropped.id, mode, dateKey };
				changed = true;
				persistNeeded = true;
				break;
			}
			case "equip_item": {
				const cleanId = eff.itemId.trim();
				if (!VALID_PET_EQUIP_SLOTS.has(eff.slot) || cleanId.length === 0) break;
				const mode: PetEquipMode = eff.mode === "day" ? "day" : "manual";
				const dateKey = mode === "day" ? todayKey : undefined;
				target.equipped[eff.slot] = { itemId: cleanId, mode, dateKey };
				changed = true;
				persistNeeded = true;
				break;
			}
			case "unequip_slot": {
				if (target.equipped[eff.slot]) {
					delete target.equipped[eff.slot];
					changed = true;
					persistNeeded = true;
				}
				break;
			}
		}
	}

	return { changed, persistNeeded };
}
