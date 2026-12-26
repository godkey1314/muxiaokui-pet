#!/usr/bin/env node
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const SKIP_DIRS = new Set([
	".git",
	"node_modules",
	"dist",
	".runtime",
	".dsh-home",
	".venv",
	"__pycache__",
	"vendor",
	".skill",
	".agents",
	".claude",
	".omp",
]);
const TS_CYCLE_ROOTS = ["frontend/packages/shared/src/", "frontend/apps/player/src/", "frontend/apps/studio/src/"];
const GO_INTERNAL_PREFIX = "muxiaokui-companion/internal/";
const GO_FOUNDATION_FORBIDDEN = [
	"engine", "transport", "store", "provider", "lifecycle",
	"desktopshell", "sensory", "modelmgr", "envcheck",
	"pack", "live2d", "petassets", "minigame", "bundle", "updater",
];
const GO_FORBIDDEN_IMPORTS = {
	provider: ["engine", "store", "transport", "lifecycle"],
	transport: ["store", "provider"],
	store: ["engine", "transport", "provider"],
	engine: ["transport"],
	sensory: ["transport", "engine"],
	updater: [
		"transport", "engine", "provider", "desktopshell", "modelmgr", "sensory", "store",
		"pack", "live2d", "petassets", "minigame", "bundle", "envcheck",
	],
	lifecycle: [
		"desktopshell", "engine", "sensory", "modelmgr", "transport", "store",
		"provider", "pack", "live2d", "petassets", "minigame", "bundle", "updater",
	],
	fsutil: GO_FOUNDATION_FORBIDDEN,
	runtimebin: GO_FOUNDATION_FORBIDDEN,
	buildinfo: GO_FOUNDATION_FORBIDDEN,
	procgroup: GO_FOUNDATION_FORBIDDEN,
	sysproxy: GO_FOUNDATION_FORBIDDEN,
	diaglog: GO_FOUNDATION_FORBIDDEN,
	redact: GO_FOUNDATION_FORBIDDEN,
	errcode: GO_FOUNDATION_FORBIDDEN,
};
const PROCESS_TEST_NAME_RE = /(?:^|[._-])(?:batch|wave|ticket|pkg|phase|round)\d+/i;
const REGEX_PREFIX_KEYWORDS = new Set([
	"return", "case", "throw", "in", "of", "typeof", "void", "delete", "new", "await", "yield", "else", "do",
]);

