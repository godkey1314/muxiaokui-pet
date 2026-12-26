import {
	type CompanionFeatureFlags,
	type DSHStatusResponse,
	type UpdateCompanionFeaturesRequest,
	calcBootstrapPercent,
	getRequiredRuntimeIdsForFeatures,
	isChatRuntimeBootstrapBlocking,
	isVoiceRuntimeBootstrapActive,
	resolveCompanionCapabilities,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef } from "react";
import { useShallow } from "zustand/react/shallow";
import type { SensoryRuntimeSnapshot } from "../components/ModelHubRail.tsx";
import type { PlayerRuntime } from "../runtime/playerRuntime.ts";
import { usePlayerStore } from "../store/usePlayerStore.ts";

function useCompanionPoll(enabled: boolean, run: (signal: AbortSignal) => Promise<void>) {
	useEffect(() => {
		if (!enabled) return;
		let cancelled = false;
		let timerId: ReturnType<typeof globalThis.setTimeout> | null = null;
		let errorPolls = 0;
		const ctrl = new AbortController();
		const tick = async () => {
			try {
				await run(ctrl.signal);
				if (cancelled) return;
				errorPolls = 0;
			} catch (err) {
				if (cancelled || (err instanceof DOMException && err.name === "AbortError")) return;
				errorPolls += 1;
				if (errorPolls >= 6) return;
			}
			if (!cancelled) timerId = globalThis.setTimeout(() => void tick(), 1000);
		};
		void tick();
		return () => {
			cancelled = true;
			if (timerId !== null) globalThis.clearTimeout(timerId);
			ctrl.abort();
		};
	}, [enabled, run]);
}

