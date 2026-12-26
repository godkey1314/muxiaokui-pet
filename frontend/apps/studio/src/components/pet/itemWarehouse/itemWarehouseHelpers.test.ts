import {
	DEFAULT_PET_ITEM_ANCHOR,
	PET_ANIMATION_FPS_MAX,
	PET_ANIMATION_FPS_MIN,
	type PetItemCategorySpec,
	type PetItemView,
} from "@muxiaokui/shared";
import {
	ITEM_MAX_FRAMES,
	anchorEquals,
	buildItemUpdatePayload,
	createItemEditDraft,
	defaultZoneForCategory,
	generateCategorySlug,
	isItemDraftDirty,
	isSupportedItemImageFile,
	sortItemFilesByName,
	totalItemBytes,
	validateItemImageFiles,
} from "./itemWarehouseHelpers.ts";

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

function makeFileList(files: readonly File[]): FileList {
	const indexed: Record<number, File> = {};
	for (let i = 0; i < files.length; i++) {
		indexed[i] = files[i];
	}
	return {
		...indexed,
		length: files.length,
		item: (idx: number) => files[idx] ?? null,
		[Symbol.iterator]: function* () {
			yield* files;
		},
	} as unknown as FileList;
}

function makeItem(overrides: Partial<PetItemView> = {}): PetItemView {
	return {
		id: "item-bow",
		name: "蝴蝶结",
		description: "粉色发饰",
		builtin: false,
		category: "headwear",
		enabled: true,
		draggable: true,
		preferredZone: "head",
		inventoryOrder: 0,
		fps: 8,
		equippable: {
			slot: "head",
			anchor: { offsetX: 0.05, offsetY: -0.2, scale: 1.1, rotation: 10 },
		},
		frameCount: 2,
		frames: [
			{
				filename: "1.png",
				url: "/1.png",
				mimeType: "image/png",
				width: 64,
				height: 64,
				sizeBytes: 1200,
			},
			{
				filename: "2.png",
				url: "/2.png",
				mimeType: "image/png",
				width: 64,
				height: 64,
				sizeBytes: 800,
			},
		],
		versionTag: "v1",
		...overrides,
	};
}

runSuite(
	"createItemEditDraft, isItemDraftDirty and buildItemUpdatePayload handle equippable toggling and zero order",
	() => {
		const equippableItem = makeItem();
		const draft = createItemEditDraft(equippableItem);

		assertEqual(draft.inventoryOrder, 0, "0 inventoryOrder preserved");
		assertEqual(draft.equippableEnabled, true, "equippableEnabled set from item.equippable");
		assertEqual(isItemDraftDirty(null, draft), false, "null selected is never dirty");
		assertEqual(isItemDraftDirty(equippableItem, draft), false, "initial draft is clean");

		assertEqual(
			isItemDraftDirty(equippableItem, {
				...draft,
				anchor: { ...draft.anchor, offsetX: draft.anchor.offsetX + 0.0004 },
			}),
			false,
			"sub-tolerance anchor jitter stays clean",
		);
		assertEqual(
			isItemDraftDirty(equippableItem, {
				...draft,
				anchor: { ...draft.anchor, rotation: draft.anchor.rotation + 0.5 },
			}),
			true,
			"anchor rotation change marks dirty",
		);

		const clearedDraft = { ...draft, equippableEnabled: false, fps: 999, inventoryOrder: 12.6 };
		assertEqual(
			isItemDraftDirty(equippableItem, clearedDraft),
			true,
			"disabling equippable marks dirty",
		);
		const clearedPayload = buildItemUpdatePayload(clearedDraft, "蝴蝶结");
		assertEqual(clearedPayload.clearEquippable, true, "emits clearEquippable when disabled");
		assertEqual("equippable" in clearedPayload, false, "omits equippable when cleared");
		assertEqual(clearedPayload.fps, PET_ANIMATION_FPS_MAX, "fps clamped to max");
		assertEqual(clearedPayload.inventoryOrder, 13, "inventoryOrder rounded");

		const nonEquippable = makeItem({ equippable: undefined, fps: 0 });
		const nonEquipDraft = createItemEditDraft(nonEquippable);
		assertEqual(nonEquipDraft.equippableEnabled, false, "no equippable -> false");
		assertEqual(nonEquipDraft.fps, 8, "0 fps falls back to 8");
		assertEqual(
			isItemDraftDirty(nonEquippable, { ...nonEquipDraft, equipSlot: "back" }),
			false,
			"changing hidden equipSlot while equippableEnabled=false stays clean",
		);

		const enabledPayload = buildItemUpdatePayload(
			{ ...nonEquipDraft, equippableEnabled: true, equipSlot: "back", fps: 0.1 },
			"披风",
		);
		assertEqual(enabledPayload.equippable?.slot, "back", "emits equippable slot when enabled");
		assertEqual(enabledPayload.fps, PET_ANIMATION_FPS_MIN, "fps clamped to min");
		assertEqual("clearEquippable" in enabledPayload, false, "does not emit clearEquippable");
	},
);

