import type {
	DialogueBubbleIndicator,
	DialogueBubblePresentation,
	DialogueBubbleTone,
	PetQuickAction,
} from "@muxiaokui/shared";
import type { RefObject } from "react";
import {
	BubbleStatusIndicator,
	ComicSpeechTail,
	getDialogueToneStyle,
	quickActionBtnClass,
} from "./comicBubble/ComicBubbleVisuals";

export interface PetComicBubbleProps {
	bubbleRef: RefObject<HTMLDivElement | null>;
	compact?: boolean;
	presentation: DialogueBubblePresentation;
	ruleBubbleText: string | null;
	ruleQuickAction: PetQuickAction | null;
	isSpeakingOrBusy: boolean;
	activeOnboardingHint: string | null;
	activeNeedsBrainSetup: boolean;
	activeBubbleError: string | null;
	generating: boolean;
	bootstrapBusy: boolean;
	autoplayBlocked: boolean;
	onClose: () => void;
	onInterrupt: () => void;
	onRepairRuntime: () => void;
	onDismissOnboarding: () => void;
	onDismissBrainSetup?: () => void;
	onOpenBrainSetup: () => void;
	onUnlockAudio: () => void;
	onQuickAction: (action: PetQuickAction) => void;
}

const COMPACT_PILL_MAX_LABEL_LEN = 20;

