import {
	VOICE_PACK_FILTER_ALL,
	VOICE_PACK_FILTER_UNGROUPED,
	VOICE_PACK_MAX_GROUPS_PER_SLOT,
} from "@muxiaokui/shared";
import { useState } from "react";
import { ZineButton } from "../../ZineUI";
import type {
	QuickVoiceSlotTemplate,
	ResolvedVoiceGrouping,
	VoiceDraftSlot,
	VoiceLineAudioMeta,
} from "./voicePackDraftHelpers";

export interface VoiceSlotDirectorySidebarProps {
	packResetKey: string;
	isReadonly: boolean;
	totalSlotsCount: number;
	filteredSlots: readonly VoiceDraftSlot[];
	selectedSlotKey: string | null;
	slotSearch: string;
	effectiveGroupFilter: string;
	resolvedGrouping: ResolvedVoiceGrouping;
	lineAudioMap: ReadonlyMap<string, VoiceLineAudioMeta>;
	unaddedTemplates: readonly QuickVoiceSlotTemplate[];
	onSlotSearchChange: (q: string) => void;
	onSelectSlot: (slotKey: string) => void;
	onCreateCustomSlot: (label: string, groupIds: readonly string[]) => boolean;
	onAddTemplateSlot: (tpl: QuickVoiceSlotTemplate) => void;
	emitFeedback: (fb: { ok: boolean; text: string }) => void;
}

