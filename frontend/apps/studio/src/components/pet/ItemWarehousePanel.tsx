import {
	DEFAULT_BUILTIN_ITEM_CATEGORIES,
	type PetItemAnchor,
	type PetItemCategorySpec,
	type PetItemView,
	type StudioApiClient,
	normalizePetItemAnchor,
} from "@muxiaokui/shared";
import type { Dispatch, SetStateAction } from "react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useConfirm } from "../StudioConfirmDialog";
import { ItemCategoryTopBar } from "./itemWarehouse/ItemCategoryTopBar";
import { ItemCreateForm } from "./itemWarehouse/ItemCreateForm";
import { ItemDetailEditor } from "./itemWarehouse/ItemDetailEditor";
import { ItemInventoryList } from "./itemWarehouse/ItemInventoryList";
import {
	INITIAL_ITEM_EDIT_DRAFT,
	ITEM_MAX_FRAMES,
	type ItemCategoryFilter,
	type ItemEditDraft,
	buildItemUpdatePayload,
	createItemEditDraft,
	isItemDraftDirty,
	validateItemImageFiles,
} from "./itemWarehouse/itemWarehouseHelpers";

export interface ItemWarehousePanelProps {
	api: StudioApiClient;
	items: PetItemView[];
	categories: PetItemCategorySpec[];
	loading: boolean;
	previewItemId: string | null;
	onPreviewItemIdChange: (id: string | null) => void;
	selectedId: string;
	onSelectId: (id: string) => void;
	onDraftAnchorChange: (override: { id: string; anchor: PetItemAnchor } | null) => void;
	onDirtyChange?: (dirty: boolean) => void;
	onItemsChange: Dispatch<SetStateAction<PetItemView[]>>;
	onCategoriesChange: Dispatch<SetStateAction<PetItemCategorySpec[]>>;
	onRefresh: () => Promise<void>;
	onFeedback: (fb: { ok: boolean; text: string }) => void;
}

