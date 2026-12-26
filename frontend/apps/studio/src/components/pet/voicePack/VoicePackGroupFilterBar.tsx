import {
	VOICE_PACK_FILTER_ALL,
	VOICE_PACK_FILTER_UNGROUPED,
	VOICE_PACK_GROUP_LABEL_MAX_RUNES,
	VOICE_PACK_MAX_GROUPS,
	type VoicePackGroup,
	type countVoicePackGroups,
} from "@muxiaokui/shared";
import { useState } from "react";
import { ZineButton } from "../../ZineUI";
import type { ResolvedVoiceGrouping } from "./voicePackDraftHelpers";

export interface VoicePackGroupFilterGrouping {
	resolved: ResolvedVoiceGrouping;
	counts: ReturnType<typeof countVoicePackGroups>;
	effectiveFilter: string;
	activeCustomGroup: VoicePackGroup | null;
}

export interface VoicePackGroupFilterActions {
	onNewGroupOpenChange: (open: boolean) => void;
	onFilterChange: (filter: string) => void;
	onCreateGroup: (label: string) => boolean;
	onRenameGroup: (groupId: string, label: string) => boolean;
	onDeleteGroup: (groupId: string) => void;
}

export interface VoicePackGroupFilterBarProps {
	resetKey: string;
	transientResetNonce: number;
	readonly: boolean;
	grouping: VoicePackGroupFilterGrouping;
	newGroupOpen: boolean;
	actions: VoicePackGroupFilterActions;
}

