import {
	PET_RULE_QUICK_ACTION_LABEL_MAX_RUNES,
	PET_RULE_STEP_BUBBLE_MAX_RUNES,
	PET_RULE_STEP_DURATION_MAX_MS,
	PET_RULE_STEP_DURATION_MIN_MS,
	type PetItemCategory,
	type PetItemCategorySpec,
	type PetQuickAction,
	isUntilStateExitStep,
	isVideoFrameMime,
} from "@muxiaokui/shared";
import { StudioPickerField } from "../../StudioPickerModal";
import { NumericDraftInput } from "../RuleTriggerForm";
import {
	type EditorStep,
	QUICK_ACTION_TYPE_OPTIONS,
	buildItemCategoryOptions,
} from "../ruleTemplates";
import { StepEquipItemsField } from "./StepEquipItemsField";
import type { ActiveStepPicker, StepViewModel } from "./StepPickerModals";

export interface PerformStepFormProps {
	ruleId: string;
	step: EditorStep;
	stepIndex: number;
	allowUntilStateExit?: boolean;
	categories?: readonly PetItemCategorySpec[];
	allRuleChoices: readonly { id: string; name: string }[];
	vm: StepViewModel;
	onPatchStep: (stepUid: string, patch: Partial<EditorStep>) => void;
	onOpenPicker: (picker: ActiveStepPicker) => void;
}

