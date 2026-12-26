import assert from "node:assert/strict";
import { execFileSync, spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { checkArchHygiene, extractGoImports, listRepoFiles } from "./check-arch-hygiene.mjs";

const SCRIPT_PATH = path.resolve(
	path.dirname(fileURLToPath(import.meta.url)),
	"check-arch-hygiene.mjs",
);

function withTempWorkspace(fn) {
	const dir = fs.mkdtempSync(path.join(os.tmpdir(), "muxiaokui-hygiene-"));
	try {
		return fn(dir);
	} finally {
		fs.rmSync(dir, { recursive: true, force: true });
	}
}

function writeFiles(rootDir, fileMap) {
	for (const [rel, content] of Object.entries(fileMap)) {
		const full = path.join(rootDir, rel);
		fs.mkdirSync(path.dirname(full), { recursive: true });
		fs.writeFileSync(full, content, "utf8");
	}
}

function runCli(args) {
	return spawnSync(process.execPath, [SCRIPT_PATH, ...args], { encoding: "utf8" });
}

test("CLI passes with exit 0 on a clean workspace covering all 6 rules positive cases", () => {
	withTempWorkspace((dir) => {
		writeFiles(dir, {
			// Rule 1 positive: type-only mutual imports, inline { type A, type B }, comments & strings.
			"frontend/packages/shared/src/a.ts": [
				'import type { BType } from "./b.ts";',
				'import { type BSub, type BExtra as BAlias } from "./b";',
				'export type { BType } from "./b";',
				'export { type BSub } from "./b";',
				'// import { runtimeB } from "./b";',
				'const note = \'import { runtimeB } from "./b"\';',
				"export const aVal = 1;",
				"export type AType = { b?: BType; sub?: BSub; extra?: BAlias; note?: string };",
			].join("\n"),
			"frontend/packages/shared/src/b.ts": [
				'import { aVal } from "./a.ts";',
				'import type { AType } from "./a";',
				"export type BType = { ref: AType };",
				"export type BSub = number;",
				"export type BExtra = string;",
				"export const runtimeB = aVal + 1;",
			].join("\n"),
			// Rule 2 & 3 positive: clean player TS/CSS, comments/strings/regexes with decoy tokens & safe identifiers.
			"frontend/apps/player/src/App.tsx": [
				'import { aVal } from "../../../packages/shared/src/a.ts";',
				"/* (case-insensitive) as well as any custom note; StudioApiClient */",
				'const decoy = "@ts-ignore @ts-expect-error biome-ignore : any as any StudioApiClient apps/studio @muxiaokui/studio";',
				"const tpl = `prefix: any ${aVal} suffix as any`;",
				"const re = /:\\s*any\\b|\\bas\\s+any\\b/;",
				"type Company = { anyway: string; many: Array<string>; map: Record<string, unknown> };",
				"export function App(company: Company) { const anything = decoy + tpl + String(re) + company.anyway; return <div>{anything}</div>; }",
			].join("\n"),
			"frontend/apps/player/src/index.css": [
				'@import "tailwindcss";',
				'/* @import "../../../apps/studio/src/theme.css"; */',
			].join("\n"),
			// Rule 4 & 5 positive: valid Go layer direction + comments/strings/raw-strings/testdata/test files.
			"backend/internal/protocol/types.go": [
				"package protocol",
				'import "fmt"',
				"func Format(v string) string {",
				"\t// fmt.Println(v)",
				"\t/* fmt.Printf(\"%s\", v) */",
				'\tdecoy1 := "fmt.Println(v)"',
				"\tdecoy2 := `fmt.Print(v)`",
				'\treturn fmt.Sprintf("%s-%s-%s", v, decoy1, decoy2)',
				"}",
			].join("\n"),
			"backend/internal/provider/dsh/client.go": [
				"package dsh",
				"import (",
				'\t"muxiaokui-companion/internal/protocol"',
				'\t"muxiaokui-companion/internal/procgroup"',
				")",
				"var _ = protocol.Format",
				"var _ = procgroup.Name",
			].join("\n"),
			"backend/internal/procgroup/proc.go": 'package procgroup\nconst Name = "ok"\n',
			"backend/internal/diaglog/export.go": [
				"package diaglog",
				'import "muxiaokui-companion/internal/protocol"',
				"var _ = protocol.Format",
			].join("\n"),
			"backend/internal/lifecycle/testdata/jobhelper/main.go": [
				"package main",
				'import "fmt"',
				'func main() { fmt.Printf("CHILD_PID=%d\\n", 1) }',
			].join("\n"),
			"backend/cmd/server/main_test.go": [
				"package main",
				'import "fmt"',
				'func helper() { fmt.Println("test output allowed") }',
			].join("\n"),
			// Rule 6 positive: domain-named tests (also clean under Rule 3).
			"frontend/packages/shared/src/petRules.test.ts": "export const x: Record<string, number> = { ok: 1 };\n",
			"backend/internal/engine/roundtrip_test.go": "package engine\n",
			"backend/internal/engine/wave_audio_test.go": "package engine\n",
			"sidecars/voice/test_server.py": "def test_ok(): pass\n",
			// Skipped directories must be ignored even if containing violations.
			"node_modules/pkg/bad.ts": "// @ts-ignore\nconst x: any = 1;\n",
			"frontend/apps/player/public/vendor/lib.ts": "const x: any = 1;\n",
			".skill/example/scripts/test_batch1.py": "def test_ok(): pass\n",
			".omp/extensions/custom-guard.ts": "// @ts-ignore\nconst x: any = 1;\n",
		});

		const run = runCli(["--root", dir]);
		assert.equal(run.status, 0, `expected PASS, stderr:\n${run.stderr}`);
		assert.match(run.stdout, /^PASS: architecture hygiene checks passed .*rules=6\)\./);
	});
});

