import {
	DEFAULT_PET_ANIMATION_PLACEMENT,
	type Live2DModelLabels,
	PET_ANIMATION_FADE_MAX,
	PET_ANIMATION_FADE_MIN,
	PET_ANIMATION_FPS_MAX,
	PET_ANIMATION_FPS_MIN,
	type PetAnimationKind,
	type PetAnimationPlacement,
	type PetAnimationView,
	type PetLive2DPerformanceSpec,
	type PetStageEffect,
	type StudioApiClient,
	isVideoFrameMime,
	normalizePetAnimationPlacement,
} from "@muxiaokui/shared";
import { useRef, useState } from "react";
import { ZineButton, ZineTicket } from "../../ZineUI";
import {
	AssetSpecGuideCard,
	LocalUploadPreviewStrip,
	getRecommendedAssetPx,
} from "../AssetFramesInspector";
import {
	AnimationPlacementSliders,
	AnimationPlaybackFields,
	Live2DPerformanceEditorFields,
	PerformanceAccompanimentFields,
} from "../Live2DPerformanceForm";
import { KIND_LABELS } from "../animationPanelUtils";

export interface AnimationCreateFormProps {
	api: StudioApiClient;
	anyBusy: boolean;
	uploading: boolean;
	hasSelected: boolean;
	expressions: readonly string[];
	motionGroups: readonly string[];
	modelLabels?: Live2DModelLabels | null;
	availablePropOverlays: readonly PetAnimationView[];
	beginWrite: () => AbortController | null;
	finishWrite: (ctrl: AbortController) => void;
	onUploadingChange: (busy: boolean) => void;
	onValidateFiles: (files: FileList | null) => File[] | null;
	onCreated: (created: PetAnimationView) => void;
	onCancel: () => void;
	onFeedback: (fb: { ok: boolean; text: string }) => void;
}

