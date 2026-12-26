import type { GPUProcessMetricView, ModuleMetricState } from "@muxiaokui/shared";
import {
	MAX_VRAM_PROCESS_ROWS,
	buildPolylinePoints,
	buildVramProcessRows,
	clampPct,
	computeAppMemoryCeilingMb,
	formatGpuProcessName,
	moduleStateStamp,
	pointsToAreaPath,
	pointsToLinePath,
	usageTone,
} from "./runtimeMetricsHelpers.ts";

let passed = 0;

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

function makeGpuProc(overrides: Partial<GPUProcessMetricView> = {}): GPUProcessMetricView {
	return {
		pid: 1001,
		name: "demo.exe",
		vramMb: 256,
		isCompanion: false,
		...overrides,
	};
}

runSuite(
	"formatGpuProcessName prioritizes moduleLabel, maps known Windows apps and handles blanks",
	() => {
		assertEqual(
			formatGpuProcessName(makeGpuProc({ name: "llama-server.exe", moduleLabel: "本地对话模型" })),
			"本地对话模型 (llama-server.exe)",
			"moduleLabel + distinct process name",
		);
		assertEqual(
			formatGpuProcessName(makeGpuProc({ name: "Core", moduleLabel: "core" })),
			"core",
			"case-insensitive identical moduleLabel avoids redundant parens",
		);
		assertEqual(
			formatGpuProcessName(makeGpuProc({ name: "  ", moduleLabel: "语音引擎" })),
			"语音引擎",
			"moduleLabel without process name",
		);
		assertEqual(
			formatGpuProcessName(makeGpuProc({ name: "DWM.EXE" })),
			"Windows 桌面合成器 (DWM.EXE)",
			"known GPU process matched case-insensitively",
		);
		assertEqual(
			formatGpuProcessName(makeGpuProc({ name: "custom-app.exe" })),
			"custom-app.exe",
			"unknown process returned as-is",
		);
		assertEqual(
			formatGpuProcessName(makeGpuProc({ name: "   " })),
			"未知进程",
			"blank name falls back to 未知进程",
		);
	},
);

runSuite(
	"moduleStateStamp, usageTone and clampPct respect exact threshold and NaN boundaries",
	() => {
		const expectedStates: Record<ModuleMetricState, { label: string; tone: string }> = {
			running: { label: "运行中", tone: "success" },
			starting: { label: "启动中", tone: "primary" },
			stopping: { label: "释放中", tone: "warning" },
			error: { label: "状态异常", tone: "danger" },
			standby: { label: "待机省电", tone: "neutral" },
		};
		for (const [state, expected] of Object.entries(expectedStates) as Array<
			[ModuleMetricState, { label: string; tone: string }]
		>) {
			assertJsonEqual(moduleStateStamp(state), expected, `moduleStateStamp(${state})`);
		}

		assertEqual(usageTone(0), "success", "0% -> success");
		assertEqual(usageTone(71.9), "success", "71.9% -> success");
		assertEqual(usageTone(72), "warning", "72% -> warning boundary");
		assertEqual(usageTone(87.9), "warning", "87.9% -> warning");
		assertEqual(usageTone(88), "danger", "88% -> danger boundary");
		assertEqual(usageTone(100), "danger", "100% -> danger");

		assertEqual(clampPct(Number.NaN), 0, "NaN -> 0");
		assertEqual(clampPct(Number.POSITIVE_INFINITY), 0, "Infinity -> 0");
		assertEqual(clampPct(-10), 0, "negative -> 0");
		assertEqual(clampPct(0), 0, "0 -> 0");
		assertEqual(clampPct(42.5), 42.5, "in-range preserved");
		assertEqual(clampPct(150), 100, ">100 clamped to 100");
	},
);

