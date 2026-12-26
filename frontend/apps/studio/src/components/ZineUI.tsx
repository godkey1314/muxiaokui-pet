import type { ReactNode } from "react";

export type ZineTone = "primary" | "success" | "warning" | "danger" | "info" | "neutral";

const TONE_BORDER: Record<ZineTone, string> = {
	primary: "var(--color-periwinkle-500)",
	success: "var(--color-success)",
	warning: "var(--color-amber-400)",
	danger: "var(--color-danger)",
	info: "var(--color-info)",
	neutral: "var(--zine-ink-border)",
};

const TONE_ICON_STYLE: Record<ZineTone, { background: string; color: string }> = {
	primary: { background: "var(--color-primary-light)", color: "var(--color-primary)" },
	success: { background: "var(--color-success-light)", color: "var(--color-success-text)" },
	warning: { background: "var(--color-butter-200)", color: "var(--color-warning-text)" },
	danger: { background: "var(--color-danger-light)", color: "var(--color-danger-text)" },
	info: { background: "var(--color-info-light)", color: "var(--color-info-text)" },
	neutral: { background: "var(--color-cream-200)", color: "var(--zine-paper-fg)" },
};

const STAMP_STYLE: Record<ZineTone, { color: string; background: string }> = {
	primary: { color: "var(--color-primary)", background: "var(--color-primary-light)" },
	success: { color: "var(--color-success-text)", background: "var(--color-success-light)" },
	warning: { color: "var(--color-warning-text)", background: "var(--color-warning-light)" },
	danger: { color: "var(--color-danger-text)", background: "var(--color-danger-light)" },
	info: { color: "var(--color-info-text)", background: "var(--color-info-light)" },
	neutral: { color: "var(--zine-paper-fg-2)", background: "var(--color-cream-200)" },
};

interface ZineCardProps {
	title?: string;
	subtitle?: string;
	kicker?: string;
	headerRight?: ReactNode;
	surface?: "paper" | "clean" | "emphasis" | "note";
	className?: string;
	children: ReactNode;
}

export function ZineCard({
	title,
	subtitle,
	kicker,
	headerRight,
	surface = "paper",
	className = "",
	children,
}: ZineCardProps) {
	const surfaceClass =
		surface === "emphasis"
			? "zine-emphasis-card"
			: surface === "note"
				? "zine-note-card"
				: surface === "clean"
					? "zine-clean-paper"
					: "zine-paper-card";

	return (
		<section className={`${surfaceClass} p-5 ${className}`}>
			{(title || kicker || headerRight) && (
				<div
					className={`mb-4 flex flex-wrap items-start justify-between gap-3 pb-3 ${
						surface === "emphasis" ? "border-b border-white/15" : "zine-dashed-bottom"
					}`}
				>
					<div className="space-y-1">
						{kicker && (
							<span
								className="inline-block rounded px-2 py-0.5 text-[10px] font-extrabold tracking-wider"
								style={{
									background: "var(--color-butter-300)",
									color: "var(--zine-active-ink)",
								}}
							>
								{kicker}
							</span>
						)}
						{title && <h2 className="text-[15px] font-extrabold tracking-tight">{title}</h2>}
						{subtitle && (
							<p
								className="text-xs"
								style={{
									color:
										surface === "emphasis"
											? "color-mix(in srgb, var(--card-surface-emphasis-fg), transparent 24%)"
											: "var(--zine-paper-fg-2)",
								}}
							>
								{subtitle}
							</p>
						)}
					</div>
					{headerRight && <div className="shrink-0">{headerRight}</div>}
				</div>
			)}
			{children}
		</section>
	);
}

interface ZineMetricCardProps {
	title: string;
	value: string;
	suffix?: string;
	description: string;
	tone?: ZineTone;
	icon: ReactNode;
}

export function ZineMetricCard({
	title,
	value,
	suffix,
	description,
	tone = "primary",
	icon,
}: ZineMetricCardProps) {
	return (
		<div
			className="zine-metric-card flex flex-col justify-between p-4"
			style={{ borderLeftColor: TONE_BORDER[tone] }}
		>
			<div className="flex items-start justify-between gap-2">
				<div className="min-w-0">
					<div className="text-xs font-bold" style={{ color: "var(--zine-paper-fg-3)" }}>
						{title}
					</div>
					<div className="mt-1.5 flex items-baseline gap-1">
						<span className="zine-metric-num truncate text-2xl leading-none">{value}</span>
						{suffix && (
							<span className="text-xs font-semibold" style={{ color: "var(--zine-paper-fg-2)" }}>
								{suffix}
							</span>
						)}
					</div>
				</div>
				<div
					className="zine-metric-icon flex h-9 w-9 shrink-0 items-center justify-center"
					style={TONE_ICON_STYLE[tone]}
				>
					{icon}
				</div>
			</div>
			<div
				className="zine-dashed-top mt-3 truncate pt-2 text-[11px]"
				style={{ color: "var(--zine-paper-fg-2)" }}
				title={description}
			>
				{description}
			</div>
		</div>
	);
}

interface ZineButtonProps {
	variant?: "primary" | "default" | "danger" | "chrome";
	size?: "sm" | "md";
	disabled?: boolean;
	type?: "button" | "submit";
	title?: string;
	onClick?: () => void;
	children: ReactNode;
}

export function ZineButton({
	variant = "default",
	size = "md",
	disabled = false,
	type = "button",
	title,
	onClick,
	children,
}: ZineButtonProps) {
	const variantClass =
		variant === "primary"
			? "zine-btn-primary"
			: variant === "danger"
				? "zine-btn-danger"
				: variant === "chrome"
					? "zine-btn-chrome"
					: "zine-btn-default";
	const sizeClass = size === "sm" ? "px-3 py-1.5 text-xs" : "px-4 py-2 text-xs";

	return (
		<button
			type={type}
			disabled={disabled}
			title={title}
			onClick={onClick}
			className={`zine-btn ${variantClass} ${sizeClass}`}
		>
			{children}
		</button>
	);
}

export function ZineStamp({ label, tone = "neutral" }: { label: string; tone?: ZineTone }) {
	return (
		<span className="zine-stamp shrink-0 whitespace-nowrap" style={STAMP_STYLE[tone]}>
			{label}
		</span>
	);
}

export function ZineTicket({ label }: { label: string }) {
	return <span className="zine-ticket">{label}</span>;
}

export function ZineProgress({
	percent,
	labelLeft,
	labelRight,
}: {
	percent: number;
	labelLeft?: string;
	labelRight?: string;
}) {
	const clamped = Math.max(0, Math.min(100, Math.round(percent)));
	return (
		<div className="space-y-1">
			{(labelLeft || labelRight) && (
				<div className="flex items-center justify-between text-[11px] font-semibold">
					<span>{labelLeft}</span>
					<span className="zine-metric-num">{labelRight ?? `${clamped}%`}</span>
				</div>
			)}
			<div className="zine-progress-track h-2 w-full">
				<div className="zine-progress-fill h-full" style={{ width: `${clamped}%` }} />
			</div>
		</div>
	);
}
