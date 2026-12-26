import { type PetAssetFrameView, isVideoFrameMime } from "@muxiaokui/shared";
import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { formatFileSize } from "../../utils/format";
import { CHECKERBOARD_BG_STYLE, getStudioColorMode, trapDialogTabKey } from "../StudioPickerModal";
import { ZineButton, ZineTicket } from "../ZineUI";
import {
	ASSET_SPEC_RULES,
	AssetSpecGuideCard,
	type AssetSpecKind,
	LocalUploadPreviewStrip,
	getRecommendedAssetPx,
} from "./LocalUploadPreviewStrip";

export {
	AssetSpecGuideCard,
	type AssetSpecKind,
	CHECKERBOARD_BG_STYLE,
	LocalUploadPreviewStrip,
	getRecommendedAssetPx,
};

function formatFrameExtLabel(frame: Pick<PetAssetFrameView, "mimeType" | "filename">): string {
	const lower = frame.filename.toLowerCase();
	if (isVideoFrameMime(frame.mimeType, frame.filename)) {
		return "WebM";
	}
	if (lower.endsWith(".webp") || frame.mimeType === "image/webp") {
		return "WebP";
	}
	if (lower.endsWith(".gif") || frame.mimeType === "image/gif") {
		return "GIF";
	}
	return "PNG";
}

function sanitizeDownloadFilename(raw: string): string {
	const cleaned = raw.replace(/[^a-zA-Z0-9._\u4e00-\u9fa5-]/g, "_").replace(/^_+/, "");
	return cleaned || "asset.png";
}

export async function downloadAssetFrame(url: string, suggestedFilename: string): Promise<void> {
	const res = await fetch(url, { credentials: "same-origin" });
	if (!res.ok) {
		throw new Error(`下载原图失败（HTTP ${res.status}）`);
	}
	const blob = await res.blob();
	const objUrl = URL.createObjectURL(blob);
	const anchor = document.createElement("a");
	anchor.href = objUrl;
	anchor.download = sanitizeDownloadFilename(suggestedFilename);
	document.body.appendChild(anchor);
	anchor.click();
	anchor.remove();
	window.setTimeout(() => {
		URL.revokeObjectURL(objUrl);
	}, 60_000);
}

export interface AssetFramesStripProps {
	assetId: string;
	assetName: string;
	frames: readonly PetAssetFrameView[];
	specKind: AssetSpecKind;
	onFeedback?: (fb: { ok: boolean; text: string }) => void;
}

