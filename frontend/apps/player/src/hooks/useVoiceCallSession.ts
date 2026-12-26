import { VoiceCallMonitor, hasSpeakableText } from "@muxiaokui/shared";
import { useCallback, useEffect, useLayoutEffect, useRef } from "react";
import { useShallow } from "zustand/react/shallow";
import type { PlayerRuntime } from "../runtime/playerRuntime.ts";
import { usePlayerStore } from "../store/usePlayerStore.ts";

export function useVoiceCallSession(
	runtime: PlayerRuntime,
	params: {
		voiceCallCanUse: boolean;
		suppressMicSilenceAlert: boolean;
		cancelActiveTranscribe: () => void;
		sendChatText: (
			rawText: string,
			restoreDraftOnError?: boolean,
			affect?: { emotion?: string; events?: string[] },
		) => Promise<void>;
		interruptAll: (opts?: { stopCall?: boolean; quietHint?: boolean }) => Promise<void>;
	},
) {
	const {
		voiceCallCanUse,
		suppressMicSilenceAlert,
		cancelActiveTranscribe,
		sendChatText,
		interruptAll,
	} = params;
	const unmountedRef = useRef(false);
	const voiceCallBusyRef = useRef(false);
	const micStartFailedRef = useRef(false);
	const micStartAttemptRef = useRef(0);
	const voiceNoticeTimerRef = useRef<ReturnType<typeof globalThis.setTimeout> | null>(null);

	useEffect(() => {
		unmountedRef.current = false;
		return () => {
			unmountedRef.current = true;
			cancelActiveTranscribe();
			runtime.engines.voiceCall?.stop();
			runtime.engines.voiceCall = null;
			if (voiceNoticeTimerRef.current !== null) {
				globalThis.clearTimeout(voiceNoticeTimerRef.current);
				voiceNoticeTimerRef.current = null;
			}
		};
	}, [cancelActiveTranscribe, runtime]);

	const { initialFeaturesLoaded, voiceCallEnabled, voiceNotice, railPanelOpen } = usePlayerStore(
		useShallow((s) => ({
			initialFeaturesLoaded: s.initialFeaturesLoaded,
			voiceCallEnabled: s.companionFeatures.voiceCallEnabled,
			voiceNotice: s.voiceNotice,
			railPanelOpen: s.railPanelOpen,
		})),
	);

	const stopVoiceCallSession = useCallback(() => {
		cancelActiveTranscribe();
		runtime.engines.voiceCall?.stop();
		runtime.chatTurn.pendingVoicePayload = null;
		runtime.store.getState().patch({ voiceCallPhase: "off", micSilentAlert: false });
	}, [cancelActiveTranscribe, runtime]);

	const startVoiceCallSession = useCallback(async (): Promise<boolean> => {
		if (runtime.engines.voiceCall?.isActive()) {
			return true;
		}
		if (voiceCallBusyRef.current) {
			return false;
		}
		voiceCallBusyRef.current = true;
		const store = runtime.store.getState();
		store.setField("voiceNotice", null);

		try {
			store.patch({
				voiceCallPhase: "starting",
				micSilentAlert: false,
				bubbleActive: true,
			});
			if (!runtime.engines.voiceCall) {
				runtime.engines.voiceCall = new VoiceCallMonitor();
			}
			const monitor = runtime.engines.voiceCall;
			monitor.setPlaybackActive(runtime.engines.stageMedia?.getState().phase === "speaking");
			monitor.setSilenceAlertSuppressed(runtime.flags.suppressMicSilenceAlert);
			await monitor.start({
				checkTurn: (wavBase64, signal) =>
					runtime.api.checkVoiceTurn({ audioBase64: wavBase64, audioMime: "audio/wav" }, signal),
				onSpeechStateChange: (speaking) => {
					const st = runtime.store.getState();
					if (speaking) {
						st.patch({
							micSilentAlert: false,
							userEcho: "",
							voiceNotice: null,
							chatError: null,
						});
					}
					st.setField("voiceCallPhase", (prev) => {
						if (prev === "off" || prev === "transcribing") {
							return prev;
						}
						return speaking ? "speaking" : "listening";
					});
				},
				onMicSilent: (silent) => {
					const st = runtime.store.getState();
					st.setField("micSilentAlert", silent);
					if (silent) {
						st.setField("bubbleActive", true);
					}
				},
				onBargeIn: () => {
					runtime.feedback.queueDiagnosticEvent({
						timestampMs: Date.now(),
						level: "info",
						category: "vad",
						event: "barge_in",
					});
					void interruptAll({ stopCall: false, quietHint: false });
				},
				onUtterance: (recorded) => {
					URL.revokeObjectURL(recorded.blobUrl);
					if (recorded.peakLevel < 0.008) {
						return;
					}
					cancelActiveTranscribe();
					const ctrl = new AbortController();
					runtime.chatTurn.transcribeAbort = ctrl;
					let timedOut = false;
					const timeoutId = globalThis.setTimeout(() => {
						if (runtime.chatTurn.transcribeAbort === ctrl && !ctrl.signal.aborted) {
							timedOut = true;
							runtime.chatTurn.transcribeTimeout = null;
							ctrl.abort();
						}
					}, 25_000);
					runtime.chatTurn.transcribeTimeout = timeoutId;
					runtime.store.getState().patch({
						userEcho: "",
						subtitle: "",
						subtitleProactive: false,
						chatError: null,
						voiceNotice: null,
						voiceCallPhase: "transcribing",
					});
					void runtime.api
						.transcribeVoice(
							{
								audioBase64: recorded.wavBase64,
								audioMime: "audio/wav",
								language: "zh",
							},
							ctrl.signal,
						)
						.then((res) => {
							if (ctrl.signal.aborted) {
								return;
							}
							const spoken = res.text.trim();
							if (hasSpeakableText(spoken)) {
								// 「语音通话」only owns the voice-input link: transcripts are forwarded to the
								// AI only while「AI 对话」is enabled. With AI chat OFF the recognized text is
								// merely echoed back — no DSH start, no AI reply.
								if (!runtime.store.getState().companionFeatures.aiChatEnabled) {
									runtime.store.getState().setField("userEcho", spoken);
									return;
								}
								const affect = { emotion: res.emotion, events: res.events };
								if (runtime.chatTurn.sending) {
									runtime.chatTurn.pendingVoicePayload = { text: spoken, ...affect };
								} else {
									void sendChatText(spoken, false, affect);
								}
							} else if (!spoken) {
								runtime.store
									.getState()
									.patch({ voiceNotice: "刚才没听清，可以再说一遍", bubbleActive: true });
							}
						})
						.catch((err: unknown) => {
							if (timedOut) {
								runtime.store
									.getState()
									.patch({ voiceNotice: "没听清刚才的话，请再试一次～", bubbleActive: true });
								return;
							}
							if (err instanceof DOMException && err.name === "AbortError") {
								return;
							}
							runtime.store
								.getState()
								.setField(
									"voiceNotice",
									err instanceof Error ? err.message : "语音识别失败，请重试",
								);
						})
						.finally(() => {
							if (runtime.chatTurn.transcribeTimeout === timeoutId) {
								globalThis.clearTimeout(timeoutId);
								runtime.chatTurn.transcribeTimeout = null;
							}
							if (runtime.chatTurn.transcribeAbort === ctrl) {
								runtime.chatTurn.transcribeAbort = null;
								if (runtime.engines.voiceCall?.isActive()) {
									runtime.store
										.getState()
										.setField(
											"voiceCallPhase",
											runtime.engines.voiceCall.isSpeaking() ? "speaking" : "listening",
										);
								}
							}
						});
				},
			});
			if (monitor.isActive()) {
				runtime.store.getState().setField("voiceCallPhase", "listening");
				return true;
			}
			runtime.store.getState().setField("voiceCallPhase", "off");
			return false;
		} catch (err) {
			runtime.store.getState().patch({
				voiceCallPhase: "off",
				micSilentAlert: false,
				voiceNotice: err instanceof Error ? err.message : "无法开启麦克风实时通话",
				bubbleActive: true,
			});
			return false;
		} finally {
			voiceCallBusyRef.current = false;
		}
	}, [cancelActiveTranscribe, interruptAll, runtime, sendChatText]);

	// Voice-call toggle handler: persists the desired toggle only; missing local env is surfaced by
	// capability hints and call-time checks instead of blocking the switch here.
	const handleSetVoiceCallEnabled = useCallback(
		async (enable: boolean) => {
			const locks = runtime.featureWriter.getFeatureLocks();
			if (locks.voiceCall.locked) {
				runtime.feedback.showPetToast(locks.voiceCall.reason || "语音功能正在准备中，请稍候");
				return;
			}
			if (!enable) {
				stopVoiceCallSession();
				await runtime.featureWriter.updateFeatures(
					{ voiceCallEnabled: false },
					{ fromVoiceCallCoordinator: true },
				);
				return;
			}
			const store = runtime.store.getState();
			store.patch({ userEcho: "", voiceNotice: null, chatError: null });
			await runtime.featureWriter.updateFeatures(
				{ voiceCallEnabled: true },
				{ fromVoiceCallCoordinator: true },
			);
		},
		[runtime, stopVoiceCallSession],
	);

	// Reset failed mic acquisition latch strictly when the user turns voiceCallEnabled OFF.
	useEffect(() => {
		if (!voiceCallEnabled) {
			micStartFailedRef.current = false;
		}
	}, [voiceCallEnabled]);

	// Single declarative microphone lifecycle coordinator. Opening the "模型与环境" panel pauses the
	// voice-input link (STT/TTS tests and recordings live inside it); closing the panel resumes the
	// session automatically because the persisted switch stays ON.
	const shouldMicRun =
		initialFeaturesLoaded && voiceCallEnabled && voiceCallCanUse && !railPanelOpen;
	const shouldMicRunRef = useRef(shouldMicRun);
	shouldMicRunRef.current = shouldMicRun;
	const coordinateMicRef = useRef<() => void>(() => {});
	const coordinateMic = useCallback(() => {
		if (
			runtime.engines.voiceCall?.isActive() ||
			voiceCallBusyRef.current ||
			micStartFailedRef.current
		) {
			return;
		}
		const attempt = ++micStartAttemptRef.current;
		runtime.store.getState().setField("voiceCallTransitioning", true);
		void startVoiceCallSession()
			.then((started) => {
				if (unmountedRef.current || started) {
					return;
				}
				// A start cancelled by pause/capability loss is not a mic failure: never latch or
				// persist voiceCallEnabled=false for it.
				if (attempt !== micStartAttemptRef.current || !shouldMicRunRef.current) {
					return;
				}
				micStartFailedRef.current = true;
				return runtime.featureWriter.updateFeatures(
					{ voiceCallEnabled: false },
					{ fromVoiceCallCoordinator: true },
				);
			})
			.finally(() => {
				if (unmountedRef.current) {
					return;
				}
				runtime.store.getState().setField("voiceCallTransitioning", false);
				// A cancelled start can settle after shouldMicRun turned true again (e.g. panel
				// closed while permission prompt was pending); resume immediately when still wanted.
				if (shouldMicRunRef.current) {
					coordinateMicRef.current();
				}
			});
	}, [runtime, startVoiceCallSession]);
	coordinateMicRef.current = coordinateMic;
	useEffect(() => {
		if (!shouldMicRun) {
			// Invalidate any in-flight start so a pause/capability loss never latches micStartFailedRef
			// or persists voiceCallEnabled=false; a later re-render resumes with a fresh attempt.
			micStartAttemptRef.current += 1;
			if (
				runtime.engines.voiceCall?.isActive() ||
				runtime.store.getState().voiceCallPhase !== "off"
			) {
				stopVoiceCallSession();
			}
			return;
		}
		coordinateMic();
	}, [runtime, shouldMicRun, coordinateMic, stopVoiceCallSession]);

	// Sync silence alert suppression to live monitor and force-clear stale alert when suppressed.
	useEffect(() => {
		runtime.engines.voiceCall?.setSilenceAlertSuppressed(suppressMicSilenceAlert);
		if (suppressMicSilenceAlert) {
			runtime.store.getState().setField("micSilentAlert", false);
		}
	}, [runtime, suppressMicSilenceAlert]);

	// Auto-clear transient voice notices after 5s.
	useEffect(() => {
		if (voiceNoticeTimerRef.current !== null) {
			globalThis.clearTimeout(voiceNoticeTimerRef.current);
			voiceNoticeTimerRef.current = null;
		}
		if (!voiceNotice) {
			return;
		}
		voiceNoticeTimerRef.current = globalThis.setTimeout(() => {
			voiceNoticeTimerRef.current = null;
			runtime.store.getState().setField("voiceNotice", null);
		}, 5000);
		return () => {
			if (voiceNoticeTimerRef.current !== null) {
				globalThis.clearTimeout(voiceNoticeTimerRef.current);
				voiceNoticeTimerRef.current = null;
			}
		};
	}, [runtime, voiceNotice]);

	useLayoutEffect(() => {
		runtime.bridge.stopVoiceCallSession = stopVoiceCallSession;
		runtime.bridge.handleSetVoiceCallEnabled = handleSetVoiceCallEnabled;
	}, [handleSetVoiceCallEnabled, runtime, stopVoiceCallSession]);

	return { handleSetVoiceCallEnabled, stopVoiceCallSession };
}
