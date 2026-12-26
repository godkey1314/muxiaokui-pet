import {
	VOICE_PACK_FILTER_ALL,
	VOICE_PACK_FILTER_UNGROUPED,
	countVoicePackGroups,
	filterVoicePackSlotsByGroup,
	generateVoicePackGroupId,
	isValidVoicePackGroupId,
	isValidVoicePackGroupLabel,
	resolveVoicePackGroupsAndMembership,
} from "./voicePack.ts";

function assert(condition: unknown, message: string): asserts condition {
	if (!condition) {
		throw new Error(`Assertion failed: ${message}`);
	}
}

function assertEqual<T>(actual: T, expected: T, message: string): void {
	if (actual !== expected) {
		throw new Error(
			`${message}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`,
		);
	}
}

function testExplicitGroupsMultiMembershipAndEmptyGroup(): void {
	const resolved = resolveVoicePackGroupsAndMembership({
		groups: [
			{ id: "daily", label: "日常互动" },
			{ id: "minigame", label: "小游戏陪玩" },
			{ id: "empty_grp", label: "预留空组" },
		],
		slots: [
			{ slot: "happy", groupIds: ["daily", "minigame", "daily", "dangling"] },
			{ slot: "poke", groupIds: ["daily"] },
			{ slot: "unassigned", groupIds: [] },
		],
	});

	assertEqual(resolved.isVirtualFallback, false, "explicit groups should not be virtual fallback");
	assertEqual(resolved.groups.length, 3, "empty group must be preserved");
	assertEqual(
		JSON.stringify(resolved.slotGroupMap.get("happy")),
		JSON.stringify(["daily", "minigame"]),
		"happy should keep deduplicated valid multi-group ids",
	);
	assertEqual(
		JSON.stringify(resolved.slotGroupMap.get("unassigned")),
		JSON.stringify([]),
		"unassigned slot should map to empty list",
	);

	const counts = countVoicePackGroups(
		resolved.groups,
		[{ slot: "happy" }, { slot: "poke" }, { slot: "unassigned" }],
		resolved.slotGroupMap,
	);
	assertEqual(counts.total, 3, "total slot count");
	assertEqual(counts.ungrouped, 1, "ungrouped count");
	assertEqual(counts.byGroupId.daily, 2, "daily group count");
	assertEqual(counts.byGroupId.minigame, 1, "minigame group count");
	assertEqual(counts.byGroupId.empty_grp, 0, "empty group count");

	const slots = [{ slot: "happy" }, { slot: "poke" }, { slot: "unassigned" }];
	assertEqual(
		filterVoicePackSlotsByGroup(slots, resolved.slotGroupMap, VOICE_PACK_FILTER_ALL).length,
		3,
		"all filter returns all slots",
	);
	assertEqual(
		filterVoicePackSlotsByGroup(slots, resolved.slotGroupMap, VOICE_PACK_FILTER_UNGROUPED)
			.map((s) => s.slot)
			.join(","),
		"unassigned",
		"ungrouped filter returns only slots with no groups",
	);
	assertEqual(
		filterVoicePackSlotsByGroup(slots, resolved.slotGroupMap, "minigame")
			.map((s) => s.slot)
			.join(","),
		"happy",
		"group filter returns slots mounted to minigame",
	);
}

function testLegacyPackVirtualFallback(): void {
	const resolved = resolveVoicePackGroupsAndMembership({
		slots: [
			{ slot: "poke" },
			{ slot: "feed_eat" },
			{ slot: "holiday_xmas" },
			{ slot: "my_custom_line" },
		],
	});
	assertEqual(resolved.isVirtualFallback, true, "legacy pack should activate virtual fallback");
	assertEqual(
		resolved.groups.map((g) => g.id).join(","),
		"daily,feeding,leisure",
		"only non-empty inferred groups should be emitted",
	);
	assertEqual(
		JSON.stringify(resolved.slotGroupMap.get("poke")),
		JSON.stringify(["daily"]),
		"poke -> daily",
	);
	assertEqual(
		JSON.stringify(resolved.slotGroupMap.get("feed_eat")),
		JSON.stringify(["feeding"]),
		"feed_eat -> feeding",
	);
	assertEqual(
		JSON.stringify(resolved.slotGroupMap.get("my_custom_line")),
		JSON.stringify([]),
		"unknown slot falls back to ungrouped",
	);
}

function testExplicitEmptyGroupsNeverResurrect(): void {
	const resolved = resolveVoicePackGroupsAndMembership({
		groups: [],
		slots: [{ slot: "poke" }, { slot: "feed_eat" }, { slot: "holiday_xmas" }],
	});
	assertEqual(resolved.isVirtualFallback, false, "explicit empty groups must not fall back");
	assertEqual(resolved.groups.length, 0, "explicit empty groups must stay empty");
	assertEqual(
		JSON.stringify(resolved.slotGroupMap.get("poke")),
		JSON.stringify([]),
		"poke must stay ungrouped when groups are explicitly cleared",
	);

	const nullLegacy = resolveVoicePackGroupsAndMembership({
		groups: null,
		slots: [{ slot: "poke" }],
	});
	assertEqual(nullLegacy.isVirtualFallback, true, "null groups should trigger legacy fallback");
	assertEqual(nullLegacy.groups.length, 1, "legacy fallback should derive daily group");
}

function testGroupIdAndLabelValidation(): void {
	assert(!isValidVoicePackGroupId("all"), "'all' must be rejected");
	assert(!isValidVoicePackGroupId("ungrouped"), "'ungrouped' must be rejected");
	for (const dev of ["con", "prn", "aux", "nul", "com1", "com9", "lpt1", "lpt9"]) {
		assert(!isValidVoicePackGroupId(dev), `Windows reserved name '${dev}' must be rejected`);
		const generated = generateVoicePackGroupId(dev.toUpperCase(), new Set());
		assert(
			isValidVoicePackGroupId(generated),
			`generated id for '${dev}' must be valid, got '${generated}'`,
		);
	}
	assert(isValidVoicePackGroupId("mini_game-1"), "valid slug must pass");
	assert(!isValidVoicePackGroupLabel("   "), "blank label rejected");
	assert(isValidVoicePackGroupLabel("小游戏陪玩"), "valid chinese label passes");
	assert(!isValidVoicePackGroupLabel("字".repeat(33)), "overlong label rejected");

	const g1 = generateVoicePackGroupId("all", new Set());
	assert(isValidVoicePackGroupId(g1), "generated id from reserved word must be valid");
	const g2 = generateVoicePackGroupId("battle", new Set(["battle"]));
	assertEqual(g2, "battle_2", "duplicate ascii id should get numeric suffix");
	const g3 = generateVoicePackGroupId("🎮 小游戏陪玩", new Set());
	assert(isValidVoicePackGroupId(g3), "chinese/emoji label must generate valid id");

	// Case-insensitive slot groupId normalization
	const caseNorm = resolveVoicePackGroupsAndMembership({
		groups: [{ id: "daily", label: "日常" }],
		slots: [{ slot: "poke", groupIds: ["DAILY", "daily"] }],
	});
	assertEqual(
		JSON.stringify(caseNorm.slotGroupMap.get("poke")),
		JSON.stringify(["daily"]),
		"slot groupIds should normalize case and dedupe",
	);
}

testExplicitGroupsMultiMembershipAndEmptyGroup();
testLegacyPackVirtualFallback();
testExplicitEmptyGroupsNeverResurrect();
testGroupIdAndLabelValidation();
console.log("voicePack.test.ts passed");
