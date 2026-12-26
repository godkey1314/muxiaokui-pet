import {
	VOICE_PACK_FILTER_ALL,
	VOICE_PACK_FILTER_UNGROUPED,
	VOICE_PACK_GROUP_LABEL_MAX_RUNES,
	VOICE_PACK_MAX_GROUPS,
	VOICE_PACK_MAX_GROUPS_PER_SLOT,
	type VoicePackGroup,
	type VoicePackView,
	resolveVoicePackGroupsAndMembership,
} from "@muxiaokui/shared";
import {
	type VoiceDraftSlot,
	buildLineAudioMap,
	buildVoicePackUpdatePayload,
	collectAllVoiceLineIds,
	computeVoicePackStats,
	filterAndSearchVoiceSlots,
	generateVoiceLineId,
	generateVoiceSlotSlug,
	materializeVoiceGroupingState,
	serializeVoiceDraft,
	toDraftGroups,
	toDraftSlots,
	validateVoiceDraftBeforeSave,
} from "./voicePackDraftHelpers.ts";

let passed = 0;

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

function assertJsonEqual(actual: unknown, expected: unknown, message: string): void {
	const a = JSON.stringify(actual);
	const b = JSON.stringify(expected);
	if (a !== b) {
		throw new Error(`${message}\n  expected: ${b}\n  actual:   ${a}`);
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

function makeVoicePackView(overrides: Partial<VoicePackView> = {}): VoicePackView {
	return {
		packId: "local-demo",
		readonly: false,
		versionTag: "v1",
		slots: [
			{
				slot: "poke",
				label: "戳一戳",
				builtin: true,
				groupIds: ["grp_daily"],
				lines: [
					{
						id: "poke-01",
						text: "别戳啦",
						bubbleText: "哼~",
						speakerSlot: "sweet",
						audioReady: true,
						audioUrl: "/api/audio/poke-01.wav",
						durationSec: 1.4,
						sampleRate: 24000,
						sizeBytes: 64000,
					},
					{
						id: "poke-02",
						text: "我在呢",
						bubbleText: "",
						speakerSlot: "",
						audioReady: false,
					},
				],
			},
		],
		...overrides,
	};
}

runSuite("toDraftGroups and toDraftSlots deep-copy view and preserve null vs empty groups", () => {
	const withoutGroups = makeVoicePackView({ groups: undefined });
	assertEqual(toDraftGroups(withoutGroups), null, "undefined groups -> null");

	const emptyGroups = makeVoicePackView({ groups: [] });
	assertJsonEqual(toDraftGroups(emptyGroups), [], "empty groups -> []");

	const withGroups = makeVoicePackView({
		groups: [{ id: "grp_daily", label: "日常互动" }],
	});
	const groups = toDraftGroups(withGroups);
	const slots = toDraftSlots(withGroups);
	assert(groups !== null, "groups copied");
	groups[0].label = "已修改";
	slots[0].groupIds.push("grp_extra");
	slots[0].lines[0].text = "已修改台词";

	assertEqual(withGroups.groups?.[0]?.label, "日常互动", "source group not mutated");
	assertJsonEqual(withGroups.slots[0]?.groupIds, ["grp_daily"], "source slot groupIds not mutated");
	assertEqual(withGroups.slots[0]?.lines[0]?.text, "别戳啦", "source line text not mutated");
});

runSuite(
	"serializeVoiceDraft normalizes whitespace and distinguishes null from empty groups",
	() => {
		const slotsA: VoiceDraftSlot[] = [
			{
				slot: "poke",
				label: " 戳一戳 ",
				groupIds: [" grp_a ", "   "],
				lines: [{ id: "poke-01", text: " 你好 ", bubbleText: " 嗨 ", speakerSlot: " s1 " }],
			},
		];
		const slotsB: VoiceDraftSlot[] = [
			{
				slot: "poke",
				label: "戳一戳",
				groupIds: ["grp_a"],
				lines: [{ id: "poke-01", text: "你好", bubbleText: "嗨", speakerSlot: "s1" }],
			},
		];
		const groupsA: VoicePackGroup[] = [{ id: " grp_a ", label: " 日常 " }];
		const groupsB: VoicePackGroup[] = [{ id: "grp_a", label: "日常" }];

		assertEqual(
			serializeVoiceDraft(groupsA, slotsA),
			serializeVoiceDraft(groupsB, slotsB),
			"whitespace-only differences serialize identically",
		);
		assert(
			serializeVoiceDraft(null, slotsB) !== serializeVoiceDraft([], slotsB),
			"null groups and explicit empty groups serialize differently",
		);
		const mutated = [{ ...slotsB[0], lines: [{ ...slotsB[0].lines[0], text: "改过台词" }] }];
		assert(
			serializeVoiceDraft(groupsB, slotsB) !== serializeVoiceDraft(groupsB, mutated),
			"meaningful line edit triggers dirty difference",
		);
	},
);

runSuite("generateVoiceLineId and generateVoiceSlotSlug avoid case-insensitive collisions", () => {
	const existingLines = new Set(["poke-01", "poke-02"]);
	assertEqual(generateVoiceLineId("POKE", existingLines), "poke-03", "next available padded index");
	assertEqual(
		generateVoiceLineId("!!!中文!!!", new Set(["line-01"])),
		"line-02",
		"non-ascii prefix falls back to line",
	);

	const existingSlots = new Set(["greet_morning", "greet_morning_2"]);
	assertEqual(
		generateVoiceSlotSlug("Greet Morning!", existingSlots),
		"greet_morning_3",
		"ascii slug increments suffix on collision",
	);
	const zhSlug = generateVoiceSlotSlug("早安问候", new Set());
	assert(
		/^scene_[a-z0-9]+$/.test(zhSlug),
		`chinese label falls back to valid scene slug, got ${zhSlug}`,
	);
});

runSuite(
	"buildLineAudioMap, collectAllVoiceLineIds and computeVoicePackStats aggregate accurately",
	() => {
		const view = makeVoicePackView();
		const audioMap = buildLineAudioMap(view);
		assertEqual(audioMap.size, 2, "2 lines indexed");
		assertEqual(audioMap.get("poke-01")?.audioReady, true, "ready audio flag");
		assertEqual(audioMap.get("poke-01")?.durationSec, 1.4, "duration preserved");
		assertEqual(buildLineAudioMap(null).size, 0, "null pack produces empty map");

		const slots = toDraftSlots(view);
		slots[0].lines.push({ id: "POKE-03", text: "新加台词", bubbleText: "", speakerSlot: "" });
		const ids = collectAllVoiceLineIds(slots);
		assert(ids.has("poke-03"), "line IDs lowercased in set");

		assertJsonEqual(
			computeVoicePackStats(slots, audioMap),
			{ totalLines: 3, readyLines: 1, pendingLines: 2 },
			"ready and pending counts reflect draft edits",
		);
	},
);

runSuite(
	"validateVoiceDraftBeforeSave enforces group, slug, membership and non-empty line rules",
	() => {
		const validGroups: VoicePackGroup[] = [{ id: "grp_1", label: "日常" }];
		const validSlots: VoiceDraftSlot[] = [
			{
				slot: "poke",
				label: "戳一戳",
				groupIds: ["grp_1"],
				lines: [{ id: "poke-01", text: "你好", bubbleText: "", speakerSlot: "" }],
			},
		];
		assertEqual(validateVoiceDraftBeforeSave(validGroups, validSlots), null, "valid draft passes");
		assertEqual(validateVoiceDraftBeforeSave(null, validSlots), null, "null groups draft passes");

		const tooManyGroups: VoicePackGroup[] = Array.from(
			{ length: VOICE_PACK_MAX_GROUPS + 1 },
			(_, idx) => ({ id: `grp_${idx + 1}`, label: `组${idx + 1}` }),
		);
		assert(
			validateVoiceDraftBeforeSave(tooManyGroups, validSlots)?.includes(`${VOICE_PACK_MAX_GROUPS}`),
			"rejects excess groups",
		);

		assert(
			validateVoiceDraftBeforeSave([{ id: "INVALID ID!", label: "日常" }], validSlots) !== null,
			"rejects invalid group id",
		);
		assert(
			validateVoiceDraftBeforeSave(
				[{ id: "grp_1", label: "字".repeat(VOICE_PACK_GROUP_LABEL_MAX_RUNES + 1) }],
				validSlots,
			) !== null,
			"rejects overlong group label",
		);
		assert(
			validateVoiceDraftBeforeSave(validGroups, [{ ...validSlots[0], slot: "Bad_Slug" }]) !== null,
			"rejects invalid slot slug",
		);
		assert(
			validateVoiceDraftBeforeSave(validGroups, [
				{
					...validSlots[0],
					groupIds: Array.from({ length: VOICE_PACK_MAX_GROUPS_PER_SLOT + 1 }, (_, i) => `g_${i}`),
				},
			]) !== null,
			"rejects excess groups per slot",
		);
		const emptyLineErr = validateVoiceDraftBeforeSave(validGroups, [
			{
				...validSlots[0],
				lines: [
					{ id: "poke-01", text: "正常", bubbleText: "", speakerSlot: "" },
					{ id: "poke-02", text: "   ", bubbleText: "气泡", speakerSlot: "" },
				],
			},
		]);
		assert(
			emptyLineErr?.includes("戳一戳") && emptyLineErr.includes("第 2 条"),
			`empty line error identifies slot and index, got: ${emptyLineErr}`,
		);
	},
);

runSuite(
	"buildVoicePackUpdatePayload strips orphan groupIds and preserves null groups semantics",
	() => {
		const slots: VoiceDraftSlot[] = [
			{
				slot: " poke ",
				label: "   ",
				groupIds: [" grp_keep ", "grp_orphan", ""],
				lines: [{ id: " poke-01 ", text: " 哈喽 ", bubbleText: " 气泡 ", speakerSlot: " sp1 " }],
			},
		];

		const nullGroupPayload = buildVoicePackUpdatePayload(null, slots);
		assertEqual(nullGroupPayload.groups, undefined, "null groups -> undefined in payload");
		assertEqual(
			nullGroupPayload.slots[0]?.groupIds,
			undefined,
			"slot groupIds undefined when uninitialized",
		);
		assertEqual(nullGroupPayload.slots[0]?.label, "poke", "blank label falls back to trimmed slot");

		const explicitPayload = buildVoicePackUpdatePayload(
			[{ id: " grp_keep ", label: " 保留组 " }],
			slots,
		);
		assertJsonEqual(
			explicitPayload.groups,
			[{ id: "grp_keep", label: "保留组" }],
			"trimmed groups",
		);
		assertJsonEqual(explicitPayload.slots[0]?.groupIds, ["grp_keep"], "orphan groupId stripped");
		assertJsonEqual(
			explicitPayload.slots[0]?.lines[0],
			{
				id: "poke-01",
				text: "哈喽",
				bubbleText: "气泡",
				speakerSlot: "sp1",
			},
			"trimmed line fields",
		);
	},
);

runSuite(
	"materializeVoiceGroupingState and filterAndSearchVoiceSlots work with real shared grouping",
	() => {
		const slots: VoiceDraftSlot[] = [
			{
				slot: "poke",
				label: "戳一戳",
				groupIds: [],
				lines: [{ id: "poke-01", text: "别戳我啦", bubbleText: "哼哼", speakerSlot: "" }],
			},
			{
				slot: "minigame_win",
				label: "小游戏获胜",
				groupIds: [],
				lines: [{ id: "mg-01", text: "赢啦太棒了", bubbleText: "耶！", speakerSlot: "" }],
			},
		];

		const virtualResolved = resolveVoicePackGroupsAndMembership({ groups: null, slots });
		const materialized = materializeVoiceGroupingState(null, slots, virtualResolved);
		assertEqual(
			materialized.groups.length,
			virtualResolved.groups.length,
			"materialized groups match resolved virtual groups",
		);
		assert(
			materialized.slots[0] !== slots[0] || !virtualResolved.isVirtualFallback,
			"materialized slots cloned when virtual fallback is active",
		);

		const explicitGroups: VoicePackGroup[] = [{ id: "grp_play", label: "游戏" }];
		const groupedSlots: VoiceDraftSlot[] = [
			{ ...slots[0], groupIds: [] },
			{ ...slots[1], groupIds: ["grp_play"] },
		];
		const resolved = resolveVoicePackGroupsAndMembership({
			groups: explicitGroups,
			slots: groupedSlots,
		});
		assertEqual(
			filterAndSearchVoiceSlots(groupedSlots, resolved.slotGroupMap, VOICE_PACK_FILTER_ALL, "")
				.length,
			2,
			"all filter returns every slot",
		);
		assertJsonEqual(
			filterAndSearchVoiceSlots(groupedSlots, resolved.slotGroupMap, "grp_play", "").map(
				(s) => s.slot,
			),
			["minigame_win"],
			"group filter isolates matching slots",
		);
		assertJsonEqual(
			filterAndSearchVoiceSlots(
				groupedSlots,
				resolved.slotGroupMap,
				VOICE_PACK_FILTER_UNGROUPED,
				"",
			).map((s) => s.slot),
			["poke"],
			"ungrouped filter isolates ungrouped slots",
		);
		assertJsonEqual(
			filterAndSearchVoiceSlots(
				groupedSlots,
				resolved.slotGroupMap,
				VOICE_PACK_FILTER_ALL,
				"哼哼",
			).map((s) => s.slot),
			["poke"],
			"search matches bubble text",
		);
		assertJsonEqual(
			filterAndSearchVoiceSlots(
				groupedSlots,
				resolved.slotGroupMap,
				VOICE_PACK_FILTER_ALL,
				"MG-01",
			).map((s) => s.slot),
			["minigame_win"],
			"search matches line id case-insensitively",
		);
	},
);

console.log(
	`# PASS: studio/src/components/pet/voicePack/voicePackDraftHelpers.test.ts (${passed} test suites passed)`,
);
