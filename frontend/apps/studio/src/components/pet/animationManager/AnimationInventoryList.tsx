import {
	type Live2DModelLabels,
	type PetAnimationKind,
	type PetAnimationView,
	isVideoFrameMime,
} from "@muxiaokui/shared";
import { ZineButton, ZineStamp, ZineTicket } from "../../ZineUI";
import { CHECKERBOARD_BG_STYLE } from "../AssetFramesInspector";
import { formatLive2DPerformanceSummary } from "../Live2DPerformanceForm";
import { KIND_LABELS, formatMotionStyleLabel } from "../animationPanelUtils";

export type AnimationFilterKind = "all" | PetAnimationKind;

const FILTER_TABS: readonly { key: AnimationFilterKind; label: string }[] = [
	{ key: "all", label: "全部" },
	{ key: "live2d_performance", label: "Live2D 演出" },
	{ key: "pose_override", label: "2D 整身演出" },
	{ key: "prop_overlay", label: "特效贴纸" },
];

export interface AnimationManagerTopBarProps {
	filterKind: AnimationFilterKind;
	countsByKind: Readonly<Record<AnimationFilterKind, number>>;
	uploadOpen: boolean;
	loading: boolean;
	anyBusy: boolean;
	onFilterKindChange: (next: AnimationFilterKind) => void;
	onToggleUploadOpen: () => void;
	onRefresh: () => void;
}

export function AnimationManagerTopBar({
	filterKind,
	countsByKind,
	uploadOpen,
	loading,
	anyBusy,
	onFilterKindChange,
	onToggleUploadOpen,
	onRefresh,
}: AnimationManagerTopBarProps) {
	return (
		<div className="zine-clean-paper shrink-0 flex flex-wrap items-center justify-between gap-2 p-2.5">
			<div className="flex flex-wrap items-center gap-2">
				<span className="font-extrabold">人物演出</span>
				<div className="flex flex-wrap gap-1">
					{FILTER_TABS.map((tab) => (
						<button
							key={tab.key}
							type="button"
							onClick={() => onFilterKindChange(tab.key)}
							className={`rounded-md border px-2 py-0.5 text-[11px] font-bold transition ${
								filterKind === tab.key
									? "border-amber-500 bg-amber-500/20"
									: "border-current/20 opacity-80 hover:opacity-100"
							}`}
						>
							{tab.label} ({countsByKind[tab.key]})
						</button>
					))}
				</div>
			</div>

			<div className="flex items-center gap-1.5">
				<ZineButton
					variant={uploadOpen ? "default" : "primary"}
					size="sm"
					onClick={onToggleUploadOpen}
				>
					{uploadOpen ? "返回参数编辑" : "+ 新建演出"}
				</ZineButton>
				<ZineButton variant="default" size="sm" disabled={loading || anyBusy} onClick={onRefresh}>
					{loading ? "刷新中..." : "刷新"}
				</ZineButton>
			</div>
		</div>
	);
}

export interface AnimationInventoryListProps {
	items: readonly PetAnimationView[];
	selectedId: string | null;
	uploadOpen: boolean;
	modelLabels?: Live2DModelLabels | null;
	activePoseOverrideId: string | null;
	activePropOverlayIds: readonly string[];
	activeLive2DPerformanceId: string | null;
	confirmDeleteId: string | null;
	deletingId: string | null;
	anyBusy: boolean;
	onSelect: (id: string) => void;
	onTogglePreview: (item: PetAnimationView) => void;
	onRequestDelete: (id: string) => void;
	onConfirmDelete: (item: PetAnimationView) => void;
	onCancelDelete: () => void;
}

