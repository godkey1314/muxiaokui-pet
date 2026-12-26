import {
	PET_TRIGGER_DEFAULTS,
	PET_TRIGGER_LIMITS,
	PET_TRIGGER_SPECS,
	POST_PERFORMANCE_GUARD_MS,
	type PetInteractionRule,
	type PetPointerGestureHit,
	PetPointerGestureHub,
	type PetPointerGestureSensor,
	type PetPointerSample,
	PetRuleRuntimeController,
	type PetRuleTriggerType,
	createDefaultPetTrigger,
	getPetTriggerSpec,
	normalizePetTriggerForWire,
	validatePetRuleBundleForSave,
} from "./index.ts";

function assert(condition: unknown, message: string): asserts condition {
	if (!condition) {
		throw new Error(`Assertion failed: ${message}`);
	}
}

function assertEqual<T>(actual: T, expected: T, message: string): void {
	if (actual !== expected) {
		throw new Error(
			`Assertion failed (${message}): expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`,
		);
	}
}

const ALL_TRIGGER_TYPES: readonly PetRuleTriggerType[] = [
	"item_drop",
	"item_tease",
	"poke",
	"cursor_orbit",
	"hover_duration",
	"manual_play",
	"idle_interval",
	"schedule_time",
	"holiday_date",
	"ai_chat_state",
	"desktop_state",
];

function testTriggerRegistrySpecs(): void {
	for (const trigType of ALL_TRIGGER_TYPES) {
		const spec = getPetTriggerSpec(trigType);
		assert(spec !== null, `missing spec for ${trigType}`);
		assertEqual(spec.type, trigType, `${trigType} spec.type`);
		assertEqual(PET_TRIGGER_SPECS[trigType], spec, `${trigType} registry entry`);

		const def = createDefaultPetTrigger(trigType);
		assertEqual(def.type, trigType, `${trigType} default trigger type`);
		const normalized = normalizePetTriggerForWire(def);
		assertEqual(normalized.type, trigType, `${trigType} normalized trigger type`);

		const err = validatePetRuleBundleForSave({
			stateVars: [],
			rules: [
				{
					id: `rule-${trigType.replaceAll("_", "-")}`,
					name: `测试触发器 ${trigType}`,
					enabled: true,
					cooldownMs: 1000,
					weight: 50,
					triggers: [normalized],
					steps: [{ kind: "perform", durationMs: 1200, bubbleText: "ok" }],
				},
			],
		});
		assertEqual(err, null, `default trigger ${trigType} save validation`);
	}

	assert(
		PET_TRIGGER_LIMITS.orbitTurns.min < PET_TRIGGER_DEFAULTS.orbitMinTurns &&
			PET_TRIGGER_DEFAULTS.orbitMinTurns < PET_TRIGGER_LIMITS.orbitTurns.max,
		"orbit default turns within limits",
	);
}

/**
 * Example custom oscillating pointer-shake sensor ("鼠标左右晃一晃") demonstrating that
 * new pointer gestures plug into `PetPointerGestureHub` / `PetRuleRuntimeController`
 * without modifying runtime mutex internals or Player pointer hooks.
 */
class CustomMouseShakeSensor implements PetPointerGestureSensor {
	readonly id = "custom_mouse_shake";
	readonly triggerType = "poke" as const;

	private readonly minReversals: number;
	private readonly minSwingPx: number;
	private readonly windowMs: number;
	private targetRuleIds: string[] = [];
	private lastX: number | null = null;
	private lastDir: -1 | 0 | 1 = 0;
	private reversals = 0;
	private windowStartMs = 0;

	constructor(minReversals = 4, minSwingPx = 24, windowMs = 1200) {
		this.minReversals = minReversals;
		this.minSwingPx = minSwingPx;
		this.windowMs = windowMs;
	}

	syncRules(rules: readonly PetInteractionRule[]): void {
		this.targetRuleIds = rules
			.filter((r) => r.enabled && r.id.startsWith("shake-"))
			.map((r) => r.id);
	}

