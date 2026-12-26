import { usePlayerRuntime } from "../runtime/playerRuntime.ts";
import { usePlayerStore } from "../store/usePlayerStore.ts";

export interface PetTopBannerProps {
	showWsExhaustedBanner: boolean;
	showBootstrapBanner: boolean;
	showRuntimeErrorBanner: boolean;
	bootstrapBannerLabel: string;
	bootstrapPercent: number;
	onRetryRuntime: (useMirror: boolean) => void;
}

export function PetTopBanner({
	showWsExhaustedBanner,
	showBootstrapBanner,
	showRuntimeErrorBanner,
	bootstrapBannerLabel,
	bootstrapPercent,
	onRetryRuntime,
}: PetTopBannerProps) {
	const runtime = usePlayerRuntime();
	const bootstrapBusy = usePlayerStore((s) => s.bootstrapBusy);
	const useMirror = usePlayerStore((s) => s.useMirror);
	const { patch } = runtime.store.getState();

	return (
		<div
			ref={runtime.dom.topBannerRef}
			className="pointer-events-auto flex max-w-full flex-wrap items-center justify-center gap-1.5"
		>
			{showWsExhaustedBanner && (
				<button
					type="button"
					onClick={() => runtime.engines.chatClient?.reconnectNow()}
					className="pet-status-pill rounded-full px-3 py-1 text-[11px] font-semibold text-[#9a4d09] transition hover:brightness-105"
				>
					对话断线 · 点击重连
				</button>
			)}
			{showBootstrapBanner && (
				<output
					aria-live="polite"
					className="pet-status-pill inline-flex items-center gap-1.5 rounded-full px-3 py-1 text-[11px] font-semibold text-[#3e291c]"
				>
					<button
						type="button"
						onClick={() =>
							patch({ contextMenu: null, interactionPanel: null, requestedRailPanel: "env" })
						}
						className="inline-flex items-center gap-1.5 text-[#3e291c]"
					>
						<span aria-hidden="true" className="h-2 w-2 animate-pulse rounded-full bg-[#3e9e7a]" />
						<span>
							{bootstrapBannerLabel} · {bootstrapPercent}%
						</span>
					</button>
				</output>
			)}
			{showRuntimeErrorBanner && (
				<output
					aria-live="polite"
					className="pet-status-pill inline-flex items-center gap-1.5 rounded-full px-3 py-1 text-[11px] font-semibold text-[#3e291c]"
				>
					<span aria-hidden="true" className="h-2 w-2 rounded-full bg-[#d94b3e]" />
					<span className="max-w-[140px] truncate">运行环境准备中断</span>
					<button
						type="button"
						disabled={bootstrapBusy}
						onClick={() => onRetryRuntime(useMirror)}
						className="pet-candy-btn pet-candy-btn-gold rounded-full px-2.5 py-0.5 text-[10px] font-bold disabled:opacity-50"
					>
						{bootstrapBusy ? "准备中" : "重试"}
					</button>
				</output>
			)}
		</div>
	);
}
