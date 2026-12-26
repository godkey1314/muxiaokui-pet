import {
	DEFAULT_BUILTIN_ITEM_CATEGORIES,
	type Live2DModelView,
	type PetAnimationView,
	type PetInteractionRule,
	type PetItemCategorySpec,
	type PetItemView,
	type PetRuleListResponse,
	type PetStateVarSpec,
	type StudioApiClient,
	type VoicePackView,
	preloadLive2DRenderer,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { RuleJumpCommand } from "../pet/RuleEnginePanel";

export type RightWorkbenchTab = "models" | "labels" | "items" | "animations" | "states" | "rules";

export interface UseLive2DCharacterDataParams {
	api: StudioApiClient;
	rightTab: RightWorkbenchTab;
	resetCharacterOverlays: () => void;
	setFeedback: (fb: { ok: boolean; text: string } | null) => void;
}

export function useLive2DCharacterData({
	api,
	rightTab,
	resetCharacterOverlays,
	setFeedback,
}: UseLive2DCharacterDataParams) {
	const [activeModelId, setActiveModelId] = useState("");
	const [models, setModels] = useState<Live2DModelView[]>([]);
	const [selectedId, setSelectedId] = useState("");
	const [loading, setLoading] = useState(true);

	const [petAssetsLoading, setPetAssetsLoading] = useState(false);
	const [petItems, setPetItems] = useState<PetItemView[]>([]);
	const [petItemCategories, setPetItemCategories] = useState<PetItemCategorySpec[]>([
		...DEFAULT_BUILTIN_ITEM_CATEGORIES,
	]);
	const [itemsDirty, setItemsDirty] = useState(false);
	const [selectedItemId, setSelectedItemId] = useState("");
	const [animations, setAnimations] = useState<PetAnimationView[]>([]);
	const [animationsDirty, setAnimationsDirty] = useState(false);
	const [labelsDirty, setLabelsDirty] = useState(false);

	const [petStateVars, setPetStateVars] = useState<PetStateVarSpec[]>([]);
	const [petRules, setPetRules] = useState<PetInteractionRule[]>([]);
	const [petRulesVersionTag, setPetRulesVersionTag] = useState("");
	const [petRulesLoading, setPetRulesLoading] = useState(false);
	const [rulesDirty, setRulesDirty] = useState(false);
	const [statesDirty, setStatesDirty] = useState(false);
	const [rulesWriteBusy, setRulesWriteBusy] = useState(false);
	const [statesResetNonce, setStatesResetNonce] = useState(0);
	const [ruleJumpCommand, setRuleJumpCommand] = useState<RuleJumpCommand | null>(null);
	const [activeVoicePack, setActiveVoicePack] = useState<VoicePackView | null>(null);

	const ruleJumpSeqRef = useRef(0);
	const petAssetsAbortRef = useRef<AbortController | null>(null);
	const petAssetsSeqRef = useRef(0);
	const ruleDataAbortRef = useRef<AbortController | null>(null);
	const ruleDataSeqRef = useRef(0);
	const loadAbortRef = useRef<AbortController | null>(null);
	const loadSeqRef = useRef(0);

	const selectedModel = useMemo(
		() => models.find((m) => m.id === selectedId) ?? models[0] ?? null,
		[models, selectedId],
	);
	const selectedCharacterId = selectedModel?.id ?? "";
	const charApi = useMemo(() => api.forCharacter(selectedCharacterId), [api, selectedCharacterId]);
	const activeModelName = useMemo(
		() => models.find((m) => m.id === activeModelId)?.name ?? "默认形象",
		[models, activeModelId],
	);

	const updateModelInState = useCallback((updated: Live2DModelView) => {
		setModels((prev) =>
			prev.map((item) =>
				item.id === updated.id ? updated : updated.active ? { ...item, active: false } : item,
			),
		);
	}, []);

	const loadModels = useCallback(
		async (preferredSelectId?: string) => {
			loadAbortRef.current?.abort();
			const ctrl = new AbortController();
			loadAbortRef.current = ctrl;
			const seq = ++loadSeqRef.current;

			setLoading(true);
			try {
				const res = await api.listStudioLive2D(ctrl.signal);
				if (ctrl.signal.aborted || seq !== loadSeqRef.current) {
					return;
				}
				setActiveModelId(res.activeModelId);
				setModels(res.items);
				setSelectedId((prev) => {
					const target = preferredSelectId ?? prev;
					if (target && res.items.some((item) => item.id === target)) {
						return target;
					}
					if (res.items.some((item) => item.id === res.activeModelId)) {
						return res.activeModelId;
					}
					return res.items[0]?.id ?? "";
				});
			} catch (err) {
				if (ctrl.signal.aborted || (err instanceof DOMException && err.name === "AbortError")) {
					return;
				}
				if (seq === loadSeqRef.current) {
					setFeedback({
						ok: false,
						text: err instanceof Error ? err.message : "加载 Live2D 模型库失败",
					});
				}
			} finally {
				if (!ctrl.signal.aborted && seq === loadSeqRef.current) {
					setLoading(false);
				}
			}
		},
		[api, setFeedback],
	);

	const loadPetAssets = useCallback(async () => {
		petAssetsAbortRef.current?.abort();
		const ctrl = new AbortController();
		petAssetsAbortRef.current = ctrl;
		const seq = ++petAssetsSeqRef.current;

		setPetAssetsLoading(true);
		try {
			const [itemsRes, animRes] = await Promise.all([
				charApi.listPetItems(ctrl.signal),
				charApi.listPetAnimations(ctrl.signal),
			]);
			if (ctrl.signal.aborted || seq !== petAssetsSeqRef.current) {
				return;
			}
			setPetItems(itemsRes.items);
			setPetItemCategories(
				itemsRes.categories && itemsRes.categories.length > 0
					? itemsRes.categories
					: [...DEFAULT_BUILTIN_ITEM_CATEGORIES],
			);
			setSelectedItemId((prev) =>
				prev && itemsRes.items.some((item) => item.id === prev)
					? prev
					: (itemsRes.items[0]?.id ?? ""),
			);
			setAnimations(animRes.items);
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") {
				return;
			}
			if (seq === petAssetsSeqRef.current) {
				setFeedback({
					ok: false,
					text: err instanceof Error ? err.message : "加载桌宠素材库失败",
				});
			}
		} finally {
			if (!ctrl.signal.aborted && seq === petAssetsSeqRef.current) {
				setPetAssetsLoading(false);
			}
		}
	}, [charApi, setFeedback]);

	const loadRuleWorkbenchData = useCallback(async (): Promise<boolean> => {
		ruleDataAbortRef.current?.abort();
		const ctrl = new AbortController();
		ruleDataAbortRef.current = ctrl;
		const seq = ++ruleDataSeqRef.current;

		setPetRulesLoading(true);
		try {
			const [rulesRes, voicePackRes] = await Promise.allSettled([
				charApi.getPetRules(ctrl.signal),
				api.getActiveVoicePack(ctrl.signal),
			]);
			if (ctrl.signal.aborted || seq !== ruleDataSeqRef.current) {
				return false;
			}
			let rulesOk = false;
			if (rulesRes.status === "fulfilled") {
				const loadedVars = rulesRes.value.stateVars ?? [];
				const loadedRules = rulesRes.value.rules;
				setPetStateVars(loadedVars);
				setPetRules(loadedRules);
				setPetRulesVersionTag(rulesRes.value.versionTag);
				rulesOk = true;
			} else if (
				!(rulesRes.reason instanceof DOMException && rulesRes.reason.name === "AbortError")
			) {
				setFeedback({
					ok: false,
					text: rulesRes.reason instanceof Error ? rulesRes.reason.message : "加载交互规则失败",
				});
			}
			if (voicePackRes.status === "fulfilled") {
				setActiveVoicePack(voicePackRes.value);
			}
			return rulesOk;
		} finally {
			if (!ctrl.signal.aborted && seq === ruleDataSeqRef.current) {
				setPetRulesLoading(false);
			}
		}
	}, [api, charApi, setFeedback]);

	useEffect(() => {
		void preloadLive2DRenderer();
		void loadModels();
		return () => {
			loadAbortRef.current?.abort();
		};
	}, [loadModels]);

	// Reload per-character isolated items, animations, and interaction rules whenever the selected character changes.
	useEffect(() => {
		resetCharacterOverlays();
		setItemsDirty(false);
		setAnimationsDirty(false);
		setRulesDirty(false);
		setStatesDirty(false);
		setLabelsDirty(false);
		setRulesWriteBusy(false);
		void loadPetAssets();
		void loadRuleWorkbenchData();
		return () => {
			petAssetsAbortRef.current?.abort();
			ruleDataAbortRef.current?.abort();
		};
	}, [loadPetAssets, loadRuleWorkbenchData, resetCharacterOverlays]);

	// Refresh active voice pack metadata whenever entering the rules tab so newly synthesized lines show up immediately.
	useEffect(() => {
		if (rightTab !== "rules") {
			return;
		}
		const ctrl = new AbortController();
		void api
			.getActiveVoicePack(ctrl.signal)
			.then((vp) => {
				if (!ctrl.signal.aborted) {
					setActiveVoicePack(vp);
				}
			})
			.catch(() => {
				// Active voice pack metadata is optional for graceful rule preview; ignore transient errors.
			});
		return () => {
			ctrl.abort();
		};
	}, [api, rightTab]);

	const handleRulesSaved = useCallback((res: PetRuleListResponse) => {
		const nextVars = res.stateVars ?? [];
		setPetStateVars(nextVars);
		setPetRules(res.rules);
		setPetRulesVersionTag(res.versionTag);
	}, []);

	const handleRulesResetCompleted = useCallback(() => {
		setStatesDirty(false);
		setStatesResetNonce((n) => n + 1);
	}, []);

	const handleOpenRuleById = useCallback((ruleId: string) => {
		ruleJumpSeqRef.current += 1;
		setRuleJumpCommand({
			nonce: ruleJumpSeqRef.current,
			kind: "select_rule",
			ruleId,
		});
	}, []);

	return {
		activeModelId,
		setActiveModelId,
		models,
		selectedId,
		setSelectedId,
		selectedModel,
		selectedCharacterId,
		charApi,
		activeModelName,
		loading,
		updateModelInState,
		loadModels,
		petAssetsLoading,
		petItems,
		setPetItems,
		petItemCategories,
		setPetItemCategories,
		itemsDirty,
		setItemsDirty,
		selectedItemId,
		setSelectedItemId,
		animations,
		setAnimations,
		animationsDirty,
		setAnimationsDirty,
		labelsDirty,
		setLabelsDirty,
		loadPetAssets,
		petStateVars,
		petRules,
		petRulesVersionTag,
		petRulesLoading,
		rulesDirty,
		setRulesDirty,
		statesDirty,
		setStatesDirty,
		rulesWriteBusy,
		setRulesWriteBusy,
		statesResetNonce,
		ruleJumpCommand,
		activeVoicePack,
		loadRuleWorkbenchData,
		handleRulesSaved,
		handleRulesResetCompleted,
		handleOpenRuleById,
	};
}