	recordSample(sample: PetPointerSample): readonly PetPointerGestureHit[] {
		if (this.targetRuleIds.length === 0) {
			return [];
		}
		if (this.lastX === null || sample.nowMs - this.windowStartMs > this.windowMs) {
			this.lastX = sample.x;
			this.lastDir = 0;
			this.reversals = 0;
			this.windowStartMs = sample.nowMs;
			return [];
		}
		const dx = sample.x - this.lastX;
		if (Math.abs(dx) < this.minSwingPx) {
			return [];
		}
		const dir: -1 | 1 = dx > 0 ? 1 : -1;
		this.lastX = sample.x;
		if (this.lastDir !== 0 && dir !== this.lastDir) {
			this.reversals += 1;
		}
		this.lastDir = dir;
		if (this.reversals >= this.minReversals) {
			this.reset();
			return this.targetRuleIds.map((ruleId) => ({
				sensorId: this.id,
				ruleId,
				event: { type: "poke" },
			}));
		}
		return [];
	}

	reset(): void {
		this.lastX = null;
		this.lastDir = 0;
		this.reversals = 0;
		this.windowStartMs = 0;
	}
}

function testPointerGestureHubAndFeedPointerSample(): void {
	let now = 10_000;
	const shakeSensor = new CustomMouseShakeSensor(3, 20, 1000);
	const runtime = new PetRuleRuntimeController({
		clock: () => now,
		rng: () => 0.1,
		pointerSensors: [shakeSensor],
	});

	const shakeRule: PetInteractionRule = {
		id: "shake-greeting",
		name: "鼠标晃一晃打招呼",
		enabled: true,
		cooldownMs: 2000,
		weight: 100,
		triggers: [{ type: "poke" }],
		steps: [{ kind: "perform", durationMs: 1000, bubbleText: "别晃啦，我看到你啦～" }],
	};
	const orbitRule: PetInteractionRule = {
		id: "orbit-dizzy",
		name: "绕头转晕",
		enabled: true,
		cooldownMs: 3000,
		weight: 100,
		triggers: [{ type: "cursor_orbit", minTurns: 1, windowMs: 4000 }],
		steps: [{ kind: "perform", durationMs: 1000, bubbleText: "晕乎乎…" }],
	};
	runtime.setRuleBundle({ versionTag: "v-gesture-1", rules: [shakeRule, orbitRule] });

	const xs = [100, 150, 90, 155, 85];
	let triggeredResult = false;
	for (const x of xs) {
		now += 80;
		const res = runtime.feedPointerSample({ x, y: 100, anchorX: 500, anchorY: 500, nowMs: now });
		if (res.ruleTriggered) {
			triggeredResult = true;
		}
	}
	assertEqual(triggeredResult, true, "custom shake sensor triggers shake-greeting");
	assertEqual(
		runtime.getSnapshot().activeExecution?.ruleId,
		"shake-greeting",
		"active rule is shake-greeting",
	);

	now += 1200;
	runtime.tick(now);
	assertEqual(runtime.getSnapshot().activeExecution, null, "execution finished");
	assertEqual(
		runtime.isPostPerformanceGuardActive(now + 500),
		true,
		"post-performance guard active",
	);
	now += 2000;
	assertEqual(runtime.isPostPerformanceGuardActive(now), false, "post-performance guard expired");

	let orbitTriggered = false;
	for (let i = 0; i <= 16; i++) {
		now += 40;
		const angle = (i / 12) * Math.PI * 2;
		const res = runtime.feedPointerSample({
			x: 200 + Math.cos(angle) * 80,
			y: 200 + Math.sin(angle) * 80,
			anchorX: 200,
			anchorY: 200,
			nowMs: now,
		});
		if (res.ruleTriggered) {
			orbitTriggered = true;
			break;
		}
	}
	assertEqual(orbitTriggered, true, "built-in orbit sensor fires via feedPointerSample");
	assertEqual(
		runtime.getSnapshot().activeExecution?.ruleId,
		"orbit-dizzy",
		"active rule is orbit-dizzy",
	);

	runtime.dispose();
}

