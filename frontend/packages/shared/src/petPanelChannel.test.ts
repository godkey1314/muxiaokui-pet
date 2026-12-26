import { resolveCompanionCapabilities } from "./companionCapabilities.ts";
import {
	type PetCompanionStageSnapshot,
	type PetPanelBroadcastLike,
	type PetPanelChannelMessage,
	createPetPanelChannel,
	isValidPetPanelChannelMessage,
} from "./petPanelChannel.ts";
import { DEFAULT_COMPANION_FEATURES } from "./protocol.ts";

let passed = 0;

function assertEqual<T>(actual: T, expected: T, message: string): void {
	if (!Object.is(actual, expected)) {
		throw new Error(
			`${message}\n  expected: ${JSON.stringify(expected)}\n  actual:   ${JSON.stringify(actual)}`,
		);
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

function makeMinimalSnapshot(
	overrides?: Partial<PetCompanionStageSnapshot>,
): PetCompanionStageSnapshot {
	const caps = resolveCompanionCapabilities({
		features: DEFAULT_COMPANION_FEATURES,
		featureWriteInFlight: false,
		voiceCallTransitioning: false,
		env: null,
		bootstrap: { active: false, steps: [] },
		dshStatus: null,
		voiceRuntimeStatus: null,
		sensory: {
			sttMode: "local",
			ttsMode: "local",
			sttReady: false,
			ttsReady: false,
		},
	});
	return {
		seq: 1,
		activePanel: "menu",
		anchorY: null,
		preferSide: "auto",
		stageVisualBounds: {
			leftEdgeX: 80,
			rightEdgeX: 380,
			topEdgeY: 160,
			bottomEdgeY: 590,
			centerY: 375,
		},
		requestedHubTab: null,
		hubCloseSignal: 0,
		modelsRefreshKey: 0,
		companionFeatures: DEFAULT_COMPANION_FEATURES,
		capabilities: caps,
		featureLocks: caps.locks,
		isSpeakingOrBusy: false,
		globalMuted: false,
		petVoiceCuesEnabled: true,
		topmost: true,
		edgeSnapEnabled: true,
		edgePeekEnabled: true,
		fullscreenFadeEnabled: true,
		clickThroughLocked: false,
		inventoryOpen: false,
		expressionCount: 4,
		quickPanelRules: [],
		headwearItems: [],
		equippedHeadItemId: null,
		activeMinigame: null,
		minigameLandscape: false,
		minigameDrawerDims: { width: 0, height: 0 },
		dshStatus: null,
		useMirror: true,
		env: null,
		envChecking: false,
		bootstrap: { active: false, steps: [] },
		bootstrapBusy: false,
		runtimeError: null,
		allRuntimesReady: false,
		...overrides,
	};
}

function createFakeBroadcastFactory(): (name: string) => PetPanelBroadcastLike {
	const hubs = new Map<string, Set<(ev: MessageEvent<unknown>) => void>>();
	return (name: string): PetPanelBroadcastLike => {
		let bucket = hubs.get(name);
		if (!bucket) {
			bucket = new Set();
			hubs.set(name, bucket);
		}
		const ownListeners = new Set<(ev: MessageEvent<unknown>) => void>();
		let closed = false;

		const dispatchFromPeer = (ev: MessageEvent<unknown>) => {
			if (closed) return;
			for (const listener of ownListeners) {
				listener(ev);
			}
		};
		bucket.add(dispatchFromPeer);

		return {
			postMessage(message: unknown) {
				if (closed) return;
				const peers = hubs.get(name);
				if (!peers) return;
				const ev = { data: message } as MessageEvent<unknown>;
				for (const peer of peers) {
					if (peer !== dispatchFromPeer) {
						peer(ev);
					}
				}
			},
			close() {
				closed = true;
				ownListeners.clear();
				hubs.get(name)?.delete(dispatchFromPeer);
			},
			addEventListener(_type, listener) {
				ownListeners.add(listener);
			},
			removeEventListener(_type, listener) {
				ownListeners.delete(listener);
			},
		};
	};
}

runSuite(
	"isValidPetPanelChannelMessage accepts valid messages and rejects malformed payloads",
	() => {
		assertEqual(isValidPetPanelChannelMessage({ type: "panel_ready" }), true, "panel_ready valid");
		assertEqual(
			isValidPetPanelChannelMessage({
				type: "stage_snapshot",
				snapshot: makeMinimalSnapshot({ seq: 3, activePanel: "hub" }),
			}),
			true,
			"stage_snapshot valid",
		);
		assertEqual(
			isValidPetPanelChannelMessage({
				type: "panel_intent",
				intent: { kind: "set_topmost", value: false },
			}),
			true,
			"panel_intent valid",
		);

		assertEqual(isValidPetPanelChannelMessage(null), false, "null rejected");
		assertEqual(isValidPetPanelChannelMessage("panel_ready"), false, "string rejected");
		assertEqual(isValidPetPanelChannelMessage({ type: "unknown" }), false, "unknown type rejected");
		assertEqual(
			isValidPetPanelChannelMessage({
				type: "stage_snapshot",
				snapshot: { seq: 1, activePanel: "invalid_kind" },
			}),
			false,
			"invalid panel kind rejected",
		);
		assertEqual(
			isValidPetPanelChannelMessage({
				type: "panel_intent",
				intent: { kind: "" },
			}),
			false,
			"empty intent kind rejected",
		);
	},
);

runSuite(
	"createPetPanelChannel relays messages between stage and companion panel and cleans up",
	() => {
		const factory = createFakeBroadcastFactory();
		const stageCh = createPetPanelChannel("muxiaokui.test.panel", factory);
		const panelCh = createPetPanelChannel("muxiaokui.test.panel", factory);

		const receivedByPanel: PetPanelChannelMessage[] = [];
		const receivedByStage: PetPanelChannelMessage[] = [];

		const unsubPanel = panelCh.subscribe((msg) => receivedByPanel.push(msg));
		const unsubStage = stageCh.subscribe((msg) => receivedByStage.push(msg));

		panelCh.post({ type: "panel_ready" });
		stageCh.post({
			type: "stage_snapshot",
			snapshot: makeMinimalSnapshot({ seq: 7, activePanel: "interaction" }),
		});
		panelCh.post({
			type: "panel_intent",
			intent: { kind: "trigger_rule", ruleId: "rule_dance" },
		});

		assertEqual(receivedByStage.length, 2, "stage received 2 messages");
		assertEqual(receivedByStage[0]?.type, "panel_ready", "first stage msg is panel_ready");
		assertEqual(receivedByStage[1]?.type, "panel_intent", "second stage msg is panel_intent");
		if (receivedByStage[1]?.type === "panel_intent") {
			assertEqual(receivedByStage[1].intent.kind, "trigger_rule", "intent kind preserved");
		}

		assertEqual(receivedByPanel.length, 1, "panel received 1 message");
		assertEqual(receivedByPanel[0]?.type, "stage_snapshot", "panel received stage_snapshot");
		if (receivedByPanel[0]?.type === "stage_snapshot") {
			assertEqual(receivedByPanel[0].snapshot.seq, 7, "snapshot seq preserved");
			assertEqual(receivedByPanel[0].snapshot.activePanel, "interaction", "activePanel preserved");
		}

		unsubPanel();
		stageCh.post({
			type: "stage_snapshot",
			snapshot: makeMinimalSnapshot({ seq: 8, activePanel: "none" }),
		});
		assertEqual(receivedByPanel.length, 1, "unsubscribed listener stops receiving");

		unsubStage();
		stageCh.close();
		panelCh.close();
	},
);

console.log(`PASS: shared/src/petPanelChannel.test.ts (${passed} test suites passed)`);
