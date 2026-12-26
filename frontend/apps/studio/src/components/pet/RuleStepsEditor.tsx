import {
	type Live2DModelLabels,
	PET_RULE_MAX_STEPS,
	type PetAnimationView,
	type PetAssetCatalog,
	type PetItemCategorySpec,
	type PetItemView,
	type PetMoveStepConfig,
	type PetRuleExecutionPhase,
	type PetRuleStepKind,
	type VoicePackView,
	isUntilStateExitStep,
} from "@muxiaokui/shared";
import { useState } from "react";
import { ZineButton, ZineStamp, ZineTicket } from "../ZineUI";
import { InteractiveStepForm } from "./ruleSteps/InteractiveStepForm";
import { MoveStepForm } from "./ruleSteps/MoveStepForm";
import { PerformStepForm } from "./ruleSteps/PerformStepForm";
import {
	type ActiveStepPicker,
	StepPickerModals,
	buildStepViewModel,
	getStepCardSurfaceStyle,
} from "./ruleSteps/StepPickerModals";
import { summarizePhaseStepMetrics } from "./ruleSteps/desktopStateTemplates";
import { createDefaultMoveConfig, formatMoveStepSummary } from "./ruleSteps/moveStepTemplates";
import {
	type EditorInteractiveStepConfig,
	type EditorStep,
	createDefaultInteractiveConfig,
	formatDurationSeconds,
	formatInteractiveModeLabel,
	formatMissingRefNotice,
} from "./ruleTemplates";

export interface RuleStepsEditorProps {
	ruleId: string;
	phase: PetRuleExecutionPhase;
	allowInteractive?: boolean;
	allowUntilStateExit?: boolean;
	totalRuleSteps: number;
	steps: readonly EditorStep[];
	modelLabels?: Live2DModelLabels | null;
	playablePerformances: readonly PetAnimationView[];
	allItems: readonly PetItemView[];
	equippableItems: readonly PetItemView[];
	categories?: readonly PetItemCategorySpec[];
	allRuleChoices: readonly { id: string; name: string }[];
	voicePack: VoicePackView | null;
	assetCatalog: PetAssetCatalog;
	playingRuleId: string | null;
	playingPhase: PetRuleExecutionPhase | null;
	playingPhaseStepIndex: number | null;
	onAddStep: (kind: PetRuleStepKind) => void;
	onMoveStep: (stepIndex: number, delta: -1 | 1) => void;
	onDeleteStep: (stepUid: string) => void;
	onPatchStep: (stepUid: string, patch: Partial<EditorStep>) => void;
	onSwitchStepKind?: (stepUid: string, nextKind: PetRuleStepKind) => void;
}

