import {
	StudioApiClient,
	VOICE_PACK_FILTER_ALL,
	VOICE_PACK_FILTER_UNGROUPED,
	type VoicePackGroup,
	countVoicePackGroups,
	resolveVoicePackGroupsAndMembership,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useConfirm } from "../StudioConfirmDialog";
import type { StudioTtsEngineState } from "./useStudioTtsEngine";
import { VoicePackGroupFilterBar } from "./voicePack/VoicePackGroupFilterBar";
import { VoicePackTopBar } from "./voicePack/VoicePackTopBar";
import { VoiceSlotDirectorySidebar } from "./voicePack/VoiceSlotDirectorySidebar";
import { VoiceSlotLinesEditor } from "./voicePack/VoiceSlotLinesEditor";
import { useVoicePackAudioAndSync } from "./voicePack/useVoicePackAudioAndSync";
import { useVoicePackDraftMutations } from "./voicePack/useVoicePackDraftMutations";
import {
	QUICK_VOICE_SLOT_TEMPLATES,
	type VoiceDraftSlot,
	buildLineAudioMap,
	collectAllVoiceLineIds,
	computeVoicePackStats,
	filterAndSearchVoiceSlots,
	serializeVoiceDraft,
} from "./voicePack/voicePackDraftHelpers";

export interface VoicePackWorkshopPanelProps {
	api?: StudioApiClient;
	selectedPackId: string;
	engine: StudioTtsEngineState;
	onDirtyChange?: (dirty: boolean) => void;
	onFeedback?: (fb: { ok: boolean; text: string }) => void;
}

