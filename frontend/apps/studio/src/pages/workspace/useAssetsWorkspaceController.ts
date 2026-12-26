import type { CharacterPackView, PackMediaSlot, StudioApiClient } from "@muxiaokui/shared";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useConfirm } from "../../components/StudioConfirmDialog";
import { useBundleImportFlow } from "../../components/useBundleImportFlow";
import {
	type RevokeTimerEntry,
	clearBlobRevokeTimers,
	runGuardedBundleExport,
} from "./DshPersonaExportPanel";

export type AssetsSubTab = "pack" | "voicepack" | "voicemodel";

export interface PackMetaDraft {
	name: string;
	description: string;
	systemPrompt: string;
	refText: string;
	douyinUrl: string;
}

function createPackMetaDraft(pack: CharacterPackView | null): PackMetaDraft {
	return {
		name: pack?.name ?? "",
		description: pack?.description ?? "",
		systemPrompt: pack?.systemPrompt ?? "",
		refText: pack?.refText ?? "",
		douyinUrl: pack?.douyinUrl ?? "",
	};
}

export interface UseAssetsWorkspaceControllerOptions {
	api: StudioApiClient;
	voicePackDirty: boolean;
	onFeedback: (fb: { ok: boolean; text: string } | null) => void;
	onDirtyChange?: (dirty: boolean) => void;
}

