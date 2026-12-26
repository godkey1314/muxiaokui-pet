import {
	CHAT_HEARTBEAT_INTERVAL_MS,
	CHAT_HEARTBEAT_PROBE_TIMEOUT_MS,
	CHAT_STREAM_FLUSH_INTERVAL_MS,
	CHAT_VISIBILITY_PROBE_TIMEOUT_MS,
	CHAT_VISIBILITY_STALE_THRESHOLD_MS,
	ChatHeartbeatMonitor,
	ChatStreamAccumulator,
	resolveDefaultChatWSUrl,
} from "./chatStreamAndHeartbeat.ts";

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
		const detail = err instanceof Error ? err.message : String(err);
		throw new Error(`[${name}] ${detail}`);
	}
}

interface FakeTimerEntry {
	id: number;
	kind: "timeout" | "interval";
	delayMs: number;
	fireAt: number;
	callback: () => void;
}

interface FakeClockHandle {
	now(): number;
	advanceBy(ms: number): void;
	jumpWallClockOnly(ms: number): void;
	fireDueTimersOnce(): void;
	activeTimerCount(): number;
	restore(): void;
}

function installFakeClock(initialNowMs = 1_000_000): FakeClockHandle {
	let nowMs = initialNowMs;
	let nextId = 1;
	const timers = new Map<number, FakeTimerEntry>();

	const origDateNow = Date.now;
	const origSetTimeout = globalThis.setTimeout;
	const origClearTimeout = globalThis.clearTimeout;
	const origSetInterval = globalThis.setInterval;
	const origClearInterval = globalThis.clearInterval;

	const toDelay = (delay?: number): number => {
		const n = typeof delay === "number" && Number.isFinite(delay) ? delay : 0;
		return Math.max(0, n);
	};

	const toCallback = (handler: TimerHandler, args: unknown[]): (() => void) => {
		if (typeof handler !== "function") {
			throw new Error("String timer handlers are not supported in FakeClock");
		}
		return () => {
			(handler as (...cbArgs: unknown[]) => void)(...args);
		};
	};

	const fakeSetTimeout = (handler: TimerHandler, timeout?: number, ...args: unknown[]): number => {
		const id = nextId++;
		const delayMs = toDelay(timeout);
		timers.set(id, {
			id,
			kind: "timeout",
			delayMs,
			fireAt: nowMs + delayMs,
			callback: toCallback(handler, args),
		});
		return id;
	};

	const fakeClearTimeout = (id?: number): void => {
		if (typeof id === "number") {
			timers.delete(id);
		}
	};

	const fakeSetInterval = (handler: TimerHandler, timeout?: number, ...args: unknown[]): number => {
		const id = nextId++;
		const delayMs = toDelay(timeout);
		timers.set(id, {
			id,
			kind: "interval",
			delayMs,
			fireAt: nowMs + delayMs,
			callback: toCallback(handler, args),
		});
		return id;
	};

	const fakeClearInterval = (id?: number): void => {
		if (typeof id === "number") {
			timers.delete(id);
		}
	};

	Date.now = () => nowMs;
	Object.defineProperty(globalThis, "setTimeout", {
		value: fakeSetTimeout,
		configurable: true,
		writable: true,
	});
	Object.defineProperty(globalThis, "clearTimeout", {
		value: fakeClearTimeout,
		configurable: true,
		writable: true,
	});
	Object.defineProperty(globalThis, "setInterval", {
		value: fakeSetInterval,
		configurable: true,
		writable: true,
	});
	Object.defineProperty(globalThis, "clearInterval", {
		value: fakeClearInterval,
		configurable: true,
		writable: true,
	});

	const nextDueBefore = (targetMs: number): FakeTimerEntry | null => {
		let best: FakeTimerEntry | null = null;
		for (const entry of timers.values()) {
			if (entry.fireAt > targetMs) {
				continue;
			}
			if (
				best === null ||
				entry.fireAt < best.fireAt ||
				(entry.fireAt === best.fireAt && entry.id < best.id)
			) {
				best = entry;
			}
		}
		return best;
	};

	return {
		now: () => nowMs,
		advanceBy(ms: number): void {
			const target = nowMs + ms;
			for (;;) {
				const due = nextDueBefore(target);
				if (due === null) {
					break;
				}
				nowMs = Math.max(nowMs, due.fireAt);
				if (due.kind === "timeout") {
					timers.delete(due.id);
				} else {
					due.fireAt = nowMs + due.delayMs;
				}
				due.callback();
			}
			nowMs = target;
		},
		jumpWallClockOnly(ms: number): void {
			nowMs += ms;
		},
		fireDueTimersOnce(): void {
			const dueIds = Array.from(timers.values())
				.filter((t) => t.fireAt <= nowMs)
				.sort((a, b) => a.fireAt - b.fireAt || a.id - b.id)
				.map((t) => t.id);
			for (const id of dueIds) {
				const entry = timers.get(id);
				if (!entry) {
					continue;
				}
				if (entry.kind === "timeout") {
					timers.delete(id);
				} else {
					entry.fireAt = nowMs + entry.delayMs;
				}
				entry.callback();
			}
		},
		activeTimerCount: () => timers.size,
		restore(): void {
			timers.clear();
			Date.now = origDateNow;
			Object.defineProperty(globalThis, "setTimeout", {
				value: origSetTimeout,
				configurable: true,
				writable: true,
			});
			Object.defineProperty(globalThis, "clearTimeout", {
				value: origClearTimeout,
				configurable: true,
				writable: true,
			});
			Object.defineProperty(globalThis, "setInterval", {
				value: origSetInterval,
				configurable: true,
				writable: true,
			});
			Object.defineProperty(globalThis, "clearInterval", {
				value: origClearInterval,
				configurable: true,
				writable: true,
			});
		},
	};
}

