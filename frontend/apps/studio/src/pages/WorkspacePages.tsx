import { StudioApiClient } from "@muxiaokui/shared";
import { useEffect, useMemo, useRef, useState } from "react";
import { BundleImportPreviewModal } from "../components/BundleImportPreviewModal";
import { ZineButton, ZineStamp } from "../components/ZineUI";
import { VoiceEnginePanel } from "../components/pet/VoiceEnginePanel";
import { VoicePackWorkshopPanel } from "../components/pet/VoicePackWorkshopPanel";
import { useStudioTtsEngine } from "../components/pet/useStudioTtsEngine";
import { AssetsSidebarNav } from "./workspace/AssetsSidebarNav";
import { PackCatalogGrid } from "./workspace/PackCatalogGrid";
import { PackMetaEditorForm } from "./workspace/PackMetaEditorForm";
import {
	type AssetsSubTab,
	useAssetsWorkspaceController,
} from "./workspace/useAssetsWorkspaceController";

export { DiagnosticsPage, type DiagnosticsPageProps } from "./workspace/DiagnosticsPageView";
export type { AssetsSubTab };

export interface AssetsPageProps {
	initialSubTab?: AssetsSubTab;
	subTabIntentNonce?: number;
	useMirror?: boolean;
	onDirtyChange?: (dirty: boolean) => void;
}

