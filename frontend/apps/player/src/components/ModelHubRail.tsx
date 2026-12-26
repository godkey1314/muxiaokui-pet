import {
	DEFAULT_COMPANION_FEATURES,
	type DSHProvidersResponse,
	type SensoryMode,
	type SensorySlot,
} from "@muxiaokui/shared";
import { useCallback, useRef } from "react";
import { createPortal } from "react-dom";
import { PetEnvPanel } from "./PetEnvPanel";
import { SensoryCapabilityCard } from "./SensoryCapabilityCard";
import { BrainStatusStrip } from "./model-hub/BrainStatusStrip";
import { CloudBrainTabPanel } from "./model-hub/CloudBrainTabPanel";
import { LocalBrainTabPanel } from "./model-hub/LocalBrainTabPanel";
import { ModelHubOrbButton } from "./model-hub/ModelHubOrbButton";
import { ModelHubPanelShell } from "./model-hub/ModelHubPanelShell";
import {
	type BrainFeedback,
	LOCAL_PROVIDER_ID,
	type ModelHubRailProps,
} from "./model-hub/modelHubTypes";
import { useCloudBrainController } from "./model-hub/useCloudBrainController";
import { useLocalAndSharedBrain } from "./model-hub/useLocalAndSharedBrain";
import { useModelHubPanelLifecycle } from "./model-hub/useModelHubPanelLifecycle";
import { useModelHubSnapshots } from "./model-hub/useModelHubSnapshots";

export type {
	CapabilityKind,
	ModelHubRenderMode,
	SensoryRuntimeSnapshot,
} from "./model-hub/modelHubTypes";

