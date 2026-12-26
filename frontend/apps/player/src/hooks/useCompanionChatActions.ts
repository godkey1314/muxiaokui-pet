import { ApiClientError } from "@muxiaokui/shared";
import { type FormEvent, useCallback, useEffect, useLayoutEffect, useRef } from "react";
import {
	PET_GLOBAL_MUTED_STORAGE_KEY,
	PET_VOICE_CUES_STORAGE_KEY,
	writeStoredBoolean,
} from "../bridge/desktopBridge.ts";
import { PET_MENU_WIDTH } from "../constants/petLayout.ts";
import type { PlayerRuntime } from "../runtime/playerRuntime.ts";
import { type PlayerStateData, usePlayerStore } from "../store/usePlayerStore.ts";

export function useCompanionChatActions(
	runtime: PlayerRuntime,
	params: {
		canShowChatBar: boolean;
		activeOnboardingHint: string | null;
		ensureAdvancedEnvChecked: (opts?: { showOnboardingIfMissing?: boolean }) => Promise<void>;
	},
) {
	const { canShowChatBar, activeOnboardingHint, ensureAdvancedEnvChecked } = params;
	const chatOpen = usePlayerStore((s) => s.chatOpen);
	const pendingCancelRef = useRef<Promise<void> | null>(null);

	const cancelActiveTranscribe = useCallback(() => {
		if (runtime.chatTurn.transcribeTimeout !== null) {
			globalThis.clearTimeout(runtime.chatTurn.transcribeTimeout);
			runtime.chatTurn.transcribeTimeout = null;
		}
		if (runtime.chatTurn.transcribeAbort) {
			runtime.chatTurn.transcribeAbort.abort();
			runtime.chatTurn.transcribeAbort = null;
		}
	}, [runtime]);

	const sendChatText = useCallback(
		async (
			rawText: string,
			restoreDraftOnError = false,
			affect?: { emotion?: string; events?: string[] },
		) => {
			const text = rawText.trim();
			if (!text || runtime.chatTurn.sending) {
				return;
			}
			const store = runtime.store.getState();
			if (store.brainHasKey === false) {
				store.patch({
					needsBrainSetup: true,
					subtitleProactive: false,
					chatError: null,
					bubbleActive: true,
				});
				return;
			}

			runtime.interaction.lastInteractionAt = Date.now();
			runtime.feedback.stopCueAudio();
			runtime.chatTurn.sending = true;
			store.patch({ sending: true, userEcho: text });
			if (pendingCancelRef.current) {
				await pendingCancelRef.current.catch(() => {});
			}

			const wasSpeaking = Boolean(runtime.engines.stageMedia?.isSpeakingOrSynthesizing());
			const wasGenerating = runtime.chatTurn.generating;
			runtime.engines.chatClient?.resetStreamingBuffer();
			const prevReport = runtime.engines.stageMedia?.interrupt(false);
			runtime.chatTurn.turnStartedSpeech = false;
			runtime.chatTurn.turnFinishedSpeech = false;
			const willCancelChat = wasGenerating || (wasSpeaking && Boolean(prevReport?.truncated));
			if (willCancelChat) {
				runtime.chatTurn.suppressStaleTurn = true;
				try {
					await runtime.api.cancelChat(
						prevReport && (prevReport.truncated || prevReport.fullText)
							? {
									fullText: prevReport.fullText,
									spokenText: prevReport.spokenText,
									spokenChars: prevReport.spokenChars,
									totalChars: prevReport.totalChars,
									playedMs: prevReport.playedMs,
								}
							: undefined,
					);
					runtime.engines.chatClient?.resetStreamingBuffer();
				} catch {
					// Non-fatal: continue sending the user's new utterance cleanly.
				}
			} else if (wasSpeaking) {
				await runtime.api.interruptVoice().catch(() => {});
			}

			const patchReset: Partial<PlayerStateData> = {
				chatError: null,
				voiceNotice: null,
				needsBrainSetup: false,
				subtitle: "",
				subtitleProactive: false,
				bubbleActive: true,
				generating: true,
			};
			if (restoreDraftOnError) {
				patchReset.draftText = "";
			}
			runtime.engines.stageMedia?.clearError();
			runtime.store.setState(patchReset);

			runtime.chatTurn.suppressStaleTurn = false;
			runtime.chatTurn.awaitingNewTurn = true;
			runtime.chatTurn.generating = true;
			runtime.chatTurn.streamingText = "";

			try {
				const res = await runtime.api.sendChatMessage(text, {
					emotion: affect?.emotion,
					events: affect?.events,
				});
				runtime.store.getState().setField("hasConversation", true);
				runtime.engines.chatClient?.setResumeCursor(res.sessionId, res.eventSeq, {
					allowZero: res.eventSeq === 0,
				});
				runtime.engines.chatClient?.bindSession(res.sessionId);
			} catch (err) {
				runtime.chatTurn.awaitingNewTurn = false;
				runtime.chatTurn.generating = false;
				runtime.engines.voiceCall?.setPlaybackActive(false);
				const stErr = runtime.store.getState();
				const patchErr: Partial<PlayerStateData> = { generating: false };
				if (restoreDraftOnError) {
					patchErr.draftText = text;
				}
				const errCode = err instanceof ApiClientError ? err.code : "";
				const msg = err instanceof Error ? err.message : "发送消息失败，请检查模型配置";
				if (errCode === "DSH_STARTING") {
					patchErr.chatError = "对话大脑正在启动中，请稍候几秒再发";
				} else if (errCode === "DSH_NOT_INSTALLED") {
					void ensureAdvancedEnvChecked({ showOnboardingIfMissing: true });
					patchErr.chatError = null;
				} else if (
					/api\s*key|missing_credential|invalid_credential|credential|unauthorized|\b401\b|密钥|未配置|尚未配置|model-unavailable/i.test(
						msg,
					)
				) {
					patchErr.needsBrainSetup = true;
					patchErr.subtitleProactive = false;
					patchErr.chatError = null;
					patchErr.bubbleActive = true;
				} else {
					patchErr.chatError = msg;
				}
				stErr.patch(patchErr);
			} finally {
				runtime.chatTurn.sending = false;
				runtime.store.getState().setField("sending", false);
				const queuedVoice = runtime.chatTurn.pendingVoicePayload;
				if (queuedVoice) {
					runtime.chatTurn.pendingVoicePayload = null;
					void sendChatText(queuedVoice.text, false, {
						emotion: queuedVoice.emotion,
						events: queuedVoice.events,
					});
				}
			}
		},
		[ensureAdvancedEnvChecked, runtime],
	);

	const handleSendChat = useCallback(
		async (e: FormEvent<HTMLFormElement>) => {
			e.preventDefault();
			await sendChatText(runtime.store.getState().draftText, true);
		},
		[runtime, sendChatText],
	);

	const handleInterruptChat = useCallback(
		async (opts?: { stopCall?: boolean; quietHint?: boolean }) => {
			runtime.feedback.stopCueAudio();
			const shouldStopCall = opts?.stopCall ?? false;
			const quietHint = opts?.quietHint ?? true;
			if (shouldStopCall) {
				runtime.bridge.stopVoiceCallSession();
			}

			const wasSpeaking = Boolean(runtime.engines.stageMedia?.isSpeakingOrSynthesizing());
			runtime.engines.chatClient?.resetStreamingBuffer();
			const report = runtime.engines.stageMedia?.interrupt(false);
			runtime.chatTurn.turnStartedSpeech = false;
			runtime.chatTurn.turnFinishedSpeech = false;
			runtime.chatTurn.awaitingNewTurn = false;
			runtime.engines.voiceCall?.setPlaybackActive(false);

			const wasGenerating = runtime.chatTurn.generating;
			const hasTruncation = Boolean(report?.truncated);
			if (hasTruncation && report) {
				runtime.store.getState().patch({
					subtitle: report.spokenText ? `${report.spokenText} [被打断]` : "[尚未开口即被打断]",
					subtitleProactive: false,
				});
			}

			if (!wasGenerating && !wasSpeaking && !hasTruncation) {
				if (quietHint) {
					runtime.store.getState().patch({
						subtitle: "已安静下来，想继续聊随时开口。",
						subtitleProactive: false,
					});
				}
				return;
			}
			if (runtime.chatTurn.cancelling) {
				if (pendingCancelRef.current) {
					await pendingCancelRef.current.catch(() => {});
				}
				return;
			}
			runtime.chatTurn.cancelling = true;
			runtime.chatTurn.suppressStaleTurn = true;
			runtime.chatTurn.generating = false;
			runtime.chatTurn.streamingText = "";
			runtime.store.getState().setField("generating", false);

			const cancelTask = (async () => {
				try {
					const cancelRes = await runtime.api.cancelChat(
						report && (report.truncated || report.fullText)
							? {
									fullText: report.fullText,
									spokenText: report.spokenText,
									spokenChars: report.spokenChars,
									totalChars: report.totalChars,
									playedMs: report.playedMs,
								}
							: undefined,
					);
					if (cancelRes.truncated && cancelRes.spokenText && !runtime.chatTurn.awaitingNewTurn) {
						runtime.store.getState().patch({
							subtitle: cancelRes.spokenText,
							subtitleProactive: false,
						});
					}
					runtime.engines.chatClient?.resetStreamingBuffer();
				} catch (err) {
					runtime.store
						.getState()
						.setField("chatError", err instanceof Error ? err.message : "打断回复失败");
				} finally {
					runtime.chatTurn.cancelling = false;
					runtime.chatTurn.suppressStaleTurn = false;
				}
			})();
			pendingCancelRef.current = cancelTask;
			try {
				await cancelTask;
			} finally {
				if (pendingCancelRef.current === cancelTask) {
					pendingCancelRef.current = null;
				}
			}
		},
		[runtime],
	);

	// Pure global audio mute toggle: silences all pet audio without touching AI TTS engine / VRAM.
	const handleToggleGlobalMute = useCallback(() => {
		const store = runtime.store.getState();
		const nextMuted = !store.globalMuted;
		store.setField("globalMuted", nextMuted);
		writeStoredBoolean(PET_GLOBAL_MUTED_STORAGE_KEY, nextMuted);
		runtime.feedback.setMuted(nextMuted);
		if (nextMuted) {
			runtime.feedback.showPetToast("已静音，会安静陪着你～", 2400);
		} else {
			runtime.feedback.showPetToast("已恢复声音啦～", 2200);
		}
	}, [runtime]);

	const handleToggleVoiceCues = useCallback(
		(next: boolean) => {
			runtime.store.getState().setField("petVoiceCuesEnabled", next);
			writeStoredBoolean(PET_VOICE_CUES_STORAGE_KEY, next);
		},
		[runtime],
	);

	const handleUnlockAudio = useCallback(() => {
		runtime.feedback.unlockAudio();
	}, [runtime]);

	useEffect(() => {
		if (!canShowChatBar && chatOpen) {
			runtime.store.getState().setField("chatOpen", false);
		}
	}, [canShowChatBar, chatOpen, runtime]);

	const handleOpenOrToggleChat = useCallback(
		(anchorRect?: DOMRect) => {
			const store = runtime.store.getState();
			if (!store.companionFeatures.aiChatEnabled) {
				// Never pop out the chat composer or silently force-enable AI when the AI module is OFF;
				// open the quick feature switch menu right next to the chat orb so the user flips the slider explicitly.
				if (anchorRect) {
					const preferRight = anchorRect.left < PET_MENU_WIDTH + 20;
					runtime.bridge.openContextMenuAt(
						preferRight ? anchorRect.right + 8 : anchorRect.left - PET_MENU_WIDTH - 8,
						anchorRect.top,
					);
				} else {
					runtime.bridge.openContextMenuAt(window.innerWidth - PET_MENU_WIDTH - 56, 112);
				}
				return;
			}
			if (!canShowChatBar) {
				const locks = runtime.featureWriter.getFeatureLocks();
				if (activeOnboardingHint) {
					store.setField("bubbleActive", true);
				} else if (locks.aiChat.locked) {
					runtime.feedback.showPetToast(locks.aiChat.reason || "对话大脑正在准备中，请稍候～");
				} else if (store.dshStatus?.state === "error") {
					store.setField("requestedRailPanel", "brain");
				} else {
					runtime.feedback.showPetToast("对话大脑正在唤醒中，就绪后就能打字聊啦～");
				}
				return;
			}
			const next = !store.chatOpen;
			if (next) {
				store.patch({ chatOpen: true, contextMenu: null, interactionPanel: null });
			} else {
				store.setField("chatOpen", false);
			}
		},
		[activeOnboardingHint, canShowChatBar, runtime],
	);

	useLayoutEffect(() => {
		runtime.bridge.cancelActiveTranscribe = cancelActiveTranscribe;
	}, [cancelActiveTranscribe, runtime]);

	return {
		cancelActiveTranscribe,
		sendChatText,
		handleSendChat,
		handleInterruptChat,
		handleToggleGlobalMute,
		handleToggleVoiceCues,
		handleUnlockAudio,
		handleOpenOrToggleChat,
	};
}