export function AssetsPage({
	initialSubTab = "pack",
	subTabIntentNonce = 0,
	useMirror = true,
	onDirtyChange,
}: AssetsPageProps = {}) {
	const api = useMemo(() => new StudioApiClient(), []);
	const [subTab, setSubTab] = useState<AssetsSubTab>(initialSubTab);
	const [feedback, setFeedback] = useState<{ ok: boolean; text: string } | null>(null);
	const [voicePackDirty, setVoicePackDirty] = useState(false);

	const ttsEngine = useStudioTtsEngine(api, setFeedback, useMirror);
	const importInputRef = useRef<HTMLInputElement | null>(null);
	const appliedIntentNonceRef = useRef(subTabIntentNonce);

	useEffect(() => {
		if (subTabIntentNonce !== appliedIntentNonceRef.current) {
			appliedIntentNonceRef.current = subTabIntentNonce;
			setSubTab(initialSubTab);
		}
	}, [initialSubTab, subTabIntentNonce]);

	const ctrl = useAssetsWorkspaceController({
		api,
		voicePackDirty,
		onFeedback: setFeedback,
		onDirtyChange,
	});

	const { bundleImport, selectedPack } = ctrl;

	return (
		<div className="flex flex-1 flex-col lg:min-h-0 lg:flex-row lg:overflow-hidden">
			<input
				ref={importInputRef}
				name="packImportZip"
				type="file"
				accept=".zip,application/zip"
				onChange={(e) => {
					const file = e.target.files?.[0];
					e.target.value = "";
					if (file) {
						void bundleImport.beginImport(file);
					}
				}}
				className="hidden"
				aria-label="选择要导入的角色包 ZIP 文件"
			/>

			{bundleImport.pending && (
				<BundleImportPreviewModal
					key={`${bundleImport.pending.file.name}-${bundleImport.pending.file.size}-${bundleImport.pending.file.lastModified}`}
					fileName={bundleImport.pending.file.name}
					preview={bundleImport.pending.preview}
					importing={bundleImport.importing}
					errorText={bundleImport.importError}
					onCancel={bundleImport.cancelPending}
					onConfirm={(mode, selection) => void bundleImport.confirmImport(mode, selection)}
				/>
			)}

			<AssetsSidebarNav
				subTab={subTab}
				ffmpegReady={ctrl.ffmpegReady}
				metaDirty={ctrl.metaDirty}
				voicePackDirty={voicePackDirty}
				packs={ctrl.packs}
				selectedPackId={selectedPack?.id ?? null}
				importing={ctrl.importing}
				loading={ctrl.loading}
				onSubTabChange={setSubTab}
				onSelectPack={ctrl.handleSelectPack}
				onOpenCreatePack={() => {
					setSubTab("pack");
					ctrl.setCreateOpen(true);
				}}
				onTriggerImportZip={() => importInputRef.current?.click()}
				onRefreshPacks={() => void ctrl.loadPacks()}
			/>

			<div className="flex min-w-0 flex-1 flex-col p-3 lg:min-h-0 lg:overflow-hidden lg:p-3.5">
				{feedback && (
					<div
						className="mb-2.5 flex shrink-0 items-center justify-between gap-3 rounded-xl px-4 py-2 text-xs font-bold"
						style={{
							background: feedback.ok ? "var(--color-success-light)" : "var(--color-danger-light)",
							color: feedback.ok ? "var(--color-success-text)" : "var(--color-danger-text)",
							border: `1.5px solid ${feedback.ok ? "var(--color-success)" : "var(--color-danger)"}`,
						}}
					>
						<span>{feedback.text}</span>
						<button
							type="button"
							onClick={() => setFeedback(null)}
							className="rounded px-2 py-0.5 text-[11px] opacity-75 hover:opacity-100"
						>
							关闭
						</button>
					</div>
				)}

				{subTab === "pack" && (
					<div className="flex-1 space-y-4 overflow-y-auto pr-0.5 lg:min-h-0">
						<PackCatalogGrid
							api={api}
							packs={ctrl.packs}
							selectedPackId={selectedPack?.id ?? null}
							status={{
								ffmpegReady: ctrl.ffmpegReady,
								loading: ctrl.loading,
								importing: ctrl.importing,
								activatingId: ctrl.activatingId,
								deletingId: ctrl.deletingId,
								confirmDeleteId: ctrl.confirmDeleteId,
								exportingId: ctrl.exportingId,
								exportingPersona: ctrl.exportingPersona,
								uploadingPackId: ctrl.uploadingOp?.packId ?? null,
							}}
							createForm={{
								open: ctrl.createOpen,
								name: ctrl.newPackName,
								desc: ctrl.newPackDesc,
								creating: ctrl.creating,
								onToggle: () => ctrl.setCreateOpen((prev) => !prev),
								onClose: () => ctrl.setCreateOpen(false),
								onNameChange: ctrl.setNewPackName,
								onDescChange: ctrl.setNewPackDesc,
								onSubmit: (name, desc) => void ctrl.createPack(name, desc),
							}}
							actions={{
								onExportPersonaCard: (personaName, includePluginConfig) =>
									void ctrl.handleExportPersonaCard(personaName, includePluginConfig),
								onTriggerImportZip: () => importInputRef.current?.click(),
								onRefreshPacks: () => void ctrl.loadPacks(),
								onSelectPack: ctrl.handleSelectPack,
								onActivatePack: (id) => void ctrl.handleActivatePack(id),
								onExportPack: (id) => void ctrl.handleExportPack(id),
								onRequestDeletePack: ctrl.setConfirmDeleteId,
								onCancelDeletePack: () => ctrl.setConfirmDeleteId(null),
								onConfirmDeletePack: (id) => void ctrl.handleDeletePack(id),
							}}
							onFeedback={setFeedback}
						/>

						{selectedPack && (
							<PackMetaEditorForm
								pack={selectedPack}
								activePackName={ctrl.activePackName}
								draft={ctrl.metaDraft}
								status={{
									metaDirty: ctrl.metaDirty,
									savingMeta: ctrl.savingMeta,
									activatingId: ctrl.activatingId,
									uploadingOp: ctrl.uploadingOp,
								}}
								actions={{
									onPatchDraft: ctrl.patchMetaDraft,
									onSaveMeta: () => void ctrl.handleSaveMeta(),
									onActivatePack: (id) => void ctrl.handleActivatePack(id),
									onUploadMedia: (slot, file) => void ctrl.handleUploadMedia(slot, file),
									onDeleteMedia: (slot) => void ctrl.handleDeleteMedia(slot),
									onJumpToVoicePackTab: () => setSubTab("voicepack"),
								}}
							/>
						)}
					</div>
				)}

				{subTab === "voicemodel" && (
					<div className="flex-1 space-y-4 overflow-y-auto pr-0.5 lg:min-h-0">
						<VoiceEnginePanel engine={ttsEngine} />
					</div>
				)}

				{selectedPack ? (
					<section
						className={
							subTab === "voicepack"
								? "zine-paper-card flex flex-1 flex-col p-3 lg:min-h-0 lg:overflow-hidden lg:p-3.5"
								: "hidden"
						}
					>
						<div className="zine-dashed-bottom mb-2.5 flex shrink-0 flex-wrap items-center justify-between gap-2 pb-2">
							<div className="min-w-0">
								<div className="flex flex-wrap items-center gap-2">
									<h2 className="truncate text-[15px] font-extrabold tracking-tight">
										台词与语音包：{selectedPack.name}
									</h2>
									{selectedPack.active && <ZineStamp label="当前使用" tone="success" />}
								</div>
								<p className="mt-0.5 text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
									左侧选择说话场景，右侧编辑台词并一键生成配音；在「Live2D 形象 →
									交互规则」中可以直接选用这些配音。
								</p>
							</div>
							<div className="flex shrink-0 items-center gap-1.5">
								{!selectedPack.active && (
									<ZineButton
										variant="default"
										size="sm"
										disabled={ctrl.activatingId !== null}
										onClick={() => void ctrl.handleActivatePack(selectedPack.id)}
									>
										{ctrl.activatingId === selectedPack.id ? "切换中..." : "设为当前使用"}
									</ZineButton>
								)}
							</div>
						</div>

						<VoicePackWorkshopPanel
							api={api}
							selectedPackId={selectedPack.id}
							engine={ttsEngine}
							onDirtyChange={setVoicePackDirty}
							onFeedback={setFeedback}
						/>
					</section>
				) : (
					subTab === "voicepack" && (
						<section className="zine-paper-card flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center text-xs">
							<p style={{ color: "var(--zine-paper-fg-2)" }}>
								{ctrl.loading ? "正在加载角色包列表..." : "暂无可用角色包，请先新建或导入角色包。"}
							</p>
							{!ctrl.loading && (
								<ZineButton
									variant="primary"
									size="sm"
									onClick={() => {
										setSubTab("pack");
										ctrl.setCreateOpen(true);
									}}
								>
									+ 前往新建角色包
								</ZineButton>
							)}
						</section>
					)
				)}
			</div>
		</div>
	);
}
