import type { FormEvent } from "react";
import { useShallow } from "zustand/react/shallow";
import { usePlayerRuntime } from "../runtime/playerRuntime.ts";
import { usePlayerStore } from "../store/usePlayerStore.ts";

export interface PetChatComposerProps {
	compactChrome: boolean;
	inline: boolean;
	isSpeakingOrBusy: boolean;
	onSubmit: (e: FormEvent<HTMLFormElement>) => void;
	onNewSession: () => void;
	onInterrupt: () => void;
}

export function PetChatComposer({
	compactChrome,
	inline,
	isSpeakingOrBusy,
	onSubmit,
	onNewSession,
	onInterrupt,
}: PetChatComposerProps) {
	const runtime = usePlayerRuntime();
	const { hasConversation, switchingSession, generating, sending, draftText } = usePlayerStore(
		useShallow((s) => ({
			hasConversation: s.hasConversation,
			switchingSession: s.switchingSession,
			generating: s.generating,
			sending: s.sending,
			draftText: s.draftText,
		})),
	);
	const { setField } = runtime.store.getState();

	return (
		<form
			ref={runtime.dom.chatBarRef}
			data-testid="pet-chat-bar"
			onSubmit={onSubmit}
			className={`pet-composer pointer-events-auto flex items-center rounded-full ${
				compactChrome ? "gap-1 px-2 py-1" : "gap-1.5 px-2.5 py-1.5"
			} ${inline ? "w-full" : "absolute inset-x-3.5 bottom-3 z-20"}`}
		>
			{hasConversation && (
				<button
					type="button"
					disabled={switchingSession || generating}
					aria-label="开启新对话"
					title="开启新对话（长期记忆会延续）"
					onClick={onNewSession}
					className={`flex shrink-0 items-center justify-center rounded-full border border-[#5a3e2b]/30 bg-[#fff5e1] text-[#5a3e2b] transition hover:border-[#d94b3e] hover:bg-[#ffe8be] disabled:opacity-40 ${
						compactChrome ? "h-6 w-6" : "h-7 w-7"
					}`}
				>
					{switchingSession ? (
						<span
							aria-hidden="true"
							className="h-3 w-3 animate-spin rounded-full border-[1.5px] border-current border-t-transparent"
						/>
					) : (
						<svg
							width={compactChrome ? 12 : 14}
							height={compactChrome ? 12 : 14}
							viewBox="0 0 24 24"
							fill="none"
							stroke="currentColor"
							strokeWidth="2"
							aria-hidden="true"
						>
							<path d="M12 5v14M5 12h14" />
						</svg>
					)}
				</button>
			)}
			<input
				type="text"
				value={draftText}
				onChange={(e) => setField("draftText", e.target.value)}
				placeholder="聊两句…"
				className={`min-w-0 flex-1 bg-transparent font-medium text-[#3e291c] placeholder:text-[#8f715a] focus:outline-none ${
					compactChrome ? "px-1.5 py-0.5 text-[11.5px]" : "px-2 py-1 text-[12.5px]"
				}`}
			/>
			{isSpeakingOrBusy ? (
				<button
					type="button"
					aria-label="停止回复"
					title="打断当前回复"
					onClick={onInterrupt}
					className={`pet-candy-btn pet-candy-btn-red flex shrink-0 items-center justify-center rounded-full ${
						compactChrome ? "h-6 w-6" : "h-7 w-7"
					}`}
				>
					<span aria-hidden="true" className="h-2 w-2 rounded-[2px] bg-current" />
				</button>
			) : (
				<button
					type="submit"
					aria-label="发送消息"
					title="发送"
					disabled={sending || !draftText.trim()}
					className={`pet-candy-btn pet-candy-btn-red flex shrink-0 items-center justify-center rounded-full disabled:border-[#5a3e2b]/25 disabled:bg-[#eadcc6] disabled:text-[#9c826b] disabled:shadow-none ${
						compactChrome ? "h-6 w-6" : "h-7 w-7"
					}`}
				>
					{sending ? (
						<span
							aria-hidden="true"
							className="h-2.5 w-2.5 animate-spin rounded-full border-[1.5px] border-current border-t-transparent"
						/>
					) : (
						<svg
							width={compactChrome ? 12 : 14}
							height={compactChrome ? 12 : 14}
							viewBox="0 0 24 24"
							fill="none"
							stroke="currentColor"
							strokeWidth="2.3"
							strokeLinecap="round"
							strokeLinejoin="round"
							aria-hidden="true"
						>
							<path d="M12 19V5M5 12l7-7 7 7" />
						</svg>
					)}
				</button>
			)}
			<button
				type="button"
				aria-label="收起聊天栏"
				title="收起输入框"
				onClick={() => setField("chatOpen", false)}
				className={`flex shrink-0 items-center justify-center rounded-full font-bold text-[#7b5d47] transition hover:bg-[#5a3e2b]/12 hover:text-[#3e291c] ${
					compactChrome ? "h-5 w-5 text-[12px]" : "h-6 w-6 text-[13px]"
				}`}
			>
				×
			</button>
		</form>
	);
}
