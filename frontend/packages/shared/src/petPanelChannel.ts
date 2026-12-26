import type {
	CompanionCapabilitiesSnapshot,
	CompanionFeatureLocks,
} from "./companionCapabilities.ts";
import type { PetStageVisualBounds } from "./live2d.ts";
import type { MinigameView } from "./minigame.ts";
import type {
	CompanionFeatureFlags,
	DSHStatusResponse,
	EnvReport,
	PetInteractionRule,
	PetItemCategory,
	PetItemView,
	RuntimeBootstrapStatus,
	SensoryMode,
	UpdateCompanionFeaturesRequest,
} from "./protocol.ts";

export const PET_PANEL_BROADCAST_CHANNEL = "muxiaokui.pet.panel.v1";

export type PetCompanionPanelKind = "none" | "menu" | "interaction" | "hub" | "minigame";
export type PetHubCapabilityTab = "brain" | "stt" | "tts" | "env";
export type PetPanelPreferSide = "auto" | "left" | "right" | "top" | "bottom";

export interface PetSensorySnapshot {
	sttMode: SensoryMode;
	ttsMode: SensoryMode;
	sttReady: boolean;
	ttsReady: boolean;
}

export interface PetCompanionStageSnapshot {
	seq: number;
	activePanel: PetCompanionPanelKind;
	anchorY: number | null;
	preferSide: PetPanelPreferSide;
	stageVisualBounds: PetStageVisualBounds;
	requestedHubTab: PetHubCapabilityTab | null;
	hubCloseSignal: number;
	modelsRefreshKey: number;
	companionFeatures: CompanionFeatureFlags;
	capabilities: CompanionCapabilitiesSnapshot;
	featureLocks: CompanionFeatureLocks;
	isSpeakingOrBusy: boolean;
	globalMuted: boolean;
	petVoiceCuesEnabled: boolean;
	topmost: boolean;
	edgeSnapEnabled: boolean;
	edgePeekEnabled: boolean;
	fullscreenFadeEnabled: boolean;
	clickThroughLocked: boolean;
	inventoryOpen: boolean;
	expressionCount: number;
	quickPanelRules: PetInteractionRule[];
	headwearItems: PetItemView[];
	equippedHeadItemId: string | null;
	activeMinigame: MinigameView | null;
	minigameLandscape: boolean;
	minigameDrawerDims: { width: number; height: number };
	dshStatus: DSHStatusResponse | null;
	useMirror: boolean;
	env: EnvReport | null;
	envChecking: boolean;
	bootstrap: RuntimeBootstrapStatus;
	bootstrapBusy: boolean;
	runtimeError: string | null;
	allRuntimesReady: boolean;
}

export type PetCompanionPanelIntent =
	| { kind: "close_panel"; panel?: PetCompanionPanelKind }
	| { kind: "clear_requested_hub_tab" }
	| {
			kind: "update_features";
			patch: UpdateCompanionFeaturesRequest;
			openBubble?: boolean;
			unmuteHint?: boolean;
	  }
	| { kind: "set_voice_call"; enabled: boolean }
	| { kind: "interrupt_chat" }
	| { kind: "set_topmost"; value: boolean }
	| { kind: "set_edge_snap"; value: boolean }
	| { kind: "set_edge_peek"; value: boolean }
	| { kind: "set_fullscreen_fade"; value: boolean }
	| { kind: "set_click_through_lock"; value: boolean }
	| { kind: "toggle_inventory"; category?: PetItemCategory }
	| { kind: "trigger_rule"; ruleId: string }
	| { kind: "cycle_expression" }
	| { kind: "trigger_motion" }
	| { kind: "toggle_headwear"; item: PetItemView }
	| { kind: "unequip_headwear" }
	| { kind: "toggle_voice_cues"; enabled: boolean }
	| { kind: "toggle_global_mute" }
	| { kind: "minigame_back_to_tray" }
	| {
			kind: "minigame_event";
			gameId: string;
			eventKey: string;
			payload: Record<string, unknown>;
	  }
	| {
			kind: "minigame_report_score";
			gameId: string;
			score: number;
			meta: Record<string, unknown>;
	  }
	| {
			kind: "minigame_save_state";
			gameId: string;
			key: string;
			value: unknown;
	  }
	| { kind: "sync_dsh_status"; status: DSHStatusResponse }
	| { kind: "set_use_mirror"; value: boolean }
	| { kind: "repair_runtime"; useMirror: boolean }
	| { kind: "cancel_runtime_bootstrap" }
	| { kind: "models_dir_changed" }
	| { kind: "refresh_env" }
	| { kind: "brain_readiness_change"; hasKey: boolean | null }
	| { kind: "sensory_state_change"; snapshot: PetSensorySnapshot };

