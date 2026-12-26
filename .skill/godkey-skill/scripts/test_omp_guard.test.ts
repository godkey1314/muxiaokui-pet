import type { ExtensionAPI } from "@oh-my-pi/pi-coding-agent";
import { describe, expect, test } from "bun:test";
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { createGodKeyGuard } from "../assets/templates/hooks/godkey-guard.ts";

type MockEventResult = Record<string, unknown> | undefined;
type MockHandler = (event: Record<string, unknown>, ctx: Record<string, unknown>) => Promise<MockEventResult> | MockEventResult;

function createMockPi() {
	const handlers = new Map<string, MockHandler[]>();
	const pi = {
		on(event: string, fn: MockHandler) {
			const list = handlers.get(event) || [];
			list.push(fn);
			handlers.set(event, list);
		},
	};
	// Partial mock of omp ExtensionAPI implementing only the `.on()` hook registration surface
	const extensionApi = pi as unknown as ExtensionAPI;

	async function emit(
		eventName: string,
		event: Record<string, unknown>,
		ctx: Record<string, unknown>,
	): Promise<MockEventResult> {
		let result: MockEventResult = undefined;
		for (const fn of handlers.get(eventName) || []) {
			const out = await fn(event, ctx);
			if (out !== undefined) result = out;
		}
		return result;
	}
	return { pi: extensionApi, emit };
}

function runGit(repo: string, ...args: string[]) {
	const res = spawnSync("git", ["-C", repo, "-c", "core.quotepath=false", ...args], {
		encoding: "utf-8",
		windowsHide: true,
	});
	if (res.status !== 0) {
		throw new Error(`git ${args.join(" ")} failed: ${res.stderr}`);
	}
}

const SCRIPT_PATH = path.resolve(import.meta.dir, "godkey_gate.py");
const SKILL_MD = path.resolve(import.meta.dir, "..", "SKILL.md");

