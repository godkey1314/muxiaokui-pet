import type {
	Live2DModelLabels,
	PetAnimationView,
	PetInteractionRule,
	PetItemCategorySpec,
	PetItemView,
	PetRuleExecutionPhase,
	PetRuleListResponse,
	PetStateVarSpec,
	StudioApiClient,
	VoicePackView,
} from "@muxiaokui/shared";
import { useState } from "react";
import { RuleDetailEditor } from "./ruleEngine/RuleDetailEditor";
import { RuleListSidebar, RuleToolbar } from "./ruleEngine/RuleToolbarAndList";
import { useRuleBundleActions } from "./ruleEngine/useRuleBundleActions";
import { useRuleDraftState } from "./ruleEngine/useRuleDraftState";
import { stripEditorRule } from "./ruleTemplates";

export interface RuleJumpCommand {
	nonce: number;
	kind: "select_rule";
	ruleId: string;
}

export interface RuleEnginePanelProps {
	api: StudioApiClient;
	stateVars: PetStateVarSpec[];
	rules: PetInteractionRule[];
	jumpCommand?: RuleJumpCommand | null;
	onOpenStateVars?: () => void;
	versionTag: string;
	loading: boolean;
	expressions: readonly string[];
	motionGroups: readonly string[];
	modelLabels?: Live2DModelLabels | null;
	animations: readonly PetAnimationView[];
	items: readonly PetItemView[];
	categories?: readonly PetItemCategorySpec[];
	voicePack: VoicePackView | null;
	playingRuleId: string | null;
	playingStepIndex: number | null;
	playingStepTotal: number | null;
	playingPhase: PetRuleExecutionPhase | null;
	playingPhaseStepIndex: number | null;
	onPlayRule: (rule: PetInteractionRule) => void;
	onStopRule: () => void;
	onDraftRulesChange?: (rules: PetInteractionRule[]) => void;
	onDirtyChange?: (dirty: boolean) => void;
	externalBusy?: boolean;
	onBusyChange?: (busy: boolean) => void;
	onRulesSaved: (res: PetRuleListResponse) => void;
	onResetCompleted?: () => void;
	onRefresh: () => Promise<boolean>;
	onFeedback: (fb: { ok: boolean; text: string }) => void;
}

