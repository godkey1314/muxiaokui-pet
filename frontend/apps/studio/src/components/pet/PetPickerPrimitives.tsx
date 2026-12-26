import { isVideoFrameMime } from "@muxiaokui/shared";
import { useEffect, useState } from "react";
import { CHECKERBOARD_BG_STYLE } from "../StudioPickerModal";

export function MissingRefBanner({ text }: { text: string }) {
	return (
		<div
			className="rounded-lg px-2.5 py-1.5 text-[11px] font-bold"
			style={{
				background: "var(--color-warning-light)",
				color: "var(--color-warning-text)",
				border: "1px solid var(--color-amber-400)",
			}}
		>
			{text}
		</div>
	);
}

export function EmptyPreviewHint({ text }: { text: string }) {
	return (
		<div
			className="flex flex-1 items-center justify-center text-center text-[11px]"
			style={{ color: "var(--zine-paper-fg-2)" }}
		>
			{text}
		</div>
	);
}

export function MultiMissingRefBanner({
	missingIds,
	entityLabel,
	onRemove,
}: {
	missingIds: readonly string[];
	entityLabel: string;
	onRemove: (ids: readonly string[]) => void;
}) {
	if (missingIds.length === 0) {
		return null;
	}
	return (
		<div
			className="space-y-1.5 rounded-lg px-2.5 py-1.5 text-[11px] font-bold"
			style={{
				background: "var(--color-warning-light)",
				color: "var(--color-warning-text)",
				border: "1px solid var(--color-amber-400)",
			}}
		>
			<div className="flex flex-wrap items-center justify-between gap-2">
				<span>
					存在已从仓库移除的{entityLabel}引用（{missingIds.length} 项）：
				</span>
				<button
					type="button"
					onClick={() => onRemove(missingIds)}
					className="rounded border border-amber-600/50 bg-white/75 px-2 py-0.5 text-[10px] font-extrabold hover:bg-white"
				>
					一键清除失效引用
				</button>
			</div>
			<div className="flex flex-wrap gap-1">
				{missingIds.map((mid) => (
					<button
						key={mid}
						type="button"
						onClick={() => onRemove([mid])}
						title={`移除失效引用 ${mid}`}
						className="rounded border border-amber-600/40 bg-white/70 px-1.5 py-0.5 font-mono text-[10px] hover:bg-rose-50 hover:text-rose-700"
					>
						⚠ {mid} ×
					</button>
				))}
			</div>
		</div>
	);
}

/**
 * Animated frame player used inside the right-hand preview pane of animation/item pickers.
 */
export function FrameSequencePreviewBox({
	frames,
	fps,
	alt,
	heightClass = "h-44",
}: {
	frames: readonly { url: string; mimeType: string; filename: string }[];
	fps: number;
	alt: string;
	heightClass?: string;
}) {
	const [frameIdx, setFrameIdx] = useState(0);
	const isVideo = frames.length > 0 && isVideoFrameMime(frames[0]?.mimeType, frames[0]?.filename);
	const effectiveFps = Math.max(0.5, fps || 6);

	useEffect(() => {
		setFrameIdx(0);
		if (isVideo || frames.length <= 1) {
			return;
		}
		const intervalMs = Math.max(60, Math.round(1000 / effectiveFps));
		const timer = window.setInterval(() => {
			setFrameIdx((prev) => (prev + 1) % frames.length);
		}, intervalMs);
		return () => window.clearInterval(timer);
	}, [frames, effectiveFps, isVideo]);

	const safeIdx = frameIdx < frames.length ? frameIdx : 0;
	const activeFrame = frames[safeIdx] ?? frames[0];

	return (
		<div
			className={`relative flex ${heightClass} w-full items-center justify-center overflow-hidden rounded-xl border border-current/20 p-2`}
			style={CHECKERBOARD_BG_STYLE}
		>
			{!activeFrame ? (
				<span className="text-xs font-bold opacity-60">暂无预览图</span>
			) : isVideo ? (
				<video
					src={activeFrame.url}
					autoPlay
					loop
					muted
					playsInline
					className="max-h-full max-w-full object-contain"
				/>
			) : (
				<img src={activeFrame.url} alt={alt} className="max-h-full max-w-full object-contain" />
			)}
			{!isVideo && frames.length > 1 && (
				<span className="absolute bottom-1.5 right-1.5 rounded bg-black/65 px-1.5 py-0.5 font-mono text-[10px] font-bold text-white">
					帧 {safeIdx + 1}/{frames.length} · {effectiveFps} FPS
				</span>
			)}
		</div>
	);
}
