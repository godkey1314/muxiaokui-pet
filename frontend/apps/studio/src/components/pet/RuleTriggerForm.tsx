import {
	PET_RULE_TRIGGERS_MAX,
	type PetItemCategorySpec,
	type PetItemView,
	type PetRuleTrigger,
	type PetRuleTriggerType,
} from "@muxiaokui/shared";
import { useMemo, useState } from "react";
import { ZineButton, ZineStamp } from "../ZineUI";
import { ItemPickerModal } from "./ItemPickerModal";
import { type EditorTrigger, nextUid } from "./ruleEditorTypes";
import type { ItemInteractionMode, TriggerDisplayEntry } from "./ruleTriggers/ItemTriggerFields";
import {
	TRIGGER_GROUPS,
	TRIGGER_OPTIONS,
	buildItemCategoryOptions,
	createDefaultTrigger,
	createEditorTrigger,
	getItemTriggerMatchKey,
} from "./ruleTriggers/triggerCatalog";
import { TRIGGER_FIELD_RENDERERS, renderTriggerBadges } from "./ruleTriggers/triggerFieldRegistry";

export { NumericDraftInput, type NumericDraftInputProps } from "./NumericDraftInput";

export interface RuleTriggerFormProps {
	ruleUid: string;
	triggers: readonly EditorTrigger[];
	items: readonly PetItemView[];
	categories?: readonly PetItemCategorySpec[];
	onChange: (nextTriggers: EditorTrigger[]) => void;
	onFeedback: (fb: { ok: boolean; text: string }) => void;
}

function buildTriggerDisplayEntries(triggers: readonly EditorTrigger[]): TriggerDisplayEntry[] {
	const consumed = new Set<number>();
	const entries: TriggerDisplayEntry[] = [];
	for (let i = 0; i < triggers.length; i++) {
		if (consumed.has(i)) {
			continue;
		}
		const current = triggers[i];
		if (current.type === "item_drop" || current.type === "item_tease") {
			const opposite = current.type === "item_drop" ? "item_tease" : "item_drop";
			const key = getItemTriggerMatchKey(current);
			let pairIdx = -1;
			for (let j = i + 1; j < triggers.length; j++) {
				if (
					!consumed.has(j) &&
					triggers[j].type === opposite &&
					getItemTriggerMatchKey(triggers[j]) === key
				) {
					pairIdx = j;
					break;
				}
			}
			if (pairIdx >= 0) {
				consumed.add(pairIdx);
				entries.push({
					uid: current._uid,
					kind: "item_both",
					primaryIndex: i,
					secondaryIndex: pairIdx,
					trigger: current,
				});
				continue;
			}
		}
		entries.push({
			uid: current._uid,
			kind: "single",
			primaryIndex: i,
			secondaryIndex: null,
			trigger: current,
		});
	}
	return entries;
}

