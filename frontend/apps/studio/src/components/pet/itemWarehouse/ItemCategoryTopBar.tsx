import type { PetItemCategorySpec, PetItemView } from "@muxiaokui/shared";
import { useMemo, useState } from "react";
import { ZineButton, ZineStamp } from "../../ZineUI";
import { type ItemCategoryFilter, generateCategorySlug } from "./itemWarehouseHelpers";

export interface ItemCategoryTopBarProps {
	effectiveCategories: readonly PetItemCategorySpec[];
	countsByCategory: Readonly<Record<string, number>>;
	categoryFilter: ItemCategoryFilter;
	uploadOpen: boolean;
	loading: boolean;
	anyBusy: boolean;
	pinnedPreviewItem: PetItemView | null;
	onCategoryFilterChange: (next: ItemCategoryFilter) => void;
	onToggleUploadOpen: () => void;
	onRefresh: () => void;
	onClearPreview: () => void;
	onPersistCategories: (
		nextCategories: PetItemCategorySpec[],
		successMsg: string,
	) => Promise<boolean>;
	onFeedback: (fb: { ok: boolean; text: string }) => void;
}

export function ItemCategoryTopBar({
	effectiveCategories,
	countsByCategory,
	categoryFilter,
	uploadOpen,
	loading,
	anyBusy,
	pinnedPreviewItem,
	onCategoryFilterChange,
	onToggleUploadOpen,
	onRefresh,
	onClearPreview,
	onPersistCategories,
	onFeedback,
}: ItemCategoryTopBarProps) {
	const [catManagerOpen, setCatManagerOpen] = useState(false);
	const [newCatLabel, setNewCatLabel] = useState("");
	const [newCatIcon, setNewCatIcon] = useState("✨");
	const [editingCatId, setEditingCatId] = useState<string | null>(null);
	const [editCatLabel, setEditCatLabel] = useState("");
	const [editCatIcon, setEditCatIcon] = useState("✨");
	const [confirmDeleteCatId, setConfirmDeleteCatId] = useState<string | null>(null);

	const customCategories = useMemo(
		() => effectiveCategories.filter((c) => !c.builtin),
		[effectiveCategories],
	);

	async function handleAddCustomCategory() {
		const label = newCatLabel.trim();
		if (!label) {
			onFeedback({ ok: false, text: "请输入新分类名称" });
			return;
		}
		const icon = newCatIcon.trim() || "✨";
		const id = generateCategorySlug(label, effectiveCategories);
		const next = [...effectiveCategories, { id, label, icon, builtin: false }];
		const ok = await onPersistCategories(next, `已添加物品分类「${icon} ${label}」`);
		if (ok) {
			setNewCatLabel("");
			setNewCatIcon("✨");
			setConfirmDeleteCatId(null);
		}
	}

	async function handleDeleteCustomCategory(catId: string) {
		const target = effectiveCategories.find((c) => c.id === catId);
		if (!target || target.builtin) {
			return;
		}
		const next = effectiveCategories.filter((c) => c.id !== catId);
		const ok = await onPersistCategories(
			next,
			`已删除分类「${target.label}」（原属物品已安全归入默认分类）`,
		);
		if (ok) {
			setConfirmDeleteCatId(null);
			if (editingCatId === catId) {
				setEditingCatId(null);
			}
		}
	}

	function handleStartEditCustomCategory(cat: PetItemCategorySpec) {
		if (cat.builtin) {
			return;
		}
		setConfirmDeleteCatId(null);
		setEditingCatId(cat.id);
		setEditCatLabel(cat.label);
		setEditCatIcon(cat.icon || "✨");
	}

	async function handleSaveEditCustomCategory(catId: string) {
		const label = editCatLabel.trim();
		if (!label) {
			onFeedback({ ok: false, text: "分类名称不能为空" });
			return;
		}
		const icon = editCatIcon.trim() || "✨";
		const next = effectiveCategories.map((c) => (c.id === catId ? { ...c, label, icon } : c));
		const ok = await onPersistCategories(next, `已更新分类为「${icon} ${label}」`);
		if (ok) {
			setEditingCatId(null);
		}
	}

	async function handleMoveCustomCategory(catId: string, delta: -1 | 1) {
		const customOnly = effectiveCategories.filter((c) => !c.builtin);
		const idx = customOnly.findIndex((c) => c.id === catId);
		const swapIdx = idx + delta;
		if (idx < 0 || swapIdx < 0 || swapIdx >= customOnly.length) {
			return;
		}
		const reordered = [...customOnly];
		const tmp = reordered[idx];
		if (!tmp || !reordered[swapIdx]) {
			return;
		}
		reordered[idx] = reordered[swapIdx];
		reordered[swapIdx] = tmp;
		const builtins = effectiveCategories.filter((c) => c.builtin);
		await onPersistCategories([...builtins, ...reordered], "已更新自定义分类顺序");
	}

	return (
		<div className="zine-clean-paper shrink-0 space-y-2 p-2.5">
			<div className="flex flex-wrap items-center justify-between gap-2">
				<div className="flex flex-wrap items-center gap-2">
					<span className="font-extrabold">物品仓库</span>
					<div className="flex flex-wrap gap-1">
						<button
							type="button"
							onClick={() => onCategoryFilterChange("all")}
							className={`rounded-md border px-2 py-0.5 text-[11px] font-bold transition ${
								categoryFilter === "all"
									? "border-amber-500 bg-amber-500/20"
									: "border-current/20 opacity-80 hover:opacity-100"
							}`}
						>
							全部 ({countsByCategory.all ?? 0})
						</button>
						{effectiveCategories.map((tab) => (
							<button
								key={tab.id}
								type="button"
								onClick={() => onCategoryFilterChange(tab.id)}
								className={`rounded-md border px-2 py-0.5 text-[11px] font-bold transition ${
									categoryFilter === tab.id
										? "border-amber-500 bg-amber-500/20"
										: "border-current/20 opacity-80 hover:opacity-100"
								}`}
							>
								{tab.icon} {tab.label} ({countsByCategory[tab.id] ?? 0})
							</button>
						))}
						<button
							type="button"
							onClick={() => setCatManagerOpen((v) => !v)}
							className={`rounded-md border border-dashed px-2 py-0.5 text-[11px] font-bold transition ${
								catManagerOpen
									? "border-amber-500 bg-amber-500/15"
									: "border-current/30 opacity-80 hover:opacity-100"
							}`}
						>
							{catManagerOpen ? "收起分类管理" : "⚙ 管理分类"}
						</button>
					</div>
				</div>

				<div className="flex items-center gap-1.5">
					<ZineButton
						variant={uploadOpen ? "default" : "primary"}
						size="sm"
						onClick={onToggleUploadOpen}
					>
						{uploadOpen ? "返回参数编辑" : "+ 新增物品"}
					</ZineButton>
					<ZineButton variant="default" size="sm" disabled={loading || anyBusy} onClick={onRefresh}>
						{loading ? "刷新中..." : "刷新"}
					</ZineButton>
				</div>
			</div>

			<div
				className="flex flex-wrap items-center justify-between gap-2 text-[11px]"
				style={{ color: "var(--zine-paper-fg-2)" }}
			>
				<span>
					头饰、食物、玩具与自定义分类都在这里统一管理；物品触发、持续互动玩法与节日换帽请统一到「交互规则」配置。
				</span>
				{pinnedPreviewItem && (
					<div className="flex items-center gap-2">
						<span className="font-bold" style={{ color: "var(--color-warning-text)" }}>
							舞台试戴中：{pinnedPreviewItem.name}
						</span>
						<button
							type="button"
							onClick={onClearPreview}
							className="rounded border border-current/25 px-2 py-0.5 text-[10px] font-bold hover:opacity-100"
						>
							取消试戴
						</button>
					</div>
				)}
			</div>

			{catManagerOpen && (
				<div className="space-y-2 rounded-xl border border-dashed border-current/25 p-2.5 text-[11px]">
					<div className="flex flex-wrap items-center justify-between gap-2">
						<span className="font-extrabold">
							自定义物品分类（内置头饰/食物/玩具保留，最多 24 个自定义分类）
						</span>
					</div>
					<div className="flex flex-wrap items-center gap-1.5">
						<input
							type="text"
							maxLength={8}
							value={newCatIcon}
							disabled={anyBusy}
							onChange={(e) => setNewCatIcon(e.target.value)}
							placeholder="图标"
							aria-label="新分类图标"
							className="h-7 w-14 rounded-lg border border-current/20 bg-transparent px-2 text-center text-xs focus:outline-none"
						/>
						<input
							type="text"
							maxLength={16}
							value={newCatLabel}
							disabled={anyBusy}
							onChange={(e) => setNewCatLabel(e.target.value)}
							onKeyDown={(e) => {
								if (e.key === "Enter") {
									e.preventDefault();
									void handleAddCustomCategory();
								}
							}}
							placeholder="新分类名称（如：兵器 / 茶饮 / 乐器）"
							aria-label="新分类名称"
							className="h-7 min-w-[180px] flex-1 rounded-lg border border-current/20 bg-transparent px-2.5 text-xs focus:outline-none"
						/>
						<ZineButton
							variant="primary"
							size="sm"
							disabled={anyBusy || !newCatLabel.trim()}
							onClick={() => void handleAddCustomCategory()}
						>
							+ 添加分类
						</ZineButton>
					</div>
					<div className="flex flex-wrap gap-1.5">
						{effectiveCategories.map((cat) => {
							const cIdx = customCategories.findIndex((c) => c.id === cat.id);
							const confirming = confirmDeleteCatId === cat.id;
							const editing = editingCatId === cat.id;
							if (editing && !cat.builtin) {
								return (
									<div
										key={cat.id}
										className="inline-flex flex-wrap items-center gap-1 rounded-lg border border-amber-500/70 bg-amber-500/10 px-2 py-1"
									>
										<input
											type="text"
											maxLength={8}
											value={editCatIcon}
											disabled={anyBusy}
											onChange={(e) => setEditCatIcon(e.target.value)}
											aria-label="编辑分类图标"
											className="h-6 w-11 rounded border border-current/25 bg-transparent px-1 text-center text-xs focus:outline-none"
										/>
										<input
											type="text"
											maxLength={16}
											value={editCatLabel}
											disabled={anyBusy}
											onChange={(e) => setEditCatLabel(e.target.value)}
											onKeyDown={(e) => {
												if (e.key === "Enter") {
													e.preventDefault();
													void handleSaveEditCustomCategory(cat.id);
												} else if (e.key === "Escape") {
													e.preventDefault();
													setEditingCatId(null);
												}
											}}
											aria-label="编辑分类名称"
											className="h-6 w-28 rounded border border-current/25 bg-transparent px-2 text-xs focus:outline-none"
										/>
										<button
											type="button"
											disabled={anyBusy || !editCatLabel.trim()}
											onClick={() => void handleSaveEditCustomCategory(cat.id)}
											className="rounded bg-amber-600 px-1.5 py-0.5 text-[10px] font-bold text-white disabled:opacity-40"
										>
											保存
										</button>
										<button
											type="button"
											onClick={() => setEditingCatId(null)}
											className="rounded border border-current/25 px-1.5 py-0.5 text-[10px] font-bold"
										>
											取消
										</button>
									</div>
								);
							}
							return (
								<div
									key={cat.id}
									className="inline-flex items-center gap-1.5 rounded-lg border border-current/20 px-2 py-1"
								>
									<span>
										{cat.icon} <strong>{cat.label}</strong>
									</span>
									{cat.builtin ? (
										<ZineStamp label="内置" tone="info" />
									) : (
										<>
											<button
												type="button"
												disabled={anyBusy}
												onClick={() => handleStartEditCustomCategory(cat)}
												className="rounded border border-current/25 px-1.5 py-0.5 text-[10px] font-bold hover:border-amber-500"
												title="修改名称与图标"
											>
												编辑
											</button>
											<button
												type="button"
												disabled={anyBusy || cIdx <= 0}
												onClick={() => void handleMoveCustomCategory(cat.id, -1)}
												className="rounded border border-current/20 px-1 text-[10px] disabled:opacity-35"
												title="左移"
											>
												←
											</button>
											<button
												type="button"
												disabled={anyBusy || cIdx >= customCategories.length - 1}
												onClick={() => void handleMoveCustomCategory(cat.id, 1)}
												className="rounded border border-current/20 px-1 text-[10px] disabled:opacity-35"
												title="右移"
											>
												→
											</button>
											{confirming ? (
												<>
													<button
														type="button"
														disabled={anyBusy}
														onClick={() => void handleDeleteCustomCategory(cat.id)}
														className="rounded bg-rose-600 px-1.5 py-0.5 text-[10px] font-bold text-white"
													>
														确认删
													</button>
													<button
														type="button"
														onClick={() => setConfirmDeleteCatId(null)}
														className="rounded border border-current/20 px-1 text-[10px]"
													>
														取消
													</button>
												</>
											) : (
												<button
													type="button"
													disabled={anyBusy}
													onClick={() => setConfirmDeleteCatId(cat.id)}
													className="rounded border border-rose-500/40 px-1.5 py-0.5 text-[10px] font-bold text-rose-600"
												>
													删
												</button>
											)}
										</>
									)}
								</div>
							);
						})}
					</div>
				</div>
			)}
		</div>
	);
}
