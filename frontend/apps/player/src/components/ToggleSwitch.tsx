interface ToggleSwitchProps {
	checked: boolean;
	onChange: (next: boolean) => void;
	disabled?: boolean;
	pendingLabel?: string | null;
	pendingTone?: "sky" | "amber" | null;
	ariaLabel?: string;
	ariaLabelledBy?: string;
	title?: string;
	size?: "sm" | "md";
	tone?: "dark" | "cream";
}

export function ToggleSwitch({
	checked,
	onChange,
	disabled = false,
	pendingLabel = null,
	pendingTone = null,
	ariaLabel,
	ariaLabelledBy,
	title,
	size = "sm",
	tone = "dark",
}: ToggleSwitchProps) {
	const isPending = Boolean(pendingLabel);
	const isReleasing = isPending && pendingTone === "amber";
	const isLocked = disabled || isPending;
	const isCream = tone === "cream";

	const trackSizeClass = size === "md" ? "h-[22px] w-10" : "h-5 w-9";
	const thumbSizeClass = size === "md" ? "h-4 w-4" : "h-3.5 w-3.5";
	const thumbTranslateClass =
		size === "md"
			? checked
				? "translate-x-[20px]"
				: "translate-x-[2px]"
			: checked
				? "translate-x-[18px]"
				: "translate-x-[2px]";

	const trackToneClass = isCream
		? isPending
			? isReleasing
				? "border-[#c97e1c]/65 bg-[#f7d59c]"
				: "border-[#3e9e7a]/65 bg-[#cbeee0]"
			: checked
				? "border-[#2b7559] bg-[#3e9e7a] shadow-[0_2px_6px_rgba(62,158,122,0.3)]"
				: "border-[#5a3e2b]/45 bg-[#5a3e2b]/22 hover:bg-[#5a3e2b]/32"
		: isPending
			? isReleasing
				? "border-amber-300/45 bg-amber-400/20"
				: "border-sky-300/45 bg-sky-400/25"
			: checked
				? "border-emerald-300/55 bg-emerald-500/80 shadow-[0_0_12px_rgba(16,185,129,0.28)]"
				: "border-white/16 bg-white/12 hover:bg-white/18";

	const pendingBadgeClass = isCream
		? isReleasing
			? "border border-[#c97e1c]/45 bg-[#ffebd0] text-[#7c4609]"
			: "border border-[#2e8564]/40 bg-[#dff6ec] text-[#1f6248]"
		: isReleasing
			? "bg-amber-400/15 text-amber-200"
			: "bg-sky-400/15 text-sky-200";

	return (
		<div className="inline-flex shrink-0 items-center gap-1.5">
			{pendingLabel && (
				<span
					className={`rounded-full px-1.5 py-0.5 text-[10px] font-medium whitespace-nowrap ${pendingBadgeClass}`}
				>
					{pendingLabel}
				</span>
			)}
			<button
				type="button"
				role="switch"
				aria-checked={checked}
				aria-busy={isPending}
				aria-label={ariaLabel}
				aria-labelledby={ariaLabelledBy}
				title={title}
				disabled={isLocked}
				onClick={(e) => {
					e.stopPropagation();
					if (!isLocked) {
						onChange(!checked);
					}
				}}
				className={`relative inline-flex shrink-0 items-center rounded-full border transition-colors duration-200 focus-visible:outline-none focus-visible:ring-2 ${
					isCream ? "focus-visible:ring-[#e9a93b]/80" : "focus-visible:ring-amber-300/70"
				} ${trackSizeClass} ${trackToneClass} ${
					isLocked ? "cursor-not-allowed opacity-85" : "cursor-pointer"
				}`}
			>
				<span
					className={`flex items-center justify-center rounded-full transition-transform duration-200 ease-out ${
						isCream ? "bg-[#fffdf8] shadow-[0_1px_2px_rgba(58,38,24,0.35)]" : "bg-white shadow-sm"
					} ${thumbSizeClass} ${thumbTranslateClass}`}
				>
					{isPending && (
						<span
							aria-hidden="true"
							className={`block h-2.5 w-2.5 animate-spin rounded-full border-[1.5px] border-t-transparent ${
								isReleasing ? "border-amber-500" : "border-sky-500"
							}`}
						/>
					)}
				</span>
			</button>
		</div>
	);
}
