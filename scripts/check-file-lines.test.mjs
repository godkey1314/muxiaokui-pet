import assert from "node:assert/strict";
import { execFileSync, spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { countLines, evaluateFileLines, isCandidateFile } from "./check-file-lines.mjs";

const SCRIPT_PATH = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "check-file-lines.mjs");

function makeTempDir() {
	return fs.mkdtempSync(path.join(os.tmpdir(), "muxiaokui-lines-"));
}

function writeLines(dir, rel, n) {
	const full = path.join(dir, rel);
	fs.mkdirSync(path.dirname(full), { recursive: true });
	fs.writeFileSync(full, `${"x\n".repeat(n)}`);
}

function initTempGitRepo(dir) {
	execFileSync("git", ["init", "-q"], { cwd: dir });
}

test("countLines counts normal lines without double-counting trailing newline", () => {
	assert.equal(countLines(""), 0);
	assert.equal(countLines("\n"), 0);
	assert.equal(countLines("a\nb\nc"), 3);
	assert.equal(countLines("a\nb\nc\n"), 3);
	assert.equal(countLines("a\r\nb\r\n"), 2);
});

test("isCandidateFile excludes tests, vendor, dist, and docs", () => {
	assert.equal(isCandidateFile("frontend/apps/player/src/App.tsx"), true);
	assert.equal(isCandidateFile("backend/internal/desktopshell/shell.go"), true);
	assert.equal(isCandidateFile("sidecars/voice/server.py"), true);
	assert.equal(isCandidateFile("frontend/apps/player/src/App.test.ts"), false);
	assert.equal(isCandidateFile("backend/internal/desktopshell/shell_test.go"), false);
	assert.equal(isCandidateFile("sidecars/voice/test_server.py"), false);
	assert.equal(isCandidateFile("frontend/apps/player/dist/index.js"), false);
	assert.equal(isCandidateFile("frontend/apps/player/public/vendor/lib.js"), false);
	assert.equal(isCandidateFile("doc/notes.md"), false);
	assert.equal(isCandidateFile(".skill/example/scripts/helper.py"), false);
	assert.equal(isCandidateFile(".omp/extensions/custom-guard.ts"), false);
});

test("evaluateFileLines enforces 500-line limit on new files and ratchet on baselines", () => {
	const dir = makeTempDir();
	try {
		const writeLines = (rel, n) => {
			const full = path.join(dir, rel);
			fs.mkdirSync(path.dirname(full), { recursive: true });
			fs.writeFileSync(full, `${"x\n".repeat(n)}`);
		};

		writeLines("src/ok.ts", 500);
		writeLines("src/newTooBig.ts", 501);
		writeLines("src/legacySame.ts", 700);
		writeLines("src/legacyShrunk.ts", 650);
		writeLines("src/legacyGrown.ts", 701);
		writeLines("src/legacyFixed.ts", 420);

		const res = evaluateFileLines({
			files: [
				"src/ok.ts",
				"src/newTooBig.ts",
				"src/legacySame.ts",
				"src/legacyShrunk.ts",
				"src/legacyGrown.ts",
				"src/legacyFixed.ts",
			],
			rootDir: dir,
			maxLines: 500,
			baselines: {
				"src/legacySame.ts": 700,
				"src/legacyShrunk.ts": 680,
				"src/legacyGrown.ts": 700,
				"src/legacyFixed.ts": 620,
			},
		});

		assert.deepEqual(res.violations, [
			{ path: "src/newTooBig.ts", lines: 501, limit: 500, kind: "new_exceeded" },
			{ path: "src/legacyGrown.ts", lines: 701, limit: 700, kind: "baseline_exceeded" },
		]);
		assert.deepEqual(res.tightenCandidates, [{ path: "src/legacyShrunk.ts", lines: 650, limit: 680 }]);
		assert.deepEqual(res.removable, [{ path: "src/legacyFixed.ts", lines: 420, limit: 620 }]);
	} finally {
		fs.rmSync(dir, { recursive: true, force: true });
	}
});

test("evaluateFileLines reports deleted baseline entries as removable", () => {
	const dir = makeTempDir();
	try {
		writeLines(dir, "src/alive.ts", 100);
		const res = evaluateFileLines({
			files: ["src/alive.ts"],
			rootDir: dir,
			maxLines: 500,
			baselines: { "src/deleted.ts": 820 },
		});
		assert.deepEqual(res.violations, []);
		assert.deepEqual(res.removable, [{ path: "src/deleted.ts", lines: 0, limit: 820 }]);
	} finally {
		fs.rmSync(dir, { recursive: true, force: true });
	}
});