export function VoicePackWorkshopPanel({
	api: injectedApi,
	selectedPackId,
	engine,
	onDirtyChange,
	onFeedback,
}: VoicePackWorkshopPanelProps) {
	const api = useMemo(() => injectedApi ?? new StudioApiClient(), [injectedApi]);
	const confirm = useConfirm();

	const [draftGroups, setDraftGroups] = useState<VoicePackGroup[] | null>(null);
	const [draftSlots, setDraftSlots] = useState<VoiceDraftSlot[]>([]);
	const [activeGroupFilter, setActiveGroupFilter] = useState(VOICE_PACK_FILTER_ALL);
	const [selectedSlotKey, setSelectedSlotKey] = useState("");
	const [slotSearch, setSlotSearch] = useState("");
	const [newGroupOpen, setNewGroupOpen] = useState(false);
	const [transientResetNonce, setTransientResetNonce] = useState(0);
	const [prevPackId, setPrevPackId] = useState(selectedPackId);
	if (prevPackId !== selectedPackId) {
		setPrevPackId(selectedPackId);
		setNewGroupOpen(false);
	}
	const [localNotice, setLocalNotice] = useState<{ ok: boolean; text: string } | null>(null);

	const onFeedbackRef = useRef(onFeedback);
	onFeedbackRef.current = onFeedback;
	const onDirtyChangeRef = useRef(onDirtyChange);
	onDirtyChangeRef.current = onDirtyChange;

	const emitFeedback = useCallback((fb: { ok: boolean; text: string }) => {
		setLocalNotice(fb);
		onFeedbackRef.current?.(fb);
	}, []);

	const draftSerialized = useMemo(
		() => serializeVoiceDraft(draftGroups, draftSlots),
		[draftGroups, draftSlots],
	);

	const syncBridge = useMemo(
		() => ({
			replaceDraft: (groups: VoicePackGroup[] | null, slots: VoiceDraftSlot[]) => {
				setDraftGroups(groups);
				setDraftSlots(slots);
			},
			reconcileGroupFilter: (validGroupIds: ReadonlySet<string>) => {
				setActiveGroupFilter((prev) =>
					prev === VOICE_PACK_FILTER_ALL ||
					prev === VOICE_PACK_FILTER_UNGROUPED ||
					validGroupIds.has(prev)
						? prev
						: VOICE_PACK_FILTER_ALL,
				);
			},
			reconcileSelectedSlot: (availableSlotKeys: readonly string[]) => {
				setSelectedSlotKey((prev) =>
					prev && availableSlotKeys.includes(prev) ? prev : (availableSlotKeys[0] ?? ""),
				);
			},
			resetPackFilters: () => {
				setSlotSearch("");
				setActiveGroupFilter(VOICE_PACK_FILTER_ALL);
			},
		}),
		[],
	);

	const canSynthesize = engine.canSynthesize;
	const synthBlockedHint = canSynthesize ? undefined : engine.synthBlockedReason;

	const sync = useVoicePackAudioAndSync({
		api,
		selectedPackId,
		canSynthesize,
		draftState: {
			groups: draftGroups,
			slots: draftSlots,
			serialized: draftSerialized,
		},
		syncBridge,
		callbacks: {
			confirm,
			emitFeedback,
			onResetTransientUi: () => {
				setNewGroupOpen(false);
				setTransientResetNonce((n) => n + 1);
			},
		},
	});

	useEffect(() => {
		onDirtyChangeRef.current?.(sync.isDirty);
	}, [sync.isDirty]);

	useEffect(() => {
		return () => {
			onDirtyChangeRef.current?.(false);
		};
	}, []);

	const lineAudioMap = useMemo(() => buildLineAudioMap(sync.voicePack), [sync.voicePack]);
	const allLineIds = useMemo(() => collectAllVoiceLineIds(draftSlots), [draftSlots]);
	const stats = useMemo(
		() => computeVoicePackStats(draftSlots, lineAudioMap),
		[draftSlots, lineAudioMap],
	);

	const resolvedGrouping = useMemo(
		() => resolveVoicePackGroupsAndMembership({ groups: draftGroups, slots: draftSlots }),
		[draftGroups, draftSlots],
	);
	const groupCounts = useMemo(
		() => countVoicePackGroups(resolvedGrouping.groups, draftSlots, resolvedGrouping.slotGroupMap),
		[resolvedGrouping, draftSlots],
	);

	const effectiveReadonly = sync.isReadonly || sync.loading || !sync.isPackAligned;

	const mutations = useVoicePackDraftMutations({
		isReadonly: effectiveReadonly,
		draftState: {
			groups: draftGroups,
			slots: draftSlots,
			resolvedGrouping,
			allLineIds,
			defaultSpeaker: engine.speakers[0] ?? "",
		},
		selection: {
			activeGroupFilter,
			selectedSlotKey,
		},
		draftSetters: {
			setDraftGroups,
			setDraftSlots,
			setActiveGroupFilter,
			setSelectedSlotKey,
			setSlotSearch,
		},
		audition: {
			activeLineId: sync.activeAuditionLineId,
			stop: sync.stopAudition,
		},
		emitFeedback,
	});

	const effectiveGroupFilter = useMemo(() => {
		if (
			activeGroupFilter === VOICE_PACK_FILTER_ALL ||
			activeGroupFilter === VOICE_PACK_FILTER_UNGROUPED
		) {
			return activeGroupFilter;
		}
		return resolvedGrouping.groups.some((g) => g.id === activeGroupFilter)
			? activeGroupFilter
			: VOICE_PACK_FILTER_ALL;
	}, [activeGroupFilter, resolvedGrouping.groups]);

	const filteredSlots = useMemo(
		() =>
			filterAndSearchVoiceSlots(
				draftSlots,
				resolvedGrouping.slotGroupMap,
				effectiveGroupFilter,
				slotSearch,
			),
		[draftSlots, resolvedGrouping.slotGroupMap, effectiveGroupFilter, slotSearch],
	);

	const activeCustomGroup = useMemo(
		() => resolvedGrouping.groups.find((g) => g.id === effectiveGroupFilter) ?? null,
		[resolvedGrouping.groups, effectiveGroupFilter],
	);

	const selectedSlot = useMemo(
		() => filteredSlots.find((s) => s.slot === selectedSlotKey) ?? filteredSlots[0] ?? null,
		[filteredSlots, selectedSlotKey],
	);

	const unaddedTemplates = useMemo(
		() =>
			QUICK_VOICE_SLOT_TEMPLATES.filter(
				(tpl) => !draftSlots.some((s) => s.slot.toLowerCase() === tpl.slot.toLowerCase()),
			),
		[draftSlots],
	);

	return (
		<div className="flex min-w-0 flex-1 flex-col gap-3 text-xs lg:min-h-0">
			<input
				ref={sync.audioInputRef}
				name="voicePackLineAudio"
				type="file"
				accept=".wav,.mp3,.ogg,audio/wav,audio/mpeg,audio/ogg"
				onChange={(e) => {
					const file = e.target.files?.[0];
					e.target.value = "";
					if (file) {
						void sync.handleAudioFileSelected(file);
					}
				}}
				className="hidden"
				aria-label="上传覆盖台词音频文件"
			/>

			{localNotice && onFeedback == null && (
				<div
					className="flex shrink-0 items-center justify-between gap-2 rounded-xl px-3 py-2 text-[11px] font-bold"
					style={{
						background: localNotice.ok ? "var(--color-success-light)" : "var(--color-danger-light)",
						color: localNotice.ok ? "var(--color-success-text)" : "var(--color-danger-text)",
						border: `1px solid ${localNotice.ok ? "var(--color-success)" : "var(--color-danger)"}`,
					}}
				>
					<span>{localNotice.text}</span>
					<button
						type="button"
						onClick={() => setLocalNotice(null)}
						className="rounded px-1.5 py-0.5 text-[10px] opacity-80 hover:opacity-100"
					>
						关闭
					</button>
				</div>
			)}

			<div className="zine-clean-paper shrink-0 space-y-2 p-2.5">
				<VoicePackTopBar
					pack={{
						voicePack: sync.voicePack,
						draftSlots,
						stats,
					}}
					status={{
						selectedModelName: engine.selectedModel ? engine.selectedModel.name : null,
						loading: sync.loading,
						isPackAligned: sync.isPackAligned,
						saving: sync.saving,
						isReadonly: sync.isReadonly,
						isDirty: sync.isDirty,
						anyWriteBusy: sync.anyWriteBusy,
						canSynthesize,
						synthBlockedHint,
						synthBusyId: sync.synthBusyId,
						synthSummary: sync.synthSummary,
					}}
					actions={{
						onRefresh: sync.handleRefreshVoicePack,
						onDiscard: sync.handleDiscardChanges,
						onSaveAll: () => void sync.handleSaveAll(),
						onBatchSynthesize: () => void sync.handleBatchSynthesize(),
					}}
				/>
				<VoicePackGroupFilterBar
					resetKey={selectedPackId}
					transientResetNonce={transientResetNonce}
					readonly={effectiveReadonly}
					grouping={{
						resolved: resolvedGrouping,
						counts: groupCounts,
						effectiveFilter: effectiveGroupFilter,
						activeCustomGroup,
					}}
					newGroupOpen={newGroupOpen}
					actions={{
						onNewGroupOpenChange: setNewGroupOpen,
						onFilterChange: setActiveGroupFilter,
						onCreateGroup: mutations.createGroup,
						onRenameGroup: mutations.renameGroup,
						onDeleteGroup: mutations.deleteGroup,
					}}
				/>
			</div>

			{sync.loading ? (
				<div
					className="zine-clean-paper flex flex-1 items-center justify-center p-5 text-center text-[11px]"
					style={{ color: "var(--zine-paper-fg-2)" }}
				>
					正在加载台词与语音包...
				</div>
			) : (
				<div className="grid flex-1 gap-3 lg:min-h-0 lg:grid-cols-12">
					<VoiceSlotDirectorySidebar
						packResetKey={selectedPackId}
						isReadonly={effectiveReadonly}
						totalSlotsCount={draftSlots.length}
						filteredSlots={filteredSlots}
						selectedSlotKey={selectedSlot?.slot ?? null}
						slotSearch={slotSearch}
						effectiveGroupFilter={effectiveGroupFilter}
						resolvedGrouping={resolvedGrouping}
						lineAudioMap={lineAudioMap}
						unaddedTemplates={unaddedTemplates}
						onSlotSearchChange={setSlotSearch}
						onSelectSlot={setSelectedSlotKey}
						onCreateCustomSlot={mutations.createCustomSlot}
						onAddTemplateSlot={mutations.addTemplateSlot}
						emitFeedback={emitFeedback}
					/>

					<VoiceSlotLinesEditor
						selectedSlot={selectedSlot}
						transientResetNonce={transientResetNonce}
						permissions={{
							isReadonly: effectiveReadonly,
							anyWriteBusy: sync.anyWriteBusy,
							canSynthesize,
							synthBlockedHint,
						}}
						busyIds={{
							synthBusyId: sync.synthBusyId,
							uploadingLineId: sync.uploadingLineId,
							deletingAudioId: sync.deletingAudioId,
							activeAuditionLineId: sync.activeAuditionLineId,
						}}
						catalog={{
							selectableSpeakers: engine.speakers,
							resolvedGrouping,
							lineAudioMap,
						}}
						slotActions={{
							onUpdateLabel: mutations.updateSlotLabel,
							onRemoveSlot: mutations.removeSlot,
							onToggleGroup: mutations.toggleSlotGroup,
							onOpenNewGroup: () => {
								setNewGroupOpen(true);
								setTransientResetNonce((n) => n + 1);
							},
						}}
						lineActions={{
							onAddLine: mutations.addLine,
							onUpdateLine: mutations.updateLine,
							onRemoveLine: mutations.removeLine,
							onSynthesizeOne: (lineId) => void sync.handleSynthesizeOne(lineId),
							onTriggerUploadAudio: sync.handleTriggerUploadAudio,
							onToggleAudition: sync.handleToggleAudition,
							onDeleteAudio: (lineId) => void sync.handleDeleteAudio(lineId),
						}}
					/>
				</div>
			)}
		</div>
	);
}