export function AnimationCreateForm({
	api,
	anyBusy,
	uploading,
	hasSelected,
	expressions,
	motionGroups,
	modelLabels,
	availablePropOverlays,
	beginWrite,
	finishWrite,
	onUploadingChange,
	onValidateFiles,
	onCreated,
	onCancel,
	onFeedback,
}: AnimationCreateFormProps) {
	const [uploadFiles, setUploadFiles] = useState<File[]>([]);
	const [uploadName, setUploadName] = useState("");
	const [uploadDesc, setUploadDesc] = useState("");
	const [uploadKind, setUploadKind] = useState<PetAnimationKind>("pose_override");
	const [uploadFps, setUploadFps] = useState(8);
	const [uploadLoop, setUploadLoop] = useState(true);
	const [uploadFadeMs, setUploadFadeMs] = useState(220);
	const [uploadPlacement, setUploadPlacement] = useState<PetAnimationPlacement>({
		...DEFAULT_PET_ANIMATION_PLACEMENT,
	});
	const [uploadLive2D, setUploadLive2D] = useState<PetLive2DPerformanceSpec>({});
	const [uploadStageEffect, setUploadStageEffect] = useState<PetStageEffect>("none");
	const [uploadPropOverlayIds, setUploadPropOverlayIds] = useState<string[]>([]);
	const [uploadMirrorOnMove, setUploadMirrorOnMove] = useState(true);
	const [dragOver, setDragOver] = useState(false);
	const fileInputRef = useRef<HTMLInputElement | null>(null);

	function handleSelectFiles(fileList: FileList | null) {
		const sorted = onValidateFiles(fileList);
		if (sorted) {
			setUploadFiles(sorted);
		}
	}

	async function handleSubmit(e: React.FormEvent<HTMLFormElement>) {
		e.preventDefault();
		if (anyBusy) return;
		const isLive2D = uploadKind === "live2d_performance";
		if (isLive2D) {
			if (!uploadName.trim()) {
				onFeedback({ ok: false, text: "请填写 Live2D 演出名称" });
				return;
			}
			const hasVisual = Boolean(
				uploadLive2D.expression?.trim() ||
					uploadLive2D.motionGroup?.trim() ||
					(uploadStageEffect && uploadStageEffect !== "none") ||
					uploadPropOverlayIds.length > 0,
			);
			if (!hasVisual) {
				onFeedback({ ok: false, text: "请至少配置表情、身体动作、舞台动效或绑定贴纸中的一项" });
				return;
			}
		} else if (uploadFiles.length === 0) {
			onFeedback({
				ok: false,
				text: "请先选择 1~32 张透明 PNG / WebP / GIF 图片，或 1 个透明 WebM 循环播片",
			});
			return;
		}
		const ctrl = beginWrite();
		if (!ctrl) return;
		onUploadingChange(true);
		try {
			const created = isLive2D
				? await api.createStudioLive2DPerformance(
						{
							name: uploadName.trim(),
							description: uploadDesc.trim() || undefined,
							kind: "live2d_performance",
							live2d: uploadLive2D,
							stageEffect: uploadStageEffect === "none" ? undefined : uploadStageEffect,
							propOverlayIds: uploadPropOverlayIds.length > 0 ? uploadPropOverlayIds : undefined,
						},
						ctrl.signal,
					)
				: await api.createStudioPetAnimation(
						uploadFiles,
						{
							name: uploadName.trim() || undefined,
							description: uploadDesc.trim() || undefined,
							kind: uploadKind,
							fps: Math.max(PET_ANIMATION_FPS_MIN, Math.min(PET_ANIMATION_FPS_MAX, uploadFps)),
							loop: uploadLoop,
							fadeMs: Math.max(
								PET_ANIMATION_FADE_MIN,
								Math.min(PET_ANIMATION_FADE_MAX, Math.round(uploadFadeMs)),
							),
							placement: normalizePetAnimationPlacement(uploadPlacement),
							stageEffect:
								uploadKind === "pose_override" && uploadStageEffect !== "none"
									? uploadStageEffect
									: undefined,
							propOverlayIds:
								uploadKind === "pose_override" && uploadPropOverlayIds.length > 0
									? uploadPropOverlayIds
									: undefined,
							mirrorOnMove: uploadKind === "pose_override" ? uploadMirrorOnMove : undefined,
						},
						ctrl.signal,
					);
			if (ctrl.signal.aborted) return;
			setUploadFiles([]);
			setUploadName("");
			setUploadDesc("");
			setUploadLive2D({});
			setUploadStageEffect("none");
			setUploadPropOverlayIds([]);
			setUploadMirrorOnMove(true);
			onCreated(created);
			const isUploadedVideo = isVideoFrameMime(
				created.frames[0]?.mimeType,
				created.frames[0]?.filename,
			);
			onFeedback({
				ok: true,
				text: isLive2D
					? `已创建 Live2D 演出「${created.name}」`
					: isUploadedVideo
						? `已上传${KIND_LABELS[created.kind]}「${created.name}」（透明 WebM 循环播片）`
						: `已上传${KIND_LABELS[created.kind]}「${created.name}」（共 ${created.frameCount} 帧）`,
			});
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") return;
			onFeedback({
				ok: false,
				text:
					err instanceof Error ? err.message : isLive2D ? "创建 Live2D 演出失败" : "上传素材失败",
			});
		} finally {
			finishWrite(ctrl);
			onUploadingChange(false);
		}
	}

	return (
		<form
			onSubmit={handleSubmit}
			className="zine-clean-paper space-y-3 p-3.5 lg:min-h-0 lg:flex-1 lg:overflow-y-auto"
		>
			<div className="zine-dashed-bottom flex items-center justify-between gap-2 pb-2">
				<span className="text-sm font-extrabold">
					{uploadKind === "live2d_performance"
						? "新建 Live2D 演出（纯参数配置）"
						: "上传单图或序列图（1~32 张）"}
				</span>
				<ZineTicket
					label={
						uploadKind === "live2d_performance"
							? "0 帧 JSON 配置 · 不隐藏 Live2D"
							: "PNG / WebP / GIF / WebM · 最大 64 MB"
					}
				/>
			</div>

			{uploadKind !== "live2d_performance" && (
				<>
					<input
						ref={fileInputRef}
						name="petAnimationFrames"
						type="file"
						multiple
						accept=".png,.webp,.gif,.webm,image/png,image/webp,image/gif,video/webm"
						disabled={anyBusy}
						onChange={(e) => {
							handleSelectFiles(e.target.files);
							e.target.value = "";
						}}
						className="hidden"
						aria-label="选择动画或道具图片"
					/>

					<AssetSpecGuideCard kind={uploadKind} />

					<section
						aria-label="动画图片拖拽上传区"
						onDragOver={(e) => {
							if (anyBusy) return;
							e.preventDefault();
							setDragOver(true);
						}}
						onDragLeave={() => setDragOver(false)}
						onDrop={(e) => {
							e.preventDefault();
							setDragOver(false);
							handleSelectFiles(e.dataTransfer.files);
						}}
						className={`rounded-xl border border-dashed px-3 py-3 text-center transition ${
							dragOver ? "border-amber-400 bg-amber-400/15" : "border-current/25"
						}`}
					>
						<p className="text-[11px] font-bold">
							{uploadFiles.length > 0
								? uploadFiles.length === 1 &&
									isVideoFrameMime(uploadFiles[0]?.type, uploadFiles[0]?.name)
									? `已选透明 WebM 播片：${uploadFiles[0].name}`
									: `已选 ${uploadFiles.length} 张图（已按文件名排序）`
								: "一次选择 1~32 张透明 PNG / WebP / GIF（连成序列动画），或上传单个透明 WebM 流畅播片"}
						</p>
						<LocalUploadPreviewStrip
							files={uploadFiles}
							recommendedPx={getRecommendedAssetPx(uploadKind)}
						/>
						<div className="mt-2 flex flex-wrap justify-center gap-2">
							<ZineButton
								variant="default"
								size="sm"
								disabled={anyBusy}
								onClick={() => fileInputRef.current?.click()}
							>
								{uploadFiles.length > 0 ? "重新选择素材" : "选择图片 / WebM"}
							</ZineButton>
							{uploadFiles.length > 0 && (
								<ZineButton
									variant="default"
									size="sm"
									disabled={anyBusy}
									onClick={() => setUploadFiles([])}
								>
									清空已选
								</ZineButton>
							)}
						</div>
					</section>
				</>
			)}

			<div className="grid gap-2 sm:grid-cols-2">
				<label className="space-y-1">
					<span className="block text-[11px] font-bold">素材名称</span>
					<input
						type="text"
						value={uploadName}
						disabled={anyBusy}
						onChange={(e) => setUploadName(e.target.value)}
						placeholder="如 趴桌午睡 / 小蝴蝶 / 怒气青筋"
						className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1.5 text-xs focus:outline-none"
					/>
				</label>
				<label className="space-y-1">
					<span className="block text-[11px] font-bold">演出用途</span>
					<select
						value={uploadKind}
						disabled={anyBusy}
						onChange={(e) => {
							const nextKind = e.target.value as PetAnimationKind;
							setUploadKind(nextKind);
							if (nextKind === "prop_overlay" && uploadPlacement.motionStyle === "none") {
								setUploadPlacement((p) => ({ ...p, motionStyle: "float" }));
							}
						}}
						className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1.5 text-xs focus:outline-none"
					>
						<option value="live2d_performance">Live2D 演出（表情/动作循环，0 帧）</option>
						<option value="pose_override">2D 整身演出（替换默认坐姿）</option>
						<option value="prop_overlay">特效贴纸（漂浮在头顶/周围）</option>
					</select>
				</label>
			</div>

			<label className="block space-y-1">
				<span className="block text-[11px] font-bold">备注说明（可选）</span>
				<input
					type="text"
					value={uploadDesc}
					disabled={anyBusy}
					onChange={(e) => setUploadDesc(e.target.value)}
					placeholder="描述适用场景或备注"
					className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1.5 text-xs focus:outline-none"
				/>
			</label>

			{uploadKind === "live2d_performance" ? (
				<>
					<Live2DPerformanceEditorFields
						value={uploadLive2D}
						onChange={setUploadLive2D}
						expressions={expressions}
						motionGroups={motionGroups}
						modelLabels={modelLabels}
						disabled={anyBusy}
					/>
					<PerformanceAccompanimentFields
						kind="live2d_performance"
						stageEffect={uploadStageEffect}
						onStageEffectChange={setUploadStageEffect}
						propOverlayIds={uploadPropOverlayIds}
						onPropOverlayIdsChange={setUploadPropOverlayIds}
						availablePropOverlays={availablePropOverlays}
						disabled={anyBusy}
					/>
				</>
			) : (
				<>
					<AnimationPlaybackFields
						idPrefix="upload-anim"
						syncKeyPrefix="upload"
						fps={uploadFps}
						fadeMs={uploadFadeMs}
						motionStyle={uploadPlacement.motionStyle ?? "none"}
						onFpsCommit={setUploadFps}
						onFadeMsCommit={setUploadFadeMs}
						onMotionStyleChange={(motionStyle) =>
							setUploadPlacement((p) => ({ ...p, motionStyle }))
						}
					/>
					<AnimationPlacementSliders placement={uploadPlacement} onChange={setUploadPlacement} />
					{uploadKind === "pose_override" && (
						<PerformanceAccompanimentFields
							kind="pose_override"
							stageEffect={uploadStageEffect}
							onStageEffectChange={setUploadStageEffect}
							propOverlayIds={uploadPropOverlayIds}
							onPropOverlayIdsChange={setUploadPropOverlayIds}
							availablePropOverlays={availablePropOverlays}
							mirrorOnMove={uploadMirrorOnMove}
							onMirrorOnMoveChange={setUploadMirrorOnMove}
							disabled={anyBusy}
						/>
					)}
				</>
			)}

			<div className="flex flex-wrap items-center justify-between gap-2 pt-1">
				{uploadKind !== "live2d_performance" ? (
					<label className="inline-flex items-center gap-1.5 text-[11px]">
						<input
							type="checkbox"
							checked={uploadLoop}
							onChange={(e) => setUploadLoop(e.target.checked)}
						/>
						<span>循环播放</span>
					</label>
				) : (
					<span />
				)}
				<div className="flex items-center gap-1.5">
					{hasSelected && (
						<ZineButton variant="default" size="sm" disabled={anyBusy} onClick={onCancel}>
							取消
						</ZineButton>
					)}
					<ZineButton
						variant="primary"
						size="sm"
						type="submit"
						disabled={
							anyBusy ||
							(uploadKind === "live2d_performance"
								? uploadName.trim().length === 0
								: uploadFiles.length === 0)
						}
					>
						{uploading
							? "保存中..."
							: uploadKind === "live2d_performance"
								? "创建 Live2D 演出"
								: "确认上传素材"}
					</ZineButton>
				</div>
			</div>
		</form>
	);
}
