/**
 * GodKey Skill — omp 原生引擎级硬守卫扩展（由 `godkey_gate.py install-harness-hooks --harness omp` 生成）。
 *
 * 仅在检测到 `.godkey.json` 的正式项目（full / lite）中激活；非 GodKey 项目 0 干扰直接放行。
 * 能力对齐 Antigravity / Claude Code 守卫：
 * 1. 压缩恢复注入（session.compacting / session_compact / before_agent_start）与多次压缩换新会话止损提醒
 * 2. 写业务源码前硬校验已读 SKILL.md 与按角色配置的 guard.requiredStandards（edit / write / ast_edit / apply_patch）
 * 3. 子 Agent（task / before_subagent_spawn）自动注入角色协议头，盲审隔离方案，只读角色禁改码且禁派发可写 Worker
 * 4. 保护 .godkey.json / .omp / .agents / .claude / .git hooks 与外部 godkey-skill/scripts 防静默篡改
 * 5. 可选 guard.blockLeadSourceEdits 三态护栏 & guard.requireArchiveApproval 归档人工审批弹窗
 * 6. session_stop 主会话收尾自动执行 commit 门禁（支持单仓与 .godkey.json repos 多独立 Git 仓）
 */

import type { ExtensionAPI } from "@oh-my-pi/pi-coding-agent";
import { spawn, spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

export interface GodKeyGuardConfig {
	docRoot: string | null;
	scriptPath: string;
	pythonCmd: string;
	portable: boolean;
	lang: "zh" | "en";
}

// <GODKEY-CONFIG-START>
const GODKEY_GUARD_CONFIG: GodKeyGuardConfig = {
	docRoot: null,
	scriptPath: "",
	pythonCmd: "python",
	portable: true,
	lang: "zh",
};
// <GODKEY-CONFIG-END>

type SubagentRole = "worker" | "reviewer" | "explorer";

interface GuardSettings {
	requireSkillRead: boolean;
	injectSubagentProtocol: boolean;
	enforceCompactionRecovery: boolean;
	blockLeadSourceEdits: boolean | "orchestrator";
	requireArchiveApproval: boolean;
}

interface GodKeyProjectContext {
	projectRoot: string;
	docRoot: string;
	docRootRel: string;
	profile: "full" | "lite";
	changesDir: string;
	repos: Array<{ rel: string; abs: string }>;
	codePathHints: { db: string[]; ops: string[]; arch: string[] };
	guard: GuardSettings;
	activePackages: string[];
	orchestratorPackages: string[];
	leadOwnedPaths: Set<string>;
	standardsPaths: string[];
	requiredStandardsByRole: Record<string, Array<{ display: string; key: string }>>;
}

const CASE_INSENSITIVE_FS = process.platform === "win32" || process.platform === "darwin";

const DEFAULT_CODE_EXTS: Record<string, true> = {
	".py": true, ".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".mjs": true, ".cjs": true,
	".vue": true, ".svelte": true, ".go": true, ".rs": true, ".java": true, ".kt": true, ".kts": true,
	".cs": true, ".cpp": true, ".cc": true, ".c": true, ".h": true, ".hpp": true, ".rb": true,
	".php": true, ".swift": true, ".scala": true, ".sql": true, ".sh": true, ".ps1": true, ".bat": true,
};

const DOC_ONLY_EXTS: Record<string, true> = {
	".md": true, ".markdown": true, ".txt": true, ".rst": true, ".adoc": true,
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".svg": true, ".pdf": true,
};

const ROOT_DOC_STATIC_PREFIXES = [
	"01-产品介绍", "02-使用指南", "03-系统架构", "04-功能设计", "05-数据库", "06-开发规范", "07-部署运维", "08-资源文件",
	"01-项目说明.md", "02-架构与设计.md", "03-开发规范.md",
	"01-product", "02-user-guide", "03-architecture", "04-feature-design", "05-database", "06-standards", "07-deployment", "08-resources",
	"01-overview.md", "02-architecture-and-design.md", "03-standards.md",
];

const INTERNAL_NON_FILE_URI_RE =
	/^(?:proc|agent|out|cfg|mcp|history|session|git|issue|pr|ssh|skill|omp|local|vault|conflict|http|https|memory|artifact):\/\//i;

const WRITE_TOOLS: Record<string, true> = {
	edit: true,
	write: true,
	ast_edit: true,
	apply_patch: true,
};
const READONLY_BUILTIN_AGENTS: Record<string, true> = {
	scout: true, explore: true, explorer: true, plan: true,
	reviewer: true, "security-reviewer": true, advisor: true,
};
const EXPLORER_BUILTIN_AGENTS: Record<string, true> = {
	scout: true, explore: true, explorer: true, plan: true,
};
const REVIEWER_BUILTIN_AGENTS: Record<string, true> = {
	reviewer: true, "security-reviewer": true,
};
const SKIP_SUBAGENT_AGENTS: Record<string, true> = {
	browser: true, "image-generator": true,
};
const NON_EXEC_SHELL_CMDS: Record<string, true> = {
	echo: true, printf: true, cat: true, head: true, tail: true, grep: true, rg: true,
	egrep: true, fgrep: true, findstr: true, ls: true, dir: true, pwd: true, cd: true,
	set: true, export: true, true: true, false: true, test: true, "[": true, ":": true, rem: true,
};

const SUBAGENT_ROLE_TAG_RE = /\[GODKEY-SUBAGENT-ROLE:\s*(worker|reviewer|explorer)\s*\]/i;
const EXECUTION_MODE_RE = /^\s*<!--\s*godkey-execution-mode:\s*(orchestrator|single|auto)\s*-->\s*$/i;
const LEAD_OWNED_RE = /^\s*<!--\s*godkey-lead-owned:\s*(.+?)\s*-->\s*$/i;
const FENCE_OPEN_RE = /^ {0,3}(`{3,}|~{3,})(.*)$/;
const SKILL_MD_PATH_RE = /(?:^|\/)godkey[-_]?skill\/(?:(?:zh|en)\/)?skill\.md$/i;
const STANDARDS_DIR_RE = /(?:^|\/)06-(?:开发规范|standards)(?:\/|$)/i;
const LITE_STANDARDS_FILE_RE = /(?:^|\/)03-(?:开发规范|standards)\.md$/i;
const WIN_DRIVE_RE = /^[A-Za-z]:[\\/]/;
const HASHLINE_HEADER_RE = /^\[([^\[\]#\r\n]+?)#[0-9A-Fa-f]{4}\]\s*$/;
const APPLY_PATCH_FILE_RE = /^\*\*\*\s+(?:Update|Add|Delete)\s+File:\s*(.+?)\s*$/;
const APPLY_PATCH_MOVE_RE = /^\*\*\*\s+Move\s+to:\s*(.+?)\s*$/;
const HASHLINE_MV_RE = /^MV\s+(?:"([^"]+)"|'([^']+)'|(\S+))\s*$/;
const MAGIC_HEADER_RE = /^#\s+([^\s#][^\r\n]*?)\s*$/;
const PROMPT_DECLARED_ROLE_RE =
	/^\s*(?:[-*+]\s+)?(?:\*{1,2})?(?:角色|身份|role)(?:\*{1,2})?\s*[:：]\s*(.+)$/i;
const EXPLICIT_REVIEW_ASCII_RE = /(?<![a-z0-9])(?:blind[- ]?review(?:er)?|code[- ]?reviewer|reviewer|verifier|auditor)(?![a-z0-9])/i;
const EXPLICIT_REVIEW_ZH = ["盲审", "盲验", "盲审员", "审查员", "验收员"];
const EXPLORER_ASCII_RE = /(?<![a-z0-9])(?:scout|explor(?:er|ation|ing|e)|recon|researcher|read[- ]?only\s+plan)(?![a-z0-9])/i;
const EXPLORER_ZH = ["摸底", "探索", "调研", "侦察"];
const WORKER_ASCII_RE = /(?<![a-z0-9])(?:worker|coder|developer|engineer|implementer|builder|fixer)(?![a-z0-9])/i;
const WORKER_ZH = ["施工员", "施工者", "工程师", "开发者", "开发员", "研发", "施工"];
const READONLY_MARKER_RE = /(?:只读|严禁修改|禁止改|代码(?:已)?冻结|(?<![a-z0-9])(?:read[- ]?only|no[- ]?edit|code[- ]?frozen|do\s+not\s+(?:edit|modify))(?![a-z0-9]))/i;
const PY_INTERP_RE = /^py(?:thon\d*(?:\.\d+)*)?(?:\.exe)?$/i;
const INLINE_ARCHIVE_RE = /\bgodkey_gate(?:\.py)?\b[\s\S]{0,200}\barchive\b/i;

function normPosix(p: string): string {
	return p.replaceAll("\\", "/").trim();
}

function safeRealpath(p: string): string {
	try {
		return fs.realpathSync.native ? fs.realpathSync.native(p) : fs.realpathSync(p);
	} catch {
		return path.resolve(p);
	}
}

function pathKey(p: string): string {
	const posix = normPosix(safeRealpath(p)).replace(/\/+$/, "");
	return CASE_INSENSITIVE_FS ? posix.toLowerCase() : posix;
}

function isWithin(child: string, parent: string): boolean {
	const c = pathKey(child);
	const p = pathKey(parent);
	return c === p || c.startsWith(`${p}/`);
}

function relativePosix(child: string, parent: string): string | null {
	const cRes = safeRealpath(child);
	const pRes = safeRealpath(parent);
	if (!isWithin(cRes, pRes)) return null;
	const rel = normPosix(path.relative(pRes, cRes));
	return rel === "" ? "." : rel;
}

function expandHomeAndEnv(raw: string): string {
	const trimmed = raw.trim();
	if (!trimmed) return "";
	const home = os.homedir();
	if (trimmed === "~") return home;
	if (trimmed.startsWith("~/") || trimmed.startsWith("~\\")) {
		return path.join(home, trimmed.slice(2));
	}
	if (trimmed.startsWith("$HOME/") || trimmed.startsWith("${HOME}/")) {
		const rest = trimmed.startsWith("${HOME}/") ? trimmed.slice(8) : trimmed.slice(6);
		return path.join(home, rest);
	}
	if (/^%USERPROFILE%[\\/]/i.test(trimmed)) {
		return path.join(home, trimmed.slice(14));
	}
	return trimmed;
}

function resolveGateScriptPath(projectRoot: string, cfg: GodKeyGuardConfig): string | null {
	const envOverride = (process.env.GODKEY_GATE_SCRIPT || "").trim();
	const candidates: string[] = [];
	if (envOverride) candidates.push(expandHomeAndEnv(envOverride));
	if (cfg.scriptPath.trim()) {
		const expanded = expandHomeAndEnv(cfg.scriptPath);
		candidates.push(path.isAbsolute(expanded) ? expanded : path.resolve(projectRoot, expanded));
	}
	const home = os.homedir();
	candidates.push(
		path.join(home, ".agents", "skills", "godkey-skill", "scripts", "godkey_gate.py"),
		path.join(home, ".claude", "skills", "godkey-skill", "scripts", "godkey_gate.py"),
		path.join(home, ".codex", "skills", "godkey-skill", "scripts", "godkey_gate.py"),
	);
	for (const cand of candidates) {
		try {
			if (cand && fs.statSync(cand).isFile()) return path.resolve(cand);
		} catch {
			// continue
		}
	}
	return null;
}

let cachedPythonCmd: { bin: string; prefixArgs: string[] } | null = null;

function resolvePythonCommand(cfg: GodKeyGuardConfig): { bin: string; prefixArgs: string[] } {
	if (cachedPythonCmd) return cachedPythonCmd;
	const probes: Array<{ bin: string; prefixArgs: string[] }> = [];
	if (!cfg.portable && cfg.pythonCmd && cfg.pythonCmd !== "python") {
		probes.push({ bin: cfg.pythonCmd, prefixArgs: [] });
	}
	probes.push(
		{ bin: "python3", prefixArgs: [] },
		{ bin: "python", prefixArgs: [] },
		{ bin: "py", prefixArgs: ["-3"] },
	);
	for (const probe of probes) {
		try {
			const res = spawnSync(
				probe.bin,
				[...probe.prefixArgs, "-c", "import sys; sys.exit(0 if sys.version_info >= (3, 8) else 1)"],
				{ encoding: "utf-8", timeout: 5000, windowsHide: true },
			);
			if (res.status === 0) {
				cachedPythonCmd = probe;
				return probe;
			}
		} catch {
			// continue
		}
	}
	cachedPythonCmd = { bin: cfg.pythonCmd || "python", prefixArgs: [] };
	return cachedPythonCmd;
}

function parseJsonFile(filePath: string): Record<string, unknown> | null {
	try {
		const parsed = JSON.parse(fs.readFileSync(filePath, "utf-8"));
		return parsed && typeof parsed === "object" && !Array.isArray(parsed)
			? (parsed as Record<string, unknown>)
			: null;
	} catch {
		return null;
	}
}

function findDocRootInDir(dir: string, explicitDocRoot: string | null): string | null {
	if (explicitDocRoot) {
		const cand = path.resolve(dir, explicitDocRoot);
		if (isWithin(cand, dir) && fs.existsSync(path.join(cand, ".godkey.json"))) {
			return cand;
		}
		return null;
	}
	for (const name of ["doc", "docs"]) {
		const cand = path.join(dir, name);
		if (fs.existsSync(path.join(cand, ".godkey.json"))) return cand;
	}
	try {
		const suffixDocs = fs
			.readdirSync(dir, { withFileTypes: true })
			.filter(e => e.isDirectory() && e.name.toLowerCase().endsWith("_doc"))
			.map(e => path.join(dir, e.name))
			.sort();
		for (const cand of suffixDocs) {
			if (fs.existsSync(path.join(cand, ".godkey.json"))) return cand;
		}
	} catch {
		// ignore
	}
	if (fs.existsSync(path.join(dir, ".godkey.json"))) return dir;
	return null;
}

function expandSimpleGlob(root: string, pattern: string): string[] {
	const clean = normPosix(pattern).replace(/\/+$/, "");
	if (!clean || clean === ".") return [root];
	if (!/[*?[\]]/.test(clean)) {
		const target = path.resolve(root, clean);
		return fs.existsSync(target) ? [target] : [];
	}
	const segs = clean.split("/").filter(Boolean);
	let current = [root];
	for (const seg of segs) {
		const next: string[] = [];
		const re = new RegExp(
			"^" +
				seg
					.replace(/[.+^${}()|[\]\\]/g, "\\$&")
					.replace(/\*/g, "[^/]*")
					.replace(/\?/g, "[^/]") +
				"$",
			CASE_INSENSITIVE_FS ? "i" : "",
		);
		for (const dir of current) {
			try {
				for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
					if (!ent.isDirectory()) continue;
					if (re.test(ent.name)) next.push(path.join(dir, ent.name));
				}
			} catch {
				// ignore
			}
		}
		current = next;
		if (!current.length) break;
	}
	return current.sort();
}

function discoverMultiRepos(
	projectRoot: string,
	rawRepos: unknown,
	docRoot: string,
): Array<{ rel: string; abs: string }> {
	if (!Array.isArray(rawRepos) || rawRepos.length === 0) return [];
	const seen = new Map<string, { rel: string; abs: string }>();
	const addCandidate = (cand: string) => {
		if (!isWithin(cand, projectRoot)) return;
		try {
			if (!fs.statSync(cand).isDirectory()) return;
			if (!fs.existsSync(path.join(cand, ".git"))) return;
			const rel = relativePosix(cand, projectRoot);
			if (!rel) return;
			const key = CASE_INSENSITIVE_FS ? rel.toLowerCase() : rel;
			if (!seen.has(key)) seen.set(key, { rel, abs: safeRealpath(cand) });
		} catch {
			// ignore
		}
	};

	for (const item of rawRepos) {
		if (typeof item !== "string" || !item.trim()) continue;
		const cleaned = normPosix(item).replace(/\/+$/, "") || ".";
		if (cleaned.startsWith("/") || WIN_DRIVE_RE.test(cleaned) || cleaned.split("/").includes("..")) continue;
		if (cleaned === ".") {
			addCandidate(projectRoot);
		} else {
			for (const cand of expandSimpleGlob(projectRoot, cleaned)) {
				addCandidate(cand);
			}
		}
	}

	if (isWithin(docRoot, projectRoot) && fs.existsSync(path.join(docRoot, ".git"))) {
		const docRel = relativePosix(docRoot, projectRoot);
		if (docRel) {
			const docKey = CASE_INSENSITIVE_FS ? docRel.toLowerCase() : docRel;
			let covered = false;
			for (const k of seen.keys()) {
				if (k === "." || k === docKey || docKey.startsWith(`${k}/`)) {
					covered = true;
					break;
				}
			}
			if (!covered) seen.set(docKey, { rel: docRel, abs: safeRealpath(docRoot) });
		}
	}

	return [...seen.values()].sort((a, b) => a.rel.localeCompare(b.rel));
}

function stripFencedCodeLines(content: string): string[] {
	const out: string[] = [];
	let fenceChar = "";
	let fenceLen = 0;
	for (const line of content.split(/\r?\n/)) {
		const m = FENCE_OPEN_RE.exec(line);
		if (fenceChar) {
			if (m && m[1][0] === fenceChar && m[1].length >= fenceLen && !m[2].trim()) {
				fenceChar = "";
				fenceLen = 0;
			}
			continue;
		}
		if (m) {
			const marker = m[1];
			if (marker[0] === "`" && m[2].includes("`")) {
				out.push(line);
				continue;
			}
			fenceChar = marker[0];
			fenceLen = marker.length;
			continue;
		}
		out.push(line);
	}
	return out;
}

function parseRequiredStandards(
	rawReq: unknown,
	projectRoot: string,
	docRoot: string,
): Record<string, Array<{ display: string; key: string }>> {
	const result: Record<string, Array<{ display: string; key: string }>> = {};
	if (!rawReq) return result;
	let byRoleRaw: Record<string, string[]> = {};
	if (Array.isArray(rawReq)) {
		byRoleRaw = { always: rawReq.filter((x): x is string => typeof x === "string" && x.trim().length > 0) };
	} else if (typeof rawReq === "object") {
		for (const role of ["always", "lead", "worker", "reviewer", "explorer"]) {
			const arr = (rawReq as Record<string, unknown>)[role];
			if (Array.isArray(arr)) {
				byRoleRaw[role] = arr.filter((x): x is string => typeof x === "string" && x.trim().length > 0);
			}
		}
	}
	const always = byRoleRaw.always || [];
	for (const role of ["lead", "worker", "reviewer", "explorer"]) {
		const merged = [...always, ...(byRoleRaw[role] || [])];
		const items: Array<{ display: string; key: string }> = [];
		const seen = new Set<string>();
		for (const rawItem of merged) {
			const cleaned = normPosix(rawItem).replace(/^\.\//, "");
			if (!cleaned || cleaned.startsWith("/") || WIN_DRIVE_RE.test(cleaned) || cleaned.split("/").includes("..")) {
				continue;
			}
			let resolved: string | null = null;
			const docCand = path.resolve(docRoot, cleaned);
			if (isWithin(docCand, docRoot) && fs.existsSync(docCand) && fs.statSync(docCand).isFile()) {
				resolved = docCand;
			} else {
				const projCand = path.resolve(projectRoot, cleaned);
				if (isWithin(projCand, projectRoot) && fs.existsSync(projCand) && fs.statSync(projCand).isFile()) {
					resolved = projCand;
				}
			}
			if (!resolved) continue;
			const key = pathKey(resolved);
			if (seen.has(key)) continue;
			seen.add(key);
			items.push({ display: relativePosix(resolved, projectRoot) || cleaned, key });
		}
		if (items.length > 0) result[role] = items;
	}
	return result;
}

function discoverProjectContext(cwd: string, cfg: GodKeyGuardConfig): GodKeyProjectContext | null {
	let projectRoot: string | null = null;
	let docRoot: string | null = null;

	// Pass 1: walk up stopping at .git
	let cur = path.resolve(cwd);
	let stoppedAtGit: string | null = null;
	for (let i = 0; i < 24; i++) {
		const foundDoc = findDocRootInDir(cur, cfg.docRoot);
		if (foundDoc) {
			projectRoot = cur;
			docRoot = foundDoc;
			break;
		}
		if (fs.existsSync(path.join(cur, ".git"))) {
			stoppedAtGit = cur;
			break;
		}
		const parent = path.dirname(cur);
		if (parent === cur) break;
		cur = parent;
	}

	// Pass 2: if stopped at a sub-repo .git with no .godkey.json, probe up to 4 ancestor levels for a multi-repo workspace covering cwd
	if (!projectRoot && stoppedAtGit) {
		let anc = path.dirname(stoppedAtGit);
		for (let i = 0; i < 4; i++) {
			if (!anc || anc === stoppedAtGit) break;
			const candDoc = findDocRootInDir(anc, cfg.docRoot);
			if (candDoc) {
				const rawCfg = parseJsonFile(path.join(candDoc, ".godkey.json"));
				if (rawCfg && Array.isArray(rawCfg.repos) && rawCfg.repos.length > 0) {
					const repos = discoverMultiRepos(anc, rawCfg.repos, candDoc);
					if (repos.some(r => isWithin(cwd, r.abs)) || isWithin(cwd, candDoc)) {
						projectRoot = anc;
						docRoot = candDoc;
						break;
					}
				}
			}
			const next = path.dirname(anc);
			if (next === anc) break;
			anc = next;
		}
	}

	if (!projectRoot || !docRoot) return null;
	const rawCfg = parseJsonFile(path.join(docRoot, ".godkey.json"));
	if (!rawCfg) return null;

	const profile = rawCfg.profile === "lite" ? "lite" : "full";
	const defaultChangesDir =
		profile === "lite"
			? fs.existsSync(path.join(docRoot, "04-changes")) ? "04-changes" : "04-迭代变更"
			: fs.existsSync(path.join(docRoot, "09-changes")) ? "09-changes" : "09-迭代变更";
	const changesDir = typeof rawCfg.changesDir === "string" && rawCfg.changesDir.trim()
		? rawCfg.changesDir.trim()
		: defaultChangesDir;

	const rawGuard = (rawCfg.guard && typeof rawCfg.guard === "object" ? rawCfg.guard : {}) as Record<string, unknown>;
	const rawBle = rawGuard.blockLeadSourceEdits;
	const guard: GuardSettings = {
		requireSkillRead: rawGuard.requireSkillRead !== false,
		injectSubagentProtocol: rawGuard.injectSubagentProtocol !== false,
		enforceCompactionRecovery: rawGuard.enforceCompactionRecovery !== false,
		blockLeadSourceEdits: rawBle === true || rawBle === "orchestrator" ? rawBle : false,
		requireArchiveApproval: rawGuard.requireArchiveApproval === true,
	};

	const rawHints = (rawCfg.codePathHints && typeof rawCfg.codePathHints === "object"
		? rawCfg.codePathHints
		: {}) as Record<string, unknown>;
	const docRootRel = relativePosix(docRoot, projectRoot) || ".";
	const repos = discoverMultiRepos(projectRoot, rawCfg.repos, docRoot);

	const activePackages: string[] = [];
	const orchestratorPackages: string[] = [];
	const leadOwnedPaths = new Set<string>();
	const changesRoot = path.join(docRoot, changesDir);
	for (const activeName of ["02-进行中", "02-active"]) {
		const activeDir = path.join(changesRoot, activeName);
		if (!fs.existsSync(activeDir) || !fs.statSync(activeDir).isDirectory()) continue;
		for (const ent of fs.readdirSync(activeDir, { withFileTypes: true }).sort((a, b) => a.name.localeCompare(b.name))) {
			if (!ent.isDirectory() || ent.name.startsWith(".")) continue;
			const pkgAbs = path.join(activeDir, ent.name);
			activePackages.push(pkgAbs);
			const planFile = fs.existsSync(path.join(pkgAbs, "01-方案.md"))
				? path.join(pkgAbs, "01-方案.md")
				: fs.existsSync(path.join(pkgAbs, "01-plan.md"))
					? path.join(pkgAbs, "01-plan.md")
					: null;
			if (planFile) {
				try {
					for (const line of stripFencedCodeLines(fs.readFileSync(planFile, "utf-8"))) {
						const mExec = EXECUTION_MODE_RE.exec(line);
						if (mExec && mExec[1].toLowerCase() === "orchestrator") {
							orchestratorPackages.push(ent.name);
						}
						const mOwn = LEAD_OWNED_RE.exec(line);
						if (mOwn) {
							for (const tok of mOwn[1].split(",")) {
								const p = normPosix(tok).replace(/^\.\//, "").toLowerCase();
								if (p) leadOwnedPaths.add(p);
							}
						}
					}
				} catch {
					// ignore
				}
			}
		}
	}

	const standardsPaths: string[] = [];
	for (const relStd of ["06-开发规范", "06-standards", "03-开发规范.md", "03-standards.md"]) {
		const absStd = path.join(docRoot, relStd);
		if (fs.existsSync(absStd)) {
			const rel = relativePosix(absStd, projectRoot);
			if (rel) standardsPaths.push(rel);
		}
	}

	return {
		projectRoot,
		docRoot,
		docRootRel,
		profile,
		changesDir,
		repos,
		codePathHints: {
			db: Array.isArray(rawHints.db) ? rawHints.db.filter((x): x is string => typeof x === "string" && x.trim().length > 0) : [],
			ops: Array.isArray(rawHints.ops) ? rawHints.ops.filter((x): x is string => typeof x === "string" && x.trim().length > 0) : [],
			arch: Array.isArray(rawHints.arch) ? rawHints.arch.filter((x): x is string => typeof x === "string" && x.trim().length > 0) : [],
		},
		guard,
		activePackages,
		orchestratorPackages,
		leadOwnedPaths,
		standardsPaths,
		requiredStandardsByRole: parseRequiredStandards(rawGuard.requiredStandards, projectRoot, docRoot),
	};
}

function stripReadSelector(rawPath: string): { cleanPath: string; isGodkeySkillUri: boolean } {
	let s = rawPath.trim();
	const hashMatch = /^\[([^\[\]#]+?)#[0-9A-Fa-f]{4}\]$/.exec(s);
	if (hashMatch) s = hashMatch[1].trim();

	if (/^skill:\/\//i.test(s)) {
		const rest = s.slice("skill://".length).split("?")[0].split("#")[0].replace(/\/+$/, "");
		const noSel = rest.replace(/:(?:raw|\d[\d,+\-]*|-\d+)(?::(?:raw|\d[\d,+\-]*|-\d+))*$/i, "");
		const parts = noSel.split("/").filter(Boolean);
		const isGodkeySkillUri =
			(parts.length === 1 && /^godkey[-_]?skill$/i.test(parts[0])) ||
			(parts.length === 2 && /^godkey[-_]?skill$/i.test(parts[0]) && /^skill\.md$/i.test(parts[1])) ||
			(parts.length === 2 && /^godkey[-_]?skill$/i.test(parts[1])) ||
			(parts.length === 3 && /^godkey[-_]?skill$/i.test(parts[1]) && /^skill\.md$/i.test(parts[2]));
		return { cleanPath: s, isGodkeySkillUri };
	}

	const drivePrefix = WIN_DRIVE_RE.test(s) ? s.slice(0, 2) : "";
	let rest = drivePrefix ? s.slice(2) : s;
	rest = rest.replace(/:(?:raw|\d[\d,+\-]*|-\d+)(?::(?:raw|\d[\d,+\-]*|-\d+))*$/i, "");
	return { cleanPath: drivePrefix + rest, isGodkeySkillUri: false };
}

function extractWriteTargets(toolName: string, input: Record<string, unknown>): string[] {
	const targets: string[] = [];
	const pushClean = (raw: unknown) => {
		if (typeof raw !== "string") return;
		let s = raw.trim();
		if (!s || INTERNAL_NON_FILE_URI_RE.test(s)) return;
		const hashMatch = /^\[([^\[\]#]+?)#[0-9A-Fa-f]{4}\]$/.exec(s);
		if (hashMatch) s = hashMatch[1].trim();
		const drive = WIN_DRIVE_RE.test(s) ? s.slice(0, 2) : "";
		const rest = drive ? s.slice(2) : s;
		const colonIdx = rest.indexOf(":");
		const filePart = colonIdx >= 0 ? drive + rest.slice(0, colonIdx) : s;
		if (filePart && !INTERNAL_NON_FILE_URI_RE.test(filePart)) {
			targets.push(filePart);
		}
	};

	const tlow = toolName.toLowerCase();
	if (tlow === "write") {
		pushClean(input.path ?? input.file_path);
		return targets;
	}
	if (tlow === "ast_edit") {
		if (Array.isArray(input.paths)) {
			for (const p of input.paths) pushClean(p);
		}
		pushClean(input.path);
		return targets;
	}
	if (tlow === "edit" || tlow === "apply_patch") {
		pushClean(input.path ?? input.file_path);
		if (Array.isArray(input.paths)) {
			for (const p of input.paths) pushClean(p);
		}
		const body = typeof input.input === "string"
			? input.input
			: typeof input.patch === "string"
				? input.patch
				: "";
		if (body) {
			let inFence = false;
			for (const line of body.split(/\r?\n/)) {
				const trimmed = line.trim();
				if (trimmed.startsWith("```") || trimmed.startsWith("~~~")) {
					inFence = !inFence;
					continue;
				}
				const mHash = HASHLINE_HEADER_RE.exec(trimmed);
				if (mHash) {
					pushClean(mHash[1]);
					continue;
				}
				const mPatch = APPLY_PATCH_FILE_RE.exec(trimmed);
				if (mPatch) {
					pushClean(mPatch[1]);
					continue;
				}
				const mMove = APPLY_PATCH_MOVE_RE.exec(trimmed);
				if (mMove) {
					pushClean(mMove[1]);
					continue;
				}
				const mMv = HASHLINE_MV_RE.exec(trimmed);
				if (mMv) {
					pushClean(mMv[1] || mMv[2] || mMv[3]);
					continue;
				}
				if (!inFence && targets.length === 0) {
					const mMagic = MAGIC_HEADER_RE.exec(trimmed);
					if (mMagic && (mMagic[1].includes("/") || mMagic[1].includes("\\") || /\.[a-z0-9]{1,8}$/i.test(mMagic[1]))) {
						pushClean(mMagic[1]);
					}
				}
			}
		}
	}
	return [...new Set(targets)];
}

