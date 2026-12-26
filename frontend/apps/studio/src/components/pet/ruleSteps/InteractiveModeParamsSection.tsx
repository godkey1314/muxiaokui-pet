import {
	DEFAULT_INTERACTIVE_BASE_FPS,
	DEFAULT_INTERACTIVE_CATCH_RADIUS_PX,
	DEFAULT_INTERACTIVE_CHASE_BASE_FPS,
	DEFAULT_INTERACTIVE_CHASE_SPEED_PX,
	DEFAULT_INTERACTIVE_DECAY_PER_SEC,
	DEFAULT_INTERACTIVE_MAX_FPS,
	DEFAULT_INTERACTIVE_TAP_BOOST,
	type PetItemView,
	getPetItemPrimaryImageUrl,
} from "@muxiaokui/shared";
import { StudioPickerField } from "../../StudioPickerModal";
import { NumericDraftInput } from "../RuleTriggerForm";
import {
	type EditorInteractiveStepConfig,
	INTERACTIVE_MODE_OPTIONS,
	adaptInteractiveConfigForMode,
} from "../ruleTemplates";
import type { ActiveStepPicker } from "./StepPickerModals";

export interface InteractiveModeParamsSectionProps {
	stepUid: string;
	stepIndex: number;
	interactiveCfg: EditorInteractiveStepConfig;
	matchedCursorItem: PetItemView | null;
	cursorItemMissing: boolean;
	onReplaceConfig: (next: EditorInteractiveStepConfig) => void;
	onPatchConfig: (
		updater: (prev: EditorInteractiveStepConfig) => EditorInteractiveStepConfig,
	) => void;
	onOpenPicker: (picker: ActiveStepPicker) => void;
}

