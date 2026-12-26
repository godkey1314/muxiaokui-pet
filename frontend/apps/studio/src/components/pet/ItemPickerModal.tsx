import {
	DEFAULT_BUILTIN_ITEM_CATEGORIES,
	MAX_RULE_STEP_EQUIP_ITEMS,
	type PetItemCategory,
	type PetItemCategorySpec,
	type PetItemView,
	getPetItemPrimaryImageUrl,
	resolveItemEquipSlot,
	toggleSlotExclusiveEquipItems,
} from "@muxiaokui/shared";
import { useEffect, useMemo, useState } from "react";
import { formatFileSize } from "../../utils/format";
import {
	CHECKERBOARD_BG_STYLE,
	type StudioPickerGroupTab,
	StudioPickerModal,
} from "../StudioPickerModal";
import { ZineButton, ZineStamp, ZineTicket } from "../ZineUI";
import {
	EmptyPreviewHint,
	FrameSequencePreviewBox,
	MissingRefBanner,
	MultiMissingRefBanner,
} from "./PetPickerPrimitives";
import { DROP_ZONE_OPTIONS, EQUIP_SLOT_LABELS, ITEM_CATEGORY_OPTIONS } from "./ruleTemplates";

const ITEM_CATEGORY_ICONS: Record<PetItemCategory, string> = {
	headwear: "🎀",
	food: "🍙",
	toy: "🪁",
	custom: "✨",
};

const ITEM_CATEGORY_LABEL_MAP: Record<string, string> = Object.fromEntries(
	ITEM_CATEGORY_OPTIONS.filter((o) => o.value !== "").map((o) => [o.value, o.label]),
);

const DROP_ZONE_LABEL_MAP: Record<string, string> = Object.fromEntries(
	DROP_ZONE_OPTIONS.map((o) => [o.value, o.label]),
);

const getPetItemId = (it: PetItemView) => it.id;
const getPetItemLabel = (it: PetItemView) => it.name;

export interface ItemPickerModalProps {
	open: boolean;
	title: string;
	subtitle?: string;
	mode?: "single" | "multi";
	items: readonly PetItemView[];
	categories?: readonly PetItemCategorySpec[];
	selectedId?: string | null;
	selectedIds?: readonly string[];
	maxSelect?: number;
	slotExclusive?: boolean;
	onSelect?: (id: string | null) => void;
	onSelectMulti?: (ids: string[]) => void;
	onClose: () => void;
}