const normalizeRelPath = (raw) => raw.replaceAll("\\", "/").replace(/^\.\//, "");
const hasSkippedSegment = (rel) => rel.split("/").some((seg) => SKIP_DIRS.has(seg));
const isTsTestFile = (rel) => /\.(?:test|spec)\.[cm]?[jt]sx?$/i.test(path.posix.basename(rel));
const isTestFile = (rel) => {
	const base = path.posix.basename(rel);
	return isTsTestFile(rel) || /_test\.go$/i.test(base) || /^test_.*\.py$/i.test(base);
};
const isGoNonTestFile = (rel) =>
	rel.endsWith(".go") && !rel.split("/").includes("testdata") && !/_test\.go$/i.test(path.posix.basename(rel));
const GO_TOKEN_RE = /\/\/[^\n]*|\/\*[\s\S]*?(?:\*\/|$)|`[^`]*`?|"(?:\\[\s\S]|[^"\\\n])*"?|'(?:\\[\s\S]|[^'\\\n])*'?/g;
const CSS_TOKEN_RE = /\/\*[\s\S]*?(?:\*\/|$)|"(?:\\[\s\S]|[^"\\])*"?|'(?:\\[\s\S]|[^'\\])*'?/g;
const TS_CMT_RE = /\/\/[^\n]*|\/\*[\s\S]*?(?:\*\/|$)/y;
const TS_STR_RE = /'(?:\\[\s\S]|[^'\\\n])*'?|"(?:\\[\s\S]|[^"\\\n])*"?/y;
const TS_IDENT_RE = /[A-Za-z_$][A-Za-z0-9_$]*/y;
const TS_FLAGS_RE = /[a-z]+/iy;
const blank = (text) => text.replace(/[^\n]/g, " ");
const stripCssComments = (src) => src.replace(CSS_TOKEN_RE, (m) => (m[0] === "/" ? blank(m) : m));
export const stripGo = (src, { stripStrings = false } = {}) =>
	src.replace(GO_TOKEN_RE, (m) => (m[0] === "/" || stripStrings ? blank(m) : m));
const execAt = (re, src, pos) => {
	re.lastIndex = pos;
	return re.exec(src);
};
const lineNumberAt = (source, index) => {
	let line = 1;
	for (let i = 0; i < index && i < source.length; i++) if (source.charCodeAt(i) === 10) line += 1;
	return line;
};

function walkDirFiles(rootDir) {
	const out = [];
	const visit = (absDir, relPrefix) => {
		for (const entry of fs.readdirSync(absDir, { withFileTypes: true })) {
			if (entry.isSymbolicLink()) continue;
			const rel = relPrefix ? `${relPrefix}/${entry.name}` : entry.name;
			if (entry.isDirectory() && !SKIP_DIRS.has(entry.name)) visit(path.join(absDir, entry.name), rel);
			else if (entry.isFile() && !hasSkippedSegment(rel)) out.push(rel);
		}
	};
	visit(rootDir, "");
	return out.sort();
}

export function listRepoFiles(rootDir) {
	if (!fs.existsSync(rootDir) || !fs.statSync(rootDir).isDirectory()) {
		throw new Error(`Root directory does not exist: ${rootDir}`);
	}
	if (fs.existsSync(path.join(rootDir, ".git"))) {
		try {
			const opts = { cwd: rootDir, encoding: "utf8", maxBuffer: 16 * 1024 * 1024 };
			const raw = `${execFileSync("git", ["ls-files", "-z"], opts)}${execFileSync("git", ["ls-files", "-z", "--others", "--exclude-standard"], opts)}`;
			const seen = new Set();
			for (const chunk of raw.split("\0")) {
				const rel = normalizeRelPath(chunk.trim());
				if (!rel || hasSkippedSegment(rel)) continue;
				const full = path.join(rootDir, rel);
				if (fs.existsSync(full) && fs.statSync(full).isFile()) seen.add(rel);
			}
			return Array.from(seen).sort();
		} catch {
			// Fall back to filesystem traversal when git is unavailable or .git is unusable.
		}
	}
	return walkDirFiles(rootDir);
}

function scanRegexEnd(src, start) {
	let inClass = false;
	for (let i = start + 1; i < src.length; i++) {
		const ch = src[i];
		if (ch === "\n" || ch === "\r") return -1;
		if (ch === "\\") i += 1;
		else if (ch === "[") inClass = true;
		else if (ch === "]") inClass = false;
		else if (ch === "/" && !inClass) return i;
	}
	return -1;
}

export function scanTs(source) {
	const nc = [];
	const ns = [];
	const comments = [];
	const tplStack = [];
	let i = 0;
	let canRegex = true;

	const emit = (end, maskNc, maskNs) => {
		const text = source.slice(i, end);
		nc.push(maskNc ? blank(text) : text);
		ns.push(maskNs ? blank(text) : text);
		i = end;
		return text;
	};
	const scanTemplate = () => {
		while (i < source.length) {
			const ch = source[i];
			if (ch === "\\") emit(Math.min(i + 2, source.length), false, true);
			else if (ch === "`") { emit(i + 1, false, true); canRegex = false; return; }
			else if (ch === "$" && source[i + 1] === "{") { emit(i + 2, false, false); tplStack.push(0); canRegex = true; return; }
			else emit(i + 1, false, true);
		}
	};

	while (i < source.length) {
		const ch = source[i];
		const next = source[i + 1];
		if (ch === "/" && (next === "/" || next === "*")) {
			const start = i;
			comments.push({ text: emit(i + execAt(TS_CMT_RE, source, i)[0].length, true, true), start });
		} else if (ch === "'" || ch === '"') {
			emit(i + execAt(TS_STR_RE, source, i)[0].length, false, true);
			canRegex = false;
		} else if (ch === "`") {
			emit(i + 1, false, true);
			scanTemplate();
		} else if (ch === "<" && next === "/") {
			emit(i + 2, false, false);
			canRegex = false;
		} else if (ch === "/" && canRegex) {
			const regexEnd = scanRegexEnd(source, i);
			if (regexEnd > i) {
				const flags = execAt(TS_FLAGS_RE, source, regexEnd + 1);
				emit(regexEnd + 1 + (flags ? flags[0].length : 0), false, true);
				canRegex = false;
			} else emit(i + 1, false, false);
		} else if (ch === "{" && tplStack.length > 0) {
			tplStack[tplStack.length - 1] += 1;
			emit(i + 1, false, false);
			canRegex = true;
		} else if (ch === "}" && tplStack.length > 0) {
			const atTplEnd = tplStack[tplStack.length - 1] === 0;
			if (atTplEnd) tplStack.pop();
			else tplStack[tplStack.length - 1] -= 1;
			emit(i + 1, false, false);
			if (atTplEnd) scanTemplate();
			else canRegex = false;
		} else if (/[A-Za-z_$]/.test(ch)) {
			canRegex = REGEX_PREFIX_KEYWORDS.has(emit(i + execAt(TS_IDENT_RE, source, i)[0].length, false, false));
		} else {
			emit(i + 1, false, false);
			if (!/\s/.test(ch)) canRegex = "([{:;,!?&|^~+-*%=<>".includes(ch);
		}
	}
	return { noComments: nc.join(""), noStrings: ns.join(""), comments };
}

