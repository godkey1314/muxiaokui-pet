import {
	VOICE_PACK_GROUP_LABEL_MAX_RUNES,
	VOICE_PACK_MAX_GROUPS,
	VOICE_PACK_MAX_GROUPS_PER_SLOT,
	type VoicePackGroup,
	type VoicePackLineInput,
	type VoicePackSlotInput,
	type VoicePackView,
	filterVoicePackSlotsByGroup,
	isValidVoicePackGroupId,
	isValidVoicePackGroupLabel,
	type resolveVoicePackGroupsAndMembership,
} from "@muxiaokui/shared";

export interface VoiceDraftLine {
	id: string;
	text: string;
	bubbleText: string;
	speakerSlot: string;
}

export interface VoiceDraftSlot {
	slot: string;
	label: string;
	builtin?: boolean;
	groupIds: string[];
	lines: VoiceDraftLine[];
}

export interface QuickVoiceSlotTemplate {
	slot: string;
	label: string;
	sampleText: string;
	sampleBubble: string;
}

export interface VoiceLineAudioMeta {
	audioReady: boolean;
	audioUrl?: string;
	durationSec?: number;
	sampleRate?: number;
	sizeBytes?: number;
	audioFilename?: string;
}

export interface VoicePackStats {
	totalLines: number;
	readyLines: number;
	pendingLines: number;
}

export type ResolvedVoiceGrouping = ReturnType<typeof resolveVoicePackGroupsAndMembership>;

export const QUICK_VOICE_SLOT_TEMPLATES: readonly QuickVoiceSlotTemplate[] = [
	{
		slot: "poke",
		label: "戳一戳",
		sampleText: "唔，别一直戳啦，我在呢！",
		sampleBubble: "唔，别一直戳啦~",
	},
	{
		slot: "happy",
		label: "开心",
		sampleText: "好耶，今天心情超级棒！",
		sampleBubble: "好耶，今天超开心！",
	},
	{
		slot: "thinking",
		label: "思考",
		sampleText: "嗯……让我想一想哦。",
		sampleBubble: "嗯……让我想想…",
	},
	{
		slot: "sad",
		label: "伤心",
		sampleText: "呜……好像有点委屈。",
		sampleBubble: "呜……有点委屈…",
	},
	{
		slot: "hungry",
		label: "饿了",
		sampleText: "咕噜……肚子有点饿了呢。",
		sampleBubble: "肚子咕噜咕噜响了…",
	},
	{
		slot: "dizzy",
		label: "转晕",
		sampleText: "呜哇，转得头都晕乎乎啦！",
		sampleBubble: "头好晕呀@@",
	},
	{
		slot: "angry",
		label: "生气",
		sampleText: "哼，这次真的要小小生气一下！",
		sampleBubble: "哼，生气了！",
	},
];

const SLUG_PATTERN = /^[a-z0-9][a-z0-9_-]{0,63}$/;

export function toDraftGroups(view: VoicePackView): VoicePackGroup[] | null {
	return Array.isArray(view.groups) ? view.groups.map((g) => ({ id: g.id, label: g.label })) : null;
}

export function toDraftSlots(view: VoicePackView): VoiceDraftSlot[] {
	return view.slots.map((sl) => ({
		slot: sl.slot,
		label: sl.label,
		builtin: sl.builtin,
		groupIds: [...(sl.groupIds ?? [])],
		lines: sl.lines.map((ln) => ({
			id: ln.id,
			text: ln.text,
			bubbleText: ln.bubbleText,
			speakerSlot: ln.speakerSlot,
		})),
	}));
}