function isProtectedGuardConfig(
	absTarget: string,
	relPosix: string | null,
	ctx: GodKeyProjectContext,
	skillRoot: string | null,
): boolean {
	const rKey = pathKey(absTarget);
	if (rKey === pathKey(path.join(ctx.docRoot, ".godkey.json"))) return true;

	if (relPosix) {
		const low = relPosix.toLowerCase();
		if (
			low === ".agents/hooks.json" ||
			low === ".claude/settings.json" ||
			low === ".claude/settings.local.json" ||
			low === ".gemini/hooks.json" ||
			low === ".omp/settings.json" ||
			low === ".omp/config.yml" ||
			low === ".omp/config.yaml" ||
			low === ".omp/extensions/godkey-guard.ts" ||
			low === ".omp/extensions/godkey-guard.js" ||
			low === ".git" ||
			low === ".git/config" ||
			low === ".git/config.worktree" ||
			low.startsWith(".git/hooks/") ||
			low.startsWith(".omp/hooks/") ||
			(low.startsWith(".gemini/") && path.posix.basename(low) === "hooks.json") ||
			path.posix.basename(low) === ".godkey.json"
		) {
			return true;
		}
	}
	if (path.basename(absTarget).toLowerCase() === ".godkey.json") return true;

	for (const repo of ctx.repos) {
		const gitDir = path.join(repo.abs, ".git");
		if (
			rKey === pathKey(gitDir) ||
			rKey === pathKey(path.join(gitDir, "config")) ||
			rKey === pathKey(path.join(gitDir, "config.worktree")) ||
			isWithin(absTarget, path.join(gitDir, "hooks"))
		) {
			return true;
		}
	}

	const home = os.homedir();
	const globalProtected = [
		path.join(home, ".agents", "hooks.json"),
		path.join(home, ".claude", "settings.json"),
		path.join(home, ".claude", "settings.local.json"),
		path.join(home, ".omp", "agent", "extensions", "godkey-guard.ts"),
		path.join(home, ".omp", "agent", "extensions", "godkey-guard.js"),
		path.join(home, ".omp", "agent", "config.yml"),
		path.join(home, ".omp", "agent", "settings.json"),
		path.join(home, ".gitconfig"),
	];
	for (const gp of globalProtected) {
		if (rKey === pathKey(gp)) return true;
	}
	if (isWithin(absTarget, path.join(home, ".omp", "agent", "hooks"))) return true;
	if (isWithin(absTarget, path.join(home, ".gemini")) && path.basename(absTarget).toLowerCase() === "hooks.json") {
		return true;
	}

	if (skillRoot) {
		const scriptsDir = path.join(skillRoot, "scripts");
		if (!isWithin(scriptsDir, ctx.projectRoot) && isWithin(absTarget, scriptsDir)) {
			return true;
		}
	}
	return false;
}

