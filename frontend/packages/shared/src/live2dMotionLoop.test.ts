import { Live2DMotionLoopController } from "./live2dMotionLoop.ts";

function assertEqual<T>(actual: T, expected: T, message: string): void {
	if (actual !== expected) {
		throw new Error(
			`${message}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`,
		);
	}
}

function testStartTrackSwitchAndStop(): void {
	const ctrl = new Live2DMotionLoopController();
	assertEqual(ctrl.isLooping(), false, "initially not looping");
	assertEqual(ctrl.getTarget(), null, "initial target is null");

	const gen1 = ctrl.start(" TapBody ", 2);
	assertEqual(ctrl.isLooping(), true, "looping after start");
	const t1 = ctrl.getTarget();
	assertEqual(t1?.group, "TapBody", "trimmed group stored");
	assertEqual(t1?.index, 2, "index stored");
	assertEqual(t1?.gen, gen1, "gen stored");
	assertEqual(ctrl.isCurrentGen(gen1), true, "gen1 is current");

	const r1 = ctrl.shouldReplayOnFinish("tapbody");
	assertEqual(r1?.group, "TapBody", "case-insensitive group replays");
	assertEqual(r1?.index, 2, "replay preserves index");
	assertEqual(r1?.gen, gen1, "replay preserves gen");

	const r2 = ctrl.shouldReplayOnFinish(null);
	assertEqual(r2?.group, "TapBody", "null finishedGroup replays active target");
	assertEqual(ctrl.shouldReplayOnFinish("Flick"), null, "mismatched group does not replay");

	const gen2 = ctrl.start("Flick");
	assertEqual(gen2 !== gen1, true, "new start increments gen");
	assertEqual(ctrl.isCurrentGen(gen1), false, "old gen invalidated on switch");
	assertEqual(ctrl.isCurrentGen(gen2), true, "new gen is current");
	assertEqual(ctrl.getTarget()?.group, "Flick", "switched group stored");
	assertEqual(ctrl.getTarget()?.index, undefined, "switched index undefined");

	const stopGen = ctrl.stop();
	assertEqual(stopGen !== gen2, true, "stop increments gen");
	assertEqual(ctrl.isLooping(), false, "not looping after stop");
	assertEqual(ctrl.isCurrentGen(gen2), false, "gen2 invalidated after stop");
	assertEqual(ctrl.getTarget(), null, "target cleared after stop");
	assertEqual(ctrl.shouldReplayOnFinish("Flick"), null, "no replay after stop");
}

function testIdleAndBlankRefuseLoop(): void {
	const ctrl = new Live2DMotionLoopController();
	const gen1 = ctrl.start("TapBody");
	assertEqual(ctrl.isLooping(), true, "TapBody loops");

	const idleGen = ctrl.start("Idle");
	assertEqual(idleGen !== gen1, true, "Idle start increments gen");
	assertEqual(ctrl.isLooping(), false, "Idle never loops");
	assertEqual(ctrl.isCurrentGen(gen1), false, "previous gen invalidated by Idle");

	ctrl.start("Standby", 0, "Standby");
	assertEqual(ctrl.isLooping(), false, "custom idleGroupName never loops");

	ctrl.start("   ");
	assertEqual(ctrl.isLooping(), false, "blank group never loops");
}

testStartTrackSwitchAndStop();
testIdleAndBlankRefuseLoop();
console.log("PASS: shared/src/live2dMotionLoop.test.ts (2 test suites passed)");
