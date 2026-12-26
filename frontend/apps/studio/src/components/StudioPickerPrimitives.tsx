import { type CSSProperties, type ReactNode, type RefObject, useEffect, useRef } from "react";
import { ZineStamp } from "./ZineUI";

export const CHECKERBOARD_BG_STYLE: CSSProperties = {
	backgroundColor: "#d6d3cb",
	backgroundImage:
		"linear-gradient(45deg, #b8b4aa 25%, transparent 25%), linear-gradient(-45deg, #b8b4aa 25%, transparent 25%), linear-gradient(45deg, transparent 75%, #b8b4aa 75%), linear-gradient(-45deg, transparent 75%, #b8b4aa 75%)",
	backgroundSize: "14px 14px",
	backgroundPosition: "0 0, 0 7px, 7px -7px, -7px 0",
};

export const CHECKERBOARD_SM_BG_STYLE: CSSProperties = {
	backgroundColor: "#d6d3cb",
	backgroundImage:
		"linear-gradient(45deg, #b8b4aa 25%, transparent 25%), linear-gradient(-45deg, #b8b4aa 25%, transparent 25%), linear-gradient(45deg, transparent 75%, #b8b4aa 75%), linear-gradient(-45deg, transparent 75%, #b8b4aa 75%)",
	backgroundSize: "8px 8px",
	backgroundPosition: "0 0, 0 4px, 4px -4px, -4px 0",
};

export function getStudioColorMode(): "light" | "dark" {
	if (typeof document === "undefined") {
		return "dark";
	}
	return document.querySelector('[data-theme="zine"]')?.getAttribute("data-color-mode") === "light"
		? "light"
		: "dark";
}

export function trapDialogTabKey(ev: KeyboardEvent, container: HTMLElement | null): void {
	if (ev.key !== "Tab" || !container) {
		return;
	}
	const focusables = container.querySelectorAll<HTMLElement>(
		'button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])',
	);
	if (focusables.length === 0) {
		ev.preventDefault();
		return;
	}
	const first = focusables[0];
	const last = focusables[focusables.length - 1];
	const active = document.activeElement;
	const inside = active instanceof Node && container.contains(active);
	if (ev.shiftKey) {
		if (!inside || active === container || active === first) {
			ev.preventDefault();
			last?.focus();
		}
	} else if (!inside || active === last) {
		ev.preventDefault();
		first?.focus();
	}
}

/**
 * Close on Escape, trap Tab focus inside dialog, restore trigger focus, and lock body scroll while open.
 */
export function useStudioModalFocusTrap(
	open: boolean,
	dialogCardRef: RefObject<HTMLElement | null>,
	onClose: () => void,
): void {
	const onCloseRef = useRef(onClose);
	onCloseRef.current = onClose;

	useEffect(() => {
		if (!open) {
			return;
		}
		const prevFocused =
			document.activeElement instanceof HTMLElement ? document.activeElement : null;
		const prevOverflow = document.body.style.overflow;
		document.body.style.overflow = "hidden";
		window.requestAnimationFrame(() => {
			dialogCardRef.current?.focus();
		});
		const handleKeyDown = (ev: KeyboardEvent) => {
			if (ev.key === "Escape") {
				ev.preventDefault();
				onCloseRef.current();
				return;
			}
			trapDialogTabKey(ev, dialogCardRef.current);
		};
		window.addEventListener("keydown", handleKeyDown);
		return () => {
			document.body.style.overflow = prevOverflow;
			window.removeEventListener("keydown", handleKeyDown);
			prevFocused?.focus();
		};
	}, [open, dialogCardRef]);
}

export interface StudioPickerGroupTab {
	id: string;
	label: string;
	count?: number;
	icon?: string;
}

export interface StudioPickerItemCtx {
	isSelected: boolean;
	isPreviewing: boolean;
	onToggleSelect: () => void;
}

