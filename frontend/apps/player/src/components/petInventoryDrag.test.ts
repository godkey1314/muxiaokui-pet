import {
	type PetConcreteDropZone,
	type PetItemView,
	type PetRuleListResponse,
	PetRuleRuntimeController,
} from "@muxiaokui/shared";
import sampleRulesJson from "../../../../packages/shared/src/testdata/sample-rules.json" with {
	type: "json",
};
import {
	advanceItemDragTeaseState,
	resolveItemDisplayHitZone,
	resolveItemReleaseAction,
	shouldAbortItemDragOnTease,
} from "./petInventoryDrag.ts";

function assert(condition: unknown, message: string): asserts condition {
	if (!condition) {
		throw new Error(`Assertion failed: ${message}`);
	}
}

function assertEqual<T>(actual: T, expected: T, message: string): void {
	if (!Object.is(actual, expected)) {
		throw new Error(
			`${message}\n  expected: ${JSON.stringify(expected)}\n  actual:   ${JSON.stringify(actual)}`,
		);
	}
}

function makeFoodItem(id = "snack_meat_bun"): PetItemView {
	return {
		id,
		name: "大肉包",
		description: "",
		builtin: true,
		category: "food",
		enabled: true,
		draggable: true,
		preferredZone: "mouth",
		inventoryOrder: 1,
		fps: 6,
		versionTag: "v1",
		frameCount: 1,
		frames: [],
	};
}

function makeToyItem(id = "toy_kite"): PetItemView {
	return {
		id,
		name: "燕子风筝",
		description: "",
		builtin: true,
		category: "toy",
		enabled: true,
		draggable: true,
		preferredZone: "body",
		inventoryOrder: 2,
		fps: 6,
		versionTag: "v1",
		frameCount: 1,
		frames: [],
	};
}

function testFoodReleaseTeaseVsDrop(): void {
	for (const releaseZone of ["head", "body", null] as const) {
		const action = resolveItemReleaseAction({
			itemCategory: "food",
			dropZone: releaseZone,
			nearMouth: false,
			approachedZone: "mouth",
			teasedAfterLastApproach: false,
		});
		assertEqual(
			action.kind,
			"tease",
			`food released on ${String(releaseZone)} (nearMouth=false) after mouth approach must emit item_tease`,
		);
		if (action.kind === "tease") {
			assertEqual(action.zone, "mouth", "food tease zone is mouth");
		}
	}

	const mouthDrop = resolveItemReleaseAction({
		itemCategory: "food",
		dropZone: "mouth",
		nearMouth: true,
		approachedZone: "mouth",
		teasedAfterLastApproach: false,
	});
	assertEqual(mouthDrop.kind, "drop", "food released directly on mouth feeds via item_drop");
	if (mouthDrop.kind === "drop") {
		assertEqual(mouthDrop.zone, "mouth", "food drop zone is mouth");
	}

	// Custom food whose preferredZone is not mouth may have matchedZone="head" while mouth.hit is still true.
	const nearMouthOverlapDrop = resolveItemReleaseAction({
		itemCategory: "food",
		dropZone: "head",
		nearMouth: true,
		approachedZone: "mouth",
		teasedAfterLastApproach: false,
	});
	assertEqual(
		nearMouthOverlapDrop.kind,
		"drop",
		"food released with nearMouth=true drops on mouth even if dropZone resolved to head",
	);
	if (nearMouthOverlapDrop.kind === "drop") {
		assertEqual(nearMouthOverlapDrop.zone, "mouth", "overlap drop normalizes zone to mouth");
	}

	const alreadyTeased = resolveItemReleaseAction({
		itemCategory: "food",
		dropZone: "head",
		nearMouth: false,
		approachedZone: "mouth",
		teasedAfterLastApproach: true,
	});
	assertEqual(
		alreadyTeased.kind,
		"none",
		"food already teased since last mouth approach does not double-fire on release",
	);

	const neverNearMouth = resolveItemReleaseAction({
		itemCategory: "food",
		dropZone: "head",
		nearMouth: false,
		approachedZone: null,
		teasedAfterLastApproach: false,
	});
	assertEqual(
		neverNearMouth.kind,
		"none",
		"food dropped on head without approaching mouth does not trigger false drop or tease",
	);
}

