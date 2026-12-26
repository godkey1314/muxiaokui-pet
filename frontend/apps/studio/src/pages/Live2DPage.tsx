import {
	type Live2DHeadTransform,
	type Live2DStageEngine,
	type PetAssetCatalog,
	StudioApiClient,
	type VoiceCueAuditionPlayer,
	countLive2DModelLabels,
	normalizeLive2DDisplay,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useConfirm } from "../components/StudioConfirmDialog";
import { Live2DLabelsPanel } from "../components/live2d/Live2DLabelsPanel";
import { Live2DModelsTab } from "../components/live2d/Live2DModelsTab";
import { Live2DStageDock } from "../components/live2d/Live2DStageDock";
import { Live2DWorkbenchSidebar } from "../components/live2d/Live2DWorkbenchSidebar";
import {
	type RightWorkbenchTab,
	useLive2DCharacterData,
} from "../components/live2d/useLive2DCharacterData";
import {
	type StageBackdropMode,
	useLive2DDisplaySync,
} from "../components/live2d/useLive2DDisplaySync";
import { useLive2DModelMutations } from "../components/live2d/useLive2DModelMutations";
import { useLive2DRulePreview } from "../components/live2d/useLive2DRulePreview";
import { useLive2DStageEngine } from "../components/live2d/useLive2DStageEngine";
import { AnimationManagerPanel } from "../components/pet/AnimationManagerPanel";
import { ItemWarehousePanel } from "../components/pet/ItemWarehousePanel";
import { RuleEnginePanel } from "../components/pet/RuleEnginePanel";
import { StateVarsPanel } from "../components/pet/StateVarsPanel";

export interface Live2DPageProps {
	onOpenVoicePack?: () => void;
	onDirtyChange?: (dirty: boolean) => void;
}