test("Rule 1 (TS_RUNTIME_CYCLE): detects 3-file cycle, side-effect cycle, mixed type+value import, and overlapping cycles", () => {
	withTempWorkspace((dir) => {
		writeFiles(dir, {
			"frontend/apps/studio/src/a.ts": [
				'import { b } from "./b";',
				'import "./d";',
				"export const a = b + 1;",
			].join("\n"),
			"frontend/apps/studio/src/b.tsx": [
				'import { type CType, c } from "./c.ts";',
				"export const b = c + 1;",
				"export type BUse = CType;",
			].join("\n"),
			"frontend/apps/studio/src/c.ts": 'export { a } from "./a";\nexport type CType = number;\nexport const c = 1;\n',
			"frontend/apps/studio/src/d.ts": 'import { a } from "./a";\nexport const d = a;\n',
		});

		const res = checkArchHygiene(dir);
		const cycleViolations = res.violations.filter((v) => v.rule === "TS_RUNTIME_CYCLE");
		assert.equal(cycleViolations.length, 2);
		assert.match(
			cycleViolations[0].message,
			/a\.ts -> .*b\.tsx -> .*c\.ts -> .*a\.ts/,
		);
		assert.equal(cycleViolations[0].line, 1);
		assert.match(cycleViolations[1].message, /a\.ts -> .*d\.ts -> .*a\.ts/);
		assert.equal(cycleViolations[1].line, 2);

		const run = runCli(["--root", dir]);
		assert.equal(run.status, 1);
		assert.match(run.stderr, /\[TS_RUNTIME_CYCLE\]/);
	});
});