function testDisplayHitZoneAlignment(): void {
	assertEqual(
		resolveItemDisplayHitZone("food", false, "head"),
		null,
		"food hovering over head with nearMouth=false shows no drop highlight/tooltip",
	);
	assertEqual(
		resolveItemDisplayHitZone("food", false, "body"),
		null,
		"food hovering over body with nearMouth=false shows no drop highlight/tooltip",
	);
	assertEqual(
		resolveItemDisplayHitZone("food", true, "head"),
		"mouth",
		"food with nearMouth=true always highlights mouth even if matchedZone is head",
	);
	assertEqual(
		resolveItemDisplayHitZone("food", true, "mouth"),
		"mouth",
		"food over mouth with nearMouth=true highlights mouth",
	);
	assertEqual(
		resolveItemDisplayHitZone("toy", false, "body"),
		"body",
		"non-food toy keeps effectiveZone body",
	);
	assertEqual(
		resolveItemDisplayHitZone("headwear", false, "head"),
		"head",
		"non-food headwear keeps effectiveZone head",
	);
	assertEqual(resolveItemDisplayHitZone("toy", false, null), null, "non-food outside keeps null");
}

function testNonFoodReleaseBehavior(): void {
	const toyDrop = resolveItemReleaseAction({
		itemCategory: "toy",
		dropZone: "body",
		nearMouth: false,
		approachedZone: "body",
		teasedAfterLastApproach: false,
	});
	assertEqual(toyDrop.kind, "drop", "toy dropped on body dispatches item_drop");

	const toyTease = resolveItemReleaseAction({
		itemCategory: "toy",
		dropZone: null,
		nearMouth: false,
		approachedZone: "body",
		teasedAfterLastApproach: false,
	});
	assertEqual(toyTease.kind, "tease", "toy released outside after body approach dispatches tease");
	if (toyTease.kind === "tease") {
		assertEqual(toyTease.zone, "body", "toy tease preserves approachedZone");
	}

	const hatDrop = resolveItemReleaseAction({
		itemCategory: "headwear",
		dropZone: "head",
		nearMouth: false,
		approachedZone: "head",
		teasedAfterLastApproach: false,
	});
	assertEqual(hatDrop.kind, "drop", "headwear dropped on head dispatches item_drop");
}

