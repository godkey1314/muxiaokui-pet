import type {
	CharacterPackView,
	DSHPersonaListResponse,
	Live2DModelView,
	StudioApiClient,
} from "@muxiaokui/shared";
import type { MutableRefObject } from "react";
import { useCallback, useEffect, useRef, useState } from "react";
import { formatFileSize } from "../../utils/format";
import { useBundleImportFlow } from "../useBundleImportFlow";

export interface UseLive2DModelMutationsParams {
	api: StudioApiClient;
	selectedModel: Live2DModelView | null;
	selectedCharacterId: string;
	syncedModelIdRef: MutableRefObject<string | null>;
	nonMetaDirty: boolean;
	setSelectedId: (id: string) => void;
	setActiveModelId: (id: string) => void;
	updateModelInState: (updated: Live2DModelView) => void;
	loadModels: (preferredSelectId?: string) => Promise<void>;
	loadPetAssets: () => Promise<void>;
	loadRuleWorkbenchData: () => Promise<boolean>;
	rollbackAbandonedActivePreview: () => void;
	onOpenVoicePack?: () => void;
	confirm: (opts: {
		title: string;
		message: string;
		confirmLabel: string;
		tone: "warning";
	}) => Promise<boolean>;
	setFeedback: (fb: { ok: boolean; text: string } | null) => void;
}

