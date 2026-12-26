import { PET_EQUIP_SLOTS } from "./petEquipSlots.ts";
import {
	DEFAULT_PET_LOCAL_STORAGE_KEY,
	type PersistedPetLocalState,
	type PetEffectContext,
	type PetEquippedSlotEntry,
	type PetEquippedSlotMap,
	type PetLocalStateSnapshot,
	type PetLocalStateStoreOptions,
	type PetLocalStorageLike,
	VALID_PET_EQUIP_SLOTS,
	applyPetRuleEffectsInPlace,
	clampSpecNumber,
	coerceValueForSpec,
	evaluateRuleConditions,
	formatLocalDateKey,
	parsePersistedPetLocalState,
} from "./petStateVarEvaluator.ts";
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

export {
	evaluateRuleConditions,
	type PetEffectContext,
	type PetEquippedSlotEntry,
	type PetEquippedSlotMap,
	type PetLocalStateSnapshot,
	type PetLocalStateStoreOptions,
	type PetLocalStorageLike,
};

/**
 * Pure local gameplay state & equipped-slot store for the desktop pet (zero local mood system).
 * Manages declared `PetStateVarSpec` counters/flags (with optional persistence and `decayAfterMs`
 * auto-reset) and persistent wearable slots (supporting both manual wear and holiday all-day wear).
 */
export class PetLocalStateStore {
	private readonly storage: PetLocalStorageLike | null;
	private readonly storageKey: string;
	private readonly clock: () => number;
	private readonly listeners = new Set<(snapshot: PetLocalStateSnapshot) => void>();

	private specs: PetStateVarSpec[] = [];
	private specMap = new Map<string, PetStateVarSpec>();
	private values: Record<string, PetStateVarValue> = {};
	private updatedAtMs: Record<string, number> = {};
	private persistedRawVars: Record<string, { value: PetStateVarValue; updatedAtMs: number }> = {};
	private equipped: PetEquippedSlotMap = {};
	private snapshot: PetLocalStateSnapshot;

	constructor(options?: PetLocalStateStoreOptions) {
		this.storage = options?.storage ?? null;
		this.storageKey = options?.storageKey?.trim() || DEFAULT_PET_LOCAL_STORAGE_KEY;
		this.clock = options?.clock ?? (() => Date.now());
		this.loadFromStorage();
		this.snapshot = this.buildSnapshot();
	}

	private buildSnapshot(): PetLocalStateSnapshot {
		return {
			specs: [...this.specs],
			values: { ...this.values },
			equipped: { ...this.equipped },
		};
	}

	private emit(): void {
		this.snapshot = this.buildSnapshot();
		for (const listener of this.listeners) {
			listener(this.snapshot);
		}
	}

	private loadFromStorage(): void {
		if (!this.storage) {
			return;
		}
		try {
			const raw = this.storage.getItem(this.storageKey);
			if (!raw) {
				return;
			}
			const parsed = parsePersistedPetLocalState(raw);
			this.persistedRawVars = parsed.vars;
			this.equipped = parsed.equipped;
		} catch {
			// Ignore malformed storage payloads and start cleanly.
		}
	}

	private saveToStorage(): void {
		if (!this.storage) {
			return;
		}
		const varsToPersist: Record<string, { value: PetStateVarValue; updatedAtMs: number }> = {};
		for (const spec of this.specs) {
			if (!spec.persist) {
				continue;
			}
			const val = this.values[spec.key];
			if (val !== undefined) {
				varsToPersist[spec.key] = {
					value: val,
					updatedAtMs: this.updatedAtMs[spec.key] ?? this.clock(),
				};
			}
		}
		const payload: PersistedPetLocalState = {
			version: 1,
			vars: varsToPersist,
			equipped: { ...this.equipped },
		};
		try {
			this.storage.setItem(this.storageKey, JSON.stringify(payload));
		} catch {
			// Ignore quota / private-mode storage write failures.
		}
	}

	subscribe(listener: (snapshot: PetLocalStateSnapshot) => void): () => void {
		this.listeners.add(listener);
		return () => {
			this.listeners.delete(listener);
		};
	}

	getSnapshot(): PetLocalStateSnapshot {
		return this.snapshot;
	}

