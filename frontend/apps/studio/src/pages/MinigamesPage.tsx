import { StudioApiClient } from "@muxiaokui/shared";
import { useCallback, useMemo, useRef, useState } from "react";
import { ZineButton, ZineStamp } from "../components/ZineUI";
import type {
	MinigameCompanionEcho,
	MinigameStagePreviewSignal,
} from "../components/minigame/MinigameCompanionStage";
import { CreateMinigameGuideModal } from "../components/minigame/MinigameSandboxFrame";
import { AnimationPickerModal, VoicePackPickerModal } from "../components/pet/PetAssetPickerModals";
import { MinigameBindingsTab } from "./minigames/MinigameBindingsTab";
import { MinigameInfoTab, MinigameOverridesTab } from "./minigames/MinigameOverridesAndInfoTabs";
import { MinigamePlayStagePane } from "./minigames/MinigamePlayStagePane";
import { MinigameTopToolbar } from "./minigames/MinigameTopToolbar";
import {
	type MinigameRightTabKey,
	evaluateMinigameCompanionEcho,
} from "./minigames/minigamePageHelpers";
import { useMinigamePackageAndOverrides } from "./minigames/useMinigamePackageAndOverrides";
import { useMinigameWorkspaceData } from "./minigames/useMinigameWorkspaceData";

export interface MinigamesPageProps {
	onDirtyChange?: (dirty: boolean) => void;
}

