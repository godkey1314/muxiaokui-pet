import {
	type GracefulPetStepResolution,
	type Live2DModelLabels,
	type PetRuleExecutionState,
	isUntilStateExitStep,
} from "@muxiaokui/shared";
import { useEffect, useState } from "react";
import { formatMoveStepSummary } from "../pet/ruleSteps/moveStepTemplates";
import { formatInteractiveModeLabel, formatMissingRefNotice } from "../pet/ruleTemplates";

export interface RuleStagePreview {
	execution: PetRuleExecutionState;
	resolution: GracefulPetStepResolution;
}

export interface RulePreviewHudProps {
	preview: RuleStagePreview;
	modelLabels?: Live2DModelLabels | null;
	onSkipStep: () => void;
	onStop: () => void;
	onQuickActionClick: (label: string) => void;
}

export function RulePreviewHud({
	preview,
	modelLabels,
	onSkipStep,
	onStop,
	onQuickActionClick,
}: RulePreviewHudProps) {
	const { stepStartedAtMs, stepEndsAtMs, currentStep, phase } = preview.execution;
	const isInteractiveDemo = currentStep.kind === "interactive";
	const isMoveDemo = currentStep.kind === "move";
	const isUntilStateExitDemo = isUntilStateExitStep(currentStep);
	const interactiveModeLabel = isInteractiveDemo
		? formatInteractiveModeLabel(currentStep.interactive?.mode)
		: "";
	const [tick, setTick] = useState(() => {
		const span = Math.max(1, stepEndsAtMs - stepStartedAtMs);
		const now = performance.now();
		return {
			progressPct: Math.min(100, Math.max(0, ((now - stepStartedAtMs) / span) * 100)),
			remainingMs: Math.max(0, stepEndsAtMs - now),
		};
	});

	useEffect(() => {
		const update = () => {
			const span = Math.max(1, stepEndsAtMs - stepStartedAtMs);
			const now = performance.now();
			setTick({
				progressPct: Math.min(100, Math.max(0, ((now - stepStartedAtMs) / span) * 100)),
				remainingMs: Math.max(0, stepEndsAtMs - now),
			});
		};
		update();
		const timerId = window.setInterval(update, 60);
		return () => window.clearInterval(timerId);
	}, [stepStartedAtMs, stepEndsAtMs]);

	return (
		<div className="pointer-events-none absolute inset-x-2.5 top-2.5 z-10 flex justify-center">
			<div
				className="pointer-events-auto w-full max-w-[340px] space-y-1.5 rounded-2xl px-3 py-2 text-xs shadow-lg"
				style={{
					background: "rgba(255, 251, 242, 0.97)",
					color: "#3e2b16",
					border: "1.5px solid #5a3e2b",
				}}
			>
				<div className="flex items-center justify-between gap-2">
					<div className="flex min-w-0 items-center gap-1.5">
						<span className="inline-block h-2 w-2 shrink-0 animate-pulse rounded-full bg-emerald-600" />
						<span className="truncate font-extrabold">{preview.execution.ruleName}</span>
						<span className="shrink-0 rounded bg-amber-200 px-1.5 py-0.5 font-mono text-[10px] font-extrabold text-amber-950">
							{preview.execution.stepIndex + 1}/{preview.execution.totalSteps}
						</span>
					</div>
					<div className="flex shrink-0 items-center gap-1.5">
						<span className="font-mono text-[10px] opacity-75">
							{(tick.remainingMs / 1000).toFixed(1)} 秒
						</span>
						<button
							type="button"
							onClick={onStop}
							className="rounded-md bg-rose-600 px-2 py-0.5 text-[10px] font-extrabold text-white transition hover:bg-rose-700"
						>
							■ 停止
						</button>
					</div>
				</div>

				<div className="flex flex-wrap items-center justify-between gap-1.5">
					<div className="flex flex-wrap items-center gap-1">
						{isInteractiveDemo ? (
							<span className="rounded-md bg-sky-600 px-1.5 py-0.5 text-[10px] font-extrabold text-white">
								持续互动演示 · {interactiveModeLabel}
							</span>
						) : isMoveDemo ? (
							<span className="rounded-md bg-emerald-600 px-1.5 py-0.5 text-[10px] font-extrabold text-white">
								{formatMoveStepSummary(currentStep.move)}
							</span>
						) : isUntilStateExitDemo ? (
							<span className="rounded-md bg-amber-600 px-1.5 py-0.5 text-[10px] font-extrabold text-white">
								持续到状态结束（试播 4s）
							</span>
						) : phase === "after" ? (
							<span className="rounded-md bg-amber-600 px-1.5 py-0.5 text-[10px] font-extrabold text-white">
								触发后收尾
							</span>
						) : (
							<span className="rounded-md bg-emerald-700/15 px-1.5 py-0.5 text-[10px] font-extrabold text-emerald-900">
								触发中播片
							</span>
						)}
					</div>
					{(isInteractiveDemo || isUntilStateExitDemo) && (
						<button
							type="button"
							onClick={onSkipStep}
							className="rounded-md border border-amber-700/40 bg-amber-300/60 px-2 py-0.5 text-[10px] font-extrabold text-amber-950 transition hover:bg-amber-300"
						>
							跳过此步 →
						</button>
					)}
				</div>

				<div className="h-1.5 w-full overflow-hidden rounded-full bg-amber-950/15">
					<div
						className="h-full rounded-full transition-[width] duration-75"
						style={{
							width: `${Math.max(0, Math.min(100, tick.progressPct)).toFixed(1)}%`,
							background: isInteractiveDemo
								? "linear-gradient(90deg, #0284c7, #38bdf8)"
								: "linear-gradient(90deg, #e0482a, #f7c948)",
						}}
					/>
				</div>

				<div className="leading-snug font-bold">
					{preview.resolution.bubbleText ? (
						<span>{preview.resolution.bubbleText}</span>
					) : (
						<span className="text-[11px] font-normal opacity-70">
							{isInteractiveDemo
								? "（持续互动演示中：正在预览过程动画、临时道具、特效或配音）"
								: isMoveDemo
									? "（桌面移动演示中：预览行走姿态、表情、临时穿戴或配音）"
									: "（本步骤无气泡文字，正在预览动作、表情或头饰效果）"}
						</span>
					)}
				</div>

				{preview.resolution.quickAction && !isInteractiveDemo && (
					<div className="flex items-center gap-2 pt-0.5">
						<button
							type="button"
							onClick={() => {
								const qa = preview.resolution.quickAction;
								if (qa) {
									onQuickActionClick(qa.label);
								}
							}}
							className="rounded-full px-3 py-1 text-[11px] font-extrabold text-white shadow-sm transition hover:brightness-105"
							style={{
								background: "linear-gradient(180deg, #ef5a3a, #c73a1e)",
								border: "1.5px solid #5a3e2b",
							}}
						>
							{preview.resolution.quickAction.label}
						</button>
					</div>
				)}

				{preview.resolution.missingRefs.length > 0 && (
					<div
						className="rounded-md px-2 py-1 text-[10px] font-semibold"
						style={{
							background: "#fff6c9",
							color: "#7e5828",
							border: "1px solid #f7c948",
						}}
					>
						{preview.resolution.missingRefs
							.map((ref) => formatMissingRefNotice(ref, modelLabels))
							.join("；")}
					</div>
				)}
			</div>
		</div>
	);
}
