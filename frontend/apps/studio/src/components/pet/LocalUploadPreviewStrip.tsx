import { type PetItemCategory, isVideoFrameMime } from "@muxiaokui/shared";
import { useEffect, useRef, useState } from "react";
import { formatFileSize } from "../../utils/format";
import { CHECKERBOARD_BG_STYLE } from "../StudioPickerModal";
import { ZineStamp } from "../ZineUI";

export type AssetSpecKind = "pose_override" | "prop_overlay" | PetItemCategory;

export interface AssetSpecRule {
	title: string;
	recommendedPx: number;
	canvasLabel: string;
	formats: string;
	tips: string;
}

export const ASSET_SPEC_RULES: Record<AssetSpecKind, AssetSpecRule> = {
	pose_override: {
		title: "整身演出制图规范",
		recommendedPx: 768,
		canvasLabel: "推荐 768×768（1:1 正方形透明底）",
		formats: "1~32 张透明 PNG/WebP/GIF 序列，或 1 个透明 VP9 WebM 循环播片",
		tips: "人物居中构图，头顶与脚底四周预留 10%~15% 透明余量防动作边缘裁切；多帧序列保持人物重心一致。",
	},
	prop_overlay: {
		title: "特效贴纸制图规范",
		recommendedPx: 384,
		canvasLabel: "推荐 384×384（1:1 正方形透明底）",
		formats: "1~32 张透明 PNG/WebP/GIF，或 1 个透明 WebM",
		tips: "贴纸图案居中并去除四周白边杂色；默认可搭配上下轻飘、绕头转圈或弹跳动效使用。",
	},
	headwear: {
		title: "头饰物品制图规范",
		recommendedPx: 512,
		canvasLabel: "推荐 512×512（1:1 正方形透明底）",
		formats: "1~32 张透明 PNG/WebP/GIF（不支持视频）",
		tips: "帽檐/发箍贴合线建议落在画布中下方，上传后可在下方滑块实时微调头顶贴合与倾斜角度。",
	},
	food: {
		title: "食物物品制图规范",
		recommendedPx: 512,
		canvasLabel: "推荐 512×512（1:1 正方形透明底）",
		formats: "1~32 张透明 PNG/WebP/GIF（不支持视频）",
		tips: "主体饱满居中、轮廓清晰，兼顾物品栏缩略展示与拖拽喂食时的跟手观感。",
	},
	toy: {
		title: "玩具物品制图规范",
		recommendedPx: 512,
		canvasLabel: "推荐 512×512（1:1 正方形透明底）",
		formats: "1~32 张透明 PNG/WebP/GIF（不支持视频）",
		tips: "主体居中留出适当边距，可在「交互规则」绑定连点加速、限时演出或跨屏追逐等持续互动玩法。",
	},
	custom: {
		title: "自定义物品制图规范",
		recommendedPx: 512,
		canvasLabel: "推荐 512×512（1:1 正方形透明底）",
		formats: "1~32 张透明 PNG/WebP/GIF（不支持视频）",
		tips: "保持透明背景与居中构图，可通过物品分类或指定物品供交互规则精准匹配。",
	},
};

export function getRecommendedAssetPx(kind: AssetSpecKind): number {
	return (ASSET_SPEC_RULES[kind] ?? ASSET_SPEC_RULES.custom).recommendedPx;
}

export function AssetSpecGuideCard({ kind }: { kind: AssetSpecKind }) {
	const spec = ASSET_SPEC_RULES[kind] ?? ASSET_SPEC_RULES.custom;
	return (
		<div
			className="space-y-1 rounded-xl border border-dashed px-3 py-2 text-[11px]"
			style={{
				borderColor: "color-mix(in srgb, var(--color-primary), transparent 45%)",
				background: "color-mix(in srgb, var(--color-periwinkle-100), var(--theme-field-bg) 72%)",
			}}
		>
			<div className="flex flex-wrap items-center justify-between gap-1.5">
				<span className="font-extrabold">{spec.title}</span>
				<ZineStamp label={spec.canvasLabel} tone="info" />
			</div>
			<div style={{ color: "var(--zine-paper-fg-2)" }}>
				<div>格式：{spec.formats}</div>
				<div>构图建议：{spec.tips}</div>
			</div>
		</div>
	);
}

interface LocalPreviewItem {
	key: string;
	file: File;
	objectUrl: string;
	isVideo: boolean;
	width: number | null;
	height: number | null;
	loadError?: boolean;
}

