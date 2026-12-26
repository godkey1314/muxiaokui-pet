import {
	PET_EQUIP_SLOTS,
	PET_RULE_EFFECTS_MAX,
	type PetEquipMode,
	type PetEquipSlot,
	type PetItemCategorySpec,
	type PetItemView,
	type PetRuleEffect,
	getPetItemPrimaryImageUrl,
} from "@muxiaokui/shared";
import { useState } from "react";
import { StudioPickerField } from "../StudioPickerModal";
import { ZineButton } from "../ZineUI";
import { ItemPickerModal } from "./ItemPickerModal";
import { NumericDraftInput } from "./NumericDraftInput";
import {
	EQUIP_SLOT_LABELS,
	type EditorEffect,
	type EditorStateVar,
	nextUid,
} from "./ruleTemplates";

const EFFECT_TYPE_OPTIONS: readonly { value: PetRuleEffect["type"]; label: string }[] = [
	{ value: "inc_var", label: "增减数值" },
	{ value: "set_var", label: "设为指定" },
	{ value: "reset_var", label: "恢复默认" },
	{ value: "equip_dropped_item", label: "穿戴拖物" },
	{ value: "equip_item", label: "穿戴物品" },
	{ value: "unequip_slot", label: "卸下部位" },
];

export function formatStateVarOptionLabel(
	sv: EditorStateVar,
	allVars: readonly EditorStateVar[],
): string {
	const base = sv.label.trim() || "未命名状态";
	const sameName = allVars.filter((item) => (item.label.trim() || "未命名状态") === base);
	if (sameName.length <= 1) {
		return base;
	}
	const rank = sameName.findIndex((item) => item._uid === sv._uid) + 1;
	return `${base} #${rank}`;
}

export interface RuleEffectsEditorProps {
	ruleUid: string;
	effects: readonly EditorEffect[];
	stateVars: readonly EditorStateVar[];
	equippableItems: readonly PetItemView[];
	categories?: readonly PetItemCategorySpec[];
	title?: string;
	description?: string;
	emptyText?: string;
	hideDroppedItemEffect?: boolean;
	onManageStateVars?: () => void;
	onChange: (next: EditorEffect[]) => void;
}

