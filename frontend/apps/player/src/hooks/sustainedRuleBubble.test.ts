import {
	SUSTAINED_RULE_BUBBLE_FALLBACK_MS,
	SUSTAINED_RULE_BUBBLE_GRACE_MS,
	type SustainedRuleBubbleExecutionInput,
	type SustainedRuleBubbleResolutionInput,
	resolveSustainedRuleBubbleTimer,
} from "./sustainedRuleBubble.ts";

let passed = 0;

function assertEqual<T>(actual: T, expected: T, message: string): void {
	if (!Object.is(actual, expected)) {
		throw new Error(
			`${message}\n  expected: ${JSON.stringify(expected)}\n  actual:   ${JSON.stringify(actual)}`,
		);
	}
}

function runSuite(name: string, fn: () => void): void {
	try {
		fn();
		passed += 1;
	} catch (err) {
		console.error(`FAIL [${name}]:`, err);
		throw err;
	}
}

const SUSTAINED_EXEC: SustainedRuleBubbleExecutionInput = {
	ruleId: "rule_snapped_bottom_idle",
	phase: "active",
	startedAtMs: 1000,
	stepIndex: 0,
	stepStartedAtMs: 1000,
	currentStep: { kind: "perform", durationMode: "until_state_exit" },
};

const SNAPPED_RESOLUTION: SustainedRuleBubbleResolutionInput = {
	bubbleText: "贴着底边坐好啦～安安静静歇一会儿",
	voiceLine: { durationSec: 3.34 },
};

runSuite("sustained step hides bubble after voice duration plus grace", () => {
	const timer = resolveSustainedRuleBubbleTimer(SUSTAINED_EXEC, SNAPPED_RESOLUTION);
	assertEqual(
		timer !== null,
		true,
		"sustained step with bubble text and voice should schedule a timer",
	);
	assertEqual(
		timer?.hideMs,
		3340 + SUSTAINED_RULE_BUBBLE_GRACE_MS,
		"hide delay should be durationSec + grace",
	);
	assertEqual(
		timer?.key,
		"rule_snapped_bottom_idle:active:1000:0:1000",
		"key should identify the step instance",
	);
});

runSuite("falls back to default lifetime when voice duration is missing or invalid", () => {
	for (const voiceLine of [
		null,
		undefined,
		{},
		{ durationSec: 0 },
		{ durationSec: -1 },
		{ durationSec: Number.NaN },
		{ durationSec: Number.POSITIVE_INFINITY },
		{ durationSec: 1e9 },
	]) {
		const timer = resolveSustainedRuleBubbleTimer(SUSTAINED_EXEC, {
			bubbleText: "还在想…",
			voiceLine,
		});
		assertEqual(
			timer?.hideMs,
			SUSTAINED_RULE_BUBBLE_FALLBACK_MS,
			`invalid duration ${JSON.stringify(voiceLine)} should use fallback`,
		);
	}
});

runSuite("returns null when bubble text is empty or whitespace", () => {
	for (const bubbleText of [null, undefined, "", "   ", "\t\n"]) {
		assertEqual(
			resolveSustainedRuleBubbleTimer(SUSTAINED_EXEC, {
				bubbleText,
				voiceLine: { durationSec: 3 },
			}),
			null,
			`bubbleText=${JSON.stringify(bubbleText)} should not schedule a timer`,
		);
	}
});

runSuite("returns null for sustained step with pinned quickAction", () => {
	const withQuickAction: SustainedRuleBubbleResolutionInput = {
		...SNAPPED_RESOLUTION,
		quickAction: { type: "dismiss", label: "知道啦" },
	};
	assertEqual(
		resolveSustainedRuleBubbleTimer(SUSTAINED_EXEC, withQuickAction),
		null,
		"quickAction bubble stays pinned for the whole sustained state",
	);
	assertEqual(
		resolveSustainedRuleBubbleTimer(SUSTAINED_EXEC, {
			bubbleText: "",
			quickAction: { type: "dismiss", label: "知道啦" },
		}),
		null,
		"quickAction-only bubble is not scheduled either",
	);
});

runSuite("recognizes explicit until_state_exit even when kind is omitted", () => {
	const omittedKindExec: SustainedRuleBubbleExecutionInput = {
		...SUSTAINED_EXEC,
		currentStep: { durationMode: "until_state_exit" },
	};
	const timer = resolveSustainedRuleBubbleTimer(omittedKindExec, SNAPPED_RESOLUTION);
	assertEqual(
		timer?.hideMs,
		3340 + SUSTAINED_RULE_BUBBLE_GRACE_MS,
		"step without kind defaults to perform and schedules hide",
	);
});

runSuite("returns null for fixed-duration steps and missing inputs", () => {
	const fixedExec: SustainedRuleBubbleExecutionInput = {
		...SUSTAINED_EXEC,
		currentStep: { kind: "perform", durationMode: "fixed" },
	};
	assertEqual(
		resolveSustainedRuleBubbleTimer(fixedExec, SNAPPED_RESOLUTION),
		null,
		"fixed step bubble should not be hidden early",
	);
	const implicitFixedExec: SustainedRuleBubbleExecutionInput = {
		...SUSTAINED_EXEC,
		currentStep: { kind: "perform" },
	};
	assertEqual(
		resolveSustainedRuleBubbleTimer(implicitFixedExec, SNAPPED_RESOLUTION),
		null,
		"step without durationMode is fixed",
	);
	const nonPerformExec: SustainedRuleBubbleExecutionInput = {
		...SUSTAINED_EXEC,
		currentStep: { kind: "interactive", durationMode: "until_state_exit" },
	};
	assertEqual(
		resolveSustainedRuleBubbleTimer(nonPerformExec, SNAPPED_RESOLUTION),
		null,
		"only perform steps support until_state_exit",
	);
	assertEqual(
		resolveSustainedRuleBubbleTimer(null, SNAPPED_RESOLUTION),
		null,
		"null execution returns null",
	);
	assertEqual(
		resolveSustainedRuleBubbleTimer(SUSTAINED_EXEC, null),
		null,
		"null resolution returns null",
	);
});

runSuite(
	"key changes for a new execution or step instance, stays stable within one instance",
	() => {
		const first = resolveSustainedRuleBubbleTimer(SUSTAINED_EXEC, SNAPPED_RESOLUTION);
		const sameReResolve = resolveSustainedRuleBubbleTimer(SUSTAINED_EXEC, {
			bubbleText: "刷新后的同一行气泡",
			voiceLine: { durationSec: 5.82 },
		});
		assertEqual(
			sameReResolve?.key,
			first?.key,
			"same step instance should keep the same key after catalog refresh",
		);

		const patches: Partial<SustainedRuleBubbleExecutionInput>[] = [
			{ startedAtMs: 2000 },
			{ stepStartedAtMs: 1500 },
			{ stepIndex: 1 },
			{ phase: "after" },
		];
		for (const patch of patches) {
			const next = resolveSustainedRuleBubbleTimer(
				{ ...SUSTAINED_EXEC, ...patch },
				SNAPPED_RESOLUTION,
			);
			assertEqual(
				next?.key !== first?.key,
				true,
				`patch ${JSON.stringify(patch)} should produce a new timer key`,
			);
		}
	},
);

console.log(`PASS: player/src/hooks/sustainedRuleBubble.test.ts (${passed} test suites passed)`);
