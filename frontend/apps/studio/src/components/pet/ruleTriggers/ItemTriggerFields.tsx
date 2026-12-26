import {
	PET_RULE_TRIGGERS_MAX,
	type PetDropZone,
	type PetItemCategory,
	type PetItemView,
	type PetRuleTrigger,
	getPetItemPrimaryImageUrl,
} from "@muxiaokui/shared";
import { StudioPickerField } from "../../StudioPickerModal";
import type { EditorTrigger } from "../ruleEditorTypes";
import { DROP_ZONE_OPTIONS } from "./triggerCatalog";

export type ItemInteractionMode = "drop" | "tease" | "both";

export interface TriggerDisplayEntry {
	uid: string;
	kind: "single" | "item_both";
	primaryIndex: number;
	secondaryIndex: number | null;
	trigger: EditorTrigger;
}

export interface ItemTriggerFieldsProps {
	entry: TriggerDisplayEntry;
	items: readonly PetItemView[];
	categoryOptions: readonly { value: "" | PetItemCategory; label: string }[];
	canEnableBoth: boolean;
	onSwitchItemMode: (entry: TriggerDisplayEntry, mode: ItemInteractionMode) => void;
	onUpdateItemFields: (
		entry: TriggerDisplayEntry,
		patch: Pick<PetRuleTrigger, "itemId" | "itemCategory" | "zone">,
	) => void;
	onOpenItemPicker: (uid: string) => void;
}

export function ItemTriggerFields({
	entry,
	items,
	categoryOptions,
	canEnableBoth,
	onSwitchItemMode,
	onUpdateItemFields,
	onOpenItemPicker,
}: ItemTriggerFieldsProps) {
	const { trigger } = entry;
	const itemMode: ItemInteractionMode =
		entry.kind === "item_both" ? "both" : trigger.type === "item_tease" ? "tease" : "drop";
	const matchedItem = trigger.itemId
		? (items.find((it) => it.id === trigger.itemId) ?? null)
		: null;
	const itemIdMissing = Boolean(trigger.itemId) && matchedItem === null;

	return (
		<div className="space-y-2">
			<div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-current/15 bg-black/[0.02] px-2.5 py-1.5">
				<span className="text-[11px] font-bold">物品触发动作</span>
				<div className="flex flex-wrap items-center gap-1">
					{(
						[
							{ key: "drop", label: "仅拖放" },
							{ key: "tease", label: "仅晃逗" },
							{ key: "both", label: "拖放或晃逗均可" },
						] as const
					).map((opt) => {
						const active = itemMode === opt.key;
						const disabled = opt.key === "both" && !canEnableBoth;
						return (
							<button
								key={opt.key}
								type="button"
								disabled={disabled}
								title={
									disabled ? `触发入口上限为 ${PET_RULE_TRIGGERS_MAX} 个，暂无空余槽位` : undefined
								}
								onClick={() => onSwitchItemMode(entry, opt.key)}
								className={`rounded-md border px-2 py-0.5 text-[10px] font-bold transition disabled:cursor-not-allowed disabled:opacity-40 ${
									active
										? "border-amber-500 bg-amber-400/25 text-amber-950"
										: "border-current/20 opacity-75 hover:opacity-100"
								}`}
							>
								{opt.label}
							</button>
						);
					})}
				</div>
			</div>

			<div className="grid gap-2 sm:grid-cols-2">
				<div className="min-w-0 space-y-1 sm:col-span-2">
					<span className="block text-[11px] font-bold">指定物品（可选，精准匹配优先）</span>
					<StudioPickerField
						ariaLabel="选择触发物品"
						placeholder="不指定（按分类匹配）"
						thumbnailUrl={matchedItem ? getPetItemPrimaryImageUrl(matchedItem) : null}
						valueTitle={matchedItem?.name ?? null}
						missingWarning={itemIdMissing && trigger.itemId ? `已移除：${trigger.itemId}` : null}
						onOpen={() => onOpenItemPicker(entry.uid)}
						onClear={() => onUpdateItemFields(entry, { itemId: undefined })}
					/>
				</div>

				<label className="min-w-0 space-y-1">
					<span className="block text-[11px] font-bold">物品分类（可选）</span>
					<select
						value={trigger.itemCategory ?? ""}
						onChange={(e) =>
							onUpdateItemFields(entry, {
								itemCategory: (e.target.value || undefined) as PetItemCategory | undefined,
							})
						}
						className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2 text-xs focus:border-amber-500 focus:outline-none"
					>
						{categoryOptions.map((opt) => (
							<option key={opt.value || "any"} value={opt.value}>
								{opt.label}
							</option>
						))}
					</select>
				</label>

				<label className="min-w-0 space-y-1">
					<span className="block text-[11px] font-bold">命中身体区域</span>
					<select
						value={trigger.zone ?? "any"}
						onChange={(e) =>
							onUpdateItemFields(entry, {
								zone: e.target.value as PetDropZone,
							})
						}
						className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2 text-xs focus:border-amber-500 focus:outline-none"
					>
						{DROP_ZONE_OPTIONS.map((opt) => (
							<option key={opt.value} value={opt.value}>
								{opt.label}
							</option>
						))}
					</select>
				</label>
			</div>
		</div>
	);
}
