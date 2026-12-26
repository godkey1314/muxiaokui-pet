import type {
	DSHStatusResponse,
	Live2DClientRect,
	MinigameView,
	PetCompanionPanelIntent,
	PetItemCategory,
	PetItemView,
	RuntimeBootstrapScope,
	UpdateCompanionFeaturesRequest,
} from "@muxiaokui/shared";
import type { SensoryRuntimeSnapshot } from "../components/ModelHubRail.tsx";
import type { PlayerRuntime } from "../runtime/playerRuntime.ts";

export interface CompanionPanelSyncActions {
	closeMinigameDrawer: () => void;
	onUpdateFeatures: (patch: UpdateCompanionFeaturesRequest) => Promise<unknown>;
	onSetVoiceCallEnabled: (next: boolean) => Promise<unknown>;
	onInterruptChat: () => void;
	onToggleInventory: (category?: PetItemCategory) => void;
	onTriggerRule: (ruleId: string) => void;
	onCycleExpression: () => void;
	onTriggerMotion: () => void;
	onToggleHeadwear: (item: PetItemView) => void;
	onUnequipHeadwear: () => void;
	onToggleVoiceCues: (next: boolean) => void;
	onToggleGlobalMute: () => void;
	onBackToMinigameTray: () => void;
	onMinigameEvent: (game: MinigameView, eventKey: string, payload: Record<string, unknown>) => void;
	onMinigameReportScore: (game: MinigameView, score: number, meta: Record<string, unknown>) => void;
	onMinigameSaveState: (game: MinigameView, key: string, value: unknown) => void;
	onDshStatusSync: (st: DSHStatusResponse) => void;
	onRepairRuntime: (useMirror: boolean, scope?: RuntimeBootstrapScope) => Promise<void>;
	onCancelRuntimeBootstrap: () => Promise<void>;
	onModelsDirChanged: () => void;
	onRefreshEnv: () => void;
	onClearRequestedPanel: () => void;
	onBrainReadinessChange: (hasKey: boolean | null) => void;
	onSensoryStateChange: (snapshot: SensoryRuntimeSnapshot) => void;
}

export interface ShellSettingHandlers {
	handleChangeTopmost: (next: boolean) => void;
	handleChangeEdgeSnap: (next: boolean) => void;
	handleChangeEdgePeek: (next: boolean) => void;
	handleChangeFullscreenFade: (next: boolean) => void;
	handleChangeClickThroughLock: (next: boolean) => void;
}

export function measureOverlayUnion(
	rootEl: HTMLElement | null,
	els: ReadonlyArray<HTMLElement | null>,
): Live2DClientRect | null {
	const rootRect = rootEl?.getBoundingClientRect();
	if (!rootRect || rootRect.width <= 0 || rootRect.height <= 0) return null;
	let minX = Number.POSITIVE_INFINITY;
	let minY = Number.POSITIVE_INFINITY;
	let maxX = Number.NEGATIVE_INFINITY;
	let maxY = Number.NEGATIVE_INFINITY;
	for (const el of els) {
		if (!el) continue;
		const r = el.getBoundingClientRect();
		if (r.width <= 0 || r.height <= 0) continue;
		const elW = Math.max(r.width, el.offsetWidth);
		const elH = Math.max(r.height, el.offsetHeight);
		const cx = r.left - rootRect.left + r.width * 0.5;
		const cy = r.top - rootRect.top + r.height * 0.5;
		minX = Math.min(minX, cx - elW * 0.5);
		minY = Math.min(minY, cy - elH * 0.5);
		maxX = Math.max(maxX, cx + elW * 0.5);
		maxY = Math.max(maxY, cy + elH * 0.5);
	}
	if (!Number.isFinite(minX) || maxX <= minX || maxY <= minY) return null;
	return {
		x: Math.floor(minX),
		y: Math.floor(minY),
		w: Math.ceil(maxX - minX),
		h: Math.ceil(maxY - minY),
	};
}

