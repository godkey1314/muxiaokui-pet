import type { ActiveStateBinding } from "./petDesktopState.ts";
import type { PetEffectContext, PetLocalStateStore } from "./petLocalState.ts";
import type {
	PetPointerGestureHit,
	PetPointerGestureHub,
	PetPointerSample,
} from "./petPointerGestures.ts";
import type { PetRuleExecutionSession } from "./petRuleExecutionSession.ts";
import { isRuleOnCooldown, matchPetRules, pickWeightedRule } from "./petRuleMatcher.ts";
import {
	isPassiveGestureTrigger,
	isPureSustainedTriggerTypeRule,
	resolveTriggerStateBinding,
} from "./petRulePreemption.ts";
import type { PetInteractionRule, PetRuleTriggerType } from "./petRuleProtocol.ts";
import type {
	DispatchRuleByIdOptions,
	DispatchTriggerOptions,
	PetPointerSampleDispatchResult,
} from "./petRuleRuntimeTypes.ts";
import { getRuleTotalSteps } from "./petRuleTimeline.ts";
import type { PetRuleTriggerEvent } from "./petTriggerRegistry.ts";

export interface RuleDispatchEnv {
	readonly rules: readonly PetInteractionRule[];
	readonly cooldownMap: Map<string, number>;
	readonly lastPickedRuleIdByTrigger: Map<PetRuleTriggerType, string>;
	readonly stateStore: PetLocalStateStore;
	readonly session: PetRuleExecutionSession;
	readonly rng: () => number;
	readonly externalLocked: boolean;
	readonly aiChatEnabled: boolean;
	startRule(
		rule: PetInteractionRule,
		nowMs: number,
		recordCooldown: boolean,
		forcePreempt: boolean,
		effectContext: PetEffectContext | undefined,
		applyEffects: boolean,
		triggerType: PetRuleTriggerType | null,
		stateBinding: ActiveStateBinding | null,
	): boolean;
}

export interface RuleDispatchEnvSource {
	readonly cooldownMap: Map<string, number>;
	readonly lastPickedRuleIdByTrigger: Map<PetRuleTriggerType, string>;
	readonly stateStore: PetLocalStateStore;
	readonly session: PetRuleExecutionSession;
	readonly rng: () => number;
	readonly startRule: RuleDispatchEnv["startRule"];
	readonly getRules: () => readonly PetInteractionRule[];
	readonly getExternalLocked: () => boolean;
	readonly getAiChatEnabled: () => boolean;
}

export function createRuleDispatchEnv(source: RuleDispatchEnvSource): RuleDispatchEnv {
	return {
		cooldownMap: source.cooldownMap,
		lastPickedRuleIdByTrigger: source.lastPickedRuleIdByTrigger,
		stateStore: source.stateStore,
		session: source.session,
		rng: source.rng,
		startRule: source.startRule,
		get rules() {
			return source.getRules();
		},
		get externalLocked() {
			return source.getExternalLocked();
		},
		get aiChatEnabled() {
			return source.getAiChatEnabled();
		},
	};
}

function buildRepresentativeGestureEvent(
	trigType: PetRuleTriggerType,
	typeHits: readonly PetPointerGestureHit[],
): PetRuleTriggerEvent {
	if (trigType === "cursor_orbit") {
		let maxTurns = 0;
		for (const h of typeHits) {
			if (h.event.type === "cursor_orbit" && h.event.turns > maxTurns) {
				maxTurns = h.event.turns;
			}
		}
		return { type: "cursor_orbit", turns: maxTurns };
	}
	return typeHits[0].event;
}

export function evaluateAndDispatchTrigger(
	env: RuleDispatchEnv,
	event: PetRuleTriggerEvent,
	nowMs: number,
	opts?: DispatchTriggerOptions,
): boolean {
	if (env.externalLocked || !env.session.canPreempt(event.type)) {
		return false;
	}
	if (event.type === "ai_chat_state" && !env.aiChatEnabled) {
		return false;
	}
	if (isPassiveGestureTrigger(event.type) && env.session.isInPostPerformanceGuard(nowMs)) {
		return false;
	}
	const nowDate = opts?.effectContext?.now ?? new Date(nowMs);
	env.stateStore.pruneExpired(nowDate);
	const pool =
		opts?.excludeRuleIds && opts.excludeRuleIds.size > 0
			? env.rules.filter((r) => !opts.excludeRuleIds?.has(r.id))
			: env.rules;
	const matched = matchPetRules(
		pool,
		event,
		opts?.ignoreCooldown ? null : env.cooldownMap,
		nowMs,
		env.stateStore.getValues(),
	);
	const chosen = pickWeightedRule(matched, env.rng, env.lastPickedRuleIdByTrigger.get(event.type));
	if (!chosen) {
		return false;
	}
	const started = env.startRule(
		chosen,
		nowMs,
		!opts?.ignoreCooldown,
		false,
		opts?.effectContext ?? { now: nowDate },
		true,
		event.type,
		resolveTriggerStateBinding(event),
	);
	if (started) {
		env.lastPickedRuleIdByTrigger.set(event.type, chosen.id);
	}
	return started;
}

