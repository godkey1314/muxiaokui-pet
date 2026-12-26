import { CompanionApiClient } from "./api.ts";
import { MINIGAME_POSTMESSAGE_CHANNEL, parseMinigameInboundMessage } from "./minigame.ts";
import {
	MINIGAME_STATE_MAX_KEYS,
	MINIGAME_STATE_MAX_TOTAL_BYTES,
	MINIGAME_STATE_MAX_VALUE_BYTES,
	type MinigameSetStateResponse,
	MinigameStateSaveQueue,
	isValidMinigameStateKey,
	listMinigamesRequest,
	minigameStateValueFitsLimit,
	reportMinigameScoreRequest,
	saveMinigameStateRequest,
} from "./minigameState.ts";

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

function assertDeepEqual(actual: unknown, expected: unknown, message: string): void {
	if (JSON.stringify(actual) !== JSON.stringify(expected)) {
		throw new Error(
			`${message}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`,
		);
	}
}

const emptyAllowedEvents: ReadonlySet<string> = new Set();

function testStateKeyValidation(): void {
	assert(isValidMinigameStateKey("a"), "single char key is valid");
	assert(isValidMinigameStateKey("save.v1"), "dot is allowed");
	assert(isValidMinigameStateKey("best_score-2"), "underscore and dash are allowed");
	assert(isValidMinigameStateKey("A".repeat(64)), "64-char key is valid");
	assert(!isValidMinigameStateKey(""), "empty key is invalid");
	assert(!isValidMinigameStateKey("a".repeat(65)), "65-char key is invalid");
	assert(!isValidMinigameStateKey("存档"), "non-ASCII key is invalid");
	assert(!isValidMinigameStateKey("a b"), "space is invalid");
	assert(!isValidMinigameStateKey("a/b"), "slash is invalid");
	assert(!isValidMinigameStateKey("a:b"), "colon is invalid");
	assert(!isValidMinigameStateKey(null), "null key is invalid");
	assert(!isValidMinigameStateKey(42), "numeric key is invalid");
}

function testStateValueLimit(): void {
	assert(minigameStateValueFitsLimit({ level: 2 }), "small object fits");
	assert(
		minigameStateValueFitsLimit("a".repeat(MINIGAME_STATE_MAX_VALUE_BYTES - 2)),
		"exact limit fits",
	);
	assert(
		!minigameStateValueFitsLimit("a".repeat(MINIGAME_STATE_MAX_VALUE_BYTES - 1)),
		"one ASCII byte over the limit is rejected",
	);
	// JSON does not escape CJK, so each 汉 costs 3 UTF-8 bytes plus 2 quote bytes.
	const cjkFits = "汉".repeat(Math.floor((MINIGAME_STATE_MAX_VALUE_BYTES - 2) / 3));
	assert(minigameStateValueFitsLimit(cjkFits), "multi-byte value under byte budget fits");
	assert(
		!minigameStateValueFitsLimit(`${cjkFits}aaaa`),
		"multi-byte value over byte budget is rejected",
	);
	assert(!minigameStateValueFitsLimit(undefined), "undefined is not serializable");
	const circular: Record<string, unknown> = {};
	circular.self = circular;
	assert(!minigameStateValueFitsLimit(circular), "circular value is rejected");
	assertEqual(MINIGAME_STATE_MAX_KEYS, 32, "max keys limit matches backend");
	assertEqual(MINIGAME_STATE_MAX_TOTAL_BYTES, 1024 * 1024, "max total bytes matches backend");
}

