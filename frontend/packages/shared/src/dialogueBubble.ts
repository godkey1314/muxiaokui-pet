import type { ChatWSConnectionState, DSHSupervisorState, LocalLLMPhase } from "./dshProtocol.ts";
import type { StagePlaybackPhase, VoiceCallPhase, VoiceRuntimeState } from "./voicePackProtocol.ts";

export type DialogueBubbleTone = "neutral" | "gold" | "emerald" | "sky" | "amber" | "rose";
export type DialogueBubbleIndicator =
	| "none"
	| "dot"
	| "spinner"
	| "wave"
	| "thinking"
	| "mic"
	| "speaking"
	| "warming"
	| "alert";

export interface DialogueBubbleFooterHint {
	text: string;
	tone: DialogueBubbleTone;
	indicator: DialogueBubbleIndicator;
}

export interface DialogueBubbleInput {
	anyAdvancedEnabled: boolean;
	aiChatEnabled: boolean;
	anyVoiceFeatureEnabled: boolean;
	chatOpen: boolean;
	micActive: boolean;
	voiceCallPhase: VoiceCallPhase;
	micSilentAlert: boolean;
	suppressMicSilenceAlert: boolean;
	generating: boolean;
	stageMediaPhase: StagePlaybackPhase;
	autoplayBlocked: boolean;
	bootstrapActive: boolean;
	/** Optional finer-grained chat-only bootstrap gate; when false, background voice installs never overwrite active dialogue. */
	chatBootstrapBlocking?: boolean;
	dshState: DSHSupervisorState | null;
	localLlmState: DSHSupervisorState | null;
	localLlmPhase: LocalLLMPhase | null;
	wsState: ChatWSConnectionState;
	voiceRuntimeState: VoiceRuntimeState | null;
	voiceRuntimeError: string | null;
	petToast: string | null;
	onboardingHint: string | null;
	needsBrainSetup: boolean;
	bubbleError: string | null;
	userEcho: string;
	subtitle: string;
	subtitleProactive: boolean;
}

export interface DialogueBubblePresentation {
	mode: "hidden" | "compact" | "card";
	pinned: boolean;
	statusLabel: string | null;
	statusTone: DialogueBubbleTone;
	statusIndicator: DialogueBubbleIndicator;
	userQuote: string | null;
	replyText: string | null;
	showThinkingPulse: boolean;
	showProactiveBadge: boolean;
	footerHint: DialogueBubbleFooterHint | null;
}