test("Rule 1 (TS_RUNTIME_CYCLE): handles self-cycle, value named 'type', and overlapping 4-node circuits without misses", () => {
	withTempWorkspace((dir) => {
		writeFiles(dir, {
			"frontend/packages/shared/src/self.ts": 'import { type } from "./self.ts";\nexport const type = 1;\n',
			"frontend/apps/studio/src/a.ts": 'import { b } from "./b";\nimport { d } from "./d";\nexport const a = b + d;\n',
			"frontend/apps/studio/src/b.ts": 'import { c } from "./c";\nexport const b = c;\n',
			"frontend/apps/studio/src/c.ts": 'import { a } from "./a";\nimport { d } from "./d";\nexport const c = a + d;\n',
			"frontend/apps/studio/src/d.ts": 'import { a } from "./a";\nimport { b } from "./b";\nexport const d = a + b;\n',
		});

		const res = checkArchHygiene(dir);
		const cycles = res.violations.filter((v) => v.rule === "TS_RUNTIME_CYCLE");
		// 1 self-cycle (self -> self) + 5 elementary circuits in {a, b, c, d}.
		assert.equal(cycles.length, 6);
		assert.ok(cycles.some((v) => v.message.includes("self.ts -> frontend/packages/shared/src/self.ts")));
	});
});

test("Rule 2 (PLAYER_STUDIO_ISOLATION): catches static, type-only, dynamic, workspace @muxiaokui/studio, CSS @import, and StudioApiClient references", () => {
	withTempWorkspace((dir) => {
		writeFiles(dir, {
			"frontend/apps/player/src/badImports.ts": [
				'import type { StudioCfg } from "../../../apps/studio/src/cfg";',
				'import { panel } from "../../studio/panel";',
				'import { StudioRoot } from "@muxiaokui/studio";',
				'import type { StudioState } from "@muxiaokui/studio";',
				'import { util } from "@muxiaokui/studio/utils";',
				'export async function load() { return [import("@internal/studio/lazy"), import("@muxiaokui/studio")]; }',
				"export type Used = [StudioCfg, StudioState];",
				"export const ref = [panel, StudioRoot, util, StudioApiClient];",
			].join("\n"),
			"frontend/apps/player/src/badStyle.css": [
				'@import "../../../apps/studio/src/styles.css";',
				'@import url("../../studio/extra.css");',
				'@import "@muxiaokui/studio/theme.css";',
			].join("\n"),
		});

		const res = checkArchHygiene(dir);
		const hits = res.violations.filter((v) => v.rule === "PLAYER_STUDIO_ISOLATION");
		assert.equal(hits.length, 11);
		assert.deepEqual(
			hits.map((h) => `${h.file}:${h.line}`),
			[
				"frontend/apps/player/src/badImports.ts:1",
				"frontend/apps/player/src/badImports.ts:2",
				"frontend/apps/player/src/badImports.ts:3",
				"frontend/apps/player/src/badImports.ts:4",
				"frontend/apps/player/src/badImports.ts:5",
				"frontend/apps/player/src/badImports.ts:6",
				"frontend/apps/player/src/badImports.ts:6",
				"frontend/apps/player/src/badImports.ts:8",
				"frontend/apps/player/src/badStyle.css:1",
				"frontend/apps/player/src/badStyle.css:2",
				"frontend/apps/player/src/badStyle.css:3",
			],
		);

		const run = runCli(["--root", dir]);
		assert.equal(run.status, 1);
		assert.match(run.stderr, /\[PLAYER_STUDIO_ISOLATION\]/);
	});
});

