import { evaluateRuleConditions } from "./petLocalState.ts";
import {
	PET_RULE_WEIGHT_MAX,
	PET_RULE_WEIGHT_MIN,
	normalizeNonEmpty,
	normalizeScheduleHHMM,
	normalizeUnitRandom,
} from "./petRuleConstants.ts";
import type { PetInteractionRule, PetRuleTrigger, PetStateVarValue } from "./petRuleProtocol.ts";
import { getRuleTotalSteps } from "./petRuleTimeline.ts";
import {
	type PetRuleTriggerEvent,
	computeTriggerSpecificity,
	matchesRuleTrigger,
} from "./petTriggerRegistry.ts";

/**
 * Maps `rule.id -> lastTriggeredAtMs` (epoch milliseconds).
 */
export type PetRuleCooldownMap = ReadonlyMap<string, number> | Readonly<Record<string, number>>;

function lookupCooldownTimestamp(
	cooldownMap: PetRuleCooldownMap | null | undefined,
	ruleId: string,
): number | undefined {
	if (!cooldownMap) {
		return undefined;
	}
	if (cooldownMap instanceof Map) {
		return cooldownMap.get(ruleId);
	}
	const record = cooldownMap as Readonly<Record<string, number>>;
	return Object.hasOwn(record, ruleId) ? record[ruleId] : undefined;
}

export function selectQuickPanelRules(rules: readonly PetInteractionRule[]): PetInteractionRule[] {
	return rules.filter(
		(rule) =>
			rule.enabled &&
			getRuleTotalSteps(rule) > 0 &&
			Array.isArray(rule.triggers) &&
			rule.triggers.some((t) => t.type === "manual_play"),
	);
}

export function normalizeRuleWeight(weight: number): number {
	if (!Number.isFinite(weight)) {
		return PET_RULE_WEIGHT_MIN;
	}
	return Math.max(PET_RULE_WEIGHT_MIN, Math.min(PET_RULE_WEIGHT_MAX, weight));
}

export function isRuleOnCooldown(
	rule: Pick<PetInteractionRule, "id" | "cooldownMs">,
	cooldownMap: PetRuleCooldownMap | null | undefined,
	nowMs: number,
): boolean {
	if (!Number.isFinite(rule.cooldownMs) || rule.cooldownMs <= 0 || !Number.isFinite(nowMs)) {
		return false;
	}
	const lastTriggeredAt = lookupCooldownTimestamp(cooldownMap, rule.id);
	if (lastTriggeredAt == null || !Number.isFinite(lastTriggeredAt)) {
		return false;
	}
	const elapsed = nowMs - lastTriggeredAt;
	if (elapsed < 0) {
		return false;
	}
	return elapsed < rule.cooldownMs;
}

function computeConditionSpecificity(
	rule: Pick<PetInteractionRule, "conditions" | "conditionMode">,
): number {
	if (!Array.isArray(rule.conditions) || rule.conditions.length === 0) {
		return 0;
	}
	if (rule.conditionMode === "any") {
		return 2;
	}
	return rule.conditions.length * 2;
}

export function computeRuleSpecificity(
	rule: Pick<PetInteractionRule, "triggers" | "conditions" | "conditionMode">,
	matchedTrigger?: PetRuleTrigger,
): number {
	let triggerScore = 0;
	if (matchedTrigger) {
		triggerScore = computeTriggerSpecificity(matchedTrigger);
	} else if (Array.isArray(rule.triggers)) {
		for (const t of rule.triggers) {
			const s = computeTriggerSpecificity(t);
			if (s > triggerScore) {
				triggerScore = s;
			}
		}
	}
	return triggerScore + computeConditionSpecificity(rule);
}

export function matchPetRules(
	rules: readonly PetInteractionRule[],
	event: PetRuleTriggerEvent,
	cooldownMap: PetRuleCooldownMap | null | undefined,
	nowMs: number,
	stateValues?: Readonly<Record<string, PetStateVarValue>>,
): PetInteractionRule[] {
	const matched: PetInteractionRule[] = [];
	let bestSpecificity = -1;
	const values = stateValues ?? {};

	for (const rule of rules) {
		if (!rule.enabled || getRuleTotalSteps(rule) === 0) {
			continue;
		}
		if (!Array.isArray(rule.triggers) || rule.triggers.length === 0) {
			continue;
		}
		if (isRuleOnCooldown(rule, cooldownMap, nowMs)) {
			continue;
		}
		let bestMatchedTriggerScore = -1;
		for (const trigger of rule.triggers) {
			if (matchesRuleTrigger(trigger, event)) {
				const trigScore = computeTriggerSpecificity(trigger);
				if (trigScore > bestMatchedTriggerScore) {
					bestMatchedTriggerScore = trigScore;
				}
			}
		}
		if (bestMatchedTriggerScore < 0) {
			continue;
		}
		if (!evaluateRuleConditions(rule.conditions, values, rule.conditionMode ?? "all")) {
			continue;
		}
		const specificity = bestMatchedTriggerScore + computeConditionSpecificity(rule);
		if (specificity > bestSpecificity) {
			bestSpecificity = specificity;
			matched.length = 0;
			matched.push(rule);
		} else if (specificity === bestSpecificity) {
			matched.push(rule);
		}
	}

	return matched;
}