export function AnimationInventoryList({
	items,
	selectedId,
	uploadOpen,
	modelLabels,
	activePoseOverrideId,
	activePropOverlayIds,
	activeLive2DPerformanceId,
	confirmDeleteId,
	deletingId,
	anyBusy,
	onSelect,
	onTogglePreview,
	onRequestDelete,
	onConfirmDelete,
	onCancelDelete,
}: AnimationInventoryListProps) {
	return (
		<div className="flex flex-col gap-2 lg:col-span-5 lg:min-h-0">
			<div className="flex shrink-0 items-center justify-between gap-2 px-0.5">
				<span className="shrink-0 whitespace-nowrap font-extrabold">
					素材列表（{items.length}）
				</span>
				<span className="text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
					点击条目调整播放与位置
				</span>
			</div>

			{items.length === 0 ? (
				<div
					className="zine-clean-paper flex flex-1 items-center justify-center p-4 text-center text-[11px]"
					style={{ color: "var(--zine-paper-fg-2)" }}
				>
					当前分类下暂无演出素材。点击上方「+ 新建演出」添加 Live2D 演出、2D
					整身演出或特效贴纸（投喂食物请前往「物品仓库」）。
				</div>
			) : (
				<div className="max-h-[420px] space-y-2 overflow-y-auto pr-1 lg:max-h-none lg:min-h-0 lg:flex-1">
					{items.map((item) => {
						const isSelected = !uploadOpen && selectedId === item.id;
						const isLive2D = item.kind === "live2d_performance";
						const isPlaying = isLive2D
							? activeLive2DPerformanceId === item.id
							: item.kind === "pose_override"
								? activePoseOverrideId === item.id
								: item.kind === "prop_overlay" && activePropOverlayIds.includes(item.id);
						const hasFrames = item.frames.length > 0 && Boolean(item.frames[0]?.url);
						const isConfirming = confirmDeleteId === item.id;

						return (
							<div
								key={item.id}
								className="zine-clean-paper space-y-2 p-2.5 transition"
								style={{
									borderWidth: "1.5px",
									borderColor: isSelected ? "var(--color-primary)" : undefined,
									background: isSelected
										? "color-mix(in srgb, var(--color-periwinkle-100), var(--theme-field-bg) 68%)"
										: undefined,
								}}
							>
								<div className="flex items-start gap-2.5">
									<button
										type="button"
										onClick={() => onSelect(item.id)}
										className="flex h-11 w-11 shrink-0 items-center justify-center overflow-hidden rounded-lg border border-current/20"
										style={
											isLive2D
												? {
														background:
															"color-mix(in srgb, var(--color-butter-100), transparent 30%)",
													}
												: CHECKERBOARD_BG_STYLE
										}
									>
										{isLive2D ? (
											<span className="rounded bg-amber-400/25 px-1.5 py-0.5 font-mono text-[10px] font-extrabold text-amber-800">
												L2D
											</span>
										) : hasFrames ? (
											isVideoFrameMime(item.frames[0]?.mimeType, item.frames[0]?.filename) ? (
												<video
													src={item.frames[0]?.url}
													muted
													playsInline
													preload="metadata"
													className="max-h-full max-w-full object-contain"
												/>
											) : (
												<img
													src={item.frames[0]?.url}
													alt={item.name}
													className="max-h-full max-w-full object-contain"
												/>
											)
										) : (
											<span className="text-[10px] font-bold text-amber-800">缺图</span>
										)}
									</button>

									<div className="min-w-0 flex-1 space-y-1">
										<div className="flex items-start justify-between gap-1.5">
											<button
												type="button"
												onClick={() => onSelect(item.id)}
												className="min-w-0 flex-1 text-left"
											>
												<div className="truncate font-extrabold">{item.name}</div>
											</button>
											<div className="flex shrink-0 flex-wrap justify-end gap-1">
												<ZineStamp
													label={KIND_LABELS[item.kind]}
													tone={item.kind === "prop_overlay" ? "info" : "primary"}
												/>
												{isPlaying && <ZineStamp label="试播中" tone="success" />}
											</div>
										</div>

										<div className="flex flex-wrap gap-1">
											{isLive2D ? (
												<ZineTicket label={formatLive2DPerformanceSummary(item, modelLabels)} />
											) : (
												<>
													<ZineTicket
														label={
															isVideoFrameMime(item.frames[0]?.mimeType, item.frames[0]?.filename)
																? "透明 WebM 播片"
																: `${item.frameCount} 张图 · 每秒 ${item.fps} 帧`
														}
													/>
													<ZineTicket label={item.loop ? "循环" : "单次"} />
													{item.placement.motionStyle && item.placement.motionStyle !== "none" && (
														<ZineTicket
															label={formatMotionStyleLabel(item.placement.motionStyle)}
														/>
													)}
												</>
											)}
										</div>

										{!isLive2D && !hasFrames && (
											<p
												className="text-[10px] font-semibold"
												style={{ color: "var(--color-warning-text)" }}
											>
												缺少可用图片（桌宠端将自动跳过）
											</p>
										)}
									</div>
								</div>

								<div className="zine-dashed-top flex flex-wrap items-center gap-1.5 pt-2">
									<ZineButton
										variant={isPlaying ? "danger" : "primary"}
										size="sm"
										onClick={() => onTogglePreview(item)}
									>
										{isPlaying ? "停止 ■" : "舞台试播 ▶"}
									</ZineButton>
									{!item.builtin &&
										(isConfirming ? (
											<>
												<ZineButton
													variant="danger"
													size="sm"
													disabled={anyBusy}
													onClick={() => onConfirmDelete(item)}
												>
													{deletingId === item.id ? "删除中..." : "确认删除"}
												</ZineButton>
												<ZineButton variant="default" size="sm" onClick={onCancelDelete}>
													取消
												</ZineButton>
											</>
										) : (
											<ZineButton
												variant="danger"
												size="sm"
												disabled={anyBusy}
												onClick={() => onRequestDelete(item.id)}
											>
												删除
											</ZineButton>
										))}
								</div>
							</div>
						);
					})}
				</div>
			)}
		</div>
	);
}