export type PetPanelChannelMessage =
	| { type: "panel_ready" }
	| { type: "stage_snapshot"; snapshot: PetCompanionStageSnapshot }
	| { type: "panel_intent"; intent: PetCompanionPanelIntent };

export interface PetPanelBroadcastLike {
	postMessage: (message: unknown) => void;
	close: () => void;
	addEventListener: (type: "message", listener: (ev: MessageEvent<unknown>) => void) => void;
	removeEventListener: (type: "message", listener: (ev: MessageEvent<unknown>) => void) => void;
}

export interface PetPanelChannelHandle {
	post: (msg: PetPanelChannelMessage) => void;
	subscribe: (handler: (msg: PetPanelChannelMessage) => void) => () => void;
	close: () => void;
}

const VALID_PANEL_KINDS: ReadonlySet<string> = new Set([
	"none",
	"menu",
	"interaction",
	"hub",
	"minigame",
]);

function isPlainRecord(val: unknown): val is Record<string, unknown> {
	return typeof val === "object" && val !== null && !Array.isArray(val);
}

export function isValidPetPanelChannelMessage(raw: unknown): raw is PetPanelChannelMessage {
	if (!isPlainRecord(raw) || typeof raw.type !== "string") {
		return false;
	}
	if (raw.type === "panel_ready") {
		return true;
	}
	if (raw.type === "stage_snapshot") {
		if (!isPlainRecord(raw.snapshot)) {
			return false;
		}
		const snap = raw.snapshot;
		return (
			typeof snap.seq === "number" &&
			Number.isFinite(snap.seq) &&
			typeof snap.activePanel === "string" &&
			VALID_PANEL_KINDS.has(snap.activePanel)
		);
	}
	if (raw.type === "panel_intent") {
		if (!isPlainRecord(raw.intent)) {
			return false;
		}
		return typeof raw.intent.kind === "string" && raw.intent.kind.length > 0;
	}
	return false;
}

export function createPetPanelChannel(
	channelName: string = PET_PANEL_BROADCAST_CHANNEL,
	createRaw?: (name: string) => PetPanelBroadcastLike | null,
): PetPanelChannelHandle {
	const raw =
		createRaw !== undefined
			? createRaw(channelName)
			: typeof BroadcastChannel !== "undefined"
				? (new BroadcastChannel(channelName) as PetPanelBroadcastLike)
				: null;

	const listeners = new Set<(msg: PetPanelChannelMessage) => void>();
	const onMessage = (ev: MessageEvent<unknown>) => {
		if (!isValidPetPanelChannelMessage(ev.data)) {
			return;
		}
		for (const listener of listeners) {
			listener(ev.data);
		}
	};
	raw?.addEventListener("message", onMessage);

	return {
		post(msg: PetPanelChannelMessage) {
			if (!raw) {
				return;
			}
			try {
				raw.postMessage(msg);
			} catch {
				// Ignore transient structured-clone or closed-channel errors during window teardown.
			}
		},
		subscribe(handler: (msg: PetPanelChannelMessage) => void) {
			listeners.add(handler);
			return () => {
				listeners.delete(handler);
			};
		},
		close() {
			listeners.clear();
			if (raw) {
				raw.removeEventListener("message", onMessage);
				raw.close();
			}
		},
	};
}