export function AssetFramesStrip({
	assetId,
	assetName,
	frames,
	specKind,
	onFeedback,
}: AssetFramesStripProps) {
	const [lightboxIndex, setLightboxIndex] = useState<number | null>(null);
	const [actualSizeMode, setActualSizeMode] = useState(false);
	const [downloadingKey, setDownloadingKey] = useState<string | null>(null);
	const [probedVideoDims, setProbedVideoDims] = useState<Record<string, { w: number; h: number }>>(
		{},
	);
	const lightboxCardRef = useRef<HTMLDivElement | null>(null);

	const [prevAssetId, setPrevAssetId] = useState(assetId);
	if (prevAssetId !== assetId) {
		setPrevAssetId(assetId);
		setLightboxIndex(null);
		setActualSizeMode(false);
		setProbedVideoDims({});
	}
	if (lightboxIndex !== null && (lightboxIndex < 0 || lightboxIndex >= frames.length)) {
		setLightboxIndex(null);
	}

	const activeLightboxFrame =
		lightboxIndex !== null && lightboxIndex >= 0 && lightboxIndex < frames.length
			? frames[lightboxIndex]
			: null;
	const lightboxOpen = activeLightboxFrame !== null;

	useEffect(() => {
		if (!lightboxOpen) {
			return;
		}
		const prevFocused =
			document.activeElement instanceof HTMLElement ? document.activeElement : null;
		const prevOverflow = document.body.style.overflow;
		document.body.style.overflow = "hidden";
		window.requestAnimationFrame(() => {
			lightboxCardRef.current?.focus();
		});
		const handleKeyDown = (ev: KeyboardEvent) => {
			if (ev.key === "Escape") {
				ev.preventDefault();
				setLightboxIndex(null);
			} else if (ev.key === "Tab") {
				trapDialogTabKey(ev, lightboxCardRef.current);
			} else if (ev.key === "ArrowLeft" && frames.length > 1) {
				ev.preventDefault();
				setLightboxIndex((prev) =>
					prev === null ? null : (prev - 1 + frames.length) % frames.length,
				);
			} else if (ev.key === "ArrowRight" && frames.length > 1) {
				ev.preventDefault();
				setLightboxIndex((prev) => (prev === null ? null : (prev + 1) % frames.length));
			}
		};
		window.addEventListener("keydown", handleKeyDown);
		return () => {
			document.body.style.overflow = prevOverflow;
			window.removeEventListener("keydown", handleKeyDown);
			prevFocused?.focus();
		};
	}, [lightboxOpen, frames.length]);

	const spec = ASSET_SPEC_RULES[specKind] ?? ASSET_SPEC_RULES.custom;

	async function handleDownloadFrame(idx: number) {
		const frame = frames[idx];
		if (!frame || downloadingKey !== null) return;
		const key = `${assetId}:${frame.url}`;
		setDownloadingKey(key);
		try {
			const suggested = `${assetId}_${frame.filename}`;
			await downloadAssetFrame(frame.url, suggested);
			onFeedback?.({ ok: true, text: `已下载参考原图「${suggested}」` });
		} catch (err) {
			onFeedback?.({
				ok: false,
				text: err instanceof Error ? err.message : "下载原图失败",
			});
		} finally {
			setDownloadingKey((prev) => (prev === key ? null : prev));
		}
	}

	function resolveFrameDimensionLabel(frame: PetAssetFrameView): string {
		if (frame.width > 0 && frame.height > 0) {
			return `${frame.width}×${frame.height}`;
		}
		const probed = probedVideoDims[frame.url];
		if (probed && probed.w > 0 && probed.h > 0) {
			return `${probed.w}×${probed.h}`;
		}
		return isVideoFrameMime(frame.mimeType, frame.filename) ? "透明播片" : "未知尺寸";
	}

	const firstFrameKey = frames[0] ? `${assetId}:${frames[0].url}` : null;
	const lightboxFrameKey = activeLightboxFrame ? `${assetId}:${activeLightboxFrame.url}` : null;
	const colorMode = getStudioColorMode();

	return (
		<div
			className="space-y-2 rounded-xl border p-2.5"
			style={{
				borderColor: "color-mix(in srgb, var(--zine-ink-border), transparent 72%)",
				background: "color-mix(in srgb, var(--color-cream-150), var(--theme-field-bg) 55%)",
			}}
		>
			<div className="flex flex-wrap items-center justify-between gap-2">
				<div className="flex flex-wrap items-center gap-1.5">
					<span className="text-[11px] font-extrabold">原始素材帧（{frames.length}）</span>
					<ZineTicket label={spec.canvasLabel} />
				</div>
				{frames.length > 0 && (
					<ZineButton
						variant="default"
						size="sm"
						disabled={downloadingKey !== null}
						onClick={() => void handleDownloadFrame(0)}
						title="下载第 1 帧原始素材作为制图/AI 生成参考底板"
					>
						{downloadingKey === firstFrameKey ? "下载中..." : "下载参考原图"}
					</ZineButton>
				)}
			</div>

			{frames.length === 0 ? (
				<div className="text-[11px] opacity-70">当前素材暂无可用帧图，请点击上方「替换」上传。</div>
			) : (
				<div className="flex gap-2 overflow-x-auto pb-1">
					{frames.map((frame, idx) => {
						const isVideo = isVideoFrameMime(frame.mimeType, frame.filename);
						const dimLabel = resolveFrameDimensionLabel(frame);
						return (
							<div
								key={`${frame.filename}-${idx}`}
								className="flex w-28 shrink-0 flex-col gap-1 rounded-lg border border-current/15 bg-white/75 p-1.5"
							>
								<button
									type="button"
									onClick={() => {
										setActualSizeMode(false);
										setLightboxIndex(idx);
									}}
									title="点击放大查看透明底原图"
									className="relative flex h-20 w-full items-center justify-center overflow-hidden rounded-md border border-current/15 transition hover:border-amber-500"
									style={CHECKERBOARD_BG_STYLE}
								>
									{isVideo ? (
										<video
											src={frame.url}
											muted
											loop
											autoPlay
											playsInline
											onLoadedMetadata={(ev) => {
												const v = ev.currentTarget;
												if (v.videoWidth > 0 && v.videoHeight > 0) {
													setProbedVideoDims((prev) =>
														prev[frame.url]?.w === v.videoWidth &&
														prev[frame.url]?.h === v.videoHeight
															? prev
															: {
																	...prev,
																	[frame.url]: { w: v.videoWidth, h: v.videoHeight },
																},
													);
												}
											}}
											className="max-h-full max-w-full object-contain"
										/>
									) : (
										<img
											src={frame.url}
											alt={`${assetName} #${idx + 1}`}
											className="max-h-full max-w-full object-contain"
										/>
									)}
									<span className="absolute left-1 top-1 rounded bg-black/65 px-1 py-0.5 font-mono text-[9px] font-bold text-white">
										#{String(idx + 1).padStart(2, "0")}
									</span>
								</button>

								<div className="space-y-0.5 text-[10px]">
									<div className="flex items-center justify-between gap-1 font-mono font-bold">
										<span className="truncate">{dimLabel}</span>
										<span className="opacity-70">{formatFrameExtLabel(frame)}</span>
									</div>
									<div className="flex items-center justify-between gap-1">
										<span className="truncate opacity-70">{formatFileSize(frame.sizeBytes)}</span>
										<button
											type="button"
											disabled={downloadingKey !== null}
											onClick={() => void handleDownloadFrame(idx)}
											className="shrink-0 font-bold text-amber-700 hover:underline disabled:opacity-50"
											title={`下载 ${frame.filename}`}
										>
											{downloadingKey === `${assetId}:${frame.url}` ? "..." : "下载"}
										</button>
									</div>
								</div>
							</div>
						);
					})}
				</div>
			)}

			{activeLightboxFrame &&
				lightboxIndex !== null &&
				typeof document !== "undefined" &&
				createPortal(
					<dialog
						open
						data-theme="zine"
						data-color-mode={colorMode}
						data-expressiveness="playful"
						aria-modal="true"
						aria-label={`原图预览：${assetName}`}
						className="fixed inset-0 z-[120] m-0 flex h-full w-full max-h-none max-w-none items-center justify-center border-0 bg-black/60 p-4 text-inherit"
						onMouseDown={(ev) => {
							if (ev.target === ev.currentTarget) {
								setLightboxIndex(null);
							}
						}}
					>
						<div
							ref={lightboxCardRef}
							tabIndex={-1}
							className="zine-paper-card flex max-h-[90vh] w-full max-w-[780px] flex-col overflow-hidden text-xs outline-none [color-scheme:light]"
						>
							<div className="zine-dashed-bottom flex flex-wrap items-center justify-between gap-2 px-4 py-2.5">
								<div className="min-w-0 flex-1">
									<div className="flex flex-wrap items-center gap-1.5">
										<span className="truncate text-sm font-extrabold">
											{assetName} · 第 {lightboxIndex + 1}/{frames.length} 帧
										</span>
										<ZineTicket label={resolveFrameDimensionLabel(activeLightboxFrame)} />
										<ZineTicket label={formatFrameExtLabel(activeLightboxFrame)} />
										<ZineTicket label={formatFileSize(activeLightboxFrame.sizeBytes)} />
									</div>
									<div className="mt-0.5 truncate font-mono text-[10px] opacity-70">
										{activeLightboxFrame.filename}
									</div>
								</div>
								<div className="flex shrink-0 items-center gap-1.5">
									<ZineButton
										variant="default"
										size="sm"
										onClick={() => setActualSizeMode((v) => !v)}
									>
										{actualSizeMode ? "适应画框" : "1:1 原始像素"}
									</ZineButton>
									<ZineButton
										variant="primary"
										size="sm"
										disabled={downloadingKey !== null}
										onClick={() => void handleDownloadFrame(lightboxIndex)}
									>
										{downloadingKey === lightboxFrameKey ? "下载中..." : "下载此帧原图"}
									</ZineButton>
									<button
										type="button"
										aria-label="关闭大图预览"
										onClick={() => setLightboxIndex(null)}
										className="flex h-7 w-7 items-center justify-center rounded-lg border border-current/20 text-sm font-bold opacity-75 hover:opacity-100"
									>
										×
									</button>
								</div>
							</div>

							<div
								className="flex min-h-[340px] flex-1 overflow-auto p-4"
								style={CHECKERBOARD_BG_STYLE}
							>
								{isVideoFrameMime(activeLightboxFrame.mimeType, activeLightboxFrame.filename) ? (
									<video
										src={activeLightboxFrame.url}
										controls
										autoPlay
										loop
										muted
										playsInline
										className={
											actualSizeMode
												? "m-auto max-w-none shrink-0"
												: "m-auto max-h-[62vh] max-w-full object-contain"
										}
									/>
								) : (
									<img
										src={activeLightboxFrame.url}
										alt={`${assetName} #${lightboxIndex + 1}`}
										className={
											actualSizeMode
												? "m-auto max-w-none shrink-0"
												: "m-auto max-h-[62vh] max-w-full object-contain"
										}
									/>
								)}
							</div>

							{frames.length > 1 && (
								<div className="zine-dashed-top flex items-center justify-between px-4 py-2">
									<ZineButton
										variant="default"
										size="sm"
										onClick={() =>
											setLightboxIndex((prev) =>
												prev === null ? 0 : (prev - 1 + frames.length) % frames.length,
											)
										}
									>
										← 上一帧
									</ZineButton>
									<span className="font-mono text-[11px] font-bold">
										{lightboxIndex + 1} / {frames.length}
									</span>
									<ZineButton
										variant="default"
										size="sm"
										onClick={() =>
											setLightboxIndex((prev) => (prev === null ? 0 : (prev + 1) % frames.length))
										}
									>
										下一帧 →
									</ZineButton>
								</div>
							)}
						</div>
					</dialog>,
					document.body,
				)}
		</div>
	);
}