export function serializeVoiceDraft(
	groups: readonly VoicePackGroup[] | null,
	slots: readonly VoiceDraftSlot[],
): string {
	return JSON.stringify({
		groups:
			groups === null
				? null
				: groups.map((g) => ({
						id: g.id.trim(),
						label: g.label.trim(),
					})),
		slots: slots.map((s) => ({
			slot: s.slot,
			label: s.label.trim(),
			groupIds: s.groupIds.map((id) => id.trim()).filter(Boolean),
			lines: s.lines.map((l) => ({
				id: l.id,
				text: l.text.trim(),
				bubbleText: l.bubbleText.trim(),
				speakerSlot: l.speakerSlot.trim(),
			})),
		})),
	});
}

export function generateVoiceLineId(slotSlug: string, existingIds: ReadonlySet<string>): string {
	const prefix =
		slotSlug
			.toLowerCase()
			.replace(/[^a-z0-9_-]/g, "")
			.slice(0, 32) || "line";
	for (let i = 1; i <= 999; i++) {
		const candidate = `${prefix}-${String(i).padStart(2, "0")}`;
		if (!existingIds.has(candidate.toLowerCase())) {
			return candidate;
		}
	}
	return `${prefix}-${Date.now().toString(36)}`;
}

export function generateVoiceSlotSlug(label: string, existingSlots: ReadonlySet<string>): string {
	const ascii = label
		.trim()
		.toLowerCase()
		.replace(/[^a-z0-9]+/g, "_")
		.replace(/^_+|_+$/g, "")
		.slice(0, 24);
	const base =
		ascii && /^[a-z0-9]/.test(ascii) ? ascii : `scene_${Date.now().toString(36).slice(-4)}`;
	if (!existingSlots.has(base)) {
		return base;
	}
	for (let i = 2; i <= 999; i++) {
		const candidate = `${base}_${i}`;
		if (!existingSlots.has(candidate)) {
			return candidate;
		}
	}
	return `scene_${Date.now().toString(36)}`;
}

export function buildLineAudioMap(
	voicePack: VoicePackView | null,
): Map<string, VoiceLineAudioMeta> {
	const map = new Map<string, VoiceLineAudioMeta>();
	if (!voicePack) {
		return map;
	}
	for (const sl of voicePack.slots) {
		for (const ln of sl.lines) {
			map.set(ln.id, {
				audioReady: ln.audioReady,
				audioUrl: ln.audioUrl,
				durationSec: ln.durationSec,
				sampleRate: ln.sampleRate,
				sizeBytes: ln.sizeBytes,
				audioFilename: ln.audioFilename,
			});
		}
	}
	return map;
}

export function collectAllVoiceLineIds(draftSlots: readonly VoiceDraftSlot[]): Set<string> {
	const ids = new Set<string>();
	for (const sl of draftSlots) {
		for (const ln of sl.lines) {
			ids.add(ln.id.toLowerCase());
		}
	}
	return ids;
}

export function computeVoicePackStats(
	draftSlots: readonly VoiceDraftSlot[],
	lineAudioMap: ReadonlyMap<string, VoiceLineAudioMeta>,
): VoicePackStats {
	let totalLines = 0;
	let readyLines = 0;
	for (const sl of draftSlots) {
		for (const ln of sl.lines) {
			totalLines += 1;
			if (lineAudioMap.get(ln.id)?.audioReady) {
				readyLines += 1;
			}
		}
	}
	return { totalLines, readyLines, pendingLines: totalLines - readyLines };
}

