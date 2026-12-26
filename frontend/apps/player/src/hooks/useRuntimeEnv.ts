import {
	ApiClientError,
	CHAT_RUNTIME_IDS,
	type EnvReport,
	type RuntimeBootstrapScope,
	getRequiredRuntimeIdsForFeatures,
	isChatRuntimeBootstrapBlocking,
	selectReadyLocalModel,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useLayoutEffect, useRef } from "react";
import type { SensoryRuntimeSnapshot } from "../components/ModelHubRail.tsx";
import {
	shouldRefreshEnvOnRailOpen,
	shouldSyncPlayerRuntimeState,
} from "../runtime/companionFeatureController.ts";
import type { PlayerRuntime } from "../runtime/playerRuntime.ts";
import { usePlayerStore } from "../store/usePlayerStore.ts";

export function useRuntimeEnv(runtime: PlayerRuntime) {
	const bootstrapActive = usePlayerStore((s) => s.bootstrap.active);
	const bootstrap = usePlayerStore((s) => s.bootstrap);
	const railPanelOpen = usePlayerStore((s) => s.railPanelOpen);
	const unmountedRef = useRef(false);
	const envSeqRef = useRef(0);
	const rtSeqRef = useRef(0);
	const pollSeqRef = useRef(0);
	const envAbortRef = useRef<AbortController | null>(null);
	const rtAbortRef = useRef<AbortController | null>(null);
	const envSyncTimerRef = useRef<ReturnType<typeof globalThis.setTimeout> | null>(null);
	const activeEnvIntentRef = useRef<{
		showOnboardingIfMissing: boolean;
		surfaceError: boolean;
	} | null>(null);
	const prevBootstrapActiveRef = useRef(false);
	const prevChatBootstrapBlockingRef = useRef(false);

	// Fast (~1ms) runtime-only sync decoupled from slow multi-process GET /api/env probes so SSE
	// bursts never starve bootstrap progress takeover.
	const refreshRuntimeStatusSilent = useCallback(() => {
		rtAbortRef.current?.abort();
		const ctrl = new AbortController();
		rtAbortRef.current = ctrl;
		const rtSeq = ++rtSeqRef.current;
		++pollSeqRef.current;
		void runtime.api
			.getRuntimeItems(ctrl.signal)
			.then((rtData) => {
				if (!ctrl.signal.aborted && rtSeq === rtSeqRef.current) {
					const st = runtime.store.getState();
					st.setField("bootstrap", rtData.bootstrap);
					if (rtData.bootstrap.active) {
						st.setField("onboardingNotice", null);
					}
				}
			})
			.catch(() => {
				// Ignore transient/aborted silent runtime sync errors.
			});
	}, [runtime]);

	const runEnvCheck = useCallback(
		async (opts?: { showOnboardingIfMissing?: boolean; surfaceError?: boolean }) => {
			if (envSyncTimerRef.current !== null) {
				globalThis.clearTimeout(envSyncTimerRef.current);
				envSyncTimerRef.current = null;
			}
			// Preserve explicit onboarding/error intent if a silent SSE sync supersedes an explicit check.
			const prevIntent = activeEnvIntentRef.current;
			const showOnboardingIfMissing = Boolean(
				opts?.showOnboardingIfMissing || prevIntent?.showOnboardingIfMissing,
			);
			const surfaceError = Boolean(opts?.surfaceError || prevIntent?.surfaceError);
			activeEnvIntentRef.current =
				showOnboardingIfMissing || surfaceError ? { showOnboardingIfMissing, surfaceError } : null;

			envAbortRef.current?.abort();
			const envCtrl = new AbortController();
			envAbortRef.current = envCtrl;
			const envSeq = ++envSeqRef.current;

			rtAbortRef.current?.abort();
			const rtCtrl = new AbortController();
			rtAbortRef.current = rtCtrl;
			const rtSeq = ++rtSeqRef.current;
			++pollSeqRef.current;

			const stInit = runtime.store.getState();
			if (stInit.env === null || surfaceError) {
				stInit.setField("envChecking", true);
			}
			if (surfaceError) {
				stInit.setField("runtimeError", null);
			}

			let rtResolvedActive = false;
			let rtFailedErr: unknown = null;
			const rtPromise = runtime.api
				.getRuntimeItems(rtCtrl.signal)
				.then((rtData) => {
					if (!rtCtrl.signal.aborted && rtSeq === rtSeqRef.current) {
						rtResolvedActive = rtData.bootstrap.active;
						const st = runtime.store.getState();
						st.setField("bootstrap", rtData.bootstrap);
						if (rtData.bootstrap.active) {
							st.setField("onboardingNotice", null);
						}
					}
				})
				.catch((err) => {
					rtFailedErr = err;
				});

			try {
				let envData: EnvReport | null = null;
				try {
					const fetchedEnv = await runtime.api.getEnv({ refresh: false, signal: envCtrl.signal });
					if (envCtrl.signal.aborted || envSeq !== envSeqRef.current) {
						return;
					}
					envData = fetchedEnv;
					const st = runtime.store.getState();
					st.setField("env", envData);
					const reqIds = getRequiredRuntimeIdsForFeatures(st.companionFeatures, st.sensoryState);
					const reqIdList: readonly string[] = reqIds;
					const anyFeatureNow =
						st.companionFeatures.aiChatEnabled ||
						st.companionFeatures.voiceSpeakEnabled ||
						st.companionFeatures.voiceCallEnabled;
					const reqMissing =
						reqIdList.length > 0
							? envData.runtimes.filter((r) => reqIdList.includes(r.id) && !r.ready)
							: anyFeatureNow
								? []
								: envData.runtimes.filter((r) => !r.ready);
					if (reqMissing.length === 0) {
						st.patch({ runtimeError: null, onboardingNotice: null });
					}
				} catch (err) {
					if (
						surfaceError &&
						!envCtrl.signal.aborted &&
						envSeq === envSeqRef.current &&
						!(err instanceof DOMException && err.name === "AbortError")
					) {
						runtime.store
							.getState()
							.setField("runtimeError", err instanceof Error ? err.message : "检测运行环境失败");
					}
				}

				await rtPromise;
				if (envCtrl.signal.aborted || envSeq !== envSeqRef.current) {
					return;
				}
				if (
					envData &&
					rtFailedErr &&
					surfaceError &&
					!rtCtrl.signal.aborted &&
					rtSeq === rtSeqRef.current &&
					!(rtFailedErr instanceof DOMException && rtFailedErr.name === "AbortError")
				) {
					runtime.store
						.getState()
						.setField(
							"runtimeError",
							rtFailedErr instanceof Error ? rtFailedErr.message : "检测运行环境失败",
						);
				}

				if (envData) {
					const st = runtime.store.getState();
					const rtActive = rtSeq === rtSeqRef.current ? rtResolvedActive : st.bootstrap.active;
					const featuresNow = st.companionFeatures;
					const needChat = featuresNow.aiChatEnabled;
					const chatMissing =
						needChat &&
						envData.runtimes.some(
							(r) => (CHAT_RUNTIME_IDS as readonly string[]).includes(r.id) && !r.ready,
						);
					// Local voice environments are installed only from the "模型与环境" panel; only the chat
					// runtime still offers an automatic onboarding bubble.
					if (chatMissing && !rtActive) {
						if (showOnboardingIfMissing) {
							st.setField("onboardingNotice", {
								scope: "chat",
								hint: "第一次聊前需要我收拾一下对话运行环境，点一下就能自动准备好～",
							});
							st.setField("bubbleActive", true);
						}
					} else {
						st.setField("onboardingNotice", null);
					}
				}
			} finally {
				if (!envCtrl.signal.aborted && envSeq === envSeqRef.current) {
					runtime.store.getState().setField("envChecking", false);
					activeEnvIntentRef.current = null;
				}
			}
		},
		[runtime],
	);

	const refreshEnvSilent = useCallback(() => {
		void runEnvCheck({ showOnboardingIfMissing: false, surfaceError: false });
	}, [runEnvCheck]);

	const syncRuntimeFromEvent = useCallback(() => {
		refreshRuntimeStatusSilent();
		if (envSyncTimerRef.current !== null) {
			globalThis.clearTimeout(envSyncTimerRef.current);
		}
		envSyncTimerRef.current = globalThis.setTimeout(() => {
			envSyncTimerRef.current = null;
			void runEnvCheck({ showOnboardingIfMissing: false, surfaceError: false });
		}, 180);
	}, [refreshRuntimeStatusSilent, runEnvCheck]);

	const shouldSyncRuntimeState = useCallback(() => {
		const st = runtime.store.getState();
		return shouldSyncPlayerRuntimeState(
			st.companionFeatures,
			st.bootstrap.active,
			st.railPanelOpen,
		);
	}, [runtime]);

	// Opening the model hub (even with every feature switch off) must load env so the local
	// voice-env status bars can show missing/ready instead of staying on "checking...".
	useEffect(() => {
		if (!shouldRefreshEnvOnRailOpen(railPanelOpen, runtime.store.getState().env !== null)) {
			return;
		}
		refreshEnvSilent();
	}, [railPanelOpen, refreshEnvSilent, runtime]);

	const ensureAdvancedEnvChecked = useCallback(
		(opts?: { showOnboardingIfMissing?: boolean }) =>
			runEnvCheck({
				showOnboardingIfMissing: opts?.showOnboardingIfMissing,
				surfaceError: true,
			}),
		[runEnvCheck],
	);

	const refreshSensorySnapshot = useCallback(
		async (signal?: AbortSignal): Promise<SensoryRuntimeSnapshot | null> => {
			try {
				const [cfgRes, modelsRes] = await Promise.all([
					runtime.api.getSensoryConfigs(signal),
					runtime.api.getModels(signal),
				]);
				if (signal?.aborted || unmountedRef.current) {
					return null;
				}
				const sttCfg = (cfgRes.items ?? []).find((c) => c.slot === "stt");
				const ttsCfg = (cfgRes.items ?? []).find((c) => c.slot === "tts");
				const modelItems = modelsRes.items ?? [];
				const sttModel = selectReadyLocalModel(modelItems, "stt", sttCfg?.providerId);
				const ttsModel = selectReadyLocalModel(modelItems, "tts", ttsCfg?.providerId);
				const sttMode = sttCfg?.mode ?? "local";
				const ttsMode = ttsCfg?.mode ?? "local";
				const snapshot: SensoryRuntimeSnapshot = {
					sttMode,
					ttsMode,
					sttReady:
						sttMode === "local"
							? sttModel?.status === "ready"
							: sttMode === "api" && Boolean(sttCfg?.endpoint),
					ttsReady:
						ttsMode === "local"
							? ttsModel?.status === "ready"
							: ttsMode === "api" && Boolean(ttsCfg?.endpoint),
				};
				runtime.store.getState().patch({ sensoryLoaded: true, sensoryState: snapshot });
				return snapshot;
			} catch {
				return null;
			}
		},
		[runtime],
	);

	// Load persisted opt-in feature flags once on startup (default all false until backend responds).
	useEffect(() => {
		unmountedRef.current = false;
		const ctrl = new AbortController();
		void runtime.api
			.getCompanionFeatures(ctrl.signal)
			.then((flags) => {
				if (ctrl.signal.aborted || unmountedRef.current) {
					return;
				}
				// Always mark initial hydration done even if the user clicked a toggle before startup GET returned.
				runtime.store.getState().setField("initialFeaturesLoaded", true);
				if (runtime.featureWriter.hasLocalMutation() || runtime.featureWriter.isWritePending()) {
					return;
				}
				runtime.featureWriter.setSyncedFeatures(flags);
				runtime.store.getState().setField("companionFeatures", flags);
				if (flags.aiChatEnabled || flags.voiceSpeakEnabled || flags.voiceCallEnabled) {
					void ensureAdvancedEnvChecked({ showOnboardingIfMissing: false });
				}
				if (flags.voiceSpeakEnabled || flags.voiceCallEnabled) {
					void refreshSensorySnapshot(ctrl.signal);
					void runtime.api
						.getVoiceRuntimeStatus(ctrl.signal)
						.then((st) => {
							if (!ctrl.signal.aborted && !unmountedRef.current) {
								runtime.store.getState().setField("voiceRuntimeStatus", st);
							}
						})
						.catch(() => {});
				}
			})
			.catch(() => {
				// Keep DEFAULT_COMPANION_FEATURES (all false) so basic desktop pet opens cleanly.
				if (!ctrl.signal.aborted && !unmountedRef.current) {
					runtime.store.getState().setField("initialFeaturesLoaded", true);
				}
			});
		return () => {
			unmountedRef.current = true;
			ctrl.abort();
			envAbortRef.current?.abort();
			rtAbortRef.current?.abort();
			if (envSyncTimerRef.current !== null) {
				globalThis.clearTimeout(envSyncTimerRef.current);
				envSyncTimerRef.current = null;
			}
		};
	}, [ensureAdvancedEnvChecked, refreshSensorySnapshot, runtime]);

	// Serial non-overlapping poll while runtime bootstrap is active.
	useEffect(() => {
		if (!bootstrapActive) {
			return;
		}
		let cancelled = false;
		let timerId: ReturnType<typeof globalThis.setTimeout> | null = null;
		const ctrl = new AbortController();

		const tick = async () => {
			const seq = ++pollSeqRef.current;
			const rtSeq = ++rtSeqRef.current;
			try {
				const rtData = await runtime.api.getRuntimeItems(ctrl.signal);
				if (!cancelled && seq === pollSeqRef.current && rtSeq === rtSeqRef.current) {
					runtime.store.getState().setField("bootstrap", rtData.bootstrap);
				}
			} catch {
				// Ignore transient poll errors.
			} finally {
				if (!cancelled) {
					timerId = globalThis.setTimeout(() => {
						void tick();
					}, 900);
				}
			}
		};

		timerId = globalThis.setTimeout(() => {
			void tick();
		}, 900);

		return () => {
			cancelled = true;
			if (timerId !== null) {
				globalThis.clearTimeout(timerId);
			}
			ctrl.abort();
		};
	}, [bootstrapActive, runtime]);

	const handleRepairRuntime = useCallback(
		async (useMirror = true, explicitScope?: RuntimeBootstrapScope) => {
			const st0 = runtime.store.getState();
			if (st0.bootstrapBusy) {
				return;
			}
			// Voice environments are installed explicitly from the "模型与环境" panel; default repair
			// stays on the chat runtime so a banner retry can never trigger a multi-GB voice install.
			const targetScope: RuntimeBootstrapScope = explicitScope ?? "chat";
			st0.patch({ bootstrapBusy: true, runtimeError: null });
			try {
				try {
					await runtime.api.startRuntimeBootstrap(useMirror, targetScope);
				} catch (err) {
					if (!(err instanceof ApiClientError && err.status === 409)) {
						throw err;
					}
				}
				rtAbortRef.current?.abort();
				const rtCtrl = new AbortController();
				rtAbortRef.current = rtCtrl;
				const rtSeq = ++rtSeqRef.current;
				++pollSeqRef.current;
				const rtData = await runtime.api.getRuntimeItems(rtCtrl.signal);
				if (!rtCtrl.signal.aborted && rtSeq === rtSeqRef.current) {
					runtime.store.getState().setField("bootstrap", rtData.bootstrap);
					if (!rtData.bootstrap.active) {
						refreshEnvSilent();
					}
				}
			} catch (err) {
				if (err instanceof DOMException && err.name === "AbortError") {
					return;
				}
				runtime.store
					.getState()
					.setField("runtimeError", err instanceof Error ? err.message : "启动环境修复失败");
			} finally {
				runtime.store.getState().setField("bootstrapBusy", false);
			}
		},
		[refreshEnvSilent, runtime],
	);

	const handleCancelRuntimeBootstrap = useCallback(async () => {
		const st0 = runtime.store.getState();
		if (st0.bootstrapBusy) {
			return;
		}
		st0.patch({ bootstrapBusy: true, runtimeError: null });
		try {
			await runtime.api.cancelRuntimeBootstrap();
			rtAbortRef.current?.abort();
			const rtCtrl = new AbortController();
			rtAbortRef.current = rtCtrl;
			const rtSeq = ++rtSeqRef.current;
			++pollSeqRef.current;
			const rtData = await runtime.api.getRuntimeItems(rtCtrl.signal);
			if (!rtCtrl.signal.aborted && rtSeq === rtSeqRef.current) {
				runtime.store.getState().setField("bootstrap", rtData.bootstrap);
				if (!rtData.bootstrap.active) {
					refreshEnvSilent();
				}
			}
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") {
				return;
			}
			runtime.store
				.getState()
				.setField("runtimeError", err instanceof Error ? err.message : "停止环境补齐失败");
		} finally {
			runtime.store.getState().setField("bootstrapBusy", false);
		}
	}, [refreshEnvSilent, runtime]);

	// Refresh env readiness whenever bootstrap finishes, or immediately when chat core (Node+DSH)
	// finishes mid-run so text chat unblocks without waiting for slow voice-env downloads.
	const chatBootstrapBlockingNow = isChatRuntimeBootstrapBlocking(bootstrap);
	useEffect(() => {
		const wasActive = prevBootstrapActiveRef.current;
		prevBootstrapActiveRef.current = bootstrap.active;
		const wasChatBlocking = prevChatBootstrapBlockingRef.current;
		prevChatBootstrapBlockingRef.current = chatBootstrapBlockingNow;

		if (wasActive && !bootstrap.active) {
			refreshEnvSilent();
			runtime.bridge.scheduleCompanionStateSync();
			return;
		}
		if (wasChatBlocking && !chatBootstrapBlockingNow) {
			refreshEnvSilent();
			runtime.bridge.scheduleCompanionStateSync();
		}
	}, [bootstrap.active, chatBootstrapBlockingNow, refreshEnvSilent, runtime]);

	useLayoutEffect(() => {
		runtime.bridge.ensureAdvancedEnvChecked = ensureAdvancedEnvChecked;
	}, [ensureAdvancedEnvChecked, runtime]);

	return {
		chatBootstrapBlocking: chatBootstrapBlockingNow,
		shouldSyncRuntimeState,
		syncRuntimeFromEvent,
		refreshEnvSilent,
		ensureAdvancedEnvChecked,
		refreshSensorySnapshot,
		handleRepairRuntime,
		handleCancelRuntimeBootstrap,
	};
}
