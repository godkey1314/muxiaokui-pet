import type { BundlePreviewResponse, BundleSelection } from "@muxiaokui/shared";

export type SelectionListField =
	| "items"
	| "animations"
	| "rules"
	| "stateVars"
	| "itemCategories"
	| "voiceGroups"
	| "voiceSlots"
	| "voiceLines"
	| "minigames"
	| "bindings";

export const LIST_FIELDS: readonly SelectionListField[] = [
	"items",
	"animations",
	"rules",
	"stateVars",
	"itemCategories",
	"voiceGroups",
	"voiceSlots",
	"voiceLines",
	"minigames",
	"bindings",
];

export function bindingKeyOf(b: { gameId: string; eventKey: string }): string {
	return `${b.gameId}/${b.eventKey}`;
}

export function lineKeyOf(slotId: string, lineId: string): string {
	return `${slotId}/${lineId}`;
}

export function hasSelected(sel: BundleSelection, field: SelectionListField, id: string): boolean {
	return (sel[field] ?? []).includes(id);
}

export function countSelection(sel: BundleSelection): number {
	let n = (sel.model ? 1 : 0) + (sel.persona ? 1 : 0) + (sel.plugins ? 1 : 0);
	for (const field of LIST_FIELDS) {
		n += sel[field]?.length ?? 0;
	}
	return n;
}

/** 与后端 defaultSelectionFromPreview 保持一致：默认勾选全部新增/变更项，缺引用的绑定不勾。 */
export function buildDefaultSelection(p: BundlePreviewResponse): BundleSelection {
	const sel: BundleSelection = {};
	const setList = (field: SelectionListField, ids: string[]) => {
		if (ids.length > 0) {
			sel[field] = ids;
		}
	};
	const lp = p.live2d;
	if (lp?.exists) {
		if (lp.modelChanged) {
			sel.model = true;
		}
		setList(
			"items",
			(lp.items ?? []).map((e) => e.id),
		);
		setList(
			"animations",
			(lp.animations ?? []).map((e) => e.id),
		);
		setList(
			"rules",
			(lp.rules ?? []).map((e) => e.id),
		);
		setList(
			"stateVars",
			(lp.stateVars ?? []).map((e) => e.id),
		);
		setList(
			"itemCategories",
			(lp.itemCategories ?? []).map((e) => e.id),
		);
		setList(
			"bindings",
			(lp.bindings ?? []).filter((b) => !b.missingRefs?.length).map(bindingKeyOf),
		);
	}
	const vp = p.voicePack;
	if (vp?.exists) {
		setList(
			"voiceGroups",
			(vp.groups ?? []).map((e) => e.id),
		);
		setList(
			"voiceSlots",
			(vp.slots ?? []).map((s) => s.slot),
		);
		setList(
			"voiceLines",
			(vp.lines ?? []).map((l) => lineKeyOf(l.slotId, l.lineId)),
		);
	}
	setList(
		"minigames",
		(p.minigames ?? []).filter((m) => !m.exists || m.changed).map((m) => m.id),
	);
	if (p.persona) {
		sel.persona = true;
	}
	if (p.plugins?.fishMemory?.changed) {
		sel.plugins = true;
	}
	return sel;
}
