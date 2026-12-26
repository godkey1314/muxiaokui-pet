import {
	DEFAULT_LIVE2D_DISPLAY,
	LIVE2D_OFFSET_MAX,
	LIVE2D_OFFSET_MIN,
	LIVE2D_SCALE_MAX,
	LIVE2D_SCALE_MIN,
	type Live2DHeadTransform,
	type Live2DModelView,
} from "@muxiaokui/shared";
import type { RefObject } from "react";
import { ZineButton, ZineStamp, ZineTicket } from "../ZineUI";
import { PetStageOverlay } from "../pet/PetStageOverlay";
import { formatExpressionLabel, formatMotionGroupLabel } from "../pet/ruleTemplates";
import { RulePreviewHud } from "./RulePreviewHud";
import {
	STAGE_BACKDROP_STYLES,
	type StageBackdropMode,
	type useLive2DDisplaySync,
} from "./useLive2DDisplaySync";
import type { useLive2DRulePreview } from "./useLive2DRulePreview";
import type { useLive2DStageEngine } from "./useLive2DStageEngine";

const BACKDROP_OPTIONS: readonly { key: StageBackdropMode; label: string }[] = [
	{ key: "dark", label: "夜幕" },
	{ key: "light", label: "暖白" },
	{ key: "checker", label: "网格" },
];

export interface Live2DStageDockProps {
	selectedModel: Live2DModelView | null;
	backdropMode: StageBackdropMode;
	onBackdropModeChange: (mode: StageBackdropMode) => void;
	headTransformRef: RefObject<Live2DHeadTransform | null>;
	stage: ReturnType<typeof useLive2DStageEngine>;
	displaySync: ReturnType<typeof useLive2DDisplaySync>;
	preview: ReturnType<typeof useLive2DRulePreview>;
	onRetryLoad: () => void;
	onQuickActionFeedback: (label: string) => void;
}

