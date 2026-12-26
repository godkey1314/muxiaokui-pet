import {
	PET_ANIMATION_FADE_MAX,
	PET_ANIMATION_FPS_MAX,
	PET_ANIMATION_FPS_MIN,
	type PetAnimationView,
} from "@muxiaokui/shared";
import {
	ANIMATION_MOTION_STYLE_OPTIONS,
	MAX_FRAMES,
	buildLiveDraftAnimation,
	formatMotionStyleLabel,
	placementEquals,
} from "../animationPanelUtils.ts";
import {
	buildAnimationUpdatePayload,
	countAnimationsByKind,
	createAnimationEditDraft,
	isAnimationDraftDirty,
	validateAnimationUploadFiles,
} from "./animationDraftHelpers.ts";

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

function makeAnimation(overrides: Partial<PetAnimationView> = {}): PetAnimationView {
	return {
		id: "anim-1",
		name: "开心跳跳",
		description: "测试演出",
		builtin: false,
		kind: "pose_override",
		fps: 12,
		loop: true,
		fadeMs: 220,
		placement: { offsetX: 0.1, offsetY: -0.05, scale: 1.2, rotation: 5, motionStyle: "float" },
		stageEffect: "bounce",
		propOverlayIds: ["prop-star"],
		mirrorOnMove: true,
		frameCount: 2,
		frames: [],
		versionTag: "v1",
		...overrides,
	};
}

runSuite(
	"createAnimationEditDraft clamps fps/fadeMs, preserves 0 fadeMs and deep-copies nested fields",
	() => {
		const pose = makeAnimation({
			fps: 0,
			fadeMs: 0,
			mirrorOnMove: false,
			live2d: { expression: "exp_1", motionGroup: "Idle", motionLoop: true },
		});
		const draft = createAnimationEditDraft(pose);

		assertEqual(draft.fps, 8, "0 fps falls back to default 8");
		assertEqual(draft.fadeMs, 0, "explicit 0 fadeMs preserved");
		assertEqual(draft.mirrorOnMove, false, "explicit false mirrorOnMove preserved");

		draft.propOverlayIds.push("prop-2");
		draft.live2d.expression = "mutated";
		assertJsonEqual(pose.propOverlayIds, ["prop-star"], "source propOverlayIds untouched");
		assertEqual(pose.live2d?.expression, "exp_1", "source live2d untouched");

		const clamped = createAnimationEditDraft(
			makeAnimation({ fps: 999, fadeMs: 999999, mirrorOnMove: undefined }),
		);
		assertEqual(clamped.fps, PET_ANIMATION_FPS_MAX, "fps clamped to max");
		assertEqual(clamped.fadeMs, PET_ANIMATION_FADE_MAX, "fadeMs clamped to max");
		assertEqual(clamped.mirrorOnMove, true, "undefined mirrorOnMove defaults to true");
	},
);

runSuite("isAnimationDraftDirty tracks kind-specific fields and placement tolerances", () => {
	const pose = makeAnimation();
	const poseDraft = createAnimationEditDraft(pose);
	assertEqual(isAnimationDraftDirty(null, poseDraft), false, "null selected is never dirty");
	assertEqual(isAnimationDraftDirty(pose, poseDraft), false, "fresh draft is clean");

	assertEqual(
		isAnimationDraftDirty(pose, {
			...poseDraft,
			name: " 开心跳跳 ",
			placement: { ...poseDraft.placement, offsetX: poseDraft.placement.offsetX + 0.0004 },
		}),
		false,
		"whitespace trim and sub-tolerance placement delta stay clean",
	);
	assertEqual(
		isAnimationDraftDirty(pose, {
			...poseDraft,
			placement: { ...poseDraft.placement, motionStyle: "orbit" },
		}),
		true,
		"motionStyle change marks dirty",
	);
	assertEqual(
		isAnimationDraftDirty(pose, { ...poseDraft, mirrorOnMove: false }),
		true,
		"pose_override mirrorOnMove change marks dirty",
	);

	const l2d = makeAnimation({
		kind: "live2d_performance",
		live2d: { expression: "happy", motionGroup: "Tap", motionLoop: false },
		stageEffect: "none",
		propOverlayIds: [],
	});
	const l2dDraft = createAnimationEditDraft(l2d);
	assertEqual(
		isAnimationDraftDirty(l2d, { ...l2dDraft, fps: 24, mirrorOnMove: false }),
		false,
		"live2d_performance ignores non-live2d fields like fps/mirrorOnMove",
	);
	assertEqual(
		isAnimationDraftDirty(l2d, {
			...l2dDraft,
			live2d: { ...l2dDraft.live2d, motionLoop: true },
		}),
		true,
		"live2d motionLoop change marks dirty",
	);

	const prop = makeAnimation({ kind: "prop_overlay", stageEffect: "none", propOverlayIds: [] });
	const propDraft = createAnimationEditDraft(prop);
	assertEqual(
		isAnimationDraftDirty(prop, { ...propDraft, stageEffect: "shake", mirrorOnMove: false }),
		false,
		"prop_overlay ignores pose_override-only fields",
	);
	assertEqual(
		isAnimationDraftDirty(prop, { ...propDraft, loop: false }),
		true,
		"prop_overlay loop change marks dirty",
	);
});