function testContinuousFoodTeaseAndInteractiveAbortWithSampleBundle(): void {
	const rawBundle = sampleRulesJson as unknown as Pick<PetRuleListResponse, "stateVars" | "rules">;
	let nowMs = 10_000;
	const food = makeFoodItem();
	const kite = makeToyItem();

	const controller = new PetRuleRuntimeController({ clock: () => nowMs, rng: () => 0 });
	controller.setRuleBundle({
		stateVars: rawBundle.stateVars,
		rules: rawBundle.rules,
		versionTag: "sample-food-tease-drag-v1",
	});

	let inventoryOpen = true;
	const handleTease = (item: PetItemView, zone: PetConcreteDropZone): boolean => {
		const triggered = controller.dispatchItemTease(item, zone, nowMs);
		const shouldAbortDrag = shouldAbortItemDragOnTease(
			triggered,
			controller.getSnapshot().activeInteractive,
		);
		if (shouldAbortDrag) {
			inventoryOpen = false;
		}
		return shouldAbortDrag;
	};

	// 1. Approach mouth with food -> pull far away -> triggers sample rule_tease_snack_count WITHOUT aborting drag or closing tray.
	let state = advanceItemDragTeaseState({
		itemCategory: food.category,
		nearMouth: true,
		effectiveZone: "mouth",
		farFromPreferred: false,
		approachedZone: null,
		teasedAfterLastApproach: false,
	});
	assertEqual(state.approachedZone, "mouth", "approached mouth");
	assertEqual(state.teasedAfterLastApproach, false, "latch false on approach");
	assertEqual(state.teaseZoneToEmit, null, "no tease emitted on approach");

	nowMs += 300;
	state = advanceItemDragTeaseState({
		itemCategory: food.category,
		nearMouth: false,
		effectiveZone: null,
		farFromPreferred: true,
		approachedZone: state.approachedZone,
		teasedAfterLastApproach: state.teasedAfterLastApproach,
	});
	assert(state.teaseZoneToEmit !== null, "tease #1 emitted when pulled away");
	assertEqual(state.teaseZoneToEmit, "mouth", "tease #1 zone is mouth");
	assertEqual(state.teasedAfterLastApproach, true, "tease latch armed");
	const abort1 = handleTease(food, state.teaseZoneToEmit);
	assertEqual(abort1, false, "perform food tease must NOT abort drag");
	assertEqual(inventoryOpen, true, "perform food tease must NOT close inventory tray");
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_tease_snack_count",
		"tease #1 runs sample rule_tease_snack_count",
	);
	assertEqual(
		controller.getSnapshot().activeExecution?.phase,
		"after",
		"rule_tease_snack_count runs in afterSteps so continuous teasing and feeding stay responsive",
	);
	assertEqual(controller.getSnapshot().stateValues.tease_count, 1, "tease_count=1 immediately");

	// 2. While still dragging, re-approach mouth (resets tease latch) and pull away 400ms later -> triggers sample rule_tease_snack_angry!
	nowMs += 400;
	state = advanceItemDragTeaseState({
		itemCategory: food.category,
		nearMouth: true,
		effectiveZone: "mouth",
		farFromPreferred: false,
		approachedZone: state.approachedZone,
		teasedAfterLastApproach: state.teasedAfterLastApproach,
	});
	assertEqual(state.teasedAfterLastApproach, false, "re-approaching mouth resets tease latch");

	nowMs += 300;
	state = advanceItemDragTeaseState({
		itemCategory: food.category,
		nearMouth: false,
		effectiveZone: "head",
		farFromPreferred: true,
		approachedZone: state.approachedZone,
		teasedAfterLastApproach: state.teasedAfterLastApproach,
	});
	assert(state.teaseZoneToEmit !== null, "tease #2 emitted on second pull-away");
	const abort2 = handleTease(food, state.teaseZoneToEmit);
	assertEqual(abort2, false, "second perform food tease still keeps drag alive");
	assertEqual(inventoryOpen, true, "inventory tray remains open for continuous drag");
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_tease_snack_angry",
		"tease #2 escalates continuously to sample rule_tease_snack_angry",
	);
	assertEqual(controller.getSnapshot().stateValues.tease_count, 0, "tease_count reset");

	// 3. Immediately move back over mouth and release -> preempts angry afterSteps and feeds via rule_feed_snack_happy!
	nowMs += 300;
	const releaseOnMouth = resolveItemReleaseAction({
		itemCategory: food.category,
		dropZone: "mouth",
		nearMouth: true,
		approachedZone: state.approachedZone,
		teasedAfterLastApproach: state.teasedAfterLastApproach,
	});
	assertEqual(releaseOnMouth.kind, "drop", "release on mouth drops food");
	if (releaseOnMouth.kind === "drop") {
		assertEqual(controller.dispatchItemDrop(food, releaseOnMouth.zone, nowMs), true, "drop fires");
	}
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_feed_snack_happy",
		"food drop preempts tease afterSteps and runs sample rule_feed_snack_happy",
	);

	// Finish food drop (3200ms) before testing interactive kite tease.
	nowMs += 3300;
	controller.tick(nowMs);

	// 4. Interactive toy tease (sample rule_toy_kite_cursor_chase) MUST abort drag and close inventory tray to hand off cursor.
	let toyState = advanceItemDragTeaseState({
		itemCategory: kite.category,
		nearMouth: false,
		effectiveZone: "body",
		farFromPreferred: false,
		approachedZone: null,
		teasedAfterLastApproach: false,
	});
	nowMs += 200;
	toyState = advanceItemDragTeaseState({
		itemCategory: kite.category,
		nearMouth: false,
		effectiveZone: null,
		farFromPreferred: true,
		approachedZone: toyState.approachedZone,
		teasedAfterLastApproach: toyState.teasedAfterLastApproach,
	});
	assert(toyState.teaseZoneToEmit !== null, "kite tease emitted");
	const abortKite = handleTease(kite, toyState.teaseZoneToEmit);
	assertEqual(abortKite, true, "interactive cursor_chase tease MUST abort drag");
	assertEqual(inventoryOpen, false, "interactive cursor_chase tease closes inventory tray");
	assertEqual(
		controller.getSnapshot().activeExecution?.ruleId,
		"rule_toy_kite_cursor_chase",
		"sample kite cursor_chase rule active",
	);
	assertEqual(
		controller.getSnapshot().activeInteractive?.mode,
		"cursor_chase",
		"cursor_chase interactive mode active",
	);

	controller.dispose();
}

testFoodReleaseTeaseVsDrop();
testDisplayHitZoneAlignment();
testNonFoodReleaseBehavior();
testContinuousFoodTeaseAndInteractiveAbortWithSampleBundle();
console.log("PASS: player/src/components/petInventoryDrag.test.ts (4 test suites passed)");
