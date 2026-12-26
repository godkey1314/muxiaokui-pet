import { ApiClientError } from "./apiTransport.ts";
import {
	AppUpdateClient,
	AppUpdateController,
	type UpdateStatus,
	describeUpdateSummary,
	formatUpdateBytes,
	formatUpdateComponentLabel,
	formatUpdateTimestamp,
	formatUpdateVersion,
	isUpdateBusyState,
	validateLocalPatchFileName,
	validateManifestUrlInput,
} from "./appUpdate.ts";

function assert(condition: unknown, message: string): asserts condition {
	if (!condition) {
		throw new Error(`Assertion failed: ${message}`);
	}
}

function assertEqual<T>(actual: T, expected: T, message: string): void {
	if (actual !== expected) {
		throw new Error(
			`${message}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`,
		);
	}
}

interface RecordedCall {
	url: string;
	method: string;
	body: BodyInit | null | undefined;
	signal: AbortSignal | null | undefined;
}

async function withMockFetch(
	handler: (call: RecordedCall) => Response | Promise<Response>,
	run: (calls: RecordedCall[]) => Promise<void>,
): Promise<void> {
	const orig = globalThis.fetch;
	const calls: RecordedCall[] = [];
	globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
		const url =
			typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
		const call: RecordedCall = {
			url,
			method: init?.method ?? "GET",
			body: init?.body,
			signal: init?.signal,
		};
		calls.push(call);
		return await handler(call);
	}) as typeof fetch;
	try {
		await run(calls);
	} finally {
		globalThis.fetch = orig;
	}
}

class FakeEventSource {
	static instances: FakeEventSource[] = [];
	readonly url: string;
	closed = false;
	onopen: ((ev: Event) => void) | null = null;
	onmessage: ((ev: MessageEvent<string>) => void) | null = null;

	constructor(url: string) {
		this.url = url;
		FakeEventSource.instances.push(this);
	}

	close(): void {
		this.closed = true;
	}

	emitOpen(): void {
		this.onopen?.(new Event("open"));
	}

	emitMessage(data: string): void {
		this.onmessage?.(new MessageEvent("message", { data }));
	}
}

async function withFakeEventSource(run: () => Promise<void>): Promise<void> {
	const orig = globalThis.EventSource;
	FakeEventSource.instances = [];
	globalThis.EventSource = FakeEventSource as unknown as typeof EventSource;
	try {
		await run();
	} finally {
		globalThis.EventSource = orig;
		FakeEventSource.instances = [];
	}
}

function flushMicrotasks(): Promise<void> {
	return new Promise((resolve) => setTimeout(resolve, 0));
}

function makeStatus(overrides?: Partial<UpdateStatus>): UpdateStatus {
	return {
		currentVersion: "0.1.0",
		binaryVersion: "0.1.0",
		commit: "abc1234",
		channel: "release",
		state: "idle",
		config: {
			manifestUrl: "https://dl.muxiaokui.test/releases/latest.json",
			channel: "release",
			autoCheck: true,
		},
		hasUpdate: false,
		...overrides,
	};
}

let passed = 0;