export function dispatchCompanionPanelIntent(
	runtime: PlayerRuntime,
	intent: PetCompanionPanelIntent,
	activeMinigame: MinigameView | null,
	actions: CompanionPanelSyncActions,
	shellHandlers: ShellSettingHandlers,
): void {
	const store = runtime.store.getState();
	const resolveGame = (id: string) =>
		(activeMinigame?.id === id ? activeMinigame : null) ??
		store.minigames.find((g) => g.id === id) ??
		null;

	switch (intent.kind) {
		case "close_panel":
			if (!intent.panel || intent.panel === "menu") store.setField("contextMenu", null);
			if (!intent.panel || intent.panel === "interaction") {
				store.setField("interactionPanel", null);
			}
			if (!intent.panel || intent.panel === "hub") store.setField("railPanelOpen", false);
			if (!intent.panel || intent.panel === "minigame") actions.closeMinigameDrawer();
			break;
		case "clear_requested_hub_tab":
			actions.onClearRequestedPanel();
			break;
		case "update_features":
			if (intent.openBubble) store.setField("bubbleActive", true);
			if (intent.unmuteHint && store.globalMuted) {
				runtime.feedback.showPetToast("已开启对话语音（记得取消右侧静音哦～）", 3200);
			}
			void actions.onUpdateFeatures(intent.patch);
			break;
		case "set_voice_call":
			void actions.onSetVoiceCallEnabled(intent.enabled);
			break;
		case "interrupt_chat":
			actions.onInterruptChat();
			break;
		case "set_topmost":
			shellHandlers.handleChangeTopmost(intent.value);
			break;
		case "set_edge_snap":
			shellHandlers.handleChangeEdgeSnap(intent.value);
			break;
		case "set_edge_peek":
			shellHandlers.handleChangeEdgePeek(intent.value);
			break;
		case "set_fullscreen_fade":
			shellHandlers.handleChangeFullscreenFade(intent.value);
			break;
		case "set_click_through_lock":
			shellHandlers.handleChangeClickThroughLock(intent.value);
			break;
		case "toggle_inventory":
			actions.onToggleInventory(intent.category);
			break;
		case "trigger_rule":
			actions.onTriggerRule(intent.ruleId);
			break;
		case "cycle_expression":
			actions.onCycleExpression();
			break;
		case "trigger_motion":
			actions.onTriggerMotion();
			break;
		case "toggle_headwear":
			actions.onToggleHeadwear(intent.item);
			break;
		case "unequip_headwear":
			actions.onUnequipHeadwear();
			break;
		case "toggle_voice_cues":
			actions.onToggleVoiceCues(intent.enabled);
			break;
		case "toggle_global_mute":
			actions.onToggleGlobalMute();
			break;
		case "minigame_back_to_tray":
			actions.onBackToMinigameTray();
			break;
		case "minigame_event": {
			const game = resolveGame(intent.gameId);
			if (game) actions.onMinigameEvent(game, intent.eventKey, intent.payload);
			break;
		}
		case "minigame_report_score": {
			const game = resolveGame(intent.gameId);
			if (game) actions.onMinigameReportScore(game, intent.score, intent.meta);
			break;
		}
		case "minigame_save_state": {
			const game = resolveGame(intent.gameId);
			if (game) actions.onMinigameSaveState(game, intent.key, intent.value);
			break;
		}
		case "sync_dsh_status":
			actions.onDshStatusSync(intent.status);
			break;
		case "set_use_mirror":
			store.setField("useMirror", intent.value);
			break;
		case "repair_runtime":
			void actions.onRepairRuntime(intent.useMirror, "all");
			break;
		case "cancel_runtime_bootstrap":
			void actions.onCancelRuntimeBootstrap();
			break;
		case "models_dir_changed":
			actions.onModelsDirChanged();
			break;
		case "refresh_env":
			actions.onRefreshEnv();
			break;
		case "brain_readiness_change":
			actions.onBrainReadinessChange(intent.hasKey);
			break;
		case "sensory_state_change":
			actions.onSensoryStateChange(intent.snapshot);
			break;
	}
}