/** Derives a clean, non-overlapping visual model for the desktop pet speech bubble (pills vs cards). */
export function resolveDialogueBubblePresentation(
	input: DialogueBubbleInput,
): DialogueBubblePresentation {
	const trimmedToast = input.petToast?.trim() || null;
	const trimmedOnboarding = input.anyAdvancedEnabled ? input.onboardingHint?.trim() || null : null;
	const trimmedError =
		input.anyAdvancedEnabled && !trimmedOnboarding ? input.bubbleError?.trim() || null : null;
	const activeNeedsSetup = input.aiChatEnabled && input.needsBrainSetup && !trimmedOnboarding;

	if (trimmedOnboarding || activeNeedsSetup) {
		return {
			mode: "card",
			pinned: false,
			statusLabel: trimmedOnboarding ? "首次运行准备" : "对话大脑待配置",
			statusTone: trimmedOnboarding ? "sky" : "amber",
			statusIndicator: trimmedOnboarding ? "warming" : "alert",
			userQuote: null,
			replyText: null,
			showThinkingPulse: false,
			showProactiveBadge: false,
			footerHint: null,
		};
	}

	const isVoiceStarting = input.voiceCallPhase === "starting";
	const isVoiceHearing = input.voiceCallPhase === "speaking";
	const isVoiceTranscribing = input.voiceCallPhase === "transcribing";
	const isVoiceCapturing = isVoiceStarting || isVoiceHearing || isVoiceTranscribing;
	const isVoiceWarming =
		input.anyVoiceFeatureEnabled &&
		(input.voiceRuntimeState === "starting" || input.voiceRuntimeState === "warming");
	const isVoiceStopping = input.voiceRuntimeState === "stopping";
	const isLocalStarting = input.aiChatEnabled && input.localLlmState === "starting";
	const isLocalStopping = input.localLlmState === "stopping";
	const isDshStarting =
		input.aiChatEnabled &&
		(input.dshState === "starting" ||
			input.wsState === "connecting" ||
			input.wsState === "reconnecting");
	const isReleasing = isVoiceStopping || isLocalStopping;
	const isSpeakingAudio = input.stageMediaPhase === "speaking";
	const isSynthesizingAudio = input.stageMediaPhase === "synthesizing";

	if (trimmedToast && !input.generating && !isSpeakingAudio && !isVoiceCapturing && !isReleasing) {
		return {
			mode: "compact",
			pinned: true,
			statusLabel: trimmedToast,
			statusTone: "gold",
			statusIndicator: "dot",
			userQuote: null,
			replyText: null,
			showThinkingPulse: false,
			showProactiveBadge: false,
			footerHint: null,
		};
	}

	// During active new voice capture / transcription or when AI chat is disabled, do not leak prior turn text.
	const trimmedReply = input.aiChatEnabled && !isVoiceCapturing ? input.subtitle.trim() : "";
	const trimmedUser = input.aiChatEnabled && !isVoiceCapturing ? input.userEcho.trim() : "";
	const hasActiveTurnContent = input.generating || trimmedReply.length > 0;

	let statusLabel: string | null = null;
	let statusTone: DialogueBubbleTone = "neutral";
	let statusIndicator: DialogueBubbleIndicator = "none";

	if (isVoiceStarting) {
		statusLabel = "正在开启麦克风…";
		statusTone = "sky";
		statusIndicator = "mic";
	} else if (isVoiceHearing) {
		statusLabel = "正在听你说…";
		statusTone = "emerald";
		statusIndicator = "mic";
	} else if (isVoiceTranscribing) {
		statusLabel = "正在整理你的话…";
		statusTone = "sky";
		statusIndicator = "thinking";
	} else if (input.generating) {
		statusLabel = trimmedReply ? "回复中" : "正在思考…";
		statusTone = trimmedReply ? "gold" : "sky";
		statusIndicator = trimmedReply ? "speaking" : "thinking";
	} else if (isSpeakingAudio) {
		statusLabel = "说话中";
		statusTone = "gold";
		statusIndicator = "speaking";
	} else if (isSynthesizingAudio) {
		statusLabel = "正在组织声音…";
		statusTone = "sky";
		statusIndicator = "warming";
	} else if (input.anyAdvancedEnabled && (input.chatBootstrapBlocking ?? input.bootstrapActive)) {
		statusLabel = "正在准备对话运行环境…";
		statusTone = "sky";
		statusIndicator = "warming";
	} else if (isLocalStopping) {
		statusLabel = "正在释放本地模型显存…";
		statusTone = "amber";
		statusIndicator = "warming";
	} else if (isVoiceStopping && !hasActiveTurnContent) {
		statusLabel = "正在释放语音资源…";
		statusTone = "amber";
		statusIndicator = "warming";
	} else if (isDshStarting) {
		statusLabel = "正在唤醒对话大脑…";
		statusTone = "sky";
		statusIndicator = "warming";
	} else if (isLocalStarting) {
		statusLabel = input.localLlmPhase === "warming" ? "正在预热本地大脑…" : "正在加载本地大脑模型…";
		statusTone = "sky";
		statusIndicator = "warming";
	} else if (input.micActive && input.micSilentAlert && !input.suppressMicSilenceAlert) {
		if (trimmedReply.length > 0) {
			statusLabel = "语音通话中";
			statusTone = "emerald";
			statusIndicator = "mic";
		} else {
			statusLabel = "未检测到人声，检查一下麦克风";
			statusTone = "amber";
			statusIndicator = "alert";
		}
	} else if (input.micActive && input.voiceCallPhase === "listening") {
		statusLabel = "正在聆听，随时开口";
		statusTone = "emerald";
		statusIndicator = "mic";
	} else if (isVoiceWarming && !hasActiveTurnContent) {
		statusLabel = "正在预热语音引擎…";
		statusTone = "sky";
		statusIndicator = "warming";
	} else if (
		input.anyVoiceFeatureEnabled &&
		input.voiceRuntimeState === "error" &&
		!hasActiveTurnContent
	) {
		statusLabel = input.voiceRuntimeError?.trim() || "语音引擎未就绪，可先文字聊";
		statusTone = "amber";
		statusIndicator = "alert";
	}

	const isDialogueEngineBusy = isLocalStopping || isDshStarting || isLocalStarting;
	const showUserQuote =
		trimmedUser.length > 0 &&
		hasActiveTurnContent &&
		!input.subtitleProactive &&
		!isDialogueEngineBusy;

	const replyText = trimmedReply.length > 0 && !isDialogueEngineBusy ? trimmedReply : null;
	const showThinkingPulse = input.generating && !replyText && !isDialogueEngineBusy;

	let footerHint: DialogueBubbleFooterHint | null = null;
	if (replyText || showThinkingPulse) {
		if (isVoiceStopping) {
			footerHint = { text: "正在释放语音资源…", tone: "amber", indicator: "warming" };
		} else if (isVoiceWarming) {
			footerHint = { text: "语音引擎预热中，可先文字聊", tone: "sky", indicator: "warming" };
		} else if (input.micActive && input.micSilentAlert && !input.suppressMicSilenceAlert) {
			footerHint = { text: "未检测到人声，检查一下麦克风", tone: "amber", indicator: "alert" };
		} else if (input.anyVoiceFeatureEnabled && input.voiceRuntimeState === "error") {
			footerHint = {
				text: input.voiceRuntimeError?.trim() || "语音引擎未就绪，可先文字聊",
				tone: "amber",
				indicator: "alert",
			};
		}
	}

	const hasAnyContent = Boolean(
		statusLabel ||
			showUserQuote ||
			replyText ||
			showThinkingPulse ||
			trimmedError ||
			input.autoplayBlocked,
	);
	if (!hasAnyContent) {
		return {
			mode: "hidden",
			pinned: false,
			statusLabel: null,
			statusTone: "neutral",
			statusIndicator: "none",
			userQuote: null,
			replyText: null,
			showThinkingPulse: false,
			showProactiveBadge: false,
			footerHint: null,
		};
	}

	const isCardMode = Boolean(
		showUserQuote ||
			replyText ||
			showThinkingPulse ||
			trimmedError ||
			input.autoplayBlocked ||
			footerHint ||
			(statusLabel != null && statusLabel.length > 22),
	);

	const pinned = Boolean(
		input.autoplayBlocked ||
			trimmedError ||
			input.micActive ||
			input.generating ||
			input.stageMediaPhase !== "idle" ||
			isVoiceWarming ||
			isVoiceStopping ||
			isDshStarting ||
			isLocalStarting ||
			isLocalStopping ||
			(input.anyAdvancedEnabled && (input.chatBootstrapBlocking ?? input.bootstrapActive)) ||
			(input.chatOpen && Boolean(replyText || showUserQuote)),
	);

	return {
		mode: isCardMode ? "card" : "compact",
		pinned,
		statusLabel,
		statusTone,
		statusIndicator,
		userQuote: showUserQuote ? trimmedUser : null,
		replyText,
		showThinkingPulse,
		showProactiveBadge: Boolean(
			input.aiChatEnabled &&
				input.subtitleProactive &&
				replyText &&
				!input.generating &&
				!input.micSilentAlert,
		),
		footerHint,
	};
}