// 1. AppUpdateClient invokes all 8 version/update endpoints with exact contracts & FormData field.
async function testClientEndpoints(): Promise<void> {
	const sampleStatus = makeStatus({ state: "staged" });
	await withMockFetch(
		(call) => {
			if (call.url.endsWith("/api/app/version")) {
				return new Response(
					JSON.stringify({
						service: "muxiaokui-companion",
						version: "0.2.0",
						commit: "def5678",
						buildTime: "2026-12-26T00:00:00Z",
						channel: "release",
						os: "windows",
						arch: "amd64",
					}),
					{ status: 200 },
				);
			}
			if (call.url.endsWith("/api/app/update/config")) {
				return new Response(
					JSON.stringify({ manifestUrl: "", channel: "release", autoCheck: false }),
					{ status: 200 },
				);
			}
			if (call.url.endsWith("/api/app/update/cancel")) {
				return new Response(JSON.stringify({ cancelled: true, status: sampleStatus }), {
					status: 200,
				});
			}
			return new Response(JSON.stringify(sampleStatus), { status: 200 });
		},
		async (calls) => {
			const client = new AppUpdateClient("http://127.0.0.1:18080/");
			assertEqual(client.getBaseUrl(), "http://127.0.0.1:18080", "trimmed baseUrl");
			const ver = await client.getVersion();
			assertEqual(ver.version, "0.2.0", "version response");

			await client.getStatus();
			const saved = await client.saveConfig({
				manifestUrl: "",
				channel: "release",
				autoCheck: false,
			});
			assertEqual(saved.manifestUrl, "", "empty manifestUrl saved");

			await client.check();
			await client.check({ manifestUrl: "https://dl.muxiaokui.test/latest.json" });
			await client.startDownload();
			const cancelRes = await client.cancelDownload();
			assertEqual(cancelRes.cancelled, true, "cancel response");

			const patchFile = new File([new Uint8Array([80, 75, 5, 6])], "patch-0.2.0.mkupdate", {
				type: "application/octet-stream",
			});
			await client.stageLocalPatch(patchFile);
			await client.apply({ relaunchMode: "player" });

			assertEqual(calls.length, 9, "total calls");
			assertEqual(calls[0]?.url, "http://127.0.0.1:18080/api/app/version", "getVersion url");
			assertEqual(calls[1]?.url, "http://127.0.0.1:18080/api/app/update/status", "getStatus url");
			assertEqual(calls[2]?.method, "PUT", "saveConfig method");
			assertEqual(calls[3]?.body, undefined, "empty check body");
			assertEqual(
				calls[4]?.body,
				JSON.stringify({ manifestUrl: "https://dl.muxiaokui.test/latest.json" }),
				"override check body",
			);
			assertEqual(
				calls[5]?.url,
				"http://127.0.0.1:18080/api/app/update/download",
				"startDownload url",
			);
			assertEqual(
				calls[6]?.url,
				"http://127.0.0.1:18080/api/app/update/cancel",
				"cancelDownload url",
			);
			assertEqual(
				calls[7]?.url,
				"http://127.0.0.1:18080/api/app/update/stage-local",
				"stageLocalPatch url",
			);
			assert(calls[7]?.body instanceof FormData, "stageLocalPatch uses FormData");
			const uploaded = calls[7].body.get("file");
			assert(uploaded instanceof File, "FormData field name must be 'file'");
			assertEqual(uploaded.name, "patch-0.2.0.mkupdate", "FormData preserves patch filename");
			assertEqual(calls[8]?.url, "http://127.0.0.1:18080/api/app/update/apply", "apply url");
			assertEqual(calls[8]?.body, JSON.stringify({ relaunchMode: "player" }), "apply body");
		},
	);
	passed += 1;
}
await testClientEndpoints();

// 2. AppUpdateClient surfaces structured ApiClientError codes.
await withMockFetch(
	() =>
		new Response(
			JSON.stringify({
				error: { code: "UPDATE_SIGNATURE_INVALID", message: "签名校验失败" },
			}),
			{ status: 400 },
		),
	async () => {
		const client = new AppUpdateClient("http://127.0.0.1:18080");
		let caught: unknown = null;
		try {
			await client.startDownload();
		} catch (err) {
			caught = err;
		}
		assert(caught instanceof ApiClientError, "throws ApiClientError");
		assertEqual(caught.status, 400, "error status");
		assertEqual(caught.code, "UPDATE_SIGNATURE_INVALID", "error code");
		assertEqual(caught.message, "签名校验失败", "error message");
	},
);
passed += 1;