export function LocalUploadPreviewStrip({
	files,
	recommendedPx,
}: {
	files: readonly File[];
	recommendedPx?: number;
}) {
	const [entries, setEntries] = useState<LocalPreviewItem[]>([]);
	const revokersRef = useRef<string[]>([]);

	useEffect(() => {
		for (const url of revokersRef.current) {
			URL.revokeObjectURL(url);
		}
		revokersRef.current = [];
		if (files.length === 0) {
			setEntries([]);
			return;
		}
		let cancelled = false;
		const createdUrls: string[] = [];
		const initial: LocalPreviewItem[] = files.map((file, idx) => {
			const url = URL.createObjectURL(file);
			createdUrls.push(url);
			return {
				key: `${idx}:${file.name}:${file.size}:${file.lastModified}`,
				file,
				objectUrl: url,
				isVideo: isVideoFrameMime(file.type, file.name),
				width: null,
				height: null,
			};
		});
		revokersRef.current = createdUrls;
		setEntries(initial);

		const images: HTMLImageElement[] = [];
		for (const item of initial) {
			if (item.isVideo) {
				continue;
			}
			const img = new Image();
			img.onload = () => {
				if (cancelled) return;
				setEntries((prev) =>
					prev.map((e) =>
						e.key === item.key ? { ...e, width: img.naturalWidth, height: img.naturalHeight } : e,
					),
				);
			};
			img.onerror = () => {
				if (cancelled) return;
				setEntries((prev) => prev.map((e) => (e.key === item.key ? { ...e, loadError: true } : e)));
			};
			img.src = item.objectUrl;
			images.push(img);
		}

		return () => {
			cancelled = true;
			for (const img of images) {
				img.onload = null;
				img.onerror = null;
			}
			for (const url of createdUrls) {
				URL.revokeObjectURL(url);
			}
			revokersRef.current = [];
		};
	}, [files]);

	if (entries.length === 0) {
		return null;
	}

	return (
		<div className="mt-2 flex gap-2 overflow-x-auto pb-1 text-left">
			{entries.map((entry, idx) => {
				const nonSquare =
					entry.width != null &&
					entry.height != null &&
					entry.width > 0 &&
					entry.height > 0 &&
					Math.abs(entry.width - entry.height) / Math.max(entry.width, entry.height) > 0.15;
				const tooSmall =
					entry.width != null &&
					entry.height != null &&
					recommendedPx != null &&
					Math.max(entry.width, entry.height) < Math.max(128, Math.round(recommendedPx / 2));
				const warningLabels = [tooSmall ? "偏小" : null, nonSquare ? "非1:1" : null].filter(
					(v): v is string => v !== null,
				);

				return (
					<div
						key={entry.key}
						className="flex w-24 shrink-0 flex-col gap-1 rounded-lg border border-current/20 bg-white/80 p-1"
					>
						<div
							className="relative flex h-16 w-full items-center justify-center overflow-hidden rounded"
							style={CHECKERBOARD_BG_STYLE}
						>
							{entry.loadError ? (
								<span className="text-[9px] font-bold text-rose-600">无法预览</span>
							) : entry.isVideo ? (
								<video
									src={entry.objectUrl}
									muted
									loop
									autoPlay
									playsInline
									onLoadedMetadata={(ev) => {
										const v = ev.currentTarget;
										if (v.videoWidth > 0 && v.videoHeight > 0) {
											setEntries((prev) =>
												prev.map((e) =>
													e.key === entry.key
														? { ...e, width: v.videoWidth, height: v.videoHeight }
														: e,
												),
											);
										}
									}}
									onError={() => {
										setEntries((prev) =>
											prev.map((e) => (e.key === entry.key ? { ...e, loadError: true } : e)),
										);
									}}
									className="max-h-full max-w-full object-contain"
								/>
							) : (
								<img
									src={entry.objectUrl}
									alt={entry.file.name}
									className="max-h-full max-w-full object-contain"
								/>
							)}
							<span className="absolute left-0.5 top-0.5 rounded bg-black/65 px-1 font-mono text-[9px] font-bold text-white">
								#{String(idx + 1).padStart(2, "0")}
							</span>
						</div>
						<div className="truncate font-mono text-[9px] font-bold" title={entry.file.name}>
							{entry.file.name}
						</div>
						<div className="flex items-center justify-between font-mono text-[9px] opacity-75">
							<span>
								{entry.loadError
									? "读取失败"
									: entry.width != null && entry.height != null
										? `${entry.width}×${entry.height}`
										: "..."}
							</span>
							<span>{formatFileSize(entry.file.size)}</span>
						</div>
						{warningLabels.length > 0 && (
							<div
								className="rounded px-1 py-0.5 text-[9px] font-bold"
								style={{
									background: "var(--color-warning-light)",
									color: "var(--color-warning-text)",
								}}
							>
								{warningLabels.join(" · ")}
							</div>
						)}
					</div>
				);
			})}
		</div>
	);
}