export function pickWeightedRule(
	candidates: readonly PetInteractionRule[],
	rng: () => number = Math.random,
	excludeRuleId?: string | null,
): PetInteractionRule | null {
	if (candidates.length === 0) {
		return null;
	}
	if (candidates.length === 1) {
		return candidates[0];
	}
	let pool: readonly PetInteractionRule[] = candidates;
	if (excludeRuleId) {
		const filtered = candidates.filter((rule) => rule.id !== excludeRuleId);
		if (filtered.length > 0) {
			pool = filtered;
		}
	}
	if (pool.length === 1) {
		return pool[0];
	}

	let totalWeight = 0;
	const weights: number[] = new Array(pool.length);
	for (let i = 0; i < pool.length; i++) {
		const w = normalizeRuleWeight(pool[i].weight);
		weights[i] = w;
		totalWeight += w;
	}

	const target = normalizeUnitRandom(rng) * totalWeight;
	let acc = 0;
	for (let i = 0; i < pool.length; i++) {
		acc += weights[i];
		if (target < acc) {
			return pool[i];
		}
	}
	return pool[pool.length - 1];
}

export interface RuleBundleDraftSyncInput {
	prevSavedStateVars: string;
	prevSavedRules: string;
	nextSavedStateVars: string;
	nextSavedRules: string;
	draftStateVars: string;
	draftRules: string;
}

export interface RuleBundleDraftSyncDecision {
	syncStateVars: boolean;
	syncRules: boolean;
}

export function reconcileRuleBundleDraftSync(
	input: RuleBundleDraftSyncInput,
): RuleBundleDraftSyncDecision {
	const rulesUnmodifiedLocally = input.draftRules === input.prevSavedRules;
	const varsUnmodifiedLocally = input.draftStateVars === input.prevSavedStateVars;
	return {
		syncRules: rulesUnmodifiedLocally && input.draftRules !== input.nextSavedRules,
		syncStateVars: varsUnmodifiedLocally && input.draftStateVars !== input.nextSavedStateVars,
	};
}

export function formatScheduleDateKey(date: Date): string {
	const y = date.getFullYear();
	const m = String(date.getMonth() + 1).padStart(2, "0");
	const d = String(date.getDate()).padStart(2, "0");
	return `${y}-${m}-${d}`;
}

export function formatScheduleTimeHHMM(date: Date): string {
	const h = String(date.getHours()).padStart(2, "0");
	const m = String(date.getMinutes()).padStart(2, "0");
	return `${h}:${m}`;
}

export function buildScheduleTriggerKey(ruleId: string, date: Date): string {
	return `${ruleId}:${formatScheduleDateKey(date)}:${formatScheduleTimeHHMM(date)}`;
}

export function shouldTriggerScheduleMinute(
	ruleId: string,
	times: readonly string[],
	now: Date,
	lastTriggeredMap: Map<string, number> | Set<string> | Record<string, number>,
	options?: { markTriggered?: boolean },
): boolean {
	const cleanRuleId = normalizeNonEmpty(ruleId);
	if (cleanRuleId === null || !(now instanceof Date) || Number.isNaN(now.getTime())) {
		return false;
	}
	if (!Array.isArray(times) || times.length === 0) {
		return false;
	}
	const currentHHMM = formatScheduleTimeHHMM(now);
	const matchesMinute = times.some((candidate) => normalizeScheduleHHMM(candidate) === currentHHMM);
	if (!matchesMinute) {
		return false;
	}

	const key = buildScheduleTriggerKey(cleanRuleId, now);
	const alreadyTriggered =
		lastTriggeredMap instanceof Map || lastTriggeredMap instanceof Set
			? lastTriggeredMap.has(key)
			: Object.hasOwn(lastTriggeredMap, key);
	if (alreadyTriggered) {
		return false;
	}

	if (options?.markTriggered !== false) {
		if (lastTriggeredMap instanceof Map) {
			lastTriggeredMap.set(key, now.getTime());
		} else if (lastTriggeredMap instanceof Set) {
			lastTriggeredMap.add(key);
		} else {
			lastTriggeredMap[key] = now.getTime();
		}
	}
	return true;
}
