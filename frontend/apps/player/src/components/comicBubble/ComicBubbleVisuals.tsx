import type {
	DialogueBubbleIndicator,
	DialogueBubbleTone,
	PetQuickAction,
} from "@muxiaokui/shared";

interface DialogueToneStyleSpec {
	readonly chip: string;
	readonly dot: string;
	readonly spinner: string;
	readonly iconColor: string;
}

const DEFAULT_TONE_STYLE: DialogueToneStyleSpec = {
	chip: "border-[#5a3e2b]/30 bg-[#f6ead6] text-[#5a3e2b]",
	dot: "bg-[#8c6a51]",
	spinner: "border-[#7b5d47]",
	iconColor: "text-[#7b5d47]",
};

export const DIALOGUE_TONE_STYLES: Readonly<
	Partial<Record<DialogueBubbleTone, DialogueToneStyleSpec>>
> = {
	gold: {
		chip: "border-[#c98722]/60 bg-[#fff0c4] text-[#7a4b0b]",
		dot: "bg-[#e9a93b]",
		spinner: "border-[#d48f22]",
		iconColor: "text-[#c98722]",
	},
	emerald: {
		chip: "border-[#2e8564]/55 bg-[#dff6ec] text-[#1f6248]",
		dot: "bg-[#3e9e7a]",
		spinner: "border-[#3e9e7a]",
		iconColor: "text-[#2e8564]",
	},
	sky: {
		chip: "border-[#3c83b8]/50 bg-[#e3f2fd] text-[#225882]",
		dot: "bg-[#4a90c4]",
		spinner: "border-[#4a90c4]",
		iconColor: "text-[#3579ae]",
	},
	amber: {
		chip: "border-[#c97e1c]/55 bg-[#ffebd0] text-[#7c4609]",
		dot: "bg-[#d98a26]",
		spinner: "border-[#d98a26]",
		iconColor: "text-[#c47616]",
	},
	rose: {
		chip: "border-[#c73c30]/55 bg-[#ffe4e1] text-[#94251c]",
		dot: "bg-[#d94b3e]",
		spinner: "border-[#d94b3e]",
		iconColor: "text-[#c73c30]",
	},
};

export function getDialogueToneStyle(tone: DialogueBubbleTone): DialogueToneStyleSpec {
	return DIALOGUE_TONE_STYLES[tone] ?? DEFAULT_TONE_STYLE;
}

export function quickActionBtnClass(action: PetQuickAction): string {
	switch (action.type) {
		case "open_inventory":
			return "pet-candy-btn pet-candy-btn-red";
		case "trigger_rule":
			return "pet-candy-btn pet-candy-btn-gold";
		default:
			return "pet-candy-btn pet-candy-btn-cream";
	}
}

