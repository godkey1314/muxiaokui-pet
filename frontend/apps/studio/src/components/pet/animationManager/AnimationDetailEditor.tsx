import type { Live2DModelLabels, PetAnimationKind, PetAnimationView } from "@muxiaokui/shared";
import { useRef } from "react";
import { ZineButton } from "../../ZineUI";
import { AssetFramesStrip } from "../AssetFramesInspector";
import {
	AnimationPlacementSliders,
	AnimationPlaybackFields,
	Live2DPerformanceEditorFields,
	PerformanceAccompanimentFields,
} from "../Live2DPerformanceForm";
import type { AnimationLiveDraftPatch } from "../animationPanelUtils";
import type { AnimationEditDraft } from "./animationDraftHelpers";

export interface AnimationDetailEditorProps {
	selected: PetAnimationView;
	draft: AnimationEditDraft;
	isDirty: boolean;
	anyBusy: boolean;
	saving: boolean;
	replacingFrames: boolean;
	activeLive2DPerformanceId: string | null;
	expressions: readonly string[];
	motionGroups: readonly string[];
	modelLabels?: Live2DModelLabels | null;
	availablePropOverlays: readonly PetAnimationView[];
	onPatchDraft: (patch: Partial<AnimationEditDraft>, livePatch?: AnimationLiveDraftPatch) => void;
	onKindChange: (nextKind: PetAnimationKind) => void;
	onToggleLive2DPreview: () => void;
	onReplaceFrames: (files: FileList | null) => void;
	onSave: () => void;
	onFeedback: (fb: { ok: boolean; text: string }) => void;
}

