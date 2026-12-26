import {
	MAX_RULE_STEP_EQUIP_ITEMS,
	type PetItemView,
	getPetItemPrimaryImageUrl,
	resolveItemEquipSlot,
} from "@muxiaokui/shared";
import { CHECKERBOARD_SM_BG_STYLE, StudioPickerField } from "../../StudioPickerModal";
import { EQUIP_SLOT_LABELS } from "../ruleTemplates";

export interface StepEquipItemsFieldProps {
	stepIndex: number;
	label?: string;
	selectedIds: readonly string[];
	matchedItems: readonly PetItemView[];
	orphanIds: readonly string[];
	onOpen: () => void;
	onChangeIds: (nextIds: string[] | undefined) => void;
}

export function StepEquipItemsField({
	stepIndex,
	label = "临时穿戴物品",
	selectedIds,
	matchedItems,
	orphanIds,
	onOpen,
	onChangeIds,
}: StepEquipItemsFieldProps) {
	const matchedById = new Map<string, PetItemView>();
	for (const item of matchedItems) {
		matchedById.set(item.id, item);
	}

	const firstResolved = matchedItems[0] ?? null;
	const firstThumb = firstResolved ? getPetItemPrimaryImageUrl(firstResolved) : null;

	const valueTitle = selectedIds.length > 0 ? `已选 ${selectedIds.length} 件` : null;
	const firstSlot = firstResolved ? resolveItemEquipSlot(firstResolved) : null;
	const valueMeta =
		matchedItems.length === 1
			? firstSlot
				? `${EQUIP_SLOT_LABELS[firstSlot]}·${matchedItems[0].name}`
				: matchedItems[0].name
			: matchedItems.length > 1
				? matchedItems
						.map((it) => {
							const slot = resolveItemEquipSlot(it);
							return slot ? EQUIP_SLOT_LABELS[slot] : it.name;
						})
						.join(" / ")
				: null;

	const missingWarning =
		orphanIds.length === 0
			? null
			: matchedItems.length > 0
				? `已选 ${selectedIds.length} 件（含 ${orphanIds.length} 件已移除）`
				: orphanIds.length === 1
					? `已移除：${orphanIds[0]}`
					: `已移除 ×${orphanIds.length}`;

	function handleRemove(targetId: string) {
		const next = selectedIds.filter((id) => id !== targetId);
		onChangeIds(next.length > 0 ? next : undefined);
	}

	return (
		<div className="min-w-0 space-y-1.5">
			<span className="block text-[11px] font-bold">
				{label}（{selectedIds.length}/{MAX_RULE_STEP_EQUIP_ITEMS}）
			</span>
			<StudioPickerField
				ariaLabel={`第 ${stepIndex + 1} 步选择临时穿戴物品`}
				placeholder="不临时穿戴"
				thumbnailUrl={firstThumb}
				valueTitle={valueTitle}
				valueMeta={valueMeta}
				missingWarning={missingWarning}
				allowClear
				onOpen={onOpen}
				onClear={() => onChangeIds(undefined)}
			/>
			{selectedIds.length > 0 && (
				<div className="flex flex-wrap gap-1.5">
					{selectedIds.map((id) => {
						const item = matchedById.get(id);
						if (!item) {
							return (
								<span
									key={id}
									className="inline-flex items-center gap-1 rounded-md border border-amber-500 bg-amber-200/50 px-1.5 py-0.5 text-[10px] font-bold text-amber-900"
								>
									<span>⚠ 已移除：{id}</span>
									<button
										type="button"
										aria-label={`移除失效穿戴物品 ${id}`}
										title={`物品 ${id} 已从素材库移除，点击取消关联`}
										onClick={() => handleRemove(id)}
										className="ml-0.5 inline-flex h-4 w-4 items-center justify-center rounded text-[11px] leading-none hover:bg-rose-500/20 hover:text-rose-700"
									>
										×
									</button>
								</span>
							);
						}
						const thumb = getPetItemPrimaryImageUrl(item);
						const slot = resolveItemEquipSlot(item);
						const slotLabel = slot ? EQUIP_SLOT_LABELS[slot] : null;
						return (
							<span
								key={item.id}
								className="inline-flex items-center gap-1.5 rounded-md border border-amber-500/80 bg-amber-400/20 py-0.5 pr-1 pl-1 text-[10px] font-bold"
							>
								<span
									className="flex h-5 w-5 shrink-0 items-center justify-center overflow-hidden rounded border border-current/15"
									style={CHECKERBOARD_SM_BG_STYLE}
								>
									{thumb ? (
										<img
											src={thumb}
											alt={item.name}
											className="max-h-full max-w-full object-contain"
										/>
									) : (
										<span className="text-[8px] opacity-60">无图</span>
									)}
								</span>
								<span className="max-w-[140px] truncate">
									{slotLabel ? `${slotLabel} · ${item.name}` : item.name}
								</span>
								<button
									type="button"
									aria-label={`移除临时穿戴「${item.name}」`}
									title={`点击移除「${item.name}」`}
									onClick={() => handleRemove(item.id)}
									className="inline-flex h-4 w-4 shrink-0 items-center justify-center rounded text-[11px] leading-none opacity-70 transition hover:bg-rose-500/20 hover:text-rose-700 hover:opacity-100"
								>
									×
								</button>
							</span>
						);
					})}
				</div>
			)}
		</div>
	);
}