// 3. Controller handles React 19 StrictMode remount, dispose write-blocking, restart recovery, and validations.
async function testControllerLifecycleAndRestartRecovery(): Promise<void> {
	const priorSucceeded = {
		status: "succeeded" as const,
		fromVersion: "0.0.9",
		targetVersion: "0.1.0",
		rolledBack: false,
		finishedAt: "2026-12-25T10:00:00Z",
	};
	let statusResponse: UpdateStatus | Error = makeStatus({
		state: "staged",
		lastResult: priorSucceeded,
		staged: {
			targetVersion: "0.2.0",
			source: "local",
			components: ["player-dist"],
			voiceDepsChanged: false,
			stagedAt: "2026-12-26T00:00:00Z",
		},
	});
	await withFakeEventSource(async () => {
		await withMockFetch(
			(call) => {
				if (call.url.endsWith("/api/app/update/apply")) {
					return new Response(
						JSON.stringify(makeStatus({ state: "applying", lastResult: priorSucceeded })),
						{ status: 202 },
					);
				}
				if (call.url.endsWith("/api/app/update/config")) {
					return new Response(
						JSON.stringify({ manifestUrl: "", channel: "release", autoCheck: false }),
						{ status: 200 },
					);
				}
				if (statusResponse instanceof Error) {
					throw statusResponse;
				}
				return new Response(JSON.stringify(statusResponse), { status: 200 });
			},
			async (calls) => {
				const ctrl = new AppUpdateController(new AppUpdateClient("http://127.0.0.1:18080"));
				let notifications = 0;
				const unsub = ctrl.subscribe(() => {
					notifications += 1;
				});

				// Simulate React 19 StrictMode double mount (setVisible true -> false -> true AND dispose -> setVisible true).
				ctrl.setVisible(true);
				ctrl.setVisible(false);
				ctrl.dispose();
				ctrl.setVisible(true);
				await flushMicrotasks();
				assertEqual(ctrl.getSnapshot().status?.state, "staged", "StrictMode remount loads status");
				assertEqual(ctrl.getSnapshot().loading, false, "StrictMode remount settles loading");
				assert(notifications > 0, "subscriber stays active across StrictMode remount");

				// Reject disallowed extension, invalid URL, and invalid channel upfront without calling backend.
				const callsBeforeInvalid = calls.length;
				assertEqual(
					await ctrl.stageLocalPatch(new File([new Uint8Array([1])], "bad.exe")),
					false,
					"bad extension rejected",
				);
				assertEqual(ctrl.getSnapshot().feedback?.ok, false, "bad extension feedback");
				assertEqual(
					await ctrl.saveConfig({
						manifestUrl: "http://evil.test/latest.json",
						channel: "release",
						autoCheck: true,
					}),
					null,
					"http url rejected",
				);
				assertEqual(
					await ctrl.saveConfig({
						manifestUrl: "",
						channel: "bad channel!",
						autoCheck: true,
					}),
					null,
					"invalid channel rejected",
				);
				assertEqual(calls.length, callsBeforeInvalid, "validation errors make zero backend calls");

				// Applying locks applyingRestart, silences transient disconnect, and guards validation before feedback overwrite.
				assertEqual(await ctrl.apply("player"), true, "apply accepted");
				assertEqual(ctrl.getSnapshot().applyingRestart, true, "applyingRestart set");
				assertEqual(
					await ctrl.check("http://not-https.test/latest.json"),
					null,
					"check ignored while applyingRestart",
				);
				assertEqual(
					ctrl.getSnapshot().feedback?.ok,
					true,
					"busy guard prevents validation from clobbering restart banner",
				);

				statusResponse = new Error("ECONNREFUSED during restart");
				await ctrl.refresh(false);
				assertEqual(
					ctrl.getSnapshot().applyingRestart,
					true,
					"disconnect preserves applyingRestart",
				);
				assertEqual(ctrl.getSnapshot().feedback?.ok, true, "disconnect silences error feedback");

				// Backend Launch failure falls back to staged with historical succeeded lastResult -> must NOT misreport success.
				statusResponse = makeStatus({ state: "staged", lastResult: priorSucceeded });
				await ctrl.refresh(true);
				assertEqual(
					ctrl.getSnapshot().applyingRestart,
					false,
					"applyingRestart resets on fallback",
				);
				assertEqual(
					ctrl.getSnapshot().feedback,
					null,
					"historical succeeded lastResult does not emit fake success on fallback",
				);

				// Apply again and simulate Launch failure with explicit error while historical succeeded lastResult remains on disk.
				assertEqual(await ctrl.apply("player"), true, "apply before launch error accepted");
				statusResponse = makeStatus({
					state: "staged",
					lastResult: priorSucceeded,
					error: "更新前热备 SQLite 数据库失败",
				});
				await ctrl.refresh(true);
				assertEqual(ctrl.getSnapshot().applyingRestart, false, "applyingRestart resets on error");
				assertEqual(ctrl.getSnapshot().feedback?.ok, false, "launch error surfaces as failure");
				assertEqual(
					ctrl.getSnapshot().feedback?.text,
					"更新前热备 SQLite 数据库失败",
					"historical succeeded lastResult never clobbers new launch error",
				);

				// Apply again and simulate updater writing a NEW lastResult with status="failed".
				assertEqual(await ctrl.apply("player"), true, "apply before failed lastResult accepted");
				statusResponse = makeStatus({
					state: "idle",
					lastResult: {
						status: "failed",
						fromVersion: "0.1.0",
						targetVersion: "0.2.0",
						rolledBack: false,
						message: "等待旧服务端进程退出超时",
						finishedAt: "2026-12-26T00:04:00Z",
					},
				});
				await ctrl.refresh(true);
				assertEqual(ctrl.getSnapshot().applyingRestart, false, "applyingRestart resets on failed");
				assertEqual(ctrl.getSnapshot().feedback?.ok, false, "failed lastResult is error feedback");
				assertEqual(
					ctrl.getSnapshot().feedback?.text,
					"等待旧服务端进程退出超时",
					"failed lastResult message surfaced",
				);

				// Post-restart recovery with NEW succeeded result -> applyingRestart resets & shows version feedback.
				assertEqual(await ctrl.apply("player"), true, "final apply accepted");
				statusResponse = makeStatus({
					currentVersion: "0.2.0",
					state: "idle",
					lastResult: {
						status: "succeeded",
						fromVersion: "0.1.0",
						targetVersion: "0.2.0",
						rolledBack: false,
						finishedAt: "2026-12-26T00:05:00Z",
					},
				});
				await ctrl.refresh(true);
				assertEqual(
					ctrl.getSnapshot().applyingRestart,
					false,
					"applyingRestart resets after reboot",
				);
				assertEqual(
					ctrl.getSnapshot().feedback?.text,
					"已更新至 v0.2.0",
					"reboot success feedback",
				);

				// setAutoCheck sends ONLY { autoCheck } (never echoing manifestUrl/channel so fallback-only builds cannot be cleared),
				// immediately merges saved config into snapshot, and uses clean toggle copy.
				const callsBeforeAutoCheck = calls.length;
				assertEqual(await ctrl.setAutoCheck(false), true, "setAutoCheck(false) succeeds");
				assertEqual(
					ctrl.getSnapshot().status?.config.autoCheck,
					false,
					"setAutoCheck immediately updates snapshot.status.config without waiting for refresh",
				);
				assertEqual(
					ctrl.getSnapshot().feedback?.text,
					"已关闭自动检查更新",
					"setAutoCheck emits toggle-specific feedback instead of legacy source config copy",
				);
				const autoCheckPut = calls
					.slice(callsBeforeAutoCheck)
					.find((c) => c.method === "PUT" && c.url.endsWith("/api/app/update/config"));
				assert(autoCheckPut !== undefined, "setAutoCheck sends PUT /config");
				assertEqual(
					autoCheckPut.body,
					JSON.stringify({ autoCheck: false }),
					"setAutoCheck sends partial payload with only autoCheck",
				);
				await flushMicrotasks();

				// Hidden controller must not fire orphan status refresh after saveConfig.
				ctrl.setVisible(false);
				const callsBeforeHiddenSave = calls.length;
				await ctrl.saveConfig({ manifestUrl: "", channel: "release", autoCheck: false });
				await flushMicrotasks();
				assertEqual(
					calls.length,
					callsBeforeHiddenSave + 1,
					"hidden saveConfig does not fire orphan GET /status",
				);

				// Dispose blocks dangling write operations from firing HTTP requests.
				ctrl.dispose();
				const callsAfterDispose = calls.length;
				assertEqual(await ctrl.check(), null, "disposed check blocked");
				assertEqual(await ctrl.apply("player"), false, "disposed apply blocked");
				assertEqual(calls.length, callsAfterDispose, "disposed controller fires zero HTTP calls");
				unsub();
			},
		);
	});
	passed += 1;
}
await testControllerLifecycleAndRestartRecovery();