test("Rule 3 (TS_FORBIDDEN_SUPPRESSION): catches suppressions, bare/generic any, and test files without false positives on identifiers", () => {
	withTempWorkspace((dir) => {
		writeFiles(dir, {
			"frontend/packages/shared/src/bad.ts": [
				"// @ts-ignore",
				"export const a = 1;",
				"/* @ts-expect-error legacy */",
				"export const b = 2;",
				"// biome-ignore lint/suspicious/noExplicitAny: nope",
				"export function f(x: any): Record<string, any> {",
				"\tconst y = x as any;",
				"\tconst arr: Array<any> = [];",
				"\tconst p: Promise<any | null> = Promise.resolve(null);",
				"\tconst m: Map<any, string> = new Map();",
				"\tconst nested: Array<any[]> = [];",
				"\treturn { v: `${y as any}`, arr, p, m, nested };",
				"}",
			].join("\n"),
			"frontend/apps/studio/src/bad.test.ts": [
				"// @ts-expect-error test cheat",
				"export type BadMap = Record<string, any>;",
				"export const leak = (1 as unknown) as any;",
			].join("\n"),
			"frontend/apps/studio/src/safe.spec.ts": [
				"type Anyway = { company: string; many: number };",
				"export type SafeMap = Record<string, Anyway>;",
				"export function useSafe(company: Anyway, anyway: Array<Anyway>) { return [company, anyway]; }",
			].join("\n"),
		});

		const res = checkArchHygiene(dir);
		const hits = res.violations.filter((v) => v.rule === "TS_FORBIDDEN_SUPPRESSION");
		assert.deepEqual(
			hits.map((h) => `${h.file}:${h.line}`),
			[
				"frontend/apps/studio/src/bad.test.ts:1",
				"frontend/apps/studio/src/bad.test.ts:2",
				"frontend/apps/studio/src/bad.test.ts:3",
				"frontend/packages/shared/src/bad.ts:1",
				"frontend/packages/shared/src/bad.ts:3",
				"frontend/packages/shared/src/bad.ts:5",
				"frontend/packages/shared/src/bad.ts:6",
				"frontend/packages/shared/src/bad.ts:6",
				"frontend/packages/shared/src/bad.ts:7",
				"frontend/packages/shared/src/bad.ts:8",
				"frontend/packages/shared/src/bad.ts:9",
				"frontend/packages/shared/src/bad.ts:10",
				"frontend/packages/shared/src/bad.ts:11",
				"frontend/packages/shared/src/bad.ts:12",
			],
		);

		const run = runCli(["--root", dir]);
		assert.equal(run.status, 1);
		assert.match(run.stderr, /\[TS_FORBIDDEN_SUPPRESSION\]/);
	});
});

