import { PET_STATE_VARS_MAX_COUNT } from "@muxiaokui/shared";
import { ZineStamp } from "../../ZineUI";
import type { EditorStateVar } from "../ruleTemplates";
import {
	STATE_VAR_TYPE_META,
	type StateVarRuleUsageItem,
	formatStateVarSummary,
} from "./stateVarHelpers";

export interface StateVarListSidebarProps {
	draftVars: readonly EditorStateVar[];
	selectedUid: string | null;
	confirmDeleteUid: string | null;
	usageMap: ReadonlyMap<string, readonly StateVarRuleUsageItem[]>;
	categoryLabelMap: Readonly<Record<string, string>>;
	onSelect: (uid: string) => void;
	onAdd: () => void;
	onRequestDelete: (uid: string) => void;
	onConfirmDelete: (uid: string) => void;
	onCancelDelete: () => void;
}

export function StateVarListSidebar({
	draftVars,
	selectedUid,
	confirmDeleteUid,
	usageMap,
	categoryLabelMap,
	onSelect,
	onAdd,
	onRequestDelete,
	onConfirmDelete,
	onCancelDelete,
}: StateVarListSidebarProps) {
	return (
		<div className="flex min-w-0 flex-col gap-2 lg:col-span-5 xl:col-span-4 lg:min-h-0">
			<div className="flex shrink-0 items-center justify-between gap-2 px-0.5">
				<span className="font-extrabold">状态列表（{draftVars.length}）</span>
				<button
					type="button"
					disabled={draftVars.length >= PET_STATE_VARS_MAX_COUNT}
					onClick={onAdd}
					className="rounded-md border border-current/25 px-2 py-0.5 text-[10px] font-bold hover:border-amber-500 disabled:opacity-40"
				>
					+ 新增状态
				</button>
			</div>

			{draftVars.length === 0 ? (
				<div
					className="zine-clean-paper flex flex-1 items-center justify-center p-5 text-center text-[11px]"
					style={{ color: "var(--zine-paper-fg-2)" }}
				>
					暂无玩法状态。点击右上角「+ 新增状态」创建计数器或开关。
				</div>
			) : (
				<div className="max-h-[400px] space-y-2 overflow-y-auto pr-1 lg:max-h-none lg:min-h-0 lg:flex-1">
					{draftVars.map((sv) => {
						const isSelected = selectedUid === sv._uid;
						const meta = STATE_VAR_TYPE_META[sv.type];
						const confirming = confirmDeleteUid === sv._uid;
						const refCount = usageMap.get(sv.key.trim().toLowerCase())?.length ?? 0;
						return (
							<div
								key={sv._uid}
								className="zine-clean-paper space-y-2 p-2.5 transition"
								style={{
									borderWidth: "1.5px",
									borderColor: isSelected ? "var(--color-primary)" : undefined,
									background: isSelected
										? "color-mix(in srgb, var(--color-periwinkle-100), var(--theme-field-bg) 68%)"
										: undefined,
								}}
							>
								<div className="flex items-center gap-2">
									<button
										type="button"
										onClick={() => onSelect(sv._uid)}
										className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border border-current/20 bg-black/5 text-base"
									>
										{sv.hud?.icon?.trim() || meta.icon}
									</button>
									<button
										type="button"
										onClick={() => onSelect(sv._uid)}
										className="min-w-0 flex-1 text-left"
									>
										<div className="truncate font-extrabold">
											{sv.label.trim() || "(未命名状态)"}
										</div>
										<div
											className="truncate text-[10px]"
											style={{ color: "var(--zine-paper-fg-2)" }}
										>
											{formatStateVarSummary(sv, categoryLabelMap)}
										</div>
									</button>
								</div>

								<div className="flex items-center justify-between gap-1.5 pt-0.5 text-[10px]">
									<div className="flex items-center gap-1.5">
										<ZineStamp label={meta.short} tone={meta.tone} />
										<span style={{ color: "var(--zine-paper-fg-2)" }}>
											{refCount > 0 ? `被 ${refCount} 处使用` : "未使用"}
										</span>
									</div>
									<div className="flex items-center gap-1">
										{confirming ? (
											<>
												<button
													type="button"
													onClick={() => onConfirmDelete(sv._uid)}
													className="rounded bg-rose-600 px-1.5 py-0.5 font-bold text-white"
												>
													确认删
												</button>
												<button
													type="button"
													onClick={onCancelDelete}
													className="rounded border border-current/25 px-1.5 py-0.5 font-bold"
												>
													取消
												</button>
											</>
										) : (
											<button
												type="button"
												onClick={() => onRequestDelete(sv._uid)}
												className="rounded border border-rose-500/40 px-1.5 py-0.5 font-bold text-rose-600 hover:bg-rose-500/10"
											>
												删除
											</button>
										)}
									</div>
								</div>
							</div>
						);
					})}
				</div>
			)}
		</div>
	);
}
