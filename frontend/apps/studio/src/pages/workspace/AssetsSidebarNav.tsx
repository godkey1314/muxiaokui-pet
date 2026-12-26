import type { CharacterPackView } from "@muxiaokui/shared";
import { ZineButton } from "../../components/ZineUI";
import type { AssetsSubTab } from "./useAssetsWorkspaceController";

export interface AssetsSidebarNavProps {
	subTab: AssetsSubTab;
	ffmpegReady: boolean;
	metaDirty: boolean;
	voicePackDirty: boolean;
	packs: readonly CharacterPackView[];
	selectedPackId: string | null;
	importing: boolean;
	loading: boolean;
	onSubTabChange: (next: AssetsSubTab) => void;
	onSelectPack: (packId: string) => void;
	onOpenCreatePack: () => void;
	onTriggerImportZip: () => void;
	onRefreshPacks: () => void;
}

export function AssetsSidebarNav({
	subTab,
	ffmpegReady,
	metaDirty,
	voicePackDirty,
	packs,
	selectedPackId,
	importing,
	loading,
	onSubTabChange,
	onSelectPack,
	onOpenCreatePack,
	onTriggerImportZip,
	onRefreshPacks,
}: AssetsSidebarNavProps) {
	const tabs: readonly { key: AssetsSubTab; label: string; dirty: boolean }[] = [
		{ key: "pack", label: "角色设定与音色", dirty: metaDirty },
		{ key: "voicemodel", label: "语音模型", dirty: false },
		{ key: "voicepack", label: "台词与语音包", dirty: voicePackDirty },
	];

	return (
		<aside
			aria-label="音色与角色包二级菜单"
			className="zine-chrome zine-sidebar flex shrink-0 flex-col justify-between gap-2.5 border-b border-current/15 p-3 lg:w-[196px] lg:gap-3 lg:border-b-0"
		>
			<div className="min-h-0 space-y-2.5 overflow-y-auto lg:space-y-3">
				<div className="hidden space-y-1 px-1 lg:block">
					<div className="text-[11px] font-extrabold tracking-wide opacity-75">音色与角色包</div>
					<div className="text-[10px] opacity-65">
						{ffmpegReady ? "音频转换工具就绪" : "音频转换工具未就绪"}
					</div>
				</div>

				<div className="flex flex-wrap items-center justify-between gap-2 lg:block">
					<nav className="flex flex-row gap-1 overflow-x-auto lg:flex-col lg:overflow-x-visible">
						{tabs.map((tab) => {
							const active = subTab === tab.key;
							return (
								<button
									key={tab.key}
									type="button"
									onClick={() => onSubTabChange(tab.key)}
									aria-current={active ? "page" : undefined}
									title={tab.dirty ? "存在未保存修改" : undefined}
									className={`zine-nav-item flex items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-left text-xs font-semibold whitespace-nowrap ${
										active ? "is-active" : ""
									}`}
								>
									<span className="flex items-center gap-1.5">
										<span>{tab.label}</span>
										{tab.dirty && (
											<span
												aria-label="有未保存修改"
												className="inline-block h-2 w-2 rounded-full ring-1 ring-white/80"
												style={{ background: "var(--color-danger)" }}
											/>
										)}
									</span>
								</button>
							);
						})}
					</nav>

					<div className="flex flex-wrap items-center gap-1.5 lg:hidden">
						{packs.length > 0 && (
							<select
								value={selectedPackId ?? ""}
								onChange={(e) => onSelectPack(e.target.value)}
								aria-label="选择角色包"
								className="max-w-[170px] rounded-lg border border-current/25 px-2 py-1 text-[11px] font-semibold focus:outline-none"
								style={{
									background: "var(--zine-chrome-btn-bg)",
									color: "var(--zine-desk-fg)",
								}}
							>
								{packs.map((pack) => (
									<option key={pack.id} value={pack.id}>
										{pack.name}
										{pack.active ? "（启用中）" : ""}
									</option>
								))}
							</select>
						)}
						<ZineButton variant="chrome" size="sm" onClick={onOpenCreatePack}>
							+ 新建
						</ZineButton>
						<ZineButton
							variant="chrome"
							size="sm"
							disabled={importing}
							onClick={onTriggerImportZip}
						>
							导入
						</ZineButton>
					</div>
				</div>

				{packs.length > 0 && (
					<div className="zine-desk-divider-top hidden space-y-1.5 pt-3 lg:block">
						<div className="px-1 text-[10px] font-bold tracking-wide opacity-65">
							编辑中角色包（{packs.length}）
						</div>
						<div className="space-y-1">
							{packs.map((pack) => {
								const isSelected = selectedPackId === pack.id;
								return (
									<button
										key={pack.id}
										type="button"
										onClick={() => onSelectPack(pack.id)}
										className={`w-full rounded-lg border px-2 py-1.5 text-left transition ${
											isSelected ? "font-bold" : "opacity-80 hover:bg-current/10 hover:opacity-100"
										}`}
										style={
											isSelected
												? {
														background: "var(--zine-chrome-btn-hover)",
														borderColor: "var(--zine-chrome-btn-border)",
													}
												: { borderColor: "transparent" }
										}
									>
										<div className="flex items-center justify-between gap-1 text-[11px]">
											<span className="truncate">{pack.name}</span>
											{pack.active && (
												<span
													className="shrink-0 rounded px-1.5 py-0.5 text-[9px] font-extrabold"
													style={{
														background: "var(--color-success-light)",
														color: "var(--color-success-text)",
														border: "1px solid var(--color-success)",
													}}
												>
													启用
												</span>
											)}
										</div>
										<div className="truncate text-[10px] opacity-65">我的角色包</div>
									</button>
								);
							})}
						</div>
					</div>
				)}
			</div>

			<div className="zine-desk-divider-top hidden space-y-1.5 pt-3 lg:block">
				<div className="flex flex-wrap gap-1.5">
					<ZineButton variant="chrome" size="sm" onClick={onOpenCreatePack}>
						+ 新建包
					</ZineButton>
					<ZineButton variant="chrome" size="sm" disabled={importing} onClick={onTriggerImportZip}>
						{importing ? "导入中..." : "导入"}
					</ZineButton>
				</div>
				<div>
					<ZineButton variant="chrome" size="sm" disabled={loading} onClick={onRefreshPacks}>
						{loading ? "刷新中..." : "刷新列表"}
					</ZineButton>
				</div>
			</div>
		</aside>
	);
}