export function useLive2DModelMutations({
	api,
	selectedModel,
	selectedCharacterId,
	syncedModelIdRef,
	nonMetaDirty,
	setSelectedId,
	setActiveModelId,
	updateModelInState,
	loadModels,
	loadPetAssets,
	loadRuleWorkbenchData,
	rollbackAbandonedActivePreview,
	onOpenVoicePack,
	confirm,
	setFeedback,
}: UseLive2DModelMutationsParams) {
	const [editName, setEditName] = useState("");
	const [editDesc, setEditDesc] = useState("");
	const [savingMeta, setSavingMeta] = useState(false);
	const [activatingId, setActivatingId] = useState<string | null>(null);
	const [deletingId, setDeletingId] = useState<string | null>(null);
	const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);

	const [importName, setImportName] = useState("");
	const [importDesc, setImportDesc] = useState("");
	const [dragOver, setDragOver] = useState(false);
	const importInputRef = useRef<HTMLInputElement | null>(null);

	const [exportTarget, setExportTarget] = useState<Live2DModelView | null>(null);
	const [exportPacks, setExportPacks] = useState<CharacterPackView[]>([]);
	const [exportIncludeVoice, setExportIncludeVoice] = useState(false);
	const [exportVoicePackId, setExportVoicePackId] = useState("");
	const [exportPersonas, setExportPersonas] = useState<DSHPersonaListResponse | null>(null);
	const [exportPersonasLoading, setExportPersonasLoading] = useState(false);
	const [exportIncludePersona, setExportIncludePersona] = useState(false);
	const [exportPersonaName, setExportPersonaName] = useState("");
	const [exportIncludePluginConfig, setExportIncludePluginConfig] = useState(false);
	const [exportMinigameCandidates, setExportMinigameCandidates] = useState<
		{ id: string; name: string; version: string }[]
	>([]);
	const [exportIncludeMinigames, setExportIncludeMinigames] = useState(false);
	const [exportMinigameIds, setExportMinigameIds] = useState<string[]>([]);
	const [exportingBundle, setExportingBundle] = useState(false);

	const metaDirty = Boolean(
		selectedModel &&
			!selectedModel.builtin &&
			(editName !== selectedModel.name || editDesc !== selectedModel.description),
	);
	const anyPageDirty = nonMetaDirty || metaDirty;

	const importFlow = useBundleImportFlow({
		api,
		setFeedback,
		confirmDiscard: async () => {
			if (!anyPageDirty) {
				return true;
			}
			return confirm({
				title: "导入新资产并切换角色",
				message: "当前角色有未保存的修改，导入并切换后会丢失未保存内容，确定继续吗？",
				confirmLabel: "继续导入",
				tone: "warning",
			});
		},
		prepareImport: rollbackAbandonedActivePreview,
		onImported: async (res) => {
			setImportName("");
			setImportDesc("");
			if (res.live2d) {
				const sameCharacter = res.live2d.id === selectedCharacterId;
				await loadModels(res.live2d.id);
				if (sameCharacter) {
					await loadPetAssets();
					await loadRuleWorkbenchData();
				}
			}
		},
	});

	const editMetaRef = useRef({ name: editName, desc: editDesc });
	editMetaRef.current = { name: editName, desc: editDesc };
	const exportMetaAbortRef = useRef<AbortController | null>(null);
	const exportRevokeTimersRef = useRef<{ timerId: number; url: string }[]>([]);

	useEffect(() => {
		return () => {
			exportMetaAbortRef.current?.abort();
			for (const entry of exportRevokeTimersRef.current) {
				window.clearTimeout(entry.timerId);
				URL.revokeObjectURL(entry.url);
			}
			exportRevokeTimersRef.current = [];
		};
	}, []);

	async function handleSaveMeta() {
		if (!selectedModel || selectedModel.builtin || savingMeta) {
			return;
		}
		const targetId = selectedModel.id;
		const trimmedName = editName.trim();
		const submittedDesc = editDesc.trim();
		if (!trimmedName) {
			setFeedback({ ok: false, text: "形象名称不能为空" });
			return;
		}
		setSavingMeta(true);
		setFeedback(null);
		try {
			const updated = await api.updateStudioLive2D(targetId, {
				name: trimmedName,
				description: submittedDesc,
			});
			updateModelInState(updated);
			if (
				syncedModelIdRef.current === targetId &&
				editMetaRef.current.name.trim() === trimmedName &&
				editMetaRef.current.desc.trim() === submittedDesc
			) {
				setEditName(updated.name);
				setEditDesc(updated.description);
			}
			setFeedback({ ok: true, text: `已更新形象「${updated.name}」的信息` });
		} catch (err) {
			setFeedback({
				ok: false,
				text: err instanceof Error ? err.message : "保存形象信息失败",
			});
		} finally {
			setSavingMeta(false);
		}
	}

	async function handleActivate(id: string) {
		if (activatingId) {
			return;
		}
		setActivatingId(id);
		setFeedback(null);
		try {
			const activated = await api.setActiveStudioLive2D(id);
			setActiveModelId(activated.id);
			updateModelInState(activated);
			setFeedback({
				ok: true,
				text: `已将「${activated.name}」设为桌宠当前使用的形象`,
			});
		} catch (err) {
			setFeedback({
				ok: false,
				text: err instanceof Error ? err.message : "切换桌宠启用形象失败",
			});
		} finally {
			setActivatingId(null);
		}
	}

	async function handleDelete(id: string) {
		if (deletingId) {
			return;
		}
		setDeletingId(id);
		setFeedback(null);
		try {
			const res = await api.deleteStudioLive2D(id);
			setConfirmDeleteId(null);
			setFeedback({ ok: true, text: "已删除该自定义形象" });
			await loadModels(res.activeModelId);
		} catch (err) {
			setFeedback({
				ok: false,
				text: err instanceof Error ? err.message : "删除模型失败",
			});
		} finally {
			setDeletingId(null);
		}
	}

	async function loadExportOptions(modelId?: string) {
		exportMetaAbortRef.current?.abort();
		const ctrl = new AbortController();
		exportMetaAbortRef.current = ctrl;
		setExportPersonasLoading(true);
		const targetModelId = modelId ?? exportTarget?.id ?? "";
		const minigamesPromise = targetModelId
			? api.forCharacter(targetModelId).listStudioMinigames(ctrl.signal)
			: Promise.resolve(null);
		try {
			const [packsRes, personasRes, minigamesRes] = await Promise.allSettled([
				api.listStudioPacks(ctrl.signal),
				api.listStudioDSHPersonas(ctrl.signal),
				minigamesPromise,
			]);
			if (ctrl.signal.aborted) {
				return;
			}
			if (minigamesRes.status === "fulfilled" && minigamesRes.value) {
				const candidates = minigamesRes.value.items
					.filter((m) => !m.builtin && m.bindings.bindings.length > 0)
					.map((m) => ({ id: m.id, name: m.name, version: m.version }));
				setExportMinigameCandidates(candidates);
				setExportMinigameIds(candidates.map((m) => m.id));
			} else if (minigamesRes.status === "rejected") {
				setExportMinigameCandidates([]);
				setExportMinigameIds([]);
			}
			if (packsRes.status === "fulfilled") {
				setExportPacks(packsRes.value.items);
				const defaultPackId =
					packsRes.value.items.find((p) => p.id === packsRes.value.activePackId)?.id ??
					packsRes.value.items[0]?.id ??
					"";
				setExportVoicePackId((prev) =>
					prev && packsRes.value.items.some((p) => p.id === prev) ? prev : defaultPackId,
				);
			}
			if (personasRes.status === "fulfilled") {
				setExportPersonas(personasRes.value);
				const activeCard =
					personasRes.value.cards.find((c) => c.active)?.name ??
					personasRes.value.cards[0]?.name ??
					"";
				setExportPersonaName((prev) =>
					prev && personasRes.value.cards.some((c) => c.name === prev) ? prev : activeCard,
				);
				if (!personasRes.value.dshInstalled) {
					setExportIncludePersona(false);
					setExportIncludePluginConfig(false);
				} else if (personasRes.value.cards.length === 0) {
					setExportIncludePersona(false);
				}
			}
		} finally {
			if (!ctrl.signal.aborted) {
				setExportPersonasLoading(false);
			}
		}
	}

	function handleOpenExportPanel(model: Live2DModelView) {
		setExportTarget(model);
		setExportIncludeVoice(false);
		setExportIncludePersona(false);
		setExportIncludePluginConfig(false);
		setExportIncludeMinigames(false);
		setExportMinigameCandidates([]);
		setExportMinigameIds([]);
		setFeedback(null);
		void loadExportOptions(model.id);
	}

	async function handleConfirmExportBundle() {
		if (!exportTarget || exportingBundle) {
			return;
		}
		setExportingBundle(true);
		setFeedback(null);
		try {
			const { blob, filename } = await api.exportStudioBundleZip({
				live2dModelId: exportTarget.id,
				voicePackId: exportIncludeVoice && exportVoicePackId ? exportVoicePackId : undefined,
				personaName:
					exportIncludePersona && exportPersonas?.dshInstalled && exportPersonaName
						? exportPersonaName
						: undefined,
				includePluginConfig:
					exportIncludePluginConfig && exportPersonas?.dshInstalled ? true : undefined,
				minigameIds:
					exportIncludeMinigames && exportMinigameIds.length > 0 ? exportMinigameIds : undefined,
				archiveName: exportTarget.id,
			});
			const url = URL.createObjectURL(blob);
			try {
				const link = document.createElement("a");
				link.href = url;
				link.download = filename;
				document.body.appendChild(link);
				link.click();
				link.remove();
			} finally {
				const timerId = window.setTimeout(() => {
					URL.revokeObjectURL(url);
					exportRevokeTimersRef.current = exportRevokeTimersRef.current.filter(
						(entry) => entry.timerId !== timerId,
					);
				}, 1500);
				exportRevokeTimersRef.current.push({ timerId, url });
			}
			const included: string[] = ["Live2D 形象与专属物品/演出/规则"];
			if (exportIncludeVoice && exportVoicePackId) {
				included.push("语音包");
			}
			if (exportIncludePersona && exportPersonaName) {
				included.push(`DSH 角色卡「${exportPersonaName}」`);
			}
			if (exportIncludePluginConfig && exportPersonas?.dshInstalled) {
				included.push("DSH 插件配置");
			}
			if (exportIncludeMinigames && exportMinigameIds.length > 0) {
				const names = exportMinigameCandidates
					.filter((m) => exportMinigameIds.includes(m.id))
					.map((m) => m.name);
				included.push(`小游戏本体（${names.join("、")}）`);
			}
			setExportTarget(null);
			setFeedback({
				ok: true,
				text: `已导出角色包 ${filename}（${formatFileSize(blob.size)}，包含：${included.join(" + ")}）`,
			});
		} catch (err) {
			setFeedback({
				ok: false,
				text: err instanceof Error ? err.message : "导出角色资产包失败",
			});
		} finally {
			setExportingBundle(false);
		}
	}

	function handleImportZip(file: File) {
		return importFlow.beginImport(file, {
			name: importName.trim() || undefined,
			description: importDesc.trim() || undefined,
		});
	}

	const handleJumpToVoicePack = useCallback(() => {
		if (!onOpenVoicePack) {
			return;
		}
		if (!anyPageDirty) {
			rollbackAbandonedActivePreview();
			onOpenVoicePack();
			return;
		}
		void confirm({
			title: "前往角色语音包",
			message: "当前页面还有未保存的修改，离开后未保存内容将会丢失，确定前往「台词与语音包」吗？",
			confirmLabel: "确定前往",
			tone: "warning",
		}).then((ok) => {
			if (ok) {
				rollbackAbandonedActivePreview();
				onOpenVoicePack();
			}
		});
	}, [onOpenVoicePack, anyPageDirty, rollbackAbandonedActivePreview, confirm]);

	const handleSelectModel = useCallback(
		(nextModelId: string) => {
			if (nextModelId === selectedModel?.id) {
				return;
			}
			if (!anyPageDirty) {
				rollbackAbandonedActivePreview();
				setSelectedId(nextModelId);
				return;
			}
			void confirm({
				title: "切换编辑角色",
				message:
					"当前角色的构图、参数与标签、物品、演出或交互规则有未保存修改，切换角色会丢失未保存内容，确定切换吗？",
				confirmLabel: "确定切换",
				tone: "warning",
			}).then((ok) => {
				if (ok) {
					rollbackAbandonedActivePreview();
					setSelectedId(nextModelId);
				}
			});
		},
		[selectedModel?.id, anyPageDirty, rollbackAbandonedActivePreview, confirm, setSelectedId],
	);

	return {
		editName,
		setEditName,
		editDesc,
		setEditDesc,
		savingMeta,
		metaDirty,
		anyPageDirty,
		activatingId,
		deletingId,
		confirmDeleteId,
		setConfirmDeleteId,
		importName,
		setImportName,
		importDesc,
		setImportDesc,
		dragOver,
		setDragOver,
		importing: importFlow.previewing || importFlow.importing,
		bundleImport: importFlow,
		importInputRef,
		exportTarget,
		setExportTarget,
		exportPacks,
		exportIncludeVoice,
		setExportIncludeVoice,
		exportVoicePackId,
		setExportVoicePackId,
		exportPersonas,
		exportPersonasLoading,
		exportIncludePersona,
		setExportIncludePersona,
		exportPersonaName,
		setExportPersonaName,
		exportIncludePluginConfig,
		setExportIncludePluginConfig,
		exportMinigameCandidates,
		exportIncludeMinigames,
		setExportIncludeMinigames,
		exportMinigameIds,
		setExportMinigameIds,
		exportingBundle,
		handleSaveMeta,
		handleActivate,
		handleDelete,
		loadExportOptions,
		handleOpenExportPanel,
		handleConfirmExportBundle,
		handleImportZip,
		handleJumpToVoicePack,
		handleSelectModel,
	};
}
