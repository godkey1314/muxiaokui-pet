import { type IdleIntervalGuardInput, shouldSuppressIdleInterval } from "./petIdleGuard.ts";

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

const BASE_IDLE_INPUT: IdleIntervalGuardInput = {
	hasActiveExecution: false,
	externalLocked: false,
	conversationBusy: false,
	inventoryOpen: false,
	minigameTrayOpen: false,
	itemDragging: false,
	minigameOpen: false,
	petEdgeState: "normal",
};

runSuite("allows idle dispatch in normal and snapped_bottom states", () => {
	assertEqual(
		shouldSuppressIdleInterval(BASE_IDLE_INPUT),
		false,
		"normal idle state should allow idle_interval",
	);
	assertEqual(
		shouldSuppressIdleInterval({
			...BASE_IDLE_INPUT,
			petEdgeState: "snapped_bottom",
		}),
		false,
		"snapped_bottom idle state should allow idle_interval",
	);
});

runSuite("suppresses idle dispatch while peeking from left or right edges", () => {
	assertEqual(
		shouldSuppressIdleInterval({
			...BASE_IDLE_INPUT,
			petEdgeState: "peek_left",
		}),
		true,
		"peek_left should suppress idle_interval",
	);
	assertEqual(
		shouldSuppressIdleInterval({
			...BASE_IDLE_INPUT,
			petEdgeState: "peek_right",
		}),
		true,
		"peek_right should suppress idle_interval",
	);
});

runSuite("suppresses idle dispatch when any busy, panel, or lock flag is true", () => {
	const flags = [
		"hasActiveExecution",
		"externalLocked",
		"conversationBusy",
		"inventoryOpen",
		"minigameTrayOpen",
		"itemDragging",
		"minigameOpen",
	] as const;

	for (const flag of flags) {
		assertEqual(
			shouldSuppressIdleInterval({
				...BASE_IDLE_INPUT,
				[flag]: true,
			}),
			true,
			`${flag}=true should suppress idle_interval`,
		);
	}
});

console.log(`PASS: player/src/hooks/petIdleGuard.test.ts (${passed} test suites passed)`);
