import {
	VOICE_PACK_FILTER_ALL,
	VOICE_PACK_FILTER_UNGROUPED,
	VOICE_PACK_GROUP_LABEL_MAX_RUNES,
	VOICE_PACK_MAX_GROUPS,
	VOICE_PACK_MAX_GROUPS_PER_SLOT,
	type VoicePackGroup,
	generateVoicePackGroupId,
	isValidVoicePackGroupLabel,
} from "@muxiaokui/shared";
import type { Dispatch, SetStateAction } from "react";
import {
	type QuickVoiceSlotTemplate,
	type ResolvedVoiceGrouping,
	type VoiceDraftLine,
	type VoiceDraftSlot,
	generateVoiceLineId,
	generateVoiceSlotSlug,
	materializeVoiceGroupingState,
} from "./voicePackDraftHelpers";

export interface VoicePackMutationDraftState {
	groups: VoicePackGroup[] | null;
	slots: VoiceDraftSlot[];
	resolvedGrouping: ResolvedVoiceGrouping;
	allLineIds: ReadonlySet<string>;
	defaultSpeaker: string;
}

export interface VoicePackMutationSelectionState {
	activeGroupFilter: string;
	selectedSlotKey: string;
}

export interface VoicePackMutationSetters {
	setDraftGroups: Dispatch<SetStateAction<VoicePackGroup[] | null>>;
	setDraftSlots: Dispatch<SetStateAction<VoiceDraftSlot[]>>;
	setActiveGroupFilter: Dispatch<SetStateAction<string>>;
	setSelectedSlotKey: Dispatch<SetStateAction<string>>;
	setSlotSearch: Dispatch<SetStateAction<string>>;
}

export interface VoicePackMutationAuditionBridge {
	activeLineId: string | null;
	stop: () => void;
}

export interface UseVoicePackDraftMutationsOptions {
	isReadonly: boolean;
	draftState: VoicePackMutationDraftState;
	selection: VoicePackMutationSelectionState;
	draftSetters: VoicePackMutationSetters;
	audition: VoicePackMutationAuditionBridge;
	emitFeedback: (fb: { ok: boolean; text: string }) => void;
}