export function VoiceSlotDirectorySidebar({
	packResetKey,
	isReadonly,
	totalSlotsCount,
	filteredSlots,
	selectedSlotKey,
	slotSearch,
	effectiveGroupFilter,
	resolvedGrouping,
	lineAudioMap,
	unaddedTemplates,
	onSlotSearchChange,
	onSelectSlot,
	onCreateCustomSlot,
	onAddTemplateSlot,
	emitFeedback,
}: VoiceSlotDirectorySidebarProps) {
	const [customSlotOpen, setCustomSlotOpen] = useState(false);
	const [newSlotLabel, setNewSlotLabel] = useState("");
	const [newSlotGroupIds, setNewSlotGroupIds] = useState<string[]>([]);
	const [prevPackKey, setPrevPackKey] = useState(packResetKey);
	if (packResetKey !== prevPackKey) {
		setPrevPackKey(packResetKey);
		setCustomSlotOpen(false);
		setNewSlotLabel("");
		setNewSlotGroupIds([]);
	}

	function handleToggleOpenCustomSlot() {
		const next = !customSlotOpen;
		setCustomSlotOpen(next);
		if (next) {
			const defaultIds =
				effectiveGroupFilter !== VOICE_PACK_FILTER_ALL &&
				effectiveGroupFilter !== VOICE_PACK_FILTER_UNGROUPED &&
				resolvedGrouping.groups.some((g) => g.id === effectiveGroupFilter)
					? [effectiveGroupFilter]
					: [];
			setNewSlotGroupIds(defaultIds);
		}
	}

	function handleSubmitCustomSlot(e: React.FormEvent<HTMLFormElement>) {
		e.preventDefault();
		if (onCreateCustomSlot(newSlotLabel, newSlotGroupIds)) {
			setNewSlotLabel("");
			setNewSlotGroupIds([]);
			setCustomSlotOpen(false);
		}
	}

	return (
		<div className="zine-clean-paper flex min-w-0 flex-col gap-2 p-2.5 lg:min-h-0 lg:col-span-4 xl:col-span-3">
			<div className="flex shrink-0 items-center gap-1.5">
				<input
					type="text"
					value={slotSearch}
					onChange={(e) => onSlotSearchChange(e.target.value)}
					placeholder="搜索场景或台词..."
					className="min-w-0 flex-1 rounded-lg border border-current/20 bg-transparent px-2.5 py-1 text-xs focus:outline-none"
				/>
				{!isReadonly && (
					<ZineButton
						variant={customSlotOpen ? "primary" : "default"}
						size="sm"
						onClick={handleToggleOpenCustomSlot}
					>
						{customSlotOpen ? "收起" : "+ 新场景"}
					</ZineButton>
				)}
			</div>

			{!isReadonly && customSlotOpen && (
				<form
					onSubmit={handleSubmitCustomSlot}
					className="shrink-0 space-y-1.5 rounded-lg border border-dashed border-current/25 p-2"
				>
					<input
						type="text"
						required
						value={newSlotLabel}
						onChange={(e) => setNewSlotLabel(e.target.value)}
						placeholder="场景名称（如：早安问候）"
						className="w-full rounded-lg border border-current/20 bg-transparent px-2 py-1 text-xs focus:outline-none"
					/>
					{resolvedGrouping.groups.length > 0 && (
						<div className="space-y-1">
							<div className="text-[10px] font-bold opacity-75">挂载到分组（可多选）：</div>
							<div className="flex flex-wrap gap-1">
								{resolvedGrouping.groups.map((grp) => {
									const checked = newSlotGroupIds.includes(grp.id);
									return (
										<button
											key={grp.id}
											type="button"
											onClick={() => {
												if (checked) {
													setNewSlotGroupIds((prev) => prev.filter((id) => id !== grp.id));
													return;
												}
												if (newSlotGroupIds.length >= VOICE_PACK_MAX_GROUPS_PER_SLOT) {
													emitFeedback({
														ok: false,
														text: `单个场景最多同时挂载 ${VOICE_PACK_MAX_GROUPS_PER_SLOT} 个分组`,
													});
													return;
												}
												setNewSlotGroupIds((prev) => [...prev, grp.id]);
											}}
											className={`rounded border px-1.5 py-0.5 text-[10px] font-bold transition ${
												checked
													? "border-amber-500 bg-amber-400/25"
													: "border-current/20 opacity-75 hover:opacity-100"
											}`}
										>
											{checked ? "✓ " : "+ "}
											{grp.label}
										</button>
									);
								})}
							</div>
						</div>
					)}
					<div className="flex justify-end gap-1.5">
						<ZineButton variant="default" size="sm" onClick={() => setCustomSlotOpen(false)}>
							取消
						</ZineButton>
						<ZineButton variant="primary" size="sm" type="submit">
							添加
						</ZineButton>
					</div>
				</form>
			)}

			{filteredSlots.length === 0 ? (
				<div
					className="flex flex-1 items-center justify-center p-4 text-center text-[11px]"
					style={{ color: "var(--zine-paper-fg-2)" }}
				>
					{totalSlotsCount === 0
						? isReadonly
							? "当前只读角色包尚未配置台词场景。"
							: "暂无场景，点上方「+ 新场景」或下方模板添加。"
						: "没有匹配的场景或台词。"}
				</div>
			) : (
				<div className="max-h-[300px] space-y-1 overflow-y-auto pr-0.5 lg:min-h-0 lg:max-h-none lg:flex-1">
					{filteredSlots.map((slot) => {
						const isSelected = selectedSlotKey === slot.slot;
						const readyInSlot = slot.lines.filter(
							(ln) => lineAudioMap.get(ln.id)?.audioReady,
						).length;
						const allReady = slot.lines.length > 0 && readyInSlot === slot.lines.length;
						return (
							<button
								key={slot.slot}
								type="button"
								onClick={() => onSelectSlot(slot.slot)}
								className="flex w-full items-center justify-between gap-2 rounded-lg border px-2.5 py-2 text-left transition"
								style={{
									borderColor: isSelected
										? "var(--color-primary)"
										: "color-mix(in srgb, var(--zine-ink-border), transparent 78%)",
									background: isSelected
										? "color-mix(in srgb, var(--color-periwinkle-100), var(--theme-field-bg) 52%)"
										: "transparent",
								}}
							>
								<span className="min-w-0 flex-1 truncate font-extrabold">
									{slot.label || slot.slot}
								</span>
								<span
									className="shrink-0 rounded-md border px-1.5 py-0.5 font-mono text-[10px] font-bold"
									style={{
										background: allReady ? "var(--color-success-light)" : "var(--color-cream-200)",
										color: allReady ? "var(--color-success-text)" : "var(--zine-paper-fg-2)",
										borderColor: allReady ? "var(--color-success)" : "transparent",
									}}
								>
									{readyInSlot}/{slot.lines.length}
								</span>
							</button>
						);
					})}
				</div>
			)}

			{!isReadonly && unaddedTemplates.length > 0 && (
				<div className="zine-dashed-top shrink-0 space-y-1.5 pt-2">
					<div className="text-[10px] font-bold opacity-75">快捷添加常用场景：</div>
					<div className="flex flex-wrap gap-1">
						{unaddedTemplates.map((tpl) => (
							<button
								key={tpl.slot}
								type="button"
								onClick={() => onAddTemplateSlot(tpl)}
								className="rounded-md border border-current/25 px-2 py-0.5 text-[10px] font-bold transition hover:border-amber-500 hover:bg-amber-500/15"
							>
								+ {tpl.label}
							</button>
						))}
					</div>
				</div>
			)}
		</div>
	);
}
