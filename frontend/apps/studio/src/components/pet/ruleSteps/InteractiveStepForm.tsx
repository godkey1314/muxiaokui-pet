import {
	INTERACTIVE_ALLOWED_METRICS,
	INTERACTIVE_METRIC_LIMITS,
	INTERACTIVE_SAFETY_MAX_DURATION_SEC,
	PET_INTERACTIVE_EXIT_CONDITIONS_MAX,
	PET_RULE_STEP_BUBBLE_MAX_RUNES,
	type PetInteractiveExitMode,
	type PetInteractiveLocalMetric,
	isVideoFrameMime,
} from "@muxiaokui/shared";
import { StudioPickerField } from "../../StudioPickerModal";
import { ZineButton } from "../../ZineUI";
import { NumericDraftInput } from "../RuleTriggerForm";
import {
	type EditorInteractiveExitCondition,
	type EditorInteractiveStepConfig,
	type EditorStep,
	INTERACTIVE_METRIC_META,
	createDefaultInteractiveExitCondition,
} from "../ruleTemplates";
import { InteractiveModeParamsSection } from "./InteractiveModeParamsSection";
import { StepEquipItemsField } from "./StepEquipItemsField";
import type { ActiveStepPicker, StepViewModel } from "./StepPickerModals";

export interface InteractiveStepFormProps {
	step: EditorStep;
	stepIndex: number;
	interactiveCfg: EditorInteractiveStepConfig;
	vm: StepViewModel;
	onPatchStep: (stepUid: string, patch: Partial<EditorStep>) => void;
	onPatchInteractiveConfig: (
		step: EditorStep,
		updater: (prev: EditorInteractiveStepConfig) => EditorInteractiveStepConfig,
	) => void;
	onOpenPicker: (picker: ActiveStepPicker) => void;
}

