import {
	DEFAULT_MOVE_DURATION_MS,
	DEFAULT_MOVE_MOTION_STYLE,
	DEFAULT_MOVE_SPEED_PX,
	MAX_MOVE_DISTANCE_PX,
	MAX_MOVE_DURATION_MS,
	MAX_MOVE_SPEED_PX,
	MIN_MOVE_DISTANCE_PX,
	MIN_MOVE_DURATION_MS,
	MIN_MOVE_SPEED_PX,
	PET_RULE_STEP_BUBBLE_MAX_RUNES,
	type PetMoveMotionStyle,
	type PetMoveStepConfig,
	type PetMoveStepDirection,
	type PetMoveStepMode,
	isVideoFrameMime,
} from "@muxiaokui/shared";
import { StudioPickerField } from "../../StudioPickerModal";
import { NumericDraftInput } from "../RuleTriggerForm";
import type { EditorStep } from "../ruleTemplates";
import { StepEquipItemsField } from "./StepEquipItemsField";
import type { ActiveStepPicker, StepViewModel } from "./StepPickerModals";
import {
	MOVE_DIRECTION_OPTIONS,
	MOVE_MODE_OPTIONS,
	MOVE_MOTION_STYLE_OPTIONS,
	adaptMoveConfigForMode,
	parseOptionalMoveDistancePx,
	patchMoveDistanceRange,
} from "./moveStepTemplates";

const FIELD_CLS =
	"h-8 w-full rounded-lg border border-current/20 bg-transparent px-2.5 text-xs focus:border-amber-500 focus:outline-none";

export interface MoveStepFormProps {
	step: EditorStep;
	stepIndex: number;
	moveCfg: PetMoveStepConfig;
	vm: StepViewModel;
	onPatchStep: (stepUid: string, patch: Partial<EditorStep>) => void;
	onPatchMoveConfig: (
		step: EditorStep,
		updater: (prev: PetMoveStepConfig) => PetMoveStepConfig,
	) => void;
	onOpenPicker: (picker: ActiveStepPicker) => void;
}