function matchesCodeHints(relPosix: string, hints: { db: string[]; ops: string[]; arch: string[] }): boolean {
	const low = relPosix.toLowerCase();
	const parts = low.split("/").filter(Boolean);
	const fname = parts[parts.length - 1] || "";
	for (const group of [hints.db, hints.ops, hints.arch]) {
		for (const rawH of group) {
			const hl = rawH.toLowerCase().trim();
			if (!hl) continue;
			const globRe = new RegExp(
				"^" + hl.replace(/[.+^${}()|[\]\\]/g, "\\$&").replace(/\*/g, ".*").replace(/\?/g, ".") + "$",
			);
			if (hl.includes("/")) {
				if (globRe.test(low) || low.includes(hl)) return true;
			} else if (/[*?[\]]/.test(hl)) {
				if (globRe.test(fname) || parts.some(p => globRe.test(p))) return true;
			} else if (parts.includes(hl) || fname === hl) {
				return true;
			}
		}
	}
	return false;
}

function isBusinessSourceTarget(relPosix: string | null, ctx: GodKeyProjectContext): boolean {
	if (!relPosix) return false;
	const low = relPosix.toLowerCase();
	const ext = path.extname(low);
	if (Object.hasOwn(DOC_ONLY_EXTS, ext)) return false;

	if (ctx.docRootRel === ".") {
		if (low === ctx.changesDir.toLowerCase() || low.startsWith(`${ctx.changesDir.toLowerCase()}/`)) return false;
		if (ROOT_DOC_STATIC_PREFIXES.some(pref => {
			const pl = pref.toLowerCase();
			return low === pl || low.startsWith(`${pl}/`);
		})) {
			return false;
		}
	} else {
		const dLow = ctx.docRootRel.toLowerCase();
		if (low === dLow || low.startsWith(`${dLow}/`)) return false;
	}

	if (Object.hasOwn(DEFAULT_CODE_EXTS, ext)) return true;
	return matchesCodeHints(relPosix, ctx.codePathHints);
}