test("Rule 4 (GO_LAYER_DIRECTION): enforces provider, protocol, foundation, transport, store, engine, sensory, and lifecycle boundaries", () => {
	withTempWorkspace((dir) => {
		writeFiles(dir, {
			"backend/internal/provider/dsh/bad.go": [
				"package dsh",
				"import (",
				'\t"muxiaokui-companion/internal/engine"',
				'\tstorealias "muxiaokui-companion/internal/store/sqlite"',
				'\t"muxiaokui-companion/internal/transport"',
				'\t"muxiaokui-companion/internal/lifecycle"',
				")",
			].join("\n"),
			"backend/internal/protocol/bad.go": [
				"package protocol",
				'import _ "muxiaokui-companion/internal/pack"',
			].join("\n"),
			"backend/internal/fsutil/bad.go": [
				"package fsutil",
				'import "muxiaokui-companion/internal/store"',
			].join("\n"),
			"backend/internal/diaglog/bad.go": [
				"package diaglog",
				'import "muxiaokui-companion/internal/provider/dsh"',
			].join("\n"),
			"backend/internal/runtimebin/bad.go": [
				"package runtimebin",
				'import "muxiaokui-companion/internal/transport"',
			].join("\n"),
			"backend/internal/buildinfo/bad.go": [
				"package buildinfo",
				'import "muxiaokui-companion/internal/transport"',
			].join("\n"),
			"backend/internal/procgroup/bad.go": [
				"package procgroup",
				'import "muxiaokui-companion/internal/engine"',
			].join("\n"),
			"backend/internal/sysproxy/bad.go": [
				"package sysproxy",
				'import "muxiaokui-companion/internal/provider"',
			].join("\n"),
			"backend/internal/transport/bad.go": [
				"package transport",
				"import (",
				'\t"muxiaokui-companion/internal/store"',
				'\t"muxiaokui-companion/internal/provider/dsh"',
				")",
			].join("\n"),
			"backend/internal/store/bad.go": [
				"package store",
				"import (",
				'\t"muxiaokui-companion/internal/engine"',
				'\t"muxiaokui-companion/internal/transport"',
				'\t"muxiaokui-companion/internal/provider/voice"',
				")",
			].join("\n"),
			"backend/internal/engine/bad.go": [
				"package engine",
				'import "muxiaokui-companion/internal/transport"',
			].join("\n"),
			"backend/internal/sensory/bad.go": [
				"package sensory",
				"import (",
				'\t"muxiaokui-companion/internal/transport"',
				'\t"muxiaokui-companion/internal/engine"',
				")",
			].join("\n"),
			"backend/internal/updater/bad.go": [
				"package updater",
				"import (",
				'\t"muxiaokui-companion/internal/transport"',
				'\t"muxiaokui-companion/internal/store"',
				")",
			].join("\n"),
			"backend/internal/lifecycle/bad.go": [
				"package lifecycle",
				"import (",
				'\t"muxiaokui-companion/internal/desktopshell"',
				'\t"muxiaokui-companion/internal/engine"',
				'\t"muxiaokui-companion/internal/sensory"',
				'\t"muxiaokui-companion/internal/modelmgr"',
				'\t"muxiaokui-companion/internal/transport"',
				'\t"muxiaokui-companion/internal/store"',
				'\t"muxiaokui-companion/internal/provider/dsh"',
				'\t"muxiaokui-companion/internal/pack"',
				'\t"muxiaokui-companion/internal/live2d"',
				'\t"muxiaokui-companion/internal/petassets"',
				'\t"muxiaokui-companion/internal/minigame"',
				'\t"muxiaokui-companion/internal/bundle"',
				")",
			].join("\n"),
		});

		const res = checkArchHygiene(dir);
		const hits = res.violations.filter((v) => v.rule === "GO_LAYER_DIRECTION");
		assert.equal(hits.length, 33);
		assert.deepEqual(
			hits.map((h) => `${h.file}:${h.line}`),
			[
				"backend/internal/buildinfo/bad.go:2",
				"backend/internal/diaglog/bad.go:2",
				"backend/internal/engine/bad.go:2",
				"backend/internal/fsutil/bad.go:2",
				"backend/internal/lifecycle/bad.go:3",
				"backend/internal/lifecycle/bad.go:4",
				"backend/internal/lifecycle/bad.go:5",
				"backend/internal/lifecycle/bad.go:6",
				"backend/internal/lifecycle/bad.go:7",
				"backend/internal/lifecycle/bad.go:8",
				"backend/internal/lifecycle/bad.go:9",
				"backend/internal/lifecycle/bad.go:10",
				"backend/internal/lifecycle/bad.go:11",
				"backend/internal/lifecycle/bad.go:12",
				"backend/internal/lifecycle/bad.go:13",
				"backend/internal/lifecycle/bad.go:14",
				"backend/internal/procgroup/bad.go:2",
				"backend/internal/protocol/bad.go:2",
				"backend/internal/provider/dsh/bad.go:3",
				"backend/internal/provider/dsh/bad.go:4",
				"backend/internal/provider/dsh/bad.go:5",
				"backend/internal/provider/dsh/bad.go:6",
				"backend/internal/runtimebin/bad.go:2",
				"backend/internal/sensory/bad.go:3",
				"backend/internal/sensory/bad.go:4",
				"backend/internal/store/bad.go:3",
				"backend/internal/store/bad.go:4",
				"backend/internal/store/bad.go:5",
				"backend/internal/sysproxy/bad.go:2",
				"backend/internal/transport/bad.go:3",
				"backend/internal/transport/bad.go:4",
				"backend/internal/updater/bad.go:3",
				"backend/internal/updater/bad.go:4",
			],
		);

		// Verify extractGoImports ignores import-like text inside function bodies or comments, and handles parens in comments.
		const parsed = extractGoImports(
			[
				"package sample",
				'// import "muxiaokui-companion/internal/engine"',
				"import (",
				'\t"fmt" // (comment with paren)',
				'\t`strings`',
				")",
				'func f() { _ = "import \\"muxiaokui-companion/internal/store\\"" }',
			].join("\n"),
		);
		assert.deepEqual(parsed, [
			{ path: "fmt", line: 4 },
			{ path: "strings", line: 5 },
		]);

		const singleLine = extractGoImports(
			'package p; import "fmt"; func main() { _ = "import \\"muxiaokui-companion/internal/store\\"" }',
		);
		assert.deepEqual(singleLine, [{ path: "fmt", line: 1 }]);

		const run = runCli(["--root", dir]);
		assert.equal(run.status, 1);
		assert.match(run.stderr, /\[GO_LAYER_DIRECTION\]/);
	});
});