export interface StudioPickerFieldProps {
	placeholder: string;
	valueTitle?: string | null;
	valueMeta?: string | null;
	thumbnailUrl?: string | null;
	thumbnailIsVideo?: boolean;
	icon?: string;
	missingWarning?: string | null;
	disabled?: boolean;
	allowClear?: boolean;
	ariaLabel?: string;
	onOpen: () => void;
	onClear?: () => void;
}

export function StudioPickerField({
	placeholder,
	valueTitle,
	valueMeta,
	thumbnailUrl,
	thumbnailIsVideo = false,
	icon,
	missingWarning,
	disabled = false,
	allowClear = true,
	ariaLabel,
	onOpen,
	onClear,
}: StudioPickerFieldProps) {
	const hasValue = Boolean(valueTitle || missingWarning);
	const tooltipText = missingWarning
		? missingWarning
		: valueTitle
			? valueMeta
				? `${valueTitle}（${valueMeta}）`
				: valueTitle
			: placeholder;

	return (
		<div
			className="flex h-8 w-full min-w-0 items-center rounded-lg border transition focus-within:border-amber-500 hover:border-amber-500"
			style={{
				borderColor: missingWarning
					? "var(--color-amber-400)"
					: hasValue
						? "color-mix(in srgb, var(--color-primary), transparent 45%)"
						: "color-mix(in srgb, var(--zine-ink-border), transparent 72%)",
				background: missingWarning
					? "var(--color-warning-light)"
					: hasValue
						? "color-mix(in srgb, var(--color-periwinkle-100), var(--theme-field-bg) 78%)"
						: "transparent",
				opacity: disabled ? 0.5 : 1,
			}}
		>
			<button
				type="button"
				disabled={disabled}
				aria-label={ariaLabel}
				title={tooltipText}
				onClick={onOpen}
				className="flex h-full min-w-0 flex-1 items-center gap-1.5 px-2 text-left text-xs focus:outline-none"
			>
				{thumbnailUrl ? (
					<span
						className="flex h-5 w-5 shrink-0 items-center justify-center overflow-hidden rounded border border-current/15"
						style={CHECKERBOARD_SM_BG_STYLE}
					>
						{thumbnailIsVideo ? (
							<video
								src={thumbnailUrl}
								muted
								playsInline
								preload="metadata"
								className="max-h-full max-w-full object-contain"
							/>
						) : (
							<img src={thumbnailUrl} alt="" className="max-h-full max-w-full object-contain" />
						)}
					</span>
				) : icon ? (
					<span aria-hidden="true" className="shrink-0 text-[11px] leading-none">
						{icon}
					</span>
				) : null}

				<span className="min-w-0 flex-1 truncate">
					{missingWarning ? (
						<span className="font-bold" style={{ color: "var(--color-warning-text)" }}>
							{missingWarning}
						</span>
					) : valueTitle ? (
						<span className="font-semibold">{valueTitle}</span>
					) : (
						<span className="opacity-60">{placeholder}</span>
					)}
				</span>

				{!missingWarning && valueTitle && valueMeta && (
					<span
						className="shrink-0 rounded px-1 py-0.5 font-mono text-[10px] font-semibold opacity-80"
						style={{
							background: "var(--color-cream-200)",
							color: "var(--zine-paper-fg-2)",
						}}
					>
						{valueMeta}
					</span>
				)}
			</button>

			{allowClear && hasValue && !disabled && onClear && (
				<button
					type="button"
					title="清除选择"
					aria-label="清除选择"
					onClick={onClear}
					className="flex h-5 w-5 shrink-0 items-center justify-center rounded text-xs font-bold opacity-55 transition hover:bg-rose-500/15 hover:text-rose-600 hover:opacity-100"
				>
					×
				</button>
			)}

			<span
				aria-hidden="true"
				className="pointer-events-none mr-2 ml-0.5 shrink-0 text-[10px] leading-none opacity-60"
			>
				▾
			</span>
		</div>
	);
}