function isTypeOnlyClause(clause) {
	const trimmed = clause.trim();
	if (/^type(?=\s+[\w$*]|\s*\{)/.test(trimmed)) return true;
	if (!trimmed.startsWith("{") || !trimmed.endsWith("}")) return false;
	const items = trimmed.slice(1, -1).split(",").map((s) => s.trim()).filter(Boolean);
	return items.length > 0 && items.every((item) => /^type\s+/.test(item));
}

function prevNonHorizontalWs(text, idx) {
	for (let p = idx - 1; p >= 0; p--) {
		if (text[p] !== " " && text[p] !== "\t" && text[p] !== "\r") return text[p];
	}
	return "";
}

export function extractTsImports(source, scan, { includeTypeOnly = false, includeDynamic = false } = {}) {
	const { noComments, noStrings } = scan;
	const edges = [];
	const push = (spec, idx, typeOnly) => edges.push({ spec, line: lineNumberAt(source, idx), isTypeOnly: typeOnly });
	for (const match of noStrings.matchAll(/\b(import|export)\b/g)) {
		const kw = match[1];
		const idx = match.index;
		const rest = noComments.slice(idx);
		const prev = prevNonHorizontalWs(noStrings, idx);
		if (kw === "import" && includeDynamic && prev !== ".") {
			const dyn = /^import\s*\(\s*["']([^"']+)["']\s*\)/.exec(rest);
			if (dyn) { push(dyn[1], idx, false); continue; }
		}
		if (prev !== "" && prev !== "\n" && prev !== ";" && prev !== "}") continue;
		const side = kw === "import" ? /^import\s*["']([^"']+)["']/.exec(rest) : null;
		if (side) { push(side[1], idx, false); continue; }
		const stmt =
			kw === "import"
				? /^import\s+([^;=()]+?)\s+from\s*["']([^"']+)["']/.exec(rest)
				: /^export\s+((?:type\s+)?(?:\*(?:\s+as\s+[\w$]+)?|\{[^}]*\}))\s+from\s*["']([^"']+)["']/.exec(rest);
		if (stmt) {
			const typeOnly = isTypeOnlyClause(stmt[1]);
			if (includeTypeOnly || !typeOnly) push(stmt[2], idx, typeOnly);
		}
	}
	return edges;
}

