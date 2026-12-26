import type { Live2DModelView } from "@muxiaokui/shared";
import { ZineButton } from "../ZineUI";
import type { RightWorkbenchTab } from "./useLive2DCharacterData";

export interface Live2DWorkbenchNavTab {
	readonly key: RightWorkbenchTab;
	readonly label: string;
	readonly count: number;
	readonly dirty: boolean;
}

export interface Live2DWorkbenchSidebarProps {
	activeModelId: string | null;
	activeModelName: string;
	selectedModel: Live2DModelView | null;
	navTabs: readonly Live2DWorkbenchNavTab[];
	rightTab: RightWorkbenchTab;
	loading: boolean;
	onSelectTab: (tab: RightWorkbenchTab) => void;
	onJumpToVoicePack?: () => void;
	onRefreshModels: () => void;
}

export function Live2DWorkbenchSidebar({
	activeModelId,
	activeModelName,
	selectedModel,
	navTabs,
	rightTab,
	loading,
	onSelectTab,
	onJumpToVoicePack,
	onRefreshModels,
}: Live2DWorkbenchSidebarProps) {
	const renderSidebarActions = (compact: boolean) => (
		<>
			{onJumpToVoicePack && (
				<button
					type="button"
					onClick={onJumpToVoicePack}
					title={compact ? undefined : "台词与配音已统一归到「音色与角色包」"}
					className={
						compact
							? "zine-nav-item rounded-lg px-2 py-1.5 text-[11px] font-semibold whitespace-nowrap"
							: "zine-nav-item flex w-full items-center justify-between rounded-lg px-2.5 py-1.5 text-left text-xs font-semibold"
					}
				>
					<span>{compact ? "语音包 ↗" : "角色语音包"}</span>
					{!compact && <span className="text-[11px] opacity-75">↗</span>}
				</button>
			)}
			<ZineButton variant="chrome" size="sm" disabled={loading} onClick={onRefreshModels}>
				{loading ? "刷新中..." : compact ? "刷新" : "刷新形象"}
			</ZineButton>
		</>
	);

	return (
		<aside
			aria-label="Live2D 二级菜单"
			className="zine-chrome zine-sidebar flex shrink-0 flex-col justify-between gap-2.5 border-b border-current/15 p-3 lg:w-[176px] lg:gap-3 lg:border-b-0"
		>
			<div className="space-y-2.5 lg:space-y-3">
				<div className="hidden space-y-1 px-1 lg:block">
					<div className="text-[11px] font-extrabold tracking-wide opacity-75">桌宠形象</div>
					<div className="truncate text-[10px] opacity-65" title={activeModelName}>
						当前启用：{activeModelName}
					</div>
					{selectedModel && selectedModel.id !== activeModelId && (
						<div
							className="truncate text-[10px] font-bold text-amber-300"
							title={selectedModel.name}
						>
							编辑中：{selectedModel.name}
						</div>
					)}
				</div>

				<div className="flex flex-wrap items-center justify-between gap-2 lg:block">
					<nav className="flex min-w-0 flex-1 flex-row gap-1 overflow-x-auto lg:flex-col lg:overflow-x-visible">
						{navTabs.map((tab) => {
							const active = rightTab === tab.key;
							return (
								<button
									key={tab.key}
									type="button"
									onClick={() => onSelectTab(tab.key)}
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
									<span className="font-mono text-[10px] opacity-75">{tab.count}</span>
								</button>
							);
						})}
					</nav>

					<div className="flex shrink-0 items-center gap-1.5 lg:hidden">
						{renderSidebarActions(true)}
					</div>
				</div>
			</div>
			<div className="zine-desk-divider-top hidden space-y-2 pt-3 lg:block">
				{renderSidebarActions(false)}
			</div>
		</aside>
	);
}
