import type { RuleDispatchEnv } from "./petRuleDispatcher.ts";
import {
	formatScheduleDateKey,
	formatScheduleTimeHHMM,
	matchPetRules,
	pickWeightedRule,
	shouldTriggerScheduleMinute,
} from "./petRuleMatcher.ts";
import type { PetInteractionRule } from "./petRuleProtocol.ts";
import { getRuleTotalSteps } from "./petRuleTimeline.ts";

function collectRuleScheduleTimes(rule: PetInteractionRule): string[] {
	if (!Array.isArray(rule.triggers)) {
		return [];
	}
	const out: string[] = [];
	for (const t of rule.triggers) {
		if (t.type === "schedule_time" && Array.isArray(t.times)) {
			for (const item of t.times) {
				out.push(item);
			}
		}
	}
	return out;
}

/**
 * Encapsulates daily `schedule_time` minute deduplication and once-per-day `holiday_date`
 * calendar tracking so autonomous time-based scheduling stays isolated from the core mutex runtime.
 */
export class PetRuleScheduleDriver {
	private readonly scheduleDedupSet = new Set<string>();
	private holidayDoneDateKey = "";

	runScheduleTick(env: RuleDispatchEnv, date: Date): boolean {
		if (
			env.externalLocked ||
			env.session.getExecution() !== null ||
			!(date instanceof Date) ||
			Number.isNaN(date.getTime())
		) {
			return false;
		}
		env.stateStore.pruneExpired(date);
		const todayKey = formatScheduleDateKey(date);
		const timeHHMM = formatScheduleTimeHHMM(date);
		const nowMs = date.getTime();

		const readyRules = env.rules.filter((r) => {
			if (!r.enabled || getRuleTotalSteps(r) === 0) {
				return false;
			}
			const times = collectRuleScheduleTimes(r);
			return (
				times.length > 0 &&
				shouldTriggerScheduleMinute(r.id, times, date, this.scheduleDedupSet, {
					markTriggered: false,
				})
			);
		});

		let triggered = false;
		if (readyRules.length > 0) {
			const matched = matchPetRules(
				readyRules,
				{ type: "schedule_time", timeHHMM },
				env.cooldownMap,
				nowMs,
				env.stateStore.getValues(),
			);
			const chosen = pickWeightedRule(
				matched,
				env.rng,
				env.lastPickedRuleIdByTrigger.get("schedule_time"),
			);
			if (
				chosen &&
				env.startRule(chosen, nowMs, true, false, { now: date }, true, "schedule_time", null)
			) {
				env.lastPickedRuleIdByTrigger.set("schedule_time", chosen.id);
				shouldTriggerScheduleMinute(
					chosen.id,
					collectRuleScheduleTimes(chosen),
					date,
					this.scheduleDedupSet,
					{ markTriggered: true },
				);
				triggered = true;
			}
		}

		if (this.scheduleDedupSet.size > 128) {
			for (const key of this.scheduleDedupSet) {
				if (!key.includes(`:${todayKey}:`)) {
					this.scheduleDedupSet.delete(key);
				}
			}
		}
		return triggered;
	}

	runHolidayCheck(
		env: RuleDispatchEnv,
		date: Date,
		stageReady: boolean,
		rulesSynced: boolean,
	): boolean {
		if (!stageReady || !rulesSynced || !(date instanceof Date) || Number.isNaN(date.getTime())) {
			return false;
		}
		env.stateStore.pruneExpired(date);
		if (env.externalLocked || env.session.getExecution() !== null) {
			return false;
		}
		const todayKey = formatScheduleDateKey(date);
		if (this.holidayDoneDateKey === todayKey) {
			return false;
		}

		const nowMs = date.getTime();
		const matched = matchPetRules(
			env.rules,
			{ type: "holiday_date", date },
			env.cooldownMap,
			nowMs,
			env.stateStore.getValues(),
		);
		if (matched.length === 0) {
			this.holidayDoneDateKey = todayKey;
			return false;
		}
		const chosen = pickWeightedRule(
			matched,
			env.rng,
			env.lastPickedRuleIdByTrigger.get("holiday_date"),
		);
		if (
			chosen &&
			env.startRule(chosen, nowMs, true, false, { now: date }, true, "holiday_date", null)
		) {
			env.lastPickedRuleIdByTrigger.set("holiday_date", chosen.id);
			this.holidayDoneDateKey = todayKey;
			return true;
		}
		return false;
	}
}
