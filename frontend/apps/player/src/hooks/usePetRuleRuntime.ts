import {
	type PetConcreteDropZone,
	type PetItemCategory,
	type PetItemView,
	type PetQuickAction,
	PetRuleRuntimeController,
	type PetStageEffect,
	computeHeadWobbleLookAt,
	resolveEffectiveEquippedItems,
	selectQuickPanelRules,
	shouldPlayFoodChewMouthAnimation,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useMemo, useRef } from "react";
import { useShallow } from "zustand/react/shallow";
import { shouldAbortItemDragOnTease } from "../components/petInventoryDrag.ts";
import type { PlayerRuntime } from "../runtime/playerRuntime.ts";
import { usePlayerStore } from "../store/usePlayerStore.ts";

export function usePetRuleRuntime(
	runtime: PlayerRuntime,
	params: {
		isConversationBusy: boolean;
		minigameDrawerActive: boolean;
		closeMinigameDrawer: () => void;
	},
) {
	const { isConversationBusy, minigameDrawerActive, closeMinigameDrawer } = params;
	const prevLive2DModelIdRef = useRef("");
	const prevVoiceCallPhaseRef = useRef<string>("off");
	const {
		activeLive2D,
		live2dStatusPhase,
		petRulesBundle,
		petItems,
		petAnimations,
		activeVoicePack,
		aiChatEnabled,
		voiceCallPhase,
		runtimeEpoch,
		runtimeSnapshot,
		scheduleDateKey,
	} = usePlayerStore(
		useShallow((s) => ({
			activeLive2D: s.activeLive2D,
			live2dStatusPhase: s.live2dStatus.phase,
			petRulesBundle: s.petRulesBundle,
			petItems: s.petItems,
			petAnimations: s.petAnimations,
			activeVoicePack: s.activeVoicePack,
			aiChatEnabled: s.companionFeatures.aiChatEnabled,
			voiceCallPhase: s.voiceCallPhase,
			runtimeEpoch: s.runtimeEpoch,
			runtimeSnapshot: s.runtimeSnapshot,
			scheduleDateKey: s.scheduleDateKey,
		})),
	);

	const activeCharacterId = activeLive2D?.id ?? "";
	const petLocalStateKey =
		activeCharacterId === "" || activeCharacterId === "muxiaokui"
			? "companion.petLocalState.v1"
			: `companion.petLocalState.v1:${activeCharacterId}`;

	// Mount shared headless PetRuleRuntimeController (re-mounts cleanly on character switch).
	useEffect(() => {
		const controller = new PetRuleRuntimeController({
			storage: typeof window !== "undefined" ? window.localStorage : null,
			storageKey: petLocalStateKey,
			aiChatEnabled: runtime.store.getState().companionFeatures.aiChatEnabled,
			orbitOptions: { maxRadiusPx: 560 },
			callbacks: {
				onStopVoiceCue: () => {
					runtime.feedback.stopCueAudio();
				},
				onStepApplied: ({ execution, resolution, isStepTransition }) => {
					if (
						isStepTransition ||
						Boolean(resolution.voiceAudioUrl) ||
						Boolean(resolution.poseAnimation)
					) {
						runtime.feedback.clearChewAnimation();
					}
					if (resolution.bubbleText || resolution.quickAction) {
						runtime.store.getState().setField("petToast", null);
					}
					runtime.stageCue.applyRuleStepExpression(resolution.expression ?? null);
					if (resolution.motionGroup) {
						void runtime.engines.live2dEngine?.playMotion(resolution.motionGroup, undefined, {
							loop: resolution.motionLoop,
						});
					} else {
						runtime.engines.live2dEngine?.stopMotionLoop({ stopActive: true });
					}
					const store = runtime.store.getState();
					if (
						resolution.voiceAudioUrl &&
						store.petVoiceCuesEnabled &&
						!store.globalMuted &&
						!runtime.engines.stageMedia?.getState().muted &&
						runtime.engines.stageMedia?.getState().phase === "idle"
					) {
						const cueKey = resolution.voiceLine?.id ?? `${execution.ruleId}:${execution.stepIndex}`;
						runtime.feedback.playCueAudio(resolution.voiceAudioUrl, cueKey);
					}
				},
				onRuleCleared: () => {
					runtime.feedback.clearChewAnimation();
					runtime.interaction.lastInteractionAt = Date.now();
					runtime.stageCue.clearRuleExpressionIfOwned();
					runtime.engines.live2dEngine?.stopMotionLoop({ stopActive: true });
				},
			},
		});
		runtime.engines.ruleRuntime = controller;
		const store = runtime.store.getState();
		const unsubscribe = controller.subscribe((snap) => {
			runtime.store.getState().setField("runtimeSnapshot", snap);
		});
		store.setField("runtimeSnapshot", controller.getSnapshot());
		store.bumpRuntimeEpoch();
		return () => {
			runtime.feedback.clearChewAnimation();
			runtime.feedback.stopChaseOverlayAndBridge();
			runtime.feedback.stopMoveBridge();
			runtime.engines.live2dEngine?.stopMotionLoop({ stopActive: true });
			unsubscribe();
			controller.dispose();
			if (runtime.engines.ruleRuntime === controller) {
				runtime.engines.ruleRuntime = null;
			}
		};
	}, [petLocalStateKey, runtime]);

	const activeRuleExec = runtimeSnapshot.activeExecution;
	const activeStepResolution = runtimeSnapshot.activeStepResolution;
	const activeStepFallbackProps = runtimeSnapshot.activeStepFallbackProps;
	const activeInteractive = runtimeSnapshot.activeInteractive;
	const activeMoveId = runtimeSnapshot.activeMove?.moveId ?? null;
	const hasActiveInteractive = activeInteractive !== null;
	const activeInteractiveStepKey =
		activeRuleExec && activeInteractive
			? `${activeRuleExec.ruleId}:${activeRuleExec.startedAtMs}:${activeRuleExec.stepIndex}:${activeRuleExec.stepStartedAtMs}:${activeInteractive.mode}`
			: null;
	const activeInteractiveConfig =
		activeRuleExec?.currentStep.kind === "interactive"
			? (activeRuleExec.currentStep.interactive ?? null)
			: null;
	const activeStageEffect: PetStageEffect = activeStepResolution?.stageEffect ?? "none";

	useEffect(() => {
		void runtimeEpoch;
		if (!petRulesBundle.loaded) return;
		runtime.engines.ruleRuntime?.setRuleBundle({
			stateVars: petRulesBundle.stateVars,
			rules: petRulesBundle.rules,
			versionTag: petRulesBundle.versionTag,
		});
	}, [petRulesBundle, runtime, runtimeEpoch]);

	useEffect(() => {
		void runtimeEpoch;
		runtime.engines.ruleRuntime?.setCatalog({
			expressions: activeLive2D?.expressions ?? [],
			motionGroups: activeLive2D?.motionGroups ?? [],
			animations: petAnimations,
			items: petItems,
			voicePack: activeVoicePack,
		});
	}, [activeLive2D, petAnimations, petItems, activeVoicePack, runtime, runtimeEpoch]);

	useEffect(() => {
		void runtimeEpoch;
		runtime.engines.ruleRuntime?.setAiChatEnabled(aiChatEnabled);
	}, [aiChatEnabled, runtime, runtimeEpoch]);

	useEffect(() => {
		void runtimeEpoch;
		runtime.engines.ruleRuntime?.setConversationBusy(isConversationBusy);
	}, [isConversationBusy, runtime, runtimeEpoch]);

	useEffect(() => {
		void runtimeEpoch;
		runtime.engines.ruleRuntime?.setExternalLock(minigameDrawerActive);
	}, [minigameDrawerActive, runtime, runtimeEpoch]);

	useEffect(() => {
		if (!activeRuleExec) return;
		if (hasActiveInteractive) {
			const intervalId = window.setInterval(() => {
				runtime.engines.ruleRuntime?.tick(Date.now());
			}, 60);
			return () => window.clearInterval(intervalId);
		}
		if (!Number.isFinite(activeRuleExec.stepEndsAtMs)) return;
		const delayMs = Math.max(16, activeRuleExec.stepEndsAtMs - Date.now());
		const timerId = window.setTimeout(() => {
			runtime.engines.ruleRuntime?.tick(Date.now());
		}, delayMs);
		return () => window.clearTimeout(timerId);
	}, [activeRuleExec, hasActiveInteractive, runtime]);

	useEffect(() => {
		if (!activeMoveId) return;
		const move = runtime.engines.ruleRuntime?.getSnapshot().activeMove ?? null;
		if (!move || move.moveId !== activeMoveId) return;
		runtime.feedback.startMoveBridge(move);
		if (runtime.isPetShell) {
			return () => runtime.feedback.stopMoveBridge(activeMoveId);
		}
		const timerId = window.setTimeout(() => {
			runtime.engines.ruleRuntime?.completeActiveMoveStep(activeMoveId, "completed");
		}, move.durationMs);
		return () => {
			window.clearTimeout(timerId);
			runtime.feedback.stopMoveBridge(activeMoveId);
		};
	}, [activeMoveId, runtime]);

	// Generic declarative stageEffect: `head_wobble`.
	const activeStepIndex = activeRuleExec?.stepIndex ?? 0;
	useEffect(() => {
		if (activeStageEffect !== "head_wobble" || live2dStatusPhase !== "ready") return;
		const startedAt = Date.now();
		const wobbleTimer = window.setInterval(() => {
			if (runtime.store.getState().itemDragging || runtime.interaction.dragState?.startedDrag)
				return;
			const lookAt = computeHeadWobbleLookAt(Date.now() - startedAt, activeStepIndex);
			runtime.engines.live2dEngine?.setExternalLookAt(lookAt.nx, lookAt.ny);
		}, 48);
		return () => {
			window.clearInterval(wobbleTimer);
			if (!runtime.store.getState().itemDragging) {
				runtime.engines.live2dEngine?.setExternalLookAt(0, 0);
			}
		};
	}, [activeStageEffect, activeStepIndex, live2dStatusPhase, runtime]);

	useEffect(() => {
		const prev = prevLive2DModelIdRef.current;
		prevLive2DModelIdRef.current = activeCharacterId;
		if (prev && activeCharacterId && prev !== activeCharacterId) {
			runtime.feedback.resetActivePetPerformance();
		}
	}, [activeCharacterId, runtime]);

	useEffect(() => {
		const prev = prevVoiceCallPhaseRef.current;
		prevVoiceCallPhaseRef.current = voiceCallPhase;
		if (prev === "off" && voiceCallPhase !== "off") {
			runtime.feedback.resetActivePetPerformance();
		}
	}, [runtime, voiceCallPhase]);

	const handleTriggerRule = useCallback(
		(ruleId: string) => {
			runtime.interaction.lastInteractionAt = Date.now();
			runtime.store.getState().patch({ inventoryOpen: false, minigameTrayOpen: false });
			runtime.engines.ruleRuntime?.dispatchRuleById(ruleId);
		},
		[runtime],
	);

	const handleToggleInventory = useCallback(
		(category?: PetItemCategory) => {
			runtime.interaction.lastInteractionAt = Date.now();
			const store = runtime.store.getState();
			if (category) {
				runtime.feedback.stopConflictingPetPerformanceForPanel();
				store.patch({ minigameTrayOpen: false, inventoryCategory: category, inventoryOpen: true });
				closeMinigameDrawer();
				return;
			}
			const nextOpen = !store.inventoryOpen;
			if (nextOpen) {
				runtime.feedback.stopConflictingPetPerformanceForPanel();
				store.setField("minigameTrayOpen", false);
				closeMinigameDrawer();
			}
			store.setField("inventoryOpen", nextOpen);
		},
		[closeMinigameDrawer, runtime],
	);

	const handleItemDragStateChange = useCallback(
		(dragging: boolean) => {
			runtime.store.getState().setField("itemDragging", dragging);
			if (dragging) {
				runtime.interaction.lastInteractionAt = Date.now();
				runtime.feedback.clearChewAnimation();
			} else {
				runtime.engines.live2dEngine?.setManualMouthOpen(null);
				runtime.engines.live2dEngine?.setExternalLookAt(0, 0);
			}
		},
		[runtime],
	);

	const handleItemMove = useCallback(
		(normX: number, normY: number, openMouth: boolean, _hitZone: PetConcreteDropZone | null) => {
			runtime.engines.live2dEngine?.setExternalLookAt(normX, normY);
			runtime.engines.live2dEngine?.setManualMouthOpen(openMouth ? 0.95 : null);
		},
		[runtime],
	);

	const handleDropItem = useCallback(
		(item: PetItemView, zone: PetConcreteDropZone) => {
			runtime.interaction.lastInteractionAt = Date.now();
			const store = runtime.store.getState();
			store.setField("inventoryOpen", false);
			const ruleRuntime = runtime.engines.ruleRuntime;
			if (!ruleRuntime) return;
			const triggered = ruleRuntime.dispatchItemDrop(item, zone);
			const stepRes = ruleRuntime.getSnapshot().activeStepResolution;
			const mediaState = runtime.engines.stageMedia?.getState();
			if (
				shouldPlayFoodChewMouthAnimation({
					itemCategory: item.category,
					zone,
					ruleTriggered: triggered,
					hasPoseAnimation: Boolean(stepRes?.poseAnimation),
					stepHasVoiceAudio: Boolean(stepRes?.voiceAudioUrl),
					voiceCuesEnabled: store.petVoiceCuesEnabled,
					globalMuted: store.globalMuted,
					stageMediaMuted: Boolean(mediaState?.muted),
					stageMediaPhase: mediaState?.phase ?? "idle",
				})
			) {
				runtime.feedback.playChewMouthAnimation();
			}
			if (!triggered && item.equippable) {
				ruleRuntime.toggleEquipItem(item);
			}
		},
		[runtime],
	);

	const handleTeaseItem = useCallback(
		(item: PetItemView, zone: PetConcreteDropZone): boolean => {
			runtime.interaction.lastInteractionAt = Date.now();
			const ruleRuntime = runtime.engines.ruleRuntime;
			if (!ruleRuntime) return false;
			const triggered = ruleRuntime.dispatchItemTease(item, zone);
			const shouldAbortDrag = shouldAbortItemDragOnTease(
				triggered,
				ruleRuntime.getSnapshot().activeInteractive,
			);
			if (shouldAbortDrag) {
				runtime.store.getState().setField("inventoryOpen", false);
			}
			return shouldAbortDrag;
		},
		[runtime],
	);

	const handleToggleEquipItem = useCallback(
		(item: PetItemView) => {
			runtime.interaction.lastInteractionAt = Date.now();
			runtime.engines.ruleRuntime?.toggleEquipItem(item);
			runtime.store.getState().setField("inventoryOpen", false);
		},
		[runtime],
	);

	const handleUnequipHead = useCallback(() => {
		runtime.interaction.lastInteractionAt = Date.now();
		runtime.engines.ruleRuntime?.unequipSlot("head");
	}, [runtime]);

	const handleQuickAction = useCallback(
		(action: PetQuickAction) => {
			const store = runtime.store.getState();
			if (store.minigameOpen && action.type !== "dismiss") return;
			runtime.feedback.resetActivePetPerformance();
			if (action.type === "open_inventory") {
				store.patch({
					contextMenu: null,
					interactionPanel: null,
					minigameTrayOpen: false,
					...(action.category ? { inventoryCategory: action.category } : {}),
					inventoryOpen: true,
				});
			} else if (action.type === "trigger_rule") {
				store.patch({ inventoryOpen: false, minigameTrayOpen: false });
				if (action.ruleId) runtime.engines.ruleRuntime?.dispatchRuleById(action.ruleId);
			} else {
				store.setField("bubbleActive", false);
			}
		},
		[runtime],
	);

	const getModelBoundsSafe = useCallback(
		() => runtime.engines.live2dEngine?.getModelVisualBounds() ?? null,
		[runtime],
	);
	const quickPanelRules = useMemo(
		() => selectQuickPanelRules(runtimeSnapshot.rules),
		[runtimeSnapshot.rules],
	);
	const headwearItems = useMemo(
		() =>
			petItems
				.filter((i) => i.enabled && (i.category === "headwear" || i.equippable?.slot === "head"))
				.sort((a, b) => a.inventoryOrder - b.inventoryOrder || a.name.localeCompare(b.name)),
		[petItems],
	);
	const equippedHeadItemId = runtimeSnapshot.equippedSlots.head?.itemId ?? null;
	const equippedItems = useMemo(() => {
		void scheduleDateKey;
		void runtimeEpoch;
		void runtimeSnapshot.equippedSlots;
		const base =
			runtime.engines.ruleRuntime?.getStateStore().resolveEquippedItems(petItems, new Date()) ?? [];
		return resolveEffectiveEquippedItems(base, activeStepResolution?.equipItems ?? null);
	}, [
		activeStepResolution?.equipItems,
		petItems,
		runtime,
		runtimeEpoch,
		runtimeSnapshot.equippedSlots,
		scheduleDateKey,
	]);

	const activeHudAlertPrompt = useMemo(() => {
		for (const sv of runtimeSnapshot.stateVars) {
			if (!sv.hud) continue;
			const val = runtimeSnapshot.stateValues[sv.key];
			const isFull = sv.hud.fullFlagKey
				? Boolean(runtimeSnapshot.stateValues[sv.hud.fullFlagKey])
				: typeof val === "number" && sv.max != null && val >= sv.max;
			if (isFull) return sv.hud.fullPromptText?.trim() || `${sv.label}已满！打开互动面板看看`;
		}
		return null;
	}, [runtimeSnapshot.stateVars, runtimeSnapshot.stateValues]);

	return {
		activeRuleExec,
		activeStepResolution,
		activeStepFallbackProps,
		activeInteractive,
		hasActiveInteractive,
		activeInteractiveStepKey,
		activeInteractiveConfig,
		activeStageEffect,
		quickPanelRules,
		headwearItems,
		equippedHeadItemId,
		equippedItems,
		activeHudAlertPrompt,
		handleTriggerRule,
		handleToggleInventory,
		handleItemDragStateChange,
		handleItemMove,
		handleDropItem,
		handleTeaseItem,
		handleToggleEquipItem,
		handleUnequipHead,
		handleQuickAction,
		getModelBoundsSafe,
	};
}