export function InteractiveStepForm({
	step,
	stepIndex,
	interactiveCfg,
	vm,
	onPatchStep,
	onPatchInteractiveConfig,
	onOpenPicker,
}: InteractiveStepFormProps) {
	const {
		matchedPerformance,
		performanceMissingFromCatalog,
		performanceMeta,
		selectedEquipIds,
		matchedEquipItems,
		orphanEquipIds,
		matchedCursorItem,
		cursorItemMissing,
		matchedVoiceSlot,
		readyVoiceCount,
		bubbleRunes,
	} = vm;
	const firstPerfFrame = matchedPerformance?.frames[0];
	const allowedMetrics = INTERACTIVE_ALLOWED_METRICS[interactiveCfg.mode];
	const exitConditions = interactiveCfg.exitConditions;
	const hasElapsedLimit = exitConditions.some((c) => c.metric === "elapsed_sec");

	function handleAddExitCondition() {
		if (exitConditions.length >= PET_INTERACTIVE_EXIT_CONDITIONS_MAX) {
			return;
		}
		const used = new Set(exitConditions.map((c) => c.metric));
		const nextMetric = allowedMetrics.find((m) => !used.has(m)) ?? allowedMetrics[0];
		const created = createDefaultInteractiveExitCondition(nextMetric);
		onPatchInteractiveConfig(step, (prev) => ({
			...prev,
			exitConditions: [...prev.exitConditions, created],
		}));
	}

	function handleUpdateExitCondition(
		condUid: string,
		updater: (prev: EditorInteractiveExitCondition) => EditorInteractiveExitCondition,
	) {
		onPatchInteractiveConfig(step, (prev) => ({
			...prev,
			exitConditions: prev.exitConditions.map((c) => (c._uid === condUid ? updater(c) : c)),
		}));
	}

	function handleRemoveExitCondition(condUid: string) {
		if (exitConditions.length <= 1) {
			return;
		}
		onPatchInteractiveConfig(step, (prev) => ({
			...prev,
			exitConditions: prev.exitConditions.filter((c) => c._uid !== condUid),
		}));
	}

	return (
		<div className="space-y-3">
			<InteractiveModeParamsSection
				stepUid={step._uid}
				stepIndex={stepIndex}
				interactiveCfg={interactiveCfg}
				matchedCursorItem={matchedCursorItem}
				cursorItemMissing={cursorItemMissing}
				onReplaceConfig={(next) => onPatchStep(step._uid, { interactive: next })}
				onPatchConfig={(updater) => onPatchInteractiveConfig(step, updater)}
				onOpenPicker={onOpenPicker}
			/>

			{/* 3. Process Visuals & Opening Voice/Bubble */}
			<div className="grid gap-x-2.5 gap-y-2 sm:grid-cols-2">
				<div className="min-w-0 space-y-1">
					<span className="block text-[11px] font-bold">播放演出（可选）</span>
					<StudioPickerField
						ariaLabel={`第 ${stepIndex + 1} 步选择播放演出`}
						placeholder="留空保持待机原样"
						thumbnailUrl={firstPerfFrame?.url ?? null}
						thumbnailIsVideo={Boolean(
							firstPerfFrame && isVideoFrameMime(firstPerfFrame.mimeType, firstPerfFrame.filename),
						)}
						valueTitle={matchedPerformance?.name ?? null}
						valueMeta={performanceMeta}
						missingWarning={
							performanceMissingFromCatalog && step.performanceId
								? `已移除：${step.performanceId}`
								: null
						}
						onOpen={() => onOpenPicker({ kind: "performance", stepUid: step._uid })}
						onClear={() => onPatchStep(step._uid, { performanceId: undefined })}
					/>
				</div>

				<StepEquipItemsField
					stepIndex={stepIndex}
					label="临时穿戴物品（可选）"
					selectedIds={selectedEquipIds}
					matchedItems={matchedEquipItems}
					orphanIds={orphanEquipIds}
					onOpen={() => onOpenPicker({ kind: "equip", stepUid: step._uid })}
					onChangeIds={(nextIds) => onPatchStep(step._uid, { equipItemIds: nextIds })}
				/>

				<div className="min-w-0 space-y-1 sm:col-span-2">
					<span className="block text-[11px] font-bold">开场配音台词（可选）</span>
					<StudioPickerField
						ariaLabel={`第 ${stepIndex + 1} 步选择开场配音台词`}
						placeholder="不播配音"
						valueTitle={matchedVoiceSlot ? matchedVoiceSlot.label || matchedVoiceSlot.slot : null}
						valueMeta={
							matchedVoiceSlot ? `${readyVoiceCount}/${matchedVoiceSlot.lines.length}` : null
						}
						missingWarning={
							step.voiceSlot && !matchedVoiceSlot ? `已移除：${step.voiceSlot}` : null
						}
						onOpen={() => onOpenPicker({ kind: "voice", stepUid: step._uid })}
						onClear={() => onPatchStep(step._uid, { voiceSlot: undefined })}
					/>
				</div>
			</div>
			<label className="block space-y-1">
				<div className="flex items-center justify-between gap-2 text-[11px]">
					<span className="font-bold">开场气泡台词（留空跟随配音行的气泡文字）</span>
					<span
						className={`shrink-0 font-mono text-[10px] ${
							bubbleRunes > PET_RULE_STEP_BUBBLE_MAX_RUNES
								? "font-bold text-rose-600"
								: "opacity-65"
						}`}
					>
						{bubbleRunes}/{PET_RULE_STEP_BUBBLE_MAX_RUNES}
					</span>
				</div>
				<input
					type="text"
					value={step.bubbleText ?? ""}
					onChange={(e) => onPatchStep(step._uid, { bubbleText: e.target.value })}
					placeholder="如：呼啦圈转起来啦！连续点我越转越快哦～⭕"
					className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2.5 text-xs focus:border-amber-500 focus:outline-none"
				/>
			</label>

			{/* 4. Step-Local Exit Conditions (AND/OR) */}
			<div className="space-y-2 rounded-xl border border-current/15 bg-white/50 p-2.5">
				<div className="flex flex-wrap items-center justify-between gap-2">
					<div>
						<span className="text-[11px] font-extrabold">
							结束条件 · 本步骤私有局部变量（{exitConditions.length}/
							{PET_INTERACTIVE_EXIT_CONDITIONS_MAX}）
						</span>
						<div className="text-[10px]" style={{ color: "var(--zine-paper-fg-2)" }}>
							局部变量仅在本步骤内累加，达成后立即退出进入下一步或「触发后」
						</div>
					</div>
					<ZineButton
						variant="default"
						size="sm"
						disabled={exitConditions.length >= PET_INTERACTIVE_EXIT_CONDITIONS_MAX}
						onClick={handleAddExitCondition}
					>
						+ 添加结束条件
					</ZineButton>
				</div>

				<div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-current/15 bg-black/[0.02] px-2.5 py-1.5">
					<span className="text-[11px] font-bold">退出判定：</span>
					<div className="flex flex-wrap items-center gap-3 text-[11px] font-bold">
						{(
							[
								{ value: "any", label: "满足任一即结束（或）" },
								{ value: "all", label: "全部满足才结束（且）" },
							] as const
						).map((opt) => (
							<label key={opt.value} className="inline-flex cursor-pointer items-center gap-1.5">
								<input
									type="radio"
									name={`${step._uid}-exit-mode`}
									value={opt.value}
									checked={interactiveCfg.exitMode === opt.value}
									onChange={() =>
										onPatchInteractiveConfig(step, (prev) => ({
											...prev,
											exitMode: opt.value as PetInteractiveExitMode,
										}))
									}
								/>
								<span>{opt.label}</span>
							</label>
						))}
					</div>
				</div>

				<div className="space-y-1.5">
					{exitConditions.map((cond) => {
						const metricMeta = INTERACTIVE_METRIC_META[cond.metric];
						const limits = INTERACTIVE_METRIC_LIMITS[cond.metric];
						return (
							<div
								key={cond._uid}
								className="grid items-center gap-1.5 rounded-lg border border-current/15 p-1.5 sm:grid-cols-12"
							>
								<select
									aria-label="局部变量指标"
									value={cond.metric}
									onChange={(e) => {
										const nextMetric = e.target.value as PetInteractiveLocalMetric;
										const nextMeta = INTERACTIVE_METRIC_META[nextMetric];
										handleUpdateExitCondition(cond._uid, (prev) => ({
											...prev,
											metric: nextMetric,
											op: "gte",
											value: nextMeta.defaultValue,
										}));
									}}
									className="h-8 rounded-lg border border-current/20 bg-transparent px-2 text-xs focus:border-amber-500 focus:outline-none sm:col-span-5"
								>
									{!allowedMetrics.includes(cond.metric) && (
										<option value={cond.metric}>
											⚠ 不兼容：{metricMeta?.label ?? cond.metric}
										</option>
									)}
									{allowedMetrics.map((m) => (
										<option key={m} value={m}>
											{INTERACTIVE_METRIC_META[m].label}
										</option>
									))}
								</select>

								<div className="text-center font-mono text-xs font-extrabold opacity-75 sm:col-span-1">
									≥
								</div>

								<div className="flex items-center gap-1.5 sm:col-span-4">
									<NumericDraftInput
										syncKey={`${step._uid}:exit:${cond._uid}:${cond.metric}`}
										ariaLabel={`${metricMeta?.label ?? cond.metric}阈值`}
										value={cond.value}
										min={limits.min}
										max={limits.max}
										integer={limits.integer}
										decimals={limits.integer ? 0 : 2}
										onCommit={(nextVal) =>
											handleUpdateExitCondition(cond._uid, (prev) => ({
												...prev,
												value: nextVal,
											}))
										}
									/>
									<span className="shrink-0 text-[11px] font-bold opacity-75">
										{metricMeta.unit}
									</span>
								</div>

								<div className="flex justify-end sm:col-span-2">
									<button
										type="button"
										disabled={exitConditions.length <= 1}
										onClick={() => handleRemoveExitCondition(cond._uid)}
										title={exitConditions.length <= 1 ? "至少保留 1 条结束条件" : "移除此结束条件"}
										className="rounded border border-rose-500/40 px-2 py-0.5 text-[10px] font-bold text-rose-600 disabled:cursor-not-allowed disabled:opacity-35"
									>
										移除
									</button>
								</div>
							</div>
						);
					})}
				</div>

				{!hasElapsedLimit && (
					<div
						className="rounded-lg px-2.5 py-1.5 text-[10px] font-semibold"
						style={{
							background: "color-mix(in srgb, var(--color-butter-100), transparent 20%)",
							color: "var(--zine-paper-fg-2)",
							border: "1px dashed currentColor",
						}}
					>
						未设置时长上限时，系统默认最长 {INTERACTIVE_SAFETY_MAX_DURATION_SEC}{" "}
						秒自动结束，玩家也可随时打开菜单重置退出。
					</div>
				)}
			</div>
		</div>
	);
}