function resolveTsRelativeImport(fromFile, spec, knownFiles) {
	if (!spec.startsWith("./") && !spec.startsWith("../")) return null;
	const base = path.posix.normalize(path.posix.join(path.posix.dirname(fromFile), spec));
	if (knownFiles.has(base)) return base;
	if (/\.[cm]?jsx?$/i.test(base)) {
		const stem = base.replace(/\.[cm]?jsx?$/i, "");
		for (const ext of [".ts", ".tsx"]) if (knownFiles.has(stem + ext)) return stem + ext;
	}
	for (const suffix of [".ts", ".tsx", "/index.ts", "/index.tsx"]) if (knownFiles.has(base + suffix)) return base + suffix;
	return null;
}

function findRuntimeCycles(nodes, adj) {
	const active = new Set(nodes);
	for (let changed = true; changed; ) {
		changed = false;
		for (const n of active) {
			if (!(adj.get(n) ?? []).some((e) => active.has(e.to))) {
				active.delete(n);
				changed = true;
			}
		}
	}
	const cycles = [];
	const MAX_CYCLES = 100;

	// Johnson's elementary circuit algorithm over the pruned cyclic core.
	for (const start of Array.from(active).sort()) {
		if (cycles.length >= MAX_CYCLES) break;
		const blocked = new Set();
		const blockMap = new Map();
		const trail = [start];
		const unblock = (u) => {
			blocked.delete(u);
			for (const w of blockMap.get(u) ?? []) if (blocked.has(w)) unblock(w);
			blockMap.delete(u);
		};
		const dfs = (curr, firstLine) => {
			let found = false;
			blocked.add(curr);
			for (const edge of adj.get(curr) ?? []) {
				if (cycles.length >= MAX_CYCLES || !active.has(edge.to)) continue;
				if (edge.to === start) {
					cycles.push({ path: [...trail, start], line: firstLine ?? edge.line });
					found = true;
				} else if (edge.to > start && !blocked.has(edge.to)) {
					trail.push(edge.to);
					if (dfs(edge.to, firstLine ?? edge.line)) found = true;
					trail.pop();
				}
			}
			if (found) unblock(curr);
			else {
				for (const edge of adj.get(curr) ?? []) {
					if (!active.has(edge.to) || edge.to <= start) continue;
					const deps = blockMap.get(edge.to) ?? new Set();
					deps.add(curr);
					blockMap.set(edge.to, deps);
				}
			}
			return found;
		};
		dfs(start, null);
	}
	return cycles;
}

export function extractGoImports(source) {
	const cleaned = stripGo(source, { stripStrings: false });
	const decl = /\b(?:func|type|var|const)\b/.exec(stripGo(source, { stripStrings: true }));
	const header = decl ? cleaned.slice(0, decl.index) : cleaned;
	const results = [];
	const importRe = /\bimport\s*(?:\(([\s\S]*?)\)|(?:[\w._]+\s+)?(?:"([^"\n]*)"|`([^`]*)`))/g;
	for (const m of header.matchAll(importRe)) {
		const prev = prevNonHorizontalWs(header, m.index);
		if (prev !== "" && prev !== "\n" && prev !== ";") continue;
		if (m[1] !== undefined) {
			const blockOffset = m.index + m[0].indexOf("(") + 1;
			for (const lit of m[1].matchAll(/"([^"\n]*)"|`([^`]*)`/g)) {
				results.push({ path: lit[1] ?? lit[2], line: lineNumberAt(source, blockOffset + lit.index) });
			}
		} else {
			const quoteIdx = m[0].indexOf(m[2] !== undefined ? '"' : "`");
			results.push({ path: m[2] ?? m[3], line: lineNumberAt(source, m.index + quoteIdx) });
		}
	}
	return results;
}

const matchesGoPkg = (imp, sub) => imp === `${GO_INTERNAL_PREFIX}${sub}` || imp.startsWith(`${GO_INTERNAL_PREFIX}${sub}/`);

const memo = (cache, key, fn) => {
	if (!cache.has(key)) cache.set(key, fn());
	return cache.get(key);
};