runSuite(
	"generateCategorySlug and defaultZoneForCategory normalize slugs and map default zones",
	() => {
		const existing: PetItemCategorySpec[] = [
			{ id: "headwear", label: "头饰", icon: "🎀" },
			{ id: "snack", label: "零食", icon: "🍪" },
			{ id: "CAT_1", label: "自定义1", icon: "✨" },
		];

		assertEqual(
			generateCategorySlug("Magic Wand!", existing),
			"magic_wand_",
			"valid ascii slug kept",
		);
		assertEqual(
			generateCategorySlug("Snack", existing),
			"cat_2",
			"colliding ascii slug skips existing CAT_1 case-insensitively",
		);
		assertEqual(
			generateCategorySlug("限定周边", existing),
			"cat_2",
			"non-ascii label falls back to next free cat_N",
		);

		assertEqual(defaultZoneForCategory("headwear"), "head", "headwear -> head");
		assertEqual(defaultZoneForCategory("food"), "mouth", "food -> mouth");
		assertEqual(defaultZoneForCategory("toy"), "body", "toy -> body");
		assertEqual(defaultZoneForCategory("custom"), "any", "custom -> any");
	},
);

runSuite(
	"sortItemFilesByName, isSupportedItemImageFile and validateItemImageFiles validate image batches",
	() => {
		assertEqual(isSupportedItemImageFile(new File(["x"], "a.PNG")), true, "accepts uppercase PNG");
		assertEqual(isSupportedItemImageFile(new File(["x"], "a.webp")), true, "accepts webp");
		assertEqual(isSupportedItemImageFile(new File(["x"], "a.gif")), true, "accepts gif");
		assertEqual(
			isSupportedItemImageFile(new File(["x"], "a.webm")),
			false,
			"rejects webm for items",
		);

		const sorted = sortItemFilesByName([
			new File(["1"], "item10.png"),
			new File(["2"], "item2.png"),
			new File(["3"], "Item1.gif"),
		]);
		assertJsonEqual(
			sorted.map((f) => f.name),
			["Item1.gif", "item2.png", "item10.png"],
			"natural numeric case-insensitive sort",
		);

		assertEqual(validateItemImageFiles(null, "超限"), null, "null FileList -> null");
		assertEqual(validateItemImageFiles(makeFileList([]), "超限"), null, "empty FileList -> null");

		const invalidRes = validateItemImageFiles(makeFileList([new File(["v"], "anim.webm")]), "超限");
		assert(
			invalidRes !== null && "error" in invalidRes && invalidRes.error.includes("anim.webm"),
			"rejects unsupported format with filename",
		);

		const overLimit = validateItemImageFiles(
			makeFileList(
				Array.from({ length: ITEM_MAX_FRAMES + 1 }, (_, i) => new File(["x"], `i${i}.png`)),
			),
			"最多 32 张",
		);
		assertJsonEqual(overLimit, { error: "最多 32 张" }, "returns caller maxFramesText on overflow");

		const exactLimit = validateItemImageFiles(
			makeFileList(
				Array.from({ length: ITEM_MAX_FRAMES }, (_, i) => new File(["x"], `i${i + 1}.png`)),
			),
			"最多 32 张",
		);
		assert(
			exactLimit !== null && "files" in exactLimit && exactLimit.files.length === ITEM_MAX_FRAMES,
			"exact ITEM_MAX_FRAMES passes",
		);
	},
);

runSuite("anchorEquals and totalItemBytes compute tolerances and byte totals", () => {
	assertEqual(
		anchorEquals(DEFAULT_PET_ITEM_ANCHOR, {
			...DEFAULT_PET_ITEM_ANCHOR,
			scale: DEFAULT_PET_ITEM_ANCHOR.scale + 0.0005,
		}),
		true,
		"within scale tolerance",
	);
	assertEqual(
		anchorEquals(DEFAULT_PET_ITEM_ANCHOR, {
			...DEFAULT_PET_ITEM_ANCHOR,
			offsetY: DEFAULT_PET_ITEM_ANCHOR.offsetY + 0.01,
		}),
		false,
		"outside offsetY tolerance",
	);
	assertEqual(totalItemBytes(makeItem()), 2000, "sums frame sizeBytes");
	assertEqual(totalItemBytes(makeItem({ frames: [] })), 0, "empty frames total is 0");
});

console.log(
	`# PASS: studio/src/components/pet/itemWarehouse/itemWarehouseHelpers.test.ts (${passed} test suites passed)`,
);