export function InteractiveModeParamsSection({
	stepUid,
	stepIndex,
	interactiveCfg,
	matchedCursorItem,
	cursorItemMissing,
	onReplaceConfig,
	onPatchConfig,
	onOpenPicker,
}: InteractiveModeParamsSectionProps) {
	return (
		<>
			{/* 1. Interactive Kernel Mode Selector */}
			<div className="space-y-1.5">
				<span className="block text-[11px] font-extrabold">玩法内核</span>
				<div className="grid gap-1.5 sm:grid-cols-3">
					{INTERACTIVE_MODE_OPTIONS.map((opt) => {
						const active = interactiveCfg.mode === opt.mode;
						return (
							<button
								key={opt.mode}
								type="button"
								onClick={() => {
									if (interactiveCfg.mode !== opt.mode) {
										onReplaceConfig(adaptInteractiveConfigForMode(interactiveCfg, opt.mode));
									}
								}}
								className={`rounded-lg border px-2.5 py-1.5 text-left transition ${
									active
										? "border-amber-500 bg-amber-400/20"
										: "border-current/20 opacity-80 hover:opacity-100"
								}`}
							>
								<div className="text-[11px] font-extrabold">{opt.label}</div>
								<div
									className="mt-0.5 text-[10px] leading-snug"
									style={{ color: "var(--zine-paper-fg-2)" }}
								>
									{opt.description}
								</div>
							</button>
						);
					})}
				</div>
			</div>

			{/* 2. Mode-Specific Parameters */}
			<div className="space-y-2 rounded-xl border border-current/15 bg-white/45 p-2.5">
				<span className="block text-[11px] font-extrabold">玩法参数</span>

				{interactiveCfg.mode === "tap_accelerate" &&
					(() => {
						const baseFps = interactiveCfg.baseFps ?? DEFAULT_INTERACTIVE_BASE_FPS;
						const maxFps = Math.max(baseFps, interactiveCfg.maxFps ?? DEFAULT_INTERACTIVE_MAX_FPS);
						const tapBoost = interactiveCfg.tapBoost ?? DEFAULT_INTERACTIVE_TAP_BOOST;
						const decayPerSec =
							interactiveCfg.decayPerSec != null
								? interactiveCfg.decayPerSec
								: DEFAULT_INTERACTIVE_DECAY_PER_SEC;
						return (
							<div className="grid gap-2 sm:grid-cols-2">
								<div className="min-w-0 space-y-1">
									<label
										htmlFor={`${stepUid}-base-fps`}
										className="block truncate text-[11px] font-bold"
									>
										初始速度（FPS，1~30）
									</label>
									<NumericDraftInput
										id={`${stepUid}-base-fps`}
										syncKey={`${stepUid}:tap:baseFps`}
										value={baseFps}
										min={1}
										max={30}
										integer={false}
										decimals={1}
										onCommit={(nextBase) =>
											onPatchConfig((prev) => ({
												...prev,
												baseFps: nextBase,
												maxFps: Math.max(prev.maxFps ?? DEFAULT_INTERACTIVE_MAX_FPS, nextBase),
											}))
										}
									/>
								</div>
								<div className="min-w-0 space-y-1">
									<label
										htmlFor={`${stepUid}-max-fps`}
										className="block truncate text-[11px] font-bold"
									>
										最快速度（FPS，{baseFps}~60）
									</label>
									<NumericDraftInput
										id={`${stepUid}-max-fps`}
										syncKey={`${stepUid}:tap:maxFps:${baseFps}`}
										value={maxFps}
										min={baseFps}
										max={60}
										integer={false}
										decimals={1}
										onCommit={(nextMax) =>
											onPatchConfig((prev) => ({
												...prev,
												maxFps: nextMax,
											}))
										}
									/>
								</div>
								<div className="min-w-0 space-y-1">
									<label
										htmlFor={`${stepUid}-tap-boost`}
										className="block truncate text-[11px] font-bold"
									>
										每次点击提速（能量/次，0.2~20）
									</label>
									<NumericDraftInput
										id={`${stepUid}-tap-boost`}
										syncKey={`${stepUid}:tap:tapBoost`}
										value={tapBoost}
										min={0.2}
										max={20}
										integer={false}
										decimals={2}
										onCommit={(nextBoost) =>
											onPatchConfig((prev) => ({
												...prev,
												tapBoost: nextBoost,
											}))
										}
									/>
								</div>
								<div className="min-w-0 space-y-1">
									<label
										htmlFor={`${stepUid}-decay`}
										className="block truncate text-[11px] font-bold"
									>
										松手每秒减速（0~20，填 0 不衰减）
									</label>
									<NumericDraftInput
										id={`${stepUid}-decay`}
										syncKey={`${stepUid}:tap:decayPerSec`}
										value={decayPerSec}
										min={0}
										max={20}
										allowZero
										integer={false}
										decimals={2}
										onCommit={(nextDecay) =>
											onPatchConfig((prev) => ({
												...prev,
												decayPerSec: nextDecay,
											}))
										}
									/>
								</div>
							</div>
						);
					})()}

				{interactiveCfg.mode === "timed_performance" && (
					<div className="flex h-8 items-center">
						<label className="inline-flex cursor-pointer items-center gap-2 text-[11px] font-bold">
							<input
								type="checkbox"
								checked={Boolean(interactiveCfg.allowTapCombo)}
								onChange={(e) =>
									onPatchConfig((prev) => ({
										...prev,
										allowTapCombo: e.target.checked,
									}))
								}
							/>
							<span>点击桌宠触发互动反馈（弹性与星光）</span>
						</label>
					</div>
				)}

				{interactiveCfg.mode === "cursor_chase" && (
					<div className="space-y-2">
						<div className="grid gap-2 sm:grid-cols-3">
							<div className="min-w-0 space-y-1">
								<label
									htmlFor={`${stepUid}-chase-speed`}
									className="block truncate text-[11px] font-bold"
								>
									奔跑速度（px/s，80~520）
								</label>
								<NumericDraftInput
									id={`${stepUid}-chase-speed`}
									syncKey={`${stepUid}:chase:speed`}
									value={interactiveCfg.chaseSpeedPx ?? DEFAULT_INTERACTIVE_CHASE_SPEED_PX}
									min={80}
									max={520}
									integer
									onCommit={(nextSpd) =>
										onPatchConfig((prev) => ({
											...prev,
											chaseSpeedPx: nextSpd,
										}))
									}
								/>
							</div>
							<div className="min-w-0 space-y-1">
								<label
									htmlFor={`${stepUid}-catch-radius`}
									className="block truncate text-[11px] font-bold"
								>
									抓到判定距离（px，24~220）
								</label>
								<NumericDraftInput
									id={`${stepUid}-catch-radius`}
									syncKey={`${stepUid}:chase:radius`}
									value={interactiveCfg.catchRadiusPx ?? DEFAULT_INTERACTIVE_CATCH_RADIUS_PX}
									min={24}
									max={220}
									integer
									onCommit={(nextRad) =>
										onPatchConfig((prev) => ({
											...prev,
											catchRadiusPx: nextRad,
										}))
									}
								/>
							</div>
							<div className="min-w-0 space-y-1">
								<label
									htmlFor={`${stepUid}-chase-fps`}
									className="block truncate text-[11px] font-bold"
								>
									跑步基础帧率（FPS，1~30）
								</label>
								<NumericDraftInput
									id={`${stepUid}-chase-fps`}
									syncKey={`${stepUid}:chase:baseFps`}
									value={interactiveCfg.baseFps ?? DEFAULT_INTERACTIVE_CHASE_BASE_FPS}
									min={1}
									max={30}
									integer={false}
									decimals={1}
									onCommit={(nextFps) =>
										onPatchConfig((prev) => ({
											...prev,
											baseFps: nextFps,
										}))
									}
								/>
							</div>
						</div>

						<div className="grid items-end gap-2 sm:grid-cols-2">
							<div className="min-w-0 space-y-1">
								<span className="block text-[11px] font-bold">跟随鼠标物品贴图（可选）</span>
								<StudioPickerField
									ariaLabel={`第 ${stepIndex + 1} 步选择跟随鼠标物品`}
									placeholder="自动使用触发本规则的物品"
									thumbnailUrl={
										matchedCursorItem ? getPetItemPrimaryImageUrl(matchedCursorItem) : null
									}
									valueTitle={matchedCursorItem?.name ?? null}
									missingWarning={
										cursorItemMissing && interactiveCfg.cursorItemId
											? `已移除：${interactiveCfg.cursorItemId}`
											: null
									}
									onOpen={() => onOpenPicker({ kind: "cursor_item", stepUid })}
									onClear={() =>
										onPatchConfig((prev) => ({
											...prev,
											cursorItemId: undefined,
										}))
									}
								/>
							</div>
							<div
								className="flex h-8 items-center text-[11px] font-bold"
								style={{ color: "var(--zine-paper-fg-2)" }}
							>
								追逐时的左右翻转以所选人物演出的镜像设置为准
							</div>
						</div>
					</div>
				)}
			</div>
		</>
	);
}