export function MoveStepForm({
	step,
	stepIndex,
	moveCfg,
	vm,
	onPatchStep,
	onPatchMoveConfig,
	onOpenPicker,
}: MoveStepFormProps) {
	const {
		matchedPerformance,
		performanceMissingFromCatalog,
		performanceMeta,
		matchedVoiceSlot,
		readyVoiceCount,
		bubbleRunes,
	} = vm;
	const firstPerfFrame = matchedPerformance?.frames[0];
	const speedPx = moveCfg.speedPx ?? DEFAULT_MOVE_SPEED_PX;
	const durationMs = moveCfg.durationMs ?? DEFAULT_MOVE_DURATION_MS;
	const distFields = [
		{
			bound: "min" as const,
			id: "min-dist",
			label: "最短距离（px，可选）",
			val: moveCfg.minDistancePx,
		},
		{
			bound: "max" as const,
			id: "max-dist",
			label: "最长距离（px，可选）",
			val: moveCfg.maxDistancePx,
		},
	];

	return (
		<div className="space-y-2.5">
			<div className="rounded-lg border border-emerald-500/35 bg-emerald-500/10 px-2.5 py-1.5 text-[11px] leading-snug">
				无进度条弹窗，窗口严格按下方选择的移动轨迹（平稳滑行 /
				蹦跳移动）移动；可选「人物演出」里的行走/跑步动画（自动左右镜像并按速度调帧率），留空则保持
				Live2D 本体姿态，玩家随时互动可立即打断（放「触发后」阶段）。
			</div>

			<div className="grid gap-x-2.5 gap-y-2 rounded-xl border border-current/15 bg-white/45 p-2.5 sm:grid-cols-2">
				<label className="min-w-0 space-y-1">
					<span className="block text-[11px] font-bold">移动模式</span>
					<select
						aria-label={`第 ${stepIndex + 1} 步选择移动模式`}
						value={moveCfg.mode}
						onChange={(e) =>
							onPatchStep(step._uid, {
								move: adaptMoveConfigForMode(moveCfg, e.target.value as PetMoveStepMode),
							})
						}
						className={FIELD_CLS}
					>
						{MOVE_MODE_OPTIONS.map((opt) => (
							<option key={opt.value} value={opt.value}>
								{opt.label}
							</option>
						))}
					</select>
				</label>

				{moveCfg.mode === "horizontal" && (
					<label className="min-w-0 space-y-1">
						<span className="block text-[11px] font-bold">水平方向</span>
						<select
							aria-label={`第 ${stepIndex + 1} 步选择水平方向`}
							value={moveCfg.direction ?? "random"}
							onChange={(e) =>
								onPatchMoveConfig(step, (prev) => ({
									...prev,
									direction: e.target.value as PetMoveStepDirection,
								}))
							}
							className={FIELD_CLS}
						>
							{MOVE_DIRECTION_OPTIONS.map((opt) => (
								<option key={opt.value} value={opt.value}>
									{opt.label}
								</option>
							))}
						</select>
					</label>
				)}

				<label className="min-w-0 space-y-1">
					<span className="block text-[11px] font-bold">移动轨迹</span>
					<select
						aria-label={`第 ${stepIndex + 1} 步选择移动轨迹`}
						value={moveCfg.motionStyle ?? DEFAULT_MOVE_MOTION_STYLE}
						onChange={(e) =>
							onPatchMoveConfig(step, (prev) => ({
								...prev,
								motionStyle: e.target.value as PetMoveMotionStyle,
							}))
						}
						className={FIELD_CLS}
					>
						{MOVE_MOTION_STYLE_OPTIONS.map((opt) => (
							<option key={opt.value} value={opt.value}>
								{opt.label}
							</option>
						))}
					</select>
				</label>

				<div className="min-w-0 space-y-1">
					<label htmlFor={`${step._uid}-move-speed`} className="block text-[11px] font-bold">
						移动速度（px/s，{MIN_MOVE_SPEED_PX}~{MAX_MOVE_SPEED_PX}）
					</label>
					<NumericDraftInput
						id={`${step._uid}-move-speed`}
						syncKey={`${step._uid}:move:speedPx`}
						value={speedPx}
						min={MIN_MOVE_SPEED_PX}
						max={MAX_MOVE_SPEED_PX}
						integer
						onCommit={(v) => onPatchMoveConfig(step, (prev) => ({ ...prev, speedPx: v }))}
					/>
				</div>

				<div className="min-w-0 space-y-1">
					<label htmlFor={`${step._uid}-move-duration`} className="block text-[11px] font-bold">
						持续时长（秒，{MIN_MOVE_DURATION_MS / 1000}~{MAX_MOVE_DURATION_MS / 1000}）
					</label>
					<NumericDraftInput
						id={`${step._uid}-move-duration`}
						syncKey={`${step._uid}:move:durationMs`}
						value={durationMs / 1000}
						min={MIN_MOVE_DURATION_MS / 1000}
						max={MAX_MOVE_DURATION_MS / 1000}
						integer={false}
						decimals={1}
						onCommit={(s) =>
							onPatchMoveConfig(step, (prev) => ({ ...prev, durationMs: Math.round(s * 1000) }))
						}
					/>
				</div>

				{distFields.map((f) => {
					const initial = f.val != null ? String(Math.round(f.val)) : "";
					return (
						<div key={f.bound} className="min-w-0 space-y-1">
							<label htmlFor={`${step._uid}-move-${f.id}`} className="block text-[11px] font-bold">
								{f.label}
							</label>
							<input
								key={`${step._uid}:move:${f.bound}:${initial}`}
								id={`${step._uid}-move-${f.id}`}
								type="text"
								inputMode="numeric"
								defaultValue={initial}
								placeholder={`不限（${MIN_MOVE_DISTANCE_PX}~${MAX_MOVE_DISTANCE_PX}）`}
								onBlur={(e) => {
									const parsed = parseOptionalMoveDistancePx(e.currentTarget.value);
									if (parsed === null) {
										e.currentTarget.value = initial;
										return;
									}
									e.currentTarget.value = parsed != null ? String(parsed) : "";
									onPatchMoveConfig(step, (prev) => patchMoveDistanceRange(prev, f.bound, parsed));
								}}
								onKeyDown={(e) => {
									if (e.key === "Enter") {
										e.currentTarget.blur();
									}
								}}
								className={`${FIELD_CLS} font-mono`}
							/>
						</div>
					);
				})}
			</div>

			<div className="grid gap-x-2.5 gap-y-2 sm:grid-cols-2">
				<div className="min-w-0 space-y-1 sm:col-span-2">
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
					selectedIds={vm.selectedEquipIds}
					matchedItems={vm.matchedEquipItems}
					orphanIds={vm.orphanEquipIds}
					onOpen={() => onOpenPicker({ kind: "equip", stepUid: step._uid })}
					onChangeIds={(nextIds) => onPatchStep(step._uid, { equipItemIds: nextIds })}
				/>

				<div className="min-w-0 space-y-1">
					<span className="block text-[11px] font-bold">播放配音台词（可选）</span>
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
						step.voiceSlot ? "留空则跟随配音行的气泡文字，填写可覆盖" : "如：去那边溜达一圈～"
					}
					className={FIELD_CLS}
				/>
			</label>
		</div>
	);
}
