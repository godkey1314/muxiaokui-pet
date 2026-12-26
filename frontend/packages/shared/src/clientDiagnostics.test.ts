import {
	createClientDiagnosticsReporter,
	installGlobalDiagnosticsHandlers,
} from "./clientDiagnostics.ts";
import type { ClientDiagnosticEvent } from "./protocol.ts";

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

async function runSuite(name: string, fn: () => void | Promise<void>): Promise<void> {
	try {
		await fn();
		passed += 1;
	} catch (err) {
		const detail = err instanceof Error ? err.message : String(err);
		throw new Error(`[${name}] ${detail}`);
	}
}

interface ScheduledTimer {
	id: number;
	delay: number;
	callback: () => void;
	cleared: boolean;
}

function withFakeTimers<T>(
	fn: (clock: {
		timers: ScheduledTimer[];
		runNext: () => boolean;
		activeCount: () => number;
	}) => T,
): T {
	const origSetTimeout = globalThis.setTimeout;
	const origClearTimeout = globalThis.clearTimeout;
	const timers: ScheduledTimer[] = [];
	let nextId = 1;

	const fakeSetTimeout = ((handler: TimerHandler, timeout?: number) => {
		const entry: ScheduledTimer = {
			id: nextId++,
			delay: Number(timeout ?? 0),
			callback: () => {
				if (typeof handler === "function") {
					handler();
				}
			},
			cleared: false,
		};
		timers.push(entry);
		return entry.id as unknown as ReturnType<typeof globalThis.setTimeout>;
	}) as typeof globalThis.setTimeout;

	const fakeClearTimeout = ((handle: ReturnType<typeof globalThis.setTimeout>) => {
		const id = Number(handle);
		const found = timers.find((t) => t.id === id);
		if (found) {
			found.cleared = true;
		}
	}) as typeof globalThis.clearTimeout;

	globalThis.setTimeout = fakeSetTimeout;
	globalThis.clearTimeout = fakeClearTimeout;
	try {
		return fn({
			timers,
			runNext: () => {
				const pending = timers.find((t) => !t.cleared);
				if (!pending) {
					return false;
				}
				pending.cleared = true;
				pending.callback();
				return true;
			},
			activeCount: () => timers.filter((t) => !t.cleared).length,
		});
	} finally {
		globalThis.setTimeout = origSetTimeout;
		globalThis.clearTimeout = origClearTimeout;
	}
}

function withFakeWindow<T>(
	fn: (target: {
		dispatch: (type: string, ev: object) => void;
		listenerCount: (type: string) => number;
	}) => T,
): T {
	const descriptor = Object.getOwnPropertyDescriptor(globalThis, "window");
	const listeners = new Map<string, Set<(ev: Event) => void>>();
	const fakeWindow = {
		addEventListener(type: string, listener: EventListenerOrEventListenerObject) {
			if (typeof listener !== "function") {
				return;
			}
			let bucket = listeners.get(type);
			if (!bucket) {
				bucket = new Set();
				listeners.set(type, bucket);
			}
			bucket.add(listener);
		},
		removeEventListener(type: string, listener: EventListenerOrEventListenerObject) {
			if (typeof listener !== "function") {
				return;
			}
			listeners.get(type)?.delete(listener);
		},
	} as unknown as Window & typeof globalThis;

	Object.defineProperty(globalThis, "window", {
		configurable: true,
		writable: true,
		value: fakeWindow,
	});
	try {
		return fn({
			dispatch: (type, ev) => {
				for (const listener of listeners.get(type) ?? []) {
					listener(ev as unknown as Event);
				}
			},
			listenerCount: (type) => listeners.get(type)?.size ?? 0,
		});
	} finally {
		if (descriptor) {
			Object.defineProperty(globalThis, "window", descriptor);
		} else {
			Reflect.deleteProperty(globalThis, "window");
		}
	}
}

function makeEvent(
	overrides: Partial<ClientDiagnosticEvent> & Pick<ClientDiagnosticEvent, "level" | "event">,
): ClientDiagnosticEvent {
	return {
		category: "",
		...overrides,
	};
}