// 4. Concurrency races: runOp invalidates in-flight SSE refresh, and interrupted refresh(false) clears loading.
async function testConcurrencyAndRaceProtection(): Promise<void> {
	let resolveSlowRefresh: ((res: Response) => void) | null = null;
	let rejectSecondRefresh: ((err: Error) => void) | null = null;
	let statusCallCount = 0;

	await withMockFetch(
		(call) => {
			if (call.url.endsWith("/api/app/update/check")) {
				return new Response(
					JSON.stringify(
						makeStatus({
							state: "available",
							hasUpdate: true,
							available: {
								version: "0.2.0",
								voiceDepsChanged: false,
								requiredPackageIds: ["web"],
								totalDownloadBytes: 1024,
								signatureVerified: true,
								canAutoDownload: true,
								requiresManualReinstall: false,
							},
						}),
					),
					{ status: 200 },
				);
			}
			statusCallCount += 1;
			if (statusCallCount === 1) {
				return new Promise<Response>((resolve) => {
					resolveSlowRefresh = resolve;
				});
			}
			if (statusCallCount === 2) {
				return new Promise<Response>((_resolve, reject) => {
					rejectSecondRefresh = reject;
				});
			}
			return new Response(JSON.stringify(makeStatus({ state: "checking" })), { status: 200 });
		},
		async () => {
			const ctrl = new AppUpdateController(new AppUpdateClient("http://127.0.0.1:18080"));
			// Scenario A: refresh(true) interrupts refresh(false) and then fails -> loading must reset to false.
			const p1 = ctrl.refresh(false);
			assertEqual(ctrl.getSnapshot().loading, true, "refresh(false) sets loading=true");
			const p2 = ctrl.refresh(true);
			resolveSlowRefresh?.(new Response(JSON.stringify(makeStatus()), { status: 200 }));
			rejectSecondRefresh?.(new Error("502 Bad Gateway"));
			await Promise.all([p1, p2]);
			assertEqual(
				ctrl.getSnapshot().loading,
				false,
				"interrupted refresh(false) resets loading when silent refresh fails",
			);

			// Scenario B: runOp invalidates stale in-flight refresh(true) returning intermediate checking state.
			statusCallCount = 0;
			let resolveStaleGet: ((res: Response) => void) | null = null;
			await withMockFetch(
				(call) => {
					if (call.url.endsWith("/api/app/update/status")) {
						return new Promise<Response>((resolve) => {
							resolveStaleGet = resolve;
						});
					}
					return new Response(
						JSON.stringify(
							makeStatus({
								state: "available",
								hasUpdate: true,
								available: {
									version: "0.2.0",
									voiceDepsChanged: false,
									requiredPackageIds: ["web"],
									totalDownloadBytes: 2048,
									signatureVerified: true,
									canAutoDownload: true,
									requiresManualReinstall: false,
								},
							}),
						),
						{ status: 200 },
					);
				},
				async () => {
					const staleRefresh = ctrl.refresh(true);
					await ctrl.check();
					assertEqual(ctrl.getSnapshot().status?.state, "available", "check sets available state");
					resolveStaleGet?.(
						new Response(JSON.stringify(makeStatus({ state: "checking" })), { status: 200 }),
					);
					await staleRefresh;
					assertEqual(
						ctrl.getSnapshot().status?.state,
						"available",
						"stale in-flight refresh must not overwrite newer check result",
					);
				},
			);

			// Scenario C: setAutoCheck while busy does not cancel an in-flight refresh or clobber active feedback.
			let resolveBusyCheck: ((res: Response) => void) | null = null;
			await withMockFetch(
				(call) => {
					if (call.url.endsWith("/api/app/update/check")) {
						return new Promise<Response>((resolve) => {
							resolveBusyCheck = resolve;
						});
					}
					if (call.url.endsWith("/api/app/update/config")) {
						return new Response(
							JSON.stringify({
								manifestUrl: "https://dl.muxiaokui.test/releases/latest.json",
								channel: "release",
								autoCheck: false,
							}),
							{ status: 200 },
						);
					}
					return new Response(JSON.stringify(makeStatus()), { status: 200 });
				},
				async () => {
					const checkPromise = ctrl.check();
					assertEqual(ctrl.getSnapshot().busy, true, "check holds busy=true");
					assertEqual(await ctrl.setAutoCheck(false), true, "setAutoCheck succeeds during busy");
					assertEqual(
						ctrl.getSnapshot().status?.config.autoCheck,
						false,
						"setAutoCheck merges new config during busy",
					);
					assertEqual(
						ctrl.getSnapshot().feedback,
						null,
						"setAutoCheck does not inject competing feedback while busy op is running",
					);
					resolveBusyCheck?.(new Response(JSON.stringify(makeStatus()), { status: 200 }));
					await checkPromise;
					assertEqual(
						ctrl.getSnapshot().feedback?.text,
						"当前已是最新版本 v0.1.0",
						"busy check feedback completes intact",
					);
				},
			);
			ctrl.dispose();
		},
	);
	passed += 1;
}
await testConcurrencyAndRaceProtection();