export function AnimationDetailEditor({
	selected,
	draft,
	isDirty,
	anyBusy,
	saving,
	replacingFrames,
	activeLive2DPerformanceId,
	expressions,
	motionGroups,
	modelLabels,
	availablePropOverlays,
	onPatchDraft,
	onKindChange,
	onToggleLive2DPreview,
	onReplaceFrames,
	onSave,
	onFeedback,
}: AnimationDetailEditorProps) {
	const replaceFramesInputRef = useRef<HTMLInputElement | null>(null);

	return (
		<div className="zine-clean-paper space-y-3 p-3.5 lg:min-h-0 lg:flex-1 lg:overflow-y-auto">
			<div className="zine-dashed-bottom flex flex-wrap items-center justify-between gap-2 pb-2.5">
				<div className="min-w-0 flex-1">
					<div className="truncate text-sm font-extrabold">
						{selected.kind === "live2d_performance" ? "Live2D 演出：" : "播放与位置："}
						{selected.name}
					</div>
					<div className="text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
						{selected.kind === "live2d_performance"
							? "可配置表情、单次或循环身体动作、舞台动效与绑定贴纸，点击「舞台试播」即时预览"
							: "点左侧「舞台试播」后再拖滑块可实时看效果；内置与自定义演出均可替换图片帧或透明 WebM 播片"}
					</div>
				</div>
				<div className="flex shrink-0 items-center gap-1.5">
					{selected.kind === "live2d_performance" ? (
						<ZineButton
							variant={activeLive2DPerformanceId === selected.id ? "danger" : "default"}
							size="sm"
							disabled={anyBusy}
							onClick={onToggleLive2DPreview}
						>
							{activeLive2DPerformanceId === selected.id ? "■ 停止试播" : "▶ 舞台试播"}
						</ZineButton>
					) : (
						<>
							<input
								ref={replaceFramesInputRef}
								type="file"
								multiple
								accept=".png,.webp,.gif,.webm,image/png,image/webp,image/gif,video/webm"
								disabled={anyBusy}
								onChange={(e) => {
									onReplaceFrames(e.target.files);
									e.target.value = "";
								}}
								className="hidden"
								aria-label="替换演出动画素材帧或透明 WebM"
							/>
							<ZineButton
								variant="default"
								size="sm"
								disabled={anyBusy}
								onClick={() => replaceFramesInputRef.current?.click()}
							>
								{replacingFrames ? "替换中..." : "替换素材 / WebM"}
							</ZineButton>
						</>
					)}
					<ZineButton variant="primary" size="sm" disabled={anyBusy || !isDirty} onClick={onSave}>
						{saving ? "保存中..." : isDirty ? "保存设置" : "已保存"}
					</ZineButton>
				</div>
			</div>

			{selected.kind !== "live2d_performance" && (
				<AssetFramesStrip
					assetId={selected.id}
					assetName={selected.name}
					frames={selected.frames}
					specKind={draft.kind === "live2d_performance" ? "pose_override" : draft.kind}
					onFeedback={onFeedback}
				/>
			)}

			<div className="grid gap-2 sm:grid-cols-2">
				<label className="space-y-1">
					<span className="block text-[11px] font-bold">素材名称</span>
					<input
						type="text"
						value={draft.name}
						onChange={(e) => onPatchDraft({ name: e.target.value })}
						className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1 text-xs focus:outline-none"
					/>
				</label>
				<div className="space-y-1">
					<span className="block text-[11px] font-bold">素材用途</span>
					{selected.kind === "live2d_performance" ? (
						<div className="flex h-[30px] items-center rounded-lg border border-amber-500/40 bg-amber-400/10 px-2.5 text-[11px] font-bold text-amber-800">
							Live2D 演出 · 纯参数配置
						</div>
					) : (
						<select
							value={draft.kind}
							onChange={(e) => onKindChange(e.target.value as PetAnimationKind)}
							className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1 text-xs focus:outline-none"
						>
							<option value="pose_override">2D 整身演出（替换默认坐姿）</option>
							<option value="prop_overlay">特效贴纸（漂浮在头顶/周围）</option>
						</select>
					)}
				</div>
			</div>

			<label className="block space-y-1">
				<span className="block text-[11px] font-bold">备注说明</span>
				<input
					type="text"
					value={draft.description}
					onChange={(e) => onPatchDraft({ description: e.target.value })}
					className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1 text-xs focus:outline-none"
				/>
			</label>

			{selected.kind === "live2d_performance" ? (
				<>
					<Live2DPerformanceEditorFields
						value={draft.live2d}
						onChange={(live2d) => onPatchDraft({ live2d })}
						expressions={expressions}
						motionGroups={motionGroups}
						modelLabels={modelLabels}
						disabled={anyBusy}
					/>
					<PerformanceAccompanimentFields
						kind="live2d_performance"
						stageEffect={draft.stageEffect}
						onStageEffectChange={(stageEffect) => onPatchDraft({ stageEffect })}
						propOverlayIds={draft.propOverlayIds}
						onPropOverlayIdsChange={(propOverlayIds) => onPatchDraft({ propOverlayIds })}
						availablePropOverlays={availablePropOverlays}
						disabled={anyBusy}
					/>
				</>
			) : (
				<>
					<AnimationPlaybackFields
						idPrefix="edit-anim"
						syncKeyPrefix={selected.id}
						fps={draft.fps}
						fadeMs={draft.fadeMs}
						motionStyle={draft.placement.motionStyle ?? "none"}
						onFpsCommit={(fps) => onPatchDraft({ fps }, { fps })}
						onFadeMsCommit={(fadeMs) => onPatchDraft({ fadeMs }, { fadeMs })}
						onMotionStyleChange={(motionStyle) => {
							const placement = { ...draft.placement, motionStyle };
							onPatchDraft({ placement }, { placement });
						}}
					/>

					<label className="inline-flex items-center gap-1.5 text-[11px]">
						<input
							type="checkbox"
							checked={draft.loop}
							onChange={(e) => onPatchDraft({ loop: e.target.checked }, { loop: e.target.checked })}
						/>
						<span>循环播放</span>
					</label>

					<AnimationPlacementSliders
						placement={draft.placement}
						onChange={(placement) => onPatchDraft({ placement }, { placement })}
					/>

					{draft.kind === "pose_override" && (
						<PerformanceAccompanimentFields
							kind="pose_override"
							stageEffect={draft.stageEffect}
							onStageEffectChange={(stageEffect) => onPatchDraft({ stageEffect }, { stageEffect })}
							propOverlayIds={draft.propOverlayIds}
							onPropOverlayIdsChange={(propOverlayIds) =>
								onPatchDraft({ propOverlayIds }, { propOverlayIds })
							}
							availablePropOverlays={availablePropOverlays}
							mirrorOnMove={draft.mirrorOnMove}
							onMirrorOnMoveChange={(mirrorOnMove) => onPatchDraft({ mirrorOnMove })}
							disabled={anyBusy}
						/>
					)}
				</>
			)}
		</div>
	);
}
