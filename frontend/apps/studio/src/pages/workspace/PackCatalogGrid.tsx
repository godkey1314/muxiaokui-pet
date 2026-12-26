import type { CharacterPackView, StudioApiClient } from "@muxiaokui/shared";
import { useState } from "react";
import { ZineButton, ZineCard, ZineStamp, ZineTicket } from "../../components/ZineUI";
import { DshPersonaExportPanel } from "./DshPersonaExportPanel";

export interface PackCatalogStatus {
	ffmpegReady: boolean;
	loading: boolean;
	importing: boolean;
	activatingId: string | null;
	deletingId: string | null;
	confirmDeleteId: string | null;
	exportingId: string | null;
	exportingPersona: boolean;
	uploadingPackId: string | null;
}

export interface PackCreateFormControl {
	open: boolean;
	name: string;
	desc: string;
	creating: boolean;
	onToggle: () => void;
	onClose: () => void;
	onNameChange: (value: string) => void;
	onDescChange: (value: string) => void;
	onSubmit: (name: string, desc: string) => void;
}

export interface PackCatalogActions {
	onExportPersonaCard: (personaName: string, includePluginConfig: boolean) => void;
	onTriggerImportZip: () => void;
	onRefreshPacks: () => void;
	onSelectPack: (packId: string) => void;
	onActivatePack: (packId: string) => void;
	onExportPack: (packId: string) => void;
	onRequestDeletePack: (packId: string) => void;
	onCancelDeletePack: () => void;
	onConfirmDeletePack: (packId: string) => void;
}

export interface PackCatalogGridProps {
	api: StudioApiClient;
	packs: readonly CharacterPackView[];
	selectedPackId: string | null;
	status: PackCatalogStatus;
	createForm: PackCreateFormControl;
	actions: PackCatalogActions;
	onFeedback: (fb: { ok: boolean; text: string } | null) => void;
}