// 5. SSE baseUrl, reconnect onopen, event filtering, close cleanup, serial polling, and copyFallbackUrl fallback.
async function testSSEPollingAndCopyFallback(): Promise<void> {
	let currentStatus = makeStatus({
		state: "downloading",
		progress: {
			completedFiles: 0,
			totalFiles: 1,
			downloadedBytes: 512,
			totalBytes: 1024,
			percent: 50,
		},
	});
	const origSetTimeout = globalThis.setTimeout;
	const origClearTimeout = globalThis.clearTimeout;
	const pollTimers: Array<{ id: number; fn: () => void; cleared: boolean }> = [];
	let nextTimerId = 90000;
	globalThis.setTimeout = ((fn: TimerHandler, delay?: number, ...args: unknown[]) => {
		if (delay === 1500 && typeof fn === "function") {
			const entry = { id: ++nextTimerId, fn: fn as () => void, cleared: false };
			pollTimers.push(entry);
			return entry.id as unknown as ReturnType<typeof setTimeout>;
		}
		return origSetTimeout(fn, delay, ...args);
	}) as typeof setTimeout;
	globalThis.clearTimeout = ((id?: ReturnType<typeof setTimeout>) => {
		const hit = pollTimers.find((t) => t.id === (id as unknown as number));
		if (hit) {
			hit.cleared = true;
			return;
		}
		origClearTimeout(id);
	}) as typeof clearTimeout;

	try {
		await withFakeEventSource(async () => {
			await withMockFetch(
				() => new Response(JSON.stringify(currentStatus), { status: 200 }),
				async (calls) => {
					const ctrl = new AppUpdateController(new AppUpdateClient("http://127.0.0.1:18080/"));
					ctrl.setVisible(true);
					await flushMicrotasks();

					assertEqual(FakeEventSource.instances.length, 1, "opened single EventSource");
					const es = FakeEventSource.instances[0];
					assert(es !== undefined, "EventSource instance present");
					assertEqual(
						es.url,
						"http://127.0.0.1:18080/api/pet/events",
						"SSE respects AppUpdateClient baseUrl",
					);
					assertEqual(pollTimers.length, 1, "downloading schedules one serial poll timer");
					assertEqual(pollTimers[0]?.cleared, false, "first poll timer active");

					// Trigger serial poll tick -> fetches once and reschedules next poll after completion.
					const beforePollCalls = calls.length;
					pollTimers[0]?.fn();
					await flushMicrotasks();
					assertEqual(calls.length, beforePollCalls + 1, "serial poll triggers one silent refresh");
					assertEqual(
						pollTimers.length,
						2,
						"serial poll reschedules after previous fetch finishes",
					);

					// First open does not trigger redundant refresh; reconnect open DOES trigger refresh.
					const initialCalls = calls.length;
					es.emitOpen();
					await flushMicrotasks();
					assertEqual(calls.length, initialCalls, "initial SSE open does not double-fetch");
					es.emitOpen();
					await flushMicrotasks();
					assertEqual(calls.length, initialCalls + 1, "SSE reconnect triggers silent refresh");

					// Unrelated SSE event ignored; app_update_changed triggers refresh and stops polling on idle.
					es.emitMessage(JSON.stringify({ type: "pet_state_changed" }));
					await flushMicrotasks();
					assertEqual(calls.length, initialCalls + 1, "unrelated SSE event ignored");
					currentStatus = makeStatus({ state: "idle" });
					es.emitMessage(JSON.stringify({ type: "app_update_changed" }));
					await flushMicrotasks();
					assertEqual(calls.length, initialCalls + 2, "app_update_changed triggers refresh");
					assertEqual(ctrl.getSnapshot().status?.state, "idle", "SSE refreshed to idle");
					assertEqual(
						pollTimers[pollTimers.length - 1]?.cleared,
						true,
						"idle cancels active poll timer",
					);

					// copyFallbackUrl ignores empty URL and degrades cleanly when clipboard/DOM unavailable.
					await ctrl.copyFallbackUrl("   ");
					assertEqual(ctrl.getSnapshot().feedback, null, "empty copy url is no-op");
					await ctrl.copyFallbackUrl("https://dl.muxiaokui.test/releases");
					assertEqual(
						ctrl.getSnapshot().feedback?.ok,
						false,
						"unavailable clipboard surfaces fallback",
					);
					assert(
						ctrl.getSnapshot().feedback?.text.includes("https://dl.muxiaokui.test/releases"),
						"fallback feedback includes raw URL for manual copy",
					);

					ctrl.setVisible(false);
					assertEqual(es.closed, true, "setVisible(false) closes EventSource");
				},
			);
		});
	} finally {
		globalThis.setTimeout = origSetTimeout;
		globalThis.clearTimeout = origClearTimeout;
	}
	passed += 1;
}
await testSSEPollingAndCopyFallback();