function testDynamicSensorRegistration(): void {
	const hub = new PetPointerGestureHub();
	const sensor = new CustomMouseShakeSensor(2, 15, 1000);
	hub.syncRules([
		{
			id: "shake-wave",
			name: "晃动挥手",
			enabled: true,
			cooldownMs: 0,
			weight: 50,
			triggers: [{ type: "poke" }],
			steps: [{ kind: "perform", durationMs: 500, bubbleText: "hi" }],
		},
	]);
	hub.registerSensor(sensor);
	assertEqual(hub.listSensors().length, 1, "sensor registered");
	assertEqual(hub.getSensor("custom_mouse_shake"), sensor, "getSensor returns registered sensor");

	hub.recordSample({ x: 0, y: 0, anchorX: 0, anchorY: 0, nowMs: 100 });
	hub.recordSample({ x: 30, y: 0, anchorX: 0, anchorY: 0, nowMs: 150 });
	hub.recordSample({ x: 0, y: 0, anchorX: 0, anchorY: 0, nowMs: 200 });
	const hits = hub.recordSample({ x: 30, y: 0, anchorX: 0, anchorY: 0, nowMs: 250 });
	assertEqual(hits.length, 1, "shake hit emitted");
	assertEqual(hits[0].ruleId, "shake-wave", "hit targets shake-wave");

	assertEqual(hub.unregisterSensor("custom_mouse_shake"), true, "sensor unregistered");
	assertEqual(hub.listSensors().length, 0, "sensor list empty");
}

function feedOrbitArc(
	runtime: PetRuleRuntimeController,
	startNowMs: number,
	stepMs: number,
	startAngle: number,
	endAngle: number,
	segments: number,
): { nowMs: number; anyTriggered: boolean; anyRuleTriggered: boolean } {
	let nowMs = startNowMs;
	let anyTriggered = false;
	let anyRuleTriggered = false;
	for (let i = 0; i <= segments; i++) {
		nowMs += stepMs;
		const angle = startAngle + ((endAngle - startAngle) * i) / segments;
		const res = runtime.feedPointerSample({
			x: 200 + Math.cos(angle) * 80,
			y: 200 + Math.sin(angle) * 80,
			anchorX: 200,
			anchorY: 200,
			nowMs,
		});
		if (res.triggered) {
			anyTriggered = true;
		}
		if (res.ruleTriggered) {
			anyRuleTriggered = true;
			break;
		}
	}
	return { nowMs, anyTriggered, anyRuleTriggered };
}

function testActivePhaseOrbitDoesNotConsumeCooldownBeforeAfterPreempt(): void {
	let now = 10_000;
	const runtime = new PetRuleRuntimeController({
		clock: () => now,
		rng: () => 0.1,
	});
	const baseRule: PetInteractionRule = {
		id: "base-perform-with-after",
		name: "主演出带收尾",
		enabled: true,
		cooldownMs: 0,
		weight: 100,
		triggers: [{ type: "poke" }],
		steps: [{ kind: "perform", durationMs: 2000, bubbleText: "主演出中" }],
		afterSteps: [{ kind: "perform", durationMs: 3000, bubbleText: "收尾中" }],
	};
	const orbitRule: PetInteractionRule = {
		id: "orbit-dizzy-8s",
		name: "绕头转晕",
		enabled: true,
		cooldownMs: 8000,
		weight: 100,
		triggers: [{ type: "cursor_orbit", minTurns: 1, windowMs: 4000 }],
		steps: [{ kind: "perform", durationMs: 1200, bubbleText: "晕乎乎…" }],
	};
	runtime.setRuleBundle({ versionTag: "v-orbit-active-1", rules: [baseRule, orbitRule] });

	assertEqual(runtime.dispatchPoke(now), true, "base rule starts via poke");
	assertEqual(
		runtime.getSnapshot().activeExecution?.phase,
		"active",
		"base rule is in active phase",
	);

	// Full orbit during active phase must NOT trigger or consume the 8000ms tracker cooldown.
	const activeOrbit = feedOrbitArc(runtime, now + 100, 40, 0, Math.PI * 2 * 1.1, 18);
	now = activeOrbit.nowMs;
	assertEqual(activeOrbit.anyTriggered, false, "orbit sensor is not sampled during active phase");
	assertEqual(activeOrbit.anyRuleTriggered, false, "orbit rule does not preempt active phase");
	assertEqual(
		runtime.getSnapshot().activeExecution?.ruleId,
		"base-perform-with-after",
		"base rule stays active",
	);

	// Advance into after phase (well within the 8000ms cooldown window if it had been polluted).
	now = 12_050;
	runtime.tick(now);
	assertEqual(
		runtime.getSnapshot().activeExecution?.ruleId,
		"base-perform-with-after",
		"base rule still active in after phase",
	);
	assertEqual(runtime.getSnapshot().activeExecution?.phase, "after", "entered after phase");

	const afterOrbit = feedOrbitArc(runtime, now, 40, 0, Math.PI * 2 * 1.1, 18);
	now = afterOrbit.nowMs;
	assertEqual(
		afterOrbit.anyRuleTriggered,
		true,
		"orbit rule preempts after phase without cooldown pollution",
	);
	assertEqual(
		runtime.getSnapshot().activeExecution?.ruleId,
		"orbit-dizzy-8s",
		"switched cleanly into orbit-dizzy-8s",
	);
	runtime.dispose();
}

