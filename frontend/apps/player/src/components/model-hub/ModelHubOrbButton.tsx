import type { CapabilityKind } from "./modelHubTypes";

export function CapabilityIcon({ kind }: { kind: CapabilityKind }) {
	switch (kind) {
		case "brain":
			return (
				<svg
					width="14"
					height="14"
					viewBox="0 0 24 24"
					fill="none"
					stroke="currentColor"
					strokeWidth="1.8"
					aria-hidden="true"
				>
					<path d="M12 4.5a2.5 2.5 0 0 0-4.96-.46 2.5 2.5 0 0 0-1.98 3 2.5 2.5 0 0 0-1.32 4.24 3 3 0 0 0 .34 5.58 2.5 2.5 0 0 0 2.96 3.08A2.5 2.5 0 0 0 12 19.5V4.5Z" />
					<path d="M12 4.5a2.5 2.5 0 0 1 4.96-.46 2.5 2.5 0 0 1 1.98 3 2.5 2.5 0 0 1 1.32 4.24 3 3 0 0 1-.34 5.58 2.5 2.5 0 0 1-2.96 3.08A2.5 2.5 0 0 1 12 19.5V4.5Z" />
				</svg>
			);
		case "stt":
			return (
				<svg
					width="14"
					height="14"
					viewBox="0 0 24 24"
					fill="none"
					stroke="currentColor"
					strokeWidth="1.8"
					aria-hidden="true"
				>
					<rect x="9" y="3" width="6" height="11" rx="3" />
					<path d="M5 11a7 7 0 0 0 14 0M12 18v3" />
				</svg>
			);
		case "tts":
			return (
				<svg
					width="14"
					height="14"
					viewBox="0 0 24 24"
					fill="none"
					stroke="currentColor"
					strokeWidth="1.8"
					aria-hidden="true"
				>
					<path d="M11 5 6 9H3v6h3l5 4V5Z" />
					<path d="M15.5 8.5a5 5 0 0 1 0 7" />
					<path d="M18.5 5.5a9 9 0 0 1 0 13" />
				</svg>
			);
		case "env":
			return (
				<svg
					width="14"
					height="14"
					viewBox="0 0 24 24"
					fill="none"
					stroke="currentColor"
					strokeWidth="1.8"
					strokeLinecap="round"
					strokeLinejoin="round"
					aria-hidden="true"
				>
					<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V7Z" />
				</svg>
			);
	}
}

export function ModelHubOrbButton({
	anchorBtnRef,
	panelOpen,
	orbSizePx,
	anyFeatureEnabled,
	brainConfigured,
	onToggle,
}: {
	anchorBtnRef: React.RefObject<HTMLButtonElement | null>;
	panelOpen: boolean;
	orbSizePx: number;
	anyFeatureEnabled: boolean;
	brainConfigured: boolean;
	onToggle: () => void;
}) {
	return (
		<button
			ref={anchorBtnRef}
			type="button"
			aria-label="模型与环境配置"
			aria-expanded={panelOpen}
			title={panelOpen ? "收起模型与环境配置" : "模型与环境配置"}
			onClick={onToggle}
			style={{ width: `${orbSizePx}px`, height: `${orbSizePx}px` }}
			className={`glass-orb relative flex items-center justify-center rounded-full text-[#5a3e2b] transition ${
				panelOpen ? "glass-orb-active text-[#3e291c]" : ""
			}`}
		>
			<svg
				width={orbSizePx <= 28 ? 12 : orbSizePx <= 32 ? 14 : 16}
				height={orbSizePx <= 28 ? 12 : orbSizePx <= 32 ? 14 : 16}
				viewBox="0 0 24 24"
				fill="none"
				stroke="currentColor"
				strokeWidth="1.75"
				aria-hidden="true"
				className={`transition-transform duration-300 ${panelOpen ? "rotate-45" : ""}`}
			>
				<rect x="4" y="4" width="6.5" height="6.5" rx="2" />
				<rect x="13.5" y="4" width="6.5" height="6.5" rx="2" />
				<rect x="4" y="13.5" width="6.5" height="6.5" rx="2" />
				<rect x="13.5" y="13.5" width="6.5" height="6.5" rx="2" />
			</svg>
			<span
				aria-hidden="true"
				className={`absolute right-0.5 top-0.5 h-2 w-2 rounded-full ring-2 ring-[#fff8ea] ${
					!anyFeatureEnabled
						? "bg-[#9e8672]"
						: brainConfigured
							? "bg-[#3e9e7a]"
							: "animate-pulse bg-[#e9a93b]"
				}`}
			/>
		</button>
	);
}
