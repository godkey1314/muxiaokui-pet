import { countUnicodeRunes } from "./petRules.ts";
import type { VoicePackGroup, VoicePackSlotView, VoicePackView } from "./protocol.ts";

export const VOICE_PACK_MAX_GROUPS = 32;
export const VOICE_PACK_MAX_GROUPS_PER_SLOT = 8;
export const VOICE_PACK_GROUP_LABEL_MAX_RUNES = 32;

export const VOICE_PACK_FILTER_ALL = "__all__";
export const VOICE_PACK_FILTER_UNGROUPED = "__ungrouped__";

export const DEFAULT_VOICE_PACK_GROUPS: readonly VoicePackGroup[] = [
	{ id: "daily", label: "日常互动" },
	{ id: "feeding", label: "投喂玩法" },
	{ id: "leisure", label: "休闲与节日" },
	{ id: "minigame", label: "小游戏陪玩" },
];

const RESERVED_VOICE_GROUP_IDS = new Set([
	"all",
	"ungrouped",
	// Keep in sync with backend isWindowsReservedDeviceName in pack/loader.go.
	"con",
	"prn",
	"aux",
	"nul",
	"com1",
	"com2",
	"com3",
	"com4",
	"com5",
	"com6",
	"com7",
	"com8",
	"com9",
	"lpt1",
	"lpt2",
	"lpt3",
	"lpt4",
	"lpt5",
	"lpt6",
	"lpt7",
	"lpt8",
	"lpt9",
]);
const VOICE_GROUP_SLUG_PATTERN = /^[a-z0-9][a-z0-9_-]{0,63}$/;

const LEGACY_SLOT_DEFAULT_GROUPS: Readonly<Record<string, readonly string[]>> = {
	poke: ["daily"],
	poke_angry: ["daily"],
	happy: ["daily"],
	thinking: ["daily"],
	sad: ["daily"],
	dizzy: ["daily"],
	angry: ["daily"],
	hungry: ["feeding"],
	feed_eat: ["feeding"],
	feed_fat: ["feeding"],
	hula_hoop: ["feeding"],
	tease_angry: ["feeding"],
	kite: ["leisure"],
	kite_lost: ["leisure"],
	holiday_xmas: ["leisure"],
	goofy_drool: ["leisure"],
};

export function isValidVoicePackGroupId(id: string): boolean {
	const trimmed = id.trim();
	if (!VOICE_GROUP_SLUG_PATTERN.test(trimmed)) {
		return false;
	}
	return !RESERVED_VOICE_GROUP_IDS.has(trimmed.toLowerCase());
}

export function isValidVoicePackGroupLabel(label: string): boolean {
	const trimmed = label.trim();
	if (!trimmed) {
		return false;
	}
	return countUnicodeRunes(trimmed) <= VOICE_PACK_GROUP_LABEL_MAX_RUNES;
}

export function generateVoicePackGroupId(label: string, existingIds: ReadonlySet<string>): string {
	const lowerExisting = new Set<string>();
	for (const id of existingIds) {
		lowerExisting.add(id.trim().toLowerCase());
	}
	const ascii = label
		.trim()
		.toLowerCase()
		.replace(/[^a-z0-9]+/g, "_")
		.replace(/^_+|_+$/g, "")
		.slice(0, 24);
	let base =
		ascii && /^[a-z0-9]/.test(ascii) ? ascii : `group_${Date.now().toString(36).slice(-4)}`;
	if (RESERVED_VOICE_GROUP_IDS.has(base) || !isValidVoicePackGroupId(base)) {
		base = `grp_${base}`;
	}
	if (!lowerExisting.has(base) && isValidVoicePackGroupId(base)) {
		return base;
	}
	for (let i = 2; i <= 999; i++) {
		const cand = `${base}_${i}`;
		if (!lowerExisting.has(cand) && isValidVoicePackGroupId(cand)) {
			return cand;
		}
	}
	return `group_${Date.now().toString(36)}`;
}

export interface ResolvedVoicePackGrouping {
	groups: VoicePackGroup[];
	slotGroupMap: ReadonlyMap<string, string[]>;
	isVirtualFallback: boolean;
}

export interface VoicePackGroupingInput {
	groups?: readonly VoicePackGroup[] | null;
	slots: readonly Pick<VoicePackSlotView, "slot" | "groupIds">[];
}

