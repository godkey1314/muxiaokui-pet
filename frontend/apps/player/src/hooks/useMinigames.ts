import {
	MinigameEventDispatcher,
	MinigameStateSaveQueue,
	type MinigameView,
	isRuleSupportedForMinigame,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useMemo, useRef } from "react";
import { useShallow } from "zustand/react/shallow";
import type { PlayerRuntime } from "../runtime/playerRuntime.ts";
import { usePlayerStore } from "../store/usePlayerStore.ts";

export function useMinigames(runtime: PlayerRuntime) {
	const minigamesAbortRef = useRef<AbortController | null>(null);
	const minigamesSeqRef = useRef(0);
	const prevMinigameOpenRef = useRef(false);
	const minigameDispatcherRef = useRef<MinigameEventDispatcher | null>(null);
	const stateSaveQueueRef = useRef(new MinigameStateSaveQueue());
	const launchSeqRef = useRef(0);
	const { minigameOpen, minigames, activeMinigameId } = usePlayerStore(
		useShallow((s) => ({
			minigameOpen: s.minigameOpen,
			minigames: s.minigames,
			activeMinigameId: s.activeMinigameId,
		})),
	);

	const closeMinigameDrawer = useCallback(() => {
		launchSeqRef.current += 1;
		runtime.store.getState().patch({ minigameOpen: false, activeMinigameId: null });
	}, [runtime]);

	const activeMinigame = useMemo(
		() =>
			activeMinigameId ? (minigames.find((item) => item.id === activeMinigameId) ?? null) : null,
		[activeMinigameId, minigames],
	);

	const refreshMinigames = useCallback(async () => {
		minigamesAbortRef.current?.abort();
		const ctrl = new AbortController();
		minigamesAbortRef.current = ctrl;
		const seq = ++minigamesSeqRef.current;
		const saveEpochAtStart = stateSaveQueueRef.current.captureRefreshEpoch();
		runtime.store.getState().setField("minigamesLoading", true);
		try {
			const res = await runtime.api.listMinigames(ctrl.signal);
			if (ctrl.signal.aborted || seq !== minigamesSeqRef.current) {
				return;
			}
			const list = res.items ?? [];
			const store = runtime.store.getState();
			store.setField("minigames", (prevItems) =>
				stateSaveQueueRef.current.mergeRefreshedList(list, prevItems, saveEpochAtStart),
			);
			store.setField("activeMinigameId", (cur) =>
				cur && list.some((g) => g.id === cur) ? cur : null,
			);
		} catch {
			// Ignore transient or aborted minigame list fetches.
		} finally {
			if (seq === minigamesSeqRef.current) {
				runtime.store.getState().setField("minigamesLoading", false);
			}
		}
	}, [runtime]);

	useEffect(() => {
		void refreshMinigames();
		return () => {
			minigamesAbortRef.current?.abort();
		};
	}, [refreshMinigames]);

	useEffect(() => {
		const wasOpen = prevMinigameOpenRef.current;
		prevMinigameOpenRef.current = minigameOpen;
		if (!minigameOpen) {
			minigameDispatcherRef.current?.reset();
			if (wasOpen) {
				runtime.feedback.resetActivePetPerformance();
			}
		}
	}, [minigameOpen, runtime]);

	const activeMinigameVersionTag = activeMinigame?.versionTag ?? "";
	useEffect(() => {
		void activeMinigameId;
		void activeMinigameVersionTag;
		minigameDispatcherRef.current?.reset();
	}, [activeMinigameId, activeMinigameVersionTag]);

	useEffect(() => {
		if (minigameOpen && !activeMinigame) {
			closeMinigameDrawer();
		}
	}, [activeMinigame, closeMinigameDrawer, minigameOpen]);

	const handleToggleMinigameTray = useCallback(() => {
		runtime.interaction.lastInteractionAt = Date.now();
		const store = runtime.store.getState();
		if (store.minigameOpen) {
			closeMinigameDrawer();
			return;
		}
		const next = !store.minigameTrayOpen;
		if (!next) {
			launchSeqRef.current += 1;
		} else {
			runtime.feedback.resetActivePetPerformance();
			store.patch({
				contextMenu: null,
				interactionPanel: null,
				inventoryOpen: false,
				chatOpen: false,
				railPanelOpen: false,
			});
			store.bumpRailCloseSignal();
			void refreshMinigames();
		}
		store.setField("minigameTrayOpen", next);
	}, [closeMinigameDrawer, refreshMinigames, runtime]);

	const handleLaunchMinigame = useCallback(
		(gameId: string) => {
			runtime.interaction.lastInteractionAt = Date.now();
			runtime.feedback.resetActivePetPerformance();
			const seq = ++launchSeqRef.current;
			const openNow = () => {
				if (launchSeqRef.current !== seq) return;
				const store = runtime.store.getState();
				store.patch({
					minigameTrayOpen: false,
					inventoryOpen: false,
					contextMenu: null,
					interactionPanel: null,
					chatOpen: false,
					railPanelOpen: false,
					activeMinigameId: gameId,
					minigameOpen: true,
				});
				store.bumpRailCloseSignal();
				void refreshMinigames();
			};
			if (stateSaveQueueRef.current.pendingCount(gameId) > 0) {
				void stateSaveQueueRef.current.waitForIdle(gameId).then(openNow);
				return;
			}
			openNow();
		},
		[refreshMinigames, runtime],
	);

	const handleBackToMinigameTray = useCallback(() => {
		runtime.interaction.lastInteractionAt = Date.now();
		closeMinigameDrawer();
		const store = runtime.store.getState();
		store.patch({
			inventoryOpen: false,
			contextMenu: null,
			interactionPanel: null,
			chatOpen: false,
			railPanelOpen: false,
			minigameTrayOpen: true,
		});
		store.bumpRailCloseSignal();
		void refreshMinigames();
	}, [closeMinigameDrawer, refreshMinigames, runtime]);

	const handleMinigameEvent = useCallback(
		(game: MinigameView, eventKey: string, payload: Record<string, unknown>) => {
			runtime.interaction.lastInteractionAt = Date.now();
			const ruleRuntime = runtime.engines.ruleRuntime;
			if (!ruleRuntime) {
				return;
			}
			if (minigameDispatcherRef.current === null) {
				minigameDispatcherRef.current = new MinigameEventDispatcher();
			}
			const activeExec = ruleRuntime.getSnapshot().activeExecution;
			const decision = minigameDispatcherRef.current.evaluate({
				game,
				eventKey,
				payload,
				conversationBusy:
					runtime.flags.isConversationBusy || runtime.store.getState().voiceCallPhase !== "off",
			});
			if (!decision.accepted) {
				return;
			}
			// Preserve an in-flight minigame companion clip unless this event is urgent (P0).
			if (activeExec !== null && !decision.forcePreempt) {
				return;
			}
			let played = false;
			if (decision.mode === "rule" && decision.ruleId) {
				const targetRuleId = decision.ruleId.trim();
				const targetRule = ruleRuntime.getSnapshot().rules.find((r) => r.id === targetRuleId);
				if (targetRule && !isRuleSupportedForMinigame(targetRule)) {
					return;
				}
				played = ruleRuntime.dispatchRuleById(targetRuleId, {
					ignoreCooldown: true,
					forcePreempt: true,
				});
			} else if (decision.mode === "custom" && decision.synthesizedRule) {
				played = ruleRuntime.playRuleDirect(decision.synthesizedRule, {
					forcePreempt: true,
				});
			}
			if (played) {
				minigameDispatcherRef.current.commit(decision);
			}
		},
		[runtime],
	);

	const handleMinigameReportScore = useCallback(
		(game: MinigameView, score: number, meta: Record<string, unknown>) => {
			void runtime.api
				.reportMinigameScore(game.id, { score, meta })
				.then((res) => {
					runtime.store
						.getState()
						.setField("minigames", (prev) =>
							prev.map((item) => (item.id === res.gameId ? { ...item, record: res.record } : item)),
						);
				})
				.catch(() => {
					// Ignore non-fatal score persistence errors.
				});
		},
		[runtime],
	);

	// Serialize state saves per game so PUTs hit the server in state_set order and an older
	// response can never overwrite a newer state in the store.
	const handleMinigameSaveState = useCallback(
		(game: MinigameView, key: string, value: unknown) => {
			const gameId = game.id;
			void stateSaveQueueRef.current.enqueue(
				gameId,
				() => runtime.api.saveMinigameState(gameId, { key, value }),
				(res) => {
					runtime.store
						.getState()
						.setField("minigames", (prevItems) =>
							prevItems.map((item) =>
								item.id === res.gameId ? { ...item, state: res.state } : item,
							),
						);
				},
			);
		},
		[runtime],
	);

	return {
		activeMinigame,
		refreshMinigames,
		closeMinigameDrawer,
		handleToggleMinigameTray,
		handleLaunchMinigame,
		handleBackToMinigameTray,
		handleMinigameEvent,
		handleMinigameReportScore,
		handleMinigameSaveState,
	};
}