export function RuleEnginePanel({
	api,
	stateVars,
	rules,
	jumpCommand = null,
	onOpenStateVars,
	versionTag,
	loading,
	expressions,
	motionGroups,
	modelLabels,
	animations,
	items,
	categories,
	voicePack,
	playingRuleId,
	playingStepIndex,
	playingStepTotal,
	playingPhase,
	playingPhaseStepIndex,
	onPlayRule,
	onStopRule,
	onDraftRulesChange,
	onDirtyChange,
	externalBusy = false,
	onBusyChange,
	onRulesSaved,
	onResetCompleted,
	onRefresh,
	onFeedback,
}: RuleEnginePanelProps) {
	const [showAdvancedId, setShowAdvancedId] = useState(false);

	const draft = useRuleDraftState({
		stateVars,
		rules,
		jumpCommand,
		versionTag,
		loading,
		expressions,
		motionGroups,
		animations,
		items,
		categories,
		voicePack,
		playingRuleId,
		onStopRule,
		onDraftRulesChange,
		onDirtyChange,
		onFeedback,
	});

	const actions = useRuleBundleActions({
		api,
		stateVars,
		rules,
		versionTag,
		playingRuleId,
		externalBusy,
		draft,
		onStopRule,
		onBusyChange,
		onRulesSaved,
		onResetCompleted,
		onFeedback,
	});

	const playLatestRule = (uid: string, fallback: PetInteractionRule) => {
		const latest = draft.draftRulesRef.current.find((r) => r._uid === uid);
		onPlayRule(latest ? stripEditorRule(latest) : fallback);
	};

	return (
		<div className="flex flex-1 flex-col gap-2.5 text-xs lg:min-h-0">
			<RuleToolbar
				draftRulesCount={draft.draftRules.length}
				isDirty={draft.isDirty}
				searchQuery={draft.searchQuery}
				categoryFilter={draft.categoryFilter}
				filterCounts={draft.filterCounts}
				initialLoading={draft.initialLoading}
				loading={loading}
				saving={actions.saving}
				resetting={actions.resetting}
				externalBusy={externalBusy}
				confirmResetDefaults={actions.confirmResetDefaults}
				importInputRef={actions.importInputRef}
				onSearchChange={draft.setSearchQuery}
				onCategoryChange={draft.setCategoryFilter}
				onCreateRule={draft.handleCreateRule}
				onResetDrafts={actions.handleResetDrafts}
				onSaveAll={() => void actions.handleSaveAll()}
				onSetConfirmResetDefaults={actions.setConfirmResetDefaults}
				onResetToDefaults={() => void actions.handleResetToDefaults()}
				onExportJson={actions.handleExportJson}
				onImportJsonFile={(file) => void actions.handleImportJsonFile(file)}
				onRefreshClick={() => {
					void onRefresh().then((ok) => {
						if (ok && draft.latestDraftSerializedRef.current !== draft.savedSerializedRef.current) {
							onFeedback({
								ok: true,
								text: "已同步最新素材选项；你当前有未保存的规则草稿，未覆盖（如需还原请点「放弃」）",
							});
						}
					});
				}}
			/>

			<div className="grid flex-1 gap-3 lg:min-h-0 lg:grid-cols-12">
				<RuleListSidebar
					draftRulesCount={draft.draftRules.length}
					allDraftRules={draft.draftRules}
					filteredRules={draft.filteredRules}
					selectedRuleUid={draft.selectedRule?._uid ?? null}
					confirmDeleteUid={draft.confirmDeleteUid}
					items={items}
					categories={categories}
					ruleHealthMap={draft.ruleHealthMap}
					playingRuleId={playingRuleId}
					playingStepIndex={playingStepIndex}
					playingStepTotal={playingStepTotal}
					onSelectUid={draft.setSelectedUid}
					onToggleEnabled={(uid, enabled) =>
						draft.updateRuleByUid(uid, (prev) => ({ ...prev, enabled }))
					}
					onPlayRuleFromList={playLatestRule}
					onStopRule={onStopRule}
					onDuplicateRule={draft.handleDuplicateRule}
					onSetConfirmDeleteUid={draft.setConfirmDeleteUid}
					onDeleteRule={draft.handleDeleteRule}
				/>

				<RuleDetailEditor
					selectedRule={draft.selectedRule}
					duplicateIdSet={draft.duplicateIdSet}
					showAdvancedId={showAdvancedId}
					draftStateVars={draft.draftStateVars}
					modelLabels={modelLabels}
					playablePerformances={draft.playablePerformances}
					items={items}
					equippableItems={draft.equippableItems}
					categories={categories}
					allRuleChoices={draft.allRuleChoices}
					voicePack={voicePack}
					assetCatalog={draft.assetCatalog}
					playingRuleId={playingRuleId}
					playingPhase={playingPhase}
					playingPhaseStepIndex={playingPhaseStepIndex}
					onToggleShowAdvancedId={() => setShowAdvancedId((v) => !v)}
					onOpenStateVars={onOpenStateVars}
					onPlayRuleFromEditor={playLatestRule}
					onStopRule={onStopRule}
					onUpdateRule={draft.updateRuleByUid}
					onTriggersChange={actions.handleTriggersChange}
					onConditionModeChange={actions.handleConditionModeChange}
					onConditionsChange={actions.handleConditionsChange}
					onAfterEffectsChange={actions.handleAfterEffectsChange}
					onStepAdd={actions.handleStepAdd}
					onStepMove={actions.handleStepMove}
					onStepDelete={actions.handleStepDelete}
					onStepPatch={actions.handleStepPatch}
					onStepSwitchKind={actions.handleStepSwitchKind}
					onFeedback={onFeedback}
				/>
			</div>
		</div>
	);
}
