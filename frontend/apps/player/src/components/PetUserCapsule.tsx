import type { RefObject } from "react";
import { useEffect, useRef, useState } from "react";

export interface PetUserCapsuleProps {
	capsuleRef: RefObject<HTMLDivElement | null>;
	userText: string;
	liveStatusText?: string | null;
	pinned: boolean;
	chatBarVisible: boolean;
	inline?: boolean;
	onDismiss: () => void;
	onVisibilityChange?: (visible: boolean) => void;
}

const CAPSULE_AUTO_HIDE_MS = 6500;

export function PetUserCapsule({
	capsuleRef,
	userText,
	liveStatusText,
	pinned,
	chatBarVisible,
	inline = false,
	onDismiss,
	onVisibilityChange,
}: PetUserCapsuleProps) {
	const trimmedUser = userText.trim();
	const trimmedLive = liveStatusText?.trim() || "";
	const displayText = trimmedUser || trimmedLive;
	const isLiveOnly = trimmedUser.length === 0 && trimmedLive.length > 0;

	const [visible, setVisible] = useState(Boolean(displayText));
	const onDismissRef = useRef(onDismiss);
	onDismissRef.current = onDismiss;

	useEffect(() => {
		if (!displayText) {
			setVisible(false);
			return;
		}
		setVisible(true);
		if (pinned) {
			return;
		}
		const timer = window.setTimeout(() => {
			setVisible(false);
			if (trimmedUser.length > 0) {
				onDismissRef.current();
			}
		}, CAPSULE_AUTO_HIDE_MS);
		return () => {
			window.clearTimeout(timer);
		};
	}, [displayText, pinned, trimmedUser]);

	useEffect(() => {
		onVisibilityChange?.(visible && Boolean(displayText));
	}, [visible, displayText, onVisibilityChange]);

	if (!visible || !displayText) {
		return null;
	}

	const capsuleNode = (
		<div
			ref={capsuleRef}
			data-testid="pet-user-quote"
			className={`pet-user-capsule pet-capsule-pop pointer-events-auto inline-flex items-center gap-2 rounded-full px-3 py-1.5 text-[12px] text-[#3e291c] ${
				inline ? "max-w-full" : "max-w-[min(300px,calc(100%-32px))]"
			}`}
		>
			<span className="inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-full border-[1.5px] border-[#5a3e2b] bg-[#d94b3e] text-[10.5px] font-bold text-[#fffbf2] shadow-[0_1.5px_0_rgba(90,62,43,0.28)]">
				你
			</span>
			<span
				className={`min-w-0 line-clamp-2 leading-snug ${
					isLiveOnly ? "font-medium text-[#7b5d47]" : "font-semibold text-[#3e291c]"
				}`}
			>
				{displayText}
			</span>
			{!pinned && (
				<button
					type="button"
					aria-label="收起我说的话"
					onClick={() => {
						setVisible(false);
						onDismiss();
					}}
					className="ml-0.5 flex h-4 w-4 shrink-0 items-center justify-center rounded-full text-[11px] font-bold text-[#7b5d47] transition hover:bg-[#5a3e2b]/14 hover:text-[#3e291c]"
				>
					×
				</button>
			)}
		</div>
	);

	if (inline) {
		return <div className="pointer-events-none flex justify-center">{capsuleNode}</div>;
	}

	return (
		<div
			className={`pointer-events-none absolute inset-x-3.5 z-30 flex justify-center transition-[bottom] duration-200 ${
				chatBarVisible ? "bottom-[60px]" : "bottom-3.5"
			}`}
		>
			{capsuleNode}
		</div>
	);
}
