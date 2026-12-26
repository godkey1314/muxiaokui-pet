import {
	PET_MINIGAME_DRAWER_CHROME_H,
	PET_MINIGAME_DRAWER_CHROME_W,
	PET_MINIGAME_DRAWER_COMPACT_H,
	computePetMinigameDrawerDims,
	computePetMinigameDrawerLayout,
} from "./petLayout.ts";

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

runSuite(
	"chrome constants match exact CSS box-model budget (border + padding + iframe border + bars)",
	() => {
		// 4px (.pet-menu border-2) + 20px (p-2.5) + 4px (box-content iframe border-2) = 28px horizontal
		assertEqual(
			PET_MINIGAME_DRAWER_CHROME_W,
			28,
			"horizontal chrome accounts for outer and iframe borders",
		);
		// 28px (borders+padding) + 32px (fixed h-6 topbar + mb-2) = 60px compact
		assertEqual(
			PET_MINIGAME_DRAWER_COMPACT_H,
			60,
			"compact vertical chrome accounts for borders and topbar",
		);
		// 60px compact + 6px (gap-1.5) + 24px (fixed h-6 controls hint) = 90px with hint
		assertEqual(
			PET_MINIGAME_DRAWER_CHROME_H,
			90,
			"full vertical chrome accounts for controls hint bar",
		);
	},
);

runSuite("360x560 portrait with controls renders exact 1:1 frame without 4px shrink", () => {
	const frame = { orientation: "portrait" as const, baseWidth: 360, baseHeight: 560 };
	const dims = computePetMinigameDrawerDims(frame, true);
	assertEqual(dims.width, 360 + PET_MINIGAME_DRAWER_CHROME_W, "drawer width includes chrome W");
	assertEqual(dims.height, 560 + PET_MINIGAME_DRAWER_CHROME_H, "drawer height includes chrome H");

	const layout = computePetMinigameDrawerLayout(frame, true, dims.width, dims.height);
	assertEqual(layout.showControlsHint, true, "controls hint visible");
	assertEqual(layout.frameBox.width, 360, "frame width stays exact 360");
	assertEqual(layout.frameBox.height, 560, "frame height stays exact 560");
	assertEqual(layout.frameBox.scale, 1, "frame scale stays exact 1");
	assertEqual(layout.effectiveDrawerWidth, dims.width, "drawer width preserves chrome margin");
});

runSuite("compact drawer without controls renders exact 1:1 frame", () => {
	const frame = { orientation: "portrait" as const, baseWidth: 360, baseHeight: 560 };
	const dims = computePetMinigameDrawerDims(frame, false);
	assertEqual(dims.height, 560 + PET_MINIGAME_DRAWER_COMPACT_H, "compact height uses compact H");

	const layout = computePetMinigameDrawerLayout(frame, false, dims.width, dims.height);
	assertEqual(layout.showControlsHint, false, "controls hint hidden when no controls");
	assertEqual(layout.frameBox.width, 360, "compact frame width exact 360");
	assertEqual(layout.frameBox.height, 560, "compact frame height exact 560");
	assertEqual(layout.frameBox.scale, 1, "compact frame scale exact 1");
});

runSuite("landscape and max protocol bounds fit within companion panel caps at 1:1", () => {
	const landscape = { orientation: "landscape" as const, baseWidth: 600, baseHeight: 360 };
	const lDims = computePetMinigameDrawerDims(landscape, true);
	const lLayout = computePetMinigameDrawerLayout(landscape, true, lDims.width, lDims.height);
	assertEqual(lLayout.frameBox.width, 600, "landscape width exact 600");
	assertEqual(lLayout.frameBox.height, 360, "landscape height exact 360");

	const maxPortrait = { orientation: "portrait" as const, baseWidth: 460, baseHeight: 600 };
	const pDims = computePetMinigameDrawerDims(maxPortrait, true);
	// Companion panel caps: MAX_PANEL_W = 760, MAX_PANEL_H - 12 = 708.
	assertEqual(pDims.width <= 760, true, "max portrait drawer fits MAX_PANEL_W");
	assertEqual(pDims.height <= 708, true, "max portrait drawer fits MAX_PANEL_H - 12");
	const pLayout = computePetMinigameDrawerLayout(
		maxPortrait,
		true,
		pDims.width,
		Math.min(708, pDims.height),
	);
	assertEqual(pLayout.frameBox.scale, 1, "max portrait renders at exact 1:1 inside panel cap");
	const maxLandscape = { orientation: "landscape" as const, baseWidth: 640, baseHeight: 420 };
	const mlDims = computePetMinigameDrawerDims(maxLandscape, true);
	assertEqual(mlDims.width <= 760, true, "max landscape drawer fits MAX_PANEL_W");
	assertEqual(mlDims.height <= 708, true, "max landscape drawer fits MAX_PANEL_H - 12");
	const mlLayout = computePetMinigameDrawerLayout(
		maxLandscape,
		true,
		mlDims.width,
		Math.min(708, mlDims.height),
	);
	assertEqual(mlLayout.frameBox.scale, 1, "max landscape renders at exact 1:1 inside panel cap");
});

runSuite("short viewport hides controls hint and scales proportionally", () => {
	const frame = { orientation: "portrait" as const, baseWidth: 360, baseHeight: 560 };
	const layout = computePetMinigameDrawerLayout(frame, true, 384, 210);
	assertEqual(layout.showControlsHint, false, "controls hint hidden below 220px");
	assertEqual(layout.frameBox.scale < 1, true, "short viewport scales down proportionally");
	assertEqual(
		layout.frameBox.height <= 210 - PET_MINIGAME_DRAWER_COMPACT_H,
		true,
		"fits inner maxH",
	);
});

console.log(`PASS: player/src/constants/petLayout.test.ts (${passed} test suites passed)`);