await runSuite("info and warn events delay-flush in batches clamped to max 16", () => {
	withFakeTimers((clock) => {
		const batches: Array<readonly ClientDiagnosticEvent[]> = [];
		const reporter = createClientDiagnosticsReporter({
			api: {
				reportDiagnosticEvents: async (events) => {
					batches.push(events);
					return { accepted: events.length };
				},
			},
			defaultCategory: "studio",
			batchSize: 50,
			flushDelayMs: 250,
		});

		reporter.enqueue(makeEvent({ level: "info", event: "boot_1" }));
		reporter.enqueue(makeEvent({ level: "warn", event: "warn_2" }));
		assertEqual(batches.length, 0, "info/warn should not flush synchronously");
		assertEqual(reporter.getQueuedCount(), 2, "two events queued before delay");
		assertEqual(clock.activeCount(), 1, "single delay timer scheduled");
		assertEqual(clock.timers[0]?.delay, 250, "uses configured flushDelayMs");

		assertEqual(clock.runNext(), true, "delay timer executes");
		assertEqual(batches.length, 1, "timer flushes queued info/warn batch");
		assertEqual(batches[0]?.length, 2, "both events sent in one batch");
		assertEqual(reporter.getQueuedCount(), 0, "queue drained after flush");

		for (let i = 1; i <= 18; i++) {
			reporter.enqueue(makeEvent({ level: "info", event: `ev_${i}` }));
		}
		assertEqual(batches.length, 2, "reaching clamped batchSize=16 flushes immediately");
		assertEqual(batches[1]?.length, 16, "batchSize is clamped to <= 16");
		assertEqual(reporter.getQueuedCount(), 2, "overflowing events wait in queue");

		assertEqual(clock.runNext(), true, "remaining batch flushes on timer");
		assertEqual(batches.length, 3, "third batch emitted");
		assertEqual(batches[2]?.length, 2, "remaining 2 events flushed");
		assertEqual(reporter.getQueuedCount(), 0, "queue empty after second flush");
		reporter.dispose();
	});
});

await runSuite("error events flush immediately together with pending warnings", () => {
	withFakeTimers((clock) => {
		const batches: Array<readonly ClientDiagnosticEvent[]> = [];
		const reporter = createClientDiagnosticsReporter({
			api: {
				reportDiagnosticEvents: async (events) => {
					batches.push(events);
					return { accepted: events.length };
				},
			},
			defaultCategory: "studio",
			flushDelayMs: 400,
		});

		reporter.enqueue(makeEvent({ level: "warn", event: "pre_warn" }));
		assertEqual(batches.length, 0, "warn remains pending");
		assertEqual(clock.activeCount(), 1, "timer armed for warn");

		reporter.enqueue(makeEvent({ level: "error", event: "boom", detail: "bad state" }));
		assertEqual(batches.length, 1, "error flushes immediately");
		assertEqual(clock.activeCount(), 0, "pending timer cleared on immediate flush");
		assertEqual(reporter.getQueuedCount(), 0, "queue empty after error flush");
		assertEqual(batches[0]?.[0]?.event, "pre_warn", "pending warn flushed first");
		assertEqual(batches[0]?.[1]?.event, "boom", "error event included in same batch");
		reporter.dispose();
	});
});

await runSuite(
	"maxQueueSize drops oldest events when full, and default batch=16 prevents hitting 64",
	() => {
		withFakeTimers((clock) => {
			const boundedBatches: Array<readonly ClientDiagnosticEvent[]> = [];
			const bounded = createClientDiagnosticsReporter({
				api: {
					reportDiagnosticEvents: async (events) => {
						boundedBatches.push(events);
						return { accepted: events.length };
					},
				},
				maxQueueSize: 3,
				batchSize: 16,
			});

			for (let i = 1; i <= 5; i++) {
				bounded.enqueue(makeEvent({ level: "info", event: `drop_${i}` }));
			}
			assertEqual(bounded.getQueuedCount(), 3, "queue capped at maxQueueSize=3");
			bounded.flush();
			assertEqual(boundedBatches.length, 1, "bounded reporter flushed once");
			assertEqual(
				boundedBatches[0]?.map((e) => e.event).join(","),
				"drop_3,drop_4,drop_5",
				"oldest events dropped, newest retained",
			);
			bounded.dispose();

			const defaultBatches: Array<readonly ClientDiagnosticEvent[]> = [];
			const defaults = createClientDiagnosticsReporter({
				api: {
					reportDiagnosticEvents: async (events) => {
						defaultBatches.push(events);
						return { accepted: events.length };
					},
				},
			});

			for (let i = 1; i <= 70; i++) {
				defaults.enqueue(makeEvent({ level: "info", event: `def_${i}` }));
			}
			assertEqual(
				defaultBatches.length,
				4,
				"default batchSize=16 synchronously flushes 4 batches across 70 events",
			);
			assertEqual(defaults.getQueuedCount(), 6, "remaining 6 events wait for delay flush");
			assertEqual(clock.activeCount(), 1, "timer scheduled for remaining 6 events");
			defaults.flush();
			assertEqual(defaultBatches.length, 5, "manual flush emits last 6 events");
			assertEqual(defaultBatches[4]?.length, 6, "last batch contains events 65..70");
			assertEqual(
				defaultBatches[0]?.[0]?.event,
				"def_1",
				"no event dropped before sync batch flush",
			);
			defaults.dispose();
		});
	},
);