function withGlobalProperty(key: "document" | "window", value: unknown, fn: () => void): void {
	const existed = Object.prototype.hasOwnProperty.call(globalThis, key);
	const prevDesc = existed ? Object.getOwnPropertyDescriptor(globalThis, key) : undefined;
	Object.defineProperty(globalThis, key, {
		value,
		configurable: true,
		writable: true,
	});
	try {
		fn();
	} finally {
		if (prevDesc) {
			Object.defineProperty(globalThis, key, prevDesc);
		} else {
			Reflect.deleteProperty(globalThis, key);
		}
	}
}

runSuite("resolveDefaultChatWSUrl handles SSR fallback, http and https", () => {
	assertEqual(
		resolveDefaultChatWSUrl(),
		"ws://127.0.0.1:18080/ws/chat",
		"fallback when window is undefined",
	);
	withGlobalProperty("window", { location: { protocol: "http:", host: "127.0.0.1:5173" } }, () => {
		assertEqual(resolveDefaultChatWSUrl(), "ws://127.0.0.1:5173/ws/chat", "http origin maps to ws");
	});
	withGlobalProperty(
		"window",
		{ location: { protocol: "https:", host: "companion.example.com:8443" } },
		() => {
			assertEqual(
				resolveDefaultChatWSUrl(),
				"wss://companion.example.com:8443/ws/chat",
				"https origin maps to wss",
			);
		},
	);
});

runSuite(
	"ChatStreamAccumulator batches foreground deltas over 80ms and ignores empty chunks",
	() => {
		const clock = installFakeClock();
		try {
			const flushes: Array<{ chunk: string; accumulated: string }> = [];
			const acc = new ChatStreamAccumulator((chunk, accumulated) => {
				flushes.push({ chunk, accumulated });
			});

			acc.appendDelta("");
			assertEqual(acc.getBuffer(), "", "empty delta keeps buffer empty");
			assertEqual(clock.activeTimerCount(), 0, "empty delta schedules no timer");
			assertEqual(flushes.length, 0, "empty delta triggers no flush");

			acc.appendDelta("你");
			assertEqual(clock.activeTimerCount(), 1, "first delta schedules single 80ms timer");
			clock.advanceBy(20);
			acc.appendDelta("好");
			clock.advanceBy(30);
			acc.appendDelta("呀");
			assertEqual(clock.activeTimerCount(), 1, "subsequent deltas coalesce into existing timer");
			assertEqual(acc.getBuffer(), "你好呀", "getBuffer reflects un-flushed deltas immediately");

			clock.advanceBy(CHAT_STREAM_FLUSH_INTERVAL_MS - 50 - 1);
			assertEqual(flushes.length, 0, "does not flush before 80ms window completes");

			clock.advanceBy(1);
			assertJsonEqual(
				flushes,
				[{ chunk: "你好呀", accumulated: "你好呀" }],
				"flushes coalesced chunk at exact 80ms mark",
			);
			assertEqual(clock.activeTimerCount(), 0, "timer cleared after flush");

			// Second batch keeps accumulated history while emitting only new delta chunk.
			acc.appendDelta("！");
			clock.advanceBy(CHAT_STREAM_FLUSH_INTERVAL_MS);
			assertJsonEqual(
				flushes,
				[
					{ chunk: "你好呀", accumulated: "你好呀" },
					{ chunk: "！", accumulated: "你好呀！" },
				],
				"second batch emits incremental chunk with cumulative buffer",
			);
		} finally {
			clock.restore();
		}
	},
);