runSuite(
	"buildAnimationUpdatePayload emits kind-appropriate fields and countAnimationsByKind tallies kinds",
	() => {
		const l2d = makeAnimation({
			kind: "live2d_performance",
			live2d: { expression: "happy", motionGroup: "Wave", motionLoop: false },
		});
		const l2dPayload = buildAnimationUpdatePayload(
			l2d,
			createAnimationEditDraft(l2d),
			"  新名称  ".trim(),
		);
		assertEqual(l2dPayload.name, "新名称", "uses trimmedName");
		assertEqual(l2dPayload.live2d?.expression, "happy", "includes live2d spec");
		assertEqual("fps" in l2dPayload, false, "live2d payload omits fps");

		const pose = makeAnimation({ kind: "pose_override", fps: 0.1, fadeMs: 0 });
		const poseDraft = {
			...createAnimationEditDraft(pose),
			fps: 0.1,
			fadeMs: 0,
			mirrorOnMove: false,
		};
		const posePayload = buildAnimationUpdatePayload(pose, poseDraft, "整身演出");
		assertEqual(posePayload.fps, PET_ANIMATION_FPS_MIN, "clamps low fps to min");
		assertEqual(posePayload.fadeMs, 0, "preserves 0 fadeMs");
		assertEqual(posePayload.mirrorOnMove, false, "includes mirrorOnMove for pose_override");

		const prop = makeAnimation({ kind: "prop_overlay" });
		const propPayload = buildAnimationUpdatePayload(
			prop,
			createAnimationEditDraft(prop),
			"特效贴纸",
		);
		assertEqual("mirrorOnMove" in propPayload, false, "prop_overlay omits mirrorOnMove");
		assertEqual("stageEffect" in propPayload, false, "prop_overlay omits stageEffect");

		assertJsonEqual(
			countAnimationsByKind([l2d, pose, pose, prop]),
			{ all: 4, live2d_performance: 1, pose_override: 2, prop_overlay: 1 },
			"counts every kind plus total",
		);
		assertJsonEqual(
			countAnimationsByKind([]),
			{ all: 0, live2d_performance: 0, pose_override: 0, prop_overlay: 0 },
			"empty list counts are all zero",
		);
	},
);

runSuite(
	"validateAnimationUploadFiles validates extensions, rejects mixed webm, enforces MAX_FRAMES and natural-sorts",
	() => {
		assertEqual(validateAnimationUploadFiles(null), null, "null FileList -> null");
		assertEqual(validateAnimationUploadFiles(makeFileList([])), null, "empty FileList -> null");

		const badExt = validateAnimationUploadFiles(
			makeFileList([new File(["x"], "cover.jpg", { type: "image/jpeg" })]),
		);
		assert(
			badExt !== null && "error" in badExt && badExt.error.includes("cover.jpg"),
			"rejects unsupported jpg",
		);

		const mixedWebm = validateAnimationUploadFiles(
			makeFileList([
				new File(["v"], "clip.webm", { type: "video/webm" }),
				new File(["p"], "frame1.png", { type: "image/png" }),
			]),
		);
		assert(
			mixedWebm !== null && "error" in mixedWebm && mixedWebm.error.includes("WebM"),
			"rejects webm + png mix",
		);

		const singleWebm = validateAnimationUploadFiles(
			makeFileList([new File(["v"], "LOOP.WEBM", { type: "video/webm" })]),
		);
		assert(
			singleWebm !== null && "files" in singleWebm && singleWebm.files.length === 1,
			"accepts single webm",
		);

		const unsorted = validateAnimationUploadFiles(
			makeFileList([
				new File(["a"], "frame10.png"),
				new File(["b"], "frame2.PNG"),
				new File(["c"], "frame1.webp"),
			]),
		);
		assert(unsorted !== null && "files" in unsorted, "valid image batch passes");
		assertJsonEqual(
			unsorted.files.map((f) => f.name),
			["frame1.webp", "frame2.PNG", "frame10.png"],
			"natural numeric sort places frame2 before frame10",
		);

		const tooMany = validateAnimationUploadFiles(
			makeFileList(Array.from({ length: MAX_FRAMES + 1 }, (_, i) => new File(["x"], `f${i}.png`))),
		);
		assert(
			tooMany !== null && "error" in tooMany && tooMany.error.includes(`${MAX_FRAMES}`),
			"rejects batches exceeding MAX_FRAMES",
		);
	},
);

runSuite("animationPanelUtils pure exports work without JSX dependency", () => {
	assertEqual(ANIMATION_MOTION_STYLE_OPTIONS.length, 5, "5 motion style options exported");
	assertEqual(formatMotionStyleLabel("orbit"), "绕头转圈", "known motion style label");
	assertEqual(formatMotionStyleLabel(undefined), "静止不动", "undefined falls back to none label");
	assertEqual(
		placementEquals(
			{ offsetX: 0, offsetY: 0, scale: 1, rotation: 0 },
			{ offsetX: 0, offsetY: 0, scale: 1, rotation: 0, motionStyle: "none" },
		),
		true,
		"undefined motionStyle equals explicit none",
	);

	const base = makeAnimation({ fadeMs: 220, loop: true });
	const live = buildLiveDraftAnimation(
		base,
		{ fadeMs: 0, loop: false },
		{
			kind: base.kind,
			fps: base.fps,
			loop: true,
			fadeMs: 220,
			placement: base.placement,
			stageEffect: "none",
			propOverlayIds: [],
		},
	);
	assertEqual(live.fadeMs, 0, "patch 0 fadeMs overrides state fadeMs");
	assertEqual(live.loop, false, "patch false loop overrides state loop");
});

console.log(
	`# PASS: studio/src/components/pet/animationManager/animationDraftHelpers.test.ts (${passed} test suites passed)`,
);