runSuite("computeAppMemoryCeilingMb scales cleanly across 128/256/512 MB step tiers", () => {
	assertEqual(computeAppMemoryCeilingMb(0), 256, "0 MB floors to 256 MB");
	assertEqual(computeAppMemoryCeilingMb(100), 256, "100*1.25=125 floors to 256 MB");
	assertEqual(computeAppMemoryCeilingMb(300), 384, "300*1.25=375 rounds up by 128 -> 384");
	assertEqual(computeAppMemoryCeilingMb(900), 1280, "900*1.25=1125 rounds up by 256 -> 1280");
	assertEqual(computeAppMemoryCeilingMb(1700), 2560, "1700*1.25=2125 rounds up by 512 -> 2560");
});

runSuite(
	"buildVramProcessRows slices to MAX_VRAM_PROCESS_ROWS and deduplicates colliding keys",
	() => {
		assertJsonEqual(buildVramProcessRows(undefined), [], "undefined -> empty");
		assertJsonEqual(buildVramProcessRows([]), [], "empty -> empty");

		const many = Array.from({ length: MAX_VRAM_PROCESS_ROWS + 3 }, (_, idx) =>
			makeGpuProc({ pid: 2000 + idx, name: `p${idx}.exe` }),
		);
		assertEqual(
			buildVramProcessRows(many).length,
			MAX_VRAM_PROCESS_ROWS,
			"capped at MAX_VRAM_PROCESS_ROWS",
		);

		const dupRows = buildVramProcessRows([
			makeGpuProc({ pid: 42, name: "python.exe", moduleId: "voice" }),
			makeGpuProc({ pid: 42, name: "python.exe", moduleId: "voice" }),
			makeGpuProc({ pid: 42, name: "python.exe", moduleId: "voice" }),
		]);
		assertJsonEqual(
			dupRows.map((r) => r.key),
			["42|python.exe|voice", "42|python.exe|voice#1", "42|python.exe|voice#2"],
			"colliding process keys receive deterministic suffix",
		);
	},
);

runSuite(
	"buildPolylinePoints, pointsToLinePath and pointsToAreaPath handle gaps, clamping and single-point cases",
	() => {
		assertJsonEqual(buildPolylinePoints([], 200, 100, 10, 10, 10, 100), [], "empty values -> []");
		assertEqual(pointsToLinePath([]), "", "empty line path");
		assertEqual(pointsToAreaPath([], 90), "", "empty area path");

		const singlePt = buildPolylinePoints([50], 120, 100, 10, 10, 10, 100);
		assertJsonEqual(singlePt, [{ x: 110, y: 50 }], "single sample aligns to right edge");
		assertEqual(pointsToLinePath(singlePt), "M110.0,50.0", "single-point line path");
		assertEqual(pointsToAreaPath(singlePt, 90), "", "single-point area path returns empty");

		const gapped = buildPolylinePoints([-20, null, Number.NaN, 50, 150], 120, 100, 10, 10, 10, 0);
		// plotW = 100, plotH = 80, safeMax = 100 (since maxValue=0 falls back to 100)
		// indices 0, 3, 4 out of 5 -> ratioX = 0, 0.75, 1.0 -> x = 10, 85, 110
		// clamped values = 0, 50, 100 -> y = 90, 50, 10
		assertJsonEqual(
			gapped,
			[
				{ x: 10, y: 90 },
				{ x: 85, y: 50 },
				{ x: 110, y: 10 },
			],
			"skips null/NaN while preserving timeline X slots and clamping out-of-range values",
		);
		assertEqual(pointsToLinePath(gapped), "M10.0,90.0 L85.0,50.0 L110.0,10.0", "polyline SVG path");
		assertEqual(
			pointsToAreaPath(gapped, 90),
			"M10.0,90.0 L85.0,50.0 L110.0,10.0 L110.0,90.0 L10.0,90.0 Z",
			"closed area SVG path",
		);
	},
);

console.log(
	`# PASS: studio/src/components/runtimeMetrics/runtimeMetricsHelpers.test.ts (${passed} test suites passed)`,
);
