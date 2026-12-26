import {
	PET_RULES_MAX_COUNT,
	type PetInteractionRule,
	type PetItemCategorySpec,
	type PetItemView,
	computeIdlePoolWeightShares,
} from "@muxiaokui/shared";
import { type RefObject, useMemo } from "react";
import { ZineButton, ZineStamp, ZineTicket } from "../../ZineUI";
import {
	type EditorRule,
	RULE_FILTER_OPTIONS,
	type RuleCategoryFilter,
	type RulePresetKind,
	formatDurationCompact,
	formatRuleStagesSummary,
	formatRuleTriggersSummary,
	ruleHasInteractiveStep,
	stripEditorRule,
} from "../ruleTemplates";

export interface RuleToolbarProps {
	draftRulesCount: number;
	isDirty: boolean;
	searchQuery: string;
	categoryFilter: RuleCategoryFilter;
	filterCounts: Record<RuleCategoryFilter, number>;
	initialLoading: boolean;
	loading: boolean;
	saving: boolean;
	resetting: boolean;
	externalBusy: boolean;
	confirmResetDefaults: boolean;
	importInputRef: RefObject<HTMLInputElement | null>;
	onSearchChange: (q: string) => void;
	onCategoryChange: (cat: RuleCategoryFilter) => void;
	onCreateRule: (preset: RulePresetKind) => void;
	onResetDrafts: () => void;
	onSaveAll: () => void;
	onSetConfirmResetDefaults: (val: boolean) => void;
	onResetToDefaults: () => void;
	onExportJson: () => void;
	onImportJsonFile: (file: File) => void;
	onRefreshClick: () => void;
}

export function RuleToolbar({
	draftRulesCount,
	isDirty,
	searchQuery,
	categoryFilter,
	filterCounts,
	initialLoading,
	loading,
	saving,
	resetting,
	externalBusy,
	confirmResetDefaults,
	importInputRef,
	onSearchChange,
	onCategoryChange,
	onCreateRule,
	onResetDrafts,
	onSaveAll,
	onSetConfirmResetDefaults,
	onResetToDefaults,
	onExportJson,
	onImportJsonFile,
	onRefreshClick,
}: RuleToolbarProps) {
	const createDisabled =
		initialLoading || saving || resetting || draftRulesCount >= PET_RULES_MAX_COUNT;
	return (
		<div className="zine-clean-paper shrink-0 space-y-2 p-2.5">
			<div className="flex flex-wrap items-center justify-between gap-2">
				<div className="flex flex-wrap items-center gap-1.5">
					<span className="font-extrabold">交互规则（{draftRulesCount}）</span>
					{isDirty ? (
						<ZineStamp label="有未保存改动" tone="warning" />
					) : (
						<ZineStamp label="已保存" tone="success" />
					)}
				</div>

				<input
					type="text"
					value={searchQuery}
					onChange={(e) => onSearchChange(e.target.value)}
					placeholder="搜索规则名称、触发条件或气泡台词..."
					className="min-w-[160px] flex-1 rounded-lg border border-current/20 bg-transparent px-2.5 py-1 text-xs focus:outline-none"
				/>

				<div className="flex flex-wrap items-center gap-1.5">
					<input
						ref={importInputRef}
						type="file"
						accept=".json,application/json"
						onChange={(e) => {
							const file = e.target.files?.[0];
							e.target.value = "";
							if (file) {
								onImportJsonFile(file);
							}
						}}
						className="hidden"
						aria-label="导入规则 JSON"
					/>
					<ZineButton
						variant="default"
						size="sm"
						disabled={createDisabled}
						onClick={() => onCreateRule("blank")}
					>
						+ 新建
					</ZineButton>
					{isDirty && (
						<ZineButton
							variant="default"
							size="sm"
							disabled={saving || resetting}
							onClick={onResetDrafts}
						>
							放弃
						</ZineButton>
					)}
					<ZineButton
						variant="primary"
						size="sm"
						disabled={saving || resetting || externalBusy || !isDirty}
						onClick={onSaveAll}
					>
						{saving ? "保存中..." : isDirty ? "保存全部规则" : "已保存"}
					</ZineButton>
					{confirmResetDefaults ? (
						<>
							<ZineButton
								variant="danger"
								size="sm"
								disabled={saving || resetting || externalBusy}
								onClick={onResetToDefaults}
							>
								{resetting ? "恢复中..." : "确认恢复默认"}
							</ZineButton>
							<ZineButton
								variant="default"
								size="sm"
								disabled={resetting}
								onClick={() => onSetConfirmResetDefaults(false)}
							>
								取消
							</ZineButton>
						</>
					) : (
						<ZineButton
							variant="default"
							size="sm"
							disabled={saving || resetting || externalBusy}
							onClick={() => onSetConfirmResetDefaults(true)}
						>
							恢复默认规则
						</ZineButton>
					)}
					<ZineButton variant="default" size="sm" onClick={onExportJson}>
						导出
					</ZineButton>
					<ZineButton
						variant="default"
						size="sm"
						disabled={saving || resetting}
						onClick={() => importInputRef.current?.click()}
					>
						导入
					</ZineButton>
					<ZineButton variant="default" size="sm" disabled={loading} onClick={onRefreshClick}>
						{loading ? "刷新中..." : "刷新"}
					</ZineButton>
				</div>
			</div>

			{/* 6 Category Filter Pills + Quick Templates */}
			<div className="flex flex-wrap items-center justify-between gap-2">
				<div className="flex flex-wrap gap-1">
					{RULE_FILTER_OPTIONS.map((opt) => (
						<button
							key={opt.key}
							type="button"
							onClick={() => onCategoryChange(opt.key)}
							className={`rounded-md border px-2 py-0.5 text-[10px] font-bold transition ${
								categoryFilter === opt.key
									? "border-amber-500 bg-amber-500/20"
									: "border-current/20 opacity-75 hover:opacity-100"
							}`}
						>
							{opt.label} ({filterCounts[opt.key]})
						</button>
					))}
				</div>

				<div className="flex flex-wrap items-center gap-1">
					{(
						[
							{ kind: "item_drop", label: "+ 物品互动" },
							{ kind: "interactive", label: "+ 持续玩法" },
							{ kind: "meal", label: "+ 饭点" },
							{ kind: "dizzy", label: "+ 转晕" },
						] as const
					).map((preset) => (
						<button
							key={preset.kind}
							type="button"
							disabled={createDisabled}
							onClick={() => onCreateRule(preset.kind)}
							className="rounded-md border border-current/20 px-2 py-0.5 text-[10px] font-bold opacity-80 transition hover:border-amber-500 hover:opacity-100 disabled:cursor-not-allowed disabled:opacity-40"
						>
							{preset.label}
						</button>
					))}
				</div>
			</div>
		</div>
	);
}