await runSuite(
	"default category fills blanks while explicit category and timestamp are preserved",
	() => {
		const batches: Array<readonly ClientDiagnosticEvent[]> = [];
		const send = async (events: readonly ClientDiagnosticEvent[]) => {
			batches.push(events);
			return { accepted: events.length };
		};

		const fallbackReporter = createClientDiagnosticsReporter({
			api: { reportDiagnosticEvents: send },
			defaultCategory: "   ",
		});
		fallbackReporter.enqueue({ level: "error", category: "   ", event: "blank_cat" });
		fallbackReporter.enqueue({
			level: "error",
			category: "audio",
			event: "explicit_cat",
			timestampMs: 123456,
		});
		fallbackReporter.dispose();

		const studioReporter = createClientDiagnosticsReporter({
			api: { reportDiagnosticEvents: send },
			defaultCategory: " studio ",
		});
		studioReporter.enqueue({ level: "error", category: "", event: "studio_cat" });
		studioReporter.dispose();

		assertEqual(batches[0]?.[0]?.category, "player", "blank defaultCategory falls back to player");
		assert(
			typeof batches[0]?.[0]?.timestampMs === "number",
			"missing timestampMs is filled automatically",
		);
		assertEqual(batches[1]?.[0]?.category, "audio", "explicit category overrides default");
		assertEqual(batches[1]?.[0]?.timestampMs, 123456, "explicit timestampMs preserved");
		assertEqual(
			batches[2]?.[0]?.category,
			"studio",
			"trimmed defaultCategory fills empty category",
		);
	},
);

await runSuite("async rejections and sync throws from transport are swallowed safely", async () => {
	let calls = 0;
	const asyncRejectReporter = createClientDiagnosticsReporter({
		api: {
			reportDiagnosticEvents: async () => {
				calls += 1;
				throw new Error("async network failure");
			},
		},
	});
	asyncRejectReporter.enqueue(makeEvent({ level: "error", event: "async_fail" }));
	await Promise.resolve();
	await new Promise<void>((resolve) => {
		globalThis.setTimeout(resolve, 0);
	});
	assertEqual(calls, 1, "async reject transport invoked once without leaking");
	asyncRejectReporter.dispose();

	let syncCalls = 0;
	const syncThrowReporter = createClientDiagnosticsReporter({
		api: {
			reportDiagnosticEvents: () => {
				syncCalls += 1;
				throw new Error("sync failure");
			},
		},
	});
	syncThrowReporter.enqueue(makeEvent({ level: "error", event: "sync_fail_1" }));
	syncThrowReporter.enqueue(makeEvent({ level: "error", event: "sync_fail_2" }));
	assertEqual(syncCalls, 2, "sync throw swallowed and reporter stays usable");
	syncThrowReporter.dispose();
});

await runSuite("dispose clears timer, drops queue, and ignores subsequent events", () => {
	withFakeTimers((clock) => {
		const batches: Array<readonly ClientDiagnosticEvent[]> = [];
		const reporter = createClientDiagnosticsReporter({
			api: {
				reportDiagnosticEvents: async (events) => {
					batches.push(events);
					return { accepted: events.length };
				},
			},
			flushDelayMs: 500,
		});

		reporter.enqueue(makeEvent({ level: "info", event: "pending_before_dispose" }));
		assertEqual(clock.activeCount(), 1, "timer active before dispose");
		assertEqual(reporter.getQueuedCount(), 1, "event queued before dispose");

		reporter.dispose();
		assertEqual(clock.activeCount(), 0, "timer cleared on dispose");
		assertEqual(reporter.getQueuedCount(), 0, "queue cleared on dispose");

		reporter.flush();
		reporter.enqueue(makeEvent({ level: "error", event: "after_dispose" }));
		assertEqual(reporter.getQueuedCount(), 0, "enqueue ignored after dispose");
		assertEqual(batches.length, 0, "no batch emitted after dispose");
	});
});

