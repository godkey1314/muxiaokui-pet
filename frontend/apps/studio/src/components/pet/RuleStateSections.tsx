import {
	PET_RULE_CONDITIONS_MAX,
	type PetRuleCondition,
	type PetRuleConditionMode,
	type PetRuleConditionOp,
	type PetStateVarType,
} from "@muxiaokui/shared";
import { ZineButton } from "../ZineUI";
import {
	RuleEffectsEditor,
	type RuleEffectsEditorProps,
	formatStateVarOptionLabel,
} from "./RuleEffectsEditor";
import { NumericDraftInput } from "./RuleTriggerForm";
import {
	CONDITION_OP_OPTIONS,
	type EditorCondition,
	type EditorStateVar,
	nextUid,
} from "./ruleTemplates";

export { RuleEffectsEditor, type RuleEffectsEditorProps, formatStateVarOptionLabel };

export interface RuleConditionsEditorProps {
	ruleUid: string;
	conditionMode: PetRuleConditionMode;
	conditions: readonly EditorCondition[];
	stateVars: readonly EditorStateVar[];
	onManageStateVars?: () => void;
	onConditionModeChange: (nextMode: PetRuleConditionMode) => void;
	onChange: (next: EditorCondition[]) => void;
}

export function RuleConditionsEditor({
	ruleUid,
	conditionMode,
	conditions,
	stateVars,
	onManageStateVars,
	onConditionModeChange,
	onChange,
}: RuleConditionsEditorProps) {
	function handleAdd() {
		if (conditions.length >= PET_RULE_CONDITIONS_MAX) {
			return;
		}
		const first = stateVars[0];
		onChange([
			...conditions,
			{
				_uid: nextUid("cond"),
				varKey: first?.key ?? "",
				op: first?.type === "number" ? "gte" : "eq",
				value: first ? first.defaultValue : 0,
			},
		]);
	}

	function handleUpdate(index: number, nextItem: PetRuleCondition) {
		onChange(conditions.map((c, idx) => (idx === index ? { ...nextItem, _uid: c._uid } : c)));
	}

	function handleRemove(index: number) {
		onChange(conditions.filter((_, idx) => idx !== index));
	}

	const multiCondition = conditions.length > 1;

	return (
		<div className="zine-dashed-top space-y-2 pt-3">
			<div className="flex flex-wrap items-center justify-between gap-2">
				<div>
					<span className="font-extrabold">
						② 触发前条件 · 判断全局变量（可选，{conditions.length}/{PET_RULE_CONDITIONS_MAX}）
					</span>
					<div className="text-[10px]" style={{ color: "var(--zine-paper-fg-2)" }}>
						进入演出前判断「玩法状态」中的全局变量（例：喂食前 饱腹次数 ≥ 2 且 吃撑状态 == 否）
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
						disabled={conditions.length >= PET_RULE_CONDITIONS_MAX || stateVars.length === 0}
						onClick={handleAdd}
					>
						+ 添加条件
					</ZineButton>
				</div>
			</div>

			{conditions.length > 0 && (
				<div
					className={`flex flex-wrap items-center justify-between gap-2 rounded-lg border px-2.5 py-1.5 transition ${
						multiCondition
							? "border-amber-500/60 bg-amber-400/15"
							: "border-current/15 bg-black/[0.02]"
					}`}
				>
					<span className="text-[11px] font-extrabold">
						{multiCondition ? "多条条件组合逻辑：" : "条件匹配方式："}
					</span>
					<div className="flex flex-wrap items-center gap-3 text-[11px] font-bold">
						<label className="inline-flex cursor-pointer items-center gap-1.5">
							<input
								type="radio"
								name={`${ruleUid}-condition-mode`}
								value="all"
								checked={conditionMode !== "any"}
								onChange={() => onConditionModeChange("all")}
							/>
							<span>满足全部条件（且）</span>
						</label>
						<label className="inline-flex cursor-pointer items-center gap-1.5">
							<input
								type="radio"
								name={`${ruleUid}-condition-mode`}
								value="any"
								checked={conditionMode === "any"}
								onChange={() => onConditionModeChange("any")}
							/>
							<span>满足任一条件（或）</span>
						</label>
					</div>
				</div>
			)}

			{conditions.length === 0 ? (
				<div className="text-[10px] opacity-70">
					无前置全局变量条件（命中上方任一触发来源即进入）
				</div>
			) : (
				<div className="space-y-1.5">
					{conditions.map((cond, idx) => {
						const matchedVar = stateVars.find((sv) => sv.key === cond.varKey);
						const varType: PetStateVarType = matchedVar?.type ?? "number";
						return (
							<div
								key={cond._uid}
								className="grid items-center gap-1.5 rounded-lg border border-current/15 p-2 sm:grid-cols-12"
							>
								<select
									aria-label="条件状态变量"
									value={cond.varKey}
									onChange={(e) => {
										const nextKey = e.target.value;
										const nextVar = stateVars.find((sv) => sv.key === nextKey);
										handleUpdate(idx, {
											varKey: nextKey,
											op: nextVar?.type === "number" ? cond.op : "eq",
											value: nextVar ? nextVar.defaultValue : cond.value,
										});
									}}
									className="rounded border border-current/20 bg-transparent px-1.5 py-1 text-[11px] sm:col-span-4"
								>
									{!matchedVar && cond.varKey && (
										<option value={cond.varKey}>⚠ 未知状态：{cond.varKey}</option>
									)}
									{stateVars.map((sv) => (
										<option key={sv._uid} value={sv.key}>
											{formatStateVarOptionLabel(sv, stateVars)}
										</option>
									))}
								</select>

								<select
									aria-label="条件比较符"
									value={cond.op}
									onChange={(e) =>
										handleUpdate(idx, { ...cond, op: e.target.value as PetRuleConditionOp })
									}
									className="h-8 rounded-lg border border-current/20 bg-transparent px-1.5 text-xs focus:border-amber-500 focus:outline-none sm:col-span-3"
								>
									{CONDITION_OP_OPTIONS.filter(
										(opt) => varType === "number" || opt.value === "eq" || opt.value === "neq",
									).map((opt) => (
										<option key={opt.value} value={opt.value}>
											{opt.label}
										</option>
									))}
								</select>

								<div className="sm:col-span-3">
									{varType === "number" ? (
										<NumericDraftInput
											syncKey={`${ruleUid}:cond:${cond._uid}:${cond.varKey}`}
											value={typeof cond.value === "number" ? cond.value : 0}
											min={-9999}
											max={9999}
											allowZero
											integer={false}
											decimals={2}
											onCommit={(v) => handleUpdate(idx, { ...cond, value: v })}
										/>
									) : varType === "boolean" ? (
										<select
											value={cond.value ? "true" : "false"}
											onChange={(e) =>
												handleUpdate(idx, { ...cond, value: e.target.value === "true" })
											}
											className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-1.5 text-xs focus:border-amber-500 focus:outline-none"
										>
											<option value="true">是</option>
											<option value="false">否</option>
										</select>
									) : (
										<input
											type="text"
											value={String(cond.value ?? "")}
											onChange={(e) => handleUpdate(idx, { ...cond, value: e.target.value })}
											className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2 text-xs focus:border-amber-500 focus:outline-none"
										/>
									)}
								</div>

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
		</div>
	);
}