function testActivePhaseHalfOrbitDoesNotLeakArcIntoAfterPhase(): void {
	let now = 20_000;
	const runtime = new PetRuleRuntimeController({
		clock: () => now,
		rng: () => 0.1,
	});
	const baseRule: PetInteractionRule = {
		id: "base-half-orbit",
		name: "主演出带收尾",
		enabled: true,
		cooldownMs: 0,
		weight: 100,
		triggers: [{ type: "poke" }],
		steps: [{ kind: "perform", durationMs: 2000, bubbleText: "主演出中" }],
		afterSteps: [{ kind: "perform", durationMs: 4000, bubbleText: "收尾中" }],
	};
	const orbitRule: PetInteractionRule = {
		id: "orbit-dizzy-arc",
		name: "绕头转晕",
		enabled: true,
		cooldownMs: 8000,
		weight: 100,
		triggers: [{ type: "cursor_orbit", minTurns: 1, windowMs: 4000 }],
		steps: [{ kind: "perform", durationMs: 1200, bubbleText: "晕乎乎…" }],
	};
	runtime.setRuleBundle({ versionTag: "v-orbit-arc-1", rules: [baseRule, orbitRule] });

	assertEqual(runtime.dispatchPoke(now), true, "base rule starts");
	assertEqual(runtime.getSnapshot().activeExecution?.phase, "active", "in active phase");

	// Rotate ~0.55 turns near the end of active phase (well inside the 4000ms window).
	const firstHalf = feedOrbitArc(runtime, 21_200, 40, 0, Math.PI * 1.1, 10);
	now = firstHalf.nowMs;
	assertEqual(firstHalf.anyTriggered, false, "half orbit in active does not trigger");
	assertEqual(firstHalf.anyRuleTriggered, false, "half orbit in active does not preempt");

	// Transition to after phase and rotate only another ~0.55 turns (total would be 1.1 if leaked).
	now = 22_050;
	runtime.tick(now);
	assertEqual(runtime.getSnapshot().activeExecution?.phase, "after", "in after phase");

	const secondHalf = feedOrbitArc(runtime, now, 40, Math.PI * 1.1, Math.PI * 2.2, 10);
	now = secondHalf.nowMs;
	assertEqual(
		secondHalf.anyTriggered,
		false,
		"after-phase half orbit must not accumulate active-phase residual arc",
	);
	assertEqual(secondHalf.anyRuleTriggered, false, "must not false-trigger after half orbit");
	assertEqual(
		runtime.getSnapshot().activeExecution?.ruleId,
		"base-half-orbit",
		"base rule remains in after phase",
	);

	// Continuing another ~0.6 turns in after phase (total ~1.15 turns within after phase) triggers normally.
	const completeInAfter = feedOrbitArc(runtime, now, 40, Math.PI * 2.2, Math.PI * 3.4, 12);
	assertEqual(
		completeInAfter.anyRuleTriggered,
		true,
		"full orbit accumulated purely within after phase preempts normally",
	);
	assertEqual(
		runtime.getSnapshot().activeExecution?.ruleId,
		"orbit-dizzy-arc",
		"switched into orbit-dizzy-arc after genuine full turn",
	);
	runtime.dispose();
}

