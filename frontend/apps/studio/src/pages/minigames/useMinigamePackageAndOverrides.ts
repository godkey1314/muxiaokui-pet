import {
	ApiClientError,
	type MinigameDiagnosticIssue,
	type MinigameView,
	type StudioApiClient,
} from "@muxiaokui/shared";
import type { ChangeEvent } from "react";
import { useRef, useState } from "react";
import type { StudioConfirmFn } from "../../components/StudioConfirmDialog";
import { downloadAssetFrame } from "../../components/pet/AssetFramesInspector";
import { formatFileSize } from "../../utils/format";
import { buildInitialTextOverridesMap, triggerMinigameBlobDownload } from "./minigamePageHelpers";
import type { MinigameWorkspaceBridge } from "./useMinigameWorkspaceData";

export interface UseMinigamePackageAndOverridesOptions {
	rootApi: StudioApiClient;
	scopedApi: StudioApiClient;
	confirm: StudioConfirmFn;
	loading: boolean;
	selectedModelId: string;
	selectedGame: MinigameView | null;
	draftTexts: Record<string, string>;
	workspace: MinigameWorkspaceBridge;
	onResetStageEcho: () => void;
	onFeedback: (fb: { ok: boolean; text: string } | null) => void;
}

export function useMinigamePackageAndOverrides({
	rootApi,
	scopedApi,
	confirm,
	loading,
	selectedModelId,
	selectedGame,
	draftTexts,
	workspace,
	onResetStageEcho,
	onFeedback,
}: UseMinigamePackageAndOverridesOptions) {
	const [importDiagnostics, setImportDiagnostics] = useState<MinigameDiagnosticIssue[]>([]);
	const [importBusy, setImportBusy] = useState(false);
	const importBusyRef = useRef(false);
	const [downloadingTemplate, setDownloadingTemplate] = useState(false);

	const [savingTexts, setSavingTexts] = useState(false);
	const savingTextsRef = useRef(false);
	const [uploadingSlotKey, setUploadingSlotKey] = useState<string | null>(null);
	const uploadingSlotKeyRef = useRef<string | null>(null);
	const [coverBusy, setCoverBusy] = useState(false);
	const coverBusyRef = useRef(false);
	const [downloadingSlotKey, setDownloadingSlotKey] = useState<string | null>(null);
	const downloadingSlotKeyRef = useRef<string | null>(null);
	const [exportingGameId, setExportingGameId] = useState<string | null>(null);
	const exportingGameRef = useRef(false);

	async function handleToggleGameEnabled(game: MinigameView) {
		if (workspace.getBusyGameId() !== null) return;
		const targetModelId = selectedModelId;
		const saveEpoch = workspace.captureStateSaveEpoch();
		workspace.setBusyGameId(game.id);
		onFeedback(null);
		try {
			const updated = await scopedApi.updateStudioMinigame(game.id, { enabled: !game.enabled });
			if (!workspace.isMounted() || workspace.getSelectedModelId() !== targetModelId) return;
			workspace.upsertGameView(updated, saveEpoch);
			onFeedback({
				ok: true,
				text: updated.enabled ? `已启用「${updated.name}」` : `已隐藏「${updated.name}」`,
			});
		} catch (err) {
			if (!workspace.isMounted() || workspace.getSelectedModelId() !== targetModelId) return;
			onFeedback({
				ok: false,
				text: err instanceof Error ? err.message : "切换小游戏状态失败",
			});
		} finally {
			workspace.setBusyGameId(null);
		}
	}

	async function handleDeleteGame(game: MinigameView) {
		if (game.builtin || workspace.getBusyGameId() !== null) return;
		const ok = await confirm({
			title: "永久删除小游戏",
			message: `确定永久删除小游戏「${game.name}」及其自定义换肤素材吗？`,
			confirmLabel: "永久删除",
			tone: "danger",
		});
		if (!ok || !workspace.isMounted() || workspace.getBusyGameId() !== null) return;
		const targetModelId = workspace.getSelectedModelId();
		workspace.setBusyGameId(game.id);
		onFeedback(null);
		try {
			await rootApi.forCharacter(targetModelId).deleteStudioMinigame(game.id);
			if (!workspace.isMounted() || workspace.getSelectedModelId() !== targetModelId) return;
			const nextGame = workspace.getGames().find((g) => g.id !== game.id) ?? null;
			workspace.replaceGames((prev) => prev.filter((g) => g.id !== game.id));
			if (workspace.getSelectedGameId() === game.id) {
				onResetStageEcho();
				workspace.selectGame(nextGame?.id ?? "");
				workspace.hydrateSelectedGameDrafts(nextGame);
			}
			onFeedback({ ok: true, text: `已删除小游戏「${game.name}」` });
		} catch (err) {
			if (!workspace.isMounted() || workspace.getSelectedModelId() !== targetModelId) return;
			onFeedback({
				ok: false,
				text: err instanceof Error ? err.message : "删除小游戏失败",
			});
		} finally {
			workspace.setBusyGameId(null);
		}
	}

	async function handleExportGame(game: MinigameView) {
		if (game.builtin || exportingGameRef.current) return;
		const targetModelId = workspace.getSelectedModelId();
		exportingGameRef.current = true;
		setExportingGameId(game.id);
		onFeedback(null);
		try {
			const { blob, filename } = await rootApi.exportStudioMinigameZip(game.id);
			if (!workspace.isMounted()) return;
			triggerMinigameBlobDownload(blob, filename, 1500);
			if (workspace.getSelectedModelId() === targetModelId) {
				onFeedback({
					ok: true,
					text: `已导出小游戏「${game.name}」压缩包 ${filename}（${formatFileSize(blob.size)}）`,
				});
			}
		} catch (err) {
			if (!workspace.isMounted() || workspace.getSelectedModelId() !== targetModelId) return;
			onFeedback({
				ok: false,
				text: err instanceof Error ? err.message : "导出小游戏失败",
			});
		} finally {
			exportingGameRef.current = false;
			if (workspace.isMounted()) setExportingGameId(null);
		}
	}

	async function executeImportAttempt(file: File, overwrite: boolean): Promise<void> {
		const targetModelId = workspace.getSelectedModelId();
		const saveEpoch = workspace.captureStateSaveEpoch();
		const res = await rootApi
			.forCharacter(targetModelId)
			.importStudioMinigameZip(file, { overwrite });
		if (!workspace.isMounted() || workspace.getSelectedModelId() !== targetModelId) return;
		workspace.upsertGameView(res.game, saveEpoch, { sort: true });
		workspace.selectGame(res.game.id);
		workspace.hydrateSelectedGameDrafts(res.game);
		onResetStageEcho();
		setImportDiagnostics(res.diagnostics ?? []);
		onFeedback({
			ok: true,
			text: overwrite
				? `已覆盖更新小游戏「${res.game.name}」（${res.game.id}），原有换肤、图标与匹配绑定已保留`
				: `已通过协议 v1 体检并导入小游戏「${res.game.name}」（${res.game.id}）`,
		});
	}

	async function handleImportZipChange(ev: ChangeEvent<HTMLInputElement>) {
		const file = ev.target.files?.[0];
		ev.target.value = "";
		if (!file || loading || importBusyRef.current) return;
		if (!(await workspace.confirmDiscardDirty()) || !workspace.isMounted() || importBusyRef.current)
			return;

		importBusyRef.current = true;
		setImportBusy(true);
		onFeedback(null);
		setImportDiagnostics([]);
		try {
			try {
				await executeImportAttempt(file, false);
			} catch (err) {
				if (!workspace.isMounted()) return;
				if (
					err instanceof ApiClientError &&
					err.status === 409 &&
					err.code === "MINIGAME_ALREADY_EXISTS"
				) {
					const ok = await confirm({
						title: "覆盖更新同名小游戏",
						message: `${err.message}\n\n是否直接覆盖更新？覆盖后将保留已有的自定义图标、L2 换肤/文案以及事件 key 仍匹配的陪玩绑定，新增事件会自动出现在右侧列表中。`,
						confirmLabel: "覆盖更新",
						tone: "warning",
					});
					if (!workspace.isMounted()) return;
					if (!ok) {
						onFeedback({ ok: false, text: "已取消覆盖更新，保留原有小游戏。" });
						return;
					}
					await executeImportAttempt(file, true);
					return;
				}
				throw err;
			}
		} catch (err) {
			if (!workspace.isMounted()) return;
			if (err instanceof ApiClientError && err.diagnostics && err.diagnostics.length > 0) {
				setImportDiagnostics(err.diagnostics);
			}
			onFeedback({
				ok: false,
				text: err instanceof Error ? err.message : "导入小游戏压缩包失败",
			});
		} finally {
			importBusyRef.current = false;
			if (workspace.isMounted()) setImportBusy(false);
		}
	}

	async function handleDownloadTemplate() {
		if (downloadingTemplate) return;
		const targetModelId = workspace.getSelectedModelId();
		setDownloadingTemplate(true);
		try {
			const blob = await rootApi.downloadStudioMinigameTemplateZip();
			if (!workspace.isMounted()) return;
			triggerMinigameBlobDownload(blob, "muxiaokui-minigame-template-v1.zip", 60_000);
			if (workspace.getSelectedModelId() === targetModelId) {
				onFeedback({
					ok: true,
					text: "已下载空白小游戏协议模板 muxiaokui-minigame-template-v1.zip",
				});
			}
		} catch (err) {
			if (!workspace.isMounted() || workspace.getSelectedModelId() !== targetModelId) return;
			onFeedback({
				ok: false,
				text: err instanceof Error ? err.message : "下载空白模板失败",
			});
		} finally {
			if (workspace.isMounted()) setDownloadingTemplate(false);
		}
	}

	async function runCoverMutation(
		mutate: (api: StudioApiClient, gameId: string) => Promise<MinigameView>,
		successText: (name: string) => string,
		fallbackErr: string,
	) {
		if (!selectedGame || coverBusyRef.current) return;
		const targetGame = selectedGame;
		const targetModelId = workspace.getSelectedModelId();
		const saveEpoch = workspace.captureStateSaveEpoch();
		coverBusyRef.current = true;
		setCoverBusy(true);
		onFeedback(null);
		try {
			const updated = await mutate(rootApi.forCharacter(targetModelId), targetGame.id);
			if (!workspace.isMounted() || workspace.getSelectedModelId() !== targetModelId) return;
			workspace.upsertGameView(updated, saveEpoch);
			onFeedback({ ok: true, text: successText(targetGame.name) });
		} catch (err) {
			if (!workspace.isMounted() || workspace.getSelectedModelId() !== targetModelId) return;
			onFeedback({ ok: false, text: err instanceof Error ? err.message : fallbackErr });
		} finally {
			coverBusyRef.current = false;
			if (workspace.isMounted()) setCoverBusy(false);
		}
	}

	async function handleUploadCover(file: File) {
		await runCoverMutation(
			(api, gameId) => api.uploadStudioMinigameCover(gameId, file),
			(name) => `已更新「${name}」游戏图标，桌宠头顶托盘已同步刷新`,
			"上传自定义游戏图标失败",
		);
	}

	async function handleResetCover() {
		await runCoverMutation(
			(api, gameId) => api.deleteStudioMinigameCover(gameId),
			(name) => `已恢复「${name}」默认游戏图标`,
			"恢复默认游戏图标失败",
		);
	}

	async function runAssetOverrideMutation(
		slotKey: string,
		mutate: () => Promise<MinigameView>,
		successText: string,
		fallbackErr: string,
	) {
		if (!selectedGame || uploadingSlotKeyRef.current !== null) return;
		const targetModelId = selectedModelId;
		const saveEpoch = workspace.captureStateSaveEpoch();
		uploadingSlotKeyRef.current = slotKey;
		setUploadingSlotKey(slotKey);
		onFeedback(null);
		try {
			const updated = await mutate();
			if (!workspace.isMounted() || workspace.getSelectedModelId() !== targetModelId) return;
			workspace.upsertGameView(updated, saveEpoch);
			onFeedback({ ok: true, text: successText });
		} catch (err) {
			if (!workspace.isMounted() || workspace.getSelectedModelId() !== targetModelId) return;
			onFeedback({ ok: false, text: err instanceof Error ? err.message : fallbackErr });
		} finally {
			uploadingSlotKeyRef.current = null;
			if (workspace.isMounted()) setUploadingSlotKey(null);
		}
	}

	async function handleUploadAssetOverride(slotKey: string, file: File) {
		if (!selectedGame) return;
		await runAssetOverrideMutation(
			slotKey,
			() => scopedApi.uploadStudioMinigameOverrideAsset(selectedGame.id, slotKey, file),
			`已替换素材槽位「${slotKey}」，试玩画框已热刷新`,
			"上传替换图片失败",
		);
	}

	async function handleResetAssetOverride(slotKey: string) {
		if (!selectedGame) return;
		await runAssetOverrideMutation(
			slotKey,
			() => scopedApi.deleteStudioMinigameOverrideAsset(selectedGame.id, slotKey),
			`已还原素材槽位「${slotKey}」为默认贴图`,
			"还原默认贴图失败",
		);
	}

	async function handleDownloadDefaultAsset(slotKey: string, url: string, defaultPath: string) {
		if (!selectedGame || downloadingSlotKeyRef.current !== null) return;
		const targetModelId = workspace.getSelectedModelId();
		downloadingSlotKeyRef.current = slotKey;
		setDownloadingSlotKey(slotKey);
		try {
			const baseName = defaultPath.split("/").pop() || `${slotKey}.png`;
			await downloadAssetFrame(url, `${selectedGame.id}_${baseName}`);
			if (!workspace.isMounted() || workspace.getSelectedModelId() !== targetModelId) return;
			onFeedback({ ok: true, text: `已下载参考原图「${baseName}」` });
		} catch (err) {
			if (!workspace.isMounted() || workspace.getSelectedModelId() !== targetModelId) return;
			onFeedback({ ok: false, text: err instanceof Error ? err.message : "下载原图失败" });
		} finally {
			downloadingSlotKeyRef.current = null;
			if (workspace.isMounted()) setDownloadingSlotKey(null);
		}
	}

	async function runTextOverridesMutation(
		mutate: (gameId: string) => Promise<MinigameView>,
		successText: string,
		fallbackErr: string,
	) {
		if (!selectedGame || savingTextsRef.current) return;
		const targetGameId = selectedGame.id;
		const targetModelId = selectedModelId;
		const saveEpoch = workspace.captureStateSaveEpoch();
		savingTextsRef.current = true;
		setSavingTexts(true);
		onFeedback(null);
		try {
			const updated = await mutate(targetGameId);
			if (!workspace.isMounted() || workspace.getSelectedModelId() !== targetModelId) return;
			workspace.upsertGameView(updated, saveEpoch);
			if (workspace.getSelectedGameId() === targetGameId) {
				const nextMap = buildInitialTextOverridesMap(updated);
				workspace.applyTextOverrides(nextMap, JSON.stringify(nextMap));
			}
			onFeedback({ ok: true, text: successText });
		} catch (err) {
			if (!workspace.isMounted() || workspace.getSelectedModelId() !== targetModelId) return;
			onFeedback({ ok: false, text: err instanceof Error ? err.message : fallbackErr });
		} finally {
			savingTextsRef.current = false;
			if (workspace.isMounted()) setSavingTexts(false);
		}
	}

	async function handleSaveTextOverrides() {
		await runTextOverridesMutation(
			(gameId) => scopedApi.updateStudioMinigameOverrideTexts(gameId, draftTexts),
			"已保存游戏文案替换，试玩画框已热刷新",
			"保存文案替换失败",
		);
	}

	async function handleResetAllTexts() {
		await runTextOverridesMutation(
			(gameId) => scopedApi.resetStudioMinigameOverrideTexts(gameId),
			"已还原全部游戏文案为默认值",
			"还原默认文案失败",
		);
	}

	return {
		importDiagnostics,
		setImportDiagnostics,
		importBusy,
		downloadingTemplate,
		savingTexts,
		uploadingSlotKey,
		coverBusy,
		downloadingSlotKey,
		exportingGameId,
		handleToggleGameEnabled,
		handleDeleteGame,
		handleExportGame,
		handleImportZipChange,
		handleDownloadTemplate,
		handleUploadCover,
		handleResetCover,
		handleUploadAssetOverride,
		handleResetAssetOverride,
		handleDownloadDefaultAsset,
		handleSaveTextOverrides,
		handleResetAllTexts,
	};
}
