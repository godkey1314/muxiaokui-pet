import { type Live2DModelLabels, type PetAnimationView, isVideoFrameMime } from "@muxiaokui/shared";
import { useEffect, useMemo, useState } from "react";
import { formatFileSize } from "../../utils/format";
import {
	CHECKERBOARD_BG_STYLE,
	type StudioPickerGroupTab,
	StudioPickerModal,
} from "../StudioPickerModal";
import { ZineButton, ZineStamp, ZineTicket } from "../ZineUI";
import { ItemPickerModal, type ItemPickerModalProps } from "./ItemPickerModal";
import { formatLive2DPerformanceSummary } from "./Live2DPerformanceForm";
import {
	EmptyPreviewHint,
	FrameSequencePreviewBox,
	MultiMissingRefBanner,
} from "./PetPickerPrimitives";
import { VoicePackPickerModal, type VoicePackPickerModalProps } from "./VoicePackPickerModal";

export {
	ItemPickerModal,
	type ItemPickerModalProps,
	VoicePackPickerModal,
	type VoicePackPickerModalProps,
};

const getAnimationId = (a: PetAnimationView) => a.id;
const getAnimationLabel = (a: PetAnimationView) => a.name;

export interface AnimationPickerModalProps {
	open: boolean;
	title: string;
	subtitle?: string;
	mode: "single" | "multi";
	animations: readonly PetAnimationView[];
	modelLabels?: Live2DModelLabels | null;
	selectedId?: string | null;
	selectedIds?: readonly string[];
	maxSelect?: number;
	onSelectSingle?: (id: string | null) => void;
	onSelectMulti?: (ids: string[]) => void;
	onClose: () => void;
}