export function PackCatalogGrid({
	api,
	packs,
	selectedPackId,
	status,
	createForm,
	actions,
	onFeedback,
}: PackCatalogGridProps) {
	const [personaPanelOpen, setPersonaPanelOpen] = useState(false);

	function handleSubmitCreatePack(e: React.FormEvent<HTMLFormElement>) {
		e.preventDefault();
		createForm.onSubmit(createForm.name, createForm.desc);
	}

	return (
		<ZineCard
			title="音色与角色包"
			subtitle="角色包保存桌宠使用的参考音色、角色设定与专属语音包。桌宠的外形请到「Live2D 形象」里管理。"
			headerRight={
				<div className="flex flex-wrap items-center gap-2">
					<ZineStamp
						label={status.ffmpegReady ? "音频转换工具已就绪" : "音频转换工具未就绪"}
						tone={status.ffmpegReady ? "success" : "warning"}
					/>
					<ZineButton variant="primary" size="sm" onClick={createForm.onToggle}>
						{createForm.open ? "收起表单" : "+ 新建角色包"}
					</ZineButton>
					<ZineButton
						variant="default"
						size="sm"
						disabled={status.importing}
						onClick={actions.onTriggerImportZip}
					>
						{status.importing ? "导入校验中..." : "导入资产 .zip"}
					</ZineButton>
					<ZineButton
						variant="default"
						size="sm"
						onClick={() => setPersonaPanelOpen((prev) => !prev)}
					>
						{personaPanelOpen ? "收起 DSH 角色卡" : "导出 DSH 角色卡"}
					</ZineButton>
					<ZineButton
						variant="default"
						size="sm"
						disabled={status.loading}
						onClick={actions.onRefreshPacks}
					>
						{status.loading ? "刷新中..." : "刷新"}
					</ZineButton>
				</div>
			}
		>
			{personaPanelOpen && (
				<DshPersonaExportPanel
					api={api}
					exportingPersona={status.exportingPersona}
					onExportPersonaCard={actions.onExportPersonaCard}
					onFeedback={onFeedback}
				/>
			)}

			{createForm.open && (
				<form
					onSubmit={handleSubmitCreatePack}
					className="zine-clean-paper mb-5 space-y-3 p-4 text-xs"
				>
					<div className="font-extrabold">新建角色包</div>
					<div className="grid gap-3 md:grid-cols-2">
						<label className="space-y-1">
							<span className="block text-[11px] font-bold">角色包名称（必填）</span>
							<input
								name="newPackName"
								type="text"
								required
								value={createForm.name}
								onChange={(e) => createForm.onNameChange(e.target.value)}
								placeholder="例如：竹林夜雨 · 温柔版"
								className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1.5 text-xs focus:outline-none"
							/>
						</label>
						<label className="space-y-1">
							<span className="block text-[11px] font-bold">简介说明（可选）</span>
							<input
								name="newPackDesc"
								type="text"
								value={createForm.desc}
								onChange={(e) => createForm.onDescChange(e.target.value)}
								placeholder="自定义的参考音色与角色设定"
								className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1.5 text-xs focus:outline-none"
							/>
						</label>
					</div>
					<div className="flex items-center justify-end gap-2">
						<ZineButton variant="default" size="sm" onClick={createForm.onClose}>
							取消
						</ZineButton>
						<ZineButton variant="primary" size="sm" type="submit" disabled={createForm.creating}>
							{createForm.creating ? "创建中..." : "确认创建"}
						</ZineButton>
					</div>
				</form>
			)}

			<div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
				{packs.map((pack) => {
					const isSelected = selectedPackId === pack.id;
					const isConfirmingDel = status.confirmDeleteId === pack.id;
					return (
						<div
							key={pack.id}
							className="zine-clean-paper flex flex-col justify-between space-y-3 p-4 text-xs transition"
							style={{
								borderWidth: "1.5px",
								borderColor: isSelected ? "var(--color-primary)" : undefined,
							}}
						>
							<div className="space-y-2">
								<div className="flex items-start justify-between gap-2">
									<button
										type="button"
										onClick={() => actions.onSelectPack(pack.id)}
										className="min-w-0 text-left"
									>
										<div className="truncate text-sm font-extrabold">{pack.name}</div>
									</button>
									<div className="flex flex-wrap justify-end gap-1">
										{pack.active && <ZineStamp label="当前使用" tone="success" />}
										<ZineStamp label="我的角色包" tone="neutral" />
									</div>
								</div>

								<p
									className="line-clamp-2 min-h-[2rem] text-[11px]"
									style={{ color: "var(--zine-paper-fg-2)" }}
								>
									{pack.description || "暂无简介"}
								</p>

								<div className="flex flex-wrap gap-1.5">
									<ZineTicket label={pack.refAudio.exists ? "参考音色 ✓" : "参考音色 —"} />
								</div>
							</div>

							<div className="zine-dashed-top flex flex-wrap items-center gap-1.5 pt-2.5">
								<ZineButton
									variant={isSelected ? "primary" : "default"}
									size="sm"
									onClick={() => actions.onSelectPack(pack.id)}
								>
									{isSelected ? "编辑中" : "编辑"}
								</ZineButton>
								{!pack.active && (
									<ZineButton
										variant="default"
										size="sm"
										disabled={status.activatingId !== null}
										onClick={() => actions.onActivatePack(pack.id)}
									>
										{status.activatingId === pack.id ? "切换中..." : "设为当前使用"}
									</ZineButton>
								)}
								<ZineButton
									variant="default"
									size="sm"
									disabled={status.exportingId !== null}
									onClick={() => actions.onExportPack(pack.id)}
								>
									{status.exportingId === pack.id ? "打包中..." : "导出 .zip"}
								</ZineButton>
								{isConfirmingDel ? (
									<>
										<ZineButton
											variant="danger"
											size="sm"
											disabled={status.deletingId !== null}
											onClick={() => actions.onConfirmDeletePack(pack.id)}
										>
											{status.deletingId === pack.id ? "删除中..." : "确认删除"}
										</ZineButton>
										<ZineButton variant="default" size="sm" onClick={actions.onCancelDeletePack}>
											取消
										</ZineButton>
									</>
								) : (
									<ZineButton
										variant="danger"
										size="sm"
										disabled={status.deletingId !== null || status.uploadingPackId === pack.id}
										onClick={() => actions.onRequestDeletePack(pack.id)}
									>
										删除
									</ZineButton>
								)}
							</div>
						</div>
					);
				})}
			</div>
		</ZineCard>
	);
}
