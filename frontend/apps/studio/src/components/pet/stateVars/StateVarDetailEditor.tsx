import {
	PET_STATE_VAR_DECAY_MAX_MS,
	PET_STATE_VAR_HUD_ICON_MAX_RUNES,
	PET_STATE_VAR_HUD_TEXT_MAX_RUNES,
	PET_STATE_VAR_LABEL_MAX_RUNES,
	type PetItemCategory,
	type PetStateVarSpec,
	type PetStateVarType,
} from "@muxiaokui/shared";
import { ZineStamp } from "../../ZineUI";
import { NumericDraftInput } from "../RuleTriggerForm";
import type { EditorStateVar } from "../ruleTemplates";
import { OptionalNumericDraftInput } from "./OptionalNumericDraftInput";
import {
	STATE_VAR_TYPE_META,
	type StateVarRuleUsageItem,
	defaultValueForType,
	formatBoolVarOptionLabel,
	formatStateVarSummary,
} from "./stateVarHelpers";

export interface StateVarDetailEditorProps {
	selected: EditorStateVar | null;
	draftVars: readonly EditorStateVar[];
	otherBoolVars: readonly EditorStateVar[];
	categoryOptions: readonly { value: string; label: string }[];
	categoryLabelMap: Readonly<Record<string, string>>;
	usageRules: readonly StateVarRuleUsageItem[];
	keyInvalid: boolean;
	keyDuplicate: boolean;
	showAdvancedKey: boolean;
	onToggleAdvancedKey: () => void;
	onUpdateSelected: (patch: Partial<PetStateVarSpec>) => void;
	onOpenRuleById?: (ruleId: string) => void;
}