runSuite(
	"ChatStreamAccumulator defers timer while document is hidden and flushes on demand",
	() => {
		const clock = installFakeClock();
		const mockDoc = { hidden: true };
		try {
			withGlobalProperty("document", mockDoc, () => {
				const flushes: Array<{ chunk: string; accumulated: string }> = [];
				const acc = new ChatStreamAccumulator((chunk, accumulated) => {
					flushes.push({ chunk, accumulated });
				});

				acc.appendDelta("后台消息");
				acc.appendDelta("续段");
				assertEqual(acc.getBuffer(), "后台消息续段", "buffer still accumulates while hidden");
				assertEqual(clock.activeTimerCount(), 0, "no flush timer scheduled while tab is hidden");

				clock.advanceBy(500);
				assertEqual(flushes.length, 0, "hidden tab receives zero scheduled UI flushes");

				// Returning to foreground triggers explicit flush (mirroring CompanionChatClient visibility handler).
				mockDoc.hidden = false;
				acc.flush();
				assertJsonEqual(
					flushes,
					[{ chunk: "后台消息续段", accumulated: "后台消息续段" }],
					"explicit flush drains deferred background chunks in order",
				);

				// Redundant flush with no pending delta is a no-op.
				acc.flush();
				assertEqual(
					flushes.length,
					1,
					"idempotent flush emits nothing when pending chunk is empty",
				);
			});
		} finally {
			clock.restore();
		}
	},
);

runSuite(
	"ChatStreamAccumulator preserves terminal ordering on flush-before-done and clears cleanly",
	() => {
		const clock = installFakeClock();
		try {
			const events: string[] = [];
			const acc = new ChatStreamAccumulator((chunk, accumulated) => {
				events.push(`delta:${chunk}|${accumulated}`);
			});

			acc.appendDelta("前半句");
			clock.advanceBy(30);
			acc.appendDelta("后半句");

			// Terminal frame arrives mid-window: flush must deliver pending delta strictly before done.
			acc.flush();
			acc.clear();
			events.push("done");

			assertJsonEqual(
				events,
				["delta:前半句后半句|前半句后半句", "done"],
				"delta delivered before terminal done event",
			);
			assertEqual(acc.getBuffer(), "", "clear resets accumulated buffer");
			assertEqual(clock.activeTimerCount(), 0, "flush+clear leaves no dangling timers");

			clock.advanceBy(500);
			assertEqual(events.length, 2, "no late flush fires after terminal clear");

			// Calling clear directly cancels a pending scheduled flush without emitting.
			acc.appendDelta("将被丢弃的残片");
			assertEqual(clock.activeTimerCount(), 1, "pending timer exists before clear");
			acc.clear();
			assertEqual(acc.getBuffer(), "", "buffer cleared");
			assertEqual(clock.activeTimerCount(), 0, "clear cancels scheduled timer");
			clock.advanceBy(500);
			assertEqual(events.length, 2, "cancelled delta never flushes");
		} finally {
			clock.restore();
		}
	},
);

runSuite(
	"ChatHeartbeatMonitor sends periodic heartbeats, honors ACK keepalive and skips when disconnected",
	() => {
		const clock = installFakeClock();
		try {
			let connected = true;
			let sent = 0;
			let dead = 0;
			const monitor = new ChatHeartbeatMonitor({
				isConnected: () => connected,
				sendHeartbeat: () => {
					sent += 1;
				},
				onDead: () => {
					dead += 1;
				},
			});

			monitor.start();
			clock.advanceBy(CHAT_HEARTBEAT_INTERVAL_MS - 1);
			assertEqual(sent, 0, "no heartbeat before 30s interval");

			clock.advanceBy(1);
			assertEqual(sent, 1, "first heartbeat sent at 30s");

			clock.advanceBy(5_000);
			monitor.onAck();
			clock.advanceBy(CHAT_HEARTBEAT_PROBE_TIMEOUT_MS);
			assertEqual(dead, 0, "ACK cancels probe timeout and keeps connection alive");
			assertEqual(sent, 2, "second heartbeat sent on subsequent 30s interval");
			monitor.onAck();

			// When disconnected, interval ticks neither send heartbeats nor fire onDead.
			connected = false;
			clock.advanceBy(CHAT_HEARTBEAT_INTERVAL_MS * 3);
			assertEqual(sent, 2, "disconnected ticks do not send heartbeats");
			assertEqual(dead, 0, "disconnected ticks do not report dead");

			monitor.stop();
			assertEqual(clock.activeTimerCount(), 0, "stop clears all timers");
		} finally {
			clock.restore();
		}
	},
);

