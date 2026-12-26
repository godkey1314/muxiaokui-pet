import {
	CompanionApiClient,
	type DSHStatusResponse,
	type MinigameView,
	type PetCompanionPanelIntent,
	type PetCompanionPanelKind,
	type PetCompanionStageSnapshot,
	type PetPanelChannelHandle,
	type UpdateCompanionFeaturesRequest,
	createPetPanelChannel,
} from "@muxiaokui/shared";
import {
	type KeyboardEvent as ReactKeyboardEvent,
	useCallback,
	useEffect,
	useLayoutEffect,
	useRef,
	useState,
} from "react";
import { type PetWindow, postPetBridgeMessage } from "../bridge/desktopBridge.ts";
import { ModelHubRail, type SensoryRuntimeSnapshot } from "../components/ModelHubRail.tsx";
import { PetContextMenu } from "../components/PetContextMenu.tsx";
import { PetInteractionPanel } from "../components/PetInteractionPanel.tsx";
import { PetMinigameDrawer } from "../components/PetMinigameDrawer.tsx";
import {
	PET_INTERACTION_PANEL_WIDTH,
	PET_MENU_WIDTH,
	PET_MODEL_HUB_PANEL_HEIGHT,
	PET_MODEL_HUB_PANEL_WIDTH,
} from "../constants/petLayout.ts";

const MIN_PANEL_W = 160;
const MAX_PANEL_W = 760;
const MIN_PANEL_H = 80;
const MAX_PANEL_H = 720;

function clampPanelDims(rawW: number, rawH: number): { width: number; height: number } {
	return {
		width: Math.max(MIN_PANEL_W, Math.min(MAX_PANEL_W, Math.ceil(rawW))),
		height: Math.max(MIN_PANEL_H, Math.min(MAX_PANEL_H, Math.ceil(rawH))),
	};
}

