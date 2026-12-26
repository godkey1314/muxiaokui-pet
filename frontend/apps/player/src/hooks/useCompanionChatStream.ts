import {
	CompanionChatClient,
	type DSHStatusResponse,
	StageMediaController,
	isPartialSilentMarkerPrefix,
	isSilentTurnText,
	stripDisplayControlMarkers,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useLayoutEffect, useRef } from "react";
import type { PlayerRuntime } from "../runtime/playerRuntime.ts";
import type { PlayerStateData } from "../store/usePlayerStore.ts";

export function useCompanionChatStream(
	runtime: PlayerRuntime,
	params: {
		anyChatWsEnabled: boolean;
		voiceSpeakCanUse: boolean;
		voiceSpeakEnabled: boolean;
		applyDshStatus: (st: DSHStatusResponse) => void;
	},
) {
	const { anyChatWsEnabled, voiceSpeakCanUse, voiceSpeakEnabled, applyDshStatus } = params;
	const historySeqRef = useRef(0);

	const loadChatHistory = useCallback(async () => {
		const seq = ++historySeqRef.current;
		try {
			const res = await runtime.api.getChatHistory(60);
			const st = runtime.store.getState();
			if (seq !== historySeqRef.current || !st.companionFeatures.aiChatEnabled) {
				return;
			}
			const list = res.messages ?? [];
			st.setField("hasConversation", list.length > 0);
			if (res.sessionId) {
				runtime.engines.chatClient?.setResumeCursor(res.sessionId, res.eventSeq);
				runtime.engines.chatClient?.bindSession(res.sessionId);
			}
			if (!runtime.chatTurn.generating && runtime.chatTurn.streamingText.length === 0) {
				const lastAssistant = [...list]
					.reverse()
					.find((m) => m.role === "assistant" && m.content && !isSilentTurnText(m.content));
				if (lastAssistant?.content) {
					const visible = stripDisplayControlMarkers(lastAssistant.content);
					if (visible) {
						st.patch({
							subtitle: visible,
							subtitleProactive: lastAssistant.source === "proactive",
						});
					}
				}
			}
		} catch {
			// Non-fatal while DSH is still starting up.
		}
	}, [runtime]);

	// Headless realtime streaming TTS controller driving both Live2D lip-sync and Barge-in echo guard.
	useEffect(() => {
		const controller = new StageMediaController({
			api: runtime.api,
			onStateChange: (next) => {
				runtime.store.getState().setField("stageMedia", next);
				if (next.phase !== "idle" || next.muted) {
					runtime.feedback.stopCueAudio();
				}
				// Only elevate anti-echo barge-in threshold when audio is actually playing (not during silent LLM thinking).
				runtime.engines.voiceCall?.setPlaybackActive(next.phase === "speaking");
			},
			onPlaybackRms: (rms) => {
				runtime.engines.voiceCall?.setPlaybackRms(rms);
				runtime.engines.live2dEngine?.setTargetRms(rms);
			},
			onInterruptRemote: () => {
				void runtime.api.interruptVoice().catch(() => {});
			},
			onDiagnostic: (ev) => runtime.feedback.queueDiagnosticEvent(ev),
		});
		controller.setMuted(runtime.store.getState().globalMuted);
		runtime.engines.stageMedia = controller;
		return () => {
			runtime.feedback.stopCueAudio();
			controller.dispose();
			if (runtime.engines.stageMedia === controller) {
				runtime.engines.stageMedia = null;
			}
		};
	}, [runtime]);

	// Keep StageMediaController synced with unified voiceSpeak readiness.
	useEffect(() => {
		runtime.engines.stageMedia?.configure({ ttsEnabled: voiceSpeakCanUse });
		if (!voiceSpeakCanUse && runtime.engines.stageMedia?.isSpeakingOrSynthesizing()) {
			runtime.engines.stageMedia.interrupt(!voiceSpeakEnabled);
		}
		if (!voiceSpeakEnabled) {
			runtime.engines.stageMedia?.clearError();
		}
	}, [runtime, voiceSpeakCanUse, voiceSpeakEnabled]);

	// Connect headless CompanionChatClient ONLY when AI chat or voice call is opted in.
	useEffect(() => {
		if (!anyChatWsEnabled) {
			runtime.engines.chatClient?.disconnect();
			runtime.engines.chatClient = null;
			runtime.chatTurn.generating = false;
			runtime.chatTurn.streamingText = "";
			runtime.chatTurn.turnStartedSpeech = false;
			runtime.chatTurn.turnFinishedSpeech = false;
			runtime.chatTurn.awaitingNewTurn = false;
			runtime.store.getState().patch({
				wsState: "disconnected",
				generating: false,
				chatError: null,
				needsBrainSetup: false,
			});
			return;
		}

		const client = new CompanionChatClient({
			callbacks: {
				onConnectionStateChange: (nextState) => {
					runtime.store.getState().setField("wsState", nextState);
				},
				onStatus: (st) => {
					applyDshStatus(st);
				},
				onDelta: (delta, accumulated) => {
					if (runtime.chatTurn.cancelling || runtime.chatTurn.suppressStaleTurn) {
						return;
					}
					runtime.chatTurn.awaitingNewTurn = false;
					const store = runtime.store.getState();
					const canSpeak =
						store.companionFeatures.voiceSpeakEnabled &&
						(runtime.chatTurn.turnStartedSpeech ||
							typeof document === "undefined" ||
							!document.hidden);
					if (canSpeak) {
						if (!runtime.chatTurn.turnStartedSpeech) {
							runtime.chatTurn.turnStartedSpeech = true;
							runtime.chatTurn.turnFinishedSpeech = false;
							runtime.engines.stageMedia?.beginTurn();
						}
						runtime.engines.stageMedia?.feedDelta(delta);
					}
					runtime.chatTurn.generating = true;
					runtime.chatTurn.streamingText = accumulated;
					const nextPatch: Partial<PlayerStateData> = {
						generating: true,
						subtitleProactive: false,
						chatError: null,
						needsBrainSetup: false,
					};
					if (!isPartialSilentMarkerPrefix(accumulated) && !isSilentTurnText(accumulated)) {
						const visible = stripDisplayControlMarkers(accumulated, { trimTrailingPartial: true });
						if (visible) {
							nextPatch.subtitle = visible;
							nextPatch.bubbleActive = true;
						}
					}
					runtime.store.setState(nextPatch);
				},
				onMessage: (msg) => {
					const store = runtime.store.getState();
					if (msg.interrupted) {
						if (runtime.chatTurn.awaitingNewTurn) {
							return;
						}
						runtime.chatTurn.generating = false;
						runtime.chatTurn.streamingText = "";
						runtime.chatTurn.turnStartedSpeech = false;
						runtime.chatTurn.turnFinishedSpeech = true;
						const nextPatch: Partial<PlayerStateData> = { generating: false };
						if (msg.content) {
							const visible = stripDisplayControlMarkers(msg.content);
							if (visible) {
								nextPatch.subtitle = visible;
								nextPatch.subtitleProactive = false;
							}
						}
						store.patch(nextPatch);
						runtime.engines.stageMedia?.interrupt(false);
						runtime.engines.voiceCall?.setPlaybackActive(false);
						return;
					}
					if (runtime.chatTurn.suppressStaleTurn) {
						return;
					}
					runtime.chatTurn.awaitingNewTurn = false;
					runtime.chatTurn.generating = false;
					runtime.chatTurn.streamingText = "";
					if (msg.content && isSilentTurnText(msg.content)) {
						runtime.chatTurn.turnStartedSpeech = false;
						runtime.chatTurn.turnFinishedSpeech = true;
						runtime.engines.stageMedia?.interrupt(false);
						runtime.engines.voiceCall?.setPlaybackActive(false);
						store.patch({
							generating: false,
							hasConversation: true,
							subtitle: "",
							subtitleProactive: false,
							chatError: null,
							needsBrainSetup: false,
						});
						return;
					}
					const nextPatch: Partial<PlayerStateData> = {
						generating: false,
						hasConversation: true,
						chatError: null,
						needsBrainSetup: false,
					};
					if (msg.content) {
						if (msg.source === "proactive") {
							nextPatch.userEcho = "";
						}
						const visible = stripDisplayControlMarkers(msg.content);
						nextPatch.subtitle = visible;
						nextPatch.subtitleProactive = msg.source === "proactive";
						if (visible) {
							nextPatch.bubbleActive = true;
						}
						const canSpeak =
							store.companionFeatures.voiceSpeakEnabled &&
							(runtime.chatTurn.turnStartedSpeech ||
								typeof document === "undefined" ||
								!document.hidden);
						if (canSpeak) {
							if (!runtime.chatTurn.turnStartedSpeech) {
								runtime.chatTurn.turnStartedSpeech = true;
								runtime.chatTurn.turnFinishedSpeech = false;
								runtime.engines.stageMedia?.beginTurn();
							}
							if (!runtime.chatTurn.turnFinishedSpeech) {
								runtime.chatTurn.turnFinishedSpeech = true;
								runtime.engines.stageMedia?.finishTurn(msg.content);
							}
						}
						if (msg.source === "proactive") {
							runtime.chatTurn.turnStartedSpeech = false;
							runtime.chatTurn.turnFinishedSpeech = false;
						}
					}
					runtime.store.setState(nextPatch);
					runtime.engines.voiceCall?.setPlaybackActive(
						runtime.engines.stageMedia?.getState().phase === "speaking",
					);
				},
				onDone: (msg) => {
					if (msg?.interrupted && runtime.chatTurn.awaitingNewTurn) {
						return;
					}
					if (runtime.chatTurn.suppressStaleTurn) {
						return;
					}
					const store = runtime.store.getState();
					runtime.chatTurn.awaitingNewTurn = false;
					const finalAccumulated = runtime.chatTurn.streamingText;
					runtime.chatTurn.generating = false;
					runtime.chatTurn.streamingText = "";
					if (msg?.interrupted) {
						runtime.chatTurn.turnStartedSpeech = false;
						runtime.chatTurn.turnFinishedSpeech = false;
						const nextPatch: Partial<PlayerStateData> = { generating: false };
						if (msg.content) {
							const visible = stripDisplayControlMarkers(msg.content);
							if (visible) {
								nextPatch.subtitle = visible;
								nextPatch.subtitleProactive = false;
							}
						}
						store.patch(nextPatch);
						runtime.engines.stageMedia?.interrupt(false);
						runtime.engines.voiceCall?.setPlaybackActive(false);
						return;
					}
					const effectiveContent = msg?.content || finalAccumulated;
					if (effectiveContent && isSilentTurnText(effectiveContent)) {
						runtime.chatTurn.turnStartedSpeech = false;
						runtime.chatTurn.turnFinishedSpeech = false;
						runtime.engines.stageMedia?.interrupt(false);
						runtime.engines.voiceCall?.setPlaybackActive(false);
						store.patch({
							generating: false,
							hasConversation: true,
							subtitle: "",
							subtitleProactive: false,
							chatError: null,
							needsBrainSetup: false,
						});
						return;
					}
					const nextPatch: Partial<PlayerStateData> = { generating: false };
					if (msg?.content) {
						if (msg.source === "proactive") {
							nextPatch.userEcho = "";
						}
						const visible = stripDisplayControlMarkers(msg.content);
						nextPatch.subtitle = visible;
						nextPatch.subtitleProactive = msg.source === "proactive";
						if (visible) {
							nextPatch.bubbleActive = true;
						}
					}
					runtime.store.setState(nextPatch);
					if (!runtime.chatTurn.turnFinishedSpeech) {
						runtime.chatTurn.turnFinishedSpeech = true;
						const canSpeak =
							store.companionFeatures.voiceSpeakEnabled &&
							(runtime.chatTurn.turnStartedSpeech ||
								typeof document === "undefined" ||
								!document.hidden);
						if (canSpeak && (runtime.chatTurn.turnStartedSpeech || msg?.content)) {
							if (!runtime.chatTurn.turnStartedSpeech) {
								runtime.engines.stageMedia?.beginTurn();
							}
							runtime.engines.stageMedia?.finishTurn(msg?.content);
						}
					}
					runtime.chatTurn.turnStartedSpeech = false;
					runtime.chatTurn.turnFinishedSpeech = false;
					runtime.engines.voiceCall?.setPlaybackActive(
						runtime.engines.stageMedia?.getState().phase === "speaking",
					);
				},
				onCancelled: () => {
					if (runtime.chatTurn.awaitingNewTurn) {
						return;
					}
					runtime.feedback.queueDiagnosticEvent({
						timestampMs: Date.now(),
						level: "info",
						category: "chat",
						event: "turn_cancelled",
					});
					runtime.chatTurn.generating = false;
					runtime.chatTurn.streamingText = "";
					runtime.chatTurn.turnStartedSpeech = false;
					runtime.chatTurn.turnFinishedSpeech = false;
					runtime.store.getState().setField("generating", false);
					runtime.engines.stageMedia?.interrupt(false);
					runtime.engines.voiceCall?.setPlaybackActive(false);
				},
				onError: (errText) => {
					runtime.feedback.queueDiagnosticEvent({
						timestampMs: Date.now(),
						level: "error",
						category: "chat",
						event: "chat_error",
						detail: errText,
					});
					runtime.chatTurn.generating = false;
					runtime.chatTurn.streamingText = "";
					runtime.chatTurn.turnStartedSpeech = false;
					runtime.chatTurn.turnFinishedSpeech = false;
					runtime.engines.stageMedia?.interrupt(false);
					runtime.engines.voiceCall?.setPlaybackActive(false);
					const store = runtime.store.getState();
					if (
						/api\s*key|missing_credential|invalid_credential|credential|unauthorized|\b401\b|密钥|未配置|尚未配置|model-unavailable/i.test(
							errText,
						)
					) {
						store.patch({
							generating: false,
							needsBrainSetup: true,
							subtitleProactive: false,
							chatError: null,
							bubbleActive: true,
						});
					} else {
						store.patch({ generating: false, chatError: errText, bubbleActive: true });
					}
				},
			},
		});
		runtime.engines.chatClient = client;
		client.connect();

		return () => {
			client.disconnect();
			if (runtime.engines.chatClient === client) {
				runtime.engines.chatClient = null;
			}
		};
	}, [anyChatWsEnabled, applyDshStatus, runtime]);

	const handleNewSession = useCallback(async () => {
		const store = runtime.store.getState();
		if (store.switchingSession) {
			return;
		}
		store.patch({ switchingSession: true, chatError: null });
		runtime.engines.stageMedia?.interrupt(true);
		runtime.chatTurn.turnStartedSpeech = false;
		runtime.chatTurn.turnFinishedSpeech = false;
		try {
			const res = await runtime.api.newChatSession();
			runtime.engines.chatClient?.setResumeCursor(res.sessionId, res.eventSeq, { allowZero: true });
			runtime.engines.chatClient?.bindSession(res.sessionId);
			runtime.chatTurn.generating = false;
			runtime.chatTurn.streamingText = "";
			runtime.engines.voiceCall?.setPlaybackActive(false);
			runtime.store.getState().patch({
				generating: false,
				userEcho: "",
				hasConversation: false,
				subtitle: "新的一天开始了，之前的记忆我都还记着呢。",
				subtitleProactive: false,
			});
		} catch (err) {
			runtime.store
				.getState()
				.setField("chatError", err instanceof Error ? err.message : "开启新对话失败");
		} finally {
			runtime.store.getState().setField("switchingSession", false);
		}
	}, [runtime]);

	useLayoutEffect(() => {
		runtime.bridge.loadChatHistory = loadChatHistory;
	}, [loadChatHistory, runtime]);

	return { loadChatHistory, handleNewSession };
}
