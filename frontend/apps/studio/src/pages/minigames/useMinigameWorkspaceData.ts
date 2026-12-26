import {
	type Live2DModelView,
	MINIGAME_DEFAULT_GLOBAL_THROTTLE_MS,
	type MinigameCustomReaction,
	type MinigameEventBinding,
	type MinigameView,
	type PetAnimationView,
	type PetInteractionRule,
	type StudioApiClient,
	type VoicePackView,
	isRuleSupportedForMinigame,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useConfirm } from "../../components/StudioConfirmDialog";
import {
	type MinigameActivePickerState,
	buildInitialExpandedEventKeys,
	buildInitialTextOverridesMap,
	createDefaultBindingForEvent,
	mergeBindingsDraft,
	serializeBindingsDraft,
} from "./minigamePageHelpers";
import { useMinigameRuntimeBridge } from "./useMinigameRuntimeBridge";

export interface MinigameWorkspaceBridge {
	isMounted: () => boolean;
	getGames: () => readonly MinigameView[];
	getSelectedGameId: () => string;
	getSelectedModelId: () => string;
	getBusyGameId: () => string | null;
	setBusyGameId: (id: string | null) => void;
	captureStateSaveEpoch: () => Map<string, number>;
	upsertGameView: (
		updated: MinigameView,
		epochAtStart: ReadonlyMap<string, number>,
		opts?: { sort?: boolean },
	) => void;
	replaceGames: (updater: (prev: MinigameView[]) => MinigameView[]) => void;
	selectGame: (id: string) => void;
	applyTextOverrides: (texts: Record<string, string>, savedSig: string) => void;
	hydrateSelectedGameDrafts: (game: MinigameView | null) => void;
	confirmDiscardDirty: () => Promise<boolean>;
}

export interface UseMinigameWorkspaceDataOptions {
	rootApi: StudioApiClient;
	onDirtyChange?: (dirty: boolean) => void;
	onFeedback: (fb: { ok: boolean; text: string } | null) => void;
	onResetStageEcho: () => void;
}