export function useAssetsWorkspaceController({
	api,
	voicePackDirty,
	onFeedback,
	onDirtyChange,
}: UseAssetsWorkspaceControllerOptions) {
	const confirm = useConfirm();

	const [activePackId, setActivePackId] = useState("");
	const [ffmpegReady, setFfmpegReady] = useState(true);
	const [packs, setPacks] = useState<CharacterPackView[]>([]);
	const [selectedPackId, setSelectedPackId] = useState("");
	const [loading, setLoading] = useState(true);

	const [createOpen, setCreateOpen] = useState(false);
	const [newPackName, setNewPackName] = useState("");
	const [newPackDesc, setNewPackDesc] = useState("");
	const [creating, setCreating] = useState(false);
	const creatingRef = useRef(false);
	creatingRef.current = creating;

	const [metaDraft, setMetaDraft] = useState<PackMetaDraft>(() => createPackMetaDraft(null));
	const [savingMeta, setSavingMeta] = useState(false);

	const [activatingId, setActivatingId] = useState<string | null>(null);
	const [deletingId, setDeletingId] = useState<string | null>(null);
	const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);
	const [exportingId, setExportingId] = useState<string | null>(null);
	const [exportingPersona, setExportingPersona] = useState(false);
	const [uploadingOp, setUploadingOp] = useState<{ packId: string; slotKey: string } | null>(null);

	const loadAbortRef = useRef<AbortController | null>(null);
	const metaSaveAbortRef = useRef<AbortController | null>(null);
	const packExportAbortRef = useRef<AbortController | null>(null);
	const personaExportAbortRef = useRef<AbortController | null>(null);
	const exportingPackRef = useRef(false);
	const exportingPersonaRef = useRef(false);
	const mountedRef = useRef(true);
	const loadSeqRef = useRef(0);
	const syncedPackIdRef = useRef<string | null>(null);
	const metaDirtyRef = useRef(false);
	const exportRevokeTimersRef = useRef<RevokeTimerEntry[]>([]);
	const editRefTextRef = useRef(metaDraft.refText);
	editRefTextRef.current = metaDraft.refText;
	const onFeedbackRef = useRef(onFeedback);
	onFeedbackRef.current = onFeedback;
	const onDirtyChangeRef = useRef(onDirtyChange);
	onDirtyChangeRef.current = onDirtyChange;
	const reportError = useCallback((err: unknown, fallback: string) => {
		onFeedbackRef.current({ ok: false, text: err instanceof Error ? err.message : fallback });
	}, []);

	const selectedPack = useMemo(
		() => packs.find((p) => p.id === selectedPackId) ?? packs[0] ?? null,
		[packs, selectedPackId],
	);

	const activePackName = useMemo(
		() => packs.find((p) => p.id === activePackId)?.name ?? "未选择角色包",
		[packs, activePackId],
	);

	const loadPacks = useCallback(
		async (preferredSelectId?: string) => {
			loadAbortRef.current?.abort();
			const ctrl = new AbortController();
			loadAbortRef.current = ctrl;
			const seq = ++loadSeqRef.current;

			setLoading(true);
			try {
				const res = await api.listStudioPacks(ctrl.signal);
				if (ctrl.signal.aborted || seq !== loadSeqRef.current) return;
				setActivePackId(res.activePackId);
				setFfmpegReady(res.ffmpegReady);
				setPacks(res.items);

				setSelectedPackId((prev) => {
					const target = preferredSelectId ?? prev;
					if (target && res.items.some((item) => item.id === target)) return target;
					if (res.items.some((item) => item.id === res.activePackId)) return res.activePackId;
					return res.items[0]?.id ?? "";
				});
			} catch (err) {
				if (err instanceof DOMException && err.name === "AbortError") return;
				if (seq === loadSeqRef.current) {
					onFeedbackRef.current({
						ok: false,
						text: err instanceof Error ? err.message : "加载角色包列表失败",
					});
				}
			} finally {
				if (!ctrl.signal.aborted && seq === loadSeqRef.current) {
					setLoading(false);
				}
			}
		},
		[api],
	);

	const bundleImport = useBundleImportFlow({
		api,
		setFeedback: onFeedback,
		confirmDiscard: async () => {
			if (!(metaDirtyRef.current || voicePackDirty)) return true;
			return confirm({
				title: "导入并切换角色包",
				message: "当前角色包有未保存修改，导入并切换到新角色包会丢失未保存内容，确定继续吗？",
				confirmLabel: "确定导入",
				tone: "warning",
			});
		},
		onImported: async (res) => {
			await loadPacks(res.voicePack?.id);
		},
	});

	useEffect(() => {
		mountedRef.current = true;
		void loadPacks();
		return () => {
			mountedRef.current = false;
			loadAbortRef.current?.abort();
			metaSaveAbortRef.current?.abort();
			packExportAbortRef.current?.abort();
			personaExportAbortRef.current?.abort();
			clearBlobRevokeTimers(exportRevokeTimersRef);
			onDirtyChangeRef.current?.(false);
		};
	}, [loadPacks]);

	useEffect(() => {
		const nextId = selectedPack?.id ?? null;
		if (nextId !== syncedPackIdRef.current) {
			syncedPackIdRef.current = nextId;
			setMetaDraft(createPackMetaDraft(selectedPack));
			return;
		}
		if (!metaDirtyRef.current && selectedPack) {
			setMetaDraft(createPackMetaDraft(selectedPack));
		}
	}, [selectedPack]);

	const metaDirty = Boolean(
		selectedPack &&
			(metaDraft.name !== selectedPack.name ||
				metaDraft.description !== selectedPack.description ||
				metaDraft.systemPrompt !== selectedPack.systemPrompt ||
				metaDraft.refText !== selectedPack.refText ||
				metaDraft.douyinUrl !== (selectedPack.douyinUrl ?? "")),
	);
	metaDirtyRef.current = metaDirty;

	useEffect(() => {
		onDirtyChangeRef.current?.(metaDirty || voicePackDirty);
	}, [metaDirty, voicePackDirty]);

	function updateExistingPackInState(updated: CharacterPackView) {
		setPacks((prev) => {
			const idx = prev.findIndex((p) => p.id === updated.id);
			if (idx < 0) return prev;
			const next = [...prev];
			next[idx] = updated;
			return next;
		});
	}

	async function createPack(rawName: string, rawDesc: string): Promise<boolean> {
		if (creatingRef.current) return false;
		const trimmedName = rawName.trim();
		if (!trimmedName) {
			onFeedbackRef.current({ ok: false, text: "请填写角色包名称" });
			return false;
		}
		if (metaDirtyRef.current || voicePackDirty) {
			const ok = await confirm({
				title: "创建并切换角色包",
				message: "当前角色包有未保存修改，创建并切换到新角色包会丢失未保存内容，确定继续吗？",
				confirmLabel: "确定继续",
				tone: "warning",
			});
			if (!ok || !mountedRef.current || creatingRef.current) return false;
		}
		const asciiHint = trimmedName
			.toLowerCase()
			.replace(/[^a-z0-9]+/g, "-")
			.replace(/^-+|-+$/g, "")
			.slice(0, 20);
		const fullId = `local-${asciiHint || "pack"}-${Date.now().toString(36).slice(-5)}`;
		creatingRef.current = true;
		setCreating(true);
		onFeedbackRef.current(null);
		try {
			const created = await api.createStudioPack({
				id: fullId,
				name: trimmedName,
				description: rawDesc.trim(),
			});
			if (!mountedRef.current) return false;
			setCreateOpen(false);
			setNewPackName("");
			setNewPackDesc("");
			onFeedbackRef.current({ ok: true, text: `已创建角色包「${created.name}」` });
			await loadPacks(created.id);
			return true;
		} catch (err) {
			if (!mountedRef.current) return false;
			reportError(err, "创建角色包失败");
			return false;
		} finally {
			creatingRef.current = false;
			if (mountedRef.current) setCreating(false);
		}
	}

	async function handleSaveMeta() {
		if (!selectedPack || savingMeta) return;
		const targetPackId = selectedPack.id;
		if (!metaDraft.name.trim()) {
			onFeedback({ ok: false, text: "角色包名称不能为空" });
			return;
		}
		metaSaveAbortRef.current?.abort();
		const ctrl = new AbortController();
		metaSaveAbortRef.current = ctrl;
		setSavingMeta(true);
		onFeedback(null);
		try {
			const updated = await api.updateStudioPack(
				targetPackId,
				{
					name: metaDraft.name.trim(),
					description: metaDraft.description.trim(),
					systemPrompt: metaDraft.systemPrompt.trim(),
					refText: metaDraft.refText.trim(),
					douyinUrl: metaDraft.douyinUrl.trim(),
				},
				ctrl.signal,
			);
			if (ctrl.signal.aborted) return;
			updateExistingPackInState(updated);
			if (syncedPackIdRef.current === targetPackId) {
				setMetaDraft(createPackMetaDraft(updated));
			}
			onFeedback({ ok: true, text: `已保存角色包「${updated.name}」的设定与参考台词` });
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") return;
			reportError(err, "保存角色包信息失败");
		} finally {
			if (metaSaveAbortRef.current === ctrl) {
				metaSaveAbortRef.current = null;
				setSavingMeta(false);
			}
		}
	}

	async function handleActivatePack(id: string) {
		if (activatingId) return;
		setActivatingId(id);
		onFeedback(null);
		try {
			const activated = await api.setActiveStudioPack(id);
			setActivePackId(activated.id);
			setPacks((prev) => prev.map((item) => ({ ...item, active: item.id === activated.id })));
			onFeedback({
				ok: true,
				text: `已将「${activated.name}」设为桌宠当前使用的角色包，参考音色会立即生效`,
			});
		} catch (err) {
			reportError(err, "切换激活角色包失败");
		} finally {
			setActivatingId(null);
		}
	}

	async function handleDeletePack(id: string) {
		if (deletingId || uploadingOp?.packId === id) return;
		setDeletingId(id);
		onFeedback(null);
		try {
			const res = await api.deleteStudioPack(id);
			setConfirmDeleteId(null);
			onFeedback({ ok: true, text: "已删除该角色包" });
			await loadPacks(res.activePackId);
		} catch (err) {
			reportError(err, "删除角色包失败");
		} finally {
			setDeletingId(null);
		}
	}

	const handleExportPack = useCallback(
		(id: string) =>
			runGuardedBundleExport<string | null>({
				api,
				busyValue: id,
				idleValue: null,
				busyRef: exportingPackRef,
				abortRef: packExportAbortRef,
				setBusy: setExportingId,
				request: { voicePackId: id, archiveName: id },
				formatSuccess: (name, size) => `已导出标准语音包压缩文件 ${name}（${size}）`,
				fallbackError: "导出语音包失败",
				isActive: () => mountedRef.current,
				onFeedback: (fb) => onFeedbackRef.current(fb),
				revokeTimersRef: exportRevokeTimersRef,
			}),
		[api],
	);

	const handleExportPersonaCard = useCallback(
		(personaName: string, includePluginConfig: boolean) => {
			if (!personaName) return Promise.resolve();
			return runGuardedBundleExport<boolean>({
				api,
				busyValue: true,
				idleValue: false,
				busyRef: exportingPersonaRef,
				abortRef: personaExportAbortRef,
				setBusy: setExportingPersona,
				request: {
					personaName,
					includePluginConfig: includePluginConfig || undefined,
					archiveName: `persona-${personaName}`,
				},
				formatSuccess: (_, size) =>
					`已导出 DSH 角色卡「${personaName}」${includePluginConfig ? "与插件配置" : ""}（${size}）`,
				fallbackError: "导出 DSH 角色卡失败",
				isActive: () => mountedRef.current,
				onFeedback: (fb) => onFeedbackRef.current(fb),
				revokeTimersRef: exportRevokeTimersRef,
			});
		},
		[api],
	);

	async function handleUploadMedia(slot: PackMediaSlot, file: File) {
		if (!selectedPack || uploadingOp) return;
		const targetPackId = selectedPack.id;
		const submittedRefText = metaDraft.refText;
		setUploadingOp({ packId: targetPackId, slotKey: slot });
		onFeedback(null);
		try {
			const updated = await api.uploadStudioPackMedia(targetPackId, slot, file, {
				refText: slot === "refAudio" ? submittedRefText : undefined,
			});
			updateExistingPackInState(updated);
			if (
				slot === "refAudio" &&
				syncedPackIdRef.current === targetPackId &&
				editRefTextRef.current === submittedRefText
			) {
				setMetaDraft((prev) => ({ ...prev, refText: updated.refText }));
			}
			onFeedback({ ok: true, text: "已更新参考音色音频，并自动转换为标准语音格式" });
		} catch (err) {
			reportError(err, "上传素材失败");
		} finally {
			setUploadingOp(null);
		}
	}

	async function handleDeleteMedia(slot: PackMediaSlot) {
		if (!selectedPack || uploadingOp) return;
		const targetPackId = selectedPack.id;
		setUploadingOp({ packId: targetPackId, slotKey: slot });
		onFeedback(null);
		try {
			const updated = await api.deleteStudioPackMedia(targetPackId, slot);
			updateExistingPackInState(updated);
			onFeedback({ ok: true, text: "已移除该素材槽位" });
		} catch (err) {
			reportError(err, "移除素材失败");
		} finally {
			setUploadingOp(null);
		}
	}

	const handleSelectPack = useCallback(
		(nextPackId: string) => {
			if (nextPackId === selectedPack?.id) return;
			if (!(metaDirtyRef.current || voicePackDirty)) {
				setSelectedPackId(nextPackId);
				return;
			}
			void confirm({
				title: "切换角色包",
				message: "当前角色包还有未保存的修改，切换角色包会丢失未保存内容，确定切换吗？",
				confirmLabel: "确定切换",
				tone: "warning",
			}).then((ok) => {
				if (ok) setSelectedPackId(nextPackId);
			});
		},
		[selectedPack?.id, voicePackDirty, confirm],
	);

	return {
		packs,
		selectedPack,
		activePackName,
		ffmpegReady,
		loading,
		bundleImport,
		importing: bundleImport.previewing || bundleImport.importing,
		createOpen,
		setCreateOpen,
		newPackName,
		setNewPackName,
		newPackDesc,
		setNewPackDesc,
		creating,
		metaDraft,
		patchMetaDraft: (patch: Partial<PackMetaDraft>) =>
			setMetaDraft((prev) => ({ ...prev, ...patch })),
		metaDirty,
		savingMeta,
		activatingId,
		deletingId,
		confirmDeleteId,
		setConfirmDeleteId,
		exportingId,
		exportingPersona,
		uploadingOp,
		loadPacks,
		createPack,
		handleSaveMeta,
		handleActivatePack,
		handleDeletePack,
		handleExportPack,
		handleExportPersonaCard,
		handleUploadMedia,
		handleDeleteMedia,
		handleSelectPack,
	};
}