// 6. Formatters, version/timestamp helpers, busy state, and summary helper cover all update states.
assertEqual(formatUpdateVersion("0.2.0"), "v0.2.0", "plain version prefixed");
assertEqual(formatUpdateVersion("v0.2.0"), "v0.2.0", "lowercase v not duplicated");
assertEqual(formatUpdateVersion("V0.2.0"), "v0.2.0", "uppercase V normalized");
assertEqual(formatUpdateVersion(""), "--", "empty version placeholder");
assertEqual(formatUpdateVersion("local-patch"), "本地更新包", "local-patch label");
assertEqual(formatUpdateTimestamp("2026-12-26T00:00:00Z").length, 19, "RFC3339 formatted locally");
assertEqual(formatUpdateTimestamp("not-a-date"), "not-a-date", "unparseable timestamp passthrough");
assertEqual(formatUpdateBytes(0), "0 B", "0 B");
assertEqual(formatUpdateBytes(512), "512 B", "512 B");
assertEqual(formatUpdateBytes(1536), "1.5 KB", "1.5 KB");
assertEqual(formatUpdateBytes(1024 * 1024 * 12.5), "12.50 MB", "12.50 MB");

assertEqual(formatUpdateComponentLabel("player-dist"), "桌宠界面", "player-dist label");
assertEqual(formatUpdateComponentLabel("server"), "核心服务程序", "server label");
assertEqual(formatUpdateComponentLabel("custom-id"), "custom-id", "unknown component passthrough");