export function PerformStepForm({
	ruleId,
	step,
	stepIndex,
	allowUntilStateExit = false,
	categories,
	allRuleChoices,
	vm,
	onPatchStep,
	onOpenPicker,
}: PerformStepFormProps) {
	const {
		matchedPerformance,
		performanceMissingFromCatalog,
		performanceMeta,
		selectedEquipIds,
		matchedEquipItems,
		orphanEquipIds,
		matchedVoiceSlot,
		readyVoiceCount,
		bubbleRunes,
		qaLabelRunes,
	} = vm;
	const firstPerfFrame = matchedPerformance?.frames[0];
	const quickAction = step.quickAction;
	const quickActionType = quickAction?.type ?? "";
	const isUntilStateExit = isUntilStateExitStep(step);

	return (
		<>
			{/* Row 1–4: Core Playback Controls (2-column h-8 grid) */}
			<div className="grid gap-x-2.5 gap-y-2 sm:grid-cols-2">
				<div className="min-w-0 space-y-1">
					<div className="flex flex-wrap items-center justify-between gap-1">
						<label htmlFor={`${step._uid}-duration`} className="text-[11px] font-bold">
							{isUntilStateExit ? "持续方式" : "持续时长（秒）"}
						</label>
						<div className="inline-flex items-center gap-1">
							<button
								type="button"
								onClick={() => {
									if (isUntilStateExit) {
										onPatchStep(step._uid, {
											durationMode: undefined,
											durationMs:
												step.durationMs != null && step.durationMs >= PET_RULE_STEP_DURATION_MIN_MS
													? step.durationMs
													: 2500,
										});
									}
								}}
								className={`rounded border px-1.5 py-0.5 text-[10px] font-bold transition ${
									!isUntilStateExit
										? "border-amber-500 bg-amber-400/25 text-amber-950"
										: "border-current/20 opacity-70 hover:opacity-100"
								}`}
							>
								固定时长
							</button>
							<button
								type="button"
								disabled={!allowUntilStateExit}
								title={
									allowUntilStateExit
										? "持续循环播片，直到离开当前持续状态时自动收尾"
										: "仅当全部触发来源为持续状态（贴边偷看 / 吸附底边 / 空中抛飞 / AI 状态）且为「触发中」最后一步时可用"
								}
								onClick={() => {
									if (!isUntilStateExit && allowUntilStateExit) {
										onPatchStep(step._uid, {
											durationMode: "until_state_exit",
											durationMs: undefined,
										});
									}
								}}
								className={`rounded border px-1.5 py-0.5 text-[10px] font-bold transition ${
									isUntilStateExit
										? "border-amber-500 bg-amber-400/25 text-amber-950"
										: "border-current/20 opacity-70 hover:opacity-100 disabled:cursor-not-allowed disabled:opacity-35"
								}`}
							>
								持续到状态结束
							</button>
						</div>
					</div>
					{isUntilStateExit ? (
						<div className="flex h-8 items-center rounded-lg border border-amber-500/40 bg-amber-400/15 px-2.5 text-[11px] font-semibold text-amber-950">
							持续循环直到离开触发状态自动收尾
						</div>
					) : (
						<NumericDraftInput
							id={`${step._uid}-duration`}
							syncKey={`${step._uid}:durationMs`}
							value={(step.durationMs ?? 2500) / 1000}
							min={PET_RULE_STEP_DURATION_MIN_MS / 1000}
							max={PET_RULE_STEP_DURATION_MAX_MS / 1000}
							integer={false}
							decimals={3}
							className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2.5 font-mono text-xs focus:border-amber-500 focus:outline-none"
							onCommit={(nextSec) =>
								onPatchStep(step._uid, { durationMs: Math.round(nextSec * 1000) })
							}
						/>
					)}
				</div>

				<div className="min-w-0 space-y-1">
					<span className="block text-[11px] font-bold">播放配音台词</span>
					<StudioPickerField
						ariaLabel={`第 ${stepIndex + 1} 步选择配音台词`}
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

				<div className="min-w-0 space-y-1">
					<span className="block text-[11px] font-bold">播放演出（可选）</span>
					<StudioPickerField
						ariaLabel={`第 ${stepIndex + 1} 步选择播放演出`}
						placeholder="不切换（保持待机原样）"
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
					selectedIds={selectedEquipIds}
					matchedItems={matchedEquipItems}
					orphanIds={orphanEquipIds}
					onOpen={() => onOpenPicker({ kind: "equip", stepUid: step._uid })}
					onChangeIds={(nextIds) => onPatchStep(step._uid, { equipItemIds: nextIds })}
				/>
			</div>
			<label className="block space-y-1">
				<div className="flex items-center justify-between gap-2 text-[11px]">
					<span className="font-bold">头顶气泡台词（留空跟随配音行的气泡文字）</span>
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
					placeholder={
						step.voiceSlot ? "留空则跟随配音行的气泡文字，填写可覆盖" : "输入头顶气泡显示的文字"
					}
					className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2.5 text-xs focus:border-amber-500 focus:outline-none"
				/>
			</label>

			<div className="grid gap-2 sm:grid-cols-2">
				<label className="min-w-0 space-y-1">
					<span className="block text-[11px] font-bold">气泡附带按钮</span>
					<select
						value={quickActionType}
						onChange={(e) => {
							const nextType = e.target.value as "" | PetQuickAction["type"];
							if (!nextType) {
								onPatchStep(step._uid, { quickAction: undefined });
								return;
							}
							const preset = QUICK_ACTION_TYPE_OPTIONS.find((o) => o.type === nextType);
							const label = preset?.defaultLabel || "确定";
							let nextAction: PetQuickAction;
							if (nextType === "open_inventory") {
								nextAction = {
									type: "open_inventory",
									category: "food",
									label,
								};
							} else if (nextType === "trigger_rule") {
								const firstOther = allRuleChoices.find((r) => r.id !== ruleId);
								nextAction = {
									type: "trigger_rule",
									ruleId: firstOther?.id ?? allRuleChoices[0]?.id ?? "",
									label,
								};
							} else {
								nextAction = { type: "dismiss", label };
							}
							onPatchStep(step._uid, { quickAction: nextAction });
						}}
						className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2 text-xs focus:border-amber-500 focus:outline-none"
					>
						{QUICK_ACTION_TYPE_OPTIONS.map((opt) => (
							<option key={opt.type || "none"} value={opt.type}>
								{opt.label}
							</option>
						))}
					</select>
				</label>

				{quickAction && (
					<label className="min-w-0 space-y-1">
						<div className="flex items-center justify-between text-[11px]">
							<span className="font-bold">按钮文案</span>
							<span
								className={`font-mono text-[10px] ${
									qaLabelRunes > PET_RULE_QUICK_ACTION_LABEL_MAX_RUNES
										? "font-bold text-rose-600"
										: "opacity-65"
								}`}
							>
								{qaLabelRunes}/{PET_RULE_QUICK_ACTION_LABEL_MAX_RUNES}
							</span>
						</div>
						<input
							type="text"
							value={quickAction.label}
							onChange={(e) =>
								onPatchStep(step._uid, {
									quickAction: { ...quickAction, label: e.target.value },
								})
							}
							placeholder={`1~${PET_RULE_QUICK_ACTION_LABEL_MAX_RUNES} 字符`}
							className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2.5 text-xs focus:border-amber-500 focus:outline-none"
						/>
					</label>
				)}

				{quickAction?.type === "open_inventory" && (
					<label className="min-w-0 space-y-1 sm:col-span-2">
						<span className="block text-[11px] font-bold">默认打开物品分页</span>
						<select
							value={quickAction.category ?? ""}
							onChange={(e) =>
								onPatchStep(step._uid, {
									quickAction: {
										...quickAction,
										category: (e.target.value || undefined) as PetItemCategory | undefined,
									},
								})
							}
							className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2 text-xs focus:border-amber-500 focus:outline-none"
						>
							{buildItemCategoryOptions(categories, true).map((opt) => (
								<option key={opt.value || "default"} value={opt.value}>
									{opt.value ? opt.label : "上次分页"}
								</option>
							))}
						</select>
					</label>
				)}

				{quickAction?.type === "trigger_rule" && (
					<label className="min-w-0 space-y-1 sm:col-span-2">
						<span className="block text-[11px] font-bold">跳转目标规则</span>
						<select
							value={quickAction.ruleId ?? ""}
							onChange={(e) =>
								onPatchStep(step._uid, {
									quickAction: {
										type: "trigger_rule",
										ruleId: e.target.value,
										label: quickAction.label,
									},
								})
							}
							className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2 text-xs focus:border-amber-500 focus:outline-none"
						>
							<option value="">请选择目标规则</option>
							{quickAction.ruleId && !allRuleChoices.some((r) => r.id === quickAction.ruleId) && (
								<option value={quickAction.ruleId}>⚠ 已移除的规则：{quickAction.ruleId}</option>
							)}
							{allRuleChoices.map((r) => (
								<option key={r.id} value={r.id}>
									{r.name}（{r.id}）
								</option>
							))}
						</select>
					</label>
				)}
			</div>
		</>
	);
}