await runSuite(
	"installGlobalDiagnosticsHandlers captures window errors, rejections, and pagehide then cleans up",
	() => {
		const noWindowCleanup = installGlobalDiagnosticsHandlers(
			{ enqueue: () => {}, flush: () => {} },
			"studio",
		);
		noWindowCleanup();

		withFakeWindow((win) => {
			const events: ClientDiagnosticEvent[] = [];
			let flushCount = 0;
			const cleanup = installGlobalDiagnosticsHandlers(
				{
					enqueue: (ev) => events.push(ev),
					flush: () => {
						flushCount += 1;
					},
				},
				"studio",
			);

			assertEqual(win.listenerCount("error"), 1, "error listener registered");
			assertEqual(
				win.listenerCount("unhandledrejection"),
				1,
				"unhandledrejection listener registered",
			);
			assertEqual(win.listenerCount("pagehide"), 1, "pagehide listener registered");

			win.dispatch("error", {
				message: "x".repeat(600),
				error: null,
				filename: "C:\\app\\assets\\bundle.js",
				lineno: 42,
				colno: 7,
			});
			win.dispatch("error", {
				message: "",
				error: new TypeError("bad arg"),
				filename: "https://localhost/assets/main.js",
				lineno: 0,
				colno: 0,
			});

			const circular: Record<string, unknown> = {};
			circular.self = circular;
			win.dispatch("unhandledrejection", { reason: new RangeError("out of range") });
			win.dispatch("unhandledrejection", { reason: "plain rejection" });
			win.dispatch("unhandledrejection", { reason: { code: "E_FAIL" } });
			win.dispatch("unhandledrejection", { reason: circular });
			win.dispatch("pagehide", {});

			assertEqual(events.length, 6, "captured 2 window errors and 4 rejections");
			assertEqual(events[0]?.event, "window_error", "first event is window_error");
			assertEqual(events[0]?.category, "studio", "category propagated");
			assertEqual(events[0]?.detail?.length, 500, "detail truncated to 500 chars");
			assertEqual(events[0]?.meta?.filename, "bundle.js", "Windows path trimmed to basename");
			assertEqual(events[0]?.meta?.lineno, 42, "lineno recorded");
			assertEqual(events[0]?.meta?.colno, 7, "colno recorded");
			assertEqual(
				events[1]?.detail,
				"TypeError: bad arg",
				"falls back to ev.error when message empty",
			);
			assertEqual(events[1]?.meta?.filename, "main.js", "URL path trimmed to basename");
			assertEqual(events[1]?.meta?.lineno, undefined, "falsy lineno omitted as undefined");
			assertEqual(events[2]?.detail, "RangeError: out of range", "Error reason normalized");
			assertEqual(events[3]?.detail, "plain rejection", "string reason normalized");
			assertEqual(events[4]?.detail, '{"code":"E_FAIL"}', "plain object reason serialized");
			assertEqual(
				events[5]?.detail,
				"[object Object]",
				"circular object reason falls back to String()",
			);
			assertEqual(flushCount, 1, "pagehide triggered flush");

			cleanup();
			assertEqual(win.listenerCount("error"), 0, "error listener removed");
			assertEqual(
				win.listenerCount("unhandledrejection"),
				0,
				"unhandledrejection listener removed",
			);
			assertEqual(win.listenerCount("pagehide"), 0, "pagehide listener removed");

			win.dispatch("error", { message: "after cleanup", error: null });
			win.dispatch("unhandledrejection", { reason: "after cleanup" });
			win.dispatch("pagehide", {});
			assertEqual(events.length, 6, "no events captured after cleanup");
			assertEqual(flushCount, 1, "no flush triggered after cleanup");
		});
	},
);

runSuite("error dedupe, immediate rate limit, and flush(drainAll) drain queued items", () => {
	const batches: (readonly ClientDiagnosticEvent[])[] = [];
	const reporter = createClientDiagnosticsReporter({
		api: {
			reportDiagnosticEvents: async (batch) => {
				batches.push(batch);
				return { accepted: batch.length };
			},
		},
		defaultCategory: "studio",
		maxQueueSize: 64,
		batchSize: 16,
		flushDelayMs: 60_000,
	});

	try {
		reporter.enqueue({ level: "error", category: "studio", event: "loop_err", detail: "boom" });
		reporter.enqueue({ level: "error", category: "studio", event: "loop_err", detail: "boom" });
		assertEqual(batches.length, 1, "duplicate error within window suppressed");
		assertEqual(batches[0]?.length, 1, "only first duplicate sent");

		for (let i = 1; i <= 7; i++) {
			reporter.enqueue({
				level: "error",
				category: "studio",
				event: "distinct_err",
				detail: `err-${i}`,
			});
		}
		assertEqual(batches.length, 5, "immediate error flush capped at 5 per window");
		assertEqual(reporter.getQueuedCount(), 3, "excess distinct errors queued for batching");

		for (let i = 0; i < 10; i++) {
			reporter.enqueue({ level: "info", category: "studio", event: `info_${i}` });
		}
		assertEqual(reporter.getQueuedCount(), 13, "13 items queued before drainAll");
		reporter.flush(true);
		assertEqual(reporter.getQueuedCount(), 0, "flush(true) drains queue completely");
		assertEqual(batches.length, 6, "flush(true) dispatched queued batch");
		assertEqual(batches[5]?.length, 13, "drained batch contains all 13 items");
	} finally {
		reporter.dispose();
	}
});

console.log(`PASS: shared/src/clientDiagnostics.test.ts (${passed} test suites passed)`);