export function ModelHubRail({
	api,
	features,
	capabilities,
	onToggleFeature: _onToggleFeature,
	dshStatus,
	onDshStatusSync,
	isPetShell,
	renderMode = "inline",
	externalOpen,
	stageOffsetX = 0,
	stageOffsetY = 0,
	stageSize,
	stageVisualBounds,
	avoidOverlayRect,
	panelRef,
	useMirror,
	onChangeUseMirror,
	env,
	envChecking,
	bootstrap,
	bootstrapBusy,
	runtimeError,
	onRepairRuntime,
	onCancelRuntimeBootstrap,
	onModelsDirChanged,
	allRuntimesReady,
	requestedPanel,
	onClearRequestedPanel,
	closeSignal,
	modelsRefreshKey,
	onRefreshEnv,
	onBrainReadinessChange,
	onSensoryStateChange,
	onPanelOpenChange,
	orbSizePx = 36,
}: ModelHubRailProps) {
	const effectiveFeatures = features ?? DEFAULT_COMPANION_FEATURES;
	const anyFeatureEnabled =
		effectiveFeatures.aiChatEnabled ||
		effectiveFeatures.voiceSpeakEnabled ||
		effectiveFeatures.voiceCallEnabled;

	const fetchAllSnapshotsRef = useRef<() => Promise<void>>(async () => {});
	const onRefreshAllSnapshots = useCallback(() => {
		void fetchAllSnapshotsRef.current();
	}, []);

	const lifecycle = useModelHubPanelLifecycle({
		renderMode,
		externalOpen,
		requestedPanel,
		onClearRequestedPanel,
		closeSignal,
		onPanelOpenChange,
		isPetShell,
		stageOffsetX,
		stageOffsetY,
		stageSize,
		stageVisualBounds,
		avoidOverlayRect,
		panelRef,
		onRefreshAllSnapshots,
	});

	const shouldLoadSnapshots = anyFeatureEnabled || lifecycle.panelOpen || requestedPanel !== null;

	const providersAppliedBridgeRef = useRef<
		(prov: DSHProvidersResponse, preferredId?: string) => void
	>(() => {});
	const llmDownloadFeedbackBridgeRef = useRef<(fb: BrainFeedback | null) => void>(() => {});
	const localLlmDeletedBridgeRef = useRef<(modelId: string) => void>(() => {});

	const snapshots = useModelHubSnapshots({
		api,
		dshStatus,
		onDshStatusSync,
		shouldLoadSnapshots,
		modelsRefreshKey,
		useMirror,
		onRefreshEnv,
		onSensoryStateChange,
		onProvidersApplied: (prov, preferredId) => providersAppliedBridgeRef.current(prov, preferredId),
		onLlmDownloadFeedback: (fb) => llmDownloadFeedbackBridgeRef.current(fb),
		onLocalLlmDeleted: (id) => localLlmDeletedBridgeRef.current(id),
	});
	fetchAllSnapshotsRef.current = snapshots.fetchAllSnapshots;

	const brain = useLocalAndSharedBrain({
		api,
		activePanel: lifecycle.activePanel,
		dshProviders: snapshots.dshProviders,
		effectiveDshStatus: snapshots.effectiveDshStatus,
		sortedProviders: snapshots.sortedProviders,
		localLlmModels: snapshots.localLlmModels,
		benchmarks: snapshots.benchmarks,
		onBrainReadinessChange,
		getUnmountSignal: snapshots.getUnmountSignal,
		beginDshMutation: snapshots.beginDshMutation,
		syncDshStatus: snapshots.syncDshStatus,
		applyProvidersSnapshot: snapshots.applyProvidersSnapshot,
		upsertBenchmark: snapshots.upsertBenchmark,
	});

	const cloud = useCloudBrainController({
		api,
		activePanel: lifecycle.activePanel,
		brainTab: brain.brainTab,
		dshProviders: snapshots.dshProviders,
		sortedProviders: snapshots.sortedProviders,
		benchmarks: snapshots.benchmarks,
		latestBenchmark: brain.latestBenchmark,
		clearLatestBenchmark: brain.clearLatestBenchmark,
		brainBusy: brain.brainBusy,
		testingBrainKey: brain.testingBrainKey,
		isAnyLocalStarting: brain.isAnyLocalStarting,
		setBrainFeedback: brain.setBrainFeedback,
		beginBrainWriteOp: brain.beginBrainWriteOp,
		beginDshMutation: snapshots.beginDshMutation,
		syncDshStatus: snapshots.syncDshStatus,
		applyProvidersSnapshot: snapshots.applyProvidersSnapshot,
	});

	providersAppliedBridgeRef.current = (prov, preferredId) => {
		cloud.syncSelectedProviderFromSnapshot(prov, preferredId);
		brain.syncInitialBrainTabFromProviders(prov);
	};
	llmDownloadFeedbackBridgeRef.current = brain.setBrainFeedback;
	localLlmDeletedBridgeRef.current = brain.handleLocalLlmDeleted;

	const { panelOpen, activeTab, activePanel, cardPos } = lifecycle;
	const activeSensorySlot: SensorySlot | null =
		activePanel === "stt" || activePanel === "tts" ? activePanel : null;
	const activeSensoryConfig = activeSensorySlot
		? (snapshots.configBySlot.get(activeSensorySlot) ?? null)
		: null;
	const activeSensoryModels = activeSensorySlot
		? (snapshots.modelsBySlot.get(activeSensorySlot) ?? [])
		: [];
	const activeSensoryMode: SensoryMode = activeSensorySlot
		? (activeSensoryConfig?.mode ?? "local")
		: "local";

	const isCardOnly = renderMode === "card_only";
	const panelNode =
		panelOpen && activePanel ? (
			<ModelHubPanelShell
				setMergedPanelRef={lifecycle.setMergedPanelRef}
				isCardOnly={isCardOnly}
				cardPos={cardPos}
				activeTab={activeTab}
				activePanel={activePanel}
				onSelectTab={lifecycle.selectCapabilityTab}
				onClosePanel={() => lifecycle.requestPanelOpen(false)}
				effectiveFeatures={effectiveFeatures}
				capabilities={capabilities}
				configBySlot={snapshots.configBySlot}
				models={snapshots.models}
				env={env}
				allRuntimesReady={allRuntimesReady}
				effectiveDshStatus={snapshots.effectiveDshStatus}
				isLocalBrainSelected={brain.isLocalBrainSelected}
				brainConfigured={brain.brainConfigured}
				localBrainReady={brain.localBrainReady}
				backendLocalStopping={brain.backendLocalStopping}
				isAnyLocalStarting={brain.isAnyLocalStarting}
				activeSensoryMode={activeSensoryMode}
			>
				{activePanel === "brain" && (
					<div className="mt-2.5 space-y-2.5">
						<BrainStatusStrip
							brainTab={brain.brainTab}
							onSelectBrainTab={brain.handleSelectBrainTab}
							brainConfigured={brain.brainConfigured}
							effectiveDshStatus={snapshots.effectiveDshStatus}
							isLocalTransitioning={brain.isLocalTransitioning}
							isLocalBrainSelected={brain.isLocalBrainSelected}
							backendLocalStopping={brain.backendLocalStopping}
							isAnyLocalStarting={brain.isAnyLocalStarting}
							startingLocalModelId={brain.startingLocalModelId}
							localLlmModels={snapshots.localLlmModels}
							localStartedAtMs={brain.localStartedAtMs}
							cancellingLocal={brain.cancellingLocal}
							onCancelLocalLlm={brain.handleCancelLocalLlm}
							defaultModel={brain.defaultModel}
							activeLocalModelView={brain.activeLocalModelView}
							defaultModelProvider={brain.defaultModelProvider}
							dshStartingSinceMs={snapshots.dshStartingSinceMs}
							effectiveFeatures={effectiveFeatures}
							allRuntimesReady={allRuntimesReady}
							restartingDsh={brain.restartingDsh}
							onRestartDsh={brain.handleRestartDsh}
						/>

						{brain.brainTab === "local" && (
							<LocalBrainTabPanel
								localLlmModels={snapshots.localLlmModels}
								isLocalBrainSelected={brain.isLocalBrainSelected}
								defaultModel={brain.defaultModel}
								localBrainReady={brain.localBrainReady}
								startingLocalModelId={brain.startingLocalModelId}
								localStartedAtMs={brain.localStartedAtMs}
								effectiveDshStatus={snapshots.effectiveDshStatus}
								dshProvidersReady={Boolean(snapshots.dshProviders?.ready)}
								localCtxDrafts={brain.localCtxDrafts}
								setLocalCtxDrafts={brain.setLocalCtxDrafts}
								testingBrainKey={brain.testingBrainKey}
								benchmarks={snapshots.benchmarks}
								busyIds={snapshots.busyIds}
								brainBusy={brain.brainBusy}
								isLocalTransitioning={brain.isLocalTransitioning}
								displayedLocalBenchmark={brain.displayedLocalBenchmark}
								brainFeedback={brain.brainFeedback}
								setBrainFeedback={brain.setBrainFeedback}
								onActivateLocalLlm={brain.handleActivateLocalLlm}
								onTestLocalBrain={(modelId) =>
									brain.handleTestBrain({
										mode: "local",
										provider: LOCAL_PROVIDER_ID,
										model: modelId,
									})
								}
								onLocalDownload={snapshots.handleLocalDownload}
								onLocalCancel={snapshots.handleLocalCancel}
								onLocalDelete={snapshots.handleLocalDelete}
							/>
						)}

						{brain.brainTab === "api" && (
							<CloudBrainTabPanel
								sortedProviders={snapshots.sortedProviders}
								isDshStarting={snapshots.isDshStarting}
								dshProvidersReady={Boolean(snapshots.dshProviders?.ready)}
								selectedProviderId={cloud.selectedProviderId}
								selectedProvider={cloud.selectedProvider}
								customMode={cloud.customMode}
								onToggleCustomMode={cloud.toggleCustomMode}
								onSelectProvider={cloud.selectCloudProvider}
								customRouteId={cloud.customRouteId}
								onChangeCustomRouteId={cloud.setCustomRouteId}
								providerApiProtocol={cloud.providerApiProtocol}
								onChangeProviderApiProtocol={cloud.setProviderApiProtocol}
								providerBaseUrl={cloud.providerBaseUrl}
								onChangeProviderBaseUrl={cloud.setProviderBaseUrl}
								providerApiKey={cloud.providerApiKey}
								onChangeProviderApiKey={cloud.setProviderApiKey}
								providerClearKey={cloud.providerClearKey}
								onChangeProviderClearKey={cloud.setProviderClearKey}
								candidateModels={cloud.candidateModels}
								selectedModelId={cloud.selectedModelId}
								onSelectModel={cloud.selectCloudModel}
								manualModelId={cloud.manualModelId}
								onChangeManualModelId={cloud.setManualModelId}
								cloudContextWindowInput={cloud.cloudContextWindowInput}
								onChangeCloudContextWindowInput={cloud.setCloudContextWindowInput}
								cloudMaxTokensInput={cloud.cloudMaxTokensInput}
								onChangeCloudMaxTokensInput={cloud.setCloudMaxTokensInput}
								reasoningMeta={cloud.reasoningMeta}
								reasoningConstraints={cloud.reasoningConstraints}
								effortSelectValue={cloud.effortSelectValue}
								onChangeReasoningEffortDraft={cloud.setReasoningEffortDraft}
								reasoningEffortsDraft={cloud.reasoningEffortsDraft}
								onChangeReasoningEffortsRows={cloud.updateReasoningEffortsRows}
								loadingModels={cloud.loadingModels}
								brainBusy={brain.brainBusy}
								savingBrain={brain.savingBrain}
								removingBrain={brain.removingBrain}
								testingBrainKey={brain.testingBrainKey}
								isAnyLocalStarting={brain.isAnyLocalStarting}
								restartingDsh={brain.restartingDsh}
								activeCloudTargetProvider={cloud.activeCloudTargetProvider}
								activeCloudModelForTest={cloud.activeCloudModelForTest}
								isCloudDraftDirty={cloud.isCloudDraftDirty}
								displayedCloudBenchmark={cloud.displayedCloudBenchmark}
								brainFeedback={brain.brainFeedback}
								onFetchBrainModels={cloud.handleFetchBrainModels}
								onSaveAndActivateBrain={cloud.handleSaveAndActivateBrain}
								onRemoveBrainProvider={cloud.handleRemoveBrainProvider}
								onRestartDsh={brain.handleRestartDsh}
								onTestCloudBrain={() =>
									brain.handleTestBrain({
										mode: "api",
										provider: cloud.activeCloudTargetProvider,
										model: cloud.activeCloudModelForTest,
									})
								}
							/>
						)}
					</div>
				)}

				{activeSensorySlot && (
					<SensoryCapabilityCard
						key={activeSensorySlot}
						api={api}
						slot={activeSensorySlot}
						config={activeSensoryConfig}
						models={activeSensoryModels}
						busyIds={snapshots.busyIds}
						onConfigUpdated={snapshots.upsertSensoryConfig}
						onStartDownload={(id) => void snapshots.handleLocalDownload(id)}
						onCancelDownload={(id) => void snapshots.handleLocalCancel(id)}
						onDeleteModel={(id) => void snapshots.handleLocalDelete(id)}
						externalError={snapshots.sensoryError}
						onClearExternalError={() => snapshots.setSensoryError(null)}
						env={env}
						bootstrap={bootstrap}
						useMirror={useMirror}
					/>
				)}

				{activePanel === "env" && (
					<PetEnvPanel
						api={api}
						useMirror={useMirror}
						onChangeUseMirror={onChangeUseMirror}
						env={env}
						envChecking={envChecking}
						bootstrap={bootstrap}
						bootstrapBusy={bootstrapBusy}
						runtimeError={runtimeError}
						onRefreshEnv={onRefreshEnv}
						onRepairRuntime={onRepairRuntime}
						onCancelRuntimeBootstrap={onCancelRuntimeBootstrap}
						onModelsDirChanged={onModelsDirChanged}
					/>
				)}
			</ModelHubPanelShell>
		) : null;

	return (
		<div
			ref={lifecycle.containerRef}
			onCompositionStart={() => {
				lifecycle.isComposingRef.current = true;
			}}
			onCompositionEnd={() => {
				lifecycle.isComposingRef.current = false;
			}}
			className={isCardOnly ? "inline-block" : "relative z-30 flex flex-col items-end"}
		>
			{isCardOnly
				? panelNode
				: renderMode === "inline" && panelNode
					? typeof document !== "undefined"
						? createPortal(panelNode, document.body)
						: panelNode
					: null}
			{!isCardOnly && (
				<ModelHubOrbButton
					anchorBtnRef={lifecycle.anchorBtnRef}
					panelOpen={panelOpen}
					orbSizePx={orbSizePx}
					anyFeatureEnabled={anyFeatureEnabled}
					brainConfigured={brain.brainConfigured}
					onToggle={lifecycle.handleToggleHub}
				/>
			)}
		</div>
	);
}