export function useCompanionFeatures(
	runtime: PlayerRuntime,
	params: {
		ensureAdvancedEnvChecked: (opts?: { showOnboardingIfMissing?: boolean }) => Promise<void>;
		refreshSensorySnapshot: (signal?: AbortSignal) => Promise<SensoryRuntimeSnapshot | null>;
	},
) {
	const { ensureAdvancedEnvChecked, refreshSensorySnapshot } = params;
	const unmountedRef = useRef(false);
	const pendingIncludeSensoryRef = useRef(false);
	const companionSyncAbortRef = useRef<AbortController | null>(null);
	const companionSyncTimerRef = useRef<ReturnType<typeof globalThis.setTimeout> | null>(null);

	useEffect(() => {
		unmountedRef.current = false;
		return () => {
			unmountedRef.current = true;
			companionSyncAbortRef.current?.abort();
			if (companionSyncTimerRef.current !== null) {
				globalThis.clearTimeout(companionSyncTimerRef.current);
				companionSyncTimerRef.current = null;
			}
		};
	}, []);

	const s = usePlayerStore(
		useShallow((st) => ({
			companionFeatures: st.companionFeatures,
			featureWriteInFlight: st.featureWriteInFlight,
			writingFeatures: st.writingFeatures,
			voiceCallTransitioning: st.voiceCallTransitioning,
			env: st.env,
			envChecking: st.envChecking,
			bootstrap: st.bootstrap,
			runtimeError: st.runtimeError,
			dshStatus: st.dshStatus,
			wsState: st.wsState,
			voiceRuntimeStatus: st.voiceRuntimeStatus,
			sensoryState: st.sensoryState,
			sensoryLoaded: st.sensoryLoaded,
			onboardingNotice: st.onboardingNotice,
			generating: st.generating,
			sending: st.sending,
			needsBrainSetup: st.needsBrainSetup,
			voiceCallPhase: st.voiceCallPhase,
			stageMediaPhase: st.stageMedia.phase,
		})),
	);

	const applyDshStatus = useCallback(
		(st: DSHStatusResponse) => {
			const store = runtime.store.getState();
			const prev = store.dshStatus;
			store.setField("dshStatus", st);
			if (st.state === "ready" && prev?.state !== "ready") {
				store.setField("chatError", null);
			}
			if (
				store.companionFeatures.aiChatEnabled &&
				st.state === "ready" &&
				(prev?.state !== "ready" || prev?.activeSessionId !== st.activeSessionId)
			) {
				void runtime.bridge.loadChatHistory();
			}
		},
		[runtime],
	);

	const syncDerivedUiForFeatures = useCallback(
		(flags: CompanionFeatureFlags) => {
			const store = runtime.store.getState();
			if (!flags.voiceCallEnabled) {
				runtime.bridge.stopVoiceCallSession();
				store.setField("voiceNotice", null);
			}
			if (!flags.aiChatEnabled) {
				store.patch({
					chatOpen: false,
					chatError: null,
					needsBrainSetup: false,
					subtitle: "",
					subtitleProactive: false,
				});
				// With「AI 对话」off but「语音通话」on, userEcho carries the recognized-text echo
				// capsule; keep it so periodic snapshots never wipe the only visible transcript.
				if (!flags.voiceCallEnabled) {
					store.setField("userEcho", "");
				}
			}
			if (!flags.aiChatEnabled && !flags.voiceSpeakEnabled && !flags.voiceCallEnabled) {
				store.patch({ onboardingNotice: null, bubbleActive: false });
			} else {
				const needChat = flags.aiChatEnabled;
				store.setField("onboardingNotice", (cur) => {
					if (!cur) return null;
					if (!needChat && cur.scope === "chat") return null;
					return cur;
				});
			}
		},
		[runtime],
	);

	const syncCompanionStateSnapshot = useCallback(
		async (opts?: { includeSensory?: boolean }) => {
			if (opts?.includeSensory) {
				pendingIncludeSensoryRef.current = true;
			}
			const needSensory = pendingIncludeSensoryRef.current;
			companionSyncAbortRef.current?.abort();
			const ctrl = new AbortController();
			companionSyncAbortRef.current = ctrl;
			const signal = ctrl.signal;
			const tasks: Promise<void>[] = [];

			tasks.push(
				runtime.api
					.getVoiceRuntimeStatus(signal)
					.then((st) => {
						if (!signal.aborted && !unmountedRef.current) {
							runtime.store.getState().setField("voiceRuntimeStatus", st);
						}
					})
					.catch(() => {}),
			);

			const stNow = runtime.store.getState();
			const curFeatures = stNow.companionFeatures;
			const curDsh = stNow.dshStatus;
			const shouldFetchDsh =
				curFeatures.aiChatEnabled ||
				(curDsh !== null &&
					(curDsh.state !== "stopped" ||
						(curDsh.localLlm !== undefined && curDsh.localLlm.state !== "stopped")));
			if (shouldFetchDsh) {
				tasks.push(
					runtime.api
						.getDSHStatus(signal)
						.then((st) => {
							if (!signal.aborted && !unmountedRef.current) {
								applyDshStatus(st);
							}
						})
						.catch(() => {}),
				);
			}

			if (!runtime.featureWriter.isWritePending()) {
				tasks.push(
					runtime.api
						.getCompanionFeatures(signal)
						.then((flags) => {
							if (
								signal.aborted ||
								unmountedRef.current ||
								runtime.featureWriter.isWritePending()
							) {
								return;
							}
							const prev = runtime.store.getState().companionFeatures;
							runtime.featureWriter.setSyncedFeatures(flags);
							runtime.store.getState().setField("companionFeatures", flags);
							syncDerivedUiForFeatures(flags);
							if (flags.aiChatEnabled && !shouldFetchDsh) {
								void runtime.api
									.getDSHStatus(signal)
									.then((st) => {
										if (!signal.aborted && !unmountedRef.current) {
											applyDshStatus(st);
										}
									})
									.catch(() => {});
							}
							if (
								(flags.aiChatEnabled && !prev.aiChatEnabled) ||
								(flags.voiceSpeakEnabled && !prev.voiceSpeakEnabled) ||
								(flags.voiceCallEnabled && !prev.voiceCallEnabled)
							) {
								void ensureAdvancedEnvChecked({ showOnboardingIfMissing: false });
							}
						})
						.catch(() => {}),
				);
			}

			if (
				needSensory ||
				curFeatures.voiceSpeakEnabled ||
				curFeatures.voiceCallEnabled ||
				stNow.sensoryLoaded
			) {
				tasks.push(
					refreshSensorySnapshot(signal).then((snap) => {
						if (snap !== null && !signal.aborted) {
							pendingIncludeSensoryRef.current = false;
						}
					}),
				);
			}

			await Promise.all(tasks);
		},
		[
			applyDshStatus,
			ensureAdvancedEnvChecked,
			refreshSensorySnapshot,
			runtime,
			syncDerivedUiForFeatures,
		],
	);

	const scheduleCompanionStateSync = useCallback(
		(opts?: { includeSensory?: boolean }) => {
			if (opts?.includeSensory) {
				pendingIncludeSensoryRef.current = true;
			}
			if (companionSyncTimerRef.current !== null) {
				globalThis.clearTimeout(companionSyncTimerRef.current);
			}
			companionSyncTimerRef.current = globalThis.setTimeout(() => {
				companionSyncTimerRef.current = null;
				void syncCompanionStateSnapshot();
			}, 120);
		},
		[syncCompanionStateSnapshot],
	);

	const handleUpdateFeatures = useCallback(
		(patch: UpdateCompanionFeaturesRequest, opts?: { fromVoiceCallCoordinator?: boolean }) =>
			runtime.featureWriter.updateFeatures(patch, opts),
		[runtime],
	);

	const handleToggleFeatureForRail = useCallback(
		(patch: UpdateCompanionFeaturesRequest) => {
			if (patch.voiceCallEnabled !== undefined) {
				void runtime.bridge.handleSetVoiceCallEnabled(patch.voiceCallEnabled);
				return;
			}
			void runtime.featureWriter.updateFeatures(patch);
		},
		[runtime],
	);

	const anyAdvancedEnabled =
		s.companionFeatures.aiChatEnabled ||
		s.companionFeatures.voiceSpeakEnabled ||
		s.companionFeatures.voiceCallEnabled;
	const anyChatWsEnabled = s.companionFeatures.aiChatEnabled;
	const anyVoiceFeatureEnabled =
		s.companionFeatures.voiceSpeakEnabled || s.companionFeatures.voiceCallEnabled;
	const localLlmStateVal = s.dshStatus?.localLlm?.state ?? null;

	const requiredRuntimeIds = useMemo(
		() => getRequiredRuntimeIdsForFeatures(s.companionFeatures, s.sensoryState),
		[s.companionFeatures, s.sensoryState],
	);
	const missingRuntimes = s.env
		? requiredRuntimeIds.length > 0
			? s.env.runtimes.filter(
					(r) => (requiredRuntimeIds as readonly string[]).includes(r.id) && !r.ready,
				).length
			: anyAdvancedEnabled
				? 0
				: s.env.runtimes.filter((r) => !r.ready).length
		: 0;
	const allRuntimesReady = Boolean(s.env) && missingRuntimes === 0;
	const chatBootstrapBlocking = isChatRuntimeBootstrapBlocking(s.bootstrap);
	const voiceBootstrapActive = isVoiceRuntimeBootstrapActive(s.bootstrap);
	const relevantBootstrapActive =
		chatBootstrapBlocking ||
		(anyVoiceFeatureEnabled && voiceBootstrapActive) ||
		(s.bootstrap.active && s.bootstrap.scope === "chat" && s.companionFeatures.aiChatEnabled);
	const bootstrapPercent = calcBootstrapPercent(s.bootstrap);
	const voiceScopeActive =
		s.bootstrap.scope === "voice" ||
		s.bootstrap.scope === "voice-stt" ||
		s.bootstrap.scope === "voice-tts" ||
		(!chatBootstrapBlocking && voiceBootstrapActive);
	const bootstrapBannerLabel = voiceScopeActive
		? "正在准备声音环境"
		: s.bootstrap.scope === "chat"
			? "正在准备对话环境"
			: "正在准备运行环境";
	const showBootstrapBanner = anyAdvancedEnabled && relevantBootstrapActive;
	const showRuntimeErrorBanner =
		anyAdvancedEnabled && !s.bootstrap.active && !allRuntimesReady && Boolean(s.runtimeError);
	const showWsExhaustedBanner = anyChatWsEnabled && s.wsState === "exhausted";
	const topBannerVisible = showBootstrapBanner || showRuntimeErrorBanner || showWsExhaustedBanner;

	const activeOnboardingHint =
		anyAdvancedEnabled && s.onboardingNotice ? s.onboardingNotice.hint : null;
	const activeNeedsBrainSetup =
		s.companionFeatures.aiChatEnabled && s.needsBrainSetup && !activeOnboardingHint;
	const hasChatOnboardingHint = Boolean(activeOnboardingHint);

	const capabilities = useMemo(
		() =>
			resolveCompanionCapabilities({
				features: s.companionFeatures,
				featureWriteInFlight: s.featureWriteInFlight,
				writingFeatures: s.writingFeatures,
				voiceCallTransitioning: s.voiceCallTransitioning,
				env: s.env,
				bootstrap: s.bootstrap,
				dshStatus: s.dshStatus,
				voiceRuntimeStatus: s.voiceRuntimeStatus,
				sensory: { ...s.sensoryState, loaded: s.sensoryLoaded },
				hasChatOnboardingHint,
				needsBrainSetup: activeNeedsBrainSetup,
			}),
		[
			s.companionFeatures,
			s.featureWriteInFlight,
			s.writingFeatures,
			s.voiceCallTransitioning,
			s.env,
			s.bootstrap,
			s.dshStatus,
			s.voiceRuntimeStatus,
			s.sensoryState,
			s.sensoryLoaded,
			hasChatOnboardingHint,
			activeNeedsBrainSetup,
		],
	);
	const featureLocks = capabilities.locks;
	const canShowChatBar = capabilities.aiChat.canUse;

	// Transitional fallback polls driven directly by unified capability stages.
	const shouldPollVoiceRuntime = Boolean(
		!s.featureWriteInFlight &&
			(capabilities.voiceSpeak.stage === "stopping" ||
				capabilities.voiceCall.stage === "stopping" ||
				(s.companionFeatures.voiceSpeakEnabled &&
					s.sensoryState.ttsMode === "local" &&
					capabilities.voiceSpeak.stage === "starting") ||
				(s.companionFeatures.voiceCallEnabled &&
					s.sensoryState.sttMode === "local" &&
					capabilities.voiceCall.stage === "starting")),
	);
	const pollVoiceRuntime = useCallback(
		async (signal: AbortSignal) => {
			const st = await runtime.api.getVoiceRuntimeStatus(signal);
			if (!signal.aborted) {
				runtime.store.getState().setField("voiceRuntimeStatus", st);
			}
		},
		[runtime],
	);
	useCompanionPoll(shouldPollVoiceRuntime, pollVoiceRuntime);

	const shouldPollAiRuntime = Boolean(
		!s.featureWriteInFlight &&
			(capabilities.aiChat.stage === "stopping" ||
				capabilities.aiChat.stage === "starting" ||
				localLlmStateVal === "stopping" ||
				localLlmStateVal === "starting"),
	);
	const pollAiRuntime = useCallback(
		async (signal: AbortSignal) => {
			const st = await runtime.api.getDSHStatus(signal);
			if (!signal.aborted) {
				applyDshStatus(st);
			}
		},
		[applyDshStatus, runtime],
	);
	useCompanionPoll(shouldPollAiRuntime, pollAiRuntime);

	const micActive = s.voiceCallPhase !== "off";
	const isSpeakingOrBusy = s.generating || s.stageMediaPhase !== "idle";
	const isVoiceWarming =
		capabilities.effectiveVoiceState === "starting" ||
		capabilities.effectiveVoiceState === "warming";
	const isVoiceStopping = capabilities.effectiveVoiceState === "stopping";
	const isLocalLlmTransitioning =
		s.dshStatus?.localLlm?.state === "starting" || s.dshStatus?.localLlm?.state === "stopping";
	const isDshPreparing =
		anyChatWsEnabled &&
		(s.dshStatus?.state === "starting" ||
			s.wsState === "connecting" ||
			s.wsState === "reconnecting");
	const isPreparing =
		(anyAdvancedEnabled &&
			(relevantBootstrapActive ||
				s.envChecking ||
				isVoiceWarming ||
				isDshPreparing ||
				s.voiceCallPhase === "starting")) ||
		isVoiceStopping ||
		isLocalLlmTransitioning;
	const suppressMicSilenceAlert = Boolean(
		s.voiceCallPhase === "transcribing" ||
			s.generating ||
			s.sending ||
			s.stageMediaPhase !== "idle" ||
			isPreparing,
	);

	useLayoutEffect(() => {
		runtime.featureWriter.setFeatureLocks(featureLocks);
		runtime.flags.suppressMicSilenceAlert = suppressMicSilenceAlert;
		runtime.bridge.syncCompanionStateSnapshot = syncCompanionStateSnapshot;
		runtime.bridge.scheduleCompanionStateSync = scheduleCompanionStateSync;
		runtime.bridge.syncDerivedUiForFeatures = syncDerivedUiForFeatures;
	}, [
		featureLocks,
		runtime,
		scheduleCompanionStateSync,
		suppressMicSilenceAlert,
		syncCompanionStateSnapshot,
		syncDerivedUiForFeatures,
	]);

	return {
		anyAdvancedEnabled,
		anyChatWsEnabled,
		anyVoiceFeatureEnabled,
		allRuntimesReady,
		chatBootstrapBlocking,
		bootstrapPercent,
		bootstrapBannerLabel,
		showBootstrapBanner,
		showRuntimeErrorBanner,
		showWsExhaustedBanner,
		topBannerVisible,
		activeOnboardingHint,
		activeNeedsBrainSetup,
		capabilities,
		featureLocks,
		canShowChatBar,
		micActive,
		isSpeakingOrBusy,
		isPreparing,
		suppressMicSilenceAlert,
		applyDshStatus,
		scheduleCompanionStateSync,
		handleUpdateFeatures,
		handleToggleFeatureForRail,
	};
}