export function validateVoiceDraftBeforeSave(
	groups: readonly VoicePackGroup[] | null,
	slots: readonly VoiceDraftSlot[],
): string | null {
	if (groups !== null) {
		if (groups.length > VOICE_PACK_MAX_GROUPS) {
			return `语音分组数量不能超过 ${VOICE_PACK_MAX_GROUPS} 个`;
		}
		for (const g of groups) {
			if (!isValidVoicePackGroupId(g.id)) {
				return `分组「${g.label || g.id}」的内部标识不合法，请删除后重新创建`;
			}
			if (!isValidVoicePackGroupLabel(g.label)) {
				return `分组「${g.id}」的名称需为 1~${VOICE_PACK_GROUP_LABEL_MAX_RUNES} 个字符`;
			}
		}
	}
	for (const sl of slots) {
		if (!SLUG_PATTERN.test(sl.slot.trim())) {
			return `场景「${sl.label || sl.slot}」的内部编号格式不合法，请重新创建`;
		}
		if (sl.groupIds.length > VOICE_PACK_MAX_GROUPS_PER_SLOT) {
			return `场景「${sl.label || sl.slot}」最多挂载 ${VOICE_PACK_MAX_GROUPS_PER_SLOT} 个分组`;
		}
		for (let idx = 0; idx < sl.lines.length; idx++) {
			const ln = sl.lines[idx];
			if (ln && !ln.text.trim()) {
				return `场景「${sl.label || sl.slot}」第 ${idx + 1} 条台词为空，请填写朗读内容后再保存`;
			}
		}
	}
	return null;
}

export function buildVoicePackUpdatePayload(
	draftGroups: readonly VoicePackGroup[] | null,
	draftSlots: readonly VoiceDraftSlot[],
): { groups: VoicePackGroup[] | undefined; slots: VoicePackSlotInput[] } {
	const payloadGroups: VoicePackGroup[] | undefined =
		draftGroups === null
			? undefined
			: draftGroups.map((g) => ({
					id: g.id.trim(),
					label: g.label.trim(),
				}));
	const validGroupSet = new Set((payloadGroups ?? []).map((g) => g.id.toLowerCase()));
	const payloadSlots: VoicePackSlotInput[] = draftSlots.map((sl) => ({
		slot: sl.slot.trim(),
		label: sl.label.trim() || sl.slot.trim(),
		groupIds:
			payloadGroups === undefined
				? undefined
				: sl.groupIds
						.map((id) => id.trim())
						.filter((id) => id.length > 0 && validGroupSet.has(id.toLowerCase())),
		lines: sl.lines.map<VoicePackLineInput>((ln) => ({
			id: ln.id.trim(),
			text: ln.text.trim(),
			bubbleText: ln.bubbleText.trim(),
			speakerSlot: ln.speakerSlot.trim(),
		})),
	}));
	return { groups: payloadGroups, slots: payloadSlots };
}

export function materializeVoiceGroupingState(
	draftGroups: readonly VoicePackGroup[] | null,
	draftSlots: readonly VoiceDraftSlot[],
	resolvedGrouping: ResolvedVoiceGrouping,
): { groups: VoicePackGroup[]; slots: VoiceDraftSlot[] } {
	if (!resolvedGrouping.isVirtualFallback) {
		return { groups: [...(draftGroups ?? [])], slots: [...draftSlots] };
	}
	const materializedGroups = resolvedGrouping.groups.map((g) => ({ ...g }));
	const materializedSlots = draftSlots.map((sl) => ({
		...sl,
		groupIds: [...(resolvedGrouping.slotGroupMap.get(sl.slot) ?? [])],
	}));
	return { groups: materializedGroups, slots: materializedSlots };
}

export function filterAndSearchVoiceSlots(
	draftSlots: readonly VoiceDraftSlot[],
	slotGroupMap: ReadonlyMap<string, readonly string[]>,
	effectiveGroupFilter: string,
	slotSearch: string,
): VoiceDraftSlot[] {
	const inGroup = filterVoicePackSlotsByGroup(draftSlots, slotGroupMap, effectiveGroupFilter);
	const q = slotSearch.trim().toLowerCase();
	if (!q) {
		return inGroup;
	}
	return inGroup.filter(
		(sl) =>
			sl.slot.toLowerCase().includes(q) ||
			sl.label.toLowerCase().includes(q) ||
			sl.lines.some(
				(ln) =>
					ln.id.toLowerCase().includes(q) ||
					ln.text.toLowerCase().includes(q) ||
					ln.bubbleText.toLowerCase().includes(q),
			),
	);
}
