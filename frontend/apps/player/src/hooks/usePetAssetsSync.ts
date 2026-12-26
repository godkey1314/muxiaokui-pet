import {
	type ActiveLive2DResponse,
	ApiClientError,
	DEFAULT_BUILTIN_ITEM_CATEGORIES,
	type DSHStatusResponse,
	type PetSyncEvent,
	normalizeLive2DDisplay,
	preloadLive2DRenderer,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useLayoutEffect, useRef } from "react";
import { useShallow } from "zustand/react/shallow";
import type { SensoryRuntimeSnapshot } from "../components/ModelHubRail.tsx";
import { PET_ASSETS_REFRESH_MIN_INTERVAL_MS } from "../constants/petLayout.ts";
import type { PlayerRuntime } from "../runtime/playerRuntime.ts";
import { usePlayerStore } from "../store/usePlayerStore.ts";

export function usePetAssetsSync(
	runtime: PlayerRuntime,
	params: {
		shouldSyncRuntimeState: () => boolean;
		syncRuntimeFromEvent: () => void;
		applyDshStatus: (st: DSHStatusResponse) => void;
		scheduleCompanionStateSync: (opts?: { includeSensory?: boolean }) => void;
		refreshMinigames: () => Promise<void>;
		closeMinigameDrawer: () => void;
	},
) {
	const {
		shouldSyncRuntimeState,
		syncRuntimeFromEvent,
		applyDshStatus,
		scheduleCompanionStateSync,
		refreshMinigames,
		closeMinigameDrawer,
	} = params;
	const live2dSeqRef = useRef(0);
	const live2dAbortRef = useRef<AbortController | null>(null);
	const live2dInFlightRef = useRef(false);
	const live2dRetryTimerRef = useRef<ReturnType<typeof globalThis.setTimeout> | null>(null);
	const live2dRetryCountRef = useRef(0);
	const petAssetsAbortRef = useRef<AbortController | null>(null);
	const petAssetsLastFetchedRef = useRef(0);
	const rulesSigRef = useRef("");
	const itemsSigRef = useRef("");
	const animationsSigRef = useRef("");
	const voicePackSigRef = useRef("");

	const { wsState, activeLive2D } = usePlayerStore(
		useShallow((s) => ({
			wsState: s.wsState,
			activeLive2D: s.activeLive2D,
		})),
	);

	const refreshActiveLive2D = useCallback(
		(surfaceError = false) => {
			if (live2dRetryTimerRef.current !== null) {
				globalThis.clearTimeout(live2dRetryTimerRef.current);
				live2dRetryTimerRef.current = null;
			}
			live2dAbortRef.current?.abort();
			const ctrl = new AbortController();
			live2dAbortRef.current = ctrl;
			live2dInFlightRef.current = true;
			const seq = ++live2dSeqRef.current;
			void runtime.api
				.getActiveLive2D(ctrl.signal)
				.then((modelData) => {
					if (ctrl.signal.aborted || seq !== live2dSeqRef.current) {
						return;
					}
					live2dRetryCountRef.current = 0;
					runtime.store.getState().setField("activeLive2D", modelData);
				})
				.catch((err: unknown) => {
					if (ctrl.signal.aborted || seq !== live2dSeqRef.current) {
						return;
					}
					if (err instanceof DOMException && err.name === "AbortError") {
						return;
					}
					const currentModel = runtime.store.getState().activeLive2D;
					const isHttpError = err instanceof ApiClientError && err.status >= 400;
					if (!isHttpError && !currentModel && live2dRetryCountRef.current < 5) {
						live2dRetryCountRef.current += 1;
						live2dRetryTimerRef.current = globalThis.setTimeout(() => {
							live2dRetryTimerRef.current = null;
							refreshActiveLive2D(false);
						}, 1200);
						return;
					}
					if (surfaceError || (isHttpError && !currentModel)) {
						runtime.store.getState().setField("live2dStatus", {
							phase: "error",
							modelId: currentModel?.id ?? null,
							error: err instanceof Error ? err.message : "获取当前 Live2D 形象失败",
						});
					}
				})
				.finally(() => {
					if (seq === live2dSeqRef.current) {
						live2dInFlightRef.current = false;
					}
				});
		},
		[runtime],
	);

	const refreshPetInteractiveAssets = useCallback(
		(force = false) => {
			const nowMs = Date.now();
			if (!force && nowMs - petAssetsLastFetchedRef.current < PET_ASSETS_REFRESH_MIN_INTERVAL_MS) {
				return;
			}
			petAssetsLastFetchedRef.current = nowMs;
			petAssetsAbortRef.current?.abort();
			const ctrl = new AbortController();
			petAssetsAbortRef.current = ctrl;
			void Promise.allSettled([
				runtime.api.getPetRules(ctrl.signal).then((res) => {
					if (ctrl.signal.aborted) {
						return;
					}
					const nextTag = res.versionTag?.trim() ?? "";
					const nextStateVars = res.stateVars ?? [];
					const nextRules = res.rules ?? [];
					const nextSig =
						nextTag ||
						JSON.stringify({
							stateVars: nextStateVars,
							rules: nextRules,
						});
					if (nextSig !== rulesSigRef.current) {
						rulesSigRef.current = nextSig;
						runtime.store.getState().setField("petRulesBundle", {
							stateVars: nextStateVars,
							rules: nextRules,
							versionTag: nextTag,
							loaded: true,
						});
					}
				}),
				runtime.api.listPetItems(ctrl.signal).then((res) => {
					if (ctrl.signal.aborted) {
						return;
					}
					const nextItems = res.items ?? [];
					const nextCats =
						res.categories && res.categories.length > 0
							? res.categories
							: [...DEFAULT_BUILTIN_ITEM_CATEGORIES];
					const nextSig = JSON.stringify({ items: nextItems, categories: nextCats });
					if (nextSig !== itemsSigRef.current) {
						itemsSigRef.current = nextSig;
						const store = runtime.store.getState();
						store.patch({ petItems: nextItems, petItemCategories: nextCats });
						store.setField("inventoryCategory", (prev) =>
							nextCats.some((c) => c.id === prev) ||
							nextItems.some((it) => it.enabled && it.category === prev)
								? prev
								: (nextCats[0]?.id ?? "food"),
						);
					}
				}),
				runtime.api.listPetAnimations(ctrl.signal).then((res) => {
					if (ctrl.signal.aborted) {
						return;
					}
					const nextItems = res.items ?? [];
					const nextSig = JSON.stringify(nextItems);
					if (nextSig !== animationsSigRef.current) {
						animationsSigRef.current = nextSig;
						runtime.store.getState().setField("petAnimations", nextItems);
					}
				}),
				runtime.api.getActiveVoicePack(ctrl.signal).then((vp) => {
					if (ctrl.signal.aborted) {
						return;
					}
					const nextSig = vp
						? vp.versionTag?.trim()
							? `${vp.packId}:${vp.versionTag.trim()}`
							: JSON.stringify(vp)
						: "null";
					if (nextSig !== voicePackSigRef.current) {
						voicePackSigRef.current = nextSig;
						runtime.store.getState().setField("activeVoicePack", vp);
					}
				}),
				runtime.api
					.getActivePack(ctrl.signal)
					.then((pack) => {
						if (ctrl.signal.aborted) {
							return;
						}
						runtime.store.getState().setField("activePackDouyinUrl", pack.douyinUrl?.trim() ?? "");
					})
					.catch((err: unknown) => {
						if (ctrl.signal.aborted) {
							return;
						}
						if (err instanceof ApiClientError && err.status === 404) {
							runtime.store.getState().setField("activePackDouyinUrl", "");
						}
					}),
			]);
		},
		[runtime],
	);

	useEffect(() => {
		void preloadLive2DRenderer();
		refreshActiveLive2D();
		refreshPetInteractiveAssets(true);
		const onFocus = () => {
			refreshActiveLive2D();
			refreshPetInteractiveAssets(false);
		};
		const onVis = () => {
			if (document.visibilityState === "visible") {
				refreshActiveLive2D();
				refreshPetInteractiveAssets(false);
				if (shouldSyncRuntimeState()) {
					syncRuntimeFromEvent();
				}
			}
		};
		window.addEventListener("focus", onFocus);
		document.addEventListener("visibilitychange", onVis);
		return () => {
			if (live2dRetryTimerRef.current !== null) {
				globalThis.clearTimeout(live2dRetryTimerRef.current);
				live2dRetryTimerRef.current = null;
			}
			live2dAbortRef.current?.abort();
			petAssetsAbortRef.current?.abort();
			window.removeEventListener("focus", onFocus);
			document.removeEventListener("visibilitychange", onVis);
		};
	}, [
		refreshActiveLive2D,
		refreshPetInteractiveAssets,
		shouldSyncRuntimeState,
		syncRuntimeFromEvent,
	]);

	// Subscribe to lightweight SSE pet sync stream so external config edits apply instantly.
	useEffect(() => {
		if (typeof EventSource === "undefined") {
			return;
		}
		const es = new EventSource("/api/pet/events");
		let hadOpen = false;
		es.onopen = () => {
			if (hadOpen) {
				if (shouldSyncRuntimeState()) {
					syncRuntimeFromEvent();
				}
				scheduleCompanionStateSync();
			}
			hadOpen = true;
		};
		es.onmessage = (event: MessageEvent<string>) => {
			if (!event.data) {
				return;
			}
			let parsed: PetSyncEvent;
			try {
				parsed = JSON.parse(event.data) as PetSyncEvent;
			} catch {
				return;
			}
			if (parsed.type === "live2d_display_preview" && parsed.display) {
				const store = runtime.store.getState();
				const current = store.activeLive2D;
				if (!current) {
					refreshActiveLive2D(false);
					return;
				}
				if (parsed.modelId && parsed.modelId !== current.id) {
					return;
				}
				const normalized = normalizeLive2DDisplay(parsed.display);
				const nextModel: ActiveLive2DResponse = { ...current, display: normalized };
				store.setField("activeLive2D", (prev) =>
					prev ? { ...prev, display: normalized } : nextModel,
				);
				return;
			}
			if (parsed.type === "live2d_updated") {
				refreshActiveLive2D(false);
				refreshPetInteractiveAssets(true);
				void refreshMinigames();
				return;
			}
			if (parsed.type === "pet_assets_updated") {
				const currentId = runtime.store.getState().activeLive2D?.id;
				if (parsed.modelId && currentId && parsed.modelId !== currentId) {
					return;
				}
				refreshPetInteractiveAssets(true);
				return;
			}
			if (parsed.type === "minigames_updated") {
				const currentId = runtime.store.getState().activeLive2D?.id;
				if (parsed.modelId && currentId && parsed.modelId !== currentId) {
					return;
				}
				void refreshMinigames();
				return;
			}
			if (parsed.type === "runtime_changed") {
				if (shouldSyncRuntimeState()) {
					syncRuntimeFromEvent();
				}
				scheduleCompanionStateSync();
				return;
			}
			if (parsed.type === "companion_state_changed") {
				scheduleCompanionStateSync({ includeSensory: true });
			}
		};
		return () => {
			es.close();
		};
	}, [
		refreshActiveLive2D,
		refreshMinigames,
		refreshPetInteractiveAssets,
		runtime,
		scheduleCompanionStateSync,
		shouldSyncRuntimeState,
		syncRuntimeFromEvent,
	]);

	// Auto-recover active Live2D snapshot once WS connects if initial fetch raced ahead of backend startup.
	useEffect(() => {
		if (wsState === "connected" && !activeLive2D && !live2dInFlightRef.current) {
			refreshActiveLive2D(true);
		}
	}, [wsState, activeLive2D, refreshActiveLive2D]);

	const handleClearRequestedPanel = useCallback(() => {
		runtime.store.getState().setField("requestedRailPanel", null);
	}, [runtime]);

	const handleBrainReadinessChange = useCallback(
		(hasKey: boolean | null) => {
			const store = runtime.store.getState();
			store.setField("brainHasKey", hasKey);
			if (hasKey === true) {
				store.setField("needsBrainSetup", false);
			}
		},
		[runtime],
	);

	const handleDshStatusSync = useCallback(
		(st: DSHStatusResponse) => {
			applyDshStatus(st);
		},
		[applyDshStatus],
	);

	const handleModelsDirChanged = useCallback(() => {
		runtime.store.getState().bumpModelsRefreshKey();
	}, [runtime]);

	const handleSensoryStateChange = useCallback(
		(snapshot: SensoryRuntimeSnapshot) => {
			runtime.store.getState().patch({ sensoryLoaded: true, sensoryState: snapshot });
		},
		[runtime],
	);

	const handleRailPanelOpenChange = useCallback(
		(open: boolean) => {
			const store = runtime.store.getState();
			store.setField("railPanelOpen", open);
			if (open) {
				runtime.feedback.resetActivePetPerformance();
				store.patch({
					chatOpen: false,
					contextMenu: null,
					interactionPanel: null,
					minigameTrayOpen: false,
				});
				closeMinigameDrawer();
			}
		},
		[closeMinigameDrawer, runtime],
	);

	useLayoutEffect(() => {
		runtime.bridge.refreshActiveLive2D = refreshActiveLive2D;
	}, [refreshActiveLive2D, runtime]);

	return {
		handleClearRequestedPanel,
		handleBrainReadinessChange,
		handleDshStatusSync,
		handleModelsDirChanged,
		handleSensoryStateChange,
		handleRailPanelOpenChange,
	};
}