export function BubbleStatusIndicator({
	indicator,
	tone,
}: {
	indicator: DialogueBubbleIndicator;
	tone: DialogueBubbleTone;
}) {
	if (indicator === "none") {
		return null;
	}
	const style = getDialogueToneStyle(tone);

	switch (indicator) {
		case "thinking":
			return (
				<svg
					aria-hidden="true"
					viewBox="0 0 16 16"
					className={`pet-icon-twinkle h-3.5 w-3.5 shrink-0 ${style.iconColor}`}
					fill="none"
				>
					<path
						d="M8.5 1.8L9.65 5.35L13.2 6.5L9.65 7.65L8.5 11.2L7.35 7.65L3.8 6.5L7.35 5.35L8.5 1.8Z"
						fill="currentColor"
					/>
					<circle cx="3.3" cy="12.3" r="1.45" fill="currentColor" opacity="0.72" />
					<circle cx="12.6" cy="12.6" r="0.95" fill="currentColor" opacity="0.55" />
				</svg>
			);
		case "mic":
			return (
				<svg
					aria-hidden="true"
					viewBox="0 0 16 16"
					className={`pet-icon-mic-pulse h-3.5 w-3.5 shrink-0 ${style.iconColor}`}
					fill="none"
				>
					<rect x="5.75" y="2" width="4.5" height="7" rx="2.25" fill="currentColor" />
					<path
						d="M3.7 7.6C3.7 10 5.6 11.8 8 11.8C10.4 11.8 12.3 10 12.3 7.6"
						stroke="currentColor"
						strokeWidth="1.5"
						strokeLinecap="round"
					/>
					<path
						d="M8 11.8V14M6 14H10"
						stroke="currentColor"
						strokeWidth="1.5"
						strokeLinecap="round"
					/>
				</svg>
			);
		case "speaking":
			return (
				<span aria-hidden="true" className="inline-flex h-3 items-end gap-[2px]">
					<span className={`pet-wave-bar h-2 w-[2.2px] rounded-full ${style.dot}`} />
					<span className={`pet-wave-bar h-3 w-[2.2px] rounded-full ${style.dot}`} />
					<span className={`pet-wave-bar h-2.5 w-[2.2px] rounded-full ${style.dot}`} />
					<span className={`pet-wave-bar h-1.5 w-[2.2px] rounded-full ${style.dot}`} />
				</span>
			);
		case "warming":
			return (
				<svg
					aria-hidden="true"
					viewBox="0 0 16 16"
					className={`pet-icon-spin-slow h-3.5 w-3.5 shrink-0 ${style.iconColor}`}
					fill="none"
				>
					<circle cx="8" cy="8" r="2.6" stroke="currentColor" strokeWidth="1.6" />
					<path
						d="M8 1.8V3.5M8 12.5V14.2M1.8 8H3.5M12.5 8H14.2M3.6 3.6L4.8 4.8M11.2 11.2L12.4 12.4M12.4 3.6L11.2 4.8M4.8 11.2L3.6 12.4"
						stroke="currentColor"
						strokeWidth="1.45"
						strokeLinecap="round"
					/>
				</svg>
			);
		case "alert":
			return (
				<svg
					aria-hidden="true"
					viewBox="0 0 16 16"
					className={`pet-icon-alert-bob h-3.5 w-3.5 shrink-0 ${style.iconColor}`}
					fill="none"
				>
					<path
						d="M8 2.1L14.1 12.9C14.4 13.4 14.05 14 13.48 14H2.52C1.95 14 1.6 13.4 1.9 12.9L8 2.1Z"
						stroke="currentColor"
						strokeWidth="1.5"
						strokeLinejoin="round"
					/>
					<path d="M8 6.1V9.3" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" />
					<circle cx="8" cy="11.65" r="0.9" fill="currentColor" />
				</svg>
			);
		case "spinner":
			return (
				<span
					aria-hidden="true"
					className={`inline-block h-3 w-3 shrink-0 animate-spin rounded-full border-[1.8px] border-t-transparent ${style.spinner}`}
				/>
			);
		case "wave":
			return (
				<span aria-hidden="true" className="inline-flex h-3 items-end gap-[2px]">
					<span className={`pet-wave-bar h-2 w-[2.5px] rounded-full ${style.dot}`} />
					<span className={`pet-wave-bar h-3 w-[2.5px] rounded-full ${style.dot}`} />
					<span className={`pet-wave-bar h-2 w-[2.5px] rounded-full ${style.dot}`} />
				</span>
			);
		default:
			return (
				<span
					aria-hidden="true"
					className={`inline-block h-2 w-2 shrink-0 animate-pulse rounded-full ${style.dot}`}
				/>
			);
	}
}

export function ComicSpeechTail({ compact }: { compact?: boolean }) {
	const width = compact ? 18 : 24;
	const height = compact ? 10 : 13;
	return (
		<svg
			aria-hidden="true"
			width={width}
			height={height}
			viewBox="0 0 24 13"
			className="pointer-events-none absolute -bottom-[11px] left-1/2 -translate-x-1/2 overflow-visible"
		>
			<path d="M 1.5 -1 L 22.5 -1 Q 15 5.5 12 11.2 Q 9 5.5 1.5 -1 Z" fill="#fff4de" />
			<path
				d="M 2 0.8 Q 9.2 6.2 12 11.2 Q 14.8 6.2 22 0.8"
				fill="none"
				stroke="#5a3e2b"
				strokeWidth="2.2"
				strokeLinecap="round"
				strokeLinejoin="round"
			/>
		</svg>
	);
}
