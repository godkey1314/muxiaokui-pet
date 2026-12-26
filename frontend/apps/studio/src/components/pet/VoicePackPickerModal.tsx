import {
	VOICE_PACK_FILTER_ALL,
	VOICE_PACK_FILTER_UNGROUPED,
	VoiceCueAuditionPlayer,
	type VoicePackSlotView,
	type VoicePackView,
	countVoicePackGroups,
	filterVoicePackSlotsByGroup,
	resolveVoicePackGroupsAndMembership,
} from "@muxiaokui/shared";
import { useEffect, useMemo, useRef, useState } from "react";
import { formatMediaDuration } from "../../utils/format";
import { type StudioPickerGroupTab, StudioPickerModal } from "../StudioPickerModal";
import { ZineButton, ZineStamp, ZineTicket } from "../ZineUI";
import { EmptyPreviewHint, MissingRefBanner } from "./PetPickerPrimitives";

const getVoiceSlotId = (sl: VoicePackSlotView) => sl.slot;

export interface VoicePackPickerModalProps {
	open: boolean;
	voicePack: VoicePackView | null;
	selectedSlot: string | null;
	onSelect: (slot: string | null) => void;
	onClose: () => void;
}

export function VoicePackPickerModal({
	open,
	voicePack,
	selectedSlot,
	onSelect,
	onClose,
}: VoicePackPickerModalProps) {
	const [activeGroupId, setActiveGroupId] = useState(VOICE_PACK_FILTER_ALL);
	const [searchQuery, setSearchQuery] = useState("");
	const [playingLineId, setPlayingLineId] = useState<string | null>(null);
	const [auditionError, setAuditionError] = useState<string | null>(null);
	const playerRef = useRef<VoiceCueAuditionPlayer | null>(null);

	useEffect(() => {
		if (!open) {
			playerRef.current?.stop();
			setPlayingLineId(null);
			setAuditionError(null);
			return;
		}
		setSearchQuery("");
		setActiveGroupId(VOICE_PACK_FILTER_ALL);
		const player = new VoiceCueAuditionPlayer({
			onStateChange: (playing, lineId) => setPlayingLineId(playing ? lineId : null),
			onError: (msg) => setAuditionError(msg),
		});
		playerRef.current = player;
		return () => {
			player.dispose();
			if (playerRef.current === player) playerRef.current = null;
		};
	}, [open]);

	const slots = voicePack?.slots ?? [];
	const grouping = useMemo(() => resolveVoicePackGroupsAndMembership(voicePack), [voicePack]);
	const counts = useMemo(
		() => countVoicePackGroups(grouping.groups, slots, grouping.slotGroupMap),
		[grouping, slots],
	);

	const groupLabelById = useMemo(
		() => new Map(grouping.groups.map((g) => [g.id, g.label])),
		[grouping.groups],
	);

	const groupTabs = useMemo<StudioPickerGroupTab[]>(() => {
		const tabs: StudioPickerGroupTab[] = [
			{ id: VOICE_PACK_FILTER_ALL, label: "全部", count: counts.total },
			...grouping.groups.map((g) => ({
				id: g.id,
				label: g.label,
				count: counts.byGroupId[g.id] ?? 0,
			})),
		];
		if (counts.ungrouped > 0) {
			tabs.push({ id: VOICE_PACK_FILTER_UNGROUPED, label: "未分组", count: counts.ungrouped });
		}
		return tabs;
	}, [grouping.groups, counts]);

	const filteredSlots = useMemo(() => {
		const inGroup = filterVoicePackSlotsByGroup(slots, grouping.slotGroupMap, activeGroupId);
		const q = searchQuery.trim().toLowerCase();
		return q
			? inGroup.filter(
					(sl) =>
						sl.slot.toLowerCase().includes(q) ||
						sl.label.toLowerCase().includes(q) ||
						sl.lines.some(
							(ln) => ln.text.toLowerCase().includes(q) || ln.bubbleText.toLowerCase().includes(q),
						),
				)
			: inGroup;
	}, [slots, grouping.slotGroupMap, activeGroupId, searchQuery]);
	const missingSelected = Boolean(selectedSlot && !slots.some((s) => s.slot === selectedSlot));

	function handleToggleAudition(lineId: string, audioUrl?: string) {
		setAuditionError(null);
		if (!audioUrl) {
			return;
		}
		if (playingLineId === lineId) {
			playerRef.current?.stop();
			return;
		}
		void playerRef.current?.play(audioUrl, lineId);
	}

	return (
		<StudioPickerModal<VoicePackSlotView>
			open={open}
			title="选择配音台词场景"
			subtitle="上方按分组筛选，左侧选场景，右侧可查看全部台词并逐条试听"
			mode="single"
			items={filteredSlots}
			getItemId={getVoiceSlotId}
			selectedId={selectedSlot}
			groups={groupTabs}
			activeGroupId={activeGroupId}
			onGroupChange={setActiveGroupId}
			searchQuery={searchQuery}
			onSearchChange={setSearchQuery}
			searchPlaceholder="搜索场景名或台词内容..."
			emptyText={slots.length === 0 ? "当前角色包尚未配置台词场景" : "当前分组下没有匹配的台词场景"}
			missingBanner={
				missingSelected && selectedSlot ? (
					<MissingRefBanner
						text={`原绑定的配音场景「${selectedSlot}」已不存在，可重新选择或点击下方「不选择 / 清除」。`}
					/>
				) : null
			}
			onPreviewIdChange={() => {
				playerRef.current?.stop();
			}}
			footerSummary={(draftIds) => {
				const chosen = draftIds[0] ? slots.find((s) => s.slot === draftIds[0]) : null;
				return chosen ? (
					<span>
						已选场景：<strong>{chosen.label || chosen.slot}</strong>（{chosen.lines.length} 条台词）
					</span>
				) : (
					"未选择配音（触发时不播预录配音）"
				);
			}}
			renderListItem={(sl) => {
				const readyCount = sl.lines.filter((l) => l.audioReady).length;
				const allReady = sl.lines.length > 0 && readyCount === sl.lines.length;
				const gids = grouping.slotGroupMap.get(sl.slot) ?? [];
				return (
					<div className="space-y-1">
						<div className="flex items-center justify-between gap-2">
							<span className="min-w-0 flex-1 truncate font-extrabold">{sl.label || sl.slot}</span>
							<span
								className="shrink-0 rounded px-1.5 py-0.5 font-mono text-[10px] font-bold"
								style={{
									background: allReady ? "var(--color-success-light)" : "var(--color-cream-200)",
									color: allReady ? "var(--color-success-text)" : "var(--zine-paper-fg-2)",
								}}
							>
								{readyCount}/{sl.lines.length}
							</span>
						</div>
						{sl.lines[0]?.text && (
							<div className="truncate text-[10px] opacity-70">{sl.lines[0].text}</div>
						)}
						{gids.length > 0 && (
							<div className="flex flex-wrap gap-1">
								{gids.map((gid) => (
									<span
										key={gid}
										className="rounded px-1.5 py-0.5 text-[9px] font-bold"
										style={{
											background: "var(--color-cream-200)",
											color: "var(--zine-paper-fg-2)",
										}}
									>
										{groupLabelById.get(gid) ?? gid}
									</span>
								))}
							</div>
						)}
					</div>
				);
			}}
			renderPreview={(sl) => {
				if (!sl) {
					return <EmptyPreviewHint text="请在左侧选择一个配音场景查看全部台词与试听" />;
				}
				const readyCount = sl.lines.filter((l) => l.audioReady).length;
				const gids = grouping.slotGroupMap.get(sl.slot) ?? [];
				return (
					<div className="flex flex-1 flex-col gap-2.5">
						<div className="zine-dashed-bottom space-y-1.5 pb-2">
							<div className="flex flex-wrap items-center justify-between gap-2">
								<span className="text-sm font-extrabold">{sl.label || sl.slot}</span>
								<div className="flex flex-wrap items-center gap-1">
									<ZineTicket label={`已配音 ${readyCount}/${sl.lines.length}`} />
									<ZineTicket label={sl.slot} />
								</div>
							</div>
							{gids.length > 0 && (
								<div className="flex flex-wrap items-center gap-1">
									{gids.map((gid) => (
										<ZineStamp key={gid} label={groupLabelById.get(gid) ?? gid} tone="info" />
									))}
								</div>
							)}
						</div>

						{auditionError && (
							<div
								className="rounded-lg px-2.5 py-1.5 text-[11px] font-bold"
								style={{
									background: "var(--color-danger-light)",
									color: "var(--color-danger-text)",
								}}
							>
								{auditionError}
							</div>
						)}

						{sl.lines.length === 0 ? (
							<div className="text-[11px] opacity-70">该场景下暂无台词条目。</div>
						) : (
							<div className="space-y-2">
								{sl.lines.map((ln, idx) => {
									const isPlaying = playingLineId === ln.id;
									return (
										<div
											key={ln.id}
											className="space-y-1 rounded-xl border border-current/15 bg-white/80 p-2.5"
										>
											<div className="flex flex-wrap items-center justify-between gap-2">
												<div className="flex flex-wrap items-center gap-1.5">
													<span className="font-mono text-[10px] font-bold opacity-70">
														#{idx + 1}
													</span>
													{ln.speakerSlot && <ZineTicket label={ln.speakerSlot} />}
													{ln.audioReady && ln.durationSec != null && ln.durationSec > 0 && (
														<span className="font-mono text-[10px] opacity-70">
															{formatMediaDuration(ln.durationSec)}
														</span>
													)}
												</div>
												<ZineButton
													variant={isPlaying ? "danger" : ln.audioReady ? "primary" : "default"}
													size="sm"
													disabled={!ln.audioReady || !ln.audioUrl}
													onClick={() => handleToggleAudition(ln.id, ln.audioUrl)}
												>
													{!ln.audioReady ? "未配音" : isPlaying ? "停止 ■" : "试听 ▶"}
												</ZineButton>
											</div>
											<div className="text-xs font-semibold leading-relaxed">{ln.text}</div>
											{ln.bubbleText && ln.bubbleText !== ln.text && (
												<div className="text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
													气泡：{ln.bubbleText}
												</div>
											)}
										</div>
									);
								})}
							</div>
						)}
					</div>
				);
			}}
			onConfirmSingle={onSelect}
			onClose={onClose}
		/>
	);
}