export function useMinigameWorkspaceData({
	rootApi,
	onDirtyChange,
	onFeedback,
	onResetStageEcho,
}: UseMinigameWorkspaceDataOptions) {
	const confirm = useConfirm();

	const [selectedModel, setSelectedModel] = useState<Live2DModelView | null>(null);
	const [selectedModelId, setSelectedModelId] = useState<string>("");
	const [games, setGames] = useState<MinigameView[]>([]);
	const [selectedGameId, setSelectedGameId] = useState<string>("");
	const [loading, setLoading] = useState(true);

	const [petRules, setPetRules] = useState<PetInteractionRule[]>([]);
	const [petAnimations, setPetAnimations] = useState<PetAnimationView[]>([]);
	const [voicePack, setVoicePack] = useState<VoicePackView | null>(null);

	const [expandedEventKeys, setExpandedEventKeys] = useState<Record<string, boolean>>({});
	const [draftThrottleMs, setDraftThrottleMs] = useState<number>(
		MINIGAME_DEFAULT_GLOBAL_THROTTLE_MS,
	);
	const [draftBindings, setDraftBindings] = useState<MinigameEventBinding[]>([]);
	const [savedBindingsSig, setSavedBindingsSig] = useState<string>("");
	const [savingBindings, setSavingBindings] = useState(false);
	const savingBindingsRef = useRef(false);
	const [activePicker, setActivePicker] = useState<MinigameActivePickerState>(null);

	const [draftTexts, setDraftTexts] = useState<Record<string, string>>({});
	const [savedTextsSig, setSavedTextsSig] = useState<string>("");
	const [gameActionBusyId, setGameActionBusyId] = useState<string | null>(null);
	const gameActionBusyIdRef = useRef<string | null>(null);

	const mountedRef = useRef(true);
	const loadSeqRef = useRef(0);
	const loadAbortRef = useRef<AbortController | null>(null);
	const gamesRef = useRef(games);
	gamesRef.current = games;
	const selectedGameIdRef = useRef(selectedGameId);
	selectedGameIdRef.current = selectedGameId;
	const selectedModelIdRef = useRef(selectedModelId);
	selectedModelIdRef.current = selectedModelId;
	const onFeedbackRef = useRef(onFeedback);
	onFeedbackRef.current = onFeedback;
	const onResetStageEchoRef = useRef(onResetStageEcho);
	onResetStageEchoRef.current = onResetStageEcho;

	useEffect(() => {
		mountedRef.current = true;
		return () => {
			mountedRef.current = false;
		};
	}, []);

	const scopedApi = useMemo(
		() => rootApi.forCharacter(selectedModelId),
		[rootApi, selectedModelId],
	);

	const selectedGame = useMemo(
		() => games.find((g) => g.id === selectedGameId) ?? games[0] ?? null,
		[games, selectedGameId],
	);

	const getBusyGameId = useCallback(() => gameActionBusyIdRef.current, []);
	const setBusyGameId = useCallback((id: string | null) => {
		gameActionBusyIdRef.current = id;
		if (mountedRef.current) {
			setGameActionBusyId(id);
		}
	}, []);

	const runtimeBridge = useMinigameRuntimeBridge({
		rootApi,
		scopedApi,
		confirm,
		selectedGame,
		selectedModelIdRef,
		mountedRef,
		getBusyGameId,
		setBusyGameId,
		setGames,
		onFeedback,
		onFeedbackRef,
	});
	const { captureStateSaveEpoch, mergeRefreshedGames, upsertGameView } = runtimeBridge;

	const bindingsDirty = useMemo(() => {
		if (!selectedGame) return false;
		return serializeBindingsDraft(draftThrottleMs, draftBindings) !== savedBindingsSig;
	}, [selectedGame, draftThrottleMs, draftBindings, savedBindingsSig]);

	const textsDirty = useMemo(() => {
		if (!selectedGame || selectedGame.overrides.texts.length === 0) return false;
		return JSON.stringify(draftTexts) !== savedTextsSig;
	}, [selectedGame, draftTexts, savedTextsSig]);

	const pageDirty = bindingsDirty || textsDirty;
	const pageDirtyRef = useRef(pageDirty);
	pageDirtyRef.current = pageDirty;

	useEffect(() => {
		onDirtyChange?.(pageDirty);
	}, [pageDirty, onDirtyChange]);

	const hydrateSelectedGameDrafts = useCallback((game: MinigameView | null) => {
		setActivePicker(null);
		if (!game) {
			setDraftThrottleMs(MINIGAME_DEFAULT_GLOBAL_THROTTLE_MS);
			setDraftBindings([]);
			setSavedBindingsSig("");
			setDraftTexts({});
			setSavedTextsSig("");
			setExpandedEventKeys({});
			return;
		}
		const merged = mergeBindingsDraft(game);
		setDraftThrottleMs(merged.globalThrottleMs);
		setDraftBindings(merged.bindings);
		setSavedBindingsSig(serializeBindingsDraft(merged.globalThrottleMs, merged.bindings));

		const textMap = buildInitialTextOverridesMap(game);
		setDraftTexts(textMap);
		setSavedTextsSig(JSON.stringify(textMap));
		setExpandedEventKeys(buildInitialExpandedEventKeys(game, merged.bindings));
	}, []);

	const loadWorkspace = useCallback(
		async (preferredGameId?: string) => {
			loadAbortRef.current?.abort();
			const ctrl = new AbortController();
			loadAbortRef.current = ctrl;
			const seq = ++loadSeqRef.current;
			const saveEpochAtStart = captureStateSaveEpoch();
			setLoading(true);

			try {
				const live2dRes = await rootApi.listStudioLive2D(ctrl.signal);
				if (ctrl.signal.aborted || seq !== loadSeqRef.current) return;
				const modelList = live2dRes.items ?? [];
				const activeModel =
					(live2dRes.activeModelId
						? modelList.find((m) => m.id === live2dRes.activeModelId)
						: undefined) ??
					modelList.find((m) => m.active) ??
					modelList[0] ??
					null;
				const resolvedModelId = activeModel?.id ?? "";
				setSelectedModel(activeModel);
				setSelectedModelId(resolvedModelId);

				const activeScoped = rootApi.forCharacter(resolvedModelId);
				const [gamesRes, rulesRes, animsRes, activeVoicePackRes] = await Promise.all([
					activeScoped.listStudioMinigames(ctrl.signal),
					activeScoped.getPetRules(ctrl.signal).catch(() => null),
					activeScoped.listPetAnimations(ctrl.signal).catch(() => null),
					rootApi.getActiveVoicePack(ctrl.signal).catch(() => null),
				]);
				if (ctrl.signal.aborted || seq !== loadSeqRef.current) return;

				const loadedGames = gamesRes.items ?? [];
				mergeRefreshedGames(loadedGames, saveEpochAtStart);
				setPetRules(rulesRes?.rules ?? []);
				setPetAnimations(animsRes?.items ?? []);
				setVoicePack(activeVoicePackRes);

				const targetGameId =
					(preferredGameId && loadedGames.some((g) => g.id === preferredGameId)
						? preferredGameId
						: "") ||
					loadedGames[0]?.id ||
					"";
				setSelectedGameId(targetGameId);
				const targetGame = loadedGames.find((g) => g.id === targetGameId) ?? null;
				hydrateSelectedGameDrafts(targetGame);
				onResetStageEchoRef.current();
			} catch (err) {
				if (err instanceof DOMException && err.name === "AbortError") return;
				onFeedbackRef.current({
					ok: false,
					text: err instanceof Error ? err.message : "加载小游戏工作台失败",
				});
			} finally {
				if (seq === loadSeqRef.current) setLoading(false);
			}
		},
		[rootApi, hydrateSelectedGameDrafts, captureStateSaveEpoch, mergeRefreshedGames],
	);

	useEffect(() => {
		void loadWorkspace();
		return () => {
			loadAbortRef.current?.abort();
		};
	}, [loadWorkspace]);

	const performanceAnimations = useMemo(
		() =>
			petAnimations.filter((a) => a.kind === "live2d_performance" || a.kind === "pose_override"),
		[petAnimations],
	);
	const voiceSlotsByKey = useMemo(
		() => new Map((voicePack?.slots ?? []).map((s) => [s.slot, s])),
		[voicePack],
	);
	const animationsById = useMemo(
		() => new Map(petAnimations.map((a) => [a.id, a])),
		[petAnimations],
	);
	const rulesById = useMemo(() => new Map(petRules.map((r) => [r.id, r])), [petRules]);
	const performOnlyRules = useMemo(
		() => petRules.filter((r) => isRuleSupportedForMinigame(r)),
		[petRules],
	);

	const confirmDiscardDirty = useCallback(async (): Promise<boolean> => {
		if (!pageDirtyRef.current) return true;
		return confirm({
			title: "放弃未保存草稿",
			message: "当前小游戏有未保存的绑定或文案草稿，继续操作会丢失草稿，确定吗？",
			confirmLabel: "确定继续",
			tone: "warning",
		});
	}, [confirm]);

	const workspaceBridge = useMemo<MinigameWorkspaceBridge>(
		() => ({
			isMounted: () => mountedRef.current,
			getGames: () => gamesRef.current,
			getSelectedGameId: () => selectedGameIdRef.current,
			getSelectedModelId: () => selectedModelIdRef.current,
			getBusyGameId,
			setBusyGameId,
			captureStateSaveEpoch,
			upsertGameView,
			replaceGames: (updater) => {
				setGames((prev) => updater(prev));
			},
			selectGame: (id) => {
				setSelectedGameId(id);
			},
			applyTextOverrides: (texts, savedSig) => {
				setDraftTexts(texts);
				setSavedTextsSig(savedSig);
			},
			hydrateSelectedGameDrafts,
			confirmDiscardDirty,
		}),
		[
			getBusyGameId,
			setBusyGameId,
			captureStateSaveEpoch,
			upsertGameView,
			hydrateSelectedGameDrafts,
			confirmDiscardDirty,
		],
	);

	async function handleSelectGame(nextId: string) {
		if (nextId === selectedGame?.id) return;
		if (!(await confirmDiscardDirty())) return;
		setSelectedGameId(nextId);
		onResetStageEcho();
		const target = gamesRef.current.find((g) => g.id === nextId) ?? null;
		hydrateSelectedGameDrafts(target);
	}

	function updateBinding(
		eventKey: string,
		updater: (prev: MinigameEventBinding) => MinigameEventBinding,
	) {
		setDraftBindings((prev) => {
			if (prev.some((b) => b.eventKey === eventKey)) {
				return prev.map((b) => (b.eventKey === eventKey ? updater(b) : b));
			}
			const spec = selectedGame?.events.find((ev) => ev.key === eventKey);
			if (!spec) return prev;
			return [...prev, updater(createDefaultBindingForEvent(spec))];
		});
	}

	function updateCustomReaction(eventKey: string, patch: Partial<MinigameCustomReaction>) {
		updateBinding(eventKey, (b) => ({
			...b,
			mode: "custom",
			custom: {
				durationMs: 3200,
				...b.custom,
				...patch,
			},
		}));
	}

	async function handleSaveBindings() {
		if (!selectedGame || savingBindingsRef.current) return;
		for (const b of draftBindings) {
			if (!b.enabled || b.mode !== "rule" || !b.ruleId) continue;
			const matched = rulesById.get(b.ruleId);
			if (matched && !isRuleSupportedForMinigame(matched)) {
				const evLabel =
					selectedGame.events.find((spec) => spec.key === b.eventKey)?.label ?? b.eventKey;
				onFeedback({
					ok: false,
					text: `事件「${evLabel}」绑定的规则「${matched.name}」包含持续互动或桌面移动步骤，无法作为小游戏陪玩反应，请改选纯播片规则后再保存`,
				});
				return;
			}
		}
		const targetGame = selectedGame;
		const targetModelId = selectedModelId;
		savingBindingsRef.current = true;
		setSavingBindings(true);
		onFeedback(null);
		try {
			const saved = await scopedApi.saveStudioMinigameBindings(targetGame.id, {
				globalThrottleMs: draftThrottleMs,
				bindings: draftBindings,
			});
			if (!mountedRef.current || selectedModelIdRef.current !== targetModelId) return;
			const latestGame = gamesRef.current.find((g) => g.id === targetGame.id) ?? targetGame;
			setGames((prev) => prev.map((g) => (g.id === targetGame.id ? { ...g, bindings: saved } : g)));
			if (
				selectedGameIdRef.current === targetGame.id &&
				latestGame.versionTag === targetGame.versionTag
			) {
				const merged = mergeBindingsDraft({ ...latestGame, bindings: saved });
				setDraftThrottleMs(merged.globalThrottleMs);
				setDraftBindings(merged.bindings);
				setSavedBindingsSig(serializeBindingsDraft(merged.globalThrottleMs, merged.bindings));
			}
			onFeedback({
				ok: true,
				text: `已保存「${targetGame.name}」在角色「${selectedModel?.name ?? targetModelId}」下的陪玩绑定，桌宠端已同步生效`,
			});
		} catch (err) {
			if (!mountedRef.current) return;
			onFeedback({
				ok: false,
				text: err instanceof Error ? err.message : "保存陪玩绑定失败",
			});
		} finally {
			savingBindingsRef.current = false;
			if (mountedRef.current) setSavingBindings(false);
		}
	}

	return {
		confirm,
		workspaceBridge,
		gameActionBusyId,
		selectedModel,
		selectedModelId,
		scopedApi,
		games,
		selectedGame,
		loading,
		petAnimations,
		voicePack,
		performanceAnimations,
		voiceSlotsByKey,
		animationsById,
		rulesById,
		performOnlyRules,
		expandedEventKeys,
		setExpandedEventKeys,
		draftThrottleMs,
		setDraftThrottleMs,
		draftBindings,
		savingBindings,
		activePicker,
		setActivePicker,
		draftTexts,
		setDraftTexts,
		bindingsDirty,
		textsDirty,
		loadWorkspace,
		confirmDiscardDirty,
		handleSelectGame,
		updateBinding,
		updateCustomReaction,
		handleSaveBindings,
		handleIframeReportScore: runtimeBridge.handleIframeReportScore,
		handleIframeSaveState: runtimeBridge.handleIframeSaveState,
		waitForStateIdle: runtimeBridge.waitForStateIdle,
		handleResetScore: runtimeBridge.handleResetScore,
	};
}
