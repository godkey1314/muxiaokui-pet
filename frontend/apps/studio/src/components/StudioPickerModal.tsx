import { type ReactNode, useEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import {
	CHECKERBOARD_BG_STYLE,
	CHECKERBOARD_SM_BG_STYLE,
	StudioPickerField,
	type StudioPickerFieldProps,
	type StudioPickerGroupTab,
	StudioPickerHeaderAndGroups,
	type StudioPickerItemCtx,
	getStudioColorMode,
	trapDialogTabKey,
	useStudioModalFocusTrap,
} from "./StudioPickerPrimitives";
import { ZineButton } from "./ZineUI";

export {
	CHECKERBOARD_BG_STYLE,
	CHECKERBOARD_SM_BG_STYLE,
	StudioPickerField,
	type StudioPickerFieldProps,
	type StudioPickerGroupTab,
	type StudioPickerItemCtx,
	getStudioColorMode,
	trapDialogTabKey,
	useStudioModalFocusTrap,
};

export interface StudioPickerModalProps<T> {
	open: boolean;
	title: string;
	subtitle?: string;
	align?: "center" | "right";
	mode: "single" | "multi";
	items: readonly T[];
	getItemId: (item: T) => string;
	getItemLabel?: (item: T) => string;
	selectedId?: string | null;
	selectedIds?: readonly string[];
	maxSelect?: number;
	resolveMultiToggle?: (
		prevIds: readonly string[],
		toggledId: string,
	) => { nextIds: string[]; hint?: string | null };
	allowClear?: boolean;
	groups?: readonly StudioPickerGroupTab[];
	activeGroupId?: string;
	onGroupChange?: (groupId: string) => void;
	searchQuery?: string;
	onSearchChange?: (query: string) => void;
	searchPlaceholder?: string;
	emptyText?: string;
	missingBanner?: ReactNode;
	renderMissingBanner?: (ctx: {
		draftIds: readonly string[];
		removeDraftIds: (ids: readonly string[]) => void;
	}) => ReactNode;
	footerSummary?: (draftIds: readonly string[]) => ReactNode;
	renderListItem: (item: T, ctx: StudioPickerItemCtx) => ReactNode;
	renderListItemTrailing?: (item: T, ctx: StudioPickerItemCtx) => ReactNode;
	renderPreview: (
		item: T | null,
		ctx: {
			isSelected: boolean;
			onToggleSelect: () => void;
		},
	) => ReactNode;
	onPreviewIdChange?: (itemId: string | null) => void;
	onConfirmSingle?: (id: string | null) => void;
	onConfirmMulti?: (ids: string[]) => void;
	onClose: () => void;
}

export function StudioPickerModal<T>({
	open,
	title,
	subtitle,
	align = "center",
	mode,
	items,
	getItemId,
	getItemLabel,
	selectedId = null,
	selectedIds = [],
	maxSelect,
	resolveMultiToggle,
	allowClear = true,
	groups,
	activeGroupId,
	onGroupChange,
	searchQuery,
	onSearchChange,
	searchPlaceholder = "搜索名称或关键字...",
	emptyText = "当前分组下没有可选项",
	missingBanner,
	renderMissingBanner,
	footerSummary,
	renderListItem,
	renderListItemTrailing,
	renderPreview,
	onPreviewIdChange,
	onConfirmSingle,
	onConfirmMulti,
	onClose,
}: StudioPickerModalProps<T>) {
	const [selection, setSelection] = useState<{ ids: string[]; limitHint: string | null }>({
		ids: [],
		limitHint: null,
	});
	const [previewId, setPreviewId] = useState<string | null>(null);
	const { ids: draftIds, limitHint } = selection;
	const wasOpenRef = useRef(false);
	const dialogCardRef = useRef<HTMLDivElement | null>(null);
	const getItemIdRef = useRef(getItemId);
	getItemIdRef.current = getItemId;
	const onPreviewIdChangeRef = useRef(onPreviewIdChange);
	onPreviewIdChangeRef.current = onPreviewIdChange;

	// Sync initial draft and preview selection when modal opens.
	useEffect(() => {
		if (open && !wasOpenRef.current) {
			const initial = mode === "single" ? (selectedId ? [selectedId] : []) : [...selectedIds];
			setSelection({ ids: initial, limitHint: null });
			const initialPreview = initial[0] ?? (items[0] ? getItemIdRef.current(items[0]) : null);
			setPreviewId(initialPreview);
		}
		wasOpenRef.current = open;
	}, [open, mode, selectedId, selectedIds, items]);

	// Keep preview pointer valid when group/search filters change the visible list.
	const itemIdSet = useMemo(
		() => new Set(items.map((item) => getItemIdRef.current(item))),
		[items],
	);

	useEffect(() => {
		if (!open) {
			return;
		}
		if (previewId && itemIdSet.has(previewId)) {
			return;
		}
		const fallback =
			draftIds.find((id) => itemIdSet.has(id)) ??
			(items[0] ? getItemIdRef.current(items[0]) : null);
		setPreviewId(fallback);
	}, [open, previewId, itemIdSet, draftIds, items]);

	useEffect(() => {
		if (open) {
			onPreviewIdChangeRef.current?.(previewId);
		}
	}, [open, previewId]);

	useStudioModalFocusTrap(open, dialogCardRef, onClose);

	const previewItem = useMemo(
		() => (previewId ? (items.find((it) => getItemIdRef.current(it) === previewId) ?? null) : null),
		[items, previewId],
	);

	if (!open || typeof document === "undefined") {
		return null;
	}

	function removeDraftIds(idsToRemove: readonly string[]) {
		if (idsToRemove.length === 0) {
			return;
		}
		const dropSet = new Set(idsToRemove);
		setSelection((prev) => ({
			ids: prev.ids.filter((id) => !dropSet.has(id)),
			limitHint: null,
		}));
	}

	function toggleSelectId(id: string) {
		if (mode === "single") {
			setSelection({ ids: [id], limitHint: null });
			return;
		}
		setSelection((prev) => {
			if (resolveMultiToggle) {
				const res = resolveMultiToggle(prev.ids, id);
				return { ids: res.nextIds, limitHint: res.hint ?? null };
			}
			if (prev.ids.includes(id)) {
				return { ids: prev.ids.filter((item) => item !== id), limitHint: null };
			}
			if (maxSelect != null && prev.ids.length >= maxSelect) {
				return { ids: prev.ids, limitHint: `最多可选择 ${maxSelect} 项` };
			}
			return { ids: [...prev.ids, id], limitHint: null };
		});
	}

	function commitSelection(nextIds: string[]) {
		if (mode === "single") {
			onConfirmSingle?.(nextIds[0] ?? null);
		} else {
			onConfirmMulti?.(nextIds);
		}
		onClose();
	}

	const selectedSet = new Set(draftIds);
	const colorMode = getStudioColorMode();
	const previewItemId = previewItem ? getItemIdRef.current(previewItem) : null;
	const isPreviewSelected = previewItemId !== null && selectedSet.has(previewItemId);
	const resolvedMissingBanner = renderMissingBanner
		? renderMissingBanner({ draftIds, removeDraftIds })
		: missingBanner;
	const singleConfirmDisabled = mode === "single" && draftIds.length === 0;

	return createPortal(
		<dialog
			open
			data-theme="zine"
			data-color-mode={colorMode}
			data-expressiveness="playful"
			aria-modal="true"
			aria-label={title}
			className={`fixed inset-0 z-[100] m-0 flex h-full w-full max-h-none max-w-none items-center border-0 p-4 text-inherit ${
				align === "right" ? "justify-end bg-black/10 pr-5" : "justify-center bg-black/45"
			}`}
			onMouseDown={(ev) => {
				if (ev.target === ev.currentTarget) {
					onClose();
				}
			}}
		>
			<div
				ref={dialogCardRef}
				tabIndex={-1}
				className={`zine-paper-card flex max-h-[84vh] w-full flex-col overflow-hidden text-xs outline-none [color-scheme:light] ${
					align === "right" ? "min-w-[360px] max-w-[min(640px,calc(100vw-440px))]" : "max-w-[880px]"
				}`}
				style={{ height: "min(620px, 84vh)" }}
			>
				<StudioPickerHeaderAndGroups
					title={title}
					subtitle={subtitle}
					mode={mode}
					maxSelect={maxSelect}
					selectedCount={draftIds.length}
					searchQuery={searchQuery}
					onSearchChange={onSearchChange}
					searchPlaceholder={searchPlaceholder}
					groups={groups}
					activeGroupId={activeGroupId}
					onGroupChange={onGroupChange}
					missingBanner={resolvedMissingBanner}
					limitHint={limitHint}
					onClose={onClose}
				/>

				{/* Bottom Master-Detail Body: Left List | Right Full Content Preview */}
				<div className="grid min-h-0 flex-1 grid-cols-12 gap-3 overflow-hidden p-4">
					<div className="col-span-5 flex min-h-0 flex-col gap-1.5 overflow-y-auto pr-1">
						{items.length === 0 ? (
							<div
								className="flex flex-1 items-center justify-center rounded-xl border border-dashed border-current/20 p-4 text-center text-[11px]"
								style={{ color: "var(--zine-paper-fg-2)" }}
							>
								{emptyText}
							</div>
						) : (
							items.map((item) => {
								const id = getItemIdRef.current(item);
								const isSelected = selectedSet.has(id);
								const isPreviewing = previewId === id;
								const itemCtx = {
									isSelected,
									isPreviewing,
									onToggleSelect: () => toggleSelectId(id),
								};
								return (
									<div
										key={id}
										className="flex items-center gap-2 rounded-xl border p-2 transition"
										style={{
											borderWidth: "1.5px",
											borderStyle: !isSelected && isPreviewing ? "dashed" : "solid",
											borderColor: isSelected
												? "var(--color-primary)"
												: isPreviewing
													? "var(--color-amber-400)"
													: "color-mix(in srgb, var(--zine-ink-border), transparent 76%)",
											background: isSelected
												? "color-mix(in srgb, var(--color-periwinkle-100), var(--theme-field-bg) 52%)"
												: isPreviewing
													? "color-mix(in srgb, var(--color-butter-200), transparent 65%)"
													: "var(--theme-field-bg)",
										}}
									>
										{mode === "multi" && (
											<input
												type="checkbox"
												checked={isSelected}
												onChange={() => {
													setPreviewId(id);
													toggleSelectId(id);
												}}
												className="shrink-0 accent-amber-500"
												aria-label={`选择 ${getItemLabel ? getItemLabel(item) : id}`}
											/>
										)}
										<button
											type="button"
											onClick={() => {
												setPreviewId(id);
												if (mode === "single") {
													setSelection({ ids: [id], limitHint: null });
												}
											}}
											onDoubleClick={() => {
												if (mode === "single") {
													onConfirmSingle?.(id);
													onClose();
												} else {
													toggleSelectId(id);
												}
											}}
											className="min-w-0 flex-1 cursor-pointer text-left focus:outline-none"
										>
											{renderListItem(item, itemCtx)}
										</button>
										{mode === "single" && isSelected && (
											<span
												className="shrink-0 rounded px-1.5 py-0.5 text-[10px] font-extrabold"
												style={{
													background: "var(--color-primary)",
													color: "#fff",
												}}
											>
												✓ 已选
											</span>
										)}
										{renderListItemTrailing && (
											<div className="shrink-0">{renderListItemTrailing(item, itemCtx)}</div>
										)}
									</div>
								);
							})
						)}
					</div>

					<div
						className="col-span-7 flex min-h-0 flex-col overflow-y-auto rounded-xl border p-3.5"
						style={{
							borderColor: "color-mix(in srgb, var(--zine-ink-border), transparent 68%)",
							background: "color-mix(in srgb, var(--color-cream-150), var(--theme-field-bg) 65%)",
						}}
					>
						{mode === "single" && previewItemId !== null && !isPreviewSelected && (
							<div
								className="mb-2.5 flex shrink-0 flex-wrap items-center justify-between gap-2 rounded-lg border px-2.5 py-1.5 text-[11px]"
								style={{
									borderColor: "var(--color-amber-400)",
									background: "var(--color-warning-light)",
									color: "var(--color-warning-text)",
								}}
							>
								<span className="font-bold">
									{draftIds.length > 0
										? "当前仅预览此项（底部仍保持原已选项）"
										: "当前仅预览，尚未选中任何项"}
								</span>
								<ZineButton
									variant="primary"
									size="sm"
									onClick={() => setSelection({ ids: [previewItemId], limitHint: null })}
								>
									{draftIds.length > 0 ? "改选此项" : "选中此项"}
								</ZineButton>
							</div>
						)}
						{renderPreview(previewItem, {
							isSelected: isPreviewSelected,
							onToggleSelect: () => {
								if (previewItemId !== null) {
									toggleSelectId(previewItemId);
								}
							},
						})}
					</div>
				</div>

				{/* Footer Actions */}
				<div className="zine-dashed-top flex shrink-0 flex-wrap items-center justify-between gap-2 px-4 py-2.5">
					<div
						className="min-w-0 flex-1 truncate text-[11px]"
						style={{ color: "var(--zine-paper-fg-2)" }}
					>
						{footerSummary
							? footerSummary(draftIds)
							: draftIds.length > 0
								? `当前已选 ${draftIds.length} 项`
								: "未选择"}
					</div>
					<div className="flex shrink-0 items-center gap-1.5">
						{allowClear && (
							<ZineButton variant="default" size="sm" onClick={() => commitSelection([])}>
								{mode === "single" ? "不选择 / 清除" : "清空全部"}
							</ZineButton>
						)}
						<ZineButton variant="default" size="sm" onClick={onClose}>
							取消
						</ZineButton>
						<ZineButton
							variant="primary"
							size="sm"
							disabled={singleConfirmDisabled}
							title={singleConfirmDisabled ? "请先在左侧或右侧选中一项" : undefined}
							onClick={() => commitSelection(draftIds)}
						>
							确认选择
						</ZineButton>
					</div>
				</div>
			</div>
		</dialog>,
		document.body,
	);
}