function classifySubagentRole(agentName: string, taskName: string, prompt: string): SubagentRole {
	const aLow = agentName.trim().toLowerCase();
	if (Object.hasOwn(EXPLORER_BUILTIN_AGENTS, aLow)) return "explorer";
	if (Object.hasOwn(REVIEWER_BUILTIN_AGENTS, aLow)) return "reviewer";

	const tagMatch = SUBAGENT_ROLE_TAG_RE.exec(prompt);
	if (tagMatch) return tagMatch[1].toLowerCase() as SubagentRole;

	const nonEmptyLines = prompt.split(/\r?\n/).map(l => l.trim()).filter(Boolean);
	for (const line of nonEmptyLines.slice(0, 3)) {
		const mRole = PROMPT_DECLARED_ROLE_RE.exec(line);
		if (mRole) {
			const phrase = mRole[1];
			if (EXPLICIT_REVIEW_ASCII_RE.test(phrase) || EXPLICIT_REVIEW_ZH.some(k => phrase.includes(k))) return "reviewer";
			if (EXPLORER_ASCII_RE.test(phrase) || EXPLORER_ZH.some(k => phrase.includes(k))) return "explorer";
			if (WORKER_ASCII_RE.test(phrase) || WORKER_ZH.some(k => phrase.includes(k))) return "worker";
		}
	}

	const headerBlob = `${taskName}\n${nonEmptyLines.slice(0, 2).join("\n")}`;
	if (EXPLICIT_REVIEW_ASCII_RE.test(headerBlob) || EXPLICIT_REVIEW_ZH.some(k => headerBlob.includes(k))) {
		return "reviewer";
	}
	if (
		(EXPLORER_ASCII_RE.test(headerBlob) || EXPLORER_ZH.some(k => headerBlob.includes(k))) &&
		READONLY_MARKER_RE.test(prompt.slice(0, 400))
	) {
		return "explorer";
	}
	return "worker";
}

function splitShellSegments(cmd: string): string[] {
	const segs: string[] = [];
	const cur: string[] = [];
	let inSingle = false;
	let inDouble = false;
	const n = cmd.length;
	for (let i = 0; i < n; i++) {
		const ch = cmd[i];
		if (inSingle) {
			cur.push(ch);
			if (ch === "'") inSingle = false;
			continue;
		}
		if (inDouble) {
			if (ch === "\\" && i + 1 < n && cmd[i + 1] === '"') {
				const tail = cmd.slice(i + 2);
				if (!/^\s*(?:$|&&|\|\||[;|\r\n])/.test(tail)) {
					cur.push(ch, '"');
					i++;
					continue;
				}
			}
			cur.push(ch);
			if (ch === '"') inDouble = false;
			continue;
		}
		if (ch === "'") {
			inSingle = true;
			cur.push(ch);
		} else if (ch === '"') {
			inDouble = true;
			cur.push(ch);
		} else if (ch === ";" || ch === "\n" || ch === "\r") {
			const s = cur.join("").trim();
			if (s) segs.push(s);
			cur.length = 0;
		} else if ((ch === "&" && cmd[i + 1] === "&") || (ch === "|" && cmd[i + 1] === "|")) {
			const s = cur.join("").trim();
			if (s) segs.push(s);
			cur.length = 0;
			i++;
		} else if (ch === "|") {
			const s = cur.join("").trim();
			if (s) segs.push(s);
			cur.length = 0;
		} else {
			cur.push(ch);
		}
	}
	const tail = cur.join("").trim();
	if (tail) segs.push(tail);
	return segs;
}

function tokenizeSegment(seg: string): string[] {
	const tokens: string[] = [];
	const cur: string[] = [];
	let inSingle = false;
	let inDouble = false;
	for (let i = 0; i < seg.length; i++) {
		const ch = seg[i];
		if (inSingle) {
			if (ch === "'") inSingle = false;
			else cur.push(ch);
		} else if (inDouble) {
			if (ch === '"') inDouble = false;
			else if (ch === "\\" && i + 1 < seg.length && seg[i + 1] === '"') {
				cur.push('"');
				i++;
			} else {
				cur.push(ch);
			}
		} else if (ch === "'") {
			inSingle = true;
		} else if (ch === '"') {
			inDouble = true;
		} else if (/\s/.test(ch)) {
			if (cur.length > 0) {
				tokens.push(cur.join(""));
				cur.length = 0;
			}
		} else {
			cur.push(ch);
		}
	}
	if (cur.length > 0) tokens.push(cur.join(""));
	return tokens;
}

