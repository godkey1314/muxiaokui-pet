import { MinigameStateSaveQueue, type MinigameView, type StudioApiClient } from "@muxiaokui/shared";
import { type Dispatch, type RefObject, type SetStateAction, useCallback, useRef } from "react";
import type { StudioConfirmFn } from "../../components/StudioConfirmDialog";

export interface UseMinigameRuntimeBridgeOptions {
	rootApi: StudioApiClient;
	scopedApi: StudioApiClient;
	confirm: StudioConfirmFn;
	selectedGame: MinigameView | null;
	selectedModelIdRef: RefObject<string>;
	mountedRef: RefObject<boolean>;
	getBusyGameId: () => string | null;
	setBusyGameId: (id: string | null) => void;
	setGames: Dispatch<SetStateAction<MinigameView[]>>;
	onFeedback: (fb: { ok: boolean; text: string } | null) => void;
	onFeedbackRef: RefObject<(fb: { ok: boolean; text: string } | null) => void>;
}

export function useMinigameRuntimeBridge({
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
}: UseMinigameRuntimeBridgeOptions) {
	const stateSaveQueueRef = useRef(new MinigameStateSaveQueue());

	const captureStateSaveEpoch = useCallback(
		() => stateSaveQueueRef.current.captureRefreshEpoch(),
		[],
	);

	const mergeRefreshedGames = useCallback(
		(loadedGames: readonly MinigameView[], epochAtStart: ReadonlyMap<string, number>) => {
			setGames((prev) =>
				stateSaveQueueRef.current.mergeRefreshedList(loadedGames, prev, epochAtStart),
			);
		},
		[setGames],
	);

	const upsertGameView = useCallback(
		(
			updated: MinigameView,
			epochAtStart: ReadonlyMap<string, number>,
			opts?: { sort?: boolean },
		) => {
			setGames((prev) => {
				const [merged] = stateSaveQueueRef.current.mergeRefreshedList(
					[updated],
					prev,
					epochAtStart,
				);
				if (!merged) return prev;
				const exists = prev.some((g) => g.id === merged.id);
				const next = exists
					? prev.map((g) => (g.id === merged.id ? merged : g))
					: [...prev, merged];
				return opts?.sort
					? [...next].sort((a, b) =>
							a.builtin !== b.builtin ? (a.builtin ? -1 : 1) : a.id.localeCompare(b.id),
						)
					: next;
			});
		},
		[setGames],
	);

	const waitForStateIdle = useCallback(
		(gameId: string) => stateSaveQueueRef.current.waitForIdle(gameId),
		[],
	);

	const handleIframeReportScore = useCallback(
		(score: number, meta: Record<string, unknown>) => {
			if (!selectedGame) return;
			const targetModelId = selectedModelIdRef.current;
			void scopedApi
				.reportMinigameScore(selectedGame.id, { score, meta })
				.then((res) => {
					if (!mountedRef.current || selectedModelIdRef.current !== targetModelId) return;
					setGames((prev) =>
						prev.map((g) => (g.id === res.gameId ? { ...g, record: res.record } : g)),
					);
					if (res.isNewRecord) {
						onFeedbackRef.current({
							ok: true,
							text: `刷新本地最高分：${res.record.bestScore} 分！`,
						});
					}
				})
				.catch((err) => {
					if (!mountedRef.current || selectedModelIdRef.current !== targetModelId) return;
					onFeedbackRef.current({
						ok: false,
						text: err instanceof Error ? err.message : "上报分数失败",
					});
				});
		},
		[selectedGame, scopedApi, selectedModelIdRef, mountedRef, setGames, onFeedbackRef],
	);

	// `/api/minigames/{id}/state` is game-scoped (character-independent); bind gameId from the
	// iframe message directly so switching selectedGame or character can never cross-write.
	const handleIframeSaveState = useCallback(
		(gameId: string, key: string, value: unknown) => {
			void stateSaveQueueRef.current.enqueue(
				gameId,
				() => rootApi.saveMinigameState(gameId, { key, value }),
				(res) => {
					if (!mountedRef.current) return;
					setGames((prev) =>
						prev.map((g) => (g.id === res.gameId ? { ...g, state: res.state } : g)),
					);
				},
				(err) => {
					if (!mountedRef.current) return;
					onFeedbackRef.current({
						ok: false,
						text: err instanceof Error ? err.message : "保存小游戏存档失败",
					});
				},
			);
		},
		[rootApi, mountedRef, setGames, onFeedbackRef],
	);

	async function handleResetScore() {
		if (!selectedGame || getBusyGameId() !== null) return;
		const targetGame = selectedGame;
		const targetModelId = selectedModelIdRef.current;
		const ok = await confirm({
			title: "清空历史纪录",
			message: `确定清空「${targetGame.name}」的本地最高分和游玩次数纪录吗？`,
			confirmLabel: "确认清空",
			tone: "danger",
		});
		if (
			!ok ||
			!mountedRef.current ||
			selectedModelIdRef.current !== targetModelId ||
			getBusyGameId() !== null
		) {
			return;
		}
		setBusyGameId(targetGame.id);
		try {
			const rec = await rootApi.forCharacter(targetModelId).resetStudioMinigameScore(targetGame.id);
			if (!mountedRef.current || selectedModelIdRef.current !== targetModelId) return;
			setGames((prev) => prev.map((g) => (g.id === targetGame.id ? { ...g, record: rec } : g)));
			onFeedback({ ok: true, text: `已清空「${targetGame.name}」历史纪录` });
		} catch (err) {
			if (!mountedRef.current || selectedModelIdRef.current !== targetModelId) return;
			onFeedback({
				ok: false,
				text: err instanceof Error ? err.message : "清空纪录失败",
			});
		} finally {
			setBusyGameId(null);
		}
	}

	return {
		captureStateSaveEpoch,
		mergeRefreshedGames,
		upsertGameView,
		waitForStateIdle,
		handleIframeReportScore,
		handleIframeSaveState,
		handleResetScore,
	};
}
