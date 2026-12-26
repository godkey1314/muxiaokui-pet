import {
	type GracefulPetStepResolution,
	type InteractiveStepSnapshot,
	type PetRuleExecutionState,
	type PetStageEffect,
	type VoiceRuntimeState,
	computePetChromeLayout,
	resolveDialogueBubblePresentation,
} from "@muxiaokui/shared";
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { useShallow } from "zustand/react/shallow";
import { BUBBLE_IDLE_HIDE_MS, resolveEffectiveStagePose } from "../constants/petLayout.ts";
import type { PlayerRuntime } from "../runtime/playerRuntime.ts";
import { usePlayerStore } from "../store/usePlayerStore.ts";
import { resolveSustainedRuleBubbleTimer } from "./sustainedRuleBubble.ts";

export interface PetChromeLayoutParams {
	anyAdvancedEnabled: boolean;
	anyChatWsEnabled: boolean;
	anyVoiceFeatureEnabled: boolean;
	canShowChatBar: boolean;
	chatBootstrapBlocking: boolean;
	showBootstrapBanner: boolean;
	topBannerVisible: boolean;
	activeOnboardingHint: string | null;
	activeNeedsBrainSetup: boolean;
	effectiveVoiceState: VoiceRuntimeState | null;
	effectiveVoiceError: string | null;
	aiChatLocked: boolean;
	voiceSpeakLocked: boolean;
	voiceCallLocked: boolean;
	micActive: boolean;
	suppressMicSilenceAlert: boolean;
	minigameDrawerActive: boolean;
	activeRuleExec: PetRuleExecutionState | null;
	activeStepResolution: GracefulPetStepResolution | null;
	activeInteractive: InteractiveStepSnapshot | null;
	hasActiveInteractive: boolean;
	activeStageEffect: PetStageEffect;
	equippedItemsCount: number;
}