export interface RuleListSidebarProps {
	draftRulesCount: number;
	allDraftRules?: readonly EditorRule[];
	filteredRules: readonly EditorRule[];
	selectedRuleUid: string | null;
	confirmDeleteUid: string | null;
	items: readonly PetItemView[];
	categories?: readonly PetItemCategorySpec[];
	ruleHealthMap: Map<string, string[]>;
	playingRuleId: string | null;
	playingStepIndex: number | null;
	playingStepTotal: number | null;
	onSelectUid: (uid: string) => void;
	onToggleEnabled: (uid: string, enabled: boolean) => void;
	onPlayRuleFromList: (uid: string, fallback: PetInteractionRule) => void;
	onStopRule: () => void;
	onDuplicateRule: (rule: EditorRule) => void;
	onSetConfirmDeleteUid: (uid: string | null) => void;
	onDeleteRule: (rule: EditorRule) => void;
}

export function RuleListSidebar({
	draftRulesCount,
	allDraftRules,
	filteredRules,
	selectedRuleUid,
	confirmDeleteUid,
	items,
	categories,
	ruleHealthMap,
	playingRuleId,
	playingStepIndex,
	playingStepTotal,
	onSelectUid,
	onToggleEnabled,
	onPlayRuleFromList,
	onStopRule,
	onDuplicateRule,
	onSetConfirmDeleteUid,
	onDeleteRule,
}: RuleListSidebarProps) {
	const idlePoolShares = useMemo(() => {
		const source = allDraftRules ?? filteredRules;
		return computeIdlePoolWeightShares(
			source.map((r) => ({
				id: r._uid,
				enabled: r.enabled,
				weight: r.weight,
				triggers: r.triggers,
			})),
		);
	}, [allDraftRules, filteredRules]);

	return (
		<div className="flex flex-col lg:col-span-5 xl:col-span-4 lg:min-h-0">
			{filteredRules.length === 0 ? (
				<div
					className="zine-clean-paper flex flex-1 items-center justify-center p-5 text-center text-[11px]"
					style={{ color: "var(--zine-paper-fg-2)" }}
				>
					{draftRulesCount === 0
						? "当前暂无互动规则。点击上方「+ 新建」或快捷模板即可编排桌宠小剧场。"
						: "当前筛选条件下没有匹配的规则。"}
				</div>
			) : (
				<div className="max-h-[420px] space-y-2 overflow-y-auto pr-1 lg:max-h-none lg:min-h-0 lg:flex-1">
					{filteredRules.map((rule) => {
						const isSelected = selectedRuleUid === rule._uid;
						const isPlaying = Boolean(playingRuleId && playingRuleId === rule.id.trim());
						const isConfirmingDelete = confirmDeleteUid === rule._uid;
						const missing = ruleHealthMap.get(rule._uid) ?? [];
						const hasInteractive = ruleHasInteractiveStep(rule);
						const hasMove =
							rule.steps.some((s) => s.kind === "move") ||
							rule.afterSteps.some((s) => s.kind === "move");
						const idlePoolShare = rule.enabled ? idlePoolShares.get(rule._uid) : undefined;
						const triggerSummary = formatRuleTriggersSummary(rule.triggers, items, categories);
						const stagesSummary = formatRuleStagesSummary(rule);

						return (
							<div
								key={rule._uid}
								className="zine-clean-paper space-y-1.5 p-2.5 transition"
								style={{
									borderWidth: "1.5px",
									borderColor: isSelected ? "var(--color-primary)" : undefined,
									background: isSelected
										? "color-mix(in srgb, var(--color-periwinkle-100), var(--theme-field-bg) 68%)"
										: undefined,
									opacity: rule.enabled ? 1 : 0.72,
								}}
							>
								<div className="flex items-start justify-between gap-2">
									<button
										type="button"
										onClick={() => onSelectUid(rule._uid)}
										className="min-w-0 flex-1 text-left"
									>
										<div className="flex flex-wrap items-center gap-1">
											<span className="truncate font-extrabold">{rule.name || "(未命名规则)"}</span>
											{hasInteractive && <ZineStamp label="持续玩法" tone="info" />}
											{hasMove && <ZineStamp label="桌面移动" tone="warning" />}
											{rule.triggers.length > 1 && (
												<ZineTicket label={`${rule.triggers.length} 个入口`} />
											)}
											{!rule.enabled && <ZineStamp label="已停用" tone="neutral" />}
											{isPlaying && playingStepIndex !== null && playingStepTotal !== null && (
												<ZineStamp
													label={`试播 ${playingStepIndex + 1}/${playingStepTotal}`}
													tone="success"
												/>
											)}
										</div>
										<div
											className="mt-0.5 truncate text-[11px]"
											style={{ color: "var(--zine-paper-fg-2)" }}
											title={triggerSummary}
										>
											{triggerSummary}
										</div>
									</button>

									<label className="inline-flex shrink-0 cursor-pointer items-center gap-1 text-[10px] font-bold">
										<input
											type="checkbox"
											checked={rule.enabled}
											onChange={(e) => onToggleEnabled(rule._uid, e.target.checked)}
										/>
										<span>启用</span>
									</label>
								</div>

								<div className="flex flex-wrap items-center justify-between gap-1.5 pt-0.5">
									<div className="flex flex-wrap items-center gap-1">
										<ZineTicket label={stagesSummary} />
										<ZineTicket label={`冷却 ${formatDurationCompact(rule.cooldownMs)}`} />
										{idlePoolShare && idlePoolShare.poolSize > 1 && (
											<span
												className="inline-flex items-center rounded-md border border-amber-500/45 bg-amber-400/20 px-1.5 py-0.5 text-[10px] font-bold text-amber-950"
												title={`相同发呆时长(${Math.round(idlePoolShare.intervalMs / 1000)}秒)的 ${idlePoolShare.poolSize} 条启用规则同池按权重随机抽签且防连抽`}
											>
												发呆{Math.round(idlePoolShare.intervalMs / 1000)}s同池 · 占比{" "}
												{idlePoolShare.sharePct}%
											</span>
										)}
										{missing.length > 0 && (
											<ZineStamp label={`缺 ${missing.length} 项`} tone="warning" />
										)}
									</div>

									<div className="flex flex-wrap items-center gap-1">
										{isPlaying ? (
											<button
												type="button"
												onClick={onStopRule}
												className="rounded-md bg-rose-600 px-2 py-0.5 text-[10px] font-bold text-white hover:bg-rose-700"
											>
												■ 停止
											</button>
										) : (
											<button
												type="button"
												onClick={() => {
													if (document.activeElement instanceof HTMLInputElement) {
														document.activeElement.blur();
													}
													onSelectUid(rule._uid);
													onPlayRuleFromList(rule._uid, stripEditorRule(rule));
												}}
												className="rounded-md border border-current/25 px-2 py-0.5 text-[10px] font-bold transition hover:border-amber-500 hover:bg-amber-400/20"
											>
												▶ 试触发
											</button>
										)}
										<button
											type="button"
											disabled={draftRulesCount >= PET_RULES_MAX_COUNT}
											onClick={() => onDuplicateRule(rule)}
											className="rounded-md border border-current/20 px-1.5 py-0.5 text-[10px] font-bold opacity-80 transition hover:opacity-100 disabled:opacity-40"
										>
											复制
										</button>
										{isConfirmingDelete ? (
											<>
												<button
													type="button"
													onClick={() => onDeleteRule(rule)}
													className="rounded-md bg-rose-600 px-1.5 py-0.5 text-[10px] font-bold text-white"
												>
													确认删
												</button>
												<button
													type="button"
													onClick={() => onSetConfirmDeleteUid(null)}
													className="rounded-md border border-current/20 px-1.5 py-0.5 text-[10px] font-bold"
												>
													取消
												</button>
											</>
										) : (
											<button
												type="button"
												onClick={() => onSetConfirmDeleteUid(rule._uid)}
												className="rounded-md border border-rose-500/40 px-1.5 py-0.5 text-[10px] font-bold text-rose-600 transition hover:bg-rose-500/10"
											>
												删除
											</button>
										)}
									</div>
								</div>
							</div>
						);
					})}
				</div>
			)}
		</div>
	);
}