function testPostPerformanceGuardExemptsNonPassiveSensorButBlocksPassiveOrbit(): void {
	let now = 30_000;
	const shakeSensor = new CustomMouseShakeSensor(3, 20, 1000);
	const runtime = new PetRuleRuntimeController({
		clock: () => now,
		rng: () => 0.1,
		pointerSensors: [shakeSensor],
	});
	const introRule: PetInteractionRule = {
		id: "intro-rule",
		name: "开场演出",
		enabled: true,
		cooldownMs: 0,
		weight: 100,
		triggers: [{ type: "manual_play" }],
		steps: [{ kind: "perform", durationMs: 1000, bubbleText: "演出开始" }],
	};
	const shakeRule: PetInteractionRule = {
		id: "shake-greeting",
		name: "鼠标晃一晃",
		enabled: true,
		cooldownMs: 0,
		weight: 100,
		triggers: [{ type: "poke" }],
		steps: [{ kind: "perform", durationMs: 1000, bubbleText: "收到摇晃" }],
	};
	const orbitRule: PetInteractionRule = {
		id: "orbit-dizzy-guard",
		name: "绕头转晕",
		enabled: true,
		cooldownMs: 8000,
		weight: 100,
		triggers: [{ type: "cursor_orbit", minTurns: 1, windowMs: 4000 }],
		steps: [{ kind: "perform", durationMs: 1000, bubbleText: "晕乎乎…" }],
	};
	runtime.setRuleBundle({
		versionTag: "v-guard-exempt-1",
		rules: [introRule, shakeRule, orbitRule],
	});

	assertEqual(runtime.dispatchRuleById("intro-rule", { nowMs: now }), true, "intro rule starts");
	now += 1000;
	runtime.tick(now);
	assertEqual(runtime.getSnapshot().activeExecution, null, "intro rule finished");
	assertEqual(
		runtime.isPostPerformanceGuardActive(now + 100),
		true,
		"within 1500ms post-performance guard",
	);

	// 1. Passive cursor_orbit must remain blocked during the 1500ms guard without burning cooldown.
	const blockedOrbit = feedOrbitArc(runtime, now + 50, 30, 0, Math.PI * 2 * 1.1, 18);
	now = blockedOrbit.nowMs;
	assert(
		now < 31_000 + POST_PERFORMANCE_GUARD_MS,
		"orbit attempt finished inside post-performance guard window",
	);
	assertEqual(blockedOrbit.anyTriggered, false, "passive orbit blocked during guard");
	assertEqual(blockedOrbit.anyRuleTriggered, false, "passive orbit rule not started during guard");
	assertEqual(runtime.getSnapshot().activeExecution, null, "stage remains idle");

	// 2. Non-passive custom poke sensor MUST bypass the 1500ms post-performance guard.
	const xs = [100, 150, 90, 155, 85];
	let shakeRuleTriggered = false;
	for (const x of xs) {
		now += 60;
		assertEqual(
			runtime.isPostPerformanceGuardActive(now),
			true,
			"still within post-performance guard when feeding non-passive shake sample",
		);
		const res = runtime.feedPointerSample({ x, y: 100, anchorX: 500, anchorY: 500, nowMs: now });
		if (res.ruleTriggered) {
			shakeRuleTriggered = true;
			break;
		}
	}
	assertEqual(shakeRuleTriggered, true, "non-passive poke sensor bypasses post-performance guard");
	assertEqual(
		runtime.getSnapshot().activeExecution?.ruleId,
		"shake-greeting",
		"shake-greeting started during post-performance guard",
	);

	// 3. After shake-greeting finishes and its guard expires, orbit triggers cleanly (8s cooldown not burnt).
	now += 1000;
	runtime.tick(now);
	assertEqual(runtime.getSnapshot().activeExecution, null, "shake-greeting finished");
	now += POST_PERFORMANCE_GUARD_MS + 100;
	assertEqual(runtime.isPostPerformanceGuardActive(now), false, "guard expired");

	const orbitAfterGuard = feedOrbitArc(runtime, now, 40, 0, Math.PI * 2 * 1.1, 18);
	assertEqual(
		orbitAfterGuard.anyRuleTriggered,
		true,
		"orbit works after guard expires because guard did not consume tracker cooldown",
	);
	assertEqual(
		runtime.getSnapshot().activeExecution?.ruleId,
		"orbit-dizzy-guard",
		"orbit-dizzy-guard started",
	);
	runtime.dispose();
}

testTriggerRegistrySpecs();
testPointerGestureHubAndFeedPointerSample();
testDynamicSensorRegistration();
testActivePhaseOrbitDoesNotConsumeCooldownBeforeAfterPreempt();
testActivePhaseHalfOrbitDoesNotLeakArcIntoAfterPhase();
testPostPerformanceGuardExemptsNonPassiveSensorButBlocksPassiveOrbit();
console.log("PASS: shared/src/petPointerGestures.test.ts (6 test suites passed)");