	getValues(): Readonly<Record<string, PetStateVarValue>> {
		return this.snapshot.values;
	}

	getValue(key: string): PetStateVarValue | undefined {
		return this.values[key];
	}

	getEquipped(): Readonly<PetEquippedSlotMap> {
		return this.snapshot.equipped;
	}

	syncSpecs(specs: readonly PetStateVarSpec[], nowMs?: number): void {
		const t = nowMs ?? this.clock();
		const nextSpecs = specs.map((s) => ({ ...s, hud: s.hud ? { ...s.hud } : undefined }));
		const nextSpecMap = new Map<string, PetStateVarSpec>();
		const nextValues: Record<string, PetStateVarValue> = {};
		const nextUpdatedAt: Record<string, number> = {};

		for (const spec of nextSpecs) {
			nextSpecMap.set(spec.key, spec);
			if (Object.prototype.hasOwnProperty.call(this.values, spec.key)) {
				nextValues[spec.key] = coerceValueForSpec(this.values[spec.key], spec);
				nextUpdatedAt[spec.key] = this.updatedAtMs[spec.key] ?? t;
			} else if (
				spec.persist &&
				Object.prototype.hasOwnProperty.call(this.persistedRawVars, spec.key)
			) {
				const stored = this.persistedRawVars[spec.key];
				const expired =
					spec.decayAfterMs != null &&
					spec.decayAfterMs > 0 &&
					t - stored.updatedAtMs >= spec.decayAfterMs;
				nextValues[spec.key] = expired
					? coerceValueForSpec(spec.defaultValue, spec)
					: coerceValueForSpec(stored.value, spec);
				nextUpdatedAt[spec.key] = expired ? t : stored.updatedAtMs;
			} else {
				nextValues[spec.key] = coerceValueForSpec(spec.defaultValue, spec);
				nextUpdatedAt[spec.key] = t;
			}
		}

		this.specs = nextSpecs;
		this.specMap = nextSpecMap;
		this.values = nextValues;
		this.updatedAtMs = nextUpdatedAt;
		this.emit();
	}

	/**
	 * Decays any expired state variable back to its `defaultValue` and removes any
	 * `mode: "day"` equipped item whose `dateKey` is from a previous calendar day.
	 */
	pruneExpired(nowDate?: Date): boolean {
		const now = nowDate ?? new Date(this.clock());
		const nowMs = now.getTime();
		if (!Number.isFinite(nowMs)) {
			return false;
		}
		const todayKey = formatLocalDateKey(now);
		let changed = false;
		let persistNeeded = false;

		for (const spec of this.specs) {
			if (spec.decayAfterMs == null || spec.decayAfterMs <= 0) {
				continue;
			}
			const curVal = this.values[spec.key];
			const defVal = coerceValueForSpec(spec.defaultValue, spec);
			if (curVal === defVal) {
				continue;
			}
			const lastAt = this.updatedAtMs[spec.key] ?? nowMs;
			if (nowMs >= lastAt && nowMs - lastAt >= spec.decayAfterMs) {
				this.values[spec.key] = defVal;
				this.updatedAtMs[spec.key] = nowMs;
				changed = true;
				if (spec.persist) {
					persistNeeded = true;
				}
			}
		}

		for (const slot of Object.keys(this.equipped) as PetEquipSlot[]) {
			const entry = this.equipped[slot];
			if (entry && entry.mode === "day" && entry.dateKey && entry.dateKey !== todayKey) {
				delete this.equipped[slot];
				changed = true;
				persistNeeded = true;
			}
		}

		if (persistNeeded) {
			this.saveToStorage();
		}
		if (changed) {
			this.emit();
		}
		return changed;
	}

	evaluateConditions(
		conditions?: readonly PetRuleCondition[],
		mode: PetRuleConditionMode = "all",
	): boolean {
		return evaluateRuleConditions(conditions, this.values, mode);
	}

	setValue(key: string, value: PetStateVarValue, nowMs?: number): boolean {
		const cleanKey = key.trim();
		if (!cleanKey) {
			return false;
		}
		const t = nowMs ?? this.clock();
		const spec = this.specMap.get(cleanKey);
		const normalized = spec ? coerceValueForSpec(value, spec) : value;
		const changed = this.values[cleanKey] !== normalized;
		this.values[cleanKey] = normalized;
		this.updatedAtMs[cleanKey] = t;
		if (spec?.persist) {
			this.saveToStorage();
		}
		if (changed) {
			this.emit();
		}
		return changed;
	}