export function Live2DPage({ onOpenVoicePack, onDirtyChange }: Live2DPageProps = {}) {
	const api = useMemo(() => new StudioApiClient(), []);
	const confirm = useConfirm();

	const [rightTab, setRightTab] = useState<RightWorkbenchTab>("models");
	const [backdropMode, setBackdropMode] = useState<StageBackdropMode>("dark");
	const [reloadNonce, setReloadNonce] = useState(0);
	const [feedback, setFeedback] = useState<{ ok: boolean; text: string } | null>(null);

	const engineRef = useRef<Live2DStageEngine | null>(null);
	const headTransformRef = useRef<Live2DHeadTransform | null>(null);
	const auditionPlayerRef = useRef<VoiceCueAuditionPlayer | null>(null);
	const motionTriggerSeqRef = useRef(0);
	const syncedModelIdRef = useRef<string | null>(null);
	const beforeLive2DTestRef = useRef<() => void>(() => {});
	const resetCharacterOverlaysRef = useRef<() => void>(() => {});
	const petAssetCatalogRef = useRef<PetAssetCatalog>({
		expressions: [],
		motionGroups: [],
		animations: [],
		items: [],
		voicePack: null,
	});

	const resetCharacterOverlays = useCallback(() => {
		resetCharacterOverlaysRef.current();
	}, []);

	const charData = useLive2DCharacterData({
		api,
		rightTab,
		resetCharacterOverlays,
		setFeedback,
	});

	const displaySync = useLive2DDisplaySync({
		api,
		selectedModel: charData.selectedModel,
		syncedModelIdRef,
		updateModelInState: charData.updateModelInState,
		setFeedback,
	});

	const stage = useLive2DStageEngine({
		selectedModel: charData.selectedModel,
		draftDisplay: displaySync.draftDisplay,
		reloadNonce,
		engineRef,
		headTransformRef,
		auditionPlayerRef,
		motionTriggerSeqRef,
		beforeLive2DTestRef,
	});

	const preview = useLive2DRulePreview({
		selectedModelKey: stage.selectedModelKey,
		stagePhase: stage.stageStatus.phase,
		petItems: charData.petItems,
		animations: charData.animations,
		engineRef,
		auditionPlayerRef,
		motionTriggerSeqRef,
		petAssetCatalogRef,
		setActiveExpression: stage.setActiveExpression,
		setLastMotion: stage.setLastMotion,
		releaseMouthTestOverride: stage.releaseMouthTestOverride,
		setFeedback,
	});

	beforeLive2DTestRef.current = preview.clearStageOverlaysForLive2DTest;
	resetCharacterOverlaysRef.current = preview.resetCharacterOverlays;
	petAssetCatalogRef.current = {
		expressions: stage.expressions,
		motionGroups: stage.motionGroups,
		animations: charData.animations,
		items: charData.petItems,
		voicePack: charData.activeVoicePack,
	};

	const nonMetaDirty =
		charData.rulesDirty ||
		charData.statesDirty ||
		charData.itemsDirty ||
		charData.animationsDirty ||
		charData.labelsDirty ||
		displaySync.displayDirty;

	const mutations = useLive2DModelMutations({
		api,
		selectedModel: charData.selectedModel,
		selectedCharacterId: charData.selectedCharacterId,
		syncedModelIdRef,
		nonMetaDirty,
		setSelectedId: charData.setSelectedId,
		setActiveModelId: charData.setActiveModelId,
		updateModelInState: charData.updateModelInState,
		loadModels: charData.loadModels,
		loadPetAssets: charData.loadPetAssets,
		loadRuleWorkbenchData: charData.loadRuleWorkbenchData,
		rollbackAbandonedActivePreview: displaySync.rollbackAbandonedActivePreview,
		onOpenVoicePack,
		confirm,
		setFeedback,
	});

	const { selectedModel, loadModels, loadPetAssets, loadRuleWorkbenchData } = charData;
	const { setDraftDisplay } = displaySync;
	const { setRuntimeMeta, resetForModelSwitch } = stage;
	const { setEditName, setEditDesc, anyPageDirty } = mutations;

	// Sync editable form fields whenever the selected model switches.
	useEffect(() => {
		if (!selectedModel) {
			syncedModelIdRef.current = null;
			setRuntimeMeta(null);
			return;
		}
		if (syncedModelIdRef.current !== selectedModel.id) {
			syncedModelIdRef.current = selectedModel.id;
			setDraftDisplay(normalizeLive2DDisplay(selectedModel.display));
			setEditName(selectedModel.name);
			setEditDesc(selectedModel.description);
			resetForModelSwitch();
		}
	}, [
		selectedModel,
		setRuntimeMeta,
		setDraftDisplay,
		setEditName,
		setEditDesc,
		resetForModelSwitch,
	]);

	useEffect(() => {
		onDirtyChange?.(anyPageDirty);
	}, [anyPageDirty, onDirtyChange]);
	useEffect(() => () => onDirtyChange?.(false), [onDirtyChange]);

	const handleRefreshModels = () => {
		void loadModels();
		if (stage.stageStatus.phase === "error") {
			setReloadNonce((n) => n + 1);
		}
	};

	const navTabs = [
		{
			key: "models",
			label: "模型与构图",
			count: charData.models.length,
			dirty: displaySync.displayDirty || mutations.metaDirty,
		},
		{
			key: "labels",
			label: "参数与标签",
			count: countLive2DModelLabels(selectedModel?.labels),
			dirty: charData.labelsDirty,
		},
		{
			key: "items",
			label: "物品仓库",
			count: charData.petItems.length,
			dirty: charData.itemsDirty,
		},
		{
			key: "animations",
			label: "人物演出",
			count: charData.animations.length,
			dirty: charData.animationsDirty,
		},
		{
			key: "states",
			label: "玩法状态",
			count: charData.petStateVars.length,
			dirty: charData.statesDirty,
		},
		{
			key: "rules",
			label: "交互规则",
			count: charData.petRules.length,
			dirty: charData.rulesDirty,
		},
	] as const;

	return (
		<div className="flex flex-1 flex-col lg:min-h-0 lg:flex-row lg:overflow-hidden">
			<Live2DWorkbenchSidebar
				activeModelId={charData.activeModelId}
				activeModelName={charData.activeModelName}
				selectedModel={selectedModel}
				navTabs={navTabs}
				rightTab={rightTab}
				loading={charData.loading}
				onSelectTab={setRightTab}
				onJumpToVoicePack={onOpenVoicePack ? mutations.handleJumpToVoicePack : undefined}
				onRefreshModels={handleRefreshModels}
			/>

			{/* Main Full-Width Horizontal Workbench */}
			<div className="flex min-w-0 flex-1 flex-col p-3 lg:min-h-0 lg:overflow-hidden lg:p-3.5">
				<section className="zine-paper-card flex flex-1 flex-col p-3 lg:min-h-0 lg:overflow-hidden lg:p-3.5">
					{feedback && (
						<div
							className="mb-2.5 flex shrink-0 items-center justify-between gap-3 rounded-xl px-3.5 py-2 text-xs font-bold"
							style={{
								background: feedback.ok
									? "var(--color-success-light)"
									: "var(--color-danger-light)",
								color: feedback.ok ? "var(--color-success-text)" : "var(--color-danger-text)",
								border: `1.5px solid ${feedback.ok ? "var(--color-success)" : "var(--color-danger)"}`,
							}}
						>
							<span className="min-w-0 flex-1">{feedback.text}</span>
							<button
								type="button"
								onClick={() => setFeedback(null)}
								className="shrink-0 rounded px-2 py-0.5 text-[11px] opacity-75 hover:opacity-100"
							>
								关闭
							</button>
						</div>
					)}

					<div className="flex flex-1 flex-col gap-3.5 lg:min-h-0 lg:flex-row">
						<Live2DStageDock
							selectedModel={selectedModel}
							backdropMode={backdropMode}
							onBackdropModeChange={setBackdropMode}
							headTransformRef={headTransformRef}
							stage={stage}
							displaySync={displaySync}
							preview={preview}
							onRetryLoad={() => {
								void loadModels(selectedModel?.id);
								setReloadNonce((n) => n + 1);
							}}
							onQuickActionFeedback={(label) =>
								setFeedback({ ok: true, text: `快捷按钮预览：「${label}」` })
							}
						/>

						{/* Right Wide Horizontal Workspace (keep edit tabs mounted via CSS hidden) */}
						<div className="flex min-w-0 flex-1 flex-col lg:min-h-0">
							<div
								className={
									rightTab === "rules" ? "flex flex-1 flex-col gap-2.5 lg:min-h-0" : "hidden"
								}
							>
								<RuleEnginePanel
									key={`rules-${charData.selectedCharacterId || "default"}`}
									api={charData.charApi}
									stateVars={charData.petStateVars}
									rules={charData.petRules}
									jumpCommand={charData.ruleJumpCommand}
									onOpenStateVars={() => setRightTab("states")}
									versionTag={charData.petRulesVersionTag}
									loading={charData.petRulesLoading}
									expressions={stage.expressions}
									motionGroups={stage.motionGroups}
									modelLabels={selectedModel?.labels}
									animations={charData.animations}
									items={charData.petItems}
									categories={charData.petItemCategories}
									voicePack={charData.activeVoicePack}
									playingRuleId={preview.rulePreview?.execution.ruleId ?? null}
									playingStepIndex={preview.rulePreview?.execution.stepIndex ?? null}
									playingStepTotal={preview.rulePreview?.execution.totalSteps ?? null}
									playingPhase={preview.rulePreview?.execution.phase ?? null}
									playingPhaseStepIndex={preview.rulePreview?.execution.phaseStepIndex ?? null}
									onPlayRule={preview.startRulePreview}
									onStopRule={() => preview.stopRulePreview(true)}
									onDirtyChange={charData.setRulesDirty}
									externalBusy={charData.rulesWriteBusy}
									onBusyChange={charData.setRulesWriteBusy}
									onRulesSaved={charData.handleRulesSaved}
									onResetCompleted={charData.handleRulesResetCompleted}
									onRefresh={loadRuleWorkbenchData}
									onFeedback={setFeedback}
								/>
							</div>

							<div className={rightTab === "states" ? "flex flex-1 flex-col lg:min-h-0" : "hidden"}>
								<StateVarsPanel
									key={`states-${charData.selectedCharacterId || "default"}-${charData.statesResetNonce}`}
									api={charData.charApi}
									stateVars={charData.petStateVars}
									rules={charData.petRules}
									categories={charData.petItemCategories}
									versionTag={charData.petRulesVersionTag}
									loading={charData.petRulesLoading}
									onDirtyChange={charData.setStatesDirty}
									externalBusy={charData.rulesWriteBusy}
									onBusyChange={charData.setRulesWriteBusy}
									onRulesSaved={charData.handleRulesSaved}
									onOpenRuleById={(ruleId) => {
										setRightTab("rules");
										charData.handleOpenRuleById(ruleId);
									}}
									onRefresh={loadRuleWorkbenchData}
									onFeedback={setFeedback}
								/>
							</div>

							<div className={rightTab === "items" ? "flex flex-1 flex-col lg:min-h-0" : "hidden"}>
								<ItemWarehousePanel
									key={`items-${charData.selectedCharacterId || "default"}`}
									api={charData.charApi}
									items={charData.petItems}
									categories={charData.petItemCategories}
									loading={charData.petAssetsLoading}
									previewItemId={preview.previewItemId}
									onPreviewItemIdChange={preview.handlePreviewItemChange}
									selectedId={charData.selectedItemId}
									onSelectId={charData.setSelectedItemId}
									onDraftAnchorChange={preview.setDraftItemAnchorOverride}
									onDirtyChange={charData.setItemsDirty}
									onItemsChange={charData.setPetItems}
									onCategoriesChange={charData.setPetItemCategories}
									onRefresh={loadPetAssets}
									onFeedback={setFeedback}
								/>
							</div>

							<div
								className={rightTab === "animations" ? "flex flex-1 flex-col lg:min-h-0" : "hidden"}
							>
								<AnimationManagerPanel
									key={`anims-${charData.selectedCharacterId || "default"}`}
									api={charData.charApi}
									animations={charData.animations}
									loading={charData.petAssetsLoading}
									expressions={stage.expressions}
									motionGroups={stage.motionGroups}
									modelLabels={selectedModel?.labels}
									activePoseOverrideId={preview.activePoseOverrideId}
									activePropOverlayIds={preview.activePropOverlayIds}
									activeLive2DPerformanceId={preview.activeLive2DPerformanceId}
									onTogglePosePreview={preview.handleTogglePosePreview}
									onTogglePropPreview={preview.handleTogglePropPreview}
									onRemovePropPreview={preview.handleRemovePropPreview}
									onToggleLive2DPerformancePreview={preview.handleToggleLive2DPerformancePreview}
									onDraftAnimationChange={preview.setDraftAnimationOverride}
									onDirtyChange={charData.setAnimationsDirty}
									onAnimationsChange={charData.setAnimations}
									onRefresh={loadPetAssets}
									onFeedback={setFeedback}
								/>
							</div>

							<div className={rightTab === "labels" ? "flex flex-1 flex-col lg:min-h-0" : "hidden"}>
								<Live2DLabelsPanel
									key={`labels-${charData.selectedCharacterId || "default"}`}
									api={api}
									selectedModel={selectedModel}
									expressions={stage.expressions}
									motionGroups={stage.motionGroups}
									stageReady={stage.stageStatus.phase === "ready"}
									activeExpression={stage.activeExpression}
									lastMotion={stage.lastMotion}
									onSelectExpression={stage.handleSelectExpression}
									onTriggerMotion={stage.handleTriggerMotion}
									onModelUpdated={charData.updateModelInState}
									onDirtyChange={charData.setLabelsDirty}
									onFeedback={setFeedback}
								/>
							</div>

							{rightTab === "models" && (
								<Live2DModelsTab charData={charData} mutations={mutations} />
							)}
						</div>
					</div>
				</section>
			</div>
		</div>
	);
}