/**
 * Resolves explicit persisted groups and multi-group slot memberships.
 * Only legacy voice packs where `groups` is absent/null (and no slot has groupIds)
 * derive a non-destructive fallback view; an explicit empty `groups: []` stays empty.
 */
export function resolveVoicePackGroupsAndMembership(
	input: VoicePackGroupingInput | VoicePackView | null | undefined,
): ResolvedVoicePackGrouping {
	if (!input) {
		return { groups: [], slotGroupMap: new Map(), isVirtualFallback: false };
	}

	const hasExplicitGroupsField = Array.isArray(input.groups);
	const rawGroups = hasExplicitGroupsField ? (input.groups ?? []) : [];
	const hasAnyExplicitSlotGroup = input.slots.some((sl) => (sl.groupIds?.length ?? 0) > 0);
	if (hasExplicitGroupsField || hasAnyExplicitSlotGroup) {
		const groups: VoicePackGroup[] = [];
		const canonicalByLower = new Map<string, string>();
		for (const g of rawGroups) {
			const id = g.id.trim();
			const label = g.label.trim();
			if (!id || !label || !isValidVoicePackGroupId(id)) {
				continue;
			}
			const lower = id.toLowerCase();
			if (canonicalByLower.has(lower)) {
				continue;
			}
			canonicalByLower.set(lower, id);
			groups.push({ id, label });
		}
		const slotGroupMap = new Map<string, string[]>();
		for (const sl of input.slots) {
			const resolved: string[] = [];
			const seen = new Set<string>();
			for (const rawId of sl.groupIds ?? []) {
				const lower = rawId.trim().toLowerCase();
				const canonical = canonicalByLower.get(lower);
				if (!canonical || seen.has(lower)) {
					continue;
				}
				seen.add(lower);
				resolved.push(canonical);
			}
			slotGroupMap.set(sl.slot, resolved);
		}
		return { groups, slotGroupMap, isVirtualFallback: false };
	}

	// Legacy fallback: derive semantic groups only for non-empty inferred categories.
	const usedGroupIds = new Set<string>();
	const slotGroupMap = new Map<string, string[]>();
	for (const sl of input.slots) {
		const inferred = LEGACY_SLOT_DEFAULT_GROUPS[sl.slot.trim().toLowerCase()] ?? [];
		const list = [...inferred];
		for (const gid of list) {
			usedGroupIds.add(gid);
		}
		slotGroupMap.set(sl.slot, list);
	}
	const groups = DEFAULT_VOICE_PACK_GROUPS.filter((g) => usedGroupIds.has(g.id)).map((g) => ({
		...g,
	}));
	return { groups, slotGroupMap, isVirtualFallback: groups.length > 0 };
}

export interface VoicePackGroupCounts {
	total: number;
	ungrouped: number;
	byGroupId: Record<string, number>;
}

export function countVoicePackGroups(
	groups: readonly VoicePackGroup[],
	slots: readonly Pick<VoicePackSlotView, "slot">[],
	slotGroupMap: ReadonlyMap<string, readonly string[]>,
): VoicePackGroupCounts {
	const byGroupId: Record<string, number> = {};
	for (const g of groups) {
		byGroupId[g.id] = 0;
	}
	let ungrouped = 0;
	for (const sl of slots) {
		const ids = slotGroupMap.get(sl.slot) ?? [];
		if (ids.length === 0) {
			ungrouped += 1;
			continue;
		}
		for (const gid of ids) {
			if (gid in byGroupId) {
				byGroupId[gid] += 1;
			}
		}
	}
	return {
		total: slots.length,
		ungrouped,
		byGroupId,
	};
}

export function filterVoicePackSlotsByGroup<T extends Pick<VoicePackSlotView, "slot">>(
	slots: readonly T[],
	slotGroupMap: ReadonlyMap<string, readonly string[]>,
	activeGroupId: string,
): T[] {
	if (!activeGroupId || activeGroupId === VOICE_PACK_FILTER_ALL) {
		return [...slots];
	}
	if (activeGroupId === VOICE_PACK_FILTER_UNGROUPED) {
		return slots.filter((sl) => (slotGroupMap.get(sl.slot)?.length ?? 0) === 0);
	}
	return slots.filter((sl) => (slotGroupMap.get(sl.slot) ?? []).includes(activeGroupId));
}