	incValue(key: string, delta: number, nowMs?: number): number {
		const cleanKey = key.trim();
		if (!cleanKey || !Number.isFinite(delta)) {
			return 0;
		}
		const t = nowMs ?? this.clock();
		const spec = this.specMap.get(cleanKey);
		const curRaw = this.values[cleanKey];
		const curNum =
			typeof curRaw === "number" && Number.isFinite(curRaw)
				? curRaw
				: typeof spec?.defaultValue === "number" && Number.isFinite(spec.defaultValue)
					? spec.defaultValue
					: 0;
		const nextNum = clampSpecNumber(curNum + delta, spec);
		this.values[cleanKey] = nextNum;
		this.updatedAtMs[cleanKey] = t;
		if (spec?.persist) {
			this.saveToStorage();
		}
		this.emit();
		return nextNum;
	}

	resetVar(key: string, nowMs?: number): boolean {
		const cleanKey = key.trim();
		const spec = this.specMap.get(cleanKey);
		if (!spec) {
			return false;
		}
		return this.setValue(cleanKey, spec.defaultValue, nowMs);
	}

	equipItem(
		slot: PetEquipSlot,
		itemId: string,
		mode: PetEquipMode = "manual",
		nowDate?: Date,
	): boolean {
		const cleanId = itemId.trim();
		if (!VALID_PET_EQUIP_SLOTS.has(slot) || cleanId.length === 0) {
			return false;
		}
		const dateKey =
			mode === "day" ? formatLocalDateKey(nowDate ?? new Date(this.clock())) : undefined;
		const prev = this.equipped[slot];
		if (prev && prev.itemId === cleanId && prev.mode === mode && prev.dateKey === dateKey) {
			return false;
		}
		this.equipped[slot] = { itemId: cleanId, mode, dateKey };
		this.saveToStorage();
		this.emit();
		return true;
	}

	unequipSlot(slot: PetEquipSlot): boolean {
		if (!this.equipped[slot]) {
			return false;
		}
		delete this.equipped[slot];
		this.saveToStorage();
		this.emit();
		return true;
	}

	toggleEquipItem(item: PetItemView, nowDate?: Date): boolean {
		const slot = item.equippable?.slot ?? (item.category === "headwear" ? "head" : null);
		if (!slot) {
			return false;
		}
		const current = this.equipped[slot];
		if (current && current.itemId === item.id) {
			this.unequipSlot(slot);
			return false;
		}
		this.equipItem(slot, item.id, "manual", nowDate);
		return true;
	}

	applyEffects(effects?: readonly PetRuleEffect[], ctx?: PetEffectContext): boolean {
		if (!effects || effects.length === 0) {
			return false;
		}
		const now = ctx?.now ?? new Date(this.clock());
		const { changed, persistNeeded } = applyPetRuleEffectsInPlace(
			{
				specMap: this.specMap,
				values: this.values,
				updatedAtMs: this.updatedAtMs,
				equipped: this.equipped,
			},
			effects,
			now,
			ctx,
		);
		if (persistNeeded) {
			this.saveToStorage();
		}
		if (changed) {
			this.emit();
		}
		return changed;
	}

	resolveEquippedItems(items: readonly PetItemView[], nowDate?: Date): PetItemView[] {
		const todayKey = formatLocalDateKey(nowDate ?? new Date(this.clock()));
		const out: PetItemView[] = [];
		for (const slot of PET_EQUIP_SLOTS) {
			const entry = this.equipped[slot];
			if (!entry) continue;
			if (entry.mode === "day" && entry.dateKey && entry.dateKey !== todayKey) {
				continue;
			}
			const found = items.find(
				(item) =>
					item.id === entry.itemId &&
					item.enabled &&
					Array.isArray(item.frames) &&
					item.frames.length > 0 &&
					item.frames[0].url.trim().length > 0,
			);
			if (found) {
				out.push(found);
			}
		}
		return out;
	}
}
