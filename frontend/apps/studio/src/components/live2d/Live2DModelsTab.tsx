import { formatFileSize } from "../../utils/format";
import { BundleImportPreviewModal } from "../BundleImportPreviewModal";
import { ZineButton, ZineStamp, ZineTicket } from "../ZineUI";
import { Live2DBundleExportCard } from "./Live2DBundleExportCard";
import type { useLive2DCharacterData } from "./useLive2DCharacterData";
import type { useLive2DModelMutations } from "./useLive2DModelMutations";

export interface Live2DModelsTabProps {
	charData: ReturnType<typeof useLive2DCharacterData>;
	mutations: ReturnType<typeof useLive2DModelMutations>;
}

export function Live2DModelsTab({ charData, mutations }: Live2DModelsTabProps) {
	const { models, selectedModel } = charData;
	return (
		<div className="grid flex-1 gap-3.5 lg:min-h-0 lg:grid-cols-12">
			{/* Left: Installed Models Horizontal Grid */}
			<div className="flex min-w-0 flex-col gap-2.5 lg:min-h-0 lg:col-span-7">
				<div className="flex shrink-0 flex-wrap items-center justify-between gap-2 px-0.5 text-xs">
					<div className="flex items-center gap-2">
						<span className="font-extrabold">已安装形象（{models.length}）</span>
						<span className="text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
							点击卡片可在左侧实时预览
						</span>
					</div>
				</div>

				<div
					className={`grid flex-1 content-start gap-3 overflow-y-auto pr-1 lg:min-h-0 ${
						models.length <= 1 ? "grid-cols-1" : "sm:grid-cols-2"
					}`}
				>
					{models.map((item) => {
						const isSelected = selectedModel?.id === item.id;
						const isConfirming = mutations.confirmDeleteId === item.id;
						return (
							<div
								key={item.id}
								className="zine-clean-paper flex flex-col justify-between space-y-2.5 p-3.5 text-xs transition"
								style={{
									borderWidth: "1.5px",
									borderColor: isSelected ? "var(--color-primary)" : undefined,
								}}
							>
								<div className="space-y-2">
									<div className="flex items-start justify-between gap-2">
										<button
											type="button"
											onClick={() => mutations.handleSelectModel(item.id)}
											className="min-w-0 flex-1 text-left"
										>
											<div className="truncate text-sm font-extrabold">{item.name}</div>
										</button>
										<div className="flex shrink-0 flex-wrap justify-end gap-1">
											{item.active && <ZineStamp label="启用中" tone="success" />}
											<ZineStamp
												label={item.builtin ? "默认内置" : "本地导入"}
												tone={item.builtin ? "info" : "neutral"}
											/>
										</div>
									</div>

									<p
										className="line-clamp-2 text-[11px]"
										style={{ color: "var(--zine-paper-fg-2)" }}
									>
										{item.description || "暂无简介"}
									</p>

									<div className="flex flex-wrap gap-1.5">
										<ZineTicket label={`表情 ×${item.expressionCount}`} />
										<ZineTicket label={`动作 ×${item.motionGroupCount}`} />
										<ZineTicket label={formatFileSize(item.totalBytes)} />
									</div>
								</div>

								<div className="zine-dashed-top flex flex-wrap items-center gap-1.5 pt-2">
									<ZineButton
										variant={isSelected ? "primary" : "default"}
										size="sm"
										onClick={() => mutations.handleSelectModel(item.id)}
									>
										{isSelected ? "预览中" : "实时预览"}
									</ZineButton>
									{!item.active && (
										<ZineButton
											variant="default"
											size="sm"
											disabled={mutations.activatingId !== null}
											onClick={() => void mutations.handleActivate(item.id)}
										>
											{mutations.activatingId === item.id ? "切换中..." : "设为启用"}
										</ZineButton>
									)}
									<ZineButton
										variant="default"
										size="sm"
										onClick={() => mutations.handleOpenExportPanel(item)}
									>
										导出角色包
									</ZineButton>
									{!item.builtin &&
										(isConfirming ? (
											<>
												<ZineButton
													variant="danger"
													size="sm"
													disabled={mutations.deletingId !== null}
													onClick={() => void mutations.handleDelete(item.id)}
												>
													{mutations.deletingId === item.id ? "删除中..." : "确认删除"}
												</ZineButton>
												<ZineButton
													variant="default"
													size="sm"
													onClick={() => mutations.setConfirmDeleteId(null)}
												>
													取消
												</ZineButton>
											</>
										) : (
											<ZineButton
												variant="danger"
												size="sm"
												disabled={mutations.deletingId !== null}
												onClick={() => mutations.setConfirmDeleteId(item.id)}
											>
												删除
											</ZineButton>
										))}
								</div>
							</div>
						);
					})}
				</div>
			</div>

			{/* Right: Export 3-Folder Bundle + Drag-and-drop .zip Importer + Metadata */}
			<div className="flex min-w-0 flex-col gap-3 overflow-y-auto pr-1 lg:min-h-0 lg:col-span-5">
				{mutations.exportTarget && (
					<Live2DBundleExportCard
						exportTarget={mutations.exportTarget}
						exportPacks={mutations.exportPacks}
						exportIncludeVoice={mutations.exportIncludeVoice}
						exportVoicePackId={mutations.exportVoicePackId}
						exportPersonas={mutations.exportPersonas}
						exportPersonasLoading={mutations.exportPersonasLoading}
						exportIncludePersona={mutations.exportIncludePersona}
						exportPersonaName={mutations.exportPersonaName}
						exportIncludePluginConfig={mutations.exportIncludePluginConfig}
						exportMinigameCandidates={mutations.exportMinigameCandidates}
						exportIncludeMinigames={mutations.exportIncludeMinigames}
						exportMinigameIds={mutations.exportMinigameIds}
						exportingBundle={mutations.exportingBundle}
						onClose={() => mutations.setExportTarget(null)}
						onSetExportIncludeVoice={mutations.setExportIncludeVoice}
						onSetExportVoicePackId={mutations.setExportVoicePackId}
						onSetExportIncludePersona={mutations.setExportIncludePersona}
						onSetExportPersonaName={mutations.setExportPersonaName}
						onSetExportIncludePluginConfig={mutations.setExportIncludePluginConfig}
						onSetExportIncludeMinigames={mutations.setExportIncludeMinigames}
						onToggleExportMinigame={(id, checked) =>
							mutations.setExportMinigameIds((prev) =>
								checked ? [...new Set([...prev, id])] : prev.filter((x) => x !== id),
							)
						}
						onReloadExportOptions={() =>
							void mutations.loadExportOptions(mutations.exportTarget?.id)
						}
						onConfirmExport={() => void mutations.handleConfirmExportBundle()}
					/>
				)}

				{mutations.bundleImport.pending && (
					<BundleImportPreviewModal
						key={`${mutations.bundleImport.pending.file.name}-${mutations.bundleImport.pending.file.size}-${mutations.bundleImport.pending.file.lastModified}`}
						fileName={mutations.bundleImport.pending.file.name}
						preview={mutations.bundleImport.pending.preview}
						importing={mutations.bundleImport.importing}
						errorText={mutations.bundleImport.importError}
						onCancel={mutations.bundleImport.cancelPending}
						onConfirm={(mode, selection) =>
							void mutations.bundleImport.confirmImport(mode, selection)
						}
					/>
				)}

				<div className="zine-clean-paper space-y-3 p-4 text-xs">
					<div className="flex items-center justify-between gap-2">
						<span className="font-extrabold">导入形象 / 角色资产包（.zip）</span>
						<ZineTicket label="自动识别三目录包 · ≤384MB" />
					</div>
					<div className="grid gap-2 sm:grid-cols-2">
						<input
							type="text"
							value={mutations.importName}
							disabled={mutations.importing}
							onChange={(e) => mutations.setImportName(e.target.value)}
							placeholder="可选：给新形象起个名字"
							className="rounded-lg border border-current/20 bg-transparent px-2.5 py-1.5 text-xs focus:outline-none"
						/>
						<input
							type="text"
							value={mutations.importDesc}
							disabled={mutations.importing}
							onChange={(e) => mutations.setImportDesc(e.target.value)}
							placeholder="可选：写一句备注说明"
							className="rounded-lg border border-current/20 bg-transparent px-2.5 py-1.5 text-xs focus:outline-none"
						/>
					</div>

					<input
						ref={mutations.importInputRef}
						name="live2dImportZip"
						type="file"
						accept=".zip,application/zip"
						disabled={mutations.importing}
						onChange={(e) => {
							const file = e.target.files?.[0];
							e.target.value = "";
							if (file) {
								void mutations.handleImportZip(file);
							}
						}}
						className="hidden"
						aria-label="选择 Live2D 形象压缩包"
					/>

					<section
						aria-label="形象压缩包拖拽导入区"
						onDragOver={(e) => {
							if (mutations.importing) {
								return;
							}
							e.preventDefault();
							mutations.setDragOver(true);
						}}
						onDragLeave={() => mutations.setDragOver(false)}
						onDrop={(e) => {
							e.preventDefault();
							mutations.setDragOver(false);
							const file = e.dataTransfer.files?.[0];
							if (file) {
								void mutations.handleImportZip(file);
							}
						}}
						className={`rounded-xl border border-dashed px-4 py-4 text-center transition ${
							mutations.dragOver ? "border-amber-400 bg-amber-400/15" : "border-current/25"
						} ${mutations.importing ? "opacity-60" : ""}`}
					>
						<p className="font-bold">
							{mutations.importing
								? mutations.bundleImport.previewing
									? "正在生成差异预览..."
									: "正在导入资产包..."
								: "将 Live2D 形象压缩包（.zip）拖到此处，或点击下方按钮选择"}
						</p>
						<p className="mt-1 text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
							自动识别三目录分享包（含 Live2D + 专属物品/演出/规则 + 语音包 + 小游戏本体 + DSH
							角色卡 + 插件配置），也直接兼容外部 Live2D 压缩包；选择后会先展示差异预览，可按 ID
							增量勾选新增/变更项，或强制覆盖更新
						</p>
						<div className="mt-3">
							<ZineButton
								variant="primary"
								size="sm"
								disabled={mutations.importing}
								onClick={() => mutations.importInputRef.current?.click()}
							>
								{mutations.importing ? "导入中..." : "选择 .zip 导入形象"}
							</ZineButton>
						</div>
					</section>
				</div>

				{selectedModel && !selectedModel.builtin ? (
					<div className="zine-clean-paper space-y-2.5 p-4 text-xs">
						<div className="flex items-center justify-between gap-2">
							<span className="font-extrabold">编辑自定义形象信息</span>
							<ZineButton
								variant="primary"
								size="sm"
								disabled={mutations.savingMeta || !mutations.metaDirty}
								onClick={() => void mutations.handleSaveMeta()}
							>
								{mutations.savingMeta ? "保存中..." : mutations.metaDirty ? "保存信息" : "已保存"}
							</ZineButton>
						</div>
						<label className="block space-y-1">
							<span className="text-[11px] font-bold">形象名称</span>
							<input
								type="text"
								value={mutations.editName}
								onChange={(e) => mutations.setEditName(e.target.value)}
								className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1.5 text-xs focus:outline-none"
							/>
						</label>
						<label className="block space-y-1">
							<span className="text-[11px] font-bold">形象简介</span>
							<input
								type="text"
								value={mutations.editDesc}
								onChange={(e) => mutations.setEditDesc(e.target.value)}
								className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1.5 text-xs focus:outline-none"
							/>
						</label>
					</div>
				) : selectedModel ? (
					<div
						className="zine-clean-paper space-y-1.5 p-3.5 text-[11px] leading-relaxed"
						style={{ color: "var(--zine-paper-fg-2)" }}
					>
						<div className="font-extrabold" style={{ color: "var(--zine-paper-fg)" }}>
							默认形象说明
						</div>
						<p>
							当前选中的默认内置形象受保护，不可覆盖或删除；你可以直接在左侧调整大小和位置并保存，也可以在上方导入自己的
							Live2D 形象压缩包。
						</p>
					</div>
				) : null}
			</div>
		</div>
	);
}