export function Live2DStageDock({
	selectedModel,
	backdropMode,
	onBackdropModeChange,
	headTransformRef,
	stage,
	displaySync,
	preview,
	onRetryLoad,
	onQuickActionFeedback,
}: Live2DStageDockProps) {
	const { stageStatus, stageDockTab } = stage;
	const { draftDisplay, displayDirty, savingDisplay, applyDraftDisplayChange, handleSaveDisplay } =
		displaySync;
	const showOverlayStrip = Boolean(
		preview.rulePreview ||
			preview.activeLive2DPerformance ||
			preview.activeStageEquippedItems.length > 0 ||
			preview.activeStagePoseOverride ||
			preview.activeStagePropOverlays.length > 0 ||
			preview.auditioningLineId,
	);
	const stageEffectClass =
		preview.activeStageEffect === "bounce"
			? "pet-stage-bounce"
			: preview.activeStageEffect === "shake"
				? "pet-stage-shake"
				: "";

	return (
		<div className="flex flex-col gap-2.5 lg:min-h-0 lg:w-[340px] lg:shrink-0 lg:overflow-y-auto xl:w-[375px]">
			<div className="zine-clean-paper flex h-[380px] flex-col overflow-hidden lg:h-auto lg:min-h-[200px] lg:flex-1">
				<div className="zine-dashed-bottom flex shrink-0 flex-wrap items-center justify-between gap-1.5 px-3 py-2 text-xs">
					<div className="flex min-w-0 items-center gap-1.5">
						<span className="truncate font-extrabold">
							{selectedModel ? selectedModel.name : "未选择模型"}
						</span>
						{selectedModel?.active && <ZineStamp label="启用中" tone="success" />}
					</div>
					<div className="flex flex-wrap items-center gap-1">
						{BACKDROP_OPTIONS.map((opt) => (
							<button
								key={opt.key}
								type="button"
								onClick={() => onBackdropModeChange(opt.key)}
								className={`rounded-md px-1.5 py-0.5 text-[10px] font-bold transition ${
									backdropMode === opt.key
										? "bg-amber-400/25 text-amber-700 ring-1 ring-amber-500/50"
										: "opacity-70 hover:opacity-100"
								}`}
							>
								{opt.label}
							</button>
						))}
						<button
							type="button"
							onClick={() => stage.setPointerTracking((v) => !v)}
							className={`rounded-md px-1.5 py-0.5 text-[10px] font-bold transition ${
								stage.pointerTracking
									? "bg-emerald-500/20 text-emerald-800 ring-1 ring-emerald-500/40"
									: "opacity-65 hover:opacity-100"
							}`}
						>
							{stage.pointerTracking ? "视线:开" : "视线:关"}
						</button>
						{preview.hasAnyStagePreviewOverlay && (
							<button
								type="button"
								onClick={preview.handleClearStageOverlays}
								className="rounded-md bg-rose-500/20 px-1.5 py-0.5 text-[10px] font-bold text-rose-700 ring-1 ring-rose-500/40 transition hover:bg-rose-500/30"
							>
								清空叠层
							</button>
						)}
					</div>
				</div>

				{showOverlayStrip && (
					<div
						className="zine-dashed-bottom flex shrink-0 flex-wrap items-center gap-1 px-3 py-1.5 text-[10px]"
						style={{ background: "color-mix(in srgb, var(--color-butter-100), transparent 45%)" }}
					>
						{preview.rulePreview && (
							<ZineStamp
								label={`试播：${preview.rulePreview.execution.ruleName}${
									preview.rulePreview.execution.currentStep.kind === "interactive"
										? " · 持续互动演示"
										: preview.rulePreview.execution.phase === "after"
											? " · 触发后收尾"
											: ""
								} (${preview.rulePreview.execution.stepIndex + 1}/${preview.rulePreview.execution.totalSteps})`}
								tone={
									preview.rulePreview.execution.currentStep.kind === "interactive"
										? "info"
										: "success"
								}
							/>
						)}
						{preview.activeStageEquippedItems.length > 0 && (
							<ZineTicket
								label={`穿戴：${preview.activeStageEquippedItems.map((a) => a.name).join("、")}`}
							/>
						)}
						{preview.activeStagePoseOverride && (
							<ZineStamp label={`演出：${preview.activeStagePoseOverride.name}`} tone="primary" />
						)}
						{preview.activeLive2DPerformance && (
							<ZineStamp
								label={`Live2D 演出：${preview.activeLive2DPerformance.name}${preview.activeLive2DPerformance.live2d?.motionLoop ? " · 循环" : ""}`}
								tone="primary"
							/>
						)}
						{preview.activeStagePropOverlays.length > 0 && (
							<ZineStamp label={`特效 ×${preview.activeStagePropOverlays.length}`} tone="info" />
						)}
						{preview.auditioningLineId && <ZineStamp label="配音播报中" tone="success" />}
					</div>
				)}

				<div
					className="relative min-h-[260px] w-full flex-1 overflow-hidden lg:min-h-0"
					style={STAGE_BACKDROP_STYLES[backdropMode]}
				>
					<div className={`absolute inset-0 ${stageEffectClass}`}>
						<div
							ref={stage.stageHostRef}
							className="h-full w-full"
							style={{
								opacity: preview.poseCanvasFade.hidden ? 0 : 1,
								transition: `opacity ${preview.poseCanvasFade.fadeMs}ms ease`,
							}}
						/>
						<PetStageOverlay
							equippedItems={preview.activeStageEquippedItems}
							headTransformRef={headTransformRef}
							subscribeHeadTransform={stage.subscribeHeadTransform}
							activePoseOverride={preview.activeStagePoseOverride}
							activePropOverlays={preview.activeStagePropOverlays}
							live2dDisplay={draftDisplay}
							onPoseCanvasFadeChange={preview.handlePoseCanvasFadeChange}
						/>
					</div>

					{preview.rulePreview && (
						<RulePreviewHud
							key={`${preview.rulePreview.execution.ruleId}:${preview.rulePreview.execution.stepIndex}:${preview.rulePreview.execution.stepStartedAtMs}`}
							preview={preview.rulePreview}
							modelLabels={selectedModel?.labels}
							onSkipStep={preview.handleSkipRulePreviewStep}
							onStop={() => preview.stopRulePreview(true)}
							onQuickActionClick={onQuickActionFeedback}
						/>
					)}

					{stageStatus.phase === "loading" && (
						<div className="pointer-events-none absolute inset-0 flex items-center justify-center bg-black/30 text-xs font-bold text-white backdrop-blur-[1px]">
							正在加载桌宠形象...
						</div>
					)}

					{stageStatus.phase === "error" && (
						<div className="absolute inset-0 flex flex-col items-center justify-center gap-2 bg-black/65 p-5 text-center text-xs text-rose-200">
							<div className="font-extrabold">形象预览加载失败</div>
							<div className="max-w-xs opacity-90">{stageStatus.error}</div>
							<ZineButton variant="default" size="sm" onClick={onRetryLoad}>
								重试加载
							</ZineButton>
						</div>
					)}

					{selectedModel &&
						stageStatus.phase === "ready" &&
						((stage.activeExpression && !stage.isDefaultExpressionActive) || stage.lastMotion) && (
							<div className="pointer-events-none absolute bottom-2 left-2.5 right-2.5 flex flex-wrap items-center gap-1 text-[10px]">
								{stage.activeExpression && !stage.isDefaultExpressionActive && (
									<span className="rounded-full bg-amber-500/85 px-2 py-0.5 font-bold text-black">
										表情：{formatExpressionLabel(stage.activeExpression, selectedModel.labels)}
									</span>
								)}
								{stage.lastMotion && (
									<span className="rounded-full bg-sky-500/85 px-2 py-0.5 font-bold text-white">
										动作：{formatMotionGroupLabel(stage.lastMotion, selectedModel.labels)}
									</span>
								)}
							</div>
						)}
				</div>
			</div>

			{selectedModel && (
				<div className="zine-clean-paper shrink-0 space-y-2.5 p-3 text-xs">
					<div className="flex flex-wrap items-center justify-between gap-1.5">
						<div className="flex flex-wrap items-center gap-1">
							{(
								[
									{ key: "framing", label: "构图缩放", badge: displayDirty ? "●" : null },
									{ key: "expressions", label: "表情/动作", badge: null },
									{
										key: "lipsync",
										label: "嘴型测试",
										badge: stage.waveSimulating || stage.manualMouthActive ? "●" : null,
									},
								] as const
							).map((t) => (
								<button
									key={t.key}
									type="button"
									onClick={() => stage.handleChangeStageDockTab(t.key)}
									className={`rounded-md border px-2 py-1 text-[11px] font-bold whitespace-nowrap transition ${
										stageDockTab === t.key
											? "border-amber-500 bg-amber-400/25"
											: "border-current/15 opacity-75 hover:opacity-100"
									}`}
								>
									{t.label}
									{t.badge && <span className="ml-1 text-amber-600">{t.badge}</span>}
								</button>
							))}
						</div>

						{stageDockTab === "framing" && (
							<div className="flex shrink-0 items-center gap-1">
								<button
									type="button"
									onClick={() => applyDraftDisplayChange({ ...DEFAULT_LIVE2D_DISPLAY })}
									className="rounded-md border border-current/20 px-2 py-1 text-[10px] font-bold whitespace-nowrap opacity-80 hover:opacity-100"
								>
									归位
								</button>
								<ZineButton
									variant="primary"
									size="sm"
									disabled={savingDisplay || !displayDirty}
									onClick={() => void handleSaveDisplay()}
								>
									{savingDisplay
										? "同步中..."
										: displayDirty
											? selectedModel.active
												? "立即保存"
												: "保存构图"
											: selectedModel.active
												? "已实时同步"
												: "已保存"}
								</ZineButton>
							</div>
						)}
						{stageDockTab === "lipsync" && (
							<ZineButton
								variant={stage.waveSimulating ? "primary" : "default"}
								size="sm"
								disabled={stageStatus.phase !== "ready"}
								onClick={stage.handleToggleWaveSimulating}
							>
								{stage.waveSimulating ? "停止模拟" : "模拟说话"}
							</ZineButton>
						)}
					</div>

					{stageDockTab === "framing" && (
						<div className="space-y-2">
							<label className="block space-y-0.5">
								<div className="flex justify-between text-[11px]">
									<span className="font-semibold">
										{selectedModel.active
											? "大小缩放（拖动即实时同步到桌宠）"
											: "大小缩放（启用该形象后同步到桌宠）"}
									</span>
									<span className="font-mono">{draftDisplay.scale.toFixed(2)}x</span>
								</div>
								<input
									type="range"
									min={LIVE2D_SCALE_MIN}
									max={LIVE2D_SCALE_MAX}
									step={0.05}
									value={draftDisplay.scale}
									onChange={(e) =>
										applyDraftDisplayChange({ ...draftDisplay, scale: Number(e.target.value) })
									}
									className="w-full accent-amber-500"
								/>
							</label>
							<div className="grid grid-cols-2 gap-2.5">
								{(
									[
										{ field: "offsetX", label: "左右位置" },
										{ field: "offsetY", label: "上下位置" },
									] as const
								).map((axis) => (
									<label key={axis.field} className="space-y-0.5">
										<div className="flex justify-between text-[11px]">
											<span className="font-semibold">{axis.label}</span>
											<span className="font-mono">
												{draftDisplay[axis.field] >= 0 ? "+" : ""}
												{Math.round(draftDisplay[axis.field] * 100)}%
											</span>
										</div>
										<input
											type="range"
											min={LIVE2D_OFFSET_MIN}
											max={LIVE2D_OFFSET_MAX}
											step={0.02}
											value={draftDisplay[axis.field]}
											onChange={(e) =>
												applyDraftDisplayChange({
													...draftDisplay,
													[axis.field]: Number(e.target.value),
												})
											}
											className="w-full accent-amber-500"
										/>
									</label>
								))}
							</div>
						</div>
					)}

					{stageDockTab === "expressions" && (
						<div className="max-h-[126px] space-y-2 overflow-y-auto pr-0.5">
							<div className="space-y-1">
								<div className="text-[10px] font-extrabold opacity-75">表情试播</div>
								{stage.expressions.length === 0 ? (
									<div className="text-[11px] opacity-70">该形象未配置表情</div>
								) : (
									<div className="flex flex-wrap gap-1">
										<button
											type="button"
											disabled={stageStatus.phase !== "ready"}
											onClick={() => stage.handleSelectExpression(stage.defaultModelExpression)}
											className={`rounded-md border px-2 py-0.5 text-[11px] font-bold transition ${
												stage.isDefaultExpressionActive
													? "border-amber-500 bg-amber-500/20"
													: "border-current/20 opacity-80 hover:opacity-100"
											}`}
										>
											默认
										</button>
										{stage.selectableExpressions.map((exp) => (
											<button
												key={exp}
												type="button"
												title={exp}
												disabled={stageStatus.phase !== "ready"}
												onClick={() => stage.handleSelectExpression(exp)}
												className={`rounded-md border px-2 py-0.5 text-[11px] font-semibold transition ${
													stage.activeExpression === exp
														? "border-amber-500 bg-amber-500/20"
														: "border-current/20 opacity-80 hover:opacity-100"
												}`}
											>
												{formatExpressionLabel(exp, selectedModel.labels)}
											</button>
										))}
									</div>
								)}
							</div>
							<div className="zine-dashed-top space-y-1 pt-1.5">
								<div className="text-[10px] font-extrabold opacity-75">身体动作试播</div>
								{stage.motionGroups.length === 0 ? (
									<div className="text-[11px] opacity-70">该形象未配置身体动作</div>
								) : (
									<div className="flex flex-wrap gap-1">
										{stage.motionGroups.map((group) => (
											<button
												key={group}
												type="button"
												title={group}
												disabled={stageStatus.phase !== "ready"}
												onClick={() => stage.handleTriggerMotion(group)}
												className="rounded-md border border-current/20 px-2 py-0.5 text-[11px] font-semibold transition hover:border-amber-500 hover:bg-amber-500/15"
											>
												▶ {formatMotionGroupLabel(group, selectedModel.labels)}
											</button>
										))}
									</div>
								)}
							</div>
						</div>
					)}

					{stageDockTab === "lipsync" && (
						<div className="space-y-2">
							<label className="flex items-center gap-2.5">
								<span className="w-24 shrink-0 text-[11px] font-semibold">
									张嘴幅度 {Math.round(stage.mouthSlider * 100)}%
								</span>
								<input
									type="range"
									min={0}
									max={1}
									step={0.02}
									disabled={stageStatus.phase !== "ready"}
									value={stage.mouthSlider}
									onChange={(e) => stage.handleMouthSliderChange(Number(e.target.value))}
									className="flex-1 accent-amber-500"
								/>
							</label>
							{stage.manualMouthActive && (
								<div className="flex justify-end">
									<button
										type="button"
										onClick={stage.handleReleaseManualMouth}
										className="rounded-md border border-current/20 px-2 py-0.5 text-[11px] font-bold hover:border-amber-500"
									>
										恢复自然嘴型
									</button>
								</div>
							)}
						</div>
					)}
				</div>
			)}
		</div>
	);
}