function isGodkeyArchiveCommand(cmd: string): boolean {
	if (!cmd.trim()) return false;
	const gateVars = new Set<string>();
	const archiveVars = new Set<string>();

	const segments = splitShellSegments(cmd.replace(/(?:\\|`)\r?\n/g, " "));
	const subMatches = [...cmd.matchAll(/\$\(([^)]+)\)/g), ...cmd.matchAll(/`([^`]+)`/g)];
	for (const m of subMatches) {
		segments.push(...splitShellSegments(m[1]));
	}

	for (const seg of segments) {
		const tokens = tokenizeSegment(seg);
		if (!tokens.length) continue;
		const firstBase = normPosix(tokens[0]).split("/").pop()?.toLowerCase() || "";

		const varMatch = /^(?:(?:export|set|local)\s+)?\$?([A-Za-z_][A-Za-z0-9_]*)=(.+)$/i.exec(seg.trim());
		if (varMatch) {
			const vName = varMatch[1].toLowerCase();
			const vVal = varMatch[2].trim().replace(/^["']|["']$/g, "").toLowerCase();
			if (vVal.endsWith("godkey_gate.py")) gateVars.add(vName);
			if (vVal === "archive") archiveVars.add(vName);
			continue;
		}
		if (Object.hasOwn(NON_EXEC_SHELL_CMDS, firstBase)) continue;

		if (PY_INTERP_RE.test(firstBase)) {
			const cIdx = tokens.findIndex(t => t === "-c");
			if (cIdx >= 0 && cIdx + 1 < tokens.length && INLINE_ARCHIVE_RE.test(tokens[cIdx + 1])) {
				return true;
			}
		}

		let gateIdx = -1;
		for (let i = 0; i < tokens.length; i++) {
			const low = normPosix(tokens[i]).toLowerCase();
			const base = low.split("/").pop() || "";
			const varRef = /^\$\{?([A-Za-z_][A-Za-z0-9_]*)\}?$|^%([A-Za-z_][A-Za-z0-9_]*)%$/.exec(tokens[i]);
			const refName = (varRef?.[1] || varRef?.[2] || "").toLowerCase();
			if (base === "godkey_gate.py" || (refName && gateVars.has(refName))) {
				gateIdx = i;
				break;
			}
		}
		if (gateIdx >= 0) {
			for (let j = gateIdx + 1; j < tokens.length; j++) {
				const t = tokens[j];
				const varRef = /^\$\{?([A-Za-z_][A-Za-z0-9_]*)\}?$|^%([A-Za-z_][A-Za-z0-9_]*)%$/.exec(t);
				const refName = (varRef?.[1] || varRef?.[2] || "").toLowerCase();
				if (t.toLowerCase() === "archive" || (refName && archiveVars.has(refName))) {
					return true;
				}
			}
		}
	}
	return false;
}

function repoHasUncommittedChanges(repoDir: string): boolean {
	try {
		const res = spawnSync("git", ["-C", repoDir, "-c", "core.quotepath=false", "status", "--porcelain"], {
			encoding: "utf-8",
			timeout: 10_000,
			windowsHide: true,
		});
		return res.status === 0 && Boolean((res.stdout || "").trim());
	} catch {
		return false;
	}
}

function runGateCommitCheck(
	ctx: GodKeyProjectContext,
	scriptPath: string,
	cfg: GodKeyGuardConfig,
): Promise<{ ok: boolean; output: string }> {
	const py = resolvePythonCommand(cfg);
	const args = [
		...py.prefixArgs,
		scriptPath,
		"check-sync",
		"--mode",
		"commit",
		"--project-root",
		ctx.projectRoot,
	];
	if (ctx.docRootRel && ctx.docRootRel !== ".") {
		args.push("--doc-root", ctx.docRootRel);
	}
	const { promise, resolve } = Promise.withResolvers<{ ok: boolean; output: string }>();
	let stdout = "";
	let stderr = "";
	let settled = false;
	const child = spawn(py.bin, args, {
		cwd: ctx.projectRoot,
		windowsHide: true,
		env: { ...process.env, PYTHONIOENCODING: "utf-8", NO_COLOR: "1" },
	});
	const timer = setTimeout(() => {
		if (!settled) {
			settled = true;
			try {
				child.kill();
			} catch {
				// ignore
			}
			resolve({ ok: true, output: "" });
		}
	}, 55_000);
	child.stdout?.on("data", chunk => {
		stdout += String(chunk);
	});
	child.stderr?.on("data", chunk => {
		stderr += String(chunk);
	});
	child.on("error", () => {
		if (!settled) {
			settled = true;
			clearTimeout(timer);
			resolve({ ok: true, output: "" });
		}
	});
	child.on("close", code => {
		if (!settled) {
			settled = true;
			clearTimeout(timer);
			const combined = [stderr.trim(), stdout.trim()].filter(Boolean).join("\n");
			resolve({ ok: code === 0, output: combined });
		}
	});
	return promise;
}

function standardsDisplayForRole(role: string, ctx: GodKeyProjectContext, isZh: boolean): string {
	const req = ctx.requiredStandardsByRole[role];
	if (req && req.length > 0) return req.map(r => r.display).join(isZh ? "、" : ", ");
	if (ctx.standardsPaths.length > 0) return ctx.standardsPaths.join(isZh ? "、" : ", ");
	return isZh ? "项目核心编码与测试规范" : "project core coding & testing standards";
}

function buildSubagentProtocolHeader(
	role: SubagentRole,
	skillMdPath: string | null,
	ctx: GodKeyProjectContext,
	isZh: boolean,
): string {
	const skillRef = skillMdPath ? `\`skill://godkey-skill\`（\`${normPosix(skillMdPath)}\`）` : "`skill://godkey-skill`";
	const skillRefEn = skillMdPath ? `\`skill://godkey-skill\` (\`${normPosix(skillMdPath)}\`)` : "`skill://godkey-skill`";
	const stdStr = standardsDisplayForRole(role, ctx, isZh);

	let activePlanLine = "";
	if (role === "worker" && ctx.activePackages.length === 1) {
		const pkg = ctx.activePackages[0];
		const pZh = path.join(pkg, "01-方案.md");
		const pEn = path.join(pkg, "01-plan.md");
		const planAbs = fs.existsSync(pZh) ? pZh : fs.existsSync(pEn) ? pEn : null;
		const planRel = planAbs ? relativePosix(planAbs, ctx.projectRoot) : null;
		if (planRel) {
			activePlanLine = isZh ? `\n- 当前活跃方案：\`${planRel}\`` : `\n- Active plan: \`${planRel}\``;
		}
	}

	if (isZh) {
		if (role === "reviewer") {
			return [
				"[GODKEY-SUBAGENT-ROLE: reviewer]",
				"【GodKey 独立盲审硬协议（omp 引擎自动注入）】",
				`- 动手前必须先用 read 通读项目必读规范（${stdStr}），仅基于真实 git diff 与完整源码审查，严禁读取施工过程讨论或妥协借口；`,
				"- 物理只读：严禁修改任何业务、测试或文档文件，严禁边测边打补丁；严禁派发可写 Worker 子 Agent；",
				"- 仅 P0/P1（及验证复现的自身实现缺陷）阻断放行并给 BLOCK；汇报强制先列残余缺陷与未覆盖盲区、后列通过项。",
			].join("\n");
		}
		if (role === "explorer") {
			return [
				"[GODKEY-SUBAGENT-ROLE: explorer]",
				"【GodKey 只读摸底硬协议（omp 引擎自动注入）】",
				`- 摸底前先对齐项目必读规范（${stdStr}），按 显式规范 > 框架真实约束 > 合法既有范式 标尺区分合规范式与历史破窗；`,
				"- 物理只读：严禁修改任何文件、严禁下架构结论，每条结论必附精确 文件:行号 证据。",
			].join("\n");
		}
		return [
			"[GODKEY-SUBAGENT-ROLE: worker]",
			"【GodKey 施工子 Agent 硬协议（omp 引擎自动注入）】",
			`- 写第一行代码前必须先亲自用 read 逐篇通读：${skillRef} 与项目必读规范（${stdStr}）${activePlanLine}`,
			"- 严禁照抄历史破窗、严禁把原型结构直接搬入生产、严禁看报错样本硬凑词表/特例正则补丁、严禁伪拆分与测试作弊；",
			"- 若发现派单方案本身违背显式规范或覆盖不了真实根因，必须立即停机拒写并携条款证据上报总包重设计；",
			"- 严禁修改守卫/门禁配置文件，严禁越权调用 `godkey_gate.py new/move/archive`。",
		].join("\n");
	}

	if (role === "reviewer") {
		return [
			"[GODKEY-SUBAGENT-ROLE: reviewer]",
			"[GodKey Independent Blind Reviewer Mandate (auto-injected by omp)]",
			`- Read required project standards (${stdStr}) before reviewing; inspect ONLY real git diff & full source files without implementation rationales;`,
			"- Strictly read-only: NEVER modify any source, test, or doc file, NEVER patch mid-test, and NEVER spawn writable worker subagents;",
			"- Only P0/P1 (and any reproduced own-implementation defects) block with BLOCK; list defects & blind spots FIRST before passing items.",
		].join("\n");
	}
	if (role === "explorer") {
		return [
			"[GODKEY-SUBAGENT-ROLE: explorer]",
			"[GodKey Read-Only Explorer Mandate (auto-injected by omp)]",
			`- Align with required project standards (${stdStr}) under Explicit Standards > Real Framework Constraints > Compliant Idioms;`,
			"- Strictly read-only: NEVER modify files or finalize architecture decisions; cite exact file:line evidence.",
		].join("\n");
	}
	return [
		"[GODKEY-SUBAGENT-ROLE: worker]",
		"[GodKey Coding Worker Mandate (auto-injected by omp)]",
		`- Before writing a single line of code, read ${skillRefEn} and required project standards (${stdStr}) with the read tool${activePlanLine}`,
		"- NEVER copy broken legacy patterns, NEVER lift prototype/experiment layouts into production, NEVER add sample-overfit patches, fake splits, or test cheats;",
		"- If the assigned plan violates explicit standards or misses the root cause, STOP immediately and escalate with clause evidence;",
		"- NEVER modify guard/gate configs or run `godkey_gate.py new/move/archive`.",
	].join("\n");
}

function buildCompactionRecoveryMessage(
	skillMdPath: string | null,
	ctx: GodKeyProjectContext,
	role: SubagentRole | null,
	compactionCount: number,
	isZh: boolean,
): string {
	const skillRef = skillMdPath ? `\`skill://godkey-skill\`（\`${normPosix(skillMdPath)}\`）` : "`skill://godkey-skill`";
	const roleKey = role || "lead";
	const stdStr = standardsDisplayForRole(roleKey, ctx, isZh);
	const pkgList = ctx.activePackages.map(p => relativePosix(p, ctx.projectRoot) || p);
	const pkgLine =
		role === "reviewer"
			? ""
			: pkgList.length > 0
				? isZh
					? `\n- 活跃功能包：${pkgList.map(p => `\`${p}\``).join("、")}（请重读 \`01-方案.md\` 与 \`02-进展.md\`）`
					: `\n- Active packages: ${pkgList.map(p => `\`${p}\``).join(", ")} (re-read \`01-plan.md\` & \`02-progress.md\`)`
				: "";
	const stopLossLine =
		compactionCount >= 2
			? isZh
				? `\n- ⚠️ 压缩止损警报：当前会话已累计压缩 ${compactionCount} 次！严禁因上下文疲劳降级缺陷或带未清零缺陷抢跑 \`archive\`；请尽快收口或停在 \`02-进行中/\` 建议用户切新会话接力。`
				: `\n- WARNING (Compaction stop-loss): ${compactionCount} compactions in this session! NEVER downgrade defects or rush \`archive\` under context fatigue; hand off cleanly in \`02-active/\` and start a fresh session.`
			: "";

	if (isZh) {
		return [
			`【GodKey 压缩恢复硬指令（第 ${Math.max(compactionCount, 1)} 次压缩）】`,
			`- 继续修改业务源码前，必须先用 \`read\` 重新通读 ${skillRef} 与项目必读规范（${stdStr}）。${pkgLine}${stopLossLine}`,
		].join("\n");
	}
	return [
		`[GodKey Compaction Recovery Mandate (compaction #${Math.max(compactionCount, 1)})]`,
		`- Before editing business source files, re-read ${skillMdPath ? `\`skill://godkey-skill\` (\`${normPosix(skillMdPath)}\`)` : "`skill://godkey-skill`"} and required standards (${stdStr}) using \`read\`.${pkgLine}${stopLossLine}`,
	].join("\n");
}

export function createGodKeyGuard(overrideConfig?: Partial<GodKeyGuardConfig>) {
	const cfg: GodKeyGuardConfig = { ...GODKEY_GUARD_CONFIG, ...(overrideConfig || {}) };
	const isZh = cfg.lang !== "en";

	return function godkeyGuard(pi: ExtensionAPI): void {
		// Strictly per-session state inside factory closure (safe across parent & subagent sessions)
		let hasReadSkill = false;
		let hasReadAnyStandard = false;
		const readFileKeys = new Set<string>();
		let hasWrittenOrDispatchedWorker = false;
		let compactionCount = 0;
		let pendingCompactionRecovery = false;
		let detectedSubagentRole: SubagentRole | null = null;
		let stopBlockCount = 0;
		let disabledForSession = false;

		const currentExtKey = (() => {
			try {
				const selfPath = (import.meta as { path?: string; filename?: string }).path
					|| (import.meta as { filename?: string }).filename
					|| "";
				return selfPath ? pathKey(selfPath) : "";
			} catch {
				return "";
			}
		})();
		const isGlobalExtensionCopy = currentExtKey
			? isWithin(currentExtKey, path.join(os.homedir(), ".omp"))
			: false;

		const shouldSkipForContext = (projectCtx: GodKeyProjectContext): boolean => {
			if (disabledForSession) return true;
			const envDisable = (process.env.GODKEY_GUARD_DISABLE || "").trim().toLowerCase();
			if (envDisable === "1" || envDisable === "true" || envDisable === "yes") return true;
			// If loaded from ~/.omp/... AND project has its own .omp/extensions/godkey-guard.{ts,js}, yield to project copy
			if (isGlobalExtensionCopy) {
				for (const extFile of ["godkey-guard.ts", "godkey-guard.js"]) {
					const projExt = path.join(projectCtx.projectRoot, ".omp", "extensions", extFile);
					if (fs.existsSync(projExt) && pathKey(projExt) !== currentExtKey) {
						return true;
					}
				}
			}
			return false;
		};

		const resetReadState = () => {
			hasReadSkill = false;
			hasReadAnyStandard = false;
			readFileKeys.clear();
		};

		const resetAllState = () => {
			resetReadState();
			hasWrittenOrDispatchedWorker = false;
			compactionCount = 0;
			pendingCompactionRecovery = false;
			detectedSubagentRole = null;
			stopBlockCount = 0;
		};

		const resolveSubagentRole = (ctx: { agent?: { kind?: string; id?: string; name?: string } }): SubagentRole | null => {
			if (ctx.agent?.kind !== "sub") return null;
			if (detectedSubagentRole) return detectedSubagentRole;
			const aName = (ctx.agent.name || ctx.agent.id || "").toLowerCase();
			if (Object.hasOwn(EXPLORER_BUILTIN_AGENTS, aName) || aName === "advisor") return "explorer";
			if (Object.hasOwn(REVIEWER_BUILTIN_AGENTS, aName)) return "reviewer";
			return "worker";
		};

		const recordReadTarget = (rawPath: string, cwd: string, projectCtx: GodKeyProjectContext, skillRoot: string | null) => {
			const { cleanPath, isGodkeySkillUri } = stripReadSelector(rawPath);
			if (isGodkeySkillUri) {
				hasReadSkill = true;
				return;
			}
			if (!cleanPath || INTERNAL_NON_FILE_URI_RE.test(cleanPath)) return;
			const abs = path.isAbsolute(cleanPath) ? path.resolve(cleanPath) : path.resolve(cwd, cleanPath);
			const key = pathKey(abs);
			readFileKeys.add(key);

			const posixAbs = normPosix(abs);
			if (SKILL_MD_PATH_RE.test(posixAbs)) {
				hasReadSkill = true;
			} else if (skillRoot && key === pathKey(path.join(skillRoot, "SKILL.md"))) {
				hasReadSkill = true;
			}

			if (STANDARDS_DIR_RE.test(posixAbs) || LITE_STANDARDS_FILE_RE.test(posixAbs)) {
				hasReadAnyStandard = true;
			} else if (isWithin(abs, projectCtx.docRoot)) {
				const relDoc = relativePosix(abs, projectCtx.docRoot) || "";
				if (STANDARDS_DIR_RE.test(relDoc) || LITE_STANDARDS_FILE_RE.test(relDoc)) {
					hasReadAnyStandard = true;
				}
			}
		};

		const hydrateFromBranch = (ctx: { cwd: string; agent?: { kind?: string; id?: string; name?: string }; sessionManager?: { getBranch?: () => unknown[] } }) => {
			resetAllState();
			const projectCtx = discoverProjectContext(ctx.cwd, cfg);
			if (!projectCtx) return;
			const scriptPath = resolveGateScriptPath(projectCtx.projectRoot, cfg);
			const skillRoot = scriptPath ? path.dirname(path.dirname(scriptPath)) : null;

			const branch = ctx.sessionManager?.getBranch?.();
			if (!Array.isArray(branch)) return;

			let lastCompactIdx = -1;
			for (let i = 0; i < branch.length; i++) {
				const entry = branch[i] as Record<string, unknown> | null;
				if (entry && entry.type === "compaction") {
					compactionCount += 1;
					lastCompactIdx = i;
				}
			}

			const failedCallIds = new Set<string>();
			const slice = branch.slice(lastCompactIdx + 1);
			for (const rawEntry of slice) {
				const entry = rawEntry as Record<string, unknown> | null;
				if (!entry || entry.type !== "message") continue;
				const msg = entry.message as Record<string, unknown> | undefined;
				if (msg?.role === "toolResult" && msg.isError === true && typeof msg.toolCallId === "string") {
					failedCallIds.add(msg.toolCallId);
				}
			}

			for (const rawEntry of slice) {
				const entry = rawEntry as Record<string, unknown> | null;
				if (!entry || entry.type !== "message") continue;
				const msg = entry.message as Record<string, unknown> | undefined;
				if (msg?.role !== "assistant" || !Array.isArray(msg.content)) continue;
				for (const part of msg.content as Array<Record<string, unknown>>) {
					if (part?.type !== "toolCall") continue;
					const callId = typeof part.id === "string" ? part.id : "";
					if (callId && failedCallIds.has(callId)) continue;
					const name = typeof part.name === "string" ? part.name.toLowerCase() : "";
					const args = (part.arguments && typeof part.arguments === "object" ? part.arguments : {}) as Record<string, unknown>;
					if (name === "read" && typeof args.path === "string") {
						recordReadTarget(args.path, ctx.cwd, projectCtx, skillRoot);
					} else if (Object.hasOwn(WRITE_TOOLS, name)) {
						hasWrittenOrDispatchedWorker = true;
					}
				}
			}

			if (ctx.agent?.kind === "sub") {
				for (const rawEntry of branch) {
					const entry = rawEntry as Record<string, unknown> | null;
					if (!entry || entry.type !== "message") continue;
					const msg = entry.message as Record<string, unknown> | undefined;
					if (msg?.role !== "user") continue;
					const text = typeof msg.content === "string"
						? msg.content
						: Array.isArray(msg.content)
							? (msg.content as Array<Record<string, unknown>>)
									.filter(b => b?.type === "text" && typeof b.text === "string")
									.map(b => String(b.text))
									.join("\n")
							: "";
					const m = SUBAGENT_ROLE_TAG_RE.exec(text);
					if (m) detectedSubagentRole = m[1].toLowerCase() as SubagentRole;
					break;
				}
			}
		};

		pi.on("session_start", async (_event, ctx) => {
			hydrateFromBranch(ctx);
		});

		pi.on("session_switch", async (_event, ctx) => {
			hydrateFromBranch(ctx);
		});

		pi.on("session_branch", async (_event, ctx) => {
			hydrateFromBranch(ctx);
		});

		pi.on("session_tree", async (_event, ctx) => {
			hydrateFromBranch(ctx);
		});

		pi.on("session_clear", async () => {
			resetReadState();
			hasWrittenOrDispatchedWorker = false;
			pendingCompactionRecovery = false;
			stopBlockCount = 0;
		});

		pi.on("session.compacting", async (_event, ctx) => {
			const projectCtx = discoverProjectContext(ctx.cwd, cfg);
			if (!projectCtx || shouldSkipForContext(projectCtx) || !projectCtx.guard.enforceCompactionRecovery) return;
			const scriptPath = resolveGateScriptPath(projectCtx.projectRoot, cfg);
			const skillMdPath = scriptPath ? path.join(path.dirname(path.dirname(scriptPath)), "SKILL.md") : null;
			const role = resolveSubagentRole(ctx);
			return { context: [buildCompactionRecoveryMessage(skillMdPath, projectCtx, role, compactionCount + 1, isZh)] };
		});

		pi.on("session_compact", async (_event, ctx) => {
			compactionCount += 1;
			resetReadState();
			pendingCompactionRecovery = true;
			const projectCtx = discoverProjectContext(ctx.cwd, cfg);
			if (projectCtx && !shouldSkipForContext(projectCtx) && projectCtx.guard.enforceCompactionRecovery && compactionCount >= 2 && ctx.hasUI) {
				ctx.ui.notify(
					isZh
						? `GodKey 压缩止损提醒：当前会话已压缩 ${compactionCount} 次，建议收口后切新会话，严禁带未清零缺陷抢跑归档。`
						: `GodKey stop-loss: ${compactionCount} compactions in this session; wrap up cleanly or switch to a fresh session rather than rushing archive.`,
					"warning",
				);
			}
		});

		pi.on("before_agent_start", async (event, ctx) => {
			stopBlockCount = 0;
			const promptText = typeof event?.prompt === "string" ? event.prompt : "";
			if (ctx.agent?.kind === "sub" && promptText && !detectedSubagentRole) {
				const m = SUBAGENT_ROLE_TAG_RE.exec(promptText);
				if (m) {
					detectedSubagentRole = m[1].toLowerCase() as SubagentRole;
				} else {
					const aName = ctx.agent.name || "";
					detectedSubagentRole = classifySubagentRole(aName, aName, promptText);
				}
			}
			if (event?.reason === "revive") return;

			if (!pendingCompactionRecovery) return;
			const projectCtx = discoverProjectContext(ctx.cwd, cfg);
			if (!projectCtx || shouldSkipForContext(projectCtx) || !projectCtx.guard.enforceCompactionRecovery) {
				pendingCompactionRecovery = false;
				return;
			}
			const role = resolveSubagentRole(ctx);
			const roleKey = role || "lead";
			const reqList = projectCtx.requiredStandardsByRole[roleKey] || [];
			const missingReq = reqList.filter(r => !readFileKeys.has(r.key));
			const alreadyReread =
				role === "reviewer" || role === "explorer"
					? reqList.length > 0 ? missingReq.length === 0 : hasReadAnyStandard
					: hasReadSkill && (reqList.length > 0 ? missingReq.length === 0 : true);

			pendingCompactionRecovery = false;
			if (alreadyReread) return;

			const scriptPath = resolveGateScriptPath(projectCtx.projectRoot, cfg);
			const skillMdPath = scriptPath ? path.join(path.dirname(path.dirname(scriptPath)), "SKILL.md") : null;
			return {
				message: {
					customType: "godkey-compaction-recovery",
					content: buildCompactionRecoveryMessage(skillMdPath, projectCtx, role, compactionCount, isZh),
					display: false,
					attribution: "agent",
				},
			};
		});

		pi.on("tool_result", async (event, ctx) => {
			if (event.isError) return;
			const projectCtx = discoverProjectContext(ctx.cwd, cfg);
			if (!projectCtx || shouldSkipForContext(projectCtx)) return;
			const tlow = String(event.toolName || "").toLowerCase();
			const input = (event.input && typeof event.input === "object" ? event.input : {}) as Record<string, unknown>;
			if (tlow === "read" && typeof input.path === "string") {
				const scriptPath = resolveGateScriptPath(projectCtx.projectRoot, cfg);
				const skillRoot = scriptPath ? path.dirname(path.dirname(scriptPath)) : null;
				recordReadTarget(input.path, ctx.cwd, projectCtx, skillRoot);
			} else if (Object.hasOwn(WRITE_TOOLS, tlow)) {
				hasWrittenOrDispatchedWorker = true;
			}
		});

		pi.on("before_subagent_spawn", async (event, ctx) => {
			const projectCtx = discoverProjectContext(ctx.cwd, cfg);
			if (!projectCtx || shouldSkipForContext(projectCtx)) return;
			const currentRole = resolveSubagentRole(ctx);
			const childAgent = String(event?.agent || "").toLowerCase();
			if (Object.hasOwn(SKIP_SUBAGENT_AGENTS, childAgent)) return;
			const childReadonly = Object.hasOwn(READONLY_BUILTIN_AGENTS, childAgent);
			if ((currentRole === "reviewer" || currentRole === "explorer") && !childReadonly) {
				return {
					block: true,
					reason: isZh
						? `【GodKey 硬门禁】当前子 Agent 角色为只读（${currentRole}），严禁派发可写施工子 Agent 绕过只读与代码冻结限制！`
						: `[GodKey Hard Gate] Read-only subagent (${currentRole}) is forbidden from spawning a writable coding subagent.`,
				};
			}
			if (currentRole === null && !childReadonly) {
				hasWrittenOrDispatchedWorker = true;
			}
		});

		pi.on("tool_call", async (event, ctx) => {
			const projectCtx = discoverProjectContext(ctx.cwd, cfg);
			if (!projectCtx || shouldSkipForContext(projectCtx)) return;

			const tlow = String(event.toolName || "").toLowerCase();
			const input = (event.input && typeof event.input === "object" ? event.input : {}) as Record<string, unknown>;
			const scriptPath = resolveGateScriptPath(projectCtx.projectRoot, cfg);
			const skillRoot = scriptPath ? path.dirname(path.dirname(scriptPath)) : null;
			const skillMdPath = skillRoot ? path.join(skillRoot, "SKILL.md") : null;
			const effectiveRole = resolveSubagentRole(ctx);

			// 1. Shell / eval tool: guard `godkey_gate.py archive`
			if (tlow === "bash" || tlow === "eval") {
				const rawText = tlow === "bash"
					? (typeof input.command === "string" ? input.command : "")
					: (typeof input.code === "string" ? input.code : "");
				const hitsArchive = tlow === "bash"
					? isGodkeyArchiveCommand(rawText)
					: (isGodkeyArchiveCommand(rawText) || INLINE_ARCHIVE_RE.test(rawText));
				if (hitsArchive) {
					if (effectiveRole !== null) {
						return {
							block: true,
							reason: isZh
								? `【GodKey 硬门禁】子 Agent（${effectiveRole}）严禁越权执行 \`godkey_gate.py archive\` 归档功能包！`
								: `[GodKey Hard Gate] Subagent (${effectiveRole}) is forbidden from running \`godkey_gate.py archive\`.`,
						};
					}
					if (projectCtx.guard.requireArchiveApproval) {
						const askMsg = isZh
							? "当前项目已开启 guard.requireArchiveApproval，确认实测与盲验缺陷已全部清零并允许执行 `godkey_gate.py archive`？"
							: "guard.requireArchiveApproval is enabled. Confirm all test/blind-review defects are resolved and approve `godkey_gate.py archive`?";
						if (!ctx.hasUI) {
							return {
								block: true,
								reason: isZh
									? "【GodKey 归档人工审批】无交互 UI 环境无法完成人工确认，已阻断 `godkey_gate.py archive`。"
									: "[GodKey Archive Approval] Blocked `godkey_gate.py archive` in non-interactive headless mode.",
							};
						}
						const approved = await ctx.ui.confirm(
							isZh ? "GodKey 归档人工审批" : "GodKey Archive Approval",
							askMsg,
						);
						if (!approved) {
							return {
								block: true,
								reason: isZh
									? "【GodKey 归档人工审批】用户拒绝本次 `godkey_gate.py archive` 执行。"
									: "[GodKey Archive Approval] User denied `godkey_gate.py archive`.",
							};
						}
					}
				}
				return;
			}

			// 2. Subagent dispatch (`task`): anti-escalation + protocol header injection
			if (tlow === "task") {
				const isBatch = Array.isArray(input.tasks);
				const items: Array<Record<string, unknown>> = isBatch
					? (input.tasks as Array<Record<string, unknown>>)
					: [input];

				let modified = false;
				const patchedItems: Array<Record<string, unknown>> = [];
				for (const origItem of items) {
					const item = { ...origItem };
					const agentName = typeof item.agent === "string" ? item.agent : "";
					if (Object.hasOwn(SKIP_SUBAGENT_AGENTS, agentName.toLowerCase())) {
						patchedItems.push(item);
						continue;
					}
					const taskName = typeof item.name === "string" ? item.name : "";
					const usesSteps = Array.isArray(item.steps) && item.steps.length > 0;
					const firstText = usesSteps
						? String((item.steps as unknown[])[0] ?? "")
						: typeof item.task === "string"
							? item.task
							: "";
					const childRole = classifySubagentRole(agentName, taskName, firstText);

					if ((effectiveRole === "reviewer" || effectiveRole === "explorer") && childRole === "worker") {
						return {
							block: true,
							reason: isZh
								? `【GodKey 硬门禁】当前子 Agent 角色为只读（${effectiveRole}），严禁通过 \`task\` 派发可写施工子 Agent 绕过只读限制！`
								: `[GodKey Hard Gate] Read-only subagent (${effectiveRole}) cannot dispatch writable coding subagents via \`task\`.`,
						};
					}
					if (effectiveRole === null && childRole === "worker") {
						hasWrittenOrDispatchedWorker = true;
					}
					if (projectCtx.guard.injectSubagentProtocol && firstText && !SUBAGENT_ROLE_TAG_RE.test(firstText)) {
						const header = buildSubagentProtocolHeader(childRole, skillMdPath, projectCtx, isZh);
						if (usesSteps) {
							const newSteps = [...(item.steps as unknown[])];
							newSteps[0] = `${header}\n\n${firstText}`;
							item.steps = newSteps;
						} else {
							item.task = `${header}\n\n${firstText}`;
						}
						modified = true;
					}
					patchedItems.push(item);
				}

				if (modified) {
					return {
						input: isBatch ? { ...input, tasks: patchedItems } : patchedItems[0],
					};
				}
				return;
			}

			// 3. Write tools (`edit` / `write` / `ast_edit` / `apply_patch`)
			if (!Object.hasOwn(WRITE_TOOLS, tlow)) return;
			const rawTargets = extractWriteTargets(tlow, input);
			if (rawTargets.length === 0) return;

			for (const rawTarget of rawTargets) {
				const absTarget = path.isAbsolute(rawTarget) ? path.resolve(rawTarget) : path.resolve(ctx.cwd, rawTarget);
				const relPosix = relativePosix(absTarget, projectCtx.projectRoot);
				const displayTarget = relPosix || rawTarget;

				// Check A: Readonly subagents cannot modify any file
				if (effectiveRole === "reviewer" || effectiveRole === "explorer") {
					return {
						block: true,
						reason: isZh
							? `【GodKey 硬门禁】当前子 Agent 角色为只读（${effectiveRole}），严禁修改任何文件（\`${displayTarget}\`）或边测边打补丁！请仅输出证据与问题清单交回总包。`
							: `[GodKey Hard Gate] Read-only subagent (${effectiveRole}) cannot modify \`${displayTarget}\`. Return findings only.`,
					};
				}

				// Check A2: Protected guard/gate/hook configs
				if (isProtectedGuardConfig(absTarget, relPosix, projectCtx, skillRoot)) {
					if (effectiveRole !== null) {
						return {
							block: true,
							reason: isZh
								? `【GodKey 硬门禁】子 Agent（${effectiveRole}）严禁修改门禁/守卫配置文件 \`${displayTarget}\`！`
								: `[GodKey Hard Gate] Subagent (${effectiveRole}) cannot edit protected guard/gate config \`${displayTarget}\`.`,
						};
					}
					if (!ctx.hasUI) {
						return {
							block: true,
							reason: isZh
								? `【GodKey 守卫保护】无交互 UI 环境禁止自动修改受保护配置文件 \`${displayTarget}\`。`
								: `[GodKey Guard Protection] Cannot modify protected config \`${displayTarget}\` without interactive user confirmation.`,
						};
					}
					const confirmed = await ctx.ui.confirm(
						isZh ? "GodKey 守卫保护" : "GodKey Guard Protection",
						isZh
							? `修改门禁/Hook 配置文件 \`${displayTarget}\` 须经人工确认，是否允许？`
							: `Editing protected gate/hook config \`${displayTarget}\` requires explicit approval. Allow?`,
					);
					if (!confirmed) {
						return {
							block: true,
							reason: isZh
								? `【GodKey 守卫保护】用户拒绝修改受保护配置文件 \`${displayTarget}\`。`
								: `[GodKey Guard Protection] User denied edit to protected config \`${displayTarget}\`.`,
						};
					}
					continue;
				}

				// Non-business doc files pass freely
				if (!isBusinessSourceTarget(relPosix, projectCtx)) continue;

				// Check B: Require reading SKILL.md + role requiredStandards before editing business source
				if (projectCtx.guard.requireSkillRead) {
					const roleKey = effectiveRole || "lead";
					const reqList = projectCtx.requiredStandardsByRole[roleKey] || [];
					const missingStd = reqList.filter(r => !readFileKeys.has(r.key)).map(r => r.display);
					const skillLabel = skillMdPath ? `\`skill://godkey-skill\`（\`${normPosix(skillMdPath)}\`）` : "`skill://godkey-skill`";

					if (effectiveRole === "worker") {
						const missing: string[] = [];
						if (!hasReadSkill) missing.push(skillLabel);
						if (missingStd.length > 0) {
							missing.push(isZh ? `必读项目规范（${missingStd.join("、")}）` : `required standards (${missingStd.join(", ")})`);
						} else if (reqList.length === 0 && projectCtx.standardsPaths.length > 0 && !hasReadAnyStandard) {
							missing.push(isZh ? `项目规范（${projectCtx.standardsPaths.join("、")}）` : `project standards (${projectCtx.standardsPaths.join(", ")})`);
						}
						if (missing.length > 0) {
							return {
								block: true,
								reason: isZh
									? `【GodKey 硬门禁】施工子 Agent（Worker）写代码前必须先亲自用 \`read\` 逐篇通读 ${missing.join(" 与 ")}，严禁漏读规范直接修改 \`${displayTarget}\`。`
									: `[GodKey Hard Gate] Coding worker must read ${missing.join(" and ")} via \`read\` before editing \`${displayTarget}\`.`,
							};
						}
					} else {
						if (!hasReadSkill) {
							const stdTail = missingStd.length > 0
								? isZh ? ` 及必读规范（${missingStd.join("、")}）` : ` and required standards (${missingStd.join(", ")})`
								: "";
							if (compactionCount > 0) {
								return {
									block: true,
									reason: isZh
										? `【GodKey 硬门禁】检测到上下文压缩后尚未重读 GodKey Skill！禁止直接修改源码 \`${displayTarget}\`。请先用 \`read\` 重读 ${skillLabel}${stdTail} 与活跃功能包 \`01-方案.md\` / \`02-进展.md\`。`
										: `[GodKey Hard Gate] Compaction detected without re-reading GodKey Skill! Re-read ${skillLabel}${stdTail} and active \`01-plan.md\` / \`02-progress.md\` before editing \`${displayTarget}\`.`,
								};
							}
							return {
								block: true,
								reason: isZh
									? `【GodKey 硬门禁】当前正式项目已接入 \`.godkey.json\`，但本会话尚未读取 GodKey Skill！禁止跳过流程直接修改源码 \`${displayTarget}\`。请先用 \`read\` 读取 ${skillLabel}${stdTail} 并执行 \`godkey_gate.py audit\`。`
									: `[GodKey Hard Gate] This project uses \`.godkey.json\`, but GodKey Skill has not been read yet. Read ${skillLabel}${stdTail} and run \`godkey_gate.py audit\` before editing \`${displayTarget}\`.`,
							};
						}
						if (missingStd.length > 0) {
							return {
								block: true,
								reason: isZh
									? `【GodKey 硬门禁】当前项目 \`.godkey.json\` 配置了必读规范清单，尚漏读：${missingStd.join("、")}。请先用 \`read\` 逐篇读齐后再修改 \`${displayTarget}\`。`
									: `[GodKey Hard Gate] Missing required project standards from \`.godkey.json\`: ${missingStd.join(", ")}. Read all of them via \`read\` before editing \`${displayTarget}\`.`,
							};
						}
					}
				}

				// Check C: Lead hands-off guardrail (opt-in via guard.blockLeadSourceEdits: "orchestrator" | true)
				if (effectiveRole === null && relPosix) {
					const ble = projectCtx.guard.blockLeadSourceEdits;
					const enforceLeadLock =
						ble === true || (ble === "orchestrator" && projectCtx.orchestratorPackages.length > 0);
					if (enforceLeadLock && !projectCtx.leadOwnedPaths.has(relPosix.toLowerCase())) {
						const pkgNote =
							projectCtx.orchestratorPackages.length > 0
								? isZh
									? `（活跃编排包：${projectCtx.orchestratorPackages.join("、")}）`
									: ` (orchestrated package: ${projectCtx.orchestratorPackages.join(", ")})`
								: " (.godkey.json guard.blockLeadSourceEdits=true)";
						return {
							block: true,
							reason: isZh
								? `【GodKey 编排硬门禁】当前已启用总包禁改源码守卫${pkgNote}，总包会话禁止亲自修改业务源码 \`${relPosix}\`！请通过 \`task\` 派发隔离上下文 Worker 施工（共享合并入口须在 \`01-方案.md\` 独立行声明 \`<!-- godkey-lead-owned: 路径 -->\`）。`
								: `[GodKey Orchestrator Gate] Lead source-edit lock is active${pkgNote}; Lead cannot directly edit \`${relPosix}\`. Dispatch a coding Worker via \`task\` (or declare \`<!-- godkey-lead-owned: path -->\` in \`01-plan.md\`).`,
						};
					}
				}
			}
		});

		pi.on("session_stop", async (event, ctx) => {
			if (ctx.agent?.kind === "sub") return;
			if (event?.stop_hook_active) return;
			if (stopBlockCount >= 3) return;
			if (!hasWrittenOrDispatchedWorker) return;

			const projectCtx = discoverProjectContext(ctx.cwd, cfg);
			if (!projectCtx || shouldSkipForContext(projectCtx)) return;
			const isDirty = projectCtx.repos.length > 0
				? projectCtx.repos.some(r => repoHasUncommittedChanges(r.abs))
				: repoHasUncommittedChanges(projectCtx.projectRoot);
			if (!isDirty) return;

			const scriptPath = resolveGateScriptPath(projectCtx.projectRoot, cfg);
			if (!scriptPath) return;

			const res = await runGateCommitCheck(projectCtx, scriptPath, cfg);
			if (res.ok) return;

			stopBlockCount += 1;
			const snippet = res.output.slice(0, 1800);
			return {
				decision: "block",
				reason: isZh
					? `【GodKey Stop 门禁拦截】检测到未通过 commit 门禁（请同步进展/文档或修复质量门禁后再结束）：\n${snippet}`
					: `[GodKey Stop Gate] Commit gate failed (update progress/docs or fix quality gates before finishing):\n${snippet}`,
			};
		});

		if (typeof pi.registerCommand === "function") {
			try {
				pi.registerCommand("godkey-guard", {
					description: isZh
						? "查看或临时开关 GodKey 硬守卫状态（status | on | off）"
						: "Inspect or toggle GodKey Guard for this session (status | on | off)",
					handler: async (args, ctx) => {
						const sub = String(args || "").trim().toLowerCase();
						if (sub === "off" || sub === "disable") {
							disabledForSession = true;
							ctx.ui.notify(
								isZh
									? "GodKey Guard 已在当前会话临时关闭（/godkey-guard on 可重新开启）"
									: "GodKey Guard disabled for this session (/godkey-guard on to re-enable)",
								"warning",
							);
							return;
						}
						if (sub === "on" || sub === "enable") {
							disabledForSession = false;
							hydrateFromBranch(ctx);
							ctx.ui.notify(
								isZh ? "GodKey Guard 已重新开启" : "GodKey Guard re-enabled",
								"info",
							);
							return;
						}
						const projectCtx = discoverProjectContext(ctx.cwd, cfg);
						const scriptPath = projectCtx ? resolveGateScriptPath(projectCtx.projectRoot, cfg) : null;
						const envDisabled = ["1", "true", "yes"].includes((process.env.GODKEY_GUARD_DISABLE || "").trim().toLowerCase());
						const statusLabel = disabledForSession
							? "OFF (session)"
							: envDisabled
								? "OFF (env GODKEY_GUARD_DISABLE)"
								: "ON";
						const lines: string[] = [
							`GodKey Guard: ${statusLabel}`,
							`${isZh ? "门禁脚本" : "Gate Script"}: ${scriptPath ?? (isZh ? "未找到" : "not found")}`,
						];
						if (!projectCtx) {
							lines.push(
								isZh
									? `当前目录 (${ctx.cwd}) 未检测到 GodKey 项目（0 干扰放行）`
									: `No GodKey project detected at ${ctx.cwd} (pass-through)`,
							);
						} else {
							const role = resolveSubagentRole(ctx);
							const roleKey = role || "lead";
							const reqList = projectCtx.requiredStandardsByRole[roleKey] || [];
							const missing = reqList.filter(r => !readFileKeys.has(r.key)).map(r => r.display);
							const repoSummary = projectCtx.repos.length > 0
								? `${projectCtx.repos.length} (${projectCtx.repos.slice(0, 5).map(r => r.rel).join(", ")}${projectCtx.repos.length > 5 ? "..." : ""})`
								: (isZh ? "单仓" : "single-repo");
							lines.push(
								`${isZh ? "模式" : "Mode"}: ${projectCtx.profile} | ${isZh ? "根目录" : "Root"}: ${projectCtx.projectRoot}`,
								`${isZh ? "文档目录" : "Doc Root"}: ${projectCtx.docRoot} | ${isZh ? "仓库拓扑" : "Repos"}: ${repoSummary}`,
								`${isZh ? "角色" : "Role"}: ${role ?? "main(lead)"} | SKILL.md: ${hasReadSkill ? "OK" : "NO"} | ${isZh ? "本窗口写码" : "Edits"}: ${hasWrittenOrDispatchedWorker ? "YES" : "NO"}`,
								`${isZh ? "累计压缩" : "Compactions"}: ${compactionCount} | blockLeadSourceEdits: ${String(projectCtx.guard.blockLeadSourceEdits)} | requireArchiveApproval: ${String(projectCtx.guard.requireArchiveApproval)}`,
								`${isZh ? "活跃功能包" : "Active Packages"}: ${projectCtx.activePackages.length > 0 ? projectCtx.activePackages.map(p => path.basename(p)).join(", ") : (isZh ? "无" : "none")}`,
								`${isZh ? "缺漏必读规范" : "Missing Standards"}: ${missing.length > 0 ? missing.join(", ") : (isZh ? "无" : "none")}`,
							);
						}
						ctx.ui.notify(lines.join("\n"), "info");
					},
				});
			} catch {
				// ignore duplicate command registration when both global and project copies are present
			}
		}
	};
}

export default createGodKeyGuard();