export function RuleStepsEditor({
	ruleId,
	phase,
	allowInteractive = false,
	allowUntilStateExit = false,
	totalRuleSteps,
	steps,
	modelLabels,
	playablePerformances,
	allItems,
	equippableItems,
	categories,
	allRuleChoices,
	voicePack,
	assetCatalog,
	playingRuleId,
	playingPhase,
	playingPhaseStepIndex,
	onAddStep,
	onMoveStep,
	onDeleteStep,
	onPatchStep,
	onSwitchStepKind,
}: RuleStepsEditorProps) {
	const [activePicker, setActivePicker] = useState<ActiveStepPicker>(null);
	const [expandedStepUid, setExpandedStepUid] = useState<string | null>(
		() => steps[0]?._uid ?? null,
	);
	const [expandAll, setExpandAll] = useState(false);
	const [prevRuleId, setPrevRuleId] = useState(ruleId);
	const [prevStepCount, setPrevStepCount] = useState(steps.length);
	if (prevRuleId !== ruleId) {
		setPrevRuleId(ruleId);
		setActivePicker(null);
		setExpandAll(false);
		setExpandedStepUid(steps[0]?._uid ?? null);
		setPrevStepCount(steps.length);
	} else if (steps.length !== prevStepCount) {
		const grew = steps.length > prevStepCount;
		setPrevStepCount(steps.length);
		if (grew && steps.length > 0) {
			setExpandedStepUid(steps[steps.length - 1]?._uid ?? null);
		} else if (expandedStepUid && !steps.some((s) => s._uid === expandedStepUid)) {
			setExpandedStepUid(steps[0]?._uid ?? null);
		}
	}

	const resolvedExpandedUid =
		expandedStepUid && steps.some((s) => s._uid === expandedStepUid) ? expandedStepUid : null;

	const { fixedDurationMs, interactiveCount, moveCount, untilExitCount } =
		summarizePhaseStepMetrics(steps);
	const canAddMore = totalRuleSteps < PET_RULE_MAX_STEPS;
	const canDeleteStep = totalRuleSteps > 1;
	const voiceSlots = voicePack?.slots ?? [];
	const pickerStep = activePicker
		? (steps.find((s) => s._uid === activePicker.stepUid) ?? null)
		: null;

	function patchInteractiveConfig(
		step: EditorStep,
		updater: (prev: EditorInteractiveStepConfig) => EditorInteractiveStepConfig,
	) {
		const current = step.interactive ?? createDefaultInteractiveConfig("tap_accelerate");
		onPatchStep(step._uid, { interactive: updater(current) });
	}
	function patchMoveConfig(
		step: EditorStep,
		updater: (prev: PetMoveStepConfig) => PetMoveStepConfig,
	) {
		const current = step.move ?? createDefaultMoveConfig("horizontal");
		onPatchStep(step._uid, { move: updater(current) });
	}
	function toggleStepExpanded(uid: string) {
		if (steps.length <= 1) {
			return;
		}
		if (expandAll) {
			setExpandAll(false);
			setExpandedStepUid(uid);
			return;
		}
		setExpandedStepUid((prev) => (prev === uid ? null : uid));
	}

	const stepLimitTip = canAddMore
		? undefined
		: `单条规则「触发中 + 触发后」合计最多 ${PET_RULE_MAX_STEPS} 步`;
	const kindChoices: readonly { kind: PetRuleStepKind; label: string }[] = [
		{ kind: "perform", label: "剧场播片" },
		{ kind: "move", label: "🚶 桌面移动" },
		...(allowInteractive ? ([{ kind: "interactive", label: "持续互动玩法" }] as const) : []),
	];
	return (
		<div className={phase === "active" ? "zine-dashed-top space-y-2.5 pt-3" : "space-y-2.5"}>
			<div className="flex flex-wrap items-center justify-between gap-2">
				<div className="space-y-0.5">
					<div className="flex flex-wrap items-center gap-1.5">
						<span className="font-extrabold">
							{phase === "active"
								? `③ 触发中 · 演出与持续互动步骤条（本段 ${steps.length} 步）`
								: `触发后收尾步骤条 · 播片与桌面移动（本段 ${steps.length} 步）`}
						</span>
						{phase === "active" && <ZineStamp label="播完锁定 · 不可打断" tone="neutral" />}
						<ZineTicket label={`全规则 ${totalRuleSteps}/${PET_RULE_MAX_STEPS} 步`} />
						{fixedDurationMs > 0 && (
							<ZineTicket label={`时长 ${formatDurationSeconds(fixedDurationMs)}`} />
						)}
						{untilExitCount > 0 && (
							<ZineStamp label={`含 ${untilExitCount} 步持续到状态结束`} tone="info" />
						)}
						{interactiveCount > 0 && (
							<ZineStamp label={`含 ${interactiveCount} 步持续互动`} tone="info" />
						)}
						{moveCount > 0 && <ZineStamp label={`含 ${moveCount} 步桌面移动`} tone="warning" />}
					</div>
					<div className="text-[10px]" style={{ color: "var(--zine-paper-fg-2)" }}>
						{phase === "active"
							? "执行期间锁定互斥（不被戳、投喂、绕圈等新互动打断），保证完整播完并结算；若需命中瞬间立即改状态并允许随时打断，可将此段留空并在「④ 触发后」编排"
							: "在「触发中」自然完成且上方状态结算生效后播放；收尾期间可随时被新的主动互动打断切入下一动作，被动触发仍等待播完；可留空"}
					</div>
				</div>

				<div className="flex flex-wrap items-center gap-1.5">
					{steps.length > 1 && (
						<button
							type="button"
							onClick={() => setExpandAll((v) => !v)}
							className="rounded-md border border-current/20 px-2 py-1 text-[10px] font-bold opacity-75 transition hover:border-amber-500 hover:opacity-100"
						>
							{expandAll ? "单步展开" : "全部展开"}
						</button>
					)}
					<ZineButton
						variant="default"
						size="sm"
						disabled={!canAddMore}
						title={stepLimitTip}
						onClick={() => onAddStep("perform")}
					>
						{allowInteractive ? "+ 添加剧场播片" : "+ 添加收尾播片"}
					</ZineButton>
					<ZineButton
						variant="default"
						size="sm"
						disabled={!canAddMore}
						title={stepLimitTip}
						onClick={() => onAddStep("move")}
					>
						+ 添加桌面移动
					</ZineButton>
					{allowInteractive && (
						<ZineButton
							variant="primary"
							size="sm"
							disabled={!canAddMore}
							title={stepLimitTip}
							onClick={() => onAddStep("interactive")}
						>
							+ 添加持续互动玩法
						</ZineButton>
					)}
				</div>
			</div>

			{!canAddMore && (
				<div
					className="rounded-lg px-2.5 py-1.5 text-[11px] font-semibold"
					style={{
						background: "var(--color-warning-light)",
						color: "var(--color-warning-text)",
						border: "1px solid var(--color-amber-400)",
					}}
				>
					已达单条规则步骤上限：触发中与触发后合计最多 {PET_RULE_MAX_STEPS} 步。
				</div>
			)}

			{steps.length === 0 ? (
				<div
					className="rounded-xl border border-dashed border-current/20 px-3 py-3 text-[11px]"
					style={{ color: "var(--zine-paper-fg-2)" }}
				>
					{phase === "active"
						? totalRuleSteps === 0
							? "当前规则还没有任何步骤，请添加剧场播片或持续互动玩法（触发中与触发后合计至少 1 步）。"
							: "当前「触发中」为空——命中后将直接进入「④ 触发后」执行状态变化并播放收尾步骤。"
						: totalRuleSteps === 0
							? "当前规则还没有任何步骤，请至少在「触发中」或此处添加 1 个步骤。"
							: "当前无收尾播片——触发后仅执行上方状态变化即结束。"}
				</div>
			) : (
				<div className="space-y-2">
					{steps.map((step, idx) => {
						const vm = buildStepViewModel(
							step,
							allowInteractive,
							assetCatalog,
							playablePerformances,
							allItems,
							equippableItems,
							voiceSlots,
							modelLabels,
						);
						const { isInteractive, interactiveCfg, isMove, moveCfg } = vm;
						const isCurrentPlayingStep =
							playingRuleId === ruleId && playingPhase === phase && playingPhaseStepIndex === idx;
						const isExpanded = expandAll || steps.length === 1 || resolvedExpandedUid === step._uid;
						const stepAllowsUntilStateExit =
							allowUntilStateExit && phase === "active" && idx === steps.length - 1;
						return (
							<div
								key={step._uid}
								className="rounded-xl border transition"
								style={getStepCardSurfaceStyle(isCurrentPlayingStep, vm, isExpanded)}
							>
								{/* Step Header */}
								<div className="flex items-center justify-between gap-2 px-2.5 py-2">
									<button
										type="button"
										aria-expanded={isExpanded}
										onClick={() => toggleStepExpanded(step._uid)}
										className="flex min-w-0 flex-1 items-center gap-1.5 text-left focus:outline-none"
									>
										<ZineStamp
											label={`第 ${idx + 1} 步`}
											tone={isCurrentPlayingStep ? "success" : "primary"}
										/>
										{isInteractive && interactiveCfg ? (
											<ZineStamp
												label={`持续互动 · ${formatInteractiveModeLabel(interactiveCfg.mode)}`}
												tone="info"
											/>
										) : isMove && moveCfg ? (
											<>
												<ZineStamp label="🚶 桌面移动" tone="warning" />
												<span className="shrink-0 font-mono text-[11px] font-bold opacity-80">
													{formatMoveStepSummary(moveCfg)}
												</span>
											</>
										) : isUntilStateExitStep(step) ? (
											<ZineStamp label="持续到状态结束" tone="info" />
										) : (
											<span className="shrink-0 font-mono text-[11px] font-bold opacity-80">
												{formatDurationSeconds(step.durationMs ?? 2500)}
											</span>
										)}
										{isCurrentPlayingStep && <ZineStamp label="播放中" tone="success" />}
										{vm.extraMissingRefs.length > 0 && (
											<ZineStamp label={`缺 ${vm.extraMissingRefs.length} 项`} tone="warning" />
										)}
										{!isExpanded && (
											<span
												className="min-w-0 flex-1 truncate text-[11px]"
												style={{ color: "var(--zine-paper-fg-2)" }}
												title={vm.summaryParts.join(" · ") || "空白步骤"}
											>
												{vm.summaryParts.length > 0
													? vm.summaryParts.join(" · ")
													: "未配置动作或台词"}
											</span>
										)}
									</button>

									<div className="flex shrink-0 items-center gap-1">
										<button
											type="button"
											disabled={idx === 0}
											onClick={() => onMoveStep(idx, -1)}
											className="flex h-6 w-6 items-center justify-center rounded border border-current/20 text-[10px] font-bold disabled:opacity-35"
											title="上移步骤"
										>
											↑
										</button>
										<button
											type="button"
											disabled={idx === steps.length - 1}
											onClick={() => onMoveStep(idx, 1)}
											className="flex h-6 w-6 items-center justify-center rounded border border-current/20 text-[10px] font-bold disabled:opacity-35"
											title="下移步骤"
										>
											↓
										</button>
										<button
											type="button"
											disabled={!canDeleteStep}
											onClick={() => onDeleteStep(step._uid)}
											className="h-6 rounded border border-rose-500/40 px-1.5 text-[10px] font-bold text-rose-600 disabled:opacity-35"
											title={canDeleteStep ? "删除该步骤" : "触发中与触发后至少合计保留 1 个步骤"}
										>
											删
										</button>
										{steps.length > 1 && (
											<button
												type="button"
												onClick={() => toggleStepExpanded(step._uid)}
												aria-label={isExpanded ? "收起步骤" : "展开步骤"}
												className="flex h-6 w-6 items-center justify-center rounded border border-current/20 text-[10px] font-bold opacity-75 hover:opacity-100"
											>
												{isExpanded ? "▴" : "▾"}
											</button>
										)}
									</div>
								</div>
								{isExpanded && (
									<div className="zine-dashed-top space-y-3 px-3 pb-3 pt-2.5">
										{onSwitchStepKind && (
											<div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-current/15 bg-black/[0.02] px-2.5 py-1.5">
												<span className="text-[11px] font-bold">步骤类型</span>
												<div className="flex flex-wrap items-center gap-1">
													{kindChoices.map((choice) => {
														const active =
															choice.kind === "interactive"
																? isInteractive
																: choice.kind === "move"
																	? isMove
																	: !isInteractive && !isMove;
														return (
															<button
																key={choice.kind}
																type="button"
																onClick={() => onSwitchStepKind(step._uid, choice.kind)}
																className={`rounded-md border px-2.5 py-0.5 text-[10px] font-bold transition ${
																	active
																		? "border-amber-500 bg-amber-400/25 text-amber-950"
																		: "border-current/20 opacity-75 hover:opacity-100"
																}`}
															>
																{choice.label}
															</button>
														);
													})}
												</div>
											</div>
										)}
										{isInteractive && interactiveCfg ? (
											<InteractiveStepForm
												step={step}
												stepIndex={idx}
												interactiveCfg={interactiveCfg}
												vm={vm}
												onPatchStep={onPatchStep}
												onPatchInteractiveConfig={patchInteractiveConfig}
												onOpenPicker={setActivePicker}
											/>
										) : isMove && moveCfg ? (
											<MoveStepForm
												step={step}
												stepIndex={idx}
												moveCfg={moveCfg}
												vm={vm}
												onPatchStep={onPatchStep}
												onPatchMoveConfig={patchMoveConfig}
												onOpenPicker={setActivePicker}
											/>
										) : (
											<PerformStepForm
												ruleId={ruleId}
												step={step}
												stepIndex={idx}
												allowUntilStateExit={stepAllowsUntilStateExit}
												categories={categories}
												allRuleChoices={allRuleChoices}
												vm={vm}
												onPatchStep={onPatchStep}
												onOpenPicker={setActivePicker}
											/>
										)}
										{vm.extraMissingRefs.length > 0 && (
											<div
												className="rounded-lg px-2.5 py-1.5 text-[11px] font-semibold leading-relaxed"
												style={{
													background: "var(--color-warning-light)",
													color: "var(--color-warning-text)",
													border: "1px solid var(--color-amber-400)",
												}}
											>
												<div className="font-extrabold">
													素材检查提示（缺失项会自动跳过，不影响运行）：
												</div>
												<ul className="mt-0.5 list-disc pl-4">
													{vm.extraMissingRefs.map((ref) => (
														<li key={ref}>{formatMissingRefNotice(ref, modelLabels)}</li>
													))}
												</ul>
											</div>
										)}
									</div>
								)}
							</div>
						);
					})}
				</div>
			)}
			<StepPickerModals
				activePicker={activePicker}
				pickerStep={pickerStep}
				playablePerformances={playablePerformances}
				modelLabels={modelLabels}
				allItems={allItems}
				equippableItems={equippableItems}
				categories={categories}
				voicePack={voicePack}
				onPatchStep={onPatchStep}
				onPatchInteractiveConfig={patchInteractiveConfig}
				onClose={() => setActivePicker(null)}
			/>
		</div>
	);
}