function testStateSetMessageParsing(): void {
	const allowed = emptyAllowedEvents;
	const base = { channel: MINIGAME_POSTMESSAGE_CHANNEL, type: "state_set" };

	const withObject = parseMinigameInboundMessage(
		{ ...base, key: "save", value: { level: 2 } },
		allowed,
	);
	assert(
		withObject !== null && withObject.type === "state_set",
		"valid state_set message with object value parses",
	);
	assertEqual(withObject.key, "save", "state_set key preserved");
	assertDeepEqual(withObject.value, { level: 2 }, "state_set object value preserved");

	const withNull = parseMinigameInboundMessage({ ...base, key: "save", value: null }, allowed);
	assert(withNull !== null && withNull.type === "state_set", "null value parses as deletion");
	assertEqual(withNull.value, null, "null value preserved");

	const withZero = parseMinigameInboundMessage({ ...base, key: "n", value: 0 }, allowed);
	assert(withZero !== null && withZero.type === "state_set", "falsy numeric value parses");
	assertEqual(withZero.value, 0, "zero value preserved");

	const withEmptyString = parseMinigameInboundMessage({ ...base, key: "n", value: "" }, allowed);
	assert(withEmptyString !== null && withEmptyString.type === "state_set", "empty string parses");
	assertEqual(withEmptyString.value, "", "empty string value preserved");

	assertEqual(
		parseMinigameInboundMessage({ ...base, key: "bad key", value: 1 }, allowed),
		null,
		"invalid key is rejected",
	);
	assertEqual(
		parseMinigameInboundMessage({ ...base, key: "", value: 1 }, allowed),
		null,
		"empty key is rejected",
	);
	assertEqual(
		parseMinigameInboundMessage({ ...base, key: "save" }, allowed),
		null,
		"missing value is rejected",
	);
	assertEqual(
		parseMinigameInboundMessage(
			{ ...base, key: "save", value: "a".repeat(MINIGAME_STATE_MAX_VALUE_BYTES) },
			allowed,
		),
		null,
		"oversized value is rejected",
	);
	assertEqual(
		parseMinigameInboundMessage(
			{ channel: "wrong", type: "state_set", key: "save", value: 1 },
			allowed,
		),
		null,
		"wrong channel is rejected",
	);

	const diagnostic = parseMinigameInboundMessage({ ...base, key: "save", value: [1, 2] }, allowed);
	assertDeepEqual(
		diagnostic,
		{ channel: MINIGAME_POSTMESSAGE_CHANNEL, type: "state_set", key: "save", value: [1, 2] },
		"diagnostic state_set message matches normalized shape",
	);
}

interface RecordedFetch {
	url: string;
	method: string;
	body: unknown;
	contentType: string | null;
}

async function withMockFetch(
	responseBody: unknown,
	fn: (calls: RecordedFetch[]) => Promise<void>,
): Promise<void> {
	const origFetch = globalThis.fetch;
	const calls: RecordedFetch[] = [];
	globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
		const url =
			typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
		const headers = new Headers(init?.headers);
		calls.push({
			url,
			method: init?.method ?? "GET",
			body: init?.body,
			contentType: headers.get("Content-Type"),
		});
		return new Response(JSON.stringify(responseBody), {
			status: 200,
			headers: { "Content-Type": "application/json" },
		});
	}) as typeof fetch;
	try {
		await fn(calls);
	} finally {
		globalThis.fetch = origFetch;
	}
}

async function testRequestBuilders(): Promise<void> {
	await withMockFetch(
		{ minigamesDir: "", modelId: "alice", sdkUrl: "/minigames/sdk/pet-game-sdk.js", items: [] },
		async (calls) => {
			await listMinigamesRequest("http://127.0.0.1:18080", "alice");
			await listMinigamesRequest("http://127.0.0.1:18080", "");
			assertEqual(
				calls[0]?.url,
				"http://127.0.0.1:18080/api/minigames?modelId=alice",
				"list request encodes modelId query",
			);
			assertEqual(calls[0]?.method, "GET", "list request is GET");
			assertEqual(calls[1]?.url, "http://127.0.0.1:18080/api/minigames", "blank modelId omitted");
		},
	);

	await withMockFetch(
		{ gameId: "g1", isNewRecord: false, record: { bestScore: 0, playCount: 1, lastScore: 5 } },
		async (calls) => {
			await reportMinigameScoreRequest("http://127.0.0.1:18080", "g/1", {
				score: 5,
				meta: { combo: 2 },
			});
			assertEqual(
				calls[0]?.url,
				"http://127.0.0.1:18080/api/minigames/g%2F1/score",
				"score request escapes game id",
			);
			assertEqual(calls[0]?.method, "POST", "score request is POST");
			assertEqual(
				calls[0]?.body,
				JSON.stringify({ score: 5, meta: { combo: 2 } }),
				"score request serializes payload",
			);
			assertEqual(
				calls[0]?.contentType,
				"application/json",
				"score request sets JSON content type",
			);
		},
	);

	await withMockFetch({ gameId: "g1", state: { save: { level: 2 } } }, async (calls) => {
		const res = await saveMinigameStateRequest("http://127.0.0.1:18080", "g1", {
			key: "save",
			value: { level: 2 },
		});
		assertEqual(
			calls[0]?.url,
			"http://127.0.0.1:18080/api/minigames/g1/state",
			"save state request targets game state route",
		);
		assertEqual(calls[0]?.method, "PUT", "save state request is PUT");
		assertEqual(
			calls[0]?.body,
			JSON.stringify({ key: "save", value: { level: 2 } }),
			"save state request serializes key and value",
		);
		assertEqual(
			calls[0]?.contentType,
			"application/json",
			"save state request sets JSON content type",
		);
		assertDeepEqual(
			res,
			{ gameId: "g1", state: { save: { level: 2 } } },
			"save state response parsed",
		);

		await saveMinigameStateRequest("http://127.0.0.1:18080", "g1", { key: "save", value: null });
		assertEqual(
			calls[1]?.body,
			JSON.stringify({ key: "save", value: null }),
			"null value serialized for deletion",
		);
	});

	await withMockFetch({ gameId: "g1", state: { save: 1 } }, async (calls) => {
		const client = new CompanionApiClient("http://127.0.0.1:18080/", "alice");
		const res = await client.saveMinigameState("g1", { key: "save", value: 1 });
		assertEqual(
			calls[0]?.url,
			"http://127.0.0.1:18080/api/minigames/g1/state",
			"client strips trailing slash and omits modelId",
		);
		assertEqual(calls[0]?.method, "PUT", "client saveMinigameState uses PUT");
		assertDeepEqual(res.state, { save: 1 }, "client returns server state map");

		await client.listMinigames();
		assertEqual(
			calls[1]?.url,
			"http://127.0.0.1:18080/api/minigames?modelId=alice",
			"client listMinigames delegates with modelId",
		);
	});
}