runSuite("ChatHeartbeatMonitor triggers onDead when heartbeat ACK times out", () => {
	const clock = installFakeClock();
	try {
		let sent = 0;
		let dead = 0;
		const monitor = new ChatHeartbeatMonitor({
			isConnected: () => true,
			sendHeartbeat: () => {
				sent += 1;
			},
			onDead: () => {
				dead += 1;
				// Mirrors CompanionChatClient.handleHeartbeatDead() -> teardownSocket() -> heartbeat.stop().
				monitor.stop();
			},
		});

		monitor.start();
		clock.advanceBy(CHAT_HEARTBEAT_INTERVAL_MS);
		assertEqual(sent, 1, "initial heartbeat dispatched");
		assertEqual(dead, 0, "not dead immediately after sending heartbeat");

		clock.advanceBy(CHAT_HEARTBEAT_PROBE_TIMEOUT_MS - 1);
		assertEqual(dead, 0, "still alive 1ms before probe timeout");

		clock.advanceBy(1);
		assertEqual(dead, 1, "onDead fires once at exact probe timeout");
		assertEqual(clock.activeTimerCount(), 0, "onDead teardown leaves no dangling timers");
	} finally {
		clock.restore();
	}
});

runSuite(
	"ChatHeartbeatMonitor does not skip probing on wall-clock jump before first ACK is received",
	() => {
		const clock = installFakeClock();
		try {
			let sent = 0;
			let dead = 0;
			const monitor = new ChatHeartbeatMonitor({
				isConnected: () => true,
				sendHeartbeat: () => {
					sent += 1;
				},
				onDead: () => {
					dead += 1;
					monitor.stop();
				},
			});

			monitor.start();
			// Jump >= 2x interval without any prior ACK -> must NOT trigger timer-freeze exemption.
			clock.jumpWallClockOnly(2 * CHAT_HEARTBEAT_INTERVAL_MS);
			clock.fireDueTimersOnce();
			assertEqual(sent, 1, "without prior ACK, heartbeat probe is still sent");
			assertEqual(dead, 0, "still waiting for probe timeout");

			clock.advanceBy(CHAT_HEARTBEAT_PROBE_TIMEOUT_MS);
			assertEqual(dead, 1, "unanswered probe still declares dead");
		} finally {
			clock.restore();
		}
	},
);

runSuite(
	"ChatHeartbeatMonitor timer-freeze guard rebases after background suspension without false disconnect",
	() => {
		const clock = installFakeClock();
		try {
			let sent = 0;
			let dead = 0;
			const monitor = new ChatHeartbeatMonitor({
				isConnected: () => true,
				sendHeartbeat: () => {
					sent += 1;
				},
				onDead: () => {
					dead += 1;
				},
			});

			monitor.start();
			// Establish healthy baseline with one acknowledged heartbeat.
			clock.advanceBy(CHAT_HEARTBEAT_INTERVAL_MS);
			assertEqual(sent, 1, "baseline heartbeat sent");
			monitor.onAck();

			// Simulate OS/browser freezing background timers for 2x interval (60s), then waking one tick.
			clock.jumpWallClockOnly(2 * CHAT_HEARTBEAT_INTERVAL_MS);
			clock.fireDueTimersOnce();
			assertEqual(dead, 0, "timer freeze after prior ACK must NOT false-trigger onDead");
			assertEqual(sent, 1, "freeze rebase tick skips sending overlapping heartbeat");

			// Next normal interval resumes heartbeat probing cleanly.
			clock.advanceBy(CHAT_HEARTBEAT_INTERVAL_MS);
			assertEqual(sent, 2, "normal heartbeat resumes on next interval after rebase");
			assertEqual(dead, 0, "still alive before new probe times out");

			monitor.stop();
		} finally {
			clock.restore();
		}
	},
);