export function ItemPickerModal({
	open,
	title,
	subtitle,
	mode = "single",
	items,
	categories,
	selectedId = null,
	selectedIds = [],
	maxSelect,
	slotExclusive = false,
	onSelect,
	onSelectMulti,
	onClose,
}: ItemPickerModalProps) {
	const [activeCategory, setActiveCategory] = useState<"all" | PetItemCategory>("all");
	const [searchQuery, setSearchQuery] = useState("");

	useEffect(() => {
		if (open) {
			setActiveCategory("all");
			setSearchQuery("");
		}
	}, [open]);

	const categoryMap = useMemo(() => {
		const list = categories && categories.length > 0 ? categories : DEFAULT_BUILTIN_ITEM_CATEGORIES;
		const map = new Map<string, PetItemCategorySpec>(list.map((c) => [c.id, c]));
		for (const it of items) {
			if (!map.has(it.category)) {
				map.set(it.category, {
					id: it.category,
					label: ITEM_CATEGORY_LABEL_MAP[it.category] ?? it.category,
					icon: ITEM_CATEGORY_ICONS[it.category] ?? "✨",
				});
			}
		}
		return map;
	}, [categories, items]);

	const groupTabs = useMemo<StudioPickerGroupTab[]>(() => {
		const tabs: StudioPickerGroupTab[] = [{ id: "all", label: "全部", count: items.length }];
		for (const spec of categoryMap.values()) {
			const count = items.filter((it) => it.category === spec.id).length;
			if (count > 0) tabs.push({ id: spec.id, label: spec.label, icon: spec.icon || "✨", count });
		}
		return tabs;
	}, [items, categoryMap]);

	const filtered = useMemo(() => {
		const q = searchQuery.trim().toLowerCase();
		return items.filter(
			(it) =>
				(activeCategory === "all" || it.category === activeCategory) &&
				(!q ||
					it.name.toLowerCase().includes(q) ||
					it.id.toLowerCase().includes(q) ||
					it.description.toLowerCase().includes(q)),
		);
	}, [items, activeCategory, searchQuery]);

	const itemIdSet = useMemo(() => new Set(items.map((it) => it.id)), [items]);
	const missingSelected = Boolean(mode === "single" && selectedId && !itemIdSet.has(selectedId));
	const resolveMultiToggle =
		mode === "multi" && slotExclusive
			? (prevIds: readonly string[], toggledId: string) => {
					const res = toggleSlotExclusiveEquipItems(prevIds, toggledId, items, maxSelect);
					if (res.limitReached) {
						return {
							nextIds: res.nextIds,
							hint: `最多可选择 ${maxSelect ?? MAX_RULE_STEP_EQUIP_ITEMS} 件物品`,
						};
					}
					if (res.replacedId) {
						const oldItem = items.find((it) => it.id === res.replacedId);
						const nextItem = items.find((it) => it.id === toggledId);
						const nextSlot = nextItem ? resolveItemEquipSlot(nextItem) : null;
						const slotLabel = nextSlot ? EQUIP_SLOT_LABELS[nextSlot] : "同槽位";
						return {
							nextIds: res.nextIds,
							hint: `同槽位（${slotLabel}）已自动替换「${oldItem?.name ?? res.replacedId}」`,
						};
					}
					return { nextIds: res.nextIds, hint: null };
				}
			: undefined;

	return (
		<StudioPickerModal<PetItemView>
			open={open}
			title={title}
			subtitle={subtitle ?? "上方按物品分类筛选，左侧选物品，右侧查看原图与属性"}
			mode={mode}
			items={filtered}
			getItemId={getPetItemId}
			getItemLabel={getPetItemLabel}
			selectedId={selectedId}
			selectedIds={selectedIds}
			maxSelect={maxSelect}
			resolveMultiToggle={resolveMultiToggle}
			groups={groupTabs}
			activeGroupId={activeCategory}
			onGroupChange={(gid) => setActiveCategory(gid as "all" | PetItemCategory)}
			searchQuery={searchQuery}
			onSearchChange={setSearchQuery}
			searchPlaceholder="搜索物品名称、ID 或说明..."
			emptyText="当前分类下暂无可选物品"
			missingBanner={
				missingSelected && selectedId ? (
					<MissingRefBanner
						text={`原绑定的物品「${selectedId}」已不存在，可重新选择或点击下方「不选择 / 清除」。`}
					/>
				) : null
			}
			renderMissingBanner={
				mode === "multi"
					? ({ draftIds, removeDraftIds }) => {
							const missing = draftIds.filter((id) => !itemIdSet.has(id));
							if (missing.length === 0) {
								return null;
							}
							return (
								<MultiMissingRefBanner
									missingIds={missing}
									entityLabel="物品"
									onRemove={removeDraftIds}
								/>
							);
						}
					: undefined
			}
			footerSummary={(draftIds) => {
				if (mode === "multi") {
					if (draftIds.length === 0) return "未选择物品";
					const summary = draftIds
						.map((id) => {
							const it = items.find((x) => x.id === id);
							if (!it) {
								return id;
							}
							const slot = resolveItemEquipSlot(it);
							return slot ? `${EQUIP_SLOT_LABELS[slot]}·${it.name}` : it.name;
						})
						.join("、");
					return (
						<span>
							已选 <strong>{draftIds.length}</strong> 件：{summary}
						</span>
					);
				}
				const chosen = draftIds[0] ? items.find((it) => it.id === draftIds[0]) : null;
				return chosen ? (
					<span>
						已选物品：<strong>{chosen.name}</strong>（
						{categoryMap.get(chosen.category)?.label ?? chosen.category}）
					</span>
				) : (
					"未选择物品"
				);
			}}
			renderListItem={(item) => {
				const thumb = getPetItemPrimaryImageUrl(item);
				const catSpec = categoryMap.get(item.category);
				const catLabel = catSpec?.label ?? item.category;
				const catIcon = catSpec?.icon ?? "✨";
				const equipSlot = resolveItemEquipSlot(item);
				return (
					<div className="flex items-center gap-2">
						<div
							className="flex h-10 w-10 shrink-0 items-center justify-center overflow-hidden rounded-lg border border-current/15"
							style={CHECKERBOARD_BG_STYLE}
						>
							{thumb ? (
								<img src={thumb} alt={item.name} className="max-h-full max-w-full object-contain" />
							) : (
								<span className="text-[9px] opacity-60">缺图</span>
							)}
						</div>
						<div className="min-w-0 flex-1">
							<div className="truncate font-extrabold">{item.name}</div>
							<div className="mt-0.5 flex flex-wrap items-center gap-1 text-[10px] opacity-75">
								<span>
									{catIcon} {catLabel}
								</span>
								{equipSlot && (
									<span className="rounded bg-amber-500/15 px-1.5 py-0.5 text-[10px] font-bold text-amber-800">
										{EQUIP_SLOT_LABELS[equipSlot]}
									</span>
								)}
							</div>
						</div>
					</div>
				);
			}}
			renderPreview={(item, { isSelected, onToggleSelect }) => {
				if (!item) {
					return <EmptyPreviewHint text="请在左侧选择一个物品查看清晰大图与属性" />;
				}
				const first = item.frames[0];
				const matchedCat = categoryMap.get(item.category);
				const catLabel =
					matchedCat?.label ?? ITEM_CATEGORY_LABEL_MAP[item.category] ?? item.category;
				const catIcon = matchedCat?.icon ?? ITEM_CATEGORY_ICONS[item.category] ?? "✨";
				const totalBytes = item.frames.reduce((acc, f) => acc + (f.sizeBytes || 0), 0);
				return (
					<div className="flex flex-1 flex-col gap-3">
						<div className="flex flex-wrap items-start justify-between gap-2">
							<div className="min-w-0 flex-1">
								<div className="flex flex-wrap items-center gap-1.5">
									<span className="text-sm font-extrabold">{item.name}</span>
									<ZineTicket label={item.id} />
								</div>
								{item.description && (
									<p className="mt-1 text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
										{item.description}
									</p>
								)}
							</div>
							{mode === "multi" && (
								<ZineButton
									variant={isSelected ? "danger" : "primary"}
									size="sm"
									onClick={onToggleSelect}
								>
									{isSelected ? "取消勾选" : "+ 勾选此物品"}
								</ZineButton>
							)}
						</div>

						<FrameSequencePreviewBox frames={item.frames} fps={item.fps} alt={item.name} />

						<div className="flex flex-wrap gap-1.5">
							<ZineStamp label={`${catIcon} ${catLabel}`} tone="primary" />
							<ZineTicket
								label={`偏好区域：${DROP_ZONE_LABEL_MAP[item.preferredZone] ?? item.preferredZone}`}
							/>
							{item.equippable && (
								<ZineStamp
									label={`可穿戴：${EQUIP_SLOT_LABELS[item.equippable.slot]}`}
									tone="success"
								/>
							)}
							{first && first.width > 0 && first.height > 0 && (
								<ZineTicket label={`${first.width}×${first.height}`} />
							)}
							<ZineTicket label={formatFileSize(totalBytes)} />
						</div>
					</div>
				);
			}}
			onConfirmSingle={onSelect}
			onConfirmMulti={onSelectMulti}
			onClose={onClose}
		/>
	);
}