describe("omp native godkey-guard.ts extension (zh)", () => {
	test("non-GodKey workspace passes through with zero interference", async () => {
		const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "godkey-omp-nongov-"));
		try {
			const { pi, emit } = createMockPi();
			createGodKeyGuard({ scriptPath: SCRIPT_PATH, lang: "zh" })(pi);
			const ctx = { cwd: tmp, hasUI: false, ui: { confirm: async () => false, notify: () => {} } };
			const res = await emit("tool_call", { toolName: "write", input: { path: "app.py", content: "x=1" } }, ctx);
			expect(res).toBeUndefined();
		} finally {
			fs.rmSync(tmp, { recursive: true, force: true });
		}
	});

	test("enforces SKILL.md + requiredStandards, compaction recovery, subagent isolation, protected configs, lead lock & archive approval", async () => {
		const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "godkey-omp-full-"));
		try {
			const ws = path.join(tmp, "ws");
			const svcA = path.join(ws, "services", "svc_a");
			const docRepo = path.join(ws, "project_doc");
			fs.mkdirSync(path.join(svcA, "src"), { recursive: true });
			fs.mkdirSync(path.join(docRepo, "06-开发规范"), { recursive: true });
			fs.mkdirSync(path.join(docRepo, "09-迭代变更", "02-进行中", "2026-12-18_demo"), { recursive: true });

			runGit(svcA, "init");
			runGit(svcA, "config", "user.name", "Test");
			runGit(svcA, "config", "user.email", "test@example.com");
			fs.writeFileSync(path.join(svcA, "src", "app.py"), "def f():\n    return 1\n", "utf-8");
			fs.writeFileSync(path.join(svcA, "src", "lead_owned.py"), "X = 1\n", "utf-8");
			runGit(svcA, "add", ".");
			runGit(svcA, "commit", "-m", "init svc_a");

			runGit(docRepo, "init");
			runGit(docRepo, "config", "user.name", "Test");
			runGit(docRepo, "config", "user.email", "test@example.com");
			fs.writeFileSync(path.join(docRepo, "06-开发规范", "coding.md"), "# Coding Standards\n", "utf-8");
			fs.writeFileSync(
				path.join(docRepo, "09-迭代变更", "02-进行中", "2026-12-18_demo", "01-方案.md"),
				"# Plan\n<!-- godkey-execution-mode: orchestrator -->\n<!-- godkey-lead-owned: services/svc_a/src/lead_owned.py -->\n",
				"utf-8",
			);
			fs.writeFileSync(
				path.join(docRepo, "09-迭代变更", "02-进行中", "2026-12-18_demo", "02-进展.md"),
				"# 进展\n",
				"utf-8",
			);
			fs.writeFileSync(
				path.join(docRepo, ".godkey.json"),
				JSON.stringify(
					{
						profile: "full",
						changesDir: "09-迭代变更",
						repos: ["services/*", "project_doc"],
						guard: {
							requireSkillRead: true,
							injectSubagentProtocol: true,
							enforceCompactionRecovery: true,
							blockLeadSourceEdits: "orchestrator",
							requireArchiveApproval: true,
							requiredStandards: {
								always: ["06-开发规范/coding.md"],
							},
						},
					},
					null,
					2,
				),
				"utf-8",
			);
			runGit(docRepo, "add", ".");
			runGit(docRepo, "commit", "-m", "init doc");

			const { pi, emit } = createMockPi();
			createGodKeyGuard({ docRoot: "project_doc", scriptPath: SCRIPT_PATH, lang: "zh" })(pi);

			let confirmReturn = false;
			const confirms: string[] = [];
			const notifications: string[] = [];
			const mainCtx: Record<string, unknown> = {
				cwd: ws,
				hasUI: true,
				ui: {
					confirm: async (title: string, msg: string) => {
						confirms.push(`${title}:${msg}`);
						return confirmReturn;
					},
					notify: (msg: string) => notifications.push(msg),
				},
			};

			// 1. Before reading SKILL.md: hashline edit on business source is blocked; doc & out:// pass
			const editBlocked = await emit(
				"tool_call",
				{
					toolName: "edit",
					input: { input: "[services/svc_a/src/app.py#1A2B]\nPUT 1.=1:\n+def f():\n" },
				},
				mainCtx,
			);
			expect(editBlocked?.block).toBe(true);
			expect(String(editBlocked?.reason)).toContain("SKILL");

			const docAllowed = await emit(
				"tool_call",
				{ toolName: "write", input: { path: "project_doc/09-迭代变更/02-进行中/2026-12-18_demo/02-进展.md", content: "# ok" } },
				mainCtx,
			);
			expect(docAllowed).toBeUndefined();

			const uriAllowed = await emit(
				"tool_call",
				{ toolName: "write", input: { path: "out://progress", content: "hi" } },
				mainCtx,
			);
			expect(uriAllowed).toBeUndefined();

			// 2. Failed read does NOT unlock; reading skill://godkey-skill alone still misses requiredStandards
			await emit("tool_result", { toolName: "read", isError: true, input: { path: "skill://godkey-skill" } }, mainCtx);
			const stillBlocked = await emit(
				"tool_call",
				{ toolName: "write", input: { path: "services/svc_a/src/lead_owned.py", content: "X=2" } },
				mainCtx,
			);
			expect(stillBlocked?.block).toBe(true);

			await emit("tool_result", { toolName: "read", isError: false, input: { path: "skill://godkey-skill" } }, mainCtx);
			const missingStdBlock = await emit(
				"tool_call",
				{ toolName: "write", input: { path: "services/svc_a/src/lead_owned.py", content: "X=2" } },
				mainCtx,
			);
			expect(missingStdBlock?.block).toBe(true);
			expect(String(missingStdBlock?.reason)).toContain("coding.md");

			// 3. Reading required standard with line selector unlocks lead-owned file, while non-lead-owned is blocked by orchestrator lock
			await emit(
				"tool_result",
				{ toolName: "read", isError: false, input: { path: "project_doc/06-开发规范/coding.md:1-50" } },
				mainCtx,
			);
			const leadOwnedOk = await emit(
				"tool_call",
				{ toolName: "write", input: { path: "services/svc_a/src/lead_owned.py", content: "X=2" } },
				mainCtx,
			);
			expect(leadOwnedOk).toBeUndefined();

			const leadLocked = await emit(
				"tool_call",
				{ toolName: "write", input: { path: "services/svc_a/src/app.py", content: "x=2" } },
				mainCtx,
			);
			expect(leadLocked?.block).toBe(true);
			expect(String(leadLocked?.reason)).toContain("godkey-lead-owned");

			// 4. Protected configs (.godkey.json, sub-repo .git/hooks/pre-commit) ask for confirm
			confirmReturn = false;
			const protDenied = await emit(
				"tool_call",
				{ toolName: "write", input: { path: "services/svc_a/.git/hooks/pre-commit", content: "#!/bin/sh" } },
				mainCtx,
			);
			expect(protDenied?.block).toBe(true);
			expect(confirms.length).toBe(1);

			confirmReturn = true;
			const protAllowed = await emit(
				"tool_call",
				{ toolName: "write", input: { path: "project_doc/.godkey.json", content: "{}" } },
				mainCtx,
			);
			expect(protAllowed).toBeUndefined();

			// 5. `task` batch injects role protocols; reviewer does NOT get active plan path; browser skipped
			const taskPatched = await emit(
				"tool_call",
				{
					toolName: "task",
					input: {
						context: "shared",
						tasks: [
							{ name: "ImplSvcA", task: "Implement feature in svc_a" },
							{ name: "BlindCheck", agent: "reviewer", task: "Review diff" },
							{ name: "WebCheck", agent: "browser", task: "Open page" },
						],
					},
				},
				mainCtx,
			);
			const patchedInput = taskPatched?.input;
			const patchedTasks =
				patchedInput && typeof patchedInput === "object" && "tasks" in patchedInput && Array.isArray(patchedInput.tasks)
					? patchedInput.tasks
					: [];
			expect(patchedTasks.length).toBe(3);
			expect(String(patchedTasks[0]?.task)).toContain("[GODKEY-SUBAGENT-ROLE: worker]");
			expect(String(patchedTasks[0]?.task)).toContain("01-方案.md");
			expect(String(patchedTasks[1]?.task)).toContain("[GODKEY-SUBAGENT-ROLE: reviewer]");
			expect(String(patchedTasks[1]?.task)).not.toContain("01-方案.md");
			expect(patchedTasks[2]?.task).toBe("Open page");

			// 6. Archive approval on bash (echo ignored; real command triggers confirm)
			const echoOk = await emit(
				"tool_call",
				{ toolName: "bash", input: { command: "echo godkey_gate.py archive demo" } },
				mainCtx,
			);
			expect(echoOk).toBeUndefined();

			confirmReturn = false;
			const archDenied = await emit(
				"tool_call",
				{ toolName: "bash", input: { command: `python "${SCRIPT_PATH}" archive demo --project-root .` } },
				mainCtx,
			);
			expect(archDenied?.block).toBe(true);

			// 7. Compaction clears reads, injects recovery once on before_agent_start, and 2nd compaction notifies stop-loss
			const compactingOut = await emit("session.compacting", {}, mainCtx);
			const compactCtx = Array.isArray(compactingOut?.context) ? compactingOut.context : [];
			expect(String(compactCtx[0])).toContain("压缩恢复");
			await emit("session_compact", {}, mainCtx);
			const recovery1 = await emit("before_agent_start", { prompt: "continue" }, mainCtx);
			const recMsg = recovery1?.message;
			const recContent = recMsg && typeof recMsg === "object" && "content" in recMsg ? String(recMsg.content) : "";
			expect(recContent).toContain("压缩恢复");
			const blockedPostCompact = await emit(
				"tool_call",
				{ toolName: "write", input: { path: "services/svc_a/src/lead_owned.py", content: "X=3" } },
				mainCtx,
			);
			expect(blockedPostCompact?.block).toBe(true);
			expect(String(blockedPostCompact?.reason)).toContain("压缩后");

			await emit("session_compact", {}, mainCtx);
			expect(notifications.some(n => n.includes("压缩止损"))).toBe(true);

			// 8. Subagent session isolation: read-only reviewer cannot edit or spawn writable worker or run archive
			const sub = createMockPi();
			createGodKeyGuard({ docRoot: "project_doc", scriptPath: SCRIPT_PATH, lang: "zh" })(sub.pi);
			const subCtx: Record<string, unknown> = {
				cwd: svcA, // nested inside sub-repo! Tests Pass 2 multi-repo climb!
				hasUI: false,
				agent: { kind: "sub", name: "task" },
				ui: { confirm: async () => true, notify: () => {} },
			};
			await sub.emit("before_agent_start", { prompt: "[GODKEY-SUBAGENT-ROLE: reviewer]\nReview svc_a" }, subCtx);
			const subWriteBlock = await sub.emit(
				"tool_call",
				{ toolName: "write", input: { path: "src/app.py", content: "hack" } },
				subCtx,
			);
			expect(subWriteBlock?.block).toBe(true);
			const subSpawnBlock = await sub.emit("before_subagent_spawn", { agent: "task" }, subCtx);
			expect(subSpawnBlock?.block).toBe(true);
			const subTaskBlock = await sub.emit(
				"tool_call",
				{ toolName: "task", input: { tasks: [{ name: "Bypass", task: "Edit file" }] } },
				subCtx,
			);
			expect(subTaskBlock?.block).toBe(true);
			const subArchBlock = await sub.emit(
				"tool_call",
				{ toolName: "bash", input: { command: "python godkey_gate.py archive demo" } },
				subCtx,
			);
			expect(subArchBlock?.block).toBe(true);

			// 9. session_stop runs real godkey_gate.py check-sync --mode commit on multi-repo workspace
			const stopClean = await emit("session_stop", { stop_hook_active: false }, mainCtx);
			expect(stopClean).toBeUndefined();

			fs.writeFileSync(path.join(svcA, "src", "app.py"), "def f():\n    return 999\n", "utf-8");
			await emit("tool_result", { toolName: "write", isError: false, input: { path: "services/svc_a/src/app.py" } }, mainCtx);
			const stopDirty = await emit("session_stop", { stop_hook_active: false }, mainCtx);
			expect(stopDirty?.decision).toBe("block");
			expect(String(stopDirty?.reason)).toContain("Stop 门禁拦截");
			expect(String(stopDirty?.reason)).not.toContain("Traceback");
			expect(String(stopDirty?.reason)).toContain("02-进展.md");

			// 10. Branch hydration on session_start replays reads after last compaction
			const hydrated = createMockPi();
			createGodKeyGuard({ docRoot: "project_doc", scriptPath: SCRIPT_PATH, lang: "zh" })(hydrated.pi);
			const hydratedCtx: Record<string, unknown> = {
				cwd: ws,
				hasUI: false,
				sessionManager: {
					getBranch: () => [
						{
							type: "message",
							message: {
								role: "assistant",
								content: [{ type: "toolCall", id: "old1", name: "read", arguments: { path: SKILL_MD } }],
							},
						},
						{ type: "compaction" },
						{
							type: "message",
							message: {
								role: "assistant",
								content: [
									{ type: "toolCall", id: "r1", name: "read", arguments: { path: "skill://godkey-skill" } },
									{ type: "toolCall", id: "r2", name: "read", arguments: { path: "project_doc/06-开发规范/coding.md" } },
								],
							},
						},
					],
				},
			};
			await hydrated.emit("session_start", {}, hydratedCtx);
			const afterHydrate = await hydrated.emit(
				"tool_call",
				{ toolName: "write", input: { path: "services/svc_a/src/lead_owned.py", content: "X=4" } },
				hydratedCtx,
			);
			expect(afterHydrate).toBeUndefined();
		} finally {
			fs.rmSync(tmp, { recursive: true, force: true });
		}
	});
});