runSuite(
	"ChatHeartbeatMonitor probes stale foreground return and cancels probe on ACK or activity",
	() => {
		const clock = installFakeClock();
		try {
			let connected = true;
			let sent = 0;
			let dead = 0;
			const monitor = new ChatHeartbeatMonitor({
				isConnected: () => connected,
				sendHeartbeat: () => {
					sent += 1;
				},
				onDead: () => {
					dead += 1;
				},
			});

			// Before start(), lastActivityAt === 0 -> probeQuickIfStale is a safe no-op.
			monitor.probeQuickIfStale(clock.now() + CHAT_VISIBILITY_STALE_THRESHOLD_MS + 10_000);
			assertEqual(sent, 0, "no probe before monitor starts");

			monitor.start();

			// Below 60s stale threshold -> no quick probe.
			monitor.probeQuickIfStale(clock.now() + CHAT_VISIBILITY_STALE_THRESHOLD_MS - 1);
			assertEqual(sent, 0, "no quick probe below stale threshold");

			// Exactly at 60s stale threshold -> sends immediate probe and arms 3s timeout.
			const staleTime = clock.now() + CHAT_VISIBILITY_STALE_THRESHOLD_MS;
			monitor.probeQuickIfStale(staleTime);
			assertEqual(sent, 1, "stale visibility return sends immediate probe");

			// Duplicate call while probe is in flight is deduplicated.
			monitor.probeQuickIfStale(staleTime + 500);
			assertEqual(sent, 1, "in-flight visibility probe is deduplicated");

			// Incoming business activity cancels the 3s visibility probe timeout.
			clock.advanceBy(1_500);
			monitor.markActivity(clock.now());
			clock.advanceBy(CHAT_VISIBILITY_PROBE_TIMEOUT_MS);
			assertEqual(dead, 0, "markActivity cancels visibility probe timeout");

			// Another stale probe cancelled by explicit ACK.
			monitor.probeQuickIfStale(clock.now() + CHAT_VISIBILITY_STALE_THRESHOLD_MS);
			assertEqual(sent, 2, "second stale probe sent");
			clock.advanceBy(1_000);
			monitor.onAck();
			clock.advanceBy(CHAT_VISIBILITY_PROBE_TIMEOUT_MS);
			assertEqual(dead, 0, "onAck cancels visibility probe timeout");

			// Unanswered stale probe fires onDead at exact 3000ms timeout.
			monitor.probeQuickIfStale(clock.now() + CHAT_VISIBILITY_STALE_THRESHOLD_MS);
			assertEqual(sent, 3, "third stale probe sent");
			clock.advanceBy(CHAT_VISIBILITY_PROBE_TIMEOUT_MS - 1);
			assertEqual(dead, 0, "not dead 1ms before visibility probe timeout");
			clock.advanceBy(1);
			assertEqual(dead, 1, "unanswered visibility probe triggers onDead at 3000ms");

			// Disconnected state skips quick probe.
			connected = false;
			monitor.probeQuickIfStale(clock.now() + CHAT_VISIBILITY_STALE_THRESHOLD_MS * 2);
			assertEqual(sent, 3, "disconnected monitor skips quick probe");

			monitor.stop();
		} finally {
			clock.restore();
		}
	},
);

runSuite("ChatHeartbeatMonitor start deduplicates intervals and stop cleans all timers", () => {
	const clock = installFakeClock();
	try {
		let sent = 0;
		let dead = 0;
		const monitor = new ChatHeartbeatMonitor({
			isConnected: () => true,
			sendHeartbeat: () => {
				sent += 1;
			},
			onDead: () => {
				dead += 1;
			},
		});

		monitor.start();
		monitor.start();
		monitor.start();
		assertEqual(clock.activeTimerCount(), 1, "repeated start keeps only one heartbeat interval");

		// Trigger both heartbeat probe timer and visibility probe timer simultaneously.
		clock.advanceBy(CHAT_HEARTBEAT_INTERVAL_MS);
		monitor.probeQuickIfStale(clock.now() + CHAT_VISIBILITY_STALE_THRESHOLD_MS);
		assertEqual(
			clock.activeTimerCount(),
			3,
			"interval + heartbeat probe + visibility probe are all tracked",
		);

		monitor.stop();
		assertEqual(clock.activeTimerCount(), 0, "stop removes interval and both probe timers");

		const sentBefore = sent;
		clock.advanceBy(CHAT_HEARTBEAT_INTERVAL_MS * 4);
		assertEqual(sent, sentBefore, "no heartbeats fire after stop");
		assertEqual(dead, 0, "no onDead fires after stop");
	} finally {
		clock.restore();
	}
});

console.log(`PASS: shared/src/chatStreamAndHeartbeat.test.ts (${passed} test suites passed)`);