test("Rule 4 (GO_LAYER_DIRECTION): enforces redact and errcode foundation package boundaries", () => {
	withTempWorkspace((dir) => {
		writeFiles(dir, {
			"backend/internal/redact/bad.go": [
				"package redact",
				"import (",
				'\t"muxiaokui-companion/internal/engine"',
				'\t"muxiaokui-companion/internal/store"',
				'\t"muxiaokui-companion/internal/transport"',
				'\t"muxiaokui-companion/internal/provider/dsh"',
				")",
			].join("\n"),
			"backend/internal/errcode/bad.go": [
				"package errcode",
				"import (",
				'\t"muxiaokui-companion/internal/engine/chat"',
				'\t"muxiaokui-companion/internal/store/sqlite"',
				'\t"muxiaokui-companion/internal/transport/httpapi"',
				'\t"muxiaokui-companion/internal/provider/voice"',
				")",
			].join("\n"),
		});

		const res = checkArchHygiene(dir);
		const hits = res.violations.filter((v) => v.rule === "GO_LAYER_DIRECTION");
		assert.deepEqual(
			hits.map((h) => `${h.file}:${h.line}`),
			[
				"backend/internal/errcode/bad.go:3",
				"backend/internal/errcode/bad.go:4",
				"backend/internal/errcode/bad.go:5",
				"backend/internal/errcode/bad.go:6",
				"backend/internal/redact/bad.go:3",
				"backend/internal/redact/bad.go:4",
				"backend/internal/redact/bad.go:5",
				"backend/internal/redact/bad.go:6",
			],
		);

		const run = runCli(["--root", dir]);
		assert.equal(run.status, 1);
		assert.match(run.stderr, /\[GO_LAYER_DIRECTION\]/);
	});

	withTempWorkspace((dir) => {
		writeFiles(dir, {
			"backend/internal/protocol/types.go": "package protocol\nconst Version = 1\n",
			"backend/internal/redact/redact.go": [
				"package redact",
				"import (",
				'\t"strings"',
				'\t"muxiaokui-companion/internal/protocol"',
				")",
				'func Mask(s string) string { _ = protocol.Version; return strings.TrimSpace(s) }',
			].join("\n"),
			"backend/internal/errcode/errcode.go": [
				"package errcode",
				'import "errors"',
				'var ErrInvalid = errors.New("invalid")',
			].join("\n"),
		});

		const res = checkArchHygiene(dir);
		assert.equal(res.violations.length, 0);

		const run = runCli(["--root", dir]);
		assert.equal(run.status, 0, `expected PASS, stderr:\n${run.stderr}`);
	});
});