export function AnimationPickerModal({
	open,
	title,
	subtitle,
	mode,
	animations,
	modelLabels,
	selectedId = null,
	selectedIds = [],
	maxSelect,
	onSelectSingle,
	onSelectMulti,
	onClose,
}: AnimationPickerModalProps) {
	const [activeGroupId, setActiveGroupId] = useState("all");
	const [searchQuery, setSearchQuery] = useState("");

	useEffect(() => {
		if (open) {
			setActiveGroupId("all");
			setSearchQuery("");
		}
	}, [open]);

	const hasMultipleKinds = useMemo(
		() => new Set(animations.map((a) => a.kind)).size > 1,
		[animations],
	);

	const groupTabs = useMemo<StudioPickerGroupTab[]>(() => {
		if (hasMultipleKinds) {
			const kindTabs: StudioPickerGroupTab[] = [
				{
					id: "live2d_performance",
					label: "Live2D 演出",
					count: animations.filter((a) => a.kind === "live2d_performance").length,
				},
				{
					id: "pose_override",
					label: "2D 整身演出",
					count: animations.filter((a) => a.kind === "pose_override").length,
				},
				{
					id: "prop_overlay",
					label: "特效贴纸",
					count: animations.filter((a) => a.kind === "prop_overlay").length,
				},
			].filter((tab) => tab.count > 0);
			return [{ id: "all", label: "全部", count: animations.length }, ...kindTabs];
		}
		return [
			{ id: "all", label: "全部", count: animations.length },
			{ id: "builtin", label: "内置", count: animations.filter((a) => a.builtin).length },
			{ id: "custom", label: "自定义", count: animations.filter((a) => !a.builtin).length },
		];
	}, [animations, hasMultipleKinds]);

	const filtered = useMemo(() => {
		const q = searchQuery.trim().toLowerCase();
		return animations.filter((a) => {
			const inGrp =
				activeGroupId === "all" ||
				(hasMultipleKinds
					? a.kind === activeGroupId
					: activeGroupId === "builtin"
						? a.builtin
						: !a.builtin);
			return (
				inGrp &&
				(!q ||
					a.name.toLowerCase().includes(q) ||
					a.id.toLowerCase().includes(q) ||
					a.description.toLowerCase().includes(q))
			);
		});
	}, [animations, activeGroupId, hasMultipleKinds, searchQuery]);

	const animationIdSet = useMemo(() => new Set(animations.map((a) => a.id)), [animations]);

	return (
		<StudioPickerModal<PetAnimationView>
			open={open}
			title={title}
			subtitle={subtitle ?? "上方筛选分组，左侧选条目，右侧直接预览动态效果与原始帧"}
			mode={mode}
			items={filtered}
			getItemId={getAnimationId}
			getItemLabel={getAnimationLabel}
			selectedId={selectedId}
			selectedIds={selectedIds}
			maxSelect={maxSelect}
			groups={groupTabs}
			activeGroupId={activeGroupId}
			onGroupChange={setActiveGroupId}
			searchQuery={searchQuery}
			onSearchChange={setSearchQuery}
			searchPlaceholder="搜索演出名称或说明..."
			emptyText="暂无符合条件的演出素材"
			renderMissingBanner={({ draftIds, removeDraftIds }) => {
				const missing = draftIds.filter((id) => !animationIdSet.has(id));
				if (missing.length === 0) {
					return null;
				}
				return (
					<MultiMissingRefBanner
						missingIds={missing}
						entityLabel="演出"
						onRemove={removeDraftIds}
					/>
				);
			}}
			footerSummary={(draftIds) => {
				if (draftIds.length === 0) {
					return "未选择演出素材";
				}
				const names = draftIds.map((id) => animations.find((a) => a.id === id)?.name ?? id);
				return (
					<span>
						已选：<strong>{names.join("、")}</strong>
					</span>
				);
			}}
			renderListItem={(anim) => {
				const isLive2D = anim.kind === "live2d_performance";
				const first = anim.frames[0];
				const isVideo = Boolean(first && isVideoFrameMime(first.mimeType, first.filename));
				return (
					<div className="flex items-center gap-2">
						<div
							className="flex h-10 w-10 shrink-0 items-center justify-center overflow-hidden rounded-lg border border-current/15"
							style={isLive2D ? undefined : CHECKERBOARD_BG_STYLE}
						>
							{isLive2D ? (
								<span className="rounded bg-amber-400/25 px-1.5 py-0.5 font-mono text-[10px] font-extrabold text-amber-800">
									L2D
								</span>
							) : first ? (
								isVideo ? (
									<video
										src={first.url}
										muted
										playsInline
										preload="metadata"
										className="max-h-full max-w-full object-contain"
									/>
								) : (
									<img
										src={first.url}
										alt={anim.name}
										className="max-h-full max-w-full object-contain"
									/>
								)
							) : (
								<span className="text-[9px] opacity-60">缺图</span>
							)}
						</div>
						<div className="min-w-0 flex-1">
							<div className="truncate font-extrabold">{anim.name}</div>
							<div className="mt-0.5 flex flex-wrap items-center gap-1 text-[10px] opacity-75">
								<span>
									{isLive2D
										? formatLive2DPerformanceSummary(anim, modelLabels)
										: isVideo
											? "透明 WebM"
											: `${anim.frameCount} 帧 · ${anim.fps} FPS`}
								</span>
								{!anim.builtin && <span>· 自定义</span>}
							</div>
						</div>
					</div>
				);
			}}
			renderPreview={(anim, { isSelected, onToggleSelect }) => {
				if (!anim) {
					return <EmptyPreviewHint text="请在左侧选择一个演出素材查看动态预览" />;
				}
				const first = anim.frames[0];
				const totalBytes = anim.frames.reduce((acc, f) => acc + (f.sizeBytes || 0), 0);
				return (
					<div className="flex flex-1 flex-col gap-3">
						<div className="flex flex-wrap items-center justify-between gap-2">
							<div className="min-w-0 flex-1">
								<div className="truncate text-sm font-extrabold">{anim.name}</div>
								{anim.description && (
									<div className="mt-0.5 text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
										{anim.description}
									</div>
								)}
							</div>
							{mode === "multi" && (
								<ZineButton
									variant={isSelected ? "danger" : "primary"}
									size="sm"
									onClick={onToggleSelect}
								>
									{isSelected ? "取消勾选" : "+ 勾选此特效"}
								</ZineButton>
							)}
						</div>

						{anim.kind === "live2d_performance" ? (
							<div className="flex flex-col items-center justify-center gap-2 rounded-xl border border-dashed border-amber-500/40 bg-amber-400/10 p-6 text-center text-xs">
								<span className="rounded-md bg-amber-400/25 px-2.5 py-1 font-mono text-xs font-extrabold text-amber-800">
									Live2D 演出 · 纯参数配置
								</span>
								<div className="font-semibold opacity-85">
									{formatLive2DPerformanceSummary(anim, modelLabels)}
								</div>
							</div>
						) : (
							<FrameSequencePreviewBox frames={anim.frames} fps={anim.fps} alt={anim.name} />
						)}

						<div className="flex flex-wrap gap-1.5">
							<ZineStamp
								label={
									anim.kind === "live2d_performance"
										? "Live2D 演出"
										: anim.kind === "pose_override"
											? "2D 整身演出"
											: "特效贴纸"
								}
								tone={anim.kind === "prop_overlay" ? "info" : "primary"}
							/>
							{anim.kind !== "live2d_performance" &&
								first &&
								first.width > 0 &&
								first.height > 0 && <ZineTicket label={`${first.width}×${first.height}`} />}
							{anim.kind !== "live2d_performance" && (
								<>
									<ZineTicket label={`${anim.frameCount} 帧 · ${anim.fps} FPS`} />
									<ZineTicket label={anim.loop ? "循环播放" : "单次播放"} />
									<ZineTicket label={formatFileSize(totalBytes)} />
								</>
							)}
						</div>

						{anim.frames.length > 1 && (
							<div className="space-y-1">
								<div className="text-[11px] font-bold opacity-80">全部原始帧一览</div>
								<div className="flex gap-1.5 overflow-x-auto pb-1">
									{anim.frames.map((frame, idx) => (
										<div
											key={`${frame.filename}-${idx}`}
											className="flex h-14 w-14 shrink-0 items-center justify-center overflow-hidden rounded-lg border border-current/15"
											style={CHECKERBOARD_BG_STYLE}
											title={`#${idx + 1} ${frame.filename}`}
										>
											<img
												src={frame.url}
												alt={`${anim.name} #${idx + 1}`}
												className="max-h-full max-w-full object-contain"
											/>
										</div>
									))}
								</div>
							</div>
						)}
					</div>
				);
			}}
			onConfirmSingle={onSelectSingle}
			onConfirmMulti={onSelectMulti}
			onClose={onClose}
		/>
	);
}