async function testStateSaveQueue(): Promise<void> {
	const queue = new MinigameStateSaveQueue();
	const started: string[] = [];
	const applied: Array<Record<string, unknown>> = [];
	const errors: string[] = [];

	let releaseFirst!: (res: MinigameSetStateResponse) => void;
	const firstPromise = new Promise<MinigameSetStateResponse>((resolve) => {
		releaseFirst = resolve;
	});

	const p1 = queue.enqueue(
		"g1",
		() => {
			started.push("save1");
			return firstPromise;
		},
		(res) => applied.push(res.state),
	);
	const p2 = queue.enqueue(
		"g1",
		() => {
			started.push("save2");
			return Promise.resolve({ gameId: "g1", state: { step: 2 } });
		},
		(res) => applied.push(res.state),
	);

	// Wait a microtask: save1 must have started while save2 waits strictly in FIFO order.
	await Promise.resolve();
	assertDeepEqual(started, ["save1"], "second save waits until first save completes");
	assertEqual(queue.pendingCount("g1"), 2, "pending count tracks both queued saves");

	// A refresh started during in-flight save must preserve local state.
	const epochDuringFlight = queue.captureRefreshEpoch();
	const mergedInFlight = queue.mergeRefreshedList(
		[{ id: "g1", state: { step: 0 } }],
		[{ id: "g1", state: { step: 1 } }],
		epochDuringFlight,
	);
	assertDeepEqual(mergedInFlight[0]?.state, { step: 1 }, "in-flight save shields local state");

	releaseFirst({ gameId: "g1", state: { step: 1 } });
	await Promise.all([p1, p2]);

	assertDeepEqual(started, ["save1", "save2"], "queued saves run strictly in FIFO order");
	assertDeepEqual(applied, [{ step: 1 }, { step: 2 }], "applied states preserve save order");
	assertEqual(queue.pendingCount("g1"), 0, "pending count returns to 0 after drain");

	// Refresh that started before save completed must still preserve newer local state via epoch.
	const mergedStaleRefresh = queue.mergeRefreshedList(
		[{ id: "g1", state: { step: 0 } }],
		[{ id: "g1", state: { step: 2 } }],
		epochDuringFlight,
	);
	assertDeepEqual(
		mergedStaleRefresh[0]?.state,
		{ step: 2 },
		"stale refresh started before applied epoch preserves local state",
	);

	// Refresh started after queue drained adopts fresh server state.
	const freshEpoch = queue.captureRefreshEpoch();
	const mergedFresh = queue.mergeRefreshedList(
		[{ id: "g1", state: { step: 9 } }],
		[{ id: "g1", state: { step: 2 } }],
		freshEpoch,
	);
	assertDeepEqual(mergedFresh[0]?.state, { step: 9 }, "idle refresh accepts fresh server state");

	// Failure on one save must not poison subsequent saves or leak pending count.
	const pFail = queue.enqueue(
		"g1",
		() => Promise.reject(new Error("boom")),
		(res) => applied.push(res.state),
		(err) => errors.push(err instanceof Error ? err.message : String(err)),
	);
	const pAfter = queue.enqueue(
		"g1",
		() => Promise.resolve({ gameId: "g1", state: { step: 3 } }),
		(res) => applied.push(res.state),
	);
	await Promise.all([pFail, pAfter]);
	assertDeepEqual(errors, ["boom"], "error callback receives failure");
	assertDeepEqual(applied.at(-1), { step: 3 }, "subsequent save still succeeds after failure");
	assertEqual(queue.pendingCount("g1"), 0, "pending count cleaned up after error");

	// Failed save must NOT permanently swallow a newer server snapshot received during a
	// concurrent refresh: once the queue drains with no successful save, deferredServerState heals.
	let failPending!: (err: Error) => void;
	const failingPromise = new Promise<MinigameSetStateResponse>((_, reject) => {
		failPending = reject;
	});
	const healed: Array<Record<string, unknown>> = [];
	const pHeal = queue.enqueue(
		"g1",
		() => failingPromise,
		(res) => healed.push(res.state),
		() => {},
	);
	const healEpoch = queue.captureRefreshEpoch();
	const duringFailMerge = queue.mergeRefreshedList(
		[{ id: "g1", state: { fromOtherClient: 42 } }],
		[{ id: "g1", state: { step: 3 } }],
		healEpoch,
	);
	assertDeepEqual(
		duringFailMerge[0]?.state,
		{ step: 3 },
		"keeps local state while save is still in-flight",
	);
	failPending(new Error("400 over limit"));
	await pHeal;
	assertDeepEqual(
		healed,
		[{ fromOtherClient: 42 }],
		"draining after failed save heals local state with deferred server snapshot",
	);

	// waitForIdle drains chained saves on g1 while independent game g2 progresses concurrently.
	let releaseG1!: (res: MinigameSetStateResponse) => void;
	const g1Chain = new Promise<MinigameSetStateResponse>((resolve) => {
		releaseG1 = resolve;
	});
	const multiOrder: string[] = [];
	void queue.enqueue(
		"g1",
		() => g1Chain,
		() => multiOrder.push("g1"),
	);
	const g2Done = queue.enqueue(
		"g2",
		() => Promise.resolve({ gameId: "g2", state: { ok: true } }),
		() => multiOrder.push("g2"),
	);
	await g2Done;
	assertDeepEqual(multiOrder, ["g2"], "g2 save completes without waiting on g1");
	const idleWait = queue.waitForIdle("g1");
	releaseG1({ gameId: "g1", state: { ok: true } });
	await idleWait;
	assertDeepEqual(multiOrder, ["g2", "g1"], "waitForIdle resolves after g1 queue drains");

	// mergeRefreshedList adopts newly imported games absent from prevItems.
	const addedMerge = queue.mergeRefreshedList(
		[{ id: "g_new", state: { init: 1 } }],
		[{ id: "g1", state: { ok: true } }],
		queue.captureRefreshEpoch(),
	);
	assertDeepEqual(addedMerge[0]?.state, { init: 1 }, "newly imported game adopts server state");

	// Throwing inside onApplied must not bump appliedEpochs prematurely.
	const epochBeforeThrow = queue.captureRefreshEpoch();
	await queue.enqueue(
		"g3",
		() => Promise.resolve({ gameId: "g3", state: { bad: 1 } }),
		() => {
			throw new Error("listener failed");
		},
		() => {},
	);
	const afterThrowMerge = queue.mergeRefreshedList(
		[{ id: "g3", state: { server: 7 } }],
		[{ id: "g3", state: { local: 0 } }],
		epochBeforeThrow,
	);
	assertDeepEqual(
		afterThrowMerge[0]?.state,
		{ server: 7 },
		"failed onApplied does not bump epoch or block subsequent refresh",
	);

	// Stale refresh (epoch before save1) arriving while save2 is pending must NOT roll back save1
	// when save2 subsequently fails.
	const q2 = new MinigameStateSaveQueue();
	const staleEpoch = q2.captureRefreshEpoch();
	const q2Applied: Array<Record<string, unknown>> = [];
	let failSave2!: (err: Error) => void;
	const save2Promise = new Promise<MinigameSetStateResponse>((_, reject) => {
		failSave2 = reject;
	});
	const s1 = q2.enqueue(
		"g1",
		() => Promise.resolve({ gameId: "g1", state: { step: 1 } }),
		(res) => q2Applied.push(res.state),
	);
	const s2 = q2.enqueue(
		"g1",
		() => save2Promise,
		(res) => q2Applied.push(res.state),
		() => {},
	);
	await s1;
	// Refresh started at staleEpoch=0 arrives now while save2 is in-flight.
	const staleMerge = q2.mergeRefreshedList(
		[{ id: "g1", state: { step: 0 } }],
		[{ id: "g1", state: { step: 1 } }],
		staleEpoch,
	);
	assertDeepEqual(staleMerge[0]?.state, { step: 1 }, "keeps committed save1 state");
	failSave2(new Error("400 rejected"));
	await s2;
	assertDeepEqual(
		q2Applied,
		[{ step: 1 }],
		"stale refresh must NOT overwrite committed save1 when save2 fails",
	);
}

testStateKeyValidation();
testStateValueLimit();
testStateSetMessageParsing();
await testRequestBuilders();
await testStateSaveQueue();
console.log("minigameState.test.ts passed");