test("Rule 5 (GO_FORBIDDEN_PRINT): catches fmt.Print/Println/Printf in cmd and internal while ignoring comments and strings", () => {
	withTempWorkspace((dir) => {
		writeFiles(dir, {
			"backend/cmd/server/main.go": [
				"package main",
				'import "fmt"',
				"func main() {",
				'\t// fmt.Println("commented out")',
				'\ts := "fmt.Printf(\\"%s\\", x)"',
				"\tr := `fmt.Print(1)`",
				'\tfmt.Print(s, r)',
				'\tfmt.Println("bad")',
				'\tfmt.Printf("%d\\n", 1)',
				"}",
			].join("\n"),
			"backend/internal/engine/chat.go": [
				"package engine",
				'import "fmt"',
				'func logBad() { fmt.Println("oops") }',
			].join("\n"),
		});

		const res = checkArchHygiene(dir);
		const hits = res.violations.filter((v) => v.rule === "GO_FORBIDDEN_PRINT");
		assert.equal(hits.length, 4);
		assert.deepEqual(
			hits.map((h) => `${h.file}:${h.line}`),
			[
				"backend/cmd/server/main.go:7",
				"backend/cmd/server/main.go:8",
				"backend/cmd/server/main.go:9",
				"backend/internal/engine/chat.go:3",
			],
		);

		const run = runCli(["--root", dir]);
		assert.equal(run.status, 1);
		assert.match(run.stderr, /\[GO_FORBIDDEN_PRINT\]/);
	});
});

test("Rule 6 (TEST_NAMING_HYGIENE): rejects batch/wave/ticket/pkg/phase/round process-named test files", () => {
	withTempWorkspace((dir) => {
		writeFiles(dir, {
			"frontend/apps/studio/src/batch2_fix.test.ts": "export {};\n",
			"frontend/apps/player/src/ui.wave3.spec.ts": "export {};\n",
			"backend/internal/engine/chat_ticket12_test.go": "package engine\n",
			"sidecars/voice/test_phase2_stt.py": "def test_x(): pass\n",
			"scripts/pkg4-check.test.mjs": "export {};\n",
			"backend/internal/store/round1_store_test.go": "package store\n",
		});

		const res = checkArchHygiene(dir);
		const hits = res.violations.filter((v) => v.rule === "TEST_NAMING_HYGIENE");
		assert.equal(hits.length, 6);

		const run = runCli(["--root", dir]);
		assert.equal(run.status, 1);
		assert.match(run.stderr, /\[TEST_NAMING_HYGIENE\]/);
	});
});

test("Git repository enumeration honors .gitignore while still skipping vendor directories", () => {
	withTempWorkspace((dir) => {
		execFileSync("git", ["init", "-q"], { cwd: dir });
		writeFiles(dir, {
			".gitignore": "frontend/apps/player/src/ignored.ts\n",
			"frontend/apps/player/src/ignored.ts": "const x: any = 1;\n",
			"frontend/apps/player/src/ok.ts": "export const ok = 1;\n",
			"frontend/apps/player/public/vendor/thirdparty.ts": "const x: any = 1;\n",
		});

		const listed = listRepoFiles(dir);
		assert.ok(listed.includes("frontend/apps/player/src/ok.ts"));
		assert.ok(!listed.includes("frontend/apps/player/src/ignored.ts"));
		assert.ok(!listed.includes("frontend/apps/player/public/vendor/thirdparty.ts"));

		const run = runCli(["--root", dir]);
		assert.equal(run.status, 0, run.stderr);
	});
});

test("CLI rejects unknown flags, missing --root value, and non-existent --root directory", () => {
	const unknown = runCli(["--bogus"]);
	assert.equal(unknown.status, 1);
	assert.match(unknown.stderr, /Unknown argument: --bogus/);

	const missing = runCli(["--root"]);
	assert.equal(missing.status, 1);
	assert.match(missing.stderr, /Missing value for --root/);

	const nonExistent = runCli(["--root", path.join(os.tmpdir(), "muxiaokui-does-not-exist-999999")]);
	assert.equal(nonExistent.status, 1);
	assert.match(nonExistent.stderr, /Root directory does not exist/);
});