export function RuleTriggerForm({
	ruleUid,
	triggers,
	items,
	categories,
	onChange,
	onFeedback,
}: RuleTriggerFormProps) {
	const categoryOptions = buildItemCategoryOptions(categories, true);
	const [itemPickerTargetUid, setItemPickerTargetUid] = useState<string | null>(null);
	const [prevRuleUid, setPrevRuleUid] = useState(ruleUid);
	if (prevRuleUid !== ruleUid) {
		setPrevRuleUid(ruleUid);
		setItemPickerTargetUid(null);
	}

	const displayEntries = useMemo(() => buildTriggerDisplayEntries(triggers), [triggers]);
	const hasAiTrigger = triggers.some((t) => t.type === "ai_chat_state");

	function handleAddTrigger() {
		if (triggers.length >= PET_RULE_TRIGGERS_MAX) {
			onFeedback({
				ok: false,
				text: `单条规则最多配置 ${PET_RULE_TRIGGERS_MAX} 个触发入口`,
			});
			return;
		}
		const usedTypes = new Set(triggers.map((t) => t.type));
		const nextType: PetRuleTriggerType = !usedTypes.has("manual_play")
			? "manual_play"
			: !usedTypes.has("poke")
				? "poke"
				: !usedTypes.has("idle_interval")
					? "idle_interval"
					: "item_drop";
		onChange([...triggers, createEditorTrigger(createDefaultTrigger(nextType))]);
	}

	function handleRemoveEntry(entry: TriggerDisplayEntry) {
		const removeSet = new Set<number>([entry.primaryIndex]);
		if (entry.secondaryIndex !== null) {
			removeSet.add(entry.secondaryIndex);
		}
		const next = triggers.filter((_, idx) => !removeSet.has(idx));
		if (next.length === 0) {
			onFeedback({ ok: false, text: "至少需要保留 1 个触发入口" });
			return;
		}
		if (itemPickerTargetUid === entry.uid) {
			setItemPickerTargetUid(null);
		}
		onChange(next);
	}

	function handleReplaceEntryTrigger(entry: TriggerDisplayEntry, nextTrigger: PetRuleTrigger) {
		const nextList: EditorTrigger[] = [];
		for (let i = 0; i < triggers.length; i++) {
			if (i === entry.primaryIndex) {
				nextList.push({ ...nextTrigger, _uid: triggers[i]._uid });
			} else if (i !== entry.secondaryIndex) {
				nextList.push(triggers[i]);
			}
		}
		onChange(nextList);
	}

	function handleUpdateItemFields(
		entry: TriggerDisplayEntry,
		patch: Pick<PetRuleTrigger, "itemId" | "itemCategory" | "zone">,
	) {
		onChange(
			triggers.map((t, idx) =>
				idx === entry.primaryIndex || idx === entry.secondaryIndex ? { ...t, ...patch } : t,
			),
		);
	}

	function handleSwitchItemMode(entry: TriggerDisplayEntry, targetMode: ItemInteractionMode) {
		const currentMode: ItemInteractionMode =
			entry.kind === "item_both" ? "both" : entry.trigger.type === "item_tease" ? "tease" : "drop";
		if (currentMode === targetMode) {
			return;
		}
		const sharedFilters: Pick<PetRuleTrigger, "itemId" | "itemCategory" | "zone"> = {
			itemId: entry.trigger.itemId,
			itemCategory: entry.trigger.itemCategory,
			zone: entry.trigger.zone,
		};

		if (targetMode === "both") {
			if (triggers.length + 1 > PET_RULE_TRIGGERS_MAX) {
				onFeedback({
					ok: false,
					text: `「拖放或晃逗均可」需占用 2 个触发入口，当前已达上限（${PET_RULE_TRIGGERS_MAX} 个）`,
				});
				return;
			}
			const oppositeType: PetRuleTriggerType =
				entry.trigger.type === "item_drop" ? "item_tease" : "item_drop";
			const sibling: EditorTrigger = {
				_uid: nextUid("trig"),
				type: oppositeType,
				...sharedFilters,
			};
			const nextList = [...triggers];
			nextList.splice(entry.primaryIndex + 1, 0, sibling);
			onChange(nextList);
			return;
		}

		const desiredType: PetRuleTriggerType = targetMode === "drop" ? "item_drop" : "item_tease";
		if (entry.kind === "item_both") {
			const nextList: EditorTrigger[] = [];
			for (let i = 0; i < triggers.length; i++) {
				if (i === entry.primaryIndex) {
					nextList.push({ _uid: triggers[i]._uid, type: desiredType, ...sharedFilters });
				} else if (i !== entry.secondaryIndex) {
					nextList.push(triggers[i]);
				}
			}
			onChange(nextList);
			return;
		}

		onChange(
			triggers.map((t, idx) =>
				idx === entry.primaryIndex ? { _uid: t._uid, type: desiredType, ...sharedFilters } : t,
			),
		);
	}

	const pickerEntry = itemPickerTargetUid
		? (displayEntries.find((e) => e.uid === itemPickerTargetUid) ?? null)
		: null;

	return (
		<div className="zine-dashed-top space-y-2.5 pt-3">
			<div className="flex flex-wrap items-center justify-between gap-2">
				<div>
					<div className="flex flex-wrap items-center gap-1.5">
						<span className="font-extrabold">① 触发来源 · 满足以下任一入口即可触发（或）</span>
						<span className="font-mono text-[10px] font-bold opacity-75">
							{triggers.length}/{PET_RULE_TRIGGERS_MAX}
						</span>
						{hasAiTrigger && <ZineStamp label="含 AI 联动" tone="info" />}
					</div>
					<div className="mt-0.5 text-[10px]" style={{ color: "var(--zine-paper-fg-2)" }}>
						可为同一套演出配置多个触发入口（如快捷按钮 或 发呆自动触发，免去重复编排）
					</div>
				</div>
				<ZineButton
					variant="default"
					size="sm"
					disabled={triggers.length >= PET_RULE_TRIGGERS_MAX}
					onClick={handleAddTrigger}
				>
					+ 添加触发入口
				</ZineButton>
			</div>

			<div className="space-y-2">
				{displayEntries.map((entry, entryIdx) => {
					const { trigger } = entry;
					const isItemTrigger = trigger.type === "item_drop" || trigger.type === "item_tease";
					const selectValue: PetRuleTriggerType =
						entry.kind === "item_both" ? "item_drop" : trigger.type;
					const canDeleteEntry = displayEntries.length > 1;
					const canEnableBoth =
						entry.kind === "item_both" || triggers.length + 1 <= PET_RULE_TRIGGERS_MAX;
					const renderFields = TRIGGER_FIELD_RENDERERS[trigger.type];

					return (
						<div key={entry.uid} className="space-y-1.5">
							{entryIdx > 0 && (
								<div className="flex items-center gap-2 px-1">
									<div className="h-px flex-1 bg-current/15" />
									<span className="rounded-full border border-amber-500/50 bg-amber-400/15 px-2 py-0.5 text-[10px] font-extrabold text-amber-800">
										或（任一满足）
									</span>
									<div className="h-px flex-1 bg-current/15" />
								</div>
							)}

							<div
								className="space-y-2.5 rounded-xl border p-2.5"
								style={{
									borderColor: "color-mix(in srgb, var(--zine-ink-border), transparent 65%)",
									background: "color-mix(in srgb, var(--color-cream-150), transparent 60%)",
								}}
							>
								<div className="flex flex-wrap items-center justify-between gap-2">
									<div className="flex flex-wrap items-center gap-1.5">
										<ZineStamp label={`入口 ${entryIdx + 1}`} tone="info" />
										{renderTriggerBadges(entry)}
									</div>
									<button
										type="button"
										disabled={!canDeleteEntry}
										onClick={() => handleRemoveEntry(entry)}
										title={canDeleteEntry ? "移除此触发入口" : "至少保留 1 个触发入口"}
										className="rounded border border-rose-500/40 px-2 py-0.5 text-[10px] font-bold text-rose-600 transition hover:bg-rose-500/10 disabled:cursor-not-allowed disabled:opacity-35"
									>
										移除入口
									</button>
								</div>

								<label className="block space-y-1">
									<span className="text-[11px] font-bold">触发方式</span>
									<select
										value={selectValue}
										onChange={(e) => {
											const nextType = e.target.value as PetRuleTriggerType;
											if (
												isItemTrigger &&
												(nextType === "item_drop" || nextType === "item_tease")
											) {
												handleSwitchItemMode(entry, nextType === "item_drop" ? "drop" : "tease");
												return;
											}
											handleReplaceEntryTrigger(entry, createDefaultTrigger(nextType));
										}}
										className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2.5 text-xs focus:border-amber-500 focus:outline-none"
									>
										{TRIGGER_GROUPS.map((group) => (
											<optgroup key={group.key} label={group.label}>
												{TRIGGER_OPTIONS.filter((opt) => opt.group === group.key).map((opt) => (
													<option key={opt.type} value={opt.type}>
														{opt.label}
													</option>
												))}
											</optgroup>
										))}
									</select>
								</label>

								{renderFields({
									entry,
									items,
									categoryOptions,
									canEnableBoth,
									onReplaceTrigger: handleReplaceEntryTrigger,
									onSwitchItemMode: handleSwitchItemMode,
									onUpdateItemFields: handleUpdateItemFields,
									onOpenItemPicker: setItemPickerTargetUid,
									onFeedback,
								})}
							</div>
						</div>
					);
				})}
			</div>

			<ItemPickerModal
				open={
					pickerEntry !== null &&
					(pickerEntry.trigger.type === "item_drop" || pickerEntry.trigger.type === "item_tease")
				}
				title="选择触发规则的指定物品"
				subtitle="留空（清除）则按下方物品分类通配匹配"
				items={items}
				categories={categories}
				selectedId={
					pickerEntry &&
					(pickerEntry.trigger.type === "item_drop" || pickerEntry.trigger.type === "item_tease")
						? (pickerEntry.trigger.itemId ?? null)
						: null
				}
				onSelect={(nextId) => {
					if (
						pickerEntry &&
						(pickerEntry.trigger.type === "item_drop" || pickerEntry.trigger.type === "item_tease")
					) {
						handleUpdateItemFields(pickerEntry, { itemId: nextId ?? undefined });
					}
				}}
				onClose={() => setItemPickerTargetUid(null)}
			/>
		</div>
	);
}