export function evaluateAndDispatchRuleById(
	env: RuleDispatchEnv,
	ruleId: string,
	nowMs: number,
	opts?: DispatchRuleByIdOptions,
): boolean {
	const forcePreempt = opts?.forcePreempt ?? false;
	if (!forcePreempt && (env.externalLocked || !env.session.canPreempt("manual_play"))) {
		return false;
	}
	const cleanId = ruleId.trim();
	const rule = cleanId
		? env.rules.find((r) => r.id === cleanId && r.enabled && getRuleTotalSteps(r) > 0)
		: undefined;
	if (!rule || (isPureSustainedTriggerTypeRule(rule, "ai_chat_state") && !env.aiChatEnabled)) {
		return false;
	}
	const nowDate = opts?.effectContext?.now ?? new Date(nowMs);
	env.stateStore.pruneExpired(nowDate);
	if (
		(!opts?.ignoreConditions &&
			!env.stateStore.evaluateConditions(rule.conditions, rule.conditionMode ?? "all")) ||
		(!opts?.ignoreCooldown && isRuleOnCooldown(rule, env.cooldownMap, nowMs))
	) {
		return false;
	}
	const effectiveForce =
		forcePreempt || (env.session.getExecution() !== null && env.session.canPreempt("manual_play"));
	return env.startRule(
		rule,
		nowMs,
		!opts?.ignoreCooldown,
		effectiveForce,
		opts?.effectContext ?? { now: nowDate },
		true,
		null,
		null,
	);
}

export function dispatchPointerGestureHits(
	env: RuleDispatchEnv,
	hits: readonly PetPointerGestureHit[],
	nowMs: number,
): boolean {
	if (hits.length === 0) {
		return false;
	}
	const nowDate = new Date(nowMs);
	env.stateStore.pruneExpired(nowDate);
	const grouped = new Map<PetRuleTriggerType, PetPointerGestureHit[]>();
	for (const hit of hits) {
		const bucket = grouped.get(hit.event.type);
		if (bucket) {
			bucket.push(hit);
		} else {
			grouped.set(hit.event.type, [hit]);
		}
	}
	for (const [trigType, typeHits] of grouped) {
		if (
			!env.session.canPreempt(trigType) ||
			(isPassiveGestureTrigger(trigType) && env.session.isInPostPerformanceGuard(nowMs))
		) {
			continue;
		}
		const hitRuleIds = new Set(typeHits.map((h) => h.ruleId));
		const matched = matchPetRules(
			env.rules.filter((r) => hitRuleIds.has(r.id)),
			buildRepresentativeGestureEvent(trigType, typeHits),
			env.cooldownMap,
			nowMs,
			env.stateStore.getValues(),
		);
		const chosen = pickWeightedRule(matched, env.rng, env.lastPickedRuleIdByTrigger.get(trigType));
		if (
			chosen &&
			env.startRule(chosen, nowMs, true, false, { now: nowDate }, true, trigType, null)
		) {
			env.lastPickedRuleIdByTrigger.set(trigType, chosen.id);
			return true;
		}
	}
	return false;
}

export function evaluatePointerSample(
	env: RuleDispatchEnv,
	hub: PetPointerGestureHub,
	sample: PetPointerSample,
): PetPointerSampleDispatchResult {
	if (env.externalLocked) {
		return { triggered: false, hits: [], ruleTriggered: false };
	}
	const inPostGuard = env.session.isInPostPerformanceGuard(sample.nowMs);
	const hits = hub.recordSample(
		sample,
		(sensor) =>
			env.session.canPreempt(sensor.triggerType) &&
			!(inPostGuard && isPassiveGestureTrigger(sensor.triggerType)),
	);
	if (hits.length === 0) {
		return { triggered: false, hits: [], ruleTriggered: false };
	}
	return {
		triggered: true,
		hits,
		ruleTriggered: dispatchPointerGestureHits(env, hits, sample.nowMs),
	};
}