export function RuleEffectsEditor({
	ruleUid,
	effects,
	stateVars,
	equippableItems,
	categories,
	title = "触发后状态变化（修改全局变量 / 持久化穿戴）",
	description = "仅在上方「触发中」自然完成后瞬间原子执行；中途打开菜单重置时不会生效。如需即时生效，可将「触发中」留空。",
	emptyText = "无状态变化（仅播放下方收尾步骤）",
	hideDroppedItemEffect = false,
	onManageStateVars,
	onChange,
}: RuleEffectsEditorProps) {
	const [equipPickerEffectUid, setEquipPickerEffectUid] = useState<string | null>(null);
	const [prevRuleUid, setPrevRuleUid] = useState(ruleUid);
	if (prevRuleUid !== ruleUid) {
		setPrevRuleUid(ruleUid);
		setEquipPickerEffectUid(null);
	}

	function createDefaultEffect(type: PetRuleEffect["type"]): PetRuleEffect {
		const firstNum = stateVars.find((sv) => sv.type === "number") ?? stateVars[0];
		const firstVar = stateVars[0];
		switch (type) {
			case "inc_var":
				return { type: "inc_var", varKey: firstNum?.key ?? "", delta: 1 };
			case "set_var":
				return {
					type: "set_var",
					varKey: firstVar?.key ?? "",
					value: firstVar ? firstVar.defaultValue : true,
				};
			case "reset_var":
				return { type: "reset_var", varKey: firstVar?.key ?? "" };
			case "equip_dropped_item":
				return { type: "equip_dropped_item", slot: "head", mode: "manual" };
			case "equip_item": {
				const firstEquip = equippableItems[0];
				return {
					type: "equip_item",
					slot: firstEquip?.equippable?.slot ?? "head",
					itemId: firstEquip?.id ?? "",
					mode: "day",
				};
			}
			case "unequip_slot":
				return { type: "unequip_slot", slot: "head" };
		}
	}

	function handleAdd() {
		if (effects.length >= PET_RULE_EFFECTS_MAX) {
			return;
		}
		const defaultType: PetRuleEffect["type"] =
			stateVars.length > 0
				? "inc_var"
				: hideDroppedItemEffect
					? "equip_item"
					: "equip_dropped_item";
		onChange([...effects, { ...createDefaultEffect(defaultType), _uid: nextUid("eff") }]);
	}

	function handleUpdate(index: number, nextItem: PetRuleEffect) {
		onChange(effects.map((e, idx) => (idx === index ? { ...nextItem, _uid: e._uid } : e)));
	}

	function handleRemove(index: number) {
		onChange(effects.filter((_, idx) => idx !== index));
	}

	const pickerTargetIdx =
		equipPickerEffectUid !== null ? effects.findIndex((e) => e._uid === equipPickerEffectUid) : -1;
	const pickerTargetEff = pickerTargetIdx >= 0 ? (effects[pickerTargetIdx] ?? null) : null;
	const activeEquipEff = pickerTargetEff?.type === "equip_item" ? pickerTargetEff : null;

	return (
		<div className="space-y-2">
			<div className="flex flex-wrap items-center justify-between gap-2">
				<div className="min-w-0 flex-1">
					<span className="font-extrabold">
						{title}（{effects.length}/{PET_RULE_EFFECTS_MAX}）
					</span>
					<div className="mt-0.5 text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
						{description}
					</div>
				</div>
				<div className="flex shrink-0 flex-wrap items-center gap-1.5">
					{onManageStateVars && (
						<button
							type="button"
							onClick={onManageStateVars}
							className="rounded-lg border border-current/25 px-2.5 py-1 text-[11px] font-bold transition hover:border-amber-500 hover:bg-amber-400/15"
						>
							管理全局变量 ↗
						</button>
					)}
					<ZineButton
						variant="default"
						size="sm"
						disabled={effects.length >= PET_RULE_EFFECTS_MAX}
						onClick={handleAdd}
					>
						+ 添加效果
					</ZineButton>
				</div>
			</div>

			{effects.length === 0 ? (
				<div className="text-[11px] opacity-70">{emptyText}</div>
			) : (
				<div className="space-y-1.5">
					{effects.map((eff, idx) => {
						const typeChoices = hideDroppedItemEffect
							? EFFECT_TYPE_OPTIONS.filter(
									(opt) => opt.value !== "equip_dropped_item" || eff.type === "equip_dropped_item",
								)
							: EFFECT_TYPE_OPTIONS;
						const setVarType =
							eff.type === "set_var"
								? (stateVars.find((sv) => sv.key === eff.varKey)?.type ?? "boolean")
								: "boolean";
						const matchedEquip =
							eff.type === "equip_item" && eff.itemId
								? (equippableItems.find((it) => it.id === eff.itemId) ?? null)
								: null;

						return (
							<div
								key={eff._uid}
								className="grid items-center gap-1.5 rounded-lg border border-current/15 p-2 sm:grid-cols-12"
							>
								<select
									aria-label="状态效果类型"
									value={eff.type}
									onChange={(e) =>
										handleUpdate(idx, createDefaultEffect(e.target.value as PetRuleEffect["type"]))
									}
									className="h-8 rounded-lg border border-current/20 bg-transparent px-2 text-xs whitespace-nowrap focus:border-amber-500 focus:outline-none sm:col-span-4"
								>
									{typeChoices.map((opt) => (
										<option key={opt.value} value={opt.value}>
											{opt.label}
										</option>
									))}
								</select>

								{eff.type === "inc_var" && (
									<>
										<select
											aria-label="目标状态变量"
											value={eff.varKey}
											onChange={(e) => handleUpdate(idx, { ...eff, varKey: e.target.value })}
											className="h-8 rounded-lg border border-current/20 bg-transparent px-2 text-xs focus:border-amber-500 focus:outline-none sm:col-span-4"
										>
											{!stateVars.some((sv) => sv.key === eff.varKey) && eff.varKey && (
												<option value={eff.varKey}>⚠ 未知状态：{eff.varKey}</option>
											)}
											{stateVars
												.filter((sv) => sv.type === "number")
												.map((sv) => (
													<option key={sv._uid} value={sv.key}>
														{formatStateVarOptionLabel(sv, stateVars)}
													</option>
												))}
										</select>
										<div className="sm:col-span-2">
											<NumericDraftInput
												syncKey={`${ruleUid}:eff:${eff._uid}:delta`}
												value={eff.delta}
												min={-999}
												max={999}
												integer={false}
												decimals={2}
												onCommit={(v) => handleUpdate(idx, { ...eff, delta: v })}
											/>
										</div>
									</>
								)}

								{eff.type === "set_var" && (
									<>
										<select
											aria-label="目标状态变量"
											value={eff.varKey}
											onChange={(e) => {
												const nextKey = e.target.value;
												const sv = stateVars.find((item) => item.key === nextKey);
												handleUpdate(idx, {
													type: "set_var",
													varKey: nextKey,
													value: sv ? sv.defaultValue : eff.value,
												});
											}}
											className="h-8 rounded-lg border border-current/20 bg-transparent px-2 text-xs focus:border-amber-500 focus:outline-none sm:col-span-4"
										>
											{!stateVars.some((sv) => sv.key === eff.varKey) && eff.varKey && (
												<option value={eff.varKey}>⚠ 未知状态：{eff.varKey}</option>
											)}
											{stateVars.map((sv) => (
												<option key={sv._uid} value={sv.key}>
													{formatStateVarOptionLabel(sv, stateVars)}
												</option>
											))}
										</select>
										<div className="sm:col-span-2">
											{setVarType === "number" ? (
												<NumericDraftInput
													syncKey={`${ruleUid}:eff:${eff._uid}:set`}
													value={typeof eff.value === "number" ? eff.value : 0}
													min={-9999}
													max={9999}
													allowZero
													integer={false}
													decimals={2}
													onCommit={(v) => handleUpdate(idx, { ...eff, value: v })}
												/>
											) : setVarType === "boolean" ? (
												<select
													aria-label="目标开关值"
													value={eff.value ? "true" : "false"}
													onChange={(e) =>
														handleUpdate(idx, { ...eff, value: e.target.value === "true" })
													}
													className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2 text-xs focus:border-amber-500 focus:outline-none"
												>
													<option value="true">是</option>
													<option value="false">否</option>
												</select>
											) : (
												<input
													type="text"
													value={String(eff.value ?? "")}
													onChange={(e) => handleUpdate(idx, { ...eff, value: e.target.value })}
													className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2 text-xs focus:border-amber-500 focus:outline-none"
												/>
											)}
										</div>
									</>
								)}

								{eff.type === "reset_var" && (
									<select
										aria-label="恢复默认值的状态变量"
										value={eff.varKey}
										onChange={(e) =>
											handleUpdate(idx, { type: "reset_var", varKey: e.target.value })
										}
										className="h-8 rounded-lg border border-current/20 bg-transparent px-2 text-xs focus:border-amber-500 focus:outline-none sm:col-span-6"
									>
										{!stateVars.some((sv) => sv.key === eff.varKey) && eff.varKey && (
											<option value={eff.varKey}>⚠ 未知状态：{eff.varKey}</option>
										)}
										{stateVars.map((sv) => (
											<option key={sv._uid} value={sv.key}>
												{formatStateVarOptionLabel(sv, stateVars)}
											</option>
										))}
									</select>
								)}

								{eff.type === "equip_dropped_item" && (
									<>
										<select
											value={eff.slot ?? "head"}
											onChange={(e) =>
												handleUpdate(idx, { ...eff, slot: e.target.value as PetEquipSlot })
											}
											className="h-8 rounded-lg border border-current/20 bg-transparent px-2 text-xs focus:border-amber-500 focus:outline-none sm:col-span-3"
										>
											{PET_EQUIP_SLOTS.map((slot) => (
												<option key={slot} value={slot}>
													{EQUIP_SLOT_LABELS[slot]}
												</option>
											))}
										</select>
										<select
											value={eff.mode ?? "manual"}
											onChange={(e) =>
												handleUpdate(idx, { ...eff, mode: e.target.value as PetEquipMode })
											}
											className="h-8 rounded-lg border border-current/20 bg-transparent px-2 text-xs focus:border-amber-500 focus:outline-none sm:col-span-3"
										>
											<option value="manual">持续穿戴</option>
											<option value="day">仅当日生效</option>
										</select>
									</>
								)}

								{eff.type === "equip_item" && (
									<div className="grid gap-1.5 sm:col-span-6 sm:grid-cols-12">
										<div className="min-w-0 sm:col-span-6">
											<StudioPickerField
												ariaLabel="穿戴目标物品"
												placeholder="选择物品"
												thumbnailUrl={matchedEquip ? getPetItemPrimaryImageUrl(matchedEquip) : null}
												valueTitle={matchedEquip?.name ?? null}
												missingWarning={
													eff.itemId && !matchedEquip ? `已移除：${eff.itemId}` : null
												}
												onOpen={() => setEquipPickerEffectUid(eff._uid)}
												onClear={() =>
													handleUpdate(idx, {
														type: "equip_item",
														slot: eff.slot,
														itemId: "",
														mode: eff.mode,
													})
												}
											/>
										</div>
										<select
											aria-label="穿戴槽位"
											value={eff.slot}
											onChange={(e) =>
												handleUpdate(idx, {
													type: "equip_item",
													slot: e.target.value as PetEquipSlot,
													itemId: eff.itemId,
													mode: eff.mode,
												})
											}
											className="h-8 rounded-lg border border-current/20 bg-transparent px-1.5 text-[11px] sm:col-span-3"
										>
											{PET_EQUIP_SLOTS.map((slot) => (
												<option key={slot} value={slot}>
													{EQUIP_SLOT_LABELS[slot]}
												</option>
											))}
										</select>
										<select
											aria-label="穿戴模式"
											value={eff.mode ?? "day"}
											onChange={(e) =>
												handleUpdate(idx, {
													type: "equip_item",
													slot: eff.slot,
													itemId: eff.itemId,
													mode: e.target.value as PetEquipMode,
												})
											}
											className="h-8 rounded-lg border border-current/20 bg-transparent px-1.5 text-[11px] sm:col-span-3"
										>
											<option value="day">当日</option>
											<option value="manual">持续</option>
										</select>
									</div>
								)}

								{eff.type === "unequip_slot" && (
									<select
										value={eff.slot}
										onChange={(e) =>
											handleUpdate(idx, {
												type: "unequip_slot",
												slot: e.target.value as PetEquipSlot,
											})
										}
										className="h-8 rounded-lg border border-current/20 bg-transparent px-2 text-xs focus:border-amber-500 focus:outline-none sm:col-span-6"
									>
										{PET_EQUIP_SLOTS.map((slot) => (
											<option key={slot} value={slot}>
												卸下「{EQUIP_SLOT_LABELS[slot]}」穿戴
											</option>
										))}
									</select>
								)}

								<div className="flex justify-end sm:col-span-2">
									<button
										type="button"
										onClick={() => handleRemove(idx)}
										className="rounded border border-rose-500/40 px-2 py-0.5 text-[10px] font-bold text-rose-600"
									>
										移除
									</button>
								</div>
							</div>
						);
					})}
				</div>
			)}

			<ItemPickerModal
				open={activeEquipEff !== null}
				title="选择穿戴目标物品"
				subtitle="选中后将自动对齐该物品配置的默认穿戴部位"
				items={equippableItems}
				categories={categories}
				selectedId={activeEquipEff?.itemId || null}
				onSelect={(nextId) => {
					if (pickerTargetIdx < 0 || !activeEquipEff) {
						return;
					}
					const targetItem = nextId ? equippableItems.find((it) => it.id === nextId) : undefined;
					handleUpdate(pickerTargetIdx, {
						type: "equip_item",
						slot: targetItem?.equippable?.slot ?? activeEquipEff.slot,
						itemId: nextId ?? "",
						mode: activeEquipEff.mode,
					});
				}}
				onClose={() => setEquipPickerEffectUid(null)}
			/>
		</div>
	);
}