export function checkArchHygiene(rootDir) {
	const files = listRepoFiles(rootDir);
	const violations = [];
	const readCache = new Map();
	const tsScanCache = new Map();
	const add = (rule, file, line, message) => violations.push({ rule, file, line, message });
	const readText = (rel) => memo(readCache, rel, () => fs.readFileSync(path.join(rootDir, rel), "utf8"));
	const getTsScan = (rel) => memo(tsScanCache, rel, () => scanTs(readText(rel)));

	// Rule 1: TS_RUNTIME_CYCLE
	const tsCycleFiles = files.filter((r) => TS_CYCLE_ROOTS.some((root) => r.startsWith(root)) && /\.(?:ts|tsx)$/i.test(r) && !r.endsWith(".d.ts") && !isTsTestFile(r));
	const tsCycleSet = new Set(tsCycleFiles);
	const adj = new Map();
	for (const rel of tsCycleFiles) {
		const targets = new Map();
		for (const edge of extractTsImports(readText(rel), getTsScan(rel))) {
			const target = resolveTsRelativeImport(rel, edge.spec, tsCycleSet);
			if (target && !targets.has(target)) targets.set(target, edge.line);
		}
		adj.set(rel, Array.from(targets.entries()).sort(([a], [b]) => a.localeCompare(b)).map(([to, line]) => ({ to, line })));
	}
	for (const c of findRuntimeCycles(tsCycleFiles, adj)) add("TS_RUNTIME_CYCLE", c.path[0], c.line, `Runtime circular dependency: ${c.path.join(" -> ")}`);

	// Rule 2: PLAYER_STUDIO_ISOLATION
	const playerFiles = files.filter((r) => r.startsWith("frontend/apps/player/src/") && /\.(?:ts|tsx|css)$/i.test(r) && !isTsTestFile(r));
	const isStudioPath = (fromFile, spec) =>
		/(?:^|\/)(?:apps\/)?studio(?:\/|$)|^@[^/]+\/studio(?:\/|$)/i.test(spec) ||
		(spec.startsWith(".") && /^frontend\/apps\/studio(?:\/|$)/i.test(path.posix.normalize(path.posix.join(path.posix.dirname(fromFile), spec))));
	for (const rel of playerFiles) {
		const source = readText(rel);
		if (rel.endsWith(".css")) {
			for (const m of stripCssComments(source).matchAll(/@import\s+(?:url\(\s*)?(?:["']([^"']+)["']|([^)\s"';]+))/gi)) {
				const spec = m[1] ?? m[2] ?? "";
				if (isStudioPath(rel, spec)) add("PLAYER_STUDIO_ISOLATION", rel, lineNumberAt(source, m.index), `Player CSS must not import Studio path "${spec}"`);
			}
			continue;
		}
		const scan = getTsScan(rel);
		for (const edge of extractTsImports(source, scan, { includeTypeOnly: true, includeDynamic: true })) {
			if (isStudioPath(rel, edge.spec)) add("PLAYER_STUDIO_ISOLATION", rel, edge.line, `Player must not import Studio path "${edge.spec}"`);
		}
		for (const m of scan.noStrings.matchAll(/\bStudioApiClient\b/g)) {
			add("PLAYER_STUDIO_ISOLATION", rel, lineNumberAt(source, m.index), "Player must not reference StudioApiClient");
		}
	}

	// Rule 3: TS_FORBIDDEN_SUPPRESSION
	const tsSuppressionFiles = files.filter((r) => (r.startsWith("frontend/packages/") || r.startsWith("frontend/apps/")) && /\.(?:ts|tsx)$/i.test(r));
	const forbiddenAnyRe = /:\s*any\b|\bas\s+any\b|[<,]\s*any(?=\s*[,>|&[\)])/g;
	for (const rel of tsSuppressionFiles) {
		const source = readText(rel);
		const scan = getTsScan(rel);
		for (const c of scan.comments) {
			for (const m of c.text.matchAll(/@(?:ts-ignore|ts-expect-error)\b|\bbiome-ignore\b/g)) {
				add("TS_FORBIDDEN_SUPPRESSION", rel, lineNumberAt(source, c.start + m.index), `Forbidden suppression directive "${m[0]}"`);
			}
		}
		for (const m of scan.noStrings.matchAll(forbiddenAnyRe)) {
			const anyOffset = m.index + m[0].lastIndexOf("any");
			add("TS_FORBIDDEN_SUPPRESSION", rel, lineNumberAt(source, anyOffset), `Forbidden explicit any usage "${m[0].replace(/\s+/g, " ")}"`);
		}
	}

	// Rule 4 (GO_LAYER_DIRECTION) & Rule 5 (GO_FORBIDDEN_PRINT)
	const goPrintFiles = files.filter((r) => (r.startsWith("backend/cmd/") || r.startsWith("backend/internal/")) && isGoNonTestFile(r));
	let goLayerFiles = 0;
	for (const rel of goPrintFiles) {
		const source = readText(rel);
		for (const m of stripGo(source, { stripStrings: true }).matchAll(/\bfmt\.Print(?:ln|f)?\s*\(/g)) {
			add("GO_FORBIDDEN_PRINT", rel, lineNumberAt(source, m.index), `Forbidden stdout print call "${m[0].trim()}"; use log/slog instead`);
		}
		if (!rel.startsWith("backend/internal/")) continue;
		const segs = rel.slice("backend/internal/".length).split("/");
		if (segs.length < 2) continue;
		goLayerFiles += 1;
		const topPkg = segs[0];
		if (topPkg === "protocol") {
			for (const imp of extractGoImports(source)) {
				if (imp.path.startsWith(GO_INTERNAL_PREFIX) && !matchesGoPkg(imp.path, "protocol")) {
					add("GO_LAYER_DIRECTION", rel, imp.line, `protocol package must not import internal package "${imp.path}"`);
				}
			}
		} else if (Object.hasOwn(GO_FORBIDDEN_IMPORTS, topPkg)) {
			const forbidden = GO_FORBIDDEN_IMPORTS[topPkg];
			for (const imp of extractGoImports(source)) {
				if (forbidden.some((p) => matchesGoPkg(imp.path, p))) {
					add("GO_LAYER_DIRECTION", rel, imp.line, `${topPkg} package must not import "${imp.path}"`);
				}
			}
		}
	}

	// Rule 6: TEST_NAMING_HYGIENE
	const testFiles = files.filter(isTestFile);
	for (const rel of testFiles) {
		const base = path.posix.basename(rel);
		if (PROCESS_TEST_NAME_RE.test(base)) add("TEST_NAMING_HYGIENE", rel, 1, `Process/batch-named test file "${base}" is forbidden; name by long-term domain module`);
	}

	violations.sort((a, b) => a.file.localeCompare(b.file) || a.line - b.line || a.rule.localeCompare(b.rule));
	return {
		rootDir,
		stats: {
			totalFiles: files.length, tsCycleFiles: tsCycleFiles.length, playerFiles: playerFiles.length,
			tsSuppressionFiles: tsSuppressionFiles.length, goLayerFiles, goPrintFiles: goPrintFiles.length, testFiles: testFiles.length,
		},
		violations,
	};
}

function parseArgs(argv) {
	let rootDir = process.cwd();
	for (let i = 0; i < argv.length; i++) {
		if (argv[i] !== "--root") throw new Error(`Unknown argument: ${argv[i]}`);
		if (!argv[i + 1]) throw new Error("Missing value for --root");
		rootDir = path.resolve(argv[++i]);
	}
	return { rootDir };
}

function runCli() {
	let result;
	try {
		result = checkArchHygiene(parseArgs(process.argv.slice(2)).rootDir);
	} catch (err) {
		console.error(`ERROR: ${err instanceof Error ? err.message : String(err)}`);
		process.exitCode = 1;
		return;
	}
	if (result.violations.length > 0) {
		console.error(`FAIL: ${result.violations.length} architecture hygiene violation(s) found:`);
		for (const v of result.violations) console.error(`  - [${v.rule}] ${v.file}:${v.line} — ${v.message}`);
		process.exitCode = 1;
		return;
	}
	const s = result.stats;
	console.log(`PASS: architecture hygiene checks passed (files=${s.totalFiles}, tsCycle=${s.tsCycleFiles}, player=${s.playerFiles}, tsSuppress=${s.tsSuppressionFiles}, goLayer=${s.goLayerFiles}, goPrint=${s.goPrintFiles}, tests=${s.testFiles}, rules=6).`);
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) runCli();