assertEqual(isUpdateBusyState("downloading"), true, "downloading busy");
assertEqual(isUpdateBusyState("staging"), true, "staging busy");
assertEqual(isUpdateBusyState("applying"), true, "applying busy");
assertEqual(isUpdateBusyState("staged"), false, "staged not busy");
assertEqual(isUpdateBusyState("idle"), false, "idle not busy");

assertEqual(describeUpdateSummary(null).tone, "idle", "null tone");
assertEqual(
	describeUpdateSummary(
		makeStatus({
			state: "downloading",
			progress: {
				completedFiles: 1,
				totalFiles: 3,
				downloadedBytes: 1024,
				totalBytes: 2048,
				percent: 50,
			},
		}),
	).badge,
	"下载中 50%",
	"downloading badge",
);
assertEqual(
	describeUpdateSummary(
		makeStatus({
			state: "available",
			hasUpdate: true,
			available: {
				version: "0.2.0",
				voiceDepsChanged: false,
				requiredPackageIds: ["web"],
				totalDownloadBytes: 1048576,
				signatureVerified: false,
				canAutoDownload: false,
				requiresManualReinstall: false,
			},
		}),
	).tone,
	"warning",
	"unsigned warning tone",
);
assertEqual(
	describeUpdateSummary(
		makeStatus({
			state: "available",
			hasUpdate: true,
			available: {
				version: "0.3.0",
				voiceDepsChanged: false,
				requiredPackageIds: ["web"],
				totalDownloadBytes: 1048576,
				signatureVerified: true,
				canAutoDownload: false,
				requiresManualReinstall: true,
				incompatibleReason: "需要完整包覆盖",
			},
		}),
	).detail,
	"需要完整包覆盖",
	"incompatible reason detail",
);
assertEqual(
	describeUpdateSummary(
		makeStatus({
			state: "idle",
			lastResult: {
				status: "rolled_back",
				fromVersion: "0.1.0",
				targetVersion: "0.2.0",
				rolledBack: true,
				finishedAt: "2026-12-26T00:00:00Z",
			},
		}),
	).badge,
	"已自动回滚",
	"rolled back badge",
);
assertEqual(
	describeUpdateSummary(
		makeStatus({
			state: "staged",
			staged: {
				targetVersion: "0.2.0",
				source: "online",
				components: ["player-dist"],
				voiceDepsChanged: false,
				stagedAt: "2026-12-26T00:00:00Z",
			},
		}),
	).tone,
	"success",
	"staged success tone",
);
assertEqual(
	describeUpdateSummary(makeStatus({ hasUpdateSource: false })).detail,
	"可导入本地更新包进行升级",
	"explicit hasUpdateSource=false overrides config.manifestUrl hint",
);
passed += 1;