export function ItemWarehousePanel({
	api,
	items,
	categories,
	loading,
	previewItemId,
	onPreviewItemIdChange,
	selectedId,
	onSelectId,
	onDraftAnchorChange,
	onDirtyChange,
	onItemsChange,
	onCategoriesChange,
	onRefresh,
	onFeedback,
}: ItemWarehousePanelProps) {
	const confirm = useConfirm();
	const [categoryFilter, setCategoryFilter] = useState<ItemCategoryFilter>("all");
	const [savingCategories, setSavingCategories] = useState(false);
	const [uploadOpen, setUploadOpen] = useState(false);
	const [uploading, setUploading] = useState(false);
	const [draft, setDraft] = useState<ItemEditDraft>(INITIAL_ITEM_EDIT_DRAFT);

	const [saving, setSaving] = useState(false);
	const [replacingFrames, setReplacingFrames] = useState(false);
	const [togglingId, setTogglingId] = useState<string | null>(null);
	const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);
	const [deletingId, setDeletingId] = useState<string | null>(null);

	const syncedIdRef = useRef<string | null>(null);
	const isDirtyRef = useRef(false);
	const writeAbortRef = useRef<AbortController | null>(null);
	const anyBusy =
		uploading ||
		saving ||
		savingCategories ||
		replacingFrames ||
		togglingId !== null ||
		deletingId !== null;

	const beginWrite = useCallback((): AbortController | null => {
		if (writeAbortRef.current !== null) return null;
		const ctrl = new AbortController();
		writeAbortRef.current = ctrl;
		return ctrl;
	}, []);

	const finishWrite = useCallback((ctrl: AbortController) => {
		if (writeAbortRef.current === ctrl) {
			writeAbortRef.current = null;
		}
	}, []);

	useEffect(() => {
		return () => {
			writeAbortRef.current?.abort();
			writeAbortRef.current = null;
			onDirtyChange?.(false);
		};
	}, [onDirtyChange]);

	const effectiveCategories = useMemo<PetItemCategorySpec[]>(
		() => (categories.length > 0 ? categories : [...DEFAULT_BUILTIN_ITEM_CATEGORIES]),
		[categories],
	);

	const categoryLabelMap = useMemo(() => {
		const map: Record<string, string> = {};
		for (const c of effectiveCategories) {
			map[c.id] = c.label;
		}
		return map;
	}, [effectiveCategories]);

	const countsByCategory = useMemo(() => {
		const counts: Record<string, number> = { all: items.length };
		for (const c of effectiveCategories) {
			counts[c.id] = 0;
		}
		for (const item of items) {
			counts[item.category] = (counts[item.category] ?? 0) + 1;
		}
		return counts;
	}, [items, effectiveCategories]);

	async function persistCategories(
		nextCategories: PetItemCategorySpec[],
		successMsg: string,
	): Promise<boolean> {
		if (anyBusy) return false;
		const ctrl = beginWrite();
		if (!ctrl) return false;
		setSavingCategories(true);
		try {
			const res = await api.updateStudioPetItemCategories(
				{ categories: nextCategories },
				ctrl.signal,
			);
			if (ctrl.signal.aborted) return false;
			const updatedCats = res.categories ?? [...DEFAULT_BUILTIN_ITEM_CATEGORIES];
			onCategoriesChange(updatedCats);
			onItemsChange(res.items);
			if (categoryFilter !== "all" && !updatedCats.some((c) => c.id === categoryFilter)) {
				setCategoryFilter("all");
			}
			setDraft((prev) =>
				updatedCats.some((c) => c.id === prev.category) ? prev : { ...prev, category: "toy" },
			);
			onFeedback({ ok: true, text: successMsg });
			return true;
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") return false;
			onFeedback({
				ok: false,
				text: err instanceof Error ? err.message : "保存物品分类失败",
			});
			return false;
		} finally {
			finishWrite(ctrl);
			setSavingCategories(false);
		}
	}

	const filteredItems = useMemo(() => {
		const list =
			categoryFilter === "all" ? items : items.filter((item) => item.category === categoryFilter);
		return [...list].sort(
			(a, b) => a.inventoryOrder - b.inventoryOrder || a.name.localeCompare(b.name),
		);
	}, [items, categoryFilter]);

	const selected = useMemo(
		() => items.find((item) => item.id === selectedId) ?? filteredItems[0] ?? items[0] ?? null,
		[items, filteredItems, selectedId],
	);

	useEffect(() => {
		if (!selected) {
			syncedIdRef.current = null;
			onDraftAnchorChange(null);
			return;
		}
		if (syncedIdRef.current !== selected.id) {
			syncedIdRef.current = selected.id;
			setDraft(createItemEditDraft(selected));
			onDraftAnchorChange(null);
			return;
		}
		if (!isDirtyRef.current) {
			setDraft(createItemEditDraft(selected));
		}
	}, [selected, onDraftAnchorChange]);

	const isDirty = useMemo(() => isItemDraftDirty(selected, draft), [selected, draft]);
	isDirtyRef.current = isDirty;

	useEffect(() => {
		onDirtyChange?.(isDirty);
	}, [isDirty, onDirtyChange]);

	const handleSelectItem = useCallback(
		async (nextId: string): Promise<boolean> => {
			if (nextId !== selected?.id && isDirtyRef.current) {
				const ok = await confirm({
					title: "切换物品条目",
					message: "当前物品有未保存的设置修改，切换条目会丢失未保存内容，确定切换吗？",
					confirmLabel: "确定切换",
					tone: "warning",
				});
				if (!ok) return false;
			}
			setUploadOpen(false);
			onSelectId(nextId);
			return true;
		},
		[selected?.id, onSelectId, confirm],
	);

	function handleAnchorSlider(patch: Partial<PetItemAnchor>) {
		if (!selected) return;
		const nextAnchor = normalizePetItemAnchor({ ...draft.anchor, ...patch });
		setDraft((prev) => ({ ...prev, anchor: nextAnchor }));
		onDraftAnchorChange({ id: selected.id, anchor: nextAnchor });
		if (previewItemId !== selected.id) {
			onPreviewItemIdChange(selected.id);
		}
	}

	async function handleReplaceFrames(fileList: FileList | null) {
		if (!selected || anyBusy) return;
		const validated = validateItemImageFiles(
			fileList,
			`单个物品最多支持 ${ITEM_MAX_FRAMES} 张图片`,
		);
		if (!validated) return;
		if ("error" in validated) {
			onFeedback({ ok: false, text: validated.error });
			return;
		}
		const ctrl = beginWrite();
		if (!ctrl) return;
		setReplacingFrames(true);
		try {
			const updated = await api.replaceStudioPetItemFrames(
				selected.id,
				validated.files,
				ctrl.signal,
			);
			if (ctrl.signal.aborted) return;
			onItemsChange((prev) => prev.map((it) => (it.id === updated.id ? updated : it)));
			onFeedback({
				ok: true,
				text: `已替换「${updated.name}」的图片帧（共 ${updated.frameCount} 张），桌宠端即时生效`,
			});
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") return;
			onFeedback({
				ok: false,
				text: err instanceof Error ? err.message : "替换物品图片失败",
			});
		} finally {
			finishWrite(ctrl);
			setReplacingFrames(false);
		}
	}

	async function handleQuickToggleEnabled(item: PetItemView) {
		if (anyBusy) return;
		const ctrl = beginWrite();
		if (!ctrl) return;
		setTogglingId(item.id);
		try {
			const updated = await api.updateStudioPetItem(
				item.id,
				{ enabled: !item.enabled },
				ctrl.signal,
			);
			if (ctrl.signal.aborted) return;
			onItemsChange((prev) => prev.map((it) => (it.id === updated.id ? updated : it)));
			if (syncedIdRef.current === updated.id) {
				setDraft((prev) => ({ ...prev, enabled: updated.enabled }));
			}
			onFeedback({
				ok: true,
				text: `已${updated.enabled ? "启用" : "停用"}物品「${updated.name}」`,
			});
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") return;
			onFeedback({
				ok: false,
				text: err instanceof Error ? err.message : "更新物品开关失败",
			});
		} finally {
			finishWrite(ctrl);
			setTogglingId(null);
		}
	}

	async function handleSaveSelected() {
		if (!selected || anyBusy) return;
		const targetId = selected.id;
		const trimmedName = draft.name.trim();
		if (!trimmedName) {
			onFeedback({ ok: false, text: "物品名称不能为空" });
			return;
		}
		const ctrl = beginWrite();
		if (!ctrl) return;
		setSaving(true);
		try {
			const updated = await api.updateStudioPetItem(
				targetId,
				buildItemUpdatePayload(draft, trimmedName),
				ctrl.signal,
			);
			if (ctrl.signal.aborted) return;
			onItemsChange((prev) => prev.map((it) => (it.id === updated.id ? updated : it)));
			if (syncedIdRef.current === targetId) {
				setDraft(createItemEditDraft(updated));
				onDraftAnchorChange(null);
			}
			if (!updated.equippable && previewItemId === updated.id) {
				onPreviewItemIdChange(null);
			}
			onFeedback({ ok: true, text: `已保存物品「${updated.name}」的参数设置` });
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") return;
			onFeedback({
				ok: false,
				text: err instanceof Error ? err.message : "保存物品设置失败",
			});
		} finally {
			finishWrite(ctrl);
			setSaving(false);
		}
	}

	async function handleDelete(item: PetItemView) {
		if (anyBusy || item.builtin) return;
		const ctrl = beginWrite();
		if (!ctrl) return;
		setDeletingId(item.id);
		try {
			await api.deleteStudioPetItem(item.id, ctrl.signal);
			if (ctrl.signal.aborted) return;
			setConfirmDeleteId(null);
			onItemsChange((prev) => prev.filter((it) => it.id !== item.id));
			if (previewItemId === item.id) onPreviewItemIdChange(null);
			if (syncedIdRef.current === item.id) {
				syncedIdRef.current = null;
				onDraftAnchorChange(null);
				onSelectId("");
			}
			onFeedback({ ok: true, text: `已删除物品「${item.name}」` });
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") return;
			onFeedback({
				ok: false,
				text: err instanceof Error ? err.message : "删除物品失败",
			});
		} finally {
			finishWrite(ctrl);
			setDeletingId(null);
		}
	}

	const pinnedPreviewItem = previewItemId
		? (items.find((it) => it.id === previewItemId) ?? null)
		: null;

	return (
		<div className="flex min-w-0 flex-1 flex-col gap-3 text-xs lg:min-h-0">
			<ItemCategoryTopBar
				effectiveCategories={effectiveCategories}
				countsByCategory={countsByCategory}
				categoryFilter={categoryFilter}
				uploadOpen={uploadOpen}
				loading={loading}
				anyBusy={anyBusy}
				pinnedPreviewItem={pinnedPreviewItem}
				onCategoryFilterChange={setCategoryFilter}
				onToggleUploadOpen={() => setUploadOpen((v) => !v)}
				onRefresh={() => void onRefresh()}
				onClearPreview={() => onPreviewItemIdChange(null)}
				onPersistCategories={persistCategories}
				onFeedback={onFeedback}
			/>

			<div className="grid flex-1 gap-3 lg:min-h-0 lg:grid-cols-12">
				<ItemInventoryList
					items={filteredItems}
					selectedId={selected?.id ?? null}
					uploadOpen={uploadOpen}
					previewItemId={previewItemId}
					categoryLabelMap={categoryLabelMap}
					confirmDeleteId={confirmDeleteId}
					deletingId={deletingId}
					anyBusy={anyBusy}
					onSelect={(id) => void handleSelectItem(id)}
					onToggleWearPreview={(item, isPinned) => {
						void (async () => {
							if (await handleSelectItem(item.id)) {
								onPreviewItemIdChange(isPinned ? null : item.id);
							}
						})();
					}}
					onQuickToggleEnabled={(item) => void handleQuickToggleEnabled(item)}
					onRequestDelete={setConfirmDeleteId}
					onConfirmDelete={(item) => void handleDelete(item)}
					onCancelDelete={() => setConfirmDeleteId(null)}
				/>

				<div className="flex min-w-0 flex-col lg:col-span-7 lg:min-h-0">
					{uploadOpen || !selected ? (
						<ItemCreateForm
							api={api}
							effectiveCategories={effectiveCategories}
							categoryLabelMap={categoryLabelMap}
							anyBusy={anyBusy}
							uploading={uploading}
							hasSelected={Boolean(selected)}
							beginWrite={beginWrite}
							finishWrite={finishWrite}
							onUploadingChange={setUploading}
							onCreated={(created) => {
								onItemsChange((prev) => [...prev, created]);
								syncedIdRef.current = null;
								onSelectId(created.id);
								if (created.equippable) {
									onPreviewItemIdChange(created.id);
								}
								setUploadOpen(false);
							}}
							onCancel={() => setUploadOpen(false)}
							onFeedback={onFeedback}
						/>
					) : (
						<ItemDetailEditor
							selected={selected}
							effectiveCategories={effectiveCategories}
							draft={draft}
							previewItemId={previewItemId}
							isDirty={isDirty}
							anyBusy={anyBusy}
							saving={saving}
							replacingFrames={replacingFrames}
							onPatchDraft={(patch) => setDraft((prev) => ({ ...prev, ...patch }))}
							onEquippableEnabledChange={(next) => {
								setDraft((prev) => ({ ...prev, equippableEnabled: next }));
								if (next) {
									onDraftAnchorChange({ id: selected.id, anchor: draft.anchor });
								} else {
									onDraftAnchorChange(null);
								}
							}}
							onAnchorPatch={handleAnchorSlider}
							onToggleWearPreview={() =>
								onPreviewItemIdChange(previewItemId === selected.id ? null : selected.id)
							}
							onReplaceFrames={(files) => void handleReplaceFrames(files)}
							onSave={() => void handleSaveSelected()}
							onFeedback={onFeedback}
						/>
					)}
				</div>
			</div>
		</div>
	);
}