export function MinigamesPage({ onDirtyChange }: MinigamesPageProps) {
	const rootApi = useMemo(() => new StudioApiClient(), []);

	const [feedback, setFeedback] = useState<{ ok: boolean; text: string } | null>(null);
	const [guideOpen, setGuideOpen] = useState(false);
	const [rightTab, setRightTab] = useState<MinigameRightTabKey>("bindings");
	const [brokenCoverUrls, setBrokenCoverUrls] = useState<Record<string, boolean>>({});
	const [echo, setEcho] = useState<MinigameCompanionEcho | null>(null);
	const [previewSignal, setPreviewSignal] = useState<MinigameStagePreviewSignal | null>(null);
	const previewSeqRef = useRef(0);

	const emitStagePreview = useCallback((signal: Omit<MinigameStagePreviewSignal, "seq">) => {
		const nextSeq = ++previewSeqRef.current;
		setPreviewSignal({ ...signal, seq: nextSeq });
	}, []);

	const resetStageEcho = useCallback(() => {
		setEcho(null);
		emitStagePreview({ kind: "clear" });
	}, [emitStagePreview]);

	const ws = useMinigameWorkspaceData({
		rootApi,
		onDirtyChange,
		onFeedback: setFeedback,
		onResetStageEcho: resetStageEcho,
	});

	const pkg = useMinigamePackageAndOverrides({
		rootApi,
		scopedApi: ws.scopedApi,
		confirm: ws.confirm,
		loading: ws.loading,
		selectedModelId: ws.selectedModelId,
		selectedGame: ws.selectedGame,
		draftTexts: ws.draftTexts,
		workspace: ws.workspaceBridge,
		onResetStageEcho: resetStageEcho,
		onFeedback: setFeedback,
	});

	const triggerCompanionEcho = useCallback(
		(eventKey: string, source: "iframe" | "simulate", payload?: Record<string, unknown>) => {
			const res = evaluateMinigameCompanionEcho({
				selectedGame: ws.selectedGame,
				draftBindings: ws.draftBindings,
				rulesById: ws.rulesById,
				selectedModel: ws.selectedModel,
				petAnimations: ws.petAnimations,
				voicePack: ws.voicePack,
				voiceSlotsByKey: ws.voiceSlotsByKey,
				eventKey,
				source,
				payload,
			});
			if (!res) return;
			setEcho(res.echo);
			if (res.preview) {
				emitStagePreview(res.preview);
			}
		},
		[
			ws.selectedGame,
			ws.draftBindings,
			ws.rulesById,
			ws.selectedModel,
			ws.petAnimations,
			ws.voicePack,
			ws.voiceSlotsByKey,
			emitStagePreview,
		],
	);

	const handleIframeEvent = useCallback(
		(eventKey: string, payload: Record<string, unknown>) => {
			triggerCompanionEcho(eventKey, "iframe", payload);
		},
		[triggerCompanionEcho],
	);

	const handleIframeUndeclaredEvent = useCallback(
		(eventKey: string, _payload: Record<string, unknown>) => {
			setEcho({
				eventKey,
				eventLabel: eventKey,
				source: "iframe",
				status: "undeclared",
				summary: `收到未在 game.json 中声明的事件 key「${eventKey}」（桌宠玩家端会自动忽略）。请核对 PetGame.emit(...) 拼写，或在 game.json 的 events[] 中补充声明后同名覆盖更新。`,
				bubbleText: "",
				voiceSlotLabel: "",
				voiceLineText: "",
				voiceAudioUrl: null,
				voiceLineKey: "",
				timestamp: Date.now(),
			});
		},
		[],
	);

	const markCoverBroken = useCallback((url: string) => {
		setBrokenCoverUrls((prev) => ({ ...prev, [url]: true }));
	}, []);

	const pickerBinding = ws.activePicker
		? (ws.draftBindings.find((b) => b.eventKey === ws.activePicker?.eventKey) ?? null)
		: null;

	const l2SlotCount = ws.selectedGame
		? ws.selectedGame.overrides.assets.length + ws.selectedGame.overrides.texts.length
		: 0;

	return (
		<div className="flex h-full min-h-0 flex-col gap-3 p-4 text-xs">
			<MinigameTopToolbar
				games={ws.games}
				selectedGame={ws.selectedGame}
				selectedModel={ws.selectedModel}
				loading={ws.loading}
				importBusy={pkg.importBusy}
				gameActionBusyId={ws.gameActionBusyId}
				exportingGameId={pkg.exportingGameId}
				feedback={feedback}
				importDiagnostics={pkg.importDiagnostics}
				onSelectGame={(id) => void ws.handleSelectGame(id)}
				onToggleGameEnabled={(game) => void pkg.handleToggleGameEnabled(game)}
				onExportGame={(game) => void pkg.handleExportGame(game)}
				onDeleteGame={(game) => void pkg.handleDeleteGame(game)}
				onImportZipChange={(ev) => void pkg.handleImportZipChange(ev)}
				onOpenGuide={() => setGuideOpen(true)}
				onRefresh={() => {
					void (async () => {
						if (await ws.confirmDiscardDirty()) {
							void ws.loadWorkspace(ws.workspaceBridge.getSelectedGameId() || undefined);
						}
					})();
				}}
				onDismissFeedback={() => setFeedback(null)}
				onDismissDiagnostics={() => pkg.setImportDiagnostics([])}
			/>

			<div className="grid min-h-0 flex-1 grid-cols-1 gap-3 lg:grid-cols-12">
				<MinigamePlayStagePane
					loading={ws.loading}
					selectedGame={ws.selectedGame}
					selectedModel={ws.selectedModel}
					coverBusy={pkg.coverBusy}
					brokenCoverUrls={brokenCoverUrls}
					echo={echo}
					previewSignal={previewSignal}
					onMarkCoverBroken={markCoverBroken}
					onUploadCover={(file) => void pkg.handleUploadCover(file)}
					onResetCover={() => void pkg.handleResetCover()}
					onIframeEvent={handleIframeEvent}
					onIframeUndeclaredEvent={handleIframeUndeclaredEvent}
					onIframeReportScore={ws.handleIframeReportScore}
					onIframeSaveState={ws.handleIframeSaveState}
					onWaitForStateIdle={ws.waitForStateIdle}
					onSimulateEvent={(eventKey) => triggerCompanionEcho(eventKey, "simulate")}
				/>

				<section className="zine-paper-card flex min-h-0 flex-col overflow-hidden lg:col-span-5 [color-scheme:light]">
					{!ws.selectedGame ? (
						<div className="flex flex-1 items-center justify-center p-6 text-center opacity-60">
							选择小游戏后在此配置陪玩事件绑定与素材替换
						</div>
					) : (
						<>
							<div className="zine-dashed-bottom flex shrink-0 flex-wrap items-center justify-between gap-2 px-3.5 py-2">
								<div
									role="tablist"
									aria-label="小游戏配置页签"
									className="flex items-center gap-1.5"
								>
									{(
										[
											{
												key: "bindings" as const,
												label: `陪玩事件绑定 (${ws.selectedGame.events.length})`,
											},
											{
												key: "overrides" as const,
												label: `素材与文案 (${l2SlotCount})`,
											},
											{ key: "info" as const, label: "游戏信息与纪录" },
										] as const
									).map((t) => {
										const active = rightTab === t.key;
										return (
											<button
												key={t.key}
												type="button"
												role="tab"
												aria-selected={active}
												onClick={() => setRightTab(t.key)}
												className={`rounded-lg border px-2.5 py-1 text-[11px] font-extrabold transition ${
													active
														? "border-amber-500 bg-amber-500/20"
														: "border-current/18 bg-white/60 opacity-75 hover:opacity-100"
												}`}
											>
												{t.label}
											</button>
										);
									})}
								</div>

								{rightTab === "bindings" && (
									<div className="flex items-center gap-1.5">
										{ws.bindingsDirty && <ZineStamp label="有未保存改动" tone="warning" />}
										<ZineButton
											variant="primary"
											size="sm"
											disabled={ws.savingBindings || !ws.bindingsDirty}
											onClick={() => void ws.handleSaveBindings()}
										>
											{ws.savingBindings ? "保存中..." : "保存绑定"}
										</ZineButton>
									</div>
								)}
							</div>

							<div className="min-h-0 flex-1 overflow-y-auto p-3.5">
								{rightTab === "bindings" && (
									<MinigameBindingsTab
										selectedGame={ws.selectedGame}
										draftThrottleMs={ws.draftThrottleMs}
										draftBindings={ws.draftBindings}
										expandedEventKeys={ws.expandedEventKeys}
										voiceSlotsByKey={ws.voiceSlotsByKey}
										animationsById={ws.animationsById}
										rulesById={ws.rulesById}
										performOnlyRules={ws.performOnlyRules}
										onThrottleMsChange={ws.setDraftThrottleMs}
										onToggleExpandEvent={(eventKey) =>
											ws.setExpandedEventKeys((prev) => ({
												...prev,
												[eventKey]: !prev[eventKey],
											}))
										}
										onUpdateBinding={ws.updateBinding}
										onUpdateCustomReaction={ws.updateCustomReaction}
										onOpenPicker={ws.setActivePicker}
									/>
								)}

								{rightTab === "overrides" && (
									<MinigameOverridesTab
										selectedGame={ws.selectedGame}
										l2SlotCount={l2SlotCount}
										uploadingSlotKey={pkg.uploadingSlotKey}
										downloadingSlotKey={pkg.downloadingSlotKey}
										draftTexts={ws.draftTexts}
										textsDirty={ws.textsDirty}
										savingTexts={pkg.savingTexts}
										onUploadAssetOverride={(slotKey, file) =>
											void pkg.handleUploadAssetOverride(slotKey, file)
										}
										onDownloadDefaultAsset={(slotKey, url, defaultPath) =>
											void pkg.handleDownloadDefaultAsset(slotKey, url, defaultPath)
										}
										onResetAssetOverride={(slotKey) => void pkg.handleResetAssetOverride(slotKey)}
										onDraftTextChange={(slotKey, val) =>
											ws.setDraftTexts((prev) => ({ ...prev, [slotKey]: val }))
										}
										onSaveTextOverrides={() => void pkg.handleSaveTextOverrides()}
										onResetAllTexts={() => void pkg.handleResetAllTexts()}
									/>
								)}

								{rightTab === "info" && (
									<MinigameInfoTab
										selectedGame={ws.selectedGame}
										coverBusy={pkg.coverBusy}
										gameActionBusyId={ws.gameActionBusyId}
										brokenCoverUrls={brokenCoverUrls}
										onMarkCoverBroken={markCoverBroken}
										onUploadCover={(file) => void pkg.handleUploadCover(file)}
										onResetCover={() => void pkg.handleResetCover()}
										onResetScore={() => void ws.handleResetScore()}
									/>
								)}
							</div>
						</>
					)}
				</section>
			</div>

			<VoicePackPickerModal
				open={ws.activePicker?.kind === "voice"}
				voicePack={ws.voicePack}
				selectedSlot={pickerBinding?.custom?.voiceSlot ?? null}
				onSelect={(slot) => {
					if (ws.activePicker?.kind === "voice") {
						ws.updateCustomReaction(ws.activePicker.eventKey, { voiceSlot: slot ?? "" });
					}
				}}
				onClose={() => ws.setActivePicker(null)}
			/>

			<AnimationPickerModal
				open={ws.activePicker?.kind === "performance"}
				title="选择人物演出"
				mode="single"
				animations={ws.performanceAnimations}
				selectedId={pickerBinding?.custom?.performanceId ?? null}
				onSelectSingle={(id) => {
					if (ws.activePicker?.kind === "performance") {
						ws.updateCustomReaction(ws.activePicker.eventKey, { performanceId: id ?? "" });
					}
				}}
				onClose={() => ws.setActivePicker(null)}
			/>

			<CreateMinigameGuideModal
				open={guideOpen}
				downloadingTemplate={pkg.downloadingTemplate}
				onDownloadTemplate={() => void pkg.handleDownloadTemplate()}
				onClose={() => setGuideOpen(false)}
			/>
		</div>
	);
}