export function PetCompanionPanelApp() {
	const [api] = useState(() => new CompanionApiClient());
	const [snapshot, setSnapshot] = useState<PetCompanionStageSnapshot | null>(null);
	const [hostClosedAtSeq, setHostClosedAtSeq] = useState<number>(-1);

	const snapshotRef = useRef<PetCompanionStageSnapshot | null>(null);
	snapshotRef.current = snapshot;
	const channelRef = useRef<PetPanelChannelHandle | null>(null);
	const measureBoxRef = useRef<HTMLDivElement | null>(null);
	const openSessionKeyRef = useRef<string>("");
	const lastDimsRef = useRef<{ width: number; height: number }>({ width: 0, height: 0 });

	const postIntent = useCallback((intent: PetCompanionPanelIntent) => {
		channelRef.current?.post({ type: "panel_intent", intent });
	}, []);

	const handleBrainReadinessChange = useCallback(
		(hasKey: boolean | null) => postIntent({ kind: "brain_readiness_change", hasKey }),
		[postIntent],
	);

	const handleSensoryStateChange = useCallback(
		(sensory: SensoryRuntimeSnapshot) =>
			postIntent({ kind: "sensory_state_change", snapshot: sensory }),
		[postIntent],
	);

	const handleToggleFeature = useCallback(
		(patch: UpdateCompanionFeaturesRequest) => postIntent({ kind: "update_features", patch }),
		[postIntent],
	);

	const handleDshStatusSync = useCallback(
		(status: DSHStatusResponse) => postIntent({ kind: "sync_dsh_status", status }),
		[postIntent],
	);

	const handleChangeUseMirror = useCallback(
		(value: boolean) => postIntent({ kind: "set_use_mirror", value }),
		[postIntent],
	);

	const handleRepairRuntime = useCallback(
		async (useMirror: boolean) => {
			postIntent({ kind: "repair_runtime", useMirror });
		},
		[postIntent],
	);

	const handleCancelRuntimeBootstrap = useCallback(async () => {
		postIntent({ kind: "cancel_runtime_bootstrap" });
	}, [postIntent]);

	const handleModelsDirChanged = useCallback(() => {
		postIntent({ kind: "models_dir_changed" });
	}, [postIntent]);

	const handleClearRequestedPanel = useCallback(() => {
		postIntent({ kind: "clear_requested_hub_tab" });
	}, [postIntent]);

	const handleRefreshEnv = useCallback(() => {
		postIntent({ kind: "refresh_env" });
	}, [postIntent]);

	useEffect(() => {
		const ch = createPetPanelChannel();
		channelRef.current = ch;
		const unsub = ch.subscribe((msg) => {
			if (msg.type !== "stage_snapshot") {
				return;
			}
			setSnapshot((prev) => {
				if (prev && msg.snapshot.seq < prev.seq) {
					return prev;
				}
				return msg.snapshot;
			});
		});
		ch.post({ type: "panel_ready" });

		const w = window as PetWindow;
		w.__muxiaokuiPanelHostClosed = () => {
			openSessionKeyRef.current = "";
			lastDimsRef.current = { width: 0, height: 0 };
			setHostClosedAtSeq(snapshotRef.current?.seq ?? 0);
		};
		return () => {
			w.__muxiaokuiPanelHostClosed = undefined;
			unsub();
			ch.close();
			channelRef.current = null;
		};
	}, []);

	const effectivePanel: PetCompanionPanelKind =
		snapshot && snapshot.seq > hostClosedAtSeq ? snapshot.activePanel : "none";

	const closePanel = useCallback(
		(panel?: PetCompanionPanelKind) => {
			const seq = snapshotRef.current?.seq ?? 0;
			openSessionKeyRef.current = "";
			lastDimsRef.current = { width: 0, height: 0 };
			setHostClosedAtSeq(seq);
			postPetBridgeMessage({ type: "pet-panel-close", seq });
			postIntent({ kind: "close_panel", panel });
		},
		[postIntent],
	);

	const handleHubPanelOpenChange = useCallback(
		(open: boolean) => {
			if (!open) {
				closePanel("hub");
			}
		},
		[closePanel],
	);

	const handleCardKeyDown = useCallback(
		(e: ReactKeyboardEvent<HTMLElement>) => {
			if (e.key === "Escape" && !e.nativeEvent.isComposing) {
				e.preventDefault();
				closePanel(effectivePanel);
				return;
			}
			const items = Array.from(
				e.currentTarget.querySelectorAll<HTMLButtonElement>("button:not(:disabled)"),
			);
			if (items.length === 0) {
				return;
			}
			const activeIdx = items.indexOf(document.activeElement as HTMLButtonElement);
			if (e.key === "ArrowDown") {
				e.preventDefault();
				items[(activeIdx + 1) % items.length]?.focus();
			} else if (e.key === "ArrowUp") {
				e.preventDefault();
				items[(activeIdx - 1 + items.length) % items.length]?.focus();
			} else if (e.key === "Home") {
				e.preventDefault();
				items[0]?.focus();
			} else if (e.key === "End") {
				e.preventDefault();
				items[items.length - 1]?.focus();
			}
		},
		[closePanel, effectivePanel],
	);

	useEffect(() => {
		if (effectivePanel !== "minigame") {
			return;
		}
		const onKey = (e: KeyboardEvent) => {
			if (e.key === "Escape" && !e.isComposing) {
				closePanel("minigame");
			}
		};
		window.addEventListener("keydown", onKey);
		return () => window.removeEventListener("keydown", onKey);
	}, [closePanel, effectivePanel]);

	const sessionIdentity =
		effectivePanel === "none" || !snapshot
			? ""
			: effectivePanel === "minigame"
				? `minigame:${snapshot.activeMinigame?.id ?? ""}:${snapshot.minigameLandscape ? "L" : "P"}`
				: effectivePanel === "menu" || effectivePanel === "interaction"
					? `${effectivePanel}:${snapshot.anchorY ?? "center"}`
					: "hub";

	// Measure painted card dimensions before showing or resizing the native companion window.
	useLayoutEffect(() => {
		if (effectivePanel === "none" || !snapshot || !sessionIdentity) {
			openSessionKeyRef.current = "";
			lastDimsRef.current = { width: 0, height: 0 };
			return;
		}
		const box = measureBoxRef.current;
		if (!box) {
			return;
		}
		const fallbackW =
			effectivePanel === "hub"
				? PET_MODEL_HUB_PANEL_WIDTH + 6
				: effectivePanel === "minigame"
					? snapshot.minigameDrawerDims.width + 6
					: effectivePanel === "interaction"
						? PET_INTERACTION_PANEL_WIDTH + 6
						: PET_MENU_WIDTH + 6;
		const fallbackH =
			effectivePanel === "hub"
				? PET_MODEL_HUB_PANEL_HEIGHT + 10
				: effectivePanel === "minigame"
					? snapshot.minigameDrawerDims.height + 10
					: 280;

		const readDims = () =>
			clampPanelDims(box.offsetWidth || fallbackW, box.offsetHeight || fallbackH);

		const dims = readDims();
		const direction =
			effectivePanel === "minigame" && snapshot.minigameLandscape ? "vertical" : "horizontal";

		if (openSessionKeyRef.current !== sessionIdentity) {
			openSessionKeyRef.current = sessionIdentity;
			lastDimsRef.current = dims;
			postPetBridgeMessage({
				type: "pet-panel-open",
				panel: effectivePanel,
				direction,
				width: dims.width,
				height: dims.height,
				...(snapshot.anchorY !== null ? { anchorY: Math.round(snapshot.anchorY) } : {}),
				preferSide: snapshot.preferSide,
				visualBounds: snapshot.stageVisualBounds,
				focus: true,
				seq: snapshot.seq,
			});
			if (effectivePanel === "menu" || effectivePanel === "interaction") {
				box.querySelector<HTMLButtonElement>("button:not(:disabled)")?.focus();
			}
		} else if (
			dims.width !== lastDimsRef.current.width ||
			dims.height !== lastDimsRef.current.height
		) {
			lastDimsRef.current = dims;
			postPetBridgeMessage({
				type: "pet-panel-resize",
				width: dims.width,
				height: dims.height,
				seq: snapshot.seq,
			});
		}

		if (typeof ResizeObserver === "undefined") {
			return;
		}
		const observer = new ResizeObserver(() => {
			if (!openSessionKeyRef.current) {
				return;
			}
			const next = readDims();
			if (next.width === lastDimsRef.current.width && next.height === lastDimsRef.current.height) {
				return;
			}
			lastDimsRef.current = next;
			postPetBridgeMessage({
				type: "pet-panel-resize",
				width: next.width,
				height: next.height,
				seq: snapshotRef.current?.seq ?? snapshot.seq,
			});
		});
		observer.observe(box);
		return () => observer.disconnect();
	}, [effectivePanel, sessionIdentity, snapshot]);

	const handleMinigameEvent = useCallback(
		(game: MinigameView, eventKey: string, payload: Record<string, unknown>) => {
			postIntent({ kind: "minigame_event", gameId: game.id, eventKey, payload });
		},
		[postIntent],
	);

	const handleMinigameReportScore = useCallback(
		(game: MinigameView, score: number, meta: Record<string, unknown>) => {
			postIntent({ kind: "minigame_report_score", gameId: game.id, score, meta });
		},
		[postIntent],
	);

	const handleMinigameSaveState = useCallback(
		(game: MinigameView, key: string, value: unknown) => {
			postIntent({ kind: "minigame_save_state", gameId: game.id, key, value });
		},
		[postIntent],
	);

	if (effectivePanel === "none" || !snapshot) {
		return <main className="h-screen w-screen overflow-hidden bg-transparent" />;
	}

	return (
		<main className="h-screen w-screen overflow-hidden bg-transparent">
			<div ref={measureBoxRef} className="inline-block pt-0.5 pr-1 pb-2 pl-0.5">
				{effectivePanel === "menu" && (
					<PetContextMenu
						standalone
						isPetShell
						pos={{ x: 0, y: 0, width: PET_MENU_WIDTH }}
						companionFeatures={snapshot.companionFeatures}
						globalMuted={snapshot.globalMuted}
						topmost={snapshot.topmost}
						edgeSnapEnabled={snapshot.edgeSnapEnabled}
						edgePeekEnabled={snapshot.edgePeekEnabled}
						fullscreenFadeEnabled={snapshot.fullscreenFadeEnabled}
						clickThroughLocked={snapshot.clickThroughLocked}
						capabilities={snapshot.capabilities}
						featureLocks={snapshot.featureLocks}
						isSpeakingOrBusy={snapshot.isSpeakingOrBusy}
						onClose={() => closePanel("menu")}
						onKeyDown={handleCardKeyDown}
						onToggleAiChat={(next) =>
							postIntent({
								kind: "update_features",
								patch: { aiChatEnabled: next },
								openBubble: next,
							})
						}
						onToggleVoiceSpeak={(next) =>
							postIntent({
								kind: "update_features",
								patch: { voiceSpeakEnabled: next },
								unmuteHint: next,
							})
						}
						onToggleVoiceCall={(next) => postIntent({ kind: "set_voice_call", enabled: next })}
						onInterruptChat={() => postIntent({ kind: "interrupt_chat" })}
						onChangeTopmost={(next) => postIntent({ kind: "set_topmost", value: next })}
						onChangeEdgeSnap={(next) => postIntent({ kind: "set_edge_snap", value: next })}
						onChangeEdgePeek={(next) => postIntent({ kind: "set_edge_peek", value: next })}
						onChangeFullscreenFade={(next) =>
							postIntent({ kind: "set_fullscreen_fade", value: next })
						}
						onChangeClickThroughLock={(next) => {
							postIntent({ kind: "set_click_through_lock", value: next });
							if (next) {
								closePanel("menu");
							}
						}}
					/>
				)}

				{effectivePanel === "interaction" && (
					<PetInteractionPanel
						standalone
						x={0}
						y={0}
						width={PET_INTERACTION_PANEL_WIDTH}
						quickPanelRules={snapshot.quickPanelRules}
						inventoryOpen={snapshot.inventoryOpen}
						headwearItems={snapshot.headwearItems}
						equippedHeadItemId={snapshot.equippedHeadItemId}
						expressionCount={snapshot.expressionCount}
						petVoiceCuesEnabled={snapshot.petVoiceCuesEnabled}
						globalMuted={snapshot.globalMuted}
						onKeyDown={handleCardKeyDown}
						onClose={() => closePanel("interaction")}
						onToggleInventory={(category) => postIntent({ kind: "toggle_inventory", category })}
						onTriggerRule={(ruleId) => postIntent({ kind: "trigger_rule", ruleId })}
						onCycleExpression={() => postIntent({ kind: "cycle_expression" })}
						onTriggerMotion={() => postIntent({ kind: "trigger_motion" })}
						onToggleHeadwear={(item) => postIntent({ kind: "toggle_headwear", item })}
						onUnequipHeadwear={() => postIntent({ kind: "unequip_headwear" })}
						onToggleVoiceCues={(enabled) => postIntent({ kind: "toggle_voice_cues", enabled })}
					/>
				)}

				{effectivePanel === "minigame" && snapshot.activeMinigame && (
					<PetMinigameDrawer
						standalone
						x={0}
						y={0}
						width={snapshot.minigameDrawerDims.width}
						maxHeight={Math.min(MAX_PANEL_H - 12, snapshot.minigameDrawerDims.height)}
						game={snapshot.activeMinigame}
						globalMuted={snapshot.globalMuted}
						onBackToTray={() => {
							openSessionKeyRef.current = "";
							setHostClosedAtSeq(snapshot.seq);
							postPetBridgeMessage({ type: "pet-panel-close", seq: snapshot.seq });
							postIntent({ kind: "minigame_back_to_tray" });
						}}
						onToggleMute={() => postIntent({ kind: "toggle_global_mute" })}
						onClose={() => closePanel("minigame")}
						onGameEvent={handleMinigameEvent}
						onReportScore={handleMinigameReportScore}
						onSaveState={handleMinigameSaveState}
					/>
				)}

				{effectivePanel === "hub" && (
					<ModelHubRail
						api={api}
						renderMode="card_only"
						externalOpen
						isPetShell
						features={snapshot.companionFeatures}
						capabilities={snapshot.capabilities}
						onToggleFeature={handleToggleFeature}
						dshStatus={snapshot.dshStatus}
						onDshStatusSync={handleDshStatusSync}
						useMirror={snapshot.useMirror}
						onChangeUseMirror={handleChangeUseMirror}
						env={snapshot.env}
						envChecking={snapshot.envChecking}
						bootstrap={snapshot.bootstrap}
						bootstrapBusy={snapshot.bootstrapBusy}
						runtimeError={snapshot.runtimeError}
						onRepairRuntime={handleRepairRuntime}
						onCancelRuntimeBootstrap={handleCancelRuntimeBootstrap}
						onModelsDirChanged={handleModelsDirChanged}
						allRuntimesReady={snapshot.allRuntimesReady}
						requestedPanel={snapshot.requestedHubTab}
						onClearRequestedPanel={handleClearRequestedPanel}
						closeSignal={snapshot.hubCloseSignal}
						modelsRefreshKey={snapshot.modelsRefreshKey}
						onRefreshEnv={handleRefreshEnv}
						onBrainReadinessChange={handleBrainReadinessChange}
						onSensoryStateChange={handleSensoryStateChange}
						onPanelOpenChange={handleHubPanelOpenChange}
					/>
				)}
			</div>
		</main>
	);
}