// 5. validateLocalPatchFileName and validateManifestUrlInput enforce strict boundaries.
assertEqual(validateLocalPatchFileName("muxiaokui-patch-0.2.0.mkupdate"), null, ".mkupdate valid");
assertEqual(validateLocalPatchFileName("PATCH.ZIP"), null, ".ZIP valid");
assert(validateLocalPatchFileName("") !== null, "empty file rejected");
assert(validateLocalPatchFileName("malware.exe") !== null, ".exe rejected");

assertEqual(validateManifestUrlInput(""), null, "empty manifestUrl allowed to clear");
assertEqual(validateManifestUrlInput("   "), null, "whitespace manifestUrl allowed");
assertEqual(
	validateManifestUrlInput("https://dl.muxiaokui.test/releases/latest.json"),
	null,
	"public https url valid",
);
assertEqual(
	validateManifestUrlInput("https://fc.example.com/latest.json"),
	null,
	"public domain starting with fc valid",
);
assertEqual(
	validateManifestUrlInput("https://fd-cdn.example.com/latest.json"),
	null,
	"public domain starting with fd valid",
);

for (const bad of [
	"not-a-url",
	"http://dl.muxiaokui.test/latest.json",
	"https://user:pass@dl.muxiaokui.test/latest.json",
	"https://localhost/latest.json",
	"https://sub.localhost/latest.json",
	"https://127.0.0.1/latest.json",
	"https://10.0.0.5/latest.json",
	"https://100.64.0.1/latest.json",
	"https://169.254.169.254/latest/meta-data",
	"https://172.16.0.1/latest.json",
	"https://192.168.1.1/latest.json",
	"https://224.0.0.1/latest.json",
	"https://255.255.255.255/latest.json",
	"https://[::1]/latest.json",
	"https://[::ffff:127.0.0.1]/latest.json",
	"https://[fc00::1]/latest.json",
	"https://[fd12:3456::1]/latest.json",
	"https://[fe80::1]/latest.json",
	"https://[ff02::1]/latest.json",
	"https://metadata.google.internal/latest.json",
]) {
	assert(validateManifestUrlInput(bad) !== null, `expected rejected: ${bad}`);
}
passed += 1;

console.log(`PASS: shared/src/appUpdate.test.ts (${passed} test suites passed)`);