export function StateVarDetailEditor({
	selected,
	draftVars,
	otherBoolVars,
	categoryOptions,
	categoryLabelMap,
	usageRules,
	keyInvalid,
	keyDuplicate,
	showAdvancedKey,
	onToggleAdvancedKey,
	onUpdateSelected,
	onOpenRuleById,
}: StateVarDetailEditorProps) {
	if (!selected) {
		return (
			<div className="flex min-w-0 flex-col lg:col-span-7 xl:col-span-8 lg:min-h-0">
				<div
					className="zine-clean-paper flex flex-1 items-center justify-center p-6 text-center text-xs"
					style={{ color: "var(--zine-paper-fg-2)" }}
				>
					请从左侧选择一个玩法状态进行编辑，或点击「+ 新增状态」创建。
				</div>
			</div>
		);
	}

	const hud = selected.hud;

	return (
		<div className="flex min-w-0 flex-col lg:col-span-7 xl:col-span-8 lg:min-h-0">
			<div className="zine-clean-paper space-y-4 p-4 lg:min-h-0 lg:flex-1 lg:overflow-y-auto">
				<div className="zine-dashed-bottom flex flex-wrap items-start justify-between gap-2 pb-2.5">
					<div className="min-w-0 flex-1">
						<div className="flex flex-wrap items-center gap-1.5">
							<span className="truncate text-sm font-extrabold">
								{selected.label.trim() || "(未命名状态)"}
							</span>
							<ZineStamp
								label={STATE_VAR_TYPE_META[selected.type].label}
								tone={STATE_VAR_TYPE_META[selected.type].tone}
							/>
						</div>
						<p className="mt-0.5 text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
							{formatStateVarSummary(selected, categoryLabelMap)}
						</p>
					</div>
					<button
						type="button"
						onClick={onToggleAdvancedKey}
						className="shrink-0 text-[10px] font-bold underline decoration-dashed opacity-65 hover:opacity-100"
					>
						{showAdvancedKey ? "收起键名" : "高级键名"}
					</button>
				</div>

				<div className="grid gap-3 sm:grid-cols-3">
					<label className="min-w-0 space-y-1">
						<span className="block truncate text-[11px] font-bold">状态名称</span>
						<input
							type="text"
							maxLength={PET_STATE_VAR_LABEL_MAX_RUNES}
							value={selected.label}
							onChange={(e) => onUpdateSelected({ label: e.target.value })}
							placeholder="如 饱腹次数"
							className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2.5 text-xs focus:border-amber-500 focus:outline-none"
						/>
					</label>

					<label className="min-w-0 space-y-1">
						<span className="block truncate text-[11px] font-bold">状态类型</span>
						<select
							value={selected.type}
							onChange={(e) => {
								const nextType = e.target.value as PetStateVarType;
								onUpdateSelected({
									type: nextType,
									defaultValue: defaultValueForType(nextType),
									min: nextType === "number" ? 0 : undefined,
									max: nextType === "number" ? 10 : undefined,
									hud: nextType === "number" ? selected.hud : undefined,
								});
							}}
							className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2 text-xs focus:border-amber-500 focus:outline-none"
						>
							<option value="number">数字计数</option>
							<option value="boolean">是/否开关</option>
							<option value="string">文字标记</option>
						</select>
					</label>

					<div className="min-w-0 space-y-1">
						<span className="block truncate text-[11px] font-bold">初始默认值</span>
						{selected.type === "number" ? (
							<NumericDraftInput
								syncKey={`sv:${selected._uid}:default`}
								value={typeof selected.defaultValue === "number" ? selected.defaultValue : 0}
								min={-9999}
								max={9999}
								allowZero
								integer={false}
								decimals={2}
								onCommit={(v) => onUpdateSelected({ defaultValue: v })}
							/>
						) : selected.type === "boolean" ? (
							<select
								value={selected.defaultValue ? "true" : "false"}
								onChange={(e) => onUpdateSelected({ defaultValue: e.target.value === "true" })}
								className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2 text-xs focus:border-amber-500 focus:outline-none"
							>
								<option value="false">否</option>
								<option value="true">是</option>
							</select>
						) : (
							<input
								type="text"
								maxLength={64}
								value={String(selected.defaultValue ?? "")}
								onChange={(e) => onUpdateSelected({ defaultValue: e.target.value })}
								placeholder="留空或填写默认文字"
								className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2.5 text-xs focus:border-amber-500 focus:outline-none"
							/>
						)}
					</div>
				</div>

				{(showAdvancedKey || keyInvalid || keyDuplicate) && (
					<label className="block space-y-1 rounded-xl border border-dashed border-current/20 p-2.5">
						<div className="flex items-center justify-between gap-2">
							<span className="text-[11px] font-bold">内部变量键名（自动生成，一般无需修改）</span>
							{(keyInvalid || keyDuplicate) && (
								<span className="text-[10px] font-bold text-rose-600">
									{keyDuplicate ? "键名重复" : "仅支持小写字母、数字、下划线或短横线"}
								</span>
							)}
						</div>
						<input
							type="text"
							maxLength={64}
							value={selected.key}
							onChange={(e) => onUpdateSelected({ key: e.target.value.toLowerCase() })}
							placeholder="如 feed_count"
							className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2.5 font-mono text-xs focus:border-amber-500 focus:outline-none"
						/>
					</label>
				)}

				<div className="zine-dashed-top space-y-2.5 pt-3">
					<div className="font-extrabold">范围与自动恢复</div>
					<div className="grid items-end gap-3 sm:grid-cols-3">
						{selected.type === "number" && (
							<>
								<div className="min-w-0 space-y-1">
									<span className="block truncate text-[11px] font-bold">最小值（留空不限）</span>
									<OptionalNumericDraftInput
										syncKey={`sv:${selected._uid}:min`}
										ariaLabel="数值最小值（留空不限）"
										value={selected.min}
										min={-9999}
										max={9999}
										decimals={2}
										placeholder="不限制"
										onCommit={(v) => onUpdateSelected({ min: v })}
									/>
								</div>
								<div className="min-w-0 space-y-1">
									<span className="block truncate text-[11px] font-bold">最大值（留空不限）</span>
									<OptionalNumericDraftInput
										syncKey={`sv:${selected._uid}:max`}
										ariaLabel="数值最大值（留空不限）"
										value={selected.max}
										min={-9999}
										max={9999}
										decimals={2}
										placeholder="不限制"
										onCommit={(v) => onUpdateSelected({ max: v })}
									/>
								</div>
							</>
						)}
						<div className="min-w-0 space-y-1">
							<span
								className="block truncate text-[11px] font-bold"
								title="超过此时间未变化则自动恢复为默认值，填 0 表示不会自动恢复"
							>
								自动归零时间（秒，0=不归零）
							</span>
							<NumericDraftInput
								syncKey={`sv:${selected._uid}:decay`}
								value={(selected.decayAfterMs ?? 0) / 1000}
								min={0}
								max={PET_STATE_VAR_DECAY_MAX_MS / 1000}
								allowZero
								integer={false}
								decimals={1}
								onCommit={(sec) =>
									onUpdateSelected({
										decayAfterMs: sec > 0 ? Math.round(sec * 1000) : undefined,
									})
								}
							/>
						</div>
					</div>

					<label className="inline-flex cursor-pointer items-center gap-1.5 text-[11px] font-bold">
						<input
							type="checkbox"
							checked={Boolean(selected.persist)}
							onChange={(e) => onUpdateSelected({ persist: e.target.checked })}
						/>
						<span>重启桌宠后保留当前数值</span>
					</label>
				</div>

				{selected.type === "number" && (
					<div className="zine-dashed-top space-y-2.5 pt-3">
						<div className="flex flex-wrap items-center justify-between gap-2">
							<div>
								<div className="font-extrabold">物品栏顶部进度条</div>
								<p className="mt-0.5 text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
									开启后，玩家打开桌宠物品栏对应分页时会在顶部看到此状态的实时进度（如饱腹 2/3）
								</p>
							</div>
							<label className="inline-flex shrink-0 cursor-pointer items-center gap-1.5 text-[11px] font-bold">
								<input
									type="checkbox"
									checked={Boolean(hud)}
									onChange={(e) =>
										onUpdateSelected({
											hud: e.target.checked ? { category: "food", icon: "🍙" } : undefined,
										})
									}
								/>
								<span>显示进度条</span>
							</label>
						</div>

						{hud && (
							<div className="grid gap-3 rounded-xl border border-dashed border-current/20 p-3 sm:grid-cols-2">
								<label className="min-w-0 space-y-1">
									<span className="block truncate text-[11px] font-bold">显示在哪个物品分页</span>
									<select
										value={hud.category}
										onChange={(e) =>
											onUpdateSelected({
												hud: { ...hud, category: e.target.value as PetItemCategory },
											})
										}
										className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2 text-xs focus:border-amber-500 focus:outline-none"
									>
										{categoryOptions.map((opt) => (
											<option key={opt.value} value={opt.value}>
												{opt.label}
											</option>
										))}
									</select>
								</label>

								<label className="min-w-0 space-y-1">
									<span className="block truncate text-[11px] font-bold">进度图标</span>
									<input
										type="text"
										maxLength={PET_STATE_VAR_HUD_ICON_MAX_RUNES}
										value={hud.icon}
										onChange={(e) => onUpdateSelected({ hud: { ...hud, icon: e.target.value } })}
										placeholder="如 🍙"
										className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2.5 text-xs focus:border-amber-500 focus:outline-none"
									/>
								</label>

								<label className="min-w-0 space-y-1">
									<span className="block truncate text-[11px] font-bold">满态判断开关（可选）</span>
									<select
										value={hud.fullFlagKey ?? ""}
										onChange={(e) =>
											onUpdateSelected({
												hud: { ...hud, fullFlagKey: e.target.value || undefined },
											})
										}
										className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2 text-xs focus:border-amber-500 focus:outline-none"
									>
										<option value="">自动按最大值判断</option>
										{otherBoolVars.map((other) => (
											<option key={other._uid} value={other.key}>
												{formatBoolVarOptionLabel(other, draftVars)}
											</option>
										))}
									</select>
								</label>

								<label className="min-w-0 space-y-1">
									<span className="block truncate text-[11px] font-bold">满态提示语（可选）</span>
									<input
										type="text"
										maxLength={PET_STATE_VAR_HUD_TEXT_MAX_RUNES}
										value={hud.fullPromptText ?? ""}
										onChange={(e) =>
											onUpdateSelected({
												hud: {
													...hud,
													fullPromptText: e.target.value || undefined,
												},
											})
										}
										placeholder="如 吃撑啦！玩会儿玩具消食吧"
										className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2.5 text-xs focus:border-amber-500 focus:outline-none"
									/>
								</label>
							</div>
						)}
					</div>
				)}

				<div className="zine-dashed-top space-y-2 pt-3">
					<div className="font-extrabold">正在使用此全局变量的交互规则</div>
					{usageRules.length === 0 ? (
						<div
							className="rounded-xl border border-dashed border-current/20 px-3 py-2.5 text-[11px]"
							style={{ color: "var(--zine-paper-fg-2)" }}
						>
							当前暂无交互规则引用此状态，可以前往「交互规则」配置，或直接安全删除。
						</div>
					) : (
						<div className="space-y-1.5">
							{usageRules.map((r) => (
								<button
									key={`rule-${r.id}`}
									type="button"
									onClick={() => onOpenRuleById?.(r.id)}
									className="flex w-full items-center justify-between gap-2 rounded-xl border border-current/20 px-3 py-2 text-left transition hover:border-amber-500 hover:bg-amber-400/10"
									style={{ opacity: r.enabled ? 1 : 0.65 }}
								>
									<div className="flex min-w-0 items-center gap-1.5">
										<ZineStamp label="交互规则" tone="primary" />
										<span className="truncate font-extrabold">{r.name}</span>
										{!r.enabled && <ZineStamp label="已停用" tone="neutral" />}
									</div>
									<span className="shrink-0 text-[11px] font-bold opacity-75">去编辑 →</span>
								</button>
							))}
						</div>
					)}
				</div>
			</div>
		</div>
	);
}