export function usePetChromeLayout(runtime: PlayerRuntime, p: PetChromeLayoutParams) {
	const bubbleHideTimerRef = useRef<ReturnType<typeof globalThis.setTimeout> | null>(null);
	const s = usePlayerStore(
		useShallow((st) => ({
			chatOpen: st.chatOpen,
			chatError: st.chatError,
			voiceNotice: st.voiceNotice,
			stageMedia: st.stageMedia,
			aiChatEnabled: st.companionFeatures.aiChatEnabled,
			voiceCallEnabled: st.companionFeatures.voiceCallEnabled,
			voiceCallPhase: st.voiceCallPhase,
			micSilentAlert: st.micSilentAlert,
			generating: st.generating,
			sending: st.sending,
			bootstrapActive: st.bootstrap.active,
			dshState: st.dshStatus?.state ?? null,
			localLlmState: st.dshStatus?.localLlm?.state ?? null,
			localLlmPhase: st.dshStatus?.localLlm?.phase ?? null,
			wsState: st.wsState,
			petToast: st.petToast,
			subtitle: st.subtitle,
			subtitleProactive: st.subtitleProactive,
			userEcho: st.userEcho,
			bubbleActive: st.bubbleActive,
			inventoryOpen: st.inventoryOpen,
			minigameTrayOpen: st.minigameTrayOpen,
			minigameOpen: st.minigameOpen,
			stageSize: st.stageSize,
			live2dStatusPhase: st.live2dStatus.phase,
			modelBounds: st.modelBounds,
			displayScale: st.activeLive2D?.display.scale,
			railPanelOpen: st.railPanelOpen,
			activePackDouyinUrl: st.activePackDouyinUrl,
			petHovered: st.petHovered,
			contextMenuOpen: st.contextMenu !== null,
			interactionPanelOpen: st.interactionPanel !== null,
			roamRunState: st.roamRunState,
			petEdgeState: st.petEdgeState,
			poseHidden: st.poseCanvasFade.hidden,
		})),
	);

	const activeBubbleError =
		p.anyAdvancedEnabled && !p.activeOnboardingHint
			? s.chatError || s.voiceNotice || s.stageMedia.error
			: null;
	const chatBarVisible = p.canShowChatBar && s.chatOpen;

	const bubblePresentation = useMemo(
		() =>
			resolveDialogueBubblePresentation({
				anyAdvancedEnabled: p.anyAdvancedEnabled,
				aiChatEnabled: s.aiChatEnabled,
				anyVoiceFeatureEnabled: p.anyVoiceFeatureEnabled,
				chatOpen: chatBarVisible,
				micActive: p.micActive,
				voiceCallPhase: s.voiceCallPhase,
				micSilentAlert: s.micSilentAlert,
				suppressMicSilenceAlert: p.suppressMicSilenceAlert,
				generating: s.generating,
				stageMediaPhase: s.stageMedia.phase,
				autoplayBlocked: s.stageMedia.autoplayBlocked,
				bootstrapActive: s.bootstrapActive,
				chatBootstrapBlocking: p.chatBootstrapBlocking,
				dshState: s.dshState,
				localLlmState: s.localLlmState,
				localLlmPhase: s.localLlmPhase,
				wsState: s.wsState,
				voiceRuntimeState: p.effectiveVoiceState,
				voiceRuntimeError: p.effectiveVoiceError,
				petToast: s.petToast,
				onboardingHint: p.activeOnboardingHint,
				needsBrainSetup: p.activeNeedsBrainSetup,
				bubbleError: activeBubbleError,
				userEcho: "",
				subtitle: s.subtitle,
				subtitleProactive: s.subtitleProactive,
			}),
		[
			p.anyAdvancedEnabled,
			s.aiChatEnabled,
			p.anyVoiceFeatureEnabled,
			chatBarVisible,
			p.micActive,
			s.voiceCallPhase,
			s.micSilentAlert,
			p.suppressMicSilenceAlert,
			s.generating,
			s.stageMedia.phase,
			s.stageMedia.autoplayBlocked,
			s.bootstrapActive,
			p.chatBootstrapBlocking,
			s.dshState,
			s.localLlmState,
			s.localLlmPhase,
			s.wsState,
			p.effectiveVoiceState,
			p.effectiveVoiceError,
			s.petToast,
			p.activeOnboardingHint,
			p.activeNeedsBrainSetup,
			activeBubbleError,
			s.subtitle,
			s.subtitleProactive,
		],
	);

	const rawActiveRuleBubbleText = p.activeStepResolution?.bubbleText ?? null;
	const sustainedBubbleTimer = resolveSustainedRuleBubbleTimer(
		p.activeRuleExec,
		p.activeStepResolution,
	);
	const sustainedBubbleKey = sustainedBubbleTimer?.key ?? null;
	const sustainedBubbleHideMs = sustainedBubbleTimer?.hideMs ?? null;
	const sustainedBubbleStartedAtMs =
		sustainedBubbleKey !== null ? (p.activeRuleExec?.stepStartedAtMs ?? null) : null;
	const [hiddenSustainedBubbleKey, setHiddenSustainedBubbleKey] = useState<string | null>(null);
	const sustainedBubbleHidden =
		sustainedBubbleKey !== null && hiddenSustainedBubbleKey === sustainedBubbleKey;
	useEffect(() => {
		if (
			sustainedBubbleKey === null ||
			sustainedBubbleHideMs === null ||
			sustainedBubbleStartedAtMs === null ||
			sustainedBubbleHidden
		) {
			return;
		}
		const elapsedMs = Math.max(0, Date.now() - sustainedBubbleStartedAtMs);
		const remainingMs = Math.max(0, sustainedBubbleHideMs - elapsedMs);
		const timerId = globalThis.setTimeout(() => {
			setHiddenSustainedBubbleKey(sustainedBubbleKey);
		}, remainingMs);
		return () => globalThis.clearTimeout(timerId);
	}, [
		sustainedBubbleKey,
		sustainedBubbleHideMs,
		sustainedBubbleStartedAtMs,
		sustainedBubbleHidden,
	]);
	const activeRuleBubbleText = sustainedBubbleHidden ? null : rawActiveRuleBubbleText;
	const activeRuleQuickAction = p.minigameDrawerActive
		? null
		: (p.activeStepResolution?.quickAction ?? null);
	const hasRuleBubble = Boolean(activeRuleBubbleText || activeRuleQuickAction);
	const bubblePinned = bubblePresentation.pinned || Boolean(activeRuleQuickAction);
	const bubbleVisible =
		hasRuleBubble || (bubblePresentation.mode !== "hidden" && (bubblePinned || s.bubbleActive));
	const suppressRedundantBootstrapBubble =
		p.showBootstrapBanner &&
		!hasRuleBubble &&
		!p.activeOnboardingHint &&
		!p.activeNeedsBrainSetup &&
		!activeBubbleError &&
		!bubblePresentation.replyText &&
		!bubblePresentation.showThinkingPulse &&
		!bubblePresentation.footerHint &&
		!s.stageMedia.autoplayBlocked &&
		s.stageMedia.phase === "idle" &&
		bubblePresentation.mode === "compact" &&
		bubblePresentation.statusIndicator === "warming" &&
		p.chatBootstrapBlocking;
	const effectiveBubbleVisible = bubbleVisible && !suppressRedundantBootstrapBubble;
	const bubbleIsCardMode =
		effectiveBubbleVisible &&
		Boolean(
			hasRuleBubble ||
				p.activeOnboardingHint ||
				p.activeNeedsBrainSetup ||
				activeBubbleError ||
				bubblePresentation.mode === "card" ||
				bubblePresentation.replyText ||
				bubblePresentation.showThinkingPulse ||
				bubblePresentation.footerHint ||
				s.stageMedia.autoplayBlocked ||
				(bubblePresentation.statusLabel != null && bubblePresentation.statusLabel.length > 20),
		);
	const headMinAboveHeadPx =
		s.inventoryOpen || s.minigameTrayOpen
			? p.topBannerVisible
				? 204
				: 168
			: bubbleIsCardMode || p.hasActiveInteractive
				? p.topBannerVisible
					? 184
					: 148
				: p.topBannerVisible && effectiveBubbleVisible
					? 98
					: 68;
	const bubbleDecayKey = `${bubblePresentation.statusLabel ?? ""}|${bubblePresentation.replyText ?? ""}|${activeRuleBubbleText ?? ""}`;

	const chromeLayout = useMemo(
		() =>
			computePetChromeLayout({
				viewportWidth: s.stageSize.width,
				viewportHeight: s.stageSize.height,
				modelRect: s.live2dStatusPhase === "ready" ? s.modelBounds : null,
				displayScale: s.displayScale,
				headwearTopExtraPx:
					p.equippedItemsCount > 0 && s.modelBounds ? Math.round(s.modelBounds.h * 0.24) : 0,
				minAboveHeadPx: headMinAboveHeadPx,
				railPanelOpen: s.railPanelOpen,
				railButtonCount: s.activePackDouyinUrl ? 8 : 7,
			}),
		[
			s.stageSize.width,
			s.stageSize.height,
			s.live2dStatusPhase,
			s.modelBounds,
			s.displayScale,
			p.equippedItemsCount,
			headMinAboveHeadPx,
			s.railPanelOpen,
			s.activePackDouyinUrl,
		],
	);

	const controlsVisible =
		s.petHovered ||
		chatBarVisible ||
		p.micActive ||
		s.railPanelOpen ||
		s.contextMenuOpen ||
		s.interactionPanelOpen ||
		p.aiChatLocked ||
		p.voiceSpeakLocked ||
		p.voiceCallLocked ||
		(p.anyChatWsEnabled && s.wsState === "exhausted");

	// Auto-fade floating speech bubble after idle so the pet floats completely cleanly on the desktop.
	useEffect(() => {
		void bubbleDecayKey;
		if (bubbleHideTimerRef.current !== null) {
			globalThis.clearTimeout(bubbleHideTimerRef.current);
			bubbleHideTimerRef.current = null;
		}
		if (!s.bubbleActive || bubblePinned || bubblePresentation.mode === "hidden") return;
		bubbleHideTimerRef.current = globalThis.setTimeout(() => {
			bubbleHideTimerRef.current = null;
			const { setField } = runtime.store.getState();
			setField("needsBrainSetup", false);
			setField("bubbleActive", false);
		}, BUBBLE_IDLE_HIDE_MS);
		return () => {
			if (bubbleHideTimerRef.current !== null) {
				globalThis.clearTimeout(bubbleHideTimerRef.current);
				bubbleHideTimerRef.current = null;
			}
		};
	}, [s.bubbleActive, bubblePinned, bubblePresentation.mode, bubbleDecayKey, runtime]);

	const effectiveStagePose = useMemo(
		() =>
			resolveEffectiveStagePose({
				activeInteractive: p.activeInteractive,
				activeRuleExec: p.activeRuleExec,
				stepPoseAnimation: p.activeStepResolution?.poseAnimation ?? null,
				stepPropOverlays: p.activeStepResolution?.propOverlays ?? [],
				roamRunState: s.roamRunState,
			}),
		[
			p.activeInteractive,
			p.activeRuleExec,
			p.activeStepResolution?.poseAnimation,
			p.activeStepResolution?.propOverlays,
			s.roamRunState,
		],
	);

	const orbitBlockedByPanel = Boolean(
		s.railPanelOpen ||
			s.contextMenuOpen ||
			s.interactionPanelOpen ||
			s.inventoryOpen ||
			s.minigameTrayOpen ||
			s.minigameOpen,
	);
	useLayoutEffect(() => {
		runtime.flags.orbitBlockedByPanel = orbitBlockedByPanel;
	}, [orbitBlockedByPanel, runtime]);

	const isEdgePeeking = s.petEdgeState === "peek_left" || s.petEdgeState === "peek_right";
	const live2dCanvasOpacity = s.live2dStatusPhase !== "ready" || s.poseHidden ? 0 : 1;
	const peekStageTiltClass =
		s.poseHidden && isEdgePeeking
			? "rotate-0 translate-x-0"
			: s.petEdgeState === "peek_left"
				? "motion-safe:rotate-6 motion-safe:translate-x-1"
				: s.petEdgeState === "peek_right"
					? "motion-safe:-rotate-6 motion-safe:-translate-x-1"
					: "rotate-0 translate-x-0";
	const stageEffectClass =
		p.activeStageEffect === "bounce"
			? "pet-stage-bounce"
			: p.activeStageEffect === "shake"
				? "pet-stage-shake"
				: "";

	// 语音输入回显：AI 对话或「语音通话」任一开启都展示刚识别出的文字（语音通话是独立开关，AI 关闭时也能看到识别结果）。
	const userCapsuleText =
		(s.aiChatEnabled || s.voiceCallEnabled) && !s.subtitleProactive ? s.userEcho : "";
	const userCapsuleLiveStatus =
		s.voiceCallPhase === "speaking"
			? "正在听你说话…"
			: s.voiceCallPhase === "transcribing"
				? "正在识别你的语音…"
				: null;
	const userCapsulePinned = Boolean(
		s.generating ||
			s.sending ||
			s.voiceCallPhase === "speaking" ||
			s.voiceCallPhase === "transcribing",
	);

	return {
		activeBubbleError,
		chatBarVisible,
		bubblePresentation,
		activeRuleBubbleText,
		activeRuleQuickAction,
		hasRuleBubble,
		effectiveBubbleVisible,
		chromeLayout,
		controlsVisible,
		effectiveStagePose,
		isEdgePeeking,
		live2dCanvasOpacity,
		peekStageTiltClass,
		stageEffectClass,
		userCapsuleText,
		userCapsuleLiveStatus,
		userCapsulePinned,
	};
}