test("CLI --init-baselines honors --exclude and writes atomically", () => {
	const dir = makeTempDir();
	try {
		initTempGitRepo(dir);
		writeLines(dir, "src/keep.ts", 12);
		writeLines(dir, "src/skip.ts", 15);
		writeLines(dir, "src/small.ts", 4);
		const baselinePath = path.join(dir, "baselines.json");

		const run = spawnSync(
			process.execPath,
			[
				SCRIPT_PATH,
				"--root",
				dir,
				"--baseline",
				baselinePath,
				"--max-lines",
				"10",
				"--init-baselines",
				"--exclude",
				"src/skip.ts",
			],
			{ encoding: "utf8" },
		);
		assert.equal(run.status, 0, run.stderr);
		const saved = JSON.parse(fs.readFileSync(baselinePath, "utf8"));
		assert.deepEqual(saved, { maxLines: 10, baselines: { "src/keep.ts": 12 } });
		assert.equal(
			fs.readdirSync(dir).some((name) => name.includes(".tmp.")),
			false,
		);
	} finally {
		fs.rmSync(dir, { recursive: true, force: true });
	}
});

test("CLI --tighten-baselines lowers shrunk files and removes fixed or deleted entries", () => {
	const dir = makeTempDir();
	try {
		initTempGitRepo(dir);
		writeLines(dir, "src/shrunk.ts", 12);
		writeLines(dir, "src/fixed.ts", 8);
		const baselinePath = path.join(dir, "baselines.json");
		fs.writeFileSync(
			baselinePath,
			`${JSON.stringify(
				{
					maxLines: 10,
					baselines: {
						"src/shrunk.ts": 20,
						"src/fixed.ts": 15,
						"src/deleted.ts": 30,
					},
				},
				null,
				2,
			)}\n`,
		);

		const run = spawnSync(
			process.execPath,
			[SCRIPT_PATH, "--root", dir, "--baseline", baselinePath, "--tighten-baselines"],
			{ encoding: "utf8" },
		);
		assert.equal(run.status, 0, run.stderr);
		const saved = JSON.parse(fs.readFileSync(baselinePath, "utf8"));
		assert.deepEqual(saved, { maxLines: 10, baselines: { "src/shrunk.ts": 12 } });
	} finally {
		fs.rmSync(dir, { recursive: true, force: true });
	}
});

test("CLI rejects invalid --max-lines and unknown flags without mutating baselines", () => {
	const dir = makeTempDir();
	try {
		initTempGitRepo(dir);
		writeLines(dir, "src/big.ts", 20);
		const baselinePath = path.join(dir, "baselines.json");
		const original = `${JSON.stringify({ maxLines: 10, baselines: { "src/big.ts": 20 } }, null, 2)}\n`;
		fs.writeFileSync(baselinePath, original);

		const badMax = spawnSync(
			process.execPath,
			[
				SCRIPT_PATH,
				"--root",
				dir,
				"--baseline",
				baselinePath,
				"--max-lines",
				"abc",
				"--init-baselines",
			],
			{ encoding: "utf8" },
		);
		assert.notEqual(badMax.status, 0);
		assert.match(badMax.stderr, /Invalid --max-lines/);
		assert.equal(fs.readFileSync(baselinePath, "utf8"), original);

		const zeroMax = spawnSync(
			process.execPath,
			[SCRIPT_PATH, "--root", dir, "--baseline", baselinePath, "--max-lines", "0"],
			{ encoding: "utf8" },
		);
		assert.notEqual(zeroMax.status, 0);
		assert.match(zeroMax.stderr, /Invalid --max-lines/);

		const unknownFlag = spawnSync(
			process.execPath,
			[SCRIPT_PATH, "--root", dir, "--baseline", baselinePath, "--bogus"],
			{ encoding: "utf8" },
		);
		assert.notEqual(unknownFlag.status, 0);
		assert.match(unknownFlag.stderr, /Unknown argument: --bogus/);

		const missingValue = spawnSync(
			process.execPath,
			[SCRIPT_PATH, "--root", dir, "--max-lines"],
			{ encoding: "utf8" },
		);
		assert.notEqual(missingValue.status, 0);
		assert.match(missingValue.stderr, /Missing value for --max-lines/);
		assert.equal(fs.readFileSync(baselinePath, "utf8"), original);
	} finally {
		fs.rmSync(dir, { recursive: true, force: true });
	}
});