export function PetComicBubble({
	bubbleRef,
	compact = false,
	presentation,
	ruleBubbleText,
	ruleQuickAction,
	isSpeakingOrBusy,
	activeOnboardingHint,
	activeNeedsBrainSetup,
	activeBubbleError,
	generating,
	bootstrapBusy,
	autoplayBlocked,
	onClose,
	onInterrupt,
	onRepairRuntime,
	onDismissOnboarding,
	onDismissBrainSetup,
	onOpenBrainSetup,
	onUnlockAudio,
	onQuickAction,
}: PetComicBubbleProps) {
	const trimmedRuleText = ruleBubbleText?.trim() || null;
	const hasRulePayload = Boolean(trimmedRuleText || ruleQuickAction);
	const aiDialogueActive = Boolean(
		generating || presentation.showThinkingPulse || isSpeakingOrBusy,
	);
	// Active AI thinking/streaming/speaking always takes precedence in the speech bubble
	// while the character performance keeps its stage mutex lock uninterrupted.
	const preferRuleBubble = Boolean(
		hasRulePayload && !activeOnboardingHint && !activeNeedsBrainSetup && !aiDialogueActive,
	);

	const effectiveReplyText = preferRuleBubble ? trimmedRuleText : presentation.replyText;
	const effectiveQuickAction = preferRuleBubble ? ruleQuickAction : null;
	const effectiveShowThinkingPulse = preferRuleBubble ? false : presentation.showThinkingPulse;
	// Never stamp internal rule management names onto in-character speech bubbles.
	const effectiveStatusLabel = preferRuleBubble ? null : presentation.statusLabel;
	const effectiveStatusTone: DialogueBubbleTone = preferRuleBubble
		? "gold"
		: presentation.statusTone;
	const effectiveStatusIndicator: DialogueBubbleIndicator = preferRuleBubble
		? "dot"
		: presentation.statusIndicator;
	// Standalone setup cards must never get unrelated voice/chat errors grafted onto their footer.
	const effectiveBubbleError =
		activeOnboardingHint || activeNeedsBrainSetup ? null : activeBubbleError;
	const showCloseButton =
		!presentation.pinned ||
		Boolean(activeOnboardingHint || activeNeedsBrainSetup || effectiveBubbleError);

	const hasBodyContent = Boolean(
		activeOnboardingHint ||
			activeNeedsBrainSetup ||
			effectiveShowThinkingPulse ||
			effectiveReplyText ||
			effectiveQuickAction ||
			autoplayBlocked ||
			presentation.footerHint ||
			effectiveBubbleError,
	);

	const isCardMode =
		hasBodyContent ||
		(effectiveStatusLabel != null && effectiveStatusLabel.length > COMPACT_PILL_MAX_LABEL_LEN);

	if (!hasBodyContent && !effectiveStatusLabel) {
		return null;
	}

	const hasCardHeaderRow = Boolean(
		effectiveStatusLabel ||
			(!preferRuleBubble && presentation.showProactiveBadge) ||
			isSpeakingOrBusy,
	);
	const hasUpperContent = Boolean(
		hasCardHeaderRow ||
			activeOnboardingHint ||
			activeNeedsBrainSetup ||
			effectiveShowThinkingPulse ||
			effectiveReplyText ||
			effectiveQuickAction,
	);

	return (
		<div
			ref={bubbleRef}
			data-testid="pet-speech-bubble"
			data-bubble-size={isCardMode ? "expanded" : "compact"}
			className={
				isCardMode
					? `pet-dialogue-card pet-bubble-pop group pointer-events-auto relative w-full max-w-full text-left text-[#3e291c] ${
							compact ? "rounded-[18px] px-2.5 py-2 text-[12px]" : "rounded-[22px] px-3.5 py-3"
						}`
					: `pet-status-pill pet-bubble-pop group pointer-events-auto relative inline-flex max-w-full items-center gap-1.5 rounded-full font-medium leading-snug text-[#3e291c] ${
							compact ? "px-2.5 py-1 text-[11px]" : "px-3.5 py-1.5 text-[12px]"
						}`
			}
		>
			{!isCardMode ? (
				<>
					<BubbleStatusIndicator indicator={effectiveStatusIndicator} tone={effectiveStatusTone} />
					<span className="truncate tracking-[0.01em]">{effectiveStatusLabel}</span>
					{showCloseButton && (
						<button
							type="button"
							aria-label="收起气泡"
							onClick={onClose}
							className="ml-0.5 flex h-4 w-4 shrink-0 items-center justify-center rounded-full text-[11px] font-bold text-[#7b5d47] transition hover:bg-[#5a3e2b]/12 hover:text-[#3e291c]"
						>
							×
						</button>
					)}
					<ComicSpeechTail compact />
				</>
			) : (
				<>
					{hasCardHeaderRow ? (
						<div className="mb-1.5 flex items-center justify-between gap-2">
							<div className="flex min-w-0 items-center gap-1.5">
								{effectiveStatusLabel && (
									<span
										className={`inline-flex max-w-[205px] items-center gap-1.5 rounded-full border px-2 py-0.5 text-[10.5px] font-semibold ${getDialogueToneStyle(effectiveStatusTone).chip}`}
									>
										<BubbleStatusIndicator
											indicator={effectiveStatusIndicator}
											tone={effectiveStatusTone}
										/>
										<span className="truncate">{effectiveStatusLabel}</span>
									</span>
								)}
								{!preferRuleBubble && presentation.showProactiveBadge && (
									<span className="rounded-full border border-[#d94b3e]/45 bg-[#ffe4e1] px-1.5 py-0.5 text-[10px] font-semibold text-[#a52b20]">
										搭话
									</span>
								)}
							</div>
							<div className="flex shrink-0 items-center gap-1">
								{isSpeakingOrBusy && (
									<button
										type="button"
										onClick={onInterrupt}
										className="rounded-full border border-[#c73c30]/50 bg-[#ffe4e1] px-2 py-0.5 text-[10px] font-semibold text-[#a52b20] transition hover:bg-[#ffd2cd]"
									>
										停止
									</button>
								)}
								{showCloseButton && (
									<button
										type="button"
										aria-label="收起气泡"
										onClick={onClose}
										className="flex h-5 w-5 items-center justify-center rounded-full text-[12px] font-bold text-[#7b5d47] transition hover:bg-[#5a3e2b]/12 hover:text-[#3e291c]"
									>
										×
									</button>
								)}
							</div>
						</div>
					) : (
						showCloseButton && (
							<button
								type="button"
								aria-label="收起气泡"
								onClick={onClose}
								className="absolute right-1.5 top-1.5 z-10 flex h-5 w-5 items-center justify-center rounded-full text-[12px] font-bold text-[#7b5d47]/80 transition hover:bg-[#5a3e2b]/12 hover:text-[#3e291c]"
							>
								×
							</button>
						)
					)}

					{activeOnboardingHint ? (
						<div className="space-y-2.5 text-[12.5px] leading-relaxed text-[#3e291c]">
							<p>{activeOnboardingHint}</p>
							<div className="flex items-center gap-2">
								<button
									type="button"
									disabled={bootstrapBusy}
									onClick={onRepairRuntime}
									className="pet-candy-btn pet-candy-btn-red rounded-full px-3.5 py-1 text-[11.5px] font-semibold disabled:opacity-50"
								>
									{bootstrapBusy ? "准备中…" : "帮我准备好"}
								</button>
								<button
									type="button"
									onClick={onDismissOnboarding}
									className="pet-candy-btn pet-candy-btn-cream rounded-full px-3 py-1 text-[11.5px] font-medium"
								>
									稍后再说
								</button>
							</div>
						</div>
					) : activeNeedsBrainSetup ? (
						<div className="space-y-2 text-[12.5px] leading-relaxed text-[#3e291c]">
							<p>还没选好聊天大脑哦，点一下去挑个本地或云端模型吧～</p>
							<div className="flex items-center gap-2">
								<button
									type="button"
									onClick={onOpenBrainSetup}
									className="pet-candy-btn pet-candy-btn-gold rounded-full px-3.5 py-1 text-[11.5px] font-semibold"
								>
									去配置模型
								</button>
								<button
									type="button"
									onClick={onDismissBrainSetup ?? onClose}
									className="pet-candy-btn pet-candy-btn-cream rounded-full px-3 py-1 text-[11.5px] font-medium"
								>
									稍后再说
								</button>
							</div>
						</div>
					) : effectiveShowThinkingPulse ? (
						<div className="flex items-center gap-2 py-1 text-[12.5px] font-medium text-[#5a3e2b]">
							<BubbleStatusIndicator indicator="thinking" tone="sky" />
							<span aria-hidden="true" className="inline-flex items-center gap-1">
								<span className="pet-thinking-dot h-2 w-2 rounded-full bg-[#e9a93b]" />
								<span className="pet-thinking-dot h-2 w-2 rounded-full bg-[#d94b3e]" />
								<span className="pet-thinking-dot h-2 w-2 rounded-full bg-[#3e9e7a]" />
							</span>
							<span>正在整理回复…</span>
						</div>
					) : (
						effectiveReplyText && (
							<div
								className={`pet-cream-scroll max-h-[112px] overflow-y-auto font-medium leading-[1.55] text-[#3e291c] select-text ${
									compact ? "text-[12px]" : "text-[13px]"
								} ${!hasCardHeaderRow && showCloseButton ? "pr-5" : "pr-1"}`}
							>
								<span>{effectiveReplyText}</span>
								{generating && !preferRuleBubble && (
									<span
										aria-hidden="true"
										className="ml-1 inline-block h-3.5 w-[3px] animate-pulse rounded-full bg-[#d94b3e] align-middle"
									/>
								)}
							</div>
						)
					)}

					{effectiveQuickAction && (
						<div className="mt-2.5 flex flex-wrap items-center gap-2">
							<button
								type="button"
								data-testid={`pet-quick-action-${effectiveQuickAction.type}`}
								onClick={() => onQuickAction(effectiveQuickAction)}
								className={`${quickActionBtnClass(effectiveQuickAction)} inline-flex items-center gap-1.5 rounded-full px-3.5 py-1 text-[12px] font-bold`}
							>
								<span>{effectiveQuickAction.label || "立刻互动"}</span>
							</button>
						</div>
					)}

					{(autoplayBlocked || presentation.footerHint || effectiveBubbleError) && (
						<div
							className={
								hasUpperContent
									? "mt-2 space-y-1.5 border-t border-[#5a3e2b]/15 pt-2"
									: "space-y-1.5"
							}
						>
							{autoplayBlocked && (
								<button
									type="button"
									onClick={onUnlockAudio}
									className="pet-candy-btn pet-candy-btn-mint inline-flex items-center gap-1.5 rounded-full px-3 py-1 text-[11px] font-semibold"
								>
									<span>点击解锁语音播报</span>
								</button>
							)}
							{presentation.footerHint && (
								<div className="flex items-center gap-1.5 text-[11px] font-medium text-[#7b5d47]">
									<BubbleStatusIndicator
										indicator={presentation.footerHint.indicator}
										tone={presentation.footerHint.tone}
									/>
									<span>{presentation.footerHint.text}</span>
								</div>
							)}
							{effectiveBubbleError && (
								<p role="alert" className="text-[11px] font-medium leading-snug text-[#b93025]">
									{effectiveBubbleError}
								</p>
							)}
						</div>
					)}

					<ComicSpeechTail />
				</>
			)}
		</div>
	);
}
