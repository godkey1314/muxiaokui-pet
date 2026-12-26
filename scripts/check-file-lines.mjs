#!/usr/bin/env node
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

export const DEFAULT_MAX_LINES = 500;
const SOURCE_EXTENSIONS = new Set([".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".go", ".py"]);
const EXCLUDED_SEGMENTS = [
	"/dist/",
	"/node_modules/",
	"/public/vendor/",
	"/.runtime/",
	"/.dsh-home/",
	"/.venv/",
	"/__pycache__/",
];
const EXCLUDED_PREFIXES = [
	"dist/",
	"node_modules/",
	".runtime/",
	".dsh-home/",
	"doc/",
	".skill/",
	".agents/",
	".claude/",
	".omp/",
];

export function countLines(content) {
	if (!content) {
		return 0;
	}
	const trimmed = content.endsWith("\r\n")
		? content.slice(0, -2)
		: content.endsWith("\n")
			? content.slice(0, -1)
			: content;
	if (trimmed === "") {
		return 0;
	}
	return trimmed.split(/\r?\n/).length;
}

export function isCandidateFile(relPathRaw) {
	const rel = relPathRaw.replaceAll("\\", "/").replace(/^\.\//, "");
	if (!rel) {
		return false;
	}
	if (EXCLUDED_PREFIXES.some((prefix) => rel.startsWith(prefix))) {
		return false;
	}
	if (EXCLUDED_SEGMENTS.some((seg) => rel.includes(seg))) {
		return false;
	}
	const ext = path.posix.extname(rel).toLowerCase();
	if (!SOURCE_EXTENSIONS.has(ext)) {
		return false;
	}
	const base = path.posix.basename(rel);
	if (/\.(test|spec)\.[^.]+$/i.test(base)) {
		return false;
	}
	if (/_test\.go$/i.test(base)) {
		return false;
	}
	if (/^test_.*\.py$/i.test(base)) {
		return false;
	}
	return true;
}

export function listRepoFiles(rootDir) {
	const execOpts = { cwd: rootDir, encoding: "utf8", maxBuffer: 16 * 1024 * 1024 };
	const outTracked = execFileSync("git", ["ls-files", "-z"], execOpts);
	const outUntracked = execFileSync(
		"git",
		["ls-files", "-z", "--others", "--exclude-standard"],
		execOpts,
	);
	const seen = new Set();
	for (const chunk of `${outTracked}${outUntracked}`.split("\0")) {
		const norm = chunk.replaceAll("\\", "/").trim();
		if (norm && isCandidateFile(norm)) {
			seen.add(norm);
		}
	}
	return Array.from(seen).sort();
}

export function evaluateFileLines({ files, rootDir, maxLines, baselines }) {
	const violations = [];
	const tightenCandidates = [];
	const removable = [];
	const counts = {};

	for (const rel of files) {
		const fullPath = path.join(rootDir, rel);
		if (!fs.existsSync(fullPath)) {
			continue;
		}
		const stat = fs.statSync(fullPath);
		if (!stat.isFile()) {
			continue;
		}
		const lines = countLines(fs.readFileSync(fullPath, "utf8"));
		counts[rel] = lines;
		const hasBaseline = Object.hasOwn(baselines, rel);
		if (hasBaseline) {
			const limit = baselines[rel];
			if (lines > limit) {
				violations.push({ path: rel, lines, limit, kind: "baseline_exceeded" });
			} else if (lines <= maxLines) {
				removable.push({ path: rel, lines, limit });
			} else if (lines < limit) {
				tightenCandidates.push({ path: rel, lines, limit });
			}
		} else if (lines > maxLines) {
			violations.push({ path: rel, lines, limit: maxLines, kind: "new_exceeded" });
		}
	}

	for (const rel of Object.keys(baselines)) {
		if (!(rel in counts)) {
			removable.push({ path: rel, lines: 0, limit: baselines[rel] });
		}
	}

	return { counts, violations, tightenCandidates, removable };
}

function requireFlagValue(argv, index, flag) {
	const value = argv[index + 1];
	if (value === undefined || value === "") {
		throw new Error(`Missing value for ${flag}`);
	}
	return value;
}

function parsePositiveInt(raw, flag) {
	if (!/^\d+$/.test(raw)) {
		throw new Error(`Invalid ${flag} value "${raw}": must be a positive integer`);
	}
	const num = Number(raw);
	if (!Number.isSafeInteger(num) || num <= 0) {
		throw new Error(`Invalid ${flag} value "${raw}": must be a positive integer`);
	}
	return num;
}

function parseArgs(argv) {
	const opts = {
		rootDir: process.cwd(),
		baselinePath: null,
		maxLines: null,
		initBaselines: false,
		tightenBaselines: false,
		excludes: new Set(),
	};
	for (let i = 0; i < argv.length; i++) {
		const arg = argv[i];
		if (arg === "--root") {
			opts.rootDir = path.resolve(requireFlagValue(argv, i, arg));
			i += 1;
		} else if (arg === "--baseline") {
			opts.baselinePath = path.resolve(requireFlagValue(argv, i, arg));
			i += 1;
		} else if (arg === "--max-lines") {
			opts.maxLines = parsePositiveInt(requireFlagValue(argv, i, arg), arg);
			i += 1;
		} else if (arg === "--exclude") {
			opts.excludes.add(
				requireFlagValue(argv, i, arg).replaceAll("\\", "/").replace(/^\.\//, ""),
			);
			i += 1;
		} else if (arg === "--init-baselines") {
			opts.initBaselines = true;
		} else if (arg === "--tighten-baselines") {
			opts.tightenBaselines = true;
		} else {
			throw new Error(`Unknown argument: ${arg}`);
		}
	}
	if (!opts.baselinePath) {
		opts.baselinePath = path.join(opts.rootDir, "scripts", "file-line-baselines.json");
	}
	return opts;
}

function loadBaselineFile(baselinePath, fallbackMax) {
	if (!fs.existsSync(baselinePath)) {
		return { maxLines: fallbackMax ?? DEFAULT_MAX_LINES, baselines: {} };
	}
	const parsed = JSON.parse(fs.readFileSync(baselinePath, "utf8"));
	const maxLines =
		fallbackMax != null && Number.isInteger(fallbackMax) && fallbackMax > 0
			? fallbackMax
			: Number.isInteger(parsed.maxLines) && parsed.maxLines > 0
				? parsed.maxLines
				: DEFAULT_MAX_LINES;
	const baselines =
		parsed.baselines && typeof parsed.baselines === "object" && !Array.isArray(parsed.baselines)
			? parsed.baselines
			: {};
	return { maxLines, baselines };
}

function saveBaselineFile(baselinePath, maxLines, baselines) {
	const sorted = {};
	for (const key of Object.keys(baselines).sort()) {
		sorted[key] = baselines[key];
	}
	fs.mkdirSync(path.dirname(baselinePath), { recursive: true });
	const tmpPath = `${baselinePath}.tmp.${process.pid}`;
	const payload = `${JSON.stringify({ maxLines, baselines: sorted }, null, 2)}\n`;
	try {
		fs.writeFileSync(tmpPath, payload, "utf8");
		fs.renameSync(tmpPath, baselinePath);
	} catch (err) {
		if (fs.existsSync(tmpPath)) {
			fs.rmSync(tmpPath, { force: true });
		}
		throw err;
	}
}

function runCli() {
	let opts;
	try {
		opts = parseArgs(process.argv.slice(2));
	} catch (err) {
		console.error(`ERROR: ${err instanceof Error ? err.message : String(err)}`);
		process.exitCode = 1;
		return;
	}
	const files = listRepoFiles(opts.rootDir);

	if (opts.initBaselines) {
		const maxLines = opts.maxLines ?? DEFAULT_MAX_LINES;
		const nextBaselines = {};
		for (const rel of files) {
			if (opts.excludes.has(rel)) {
				continue;
			}
			const fullPath = path.join(opts.rootDir, rel);
			if (!fs.existsSync(fullPath)) {
				continue;
			}
			const lines = countLines(fs.readFileSync(fullPath, "utf8"));
			if (lines > maxLines) {
				nextBaselines[rel] = lines;
			}
		}
		saveBaselineFile(opts.baselinePath, maxLines, nextBaselines);
		console.log(
			`Initialized ${Object.keys(nextBaselines).length} baselines (maxLines=${maxLines}) -> ${opts.baselinePath}`,
		);
		return;
	}

	const { maxLines, baselines } = loadBaselineFile(opts.baselinePath, opts.maxLines);
	const result = evaluateFileLines({ files, rootDir: opts.rootDir, maxLines, baselines });

	if (result.violations.length > 0) {
		console.error(
			`FAIL: ${result.violations.length} source file(s) exceeded line limits (maxLines=${maxLines}):`,
		);
		for (const v of result.violations) {
			const label = v.kind === "baseline_exceeded" ? "ratchet baseline" : "maxLines";
			console.error(`  - ${v.path}: ${v.lines} lines (${label}: ${v.limit})`);
		}
		process.exitCode = 1;
		return;
	}

	if (opts.tightenBaselines) {
		const tightened = { ...baselines };
		for (const item of result.removable) {
			delete tightened[item.path];
		}
		for (const item of result.tightenCandidates) {
			tightened[item.path] = Math.min(tightened[item.path], item.lines);
		}
		saveBaselineFile(opts.baselinePath, maxLines, tightened);
		console.log(
			`Tightened baselines: removed=${result.removable.length}, lowered=${result.tightenCandidates.length}, remaining=${Object.keys(tightened).length}`,
		);
	} else {
		for (const item of result.removable) {
			console.log(`NOTE: ${item.path} (${item.lines}L <= ${maxLines}L) can be removed from baseline.`);
		}
	}

	console.log(`PASS: checked ${files.length} source files (maxLines=${maxLines}, baselines=${Object.keys(baselines).length}).`);
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
	runCli();
}
