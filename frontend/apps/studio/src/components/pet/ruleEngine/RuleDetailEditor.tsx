import {
	type Live2DModelLabels,
	PET_RULE_COOLDOWN_MAX_MS,
	PET_RULE_NAME_MAX_RUNES,
	PET_RULE_WEIGHT_MAX,
	PET_RULE_WEIGHT_MIN,
	type PetAnimationView,
	type PetAssetCatalog,
	type PetInteractionRule,
	type PetItemCategorySpec,
	type PetItemView,
	type PetRuleConditionMode,
	type PetRuleExecutionPhase,
	type PetRuleStepKind,
	type VoicePackView,
	countUnicodeRunes,
	isUntilStateExitStep,
	isValidRuleSlug,
	ruleSupportsUntilStateExit,
} from "@muxiaokui/shared";
import { ZineButton, ZineStamp } from "../../ZineUI";
import { RuleConditionsEditor, RuleEffectsEditor } from "../RuleStateSections";
import { RuleStepsEditor } from "../RuleStepsEditor";
import { NumericDraftInput, RuleTriggerForm } from "../RuleTriggerForm";
import { normalizeUntilStateExitStepsForRule } from "../ruleSteps/desktopStateTemplates";
import {
	type EditorCondition,
	type EditorEffect,
	type EditorRule,
	type EditorStateVar,
	type EditorStep,
	type EditorTrigger,
	stripEditorRule,
} from "../ruleTemplates";

export interface RuleDetailEditorProps {
	selectedRule: EditorRule | null;
	duplicateIdSet: Set<string>;
	showAdvancedId: boolean;
	draftStateVars: EditorStateVar[];
	modelLabels?: Live2DModelLabels | null;
	playablePerformances: readonly PetAnimationView[];
	items: readonly PetItemView[];
	equippableItems: readonly PetItemView[];
	categories?: readonly PetItemCategorySpec[];
	allRuleChoices: readonly { id: string; name: string }[];
	voicePack: VoicePackView | null;
	assetCatalog: PetAssetCatalog;
	playingRuleId: string | null;
	playingPhase: PetRuleExecutionPhase | null;
	playingPhaseStepIndex: number | null;
	onToggleShowAdvancedId: () => void;
	onOpenStateVars?: () => void;
	onPlayRuleFromEditor: (uid: string, fallback: PetInteractionRule) => void;
	onStopRule: () => void;
	onUpdateRule: (uid: string, updater: (prev: EditorRule) => EditorRule) => void;
	onTriggersChange: (uid: string, nextTriggers: EditorTrigger[]) => void;
	onConditionModeChange: (uid: string, nextMode: PetRuleConditionMode) => void;
	onConditionsChange: (uid: string, nextConds: EditorCondition[]) => void;
	onAfterEffectsChange: (uid: string, nextEffs: EditorEffect[]) => void;
	onStepAdd: (uid: string, phase: PetRuleExecutionPhase, kind: PetRuleStepKind) => void;
	onStepMove: (uid: string, phase: PetRuleExecutionPhase, stepIndex: number, delta: -1 | 1) => void;
	onStepDelete: (uid: string, phase: PetRuleExecutionPhase, stepUid: string) => void;
	onStepPatch: (
		uid: string,
		phase: PetRuleExecutionPhase,
		stepUid: string,
		patch: Partial<EditorStep>,
	) => void;
	onStepSwitchKind: (
		uid: string,
		phase: PetRuleExecutionPhase,
		stepUid: string,
		nextKind: PetRuleStepKind,
	) => void;
	onFeedback: (fb: { ok: boolean; text: string }) => void;
}