export interface StudioPickerHeaderAndGroupsProps {
	title: string;
	subtitle?: string;
	mode: "single" | "multi";
	maxSelect?: number;
	selectedCount: number;
	searchQuery?: string;
	onSearchChange?: (query: string) => void;
	searchPlaceholder: string;
	groups?: readonly StudioPickerGroupTab[];
	activeGroupId?: string;
	onGroupChange?: (groupId: string) => void;
	missingBanner?: ReactNode;
	limitHint?: string | null;
	onClose: () => void;
}

export function StudioPickerHeaderAndGroups({
	title,
	subtitle,
	mode,
	maxSelect,
	selectedCount,
	searchQuery,
	onSearchChange,
	searchPlaceholder,
	groups,
	activeGroupId,
	onGroupChange,
	missingBanner,
	limitHint,
	onClose,
}: StudioPickerHeaderAndGroupsProps) {
	return (
		<>
			{/* Top Header + Search */}
			<div className="zine-dashed-bottom flex shrink-0 flex-wrap items-center justify-between gap-2.5 px-4 py-3">
				<div className="min-w-0 flex-1">
					<div className="flex items-center gap-2">
						<h3 className="truncate text-sm font-extrabold">{title}</h3>
						{mode === "multi" && maxSelect != null && (
							<ZineStamp
								label={`已选 ${selectedCount}/${maxSelect}`}
								tone={selectedCount > 0 ? "primary" : "neutral"}
							/>
						)}
					</div>
					{subtitle && (
						<p className="mt-0.5 truncate text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
							{subtitle}
						</p>
					)}
				</div>

				<div className="flex shrink-0 items-center gap-2">
					{onSearchChange && (
						<input
							type="text"
							value={searchQuery ?? ""}
							onChange={(e) => onSearchChange(e.target.value)}
							placeholder={searchPlaceholder}
							className="w-48 rounded-lg border border-current/25 bg-white/80 px-2.5 py-1 text-xs focus:border-amber-500 focus:outline-none sm:w-56"
						/>
					)}
					<button
						type="button"
						aria-label="关闭弹窗"
						onClick={onClose}
						className="flex h-7 w-7 items-center justify-center rounded-lg border border-current/20 text-sm font-bold opacity-75 transition hover:opacity-100"
					>
						×
					</button>
				</div>
			</div>

			{/* Top Horizontal Group Strip (Unified with Studio Asset Warehouses) */}
			{groups && groups.length > 0 && onGroupChange && (
				<div
					className="zine-dashed-bottom flex shrink-0 flex-wrap items-center gap-1.5 px-4 py-2"
					style={{ background: "color-mix(in srgb, var(--color-cream-150), transparent 40%)" }}
				>
					{groups.map((grp) => {
						const active = activeGroupId === grp.id;
						return (
							<button
								key={grp.id}
								type="button"
								onClick={() => onGroupChange(grp.id)}
								className={`inline-flex items-center gap-1 rounded-lg border px-2.5 py-1 text-[11px] font-bold transition ${
									active
										? "border-amber-500 bg-amber-500/20"
										: "border-current/20 bg-white/60 opacity-80 hover:opacity-100"
								}`}
							>
								{grp.icon && <span aria-hidden="true">{grp.icon}</span>}
								<span>{grp.label}</span>
								{grp.count != null && (
									<span className="font-mono text-[10px] opacity-75">({grp.count})</span>
								)}
							</button>
						);
					})}
				</div>
			)}

			{missingBanner && <div className="shrink-0 px-4 pt-2.5">{missingBanner}</div>}

			{limitHint && (
				<div
					className="mx-4 mt-2 shrink-0 rounded-lg px-2.5 py-1 text-[11px] font-bold"
					style={{
						background: "var(--color-warning-light)",
						color: "var(--color-warning-text)",
						border: "1px solid var(--color-amber-400)",
					}}
				>
					{limitHint}
				</div>
			)}
		</>
	);
}