export function useVoicePackDraftMutations({
	isReadonly,
	draftState,
	selection,
	draftSetters,
	audition,
	emitFeedback,
}: UseVoicePackDraftMutationsOptions) {
	const {
		groups: draftGroups,
		slots: draftSlots,
		resolvedGrouping,
		allLineIds,
		defaultSpeaker,
	} = draftState;
	const { activeGroupFilter, selectedSlotKey } = selection;
	const { setDraftGroups, setDraftSlots, setActiveGroupFilter, setSelectedSlotKey, setSlotSearch } =
		draftSetters;
	const { activeLineId: activeAuditionLineId, stop: stopAudition } = audition;
	function createGroup(rawLabel: string): boolean {
		if (isReadonly) return false;
		const label = rawLabel.trim();
		if (!isValidVoicePackGroupLabel(label)) {
			emitFeedback({
				ok: false,
				text: `分组名称需为 1~${VOICE_PACK_GROUP_LABEL_MAX_RUNES} 个字符`,
			});
			return false;
		}
		const base = materializeVoiceGroupingState(draftGroups, draftSlots, resolvedGrouping);
		if (base.groups.length >= VOICE_PACK_MAX_GROUPS) {
			emitFeedback({ ok: false, text: `语音分组已达上限（${VOICE_PACK_MAX_GROUPS} 个）` });
			return false;
		}
		const existingIds = new Set(base.groups.map((g) => g.id));
		const newId = generateVoicePackGroupId(label, existingIds);
		setDraftGroups([...base.groups, { id: newId, label }]);
		if (resolvedGrouping.isVirtualFallback) {
			setDraftSlots(base.slots);
		}
		setActiveGroupFilter(newId);
		return true;
	}

	function renameGroup(groupId: string, rawLabel: string): boolean {
		if (isReadonly) return false;
		const nextLabel = rawLabel.trim();
		if (!isValidVoicePackGroupLabel(nextLabel)) {
			emitFeedback({
				ok: false,
				text: `分组名称需为 1~${VOICE_PACK_GROUP_LABEL_MAX_RUNES} 个字符`,
			});
			return false;
		}
		const base = materializeVoiceGroupingState(draftGroups, draftSlots, resolvedGrouping);
		setDraftGroups(base.groups.map((g) => (g.id === groupId ? { ...g, label: nextLabel } : g)));
		if (resolvedGrouping.isVirtualFallback) {
			setDraftSlots(base.slots);
		}
		return true;
	}

	function deleteGroup(groupId: string) {
		if (isReadonly) return;
		const base = materializeVoiceGroupingState(draftGroups, draftSlots, resolvedGrouping);
		setDraftGroups(base.groups.filter((g) => g.id !== groupId));
		setDraftSlots(
			base.slots.map((sl) => ({
				...sl,
				groupIds: sl.groupIds.filter((id) => id !== groupId),
			})),
		);
		if (activeGroupFilter === groupId) {
			setActiveGroupFilter(VOICE_PACK_FILTER_ALL);
		}
	}

	function toggleSlotGroup(slotKey: string, groupId: string) {
		if (isReadonly) return;
		const base = materializeVoiceGroupingState(draftGroups, draftSlots, resolvedGrouping);
		const target = base.slots.find((s) => s.slot === slotKey);
		if (!target) return;
		const hasGroup = target.groupIds.includes(groupId);
		if (!hasGroup && target.groupIds.length >= VOICE_PACK_MAX_GROUPS_PER_SLOT) {
			emitFeedback({
				ok: false,
				text: `单个场景最多同时挂载 ${VOICE_PACK_MAX_GROUPS_PER_SLOT} 个分组`,
			});
			return;
		}
		if (resolvedGrouping.isVirtualFallback) {
			setDraftGroups(base.groups);
		}
		setDraftSlots(
			base.slots.map((sl) => {
				if (sl.slot !== slotKey) return sl;
				const nextGroupIds = hasGroup
					? sl.groupIds.filter((id) => id !== groupId)
					: [...sl.groupIds, groupId];
				return { ...sl, groupIds: nextGroupIds };
			}),
		);
	}

	function addTemplateSlot(tpl: QuickVoiceSlotTemplate) {
		if (isReadonly) return;
		if (draftSlots.some((s) => s.slot.toLowerCase() === tpl.slot.toLowerCase())) {
			return;
		}
		const base = materializeVoiceGroupingState(draftGroups, draftSlots, resolvedGrouping);
		const autoGroupIds =
			activeGroupFilter !== VOICE_PACK_FILTER_ALL &&
			activeGroupFilter !== VOICE_PACK_FILTER_UNGROUPED &&
			base.groups.some((g) => g.id === activeGroupFilter)
				? [activeGroupFilter]
				: [];
		const lineId = generateVoiceLineId(tpl.slot, allLineIds);
		if (resolvedGrouping.isVirtualFallback && autoGroupIds.length > 0) {
			setDraftGroups(base.groups);
		}
		setDraftSlots([
			...(resolvedGrouping.isVirtualFallback && autoGroupIds.length > 0 ? base.slots : draftSlots),
			{
				slot: tpl.slot,
				label: tpl.label,
				groupIds: autoGroupIds,
				lines: [
					{
						id: lineId,
						text: tpl.sampleText,
						bubbleText: tpl.sampleBubble,
						speakerSlot: defaultSpeaker,
					},
				],
			},
		]);
		setSlotSearch("");
		setSelectedSlotKey(tpl.slot);
	}

	function createCustomSlot(rawLabel: string, requestedGroupIds: readonly string[]): boolean {
		if (isReadonly) return false;
		const label = rawLabel.trim();
		if (!label) {
			emitFeedback({
				ok: false,
				text: "请先输入新场景的中文名称（例如：早安问候）",
			});
			return false;
		}
		const base = materializeVoiceGroupingState(draftGroups, draftSlots, resolvedGrouping);
		const validIds = new Set(base.groups.map((g) => g.id));
		const chosenGroups = requestedGroupIds.filter((id) => validIds.has(id));
		if (chosenGroups.length > VOICE_PACK_MAX_GROUPS_PER_SLOT) {
			emitFeedback({
				ok: false,
				text: `单个场景最多同时挂载 ${VOICE_PACK_MAX_GROUPS_PER_SLOT} 个分组`,
			});
			return false;
		}
		const existingSlugs = new Set(base.slots.map((s) => s.slot.toLowerCase()));
		const cleanSlug = generateVoiceSlotSlug(label, existingSlugs);
		const lineId = generateVoiceLineId(cleanSlug, allLineIds);
		if (resolvedGrouping.isVirtualFallback && chosenGroups.length > 0) {
			setDraftGroups(base.groups);
		}
		setDraftSlots([
			...(resolvedGrouping.isVirtualFallback && chosenGroups.length > 0 ? base.slots : draftSlots),
			{
				slot: cleanSlug,
				label,
				groupIds: chosenGroups,
				lines: [
					{
						id: lineId,
						text: "",
						bubbleText: "",
						speakerSlot: defaultSpeaker,
					},
				],
			},
		]);
		setSlotSearch("");
		setSelectedSlotKey(cleanSlug);
		return true;
	}

	function updateSlotLabel(slotKey: string, label: string) {
		if (isReadonly) return;
		setDraftSlots((prev) => prev.map((s) => (s.slot === slotKey ? { ...s, label } : s)));
	}

	function removeSlot(slotKey: string) {
		if (isReadonly) return;
		const targetSlot = draftSlots.find((sl) => sl.slot === slotKey);
		if (activeAuditionLineId && targetSlot?.lines.some((ln) => ln.id === activeAuditionLineId)) {
			stopAudition();
		}
		const remaining = draftSlots.filter((sl) => sl.slot !== slotKey);
		setDraftSlots(remaining);
		if (selectedSlotKey === slotKey) {
			setSelectedSlotKey(remaining[0]?.slot ?? "");
		}
	}

	function addLine(slotKey: string) {
		if (isReadonly) return;
		const lineId = generateVoiceLineId(slotKey, allLineIds);
		setDraftSlots((prev) =>
			prev.map((sl) =>
				sl.slot === slotKey
					? {
							...sl,
							lines: [
								...sl.lines,
								{
									id: lineId,
									text: "",
									bubbleText: "",
									speakerSlot: defaultSpeaker,
								},
							],
						}
					: sl,
			),
		);
	}

	function updateLine(slotKey: string, lineId: string, patch: Partial<VoiceDraftLine>) {
		if (isReadonly) return;
		setDraftSlots((prev) =>
			prev.map((sl) =>
				sl.slot === slotKey
					? {
							...sl,
							lines: sl.lines.map((ln) => (ln.id === lineId ? { ...ln, ...patch } : ln)),
						}
					: sl,
			),
		);
	}

	function removeLine(slotKey: string, lineId: string) {
		if (isReadonly) return;
		if (activeAuditionLineId === lineId) {
			stopAudition();
		}
		setDraftSlots((prev) =>
			prev.map((sl) =>
				sl.slot === slotKey ? { ...sl, lines: sl.lines.filter((ln) => ln.id !== lineId) } : sl,
			),
		);
	}

	return {
		createGroup,
		renameGroup,
		deleteGroup,
		toggleSlotGroup,
		addTemplateSlot,
		createCustomSlot,
		updateSlotLabel,
		removeSlot,
		addLine,
		updateLine,
		removeLine,
	};
}