export function RuleDetailEditor({
	selectedRule,
	duplicateIdSet,
	showAdvancedId,
	draftStateVars,
	modelLabels,
	playablePerformances,
	items,
	equippableItems,
	categories,
	allRuleChoices,
	voicePack,
	assetCatalog,
	playingRuleId,
	playingPhase,
	playingPhaseStepIndex,
	onToggleShowAdvancedId,
	onOpenStateVars,
	onPlayRuleFromEditor,
	onStopRule,
	onUpdateRule,
	onTriggersChange,
	onConditionModeChange,
	onConditionsChange,
	onAfterEffectsChange,
	onStepAdd,
	onStepMove,
	onStepDelete,
	onStepPatch,
	onStepSwitchKind,
	onFeedback,
}: RuleDetailEditorProps) {
	if (!selectedRule) {
		return (
			<div className="flex flex-col lg:col-span-7 xl:col-span-8 lg:min-h-0">
				<div
					className="zine-clean-paper flex flex-1 items-center justify-center p-6 text-center text-xs"
					style={{ color: "var(--zine-paper-fg-2)" }}
				>
					请从左侧列表选择一条规则进行编辑，或点击上方「+ 新建」创建新规则。
				</div>
			</div>
		);
	}

	const slugInvalid = !isValidRuleSlug(selectedRule.id.trim());
	const slugDuplicate = duplicateIdSet.has(selectedRule.id.trim());
	const totalRuleSteps = selectedRule.steps.length + selectedRule.afterSteps.length;
	const allowUntilStateExit = ruleSupportsUntilStateExit(selectedRule.triggers);

	function normalizeActiveStepsAfterMutation(ruleUid: string) {
		if (
			!selectedRule ||
			(!selectedRule.steps.some(isUntilStateExitStep) &&
				!selectedRule.afterSteps.some(isUntilStateExitStep))
		) {
			return;
		}
		onUpdateRule(ruleUid, (prev) => {
			const normalized = normalizeUntilStateExitStepsForRule(
				prev.triggers,
				prev.steps,
				prev.afterSteps,
			);
			return normalized.changed
				? { ...prev, steps: normalized.steps, afterSteps: normalized.afterSteps }
				: prev;
		});
	}

	return (
		<div className="flex flex-col lg:col-span-7 xl:col-span-8 lg:min-h-0">
			<div className="zine-clean-paper space-y-3.5 p-3.5 lg:min-h-0 lg:flex-1 lg:overflow-y-auto">
				{/* Editor Header */}
				<div className="zine-dashed-bottom flex items-start justify-between gap-2.5 pb-2.5">
					<div className="min-w-0 flex-1">
						<div className="flex flex-wrap items-center gap-1.5">
							<span className="truncate text-sm font-extrabold">
								{selectedRule.name || "(未命名规则)"}
							</span>
						</div>
						<div className="mt-0.5 text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
							改好后先点右侧「舞台试触发」看效果，满意再点上方「保存全部规则」
						</div>
					</div>
					<div className="flex shrink-0 items-center gap-1.5">
						{playingRuleId && playingRuleId === selectedRule.id.trim() ? (
							<ZineButton variant="danger" size="sm" onClick={onStopRule}>
								■ 停止试播
							</ZineButton>
						) : (
							<ZineButton
								variant="primary"
								size="sm"
								onClick={() => {
									if (document.activeElement instanceof HTMLInputElement) {
										document.activeElement.blur();
									}
									onPlayRuleFromEditor(selectedRule._uid, stripEditorRule(selectedRule));
								}}
							>
								▶ 舞台试触发
							</ZineButton>
						)}
					</div>
				</div>

				{/* Basic Metadata (Friendly Chinese; technical ID tucked in collapsible toggle) */}
				<div className="space-y-2.5">
					<label className="block space-y-1">
						<div className="flex items-center justify-between">
							<span className="text-[11px] font-bold">规则名称</span>
							<div className="flex items-center gap-2">
								<span
									className={`font-mono text-[10px] ${
										countUnicodeRunes(selectedRule.name.trim()) > PET_RULE_NAME_MAX_RUNES
											? "font-bold text-rose-600"
											: "opacity-65"
									}`}
								>
									{countUnicodeRunes(selectedRule.name.trim())}/{PET_RULE_NAME_MAX_RUNES}
								</span>
								<button
									type="button"
									aria-expanded={showAdvancedId}
									onClick={onToggleShowAdvancedId}
									className="text-[10px] font-bold underline decoration-dashed opacity-70 hover:opacity-100"
								>
									{showAdvancedId ? "收起编号" : "高级编号"}
								</button>
							</div>
						</div>
						<input
							type="text"
							value={selectedRule.name}
							onChange={(e) =>
								onUpdateRule(selectedRule._uid, (prev) => ({
									...prev,
									name: e.target.value,
								}))
							}
							placeholder="如：傻笑流口水小剧场"
							className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1.5 text-xs focus:outline-none"
						/>
					</label>

					{(showAdvancedId || slugInvalid || slugDuplicate) && (
						<label className="block space-y-1 rounded-lg border border-dashed border-current/20 p-2">
							<div className="flex items-center justify-between">
								<span className="text-[11px] font-bold">
									内部规则编号（自动生成，一般无需修改）
								</span>
								{(slugInvalid || slugDuplicate) && (
									<span className="text-[10px] font-bold text-rose-600">
										{slugDuplicate ? "编号重复" : "仅支持小写字母、数字、下划线或短横线"}
									</span>
								)}
							</div>
							<input
								type="text"
								maxLength={64}
								value={selectedRule.id}
								onChange={(e) => {
									if (playingRuleId && playingRuleId === selectedRule.id.trim()) {
										onStopRule();
									}
									onUpdateRule(selectedRule._uid, (prev) => ({
										...prev,
										id: e.target.value.toLowerCase(),
									}));
								}}
								placeholder="自动生成的英文编号"
								className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1 font-mono text-xs focus:outline-none"
							/>
						</label>
					)}
				</div>

				<div className="grid items-end gap-2.5 sm:grid-cols-3">
					<div className="min-w-0 space-y-1">
						<label
							htmlFor={`${selectedRule._uid}-cooldown`}
							className="block truncate text-[11px] font-bold"
						>
							冷却时间（秒）
						</label>
						<NumericDraftInput
							id={`${selectedRule._uid}-cooldown`}
							syncKey={`${selectedRule._uid}:cooldownMs`}
							value={selectedRule.cooldownMs / 1000}
							min={0}
							max={PET_RULE_COOLDOWN_MAX_MS / 1000}
							allowZero
							integer={false}
							decimals={3}
							onCommit={(nextSec) =>
								onUpdateRule(selectedRule._uid, (prev) => ({
									...prev,
									cooldownMs: Math.round(nextSec * 1000),
								}))
							}
						/>
					</div>

					<div className="min-w-0 space-y-1">
						<label
							htmlFor={`${selectedRule._uid}-weight`}
							className="block truncate text-[11px] font-bold"
							title={`随机抽中权重（${PET_RULE_WEIGHT_MIN}~${PET_RULE_WEIGHT_MAX}）`}
						>
							抽中权重（{PET_RULE_WEIGHT_MIN}~{PET_RULE_WEIGHT_MAX}）
						</label>
						<NumericDraftInput
							id={`${selectedRule._uid}-weight`}
							syncKey={`${selectedRule._uid}:weight`}
							value={selectedRule.weight}
							min={PET_RULE_WEIGHT_MIN}
							max={PET_RULE_WEIGHT_MAX}
							onCommit={(next) =>
								onUpdateRule(selectedRule._uid, (prev) => ({ ...prev, weight: next }))
							}
						/>
					</div>
					<div className="flex h-8 items-center">
						<label className="inline-flex cursor-pointer items-center gap-2 whitespace-nowrap text-[11px] font-bold">
							<input
								type="checkbox"
								checked={selectedRule.enabled}
								onChange={(e) =>
									onUpdateRule(selectedRule._uid, (prev) => ({
										...prev,
										enabled: e.target.checked,
									}))
								}
							/>
							<span>启用此规则</span>
						</label>
					</div>
				</div>
				{/* Stage 1: Triggers (OR) */}
				<RuleTriggerForm
					ruleUid={selectedRule._uid}
					triggers={selectedRule.triggers}
					items={items}
					categories={categories}
					onChange={(nextTriggers) => {
						const normalized = normalizeUntilStateExitStepsForRule(
							nextTriggers,
							selectedRule.steps,
							selectedRule.afterSteps,
						);
						if (normalized.changed) {
							onUpdateRule(selectedRule._uid, (prev) => {
								const next = normalizeUntilStateExitStepsForRule(
									nextTriggers,
									prev.steps,
									prev.afterSteps,
								);
								return {
									...prev,
									triggers: nextTriggers,
									steps: next.steps,
									afterSteps: next.afterSteps,
								};
							});
							return;
						}
						onTriggersChange(selectedRule._uid, nextTriggers);
					}}
					onFeedback={onFeedback}
				/>
				{/* Stage 2: Pre-Trigger Conditions (Global StateVars, AND/OR) */}
				<RuleConditionsEditor
					ruleUid={selectedRule._uid}
					conditionMode={selectedRule.conditionMode}
					conditions={selectedRule.conditions ?? []}
					stateVars={draftStateVars}
					onManageStateVars={onOpenStateVars}
					onConditionModeChange={(nextMode) => onConditionModeChange(selectedRule._uid, nextMode)}
					onChange={(nextConds) => onConditionsChange(selectedRule._uid, nextConds)}
				/>
				{/* Stage 3: Active Steps (Perform + Interactive Gameplay) */}
				<RuleStepsEditor
					ruleId={selectedRule.id}
					phase="active"
					allowInteractive
					allowUntilStateExit={allowUntilStateExit}
					totalRuleSteps={totalRuleSteps}
					steps={selectedRule.steps}
					modelLabels={modelLabels}
					playablePerformances={playablePerformances}
					allItems={items}
					equippableItems={equippableItems}
					categories={categories}
					allRuleChoices={allRuleChoices}
					voicePack={voicePack}
					assetCatalog={assetCatalog}
					playingRuleId={playingRuleId}
					playingPhase={playingPhase}
					playingPhaseStepIndex={playingPhaseStepIndex}
					onAddStep={(kind) => {
						onStepAdd(selectedRule._uid, "active", kind);
						normalizeActiveStepsAfterMutation(selectedRule._uid);
					}}
					onMoveStep={(stepIndex, delta) => {
						onStepMove(selectedRule._uid, "active", stepIndex, delta);
						normalizeActiveStepsAfterMutation(selectedRule._uid);
					}}
					onDeleteStep={(stepUid) => {
						onStepDelete(selectedRule._uid, "active", stepUid);
						normalizeActiveStepsAfterMutation(selectedRule._uid);
					}}
					onPatchStep={(stepUid, patch) => onStepPatch(selectedRule._uid, "active", stepUid, patch)}
					onSwitchStepKind={(stepUid, nextKind) =>
						onStepSwitchKind(selectedRule._uid, "active", stepUid, nextKind)
					}
				/>
				{/* Stage 4: Post-Completion Settlement (After Effects + After Steps) */}
				<div className="zine-dashed-top space-y-3 pt-3">
					<div
						className="space-y-3 rounded-xl border p-3"
						style={{
							borderColor: "color-mix(in srgb, var(--color-amber-500, #f59e0b), transparent 55%)",
							background: "color-mix(in srgb, var(--color-butter-100), transparent 58%)",
						}}
					>
						<div className="space-y-0.5">
							<div className="flex flex-wrap items-center gap-1.5">
								<span className="font-extrabold">
									④ 触发后 · 收尾结算（修改全局变量 + 收尾剧场步骤条）
								</span>
								<ZineStamp label="自然完成后执行" tone="warning" />
								<ZineStamp label="收尾可被主动互动打断" tone="info" />
							</div>
							<p className="text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
								仅当上方「触发中」自然完成后执行：进入瞬间先完成全部全局变量与穿戴结算，再播放收尾剧场；收尾播片期间可随时被新的主动互动（戳、投喂、逗食、绕圈、手动触发）无缝打断切入新规则（不重复结算），但不会被空闲、悬停、定时或
								AI 被动触发顶掉。
							</p>
						</div>
						<RuleEffectsEditor
							ruleUid={selectedRule._uid}
							effects={selectedRule.afterEffects ?? []}
							stateVars={draftStateVars}
							equippableItems={equippableItems}
							categories={categories}
							onManageStateVars={onOpenStateVars}
							onChange={(nextEffs) => onAfterEffectsChange(selectedRule._uid, nextEffs)}
						/>
						<div className="zine-dashed-top pt-3">
							<RuleStepsEditor
								ruleId={selectedRule.id}
								phase="after"
								allowInteractive={false}
								allowUntilStateExit={false}
								totalRuleSteps={totalRuleSteps}
								steps={selectedRule.afterSteps}
								modelLabels={modelLabels}
								playablePerformances={playablePerformances}
								allItems={items}
								equippableItems={equippableItems}
								categories={categories}
								allRuleChoices={allRuleChoices}
								voicePack={voicePack}
								assetCatalog={assetCatalog}
								playingRuleId={playingRuleId}
								playingPhase={playingPhase}
								playingPhaseStepIndex={playingPhaseStepIndex}
								onAddStep={(kind) => onStepAdd(selectedRule._uid, "after", kind)}
								onMoveStep={(stepIndex, delta) =>
									onStepMove(selectedRule._uid, "after", stepIndex, delta)
								}
								onDeleteStep={(stepUid) => onStepDelete(selectedRule._uid, "after", stepUid)}
								onPatchStep={(stepUid, patch) =>
									onStepPatch(selectedRule._uid, "after", stepUid, patch)
								}
								onSwitchStepKind={(stepUid, nextKind) =>
									onStepSwitchKind(selectedRule._uid, "after", stepUid, nextKind)
								}
							/>
						</div>
					</div>
				</div>
			</div>
		</div>
	);
}
