import {
	PET_RULES_MAX_COUNT,
	type PetAnimationView,
	type PetAssetCatalog,
	type PetInteractionRule,
	type PetItemCategorySpec,
	type PetItemView,
	type PetStateVarSpec,
	type VoicePackView,
	reconcileRuleBundleDraftSync,
	resolveStepAssetsGracefully,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { RuleJumpCommand } from "../RuleEnginePanel";
import {
	type EditorRule,
	type EditorStateVar,
	type RuleCategoryFilter,
	type RulePresetKind,
	buildPresetRule,
	duplicateEditorRule,
	formatRuleTriggersSummary,
	normalizeStateVarForWire,
	ruleMatchesFilter,
	serializeRuleBundleForDirtyCheck,
	stripEditorRule,
	stripEditorStateVar,
	toEditorRules,
	toEditorStateVars,
} from "../ruleTemplates";

export interface UseRuleDraftStateParams {
	stateVars: PetStateVarSpec[];
	rules: PetInteractionRule[];
	jumpCommand: RuleJumpCommand | null;
	versionTag: string;
	loading: boolean;
	expressions: readonly string[];
	motionGroups: readonly string[];
	animations: readonly PetAnimationView[];
	items: readonly PetItemView[];
	categories?: readonly PetItemCategorySpec[];
	voicePack: VoicePackView | null;
	playingRuleId: string | null;
	onStopRule: () => void;
	onDraftRulesChange?: (rules: PetInteractionRule[]) => void;
	onDirtyChange?: (dirty: boolean) => void;
	onFeedback: (fb: { ok: boolean; text: string }) => void;
}

export function useRuleDraftState({
	stateVars,
	rules,
	jumpCommand,
	versionTag,
	loading,
	expressions,
	motionGroups,
	animations,
	items,
	categories,
	voicePack,
	playingRuleId,
	onStopRule,
	onDraftRulesChange,
	onDirtyChange,
	onFeedback,
}: UseRuleDraftStateParams) {
	const [draftStateVars, setDraftStateVars] = useState<EditorStateVar[]>(() =>
		toEditorStateVars(stateVars),
	);
	const [draftRules, setDraftRules] = useState<EditorRule[]>(() => toEditorRules(rules));
	const [prevExternalKey, setPrevExternalKey] = useState<string>(
		() => `${versionTag}:${serializeRuleBundleForDirtyCheck(stateVars, rules)}`,
	);
	const [prevSavedStateVarsSerialized, setPrevSavedStateVarsSerialized] = useState<string>(() =>
		JSON.stringify(stateVars.map(normalizeStateVarForWire)),
	);
	const [prevSavedRulesSerialized, setPrevSavedRulesSerialized] = useState<string>(() =>
		serializeRuleBundleForDirtyCheck([], rules),
	);
	const [selectedUid, setSelectedUid] = useState<string>("");
	const [categoryFilter, setCategoryFilter] = useState<RuleCategoryFilter>("all");
	const [searchQuery, setSearchQuery] = useState("");
	const [confirmDeleteUid, setConfirmDeleteUid] = useState<string | null>(null);
	const lastHandledJumpNonceRef = useRef(0);

	const draftStateVarsRef = useRef<EditorStateVar[]>(draftStateVars);
	draftStateVarsRef.current = draftStateVars;
	const draftRulesRef = useRef<EditorRule[]>(draftRules);
	draftRulesRef.current = draftRules;
	const latestDraftSerializedRef = useRef<string>(
		serializeRuleBundleForDirtyCheck(stateVars, rules),
	);
	const savedSerializedRef = useRef<string>(latestDraftSerializedRef.current);
	const latestSelectedRuleIdRef = useRef<string>("");

	const cleanDraftStateVars = useMemo(
		() => draftStateVars.map(stripEditorStateVar),
		[draftStateVars],
	);
	const cleanDraftRules = useMemo(() => draftRules.map(stripEditorRule), [draftRules]);
	const savedSerialized = useMemo(
		() => serializeRuleBundleForDirtyCheck(stateVars, rules),
		[stateVars, rules],
	);
	savedSerializedRef.current = savedSerialized;
	const draftSerialized = useMemo(
		() => serializeRuleBundleForDirtyCheck(cleanDraftStateVars, cleanDraftRules),
		[cleanDraftStateVars, cleanDraftRules],
	);

	const savedStateVarsSerialized = useMemo(
		() => JSON.stringify(stateVars.map(normalizeStateVarForWire)),
		[stateVars],
	);
	const draftStateVarsSerialized = useMemo(
		() => JSON.stringify(cleanDraftStateVars),
		[cleanDraftStateVars],
	);
	const savedRulesSerialized = useMemo(() => serializeRuleBundleForDirtyCheck([], rules), [rules]);
	const draftRulesSerialized = useMemo(
		() => serializeRuleBundleForDirtyCheck([], cleanDraftRules),
		[cleanDraftRules],
	);

	// React 19 render-phase prev-prop adjustment: reconcile each slice independently before commit.
	const externalKey = `${versionTag}:${savedSerialized}`;
	if (externalKey !== prevExternalKey) {
		const decision = reconcileRuleBundleDraftSync({
			prevSavedStateVars: prevSavedStateVarsSerialized,
			prevSavedRules: prevSavedRulesSerialized,
			nextSavedStateVars: savedStateVarsSerialized,
			nextSavedRules: savedRulesSerialized,
			draftStateVars: draftStateVarsSerialized,
			draftRules: draftRulesSerialized,
		});
		setPrevExternalKey(externalKey);
		setPrevSavedStateVarsSerialized(savedStateVarsSerialized);
		setPrevSavedRulesSerialized(savedRulesSerialized);
		if (decision.syncRules) {
			const currentId = draftRules.find((r) => r._uid === selectedUid)?.id.trim() ?? "";
			const next = toEditorRules(rules);
			const rematch = currentId ? next.find((r) => r.id.trim() === currentId) : undefined;
			setDraftRules(next);
			setSelectedUid(rematch?._uid ?? next[0]?._uid ?? "");
		}
		if (decision.syncStateVars) {
			setDraftStateVars(toEditorStateVars(stateVars));
		}
	}

	const isDirty = draftSerialized !== savedSerialized;
	const initialLoading = loading && versionTag === "" && rules.length === 0;

	useEffect(() => {
		onDraftRulesChange?.(cleanDraftRules);
	}, [cleanDraftRules, onDraftRulesChange]);

	useEffect(() => {
		onDirtyChange?.(isDirty);
	}, [isDirty, onDirtyChange]);

	const assetCatalog = useMemo<PetAssetCatalog>(
		() => ({
			expressions,
			motionGroups,
			animations,
			items,
			voicePack,
		}),
		[expressions, motionGroups, animations, items, voicePack],
	);
	const playablePerformances = useMemo(
		() => animations.filter((a) => a.kind === "live2d_performance" || a.kind === "pose_override"),
		[animations],
	);
	const equippableItems = useMemo(
		() => items.filter((it) => Boolean(it.equippable) || it.category === "headwear"),
		[items],
	);
	const allRuleChoices = useMemo(
		() => draftRules.map((r) => ({ id: r.id.trim(), name: r.name.trim() || r.id.trim() })),
		[draftRules],
	);

	const ruleHealthMap = useMemo(() => {
		const map = new Map<string, string[]>();
		for (const rule of draftRules) {
			const missing: string[] = [];
			const allSteps = [...rule.steps, ...rule.afterSteps];
			for (const step of allSteps) {
				const resolved = resolveStepAssetsGracefully(step, assetCatalog);
				for (const m of resolved.missingRefs) {
					if (!missing.includes(m)) {
						missing.push(m);
					}
				}
				if (
					step.kind === "interactive" &&
					step.interactive?.mode === "cursor_chase" &&
					step.interactive.cursorItemId
				) {
					const cid = step.interactive.cursorItemId.trim();
					if (cid && !items.some((it) => it.id === cid)) {
						const ref = `cursorItem:${cid}`;
						if (!missing.includes(ref)) {
							missing.push(ref);
						}
					}
				}
			}
			map.set(rule._uid, missing);
		}
		return map;
	}, [draftRules, assetCatalog, items]);

	const filterCounts = useMemo(() => {
		const counts: Record<RuleCategoryFilter, number> = {
			all: draftRules.length,
			item: 0,
			gesture: 0,
			schedule: 0,
			ai: 0,
			interactive: 0,
		};
		for (const r of draftRules) {
			if (ruleMatchesFilter(r, "item")) {
				counts.item += 1;
			}
			if (ruleMatchesFilter(r, "gesture")) {
				counts.gesture += 1;
			}
			if (ruleMatchesFilter(r, "schedule")) {
				counts.schedule += 1;
			}
			if (ruleMatchesFilter(r, "ai")) {
				counts.ai += 1;
			}
			if (ruleMatchesFilter(r, "interactive")) {
				counts.interactive += 1;
			}
		}
		return counts;
	}, [draftRules]);

	const filteredRules = useMemo(() => {
		const q = searchQuery.trim().toLowerCase();
		return draftRules.filter((r) => {
			if (!ruleMatchesFilter(r, categoryFilter)) {
				return false;
			}
			if (!q) {
				return true;
			}
			const summary = formatRuleTriggersSummary(r.triggers, items, categories).toLowerCase();
			const stepText = [...r.steps, ...r.afterSteps]
				.map(
					(s) =>
						`${s.bubbleText ?? ""} ${s.voiceSlot ?? ""} ${s.performanceId ?? ""} ${s.kind === "move" ? "桌面移动 漫步" : ""}`,
				)
				.join(" ")
				.toLowerCase();
			return (
				r.name.toLowerCase().includes(q) ||
				r.id.toLowerCase().includes(q) ||
				summary.includes(q) ||
				stepText.includes(q)
			);
		});
	}, [draftRules, categoryFilter, searchQuery, items, categories]);

	const selectedRule = useMemo(
		() => filteredRules.find((r) => r._uid === selectedUid) ?? filteredRules[0] ?? null,
		[filteredRules, selectedUid],
	);

	const duplicateIdSet = useMemo(() => {
		const counts = new Map<string, number>();
		for (const r of draftRules) {
			const clean = r.id.trim();
			counts.set(clean, (counts.get(clean) ?? 0) + 1);
		}
		const dups = new Set<string>();
		for (const [id, count] of counts) {
			if (count > 1) {
				dups.add(id);
			}
		}
		return dups;
	}, [draftRules]);

	useLayoutEffect(() => {
		latestDraftSerializedRef.current = draftSerialized;
		latestSelectedRuleIdRef.current = selectedRule?.id.trim() ?? "";
	}, [draftSerialized, selectedRule]);

	const commitDraftStateVars = useCallback((next: EditorStateVar[]) => {
		draftStateVarsRef.current = next;
		setDraftStateVars(next);
	}, []);
	const commitDraftRules = useCallback((next: EditorRule[]) => {
		draftRulesRef.current = next;
		setDraftRules(next);
	}, []);
	const syncSavedBaselines = useCallback(
		(next: {
			externalKey: string;
			stateVarsSerialized: string;
			rulesSerialized: string;
		}) => {
			setPrevExternalKey(next.externalKey);
			setPrevSavedStateVarsSerialized(next.stateVarsSerialized);
			setPrevSavedRulesSerialized(next.rulesSerialized);
		},
		[],
	);

	useEffect(() => {
		if (!jumpCommand || jumpCommand.nonce <= lastHandledJumpNonceRef.current) {
			return;
		}
		lastHandledJumpNonceRef.current = jumpCommand.nonce;
		if (jumpCommand.kind === "select_rule" && jumpCommand.ruleId) {
			const targetId = jumpCommand.ruleId.trim();
			const matched = draftRulesRef.current.find((r) => r.id.trim() === targetId);
			setCategoryFilter("all");
			setSearchQuery("");
			if (matched) {
				setSelectedUid(matched._uid);
			} else {
				onFeedback({ ok: false, text: "未找到对应的交互规则，可能已被删除" });
			}
		}
	}, [jumpCommand, onFeedback]);

	const updateRuleByUid = useCallback(
		(uid: string, updater: (prev: EditorRule) => EditorRule) => {
			const next = draftRulesRef.current.map((r) => (r._uid === uid ? updater(r) : r));
			commitDraftRules(next);
		},
		[commitDraftRules],
	);

	function handleCreateRule(preset: RulePresetKind = "blank") {
		if (draftRulesRef.current.length >= PET_RULES_MAX_COUNT) {
			onFeedback({ ok: false, text: `已达到规则上限（${PET_RULES_MAX_COUNT} 条）` });
			return;
		}
		const existingIds = new Set(draftRulesRef.current.map((r) => r.id.trim().toLowerCase()));
		const created = buildPresetRule(preset, existingIds, draftRulesRef.current.length);
		commitDraftRules([created, ...draftRulesRef.current]);
		setCategoryFilter("all");
		setSearchQuery("");
		setSelectedUid(created._uid);
	}

	function handleDuplicateRule(source: EditorRule) {
		if (draftRulesRef.current.length >= PET_RULES_MAX_COUNT) {
			onFeedback({ ok: false, text: `已达到规则上限（${PET_RULES_MAX_COUNT} 条）` });
			return;
		}
		const existingIds = new Set(draftRulesRef.current.map((r) => r.id.trim().toLowerCase()));
		const copy = duplicateEditorRule(source, existingIds);
		const prev = draftRulesRef.current;
		const idx = prev.findIndex((r) => r._uid === source._uid);
		if (idx < 0) {
			commitDraftRules([copy, ...prev]);
		} else {
			const next = [...prev];
			next.splice(idx + 1, 0, copy);
			commitDraftRules(next);
		}
		setSelectedUid(copy._uid);
	}

	function handleDeleteRule(rule: EditorRule) {
		if (playingRuleId && playingRuleId === rule.id.trim()) {
			onStopRule();
		}
		const nextRules = draftRulesRef.current.filter((r) => r._uid !== rule._uid);
		const nextSelectedUid = selectedUid === rule._uid ? (nextRules[0]?._uid ?? "") : selectedUid;
		commitDraftRules(nextRules);
		if (selectedUid === rule._uid) {
			setSelectedUid(nextSelectedUid);
		}
		setConfirmDeleteUid(null);
	}

	return {
		draftStateVars,
		draftRules,
		draftStateVarsRef,
		draftRulesRef,
		latestDraftSerializedRef,
		savedSerializedRef,
		latestSelectedRuleIdRef,
		savedSerialized,
		savedStateVarsSerialized,
		savedRulesSerialized,
		isDirty,
		initialLoading,
		selectedUid,
		setSelectedUid,
		categoryFilter,
		setCategoryFilter,
		searchQuery,
		setSearchQuery,
		confirmDeleteUid,
		setConfirmDeleteUid,
		assetCatalog,
		playablePerformances,
		equippableItems,
		allRuleChoices,
		ruleHealthMap,
		filterCounts,
		filteredRules,
		selectedRule,
		duplicateIdSet,
		commitDraftStateVars,
		commitDraftRules,
		syncSavedBaselines,
		updateRuleByUid,
		handleCreateRule,
		handleDuplicateRule,
		handleDeleteRule,
	};
}