export function VoicePackGroupFilterBar({
	resetKey,
	transientResetNonce,
	readonly,
	grouping,
	newGroupOpen,
	actions,
}: VoicePackGroupFilterBarProps) {
	const [newGroupLabel, setNewGroupLabel] = useState("");
	const [renamingGroupId, setRenamingGroupId] = useState<string | null>(null);
	const [renameGroupDraft, setRenameGroupDraft] = useState("");
	const [confirmDeleteGroupId, setConfirmDeleteGroupId] = useState<string | null>(null);

	const combinedResetKey = `${resetKey}:${grouping.effectiveFilter}:${transientResetNonce}`;
	const [prevCombinedResetKey, setPrevCombinedResetKey] = useState(combinedResetKey);
	if (combinedResetKey !== prevCombinedResetKey) {
		setPrevCombinedResetKey(combinedResetKey);
		setNewGroupLabel("");
		setRenameGroupDraft("");
		setRenamingGroupId(null);
		setConfirmDeleteGroupId(null);
	}

	const [prevNewGroupOpen, setPrevNewGroupOpen] = useState(newGroupOpen);
	if (newGroupOpen !== prevNewGroupOpen) {
		setPrevNewGroupOpen(newGroupOpen);
		if (newGroupOpen) {
			setRenamingGroupId(null);
			setRenameGroupDraft("");
			setConfirmDeleteGroupId(null);
		} else {
			setNewGroupLabel("");
		}
	}

	const { resolved, counts, effectiveFilter, activeCustomGroup } = grouping;

	function handleSelectFilter(filter: string) {
		actions.onFilterChange(filter);
		actions.onNewGroupOpenChange(false);
		setNewGroupLabel("");
		setRenamingGroupId(null);
		setRenameGroupDraft("");
		setConfirmDeleteGroupId(null);
	}

	function handleSubmitCreateGroup(e: React.FormEvent<HTMLFormElement>) {
		e.preventDefault();
		if (actions.onCreateGroup(newGroupLabel)) {
			setNewGroupLabel("");
			actions.onNewGroupOpenChange(false);
			setRenamingGroupId(null);
			setRenameGroupDraft("");
			setConfirmDeleteGroupId(null);
		}
	}

	return (
		<div className="zine-dashed-top space-y-2 pt-2">
			<div className="flex flex-wrap items-center justify-between gap-2">
				<div className="flex flex-wrap items-center gap-1.5">
					<span className="text-[11px] font-extrabold opacity-75">分组</span>
					<button
						type="button"
						onClick={() => handleSelectFilter(VOICE_PACK_FILTER_ALL)}
						className={`rounded-md border px-2 py-0.5 text-[11px] font-bold transition ${
							effectiveFilter === VOICE_PACK_FILTER_ALL
								? "border-amber-500 bg-amber-500/20"
								: "border-current/20 opacity-80 hover:opacity-100"
						}`}
					>
						全部 ({counts.total})
					</button>
					{resolved.groups.map((grp) => {
						const active = effectiveFilter === grp.id;
						return (
							<button
								key={grp.id}
								type="button"
								onClick={() => handleSelectFilter(grp.id)}
								className={`rounded-md border px-2 py-0.5 text-[11px] font-bold transition ${
									active
										? "border-amber-500 bg-amber-500/20"
										: "border-current/20 opacity-80 hover:opacity-100"
								}`}
							>
								{grp.label} ({counts.byGroupId[grp.id] ?? 0})
							</button>
						);
					})}
					{(counts.ungrouped > 0 || effectiveFilter === VOICE_PACK_FILTER_UNGROUPED) && (
						<button
							type="button"
							onClick={() => handleSelectFilter(VOICE_PACK_FILTER_UNGROUPED)}
							className={`rounded-md border px-2 py-0.5 text-[11px] font-bold transition ${
								effectiveFilter === VOICE_PACK_FILTER_UNGROUPED
									? "border-amber-500 bg-amber-500/20"
									: "border-current/20 opacity-80 hover:opacity-100"
							}`}
						>
							未分组 ({counts.ungrouped})
						</button>
					)}
					{!readonly && (
						<button
							type="button"
							disabled={resolved.groups.length >= VOICE_PACK_MAX_GROUPS}
							onClick={() => {
								if (newGroupOpen) {
									setNewGroupLabel("");
								}
								actions.onNewGroupOpenChange(!newGroupOpen);
								setRenamingGroupId(null);
								setRenameGroupDraft("");
								setConfirmDeleteGroupId(null);
							}}
							className="rounded-md border border-dashed border-current/35 px-2 py-0.5 text-[11px] font-bold opacity-85 transition hover:border-amber-500 hover:bg-amber-500/15 hover:opacity-100 disabled:opacity-40"
						>
							{newGroupOpen ? "收起" : "+ 新建分组"}
						</button>
					)}
				</div>

				{!readonly && activeCustomGroup && (
					<div className="flex flex-wrap items-center gap-1.5">
						{renamingGroupId === activeCustomGroup.id ? (
							<form
								onSubmit={(ev) => {
									ev.preventDefault();
									if (actions.onRenameGroup(activeCustomGroup.id, renameGroupDraft)) {
										setRenamingGroupId(null);
										setRenameGroupDraft("");
									}
								}}
								className="flex items-center gap-1"
							>
								<input
									type="text"
									value={renameGroupDraft}
									maxLength={VOICE_PACK_GROUP_LABEL_MAX_RUNES}
									onChange={(e) => setRenameGroupDraft(e.target.value)}
									placeholder="输入新分组名"
									className="w-32 rounded border border-current/25 bg-transparent px-2 py-0.5 text-[11px] focus:outline-none"
								/>
								<ZineButton variant="primary" size="sm" type="submit">
									确定
								</ZineButton>
								<ZineButton
									variant="default"
									size="sm"
									onClick={() => {
										setRenamingGroupId(null);
										setRenameGroupDraft("");
									}}
								>
									取消
								</ZineButton>
							</form>
						) : confirmDeleteGroupId === activeCustomGroup.id ? (
							<div className="flex items-center gap-1">
								<span className="text-[10px] font-bold text-rose-700">
									仅删分组，保留台词与配音：
								</span>
								<ZineButton
									variant="danger"
									size="sm"
									onClick={() => {
										actions.onDeleteGroup(activeCustomGroup.id);
										setConfirmDeleteGroupId(null);
										setRenamingGroupId(null);
										setRenameGroupDraft("");
									}}
								>
									确认删组
								</ZineButton>
								<ZineButton
									variant="default"
									size="sm"
									onClick={() => setConfirmDeleteGroupId(null)}
								>
									取消
								</ZineButton>
							</div>
						) : (
							<>
								<button
									type="button"
									onClick={() => {
										if (newGroupOpen) {
											setNewGroupLabel("");
											actions.onNewGroupOpenChange(false);
										}
										setRenamingGroupId(activeCustomGroup.id);
										setRenameGroupDraft(activeCustomGroup.label);
										setConfirmDeleteGroupId(null);
									}}
									className="rounded border border-current/20 px-2 py-0.5 text-[10px] font-bold opacity-80 hover:border-amber-500 hover:opacity-100"
								>
									改名
								</button>
								<button
									type="button"
									onClick={() => {
										if (newGroupOpen) {
											setNewGroupLabel("");
											actions.onNewGroupOpenChange(false);
										}
										setConfirmDeleteGroupId(activeCustomGroup.id);
										setRenamingGroupId(null);
										setRenameGroupDraft("");
									}}
									className="rounded border border-rose-500/40 px-2 py-0.5 text-[10px] font-bold text-rose-600 hover:bg-rose-500/10"
								>
									删组
								</button>
							</>
						)}
					</div>
				)}
			</div>

			{!readonly && newGroupOpen && (
				<form
					onSubmit={handleSubmitCreateGroup}
					className="flex flex-wrap items-center gap-2 rounded-lg border border-dashed border-current/25 px-2.5 py-2"
				>
					<input
						type="text"
						required
						maxLength={VOICE_PACK_GROUP_LABEL_MAX_RUNES}
						value={newGroupLabel}
						onChange={(e) => setNewGroupLabel(e.target.value)}
						placeholder="新分组名称（例如：小游戏陪玩 / 节日问候）"
						className="min-w-[200px] flex-1 rounded-lg border border-current/20 bg-transparent px-2.5 py-1 text-xs focus:outline-none"
					/>
					<ZineButton
						variant="default"
						size="sm"
						onClick={() => {
							setNewGroupLabel("");
							actions.onNewGroupOpenChange(false);
						}}
					>
						取消
					</ZineButton>
					<ZineButton variant="primary" size="sm" type="submit">
						创建分组
					</ZineButton>
				</form>
			)}
		</div>
	);
}
