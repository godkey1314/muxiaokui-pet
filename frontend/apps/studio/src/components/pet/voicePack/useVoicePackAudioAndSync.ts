import {
	type StudioApiClient,
	type SynthesizeVoicePackResponse,
	type VoicePackGroup,
	type VoicePackView,
	resolveVoicePackGroupsAndMembership,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { StudioConfirmFn } from "../../StudioConfirmDialog";
import { useVoiceCueAudition } from "./useVoiceCueAudition";
import {
	type VoiceDraftLine,
	type VoiceDraftSlot,
	buildVoicePackUpdatePayload,
	serializeVoiceDraft,
	toDraftGroups,
	toDraftSlots,
	validateVoiceDraftBeforeSave,
} from "./voicePackDraftHelpers";

export interface VoicePackSyncDraftState {
	groups: VoicePackGroup[] | null;
	slots: VoiceDraftSlot[];
	serialized: string;
}

export interface VoicePackSyncBridge {
	replaceDraft: (groups: VoicePackGroup[] | null, slots: VoiceDraftSlot[]) => void;
	reconcileGroupFilter: (validGroupIds: ReadonlySet<string>) => void;
	reconcileSelectedSlot: (availableSlotKeys: readonly string[]) => void;
	resetPackFilters: () => void;
}

export interface VoicePackSyncCallbacks {
	confirm: StudioConfirmFn;
	emitFeedback: (fb: { ok: boolean; text: string }) => void;
	onResetTransientUi: () => void;
}

export interface UseVoicePackAudioAndSyncOptions {
	api: StudioApiClient;
	selectedPackId: string;
	canSynthesize: boolean;
	draftState: VoicePackSyncDraftState;
	syncBridge: VoicePackSyncBridge;
	callbacks: VoicePackSyncCallbacks;
}

export function useVoicePackAudioAndSync({
	api,
	selectedPackId,
	canSynthesize,
	draftState,
	syncBridge,
	callbacks,
}: UseVoicePackAudioAndSyncOptions) {
	const [voicePack, setVoicePack] = useState<VoicePackView | null>(null);
	const [loading, setLoading] = useState(true);
	const loadingRef = useRef(true);
	loadingRef.current = loading;

	const [saving, setSaving] = useState(false);
	const [synthBusyId, setSynthBusyId] = useState<string | null>(null);
	const [uploadingLineId, setUploadingLineId] = useState<string | null>(null);
	const [deletingAudioId, setDeletingAudioId] = useState<string | null>(null);
	const [synthSummary, setSynthSummary] = useState<SynthesizeVoicePackResponse | null>(null);

	const audioInputRef = useRef<HTMLInputElement | null>(null);
	const syncBridgeRef = useRef(syncBridge);
	syncBridgeRef.current = syncBridge;
	const callbacksRef = useRef(callbacks);
	callbacksRef.current = callbacks;

	const emitFeedback = useCallback((fb: { ok: boolean; text: string }) => {
		callbacksRef.current.emitFeedback(fb);
	}, []);

	const { activeAuditionLineId, stopAudition, toggleAudition } = useVoiceCueAudition(emitFeedback);

	const loadSeqRef = useRef(0);
	const loadAbortRef = useRef<AbortController | null>(null);
	const writeAbortRef = useRef<AbortController | null>(null);
	const pendingUploadLineRef = useRef<string | null>(null);
	const latestDraftSerializedRef = useRef(draftState.serialized);
	latestDraftSerializedRef.current = draftState.serialized;

	const currentPackIdRef = useRef(selectedPackId);
	currentPackIdRef.current = selectedPackId;
	const loadedPackIdRef = useRef<string | null>(null);
	loadedPackIdRef.current = voicePack?.packId ?? null;

	const isPackAligned = Boolean(voicePack && voicePack.packId === selectedPackId);

	const isDirty = useMemo(() => {
		if (!voicePack || !isPackAligned) return false;
		return (
			draftState.serialized !==
			serializeVoiceDraft(toDraftGroups(voicePack), toDraftSlots(voicePack))
		);
	}, [voicePack, isPackAligned, draftState.serialized]);

	const isReadonly = voicePack?.readonly ?? true;
	const anyWriteBusy =
		saving || synthBusyId !== null || uploadingLineId !== null || deletingAudioId !== null;
	const anyWriteBusyRef = useRef(anyWriteBusy);
	anyWriteBusyRef.current = anyWriteBusy;

	const beginWriteAbort = useCallback((): AbortController => {
		writeAbortRef.current?.abort();
		const ctrl = new AbortController();
		writeAbortRef.current = ctrl;
		return ctrl;
	}, []);

	const loadVoicePack = useCallback(
		async (packId: string) => {
			if (!packId) {
				loadedPackIdRef.current = null;
				setVoicePack(null);
				syncBridgeRef.current.replaceDraft(null, []);
				loadingRef.current = false;
				setLoading(false);
				return;
			}
			loadAbortRef.current?.abort();
			const ctrl = new AbortController();
			loadAbortRef.current = ctrl;
			const seq = ++loadSeqRef.current;

			if (loadedPackIdRef.current !== packId) {
				loadedPackIdRef.current = null;
				setVoicePack(null);
				syncBridgeRef.current.replaceDraft(null, []);
			}
			loadingRef.current = true;
			setLoading(true);
			setSynthSummary(null);
			try {
				const view = await api.getStudioVoicePack(packId, ctrl.signal);
				if (
					ctrl.signal.aborted ||
					seq !== loadSeqRef.current ||
					packId !== currentPackIdRef.current
				)
					return;
				loadedPackIdRef.current = view.packId;
				setVoicePack(view);
				const loadedGroups = toDraftGroups(view);
				const loadedSlots = toDraftSlots(view);
				syncBridgeRef.current.replaceDraft(loadedGroups, loadedSlots);
				const loadedResolved = resolveVoicePackGroupsAndMembership({
					groups: loadedGroups,
					slots: loadedSlots,
				});
				syncBridgeRef.current.reconcileGroupFilter(new Set(loadedResolved.groups.map((g) => g.id)));
				syncBridgeRef.current.reconcileSelectedSlot(view.slots.map((s) => s.slot));
			} catch (err) {
				if (err instanceof DOMException && err.name === "AbortError") return;
				if (seq === loadSeqRef.current) {
					callbacksRef.current.emitFeedback({
						ok: false,
						text: err instanceof Error ? err.message : "加载角色语音包失败",
					});
				}
			} finally {
				if (!ctrl.signal.aborted && seq === loadSeqRef.current) {
					loadingRef.current = false;
					setLoading(false);
				}
			}
		},
		[api],
	);

	useEffect(() => {
		writeAbortRef.current?.abort();
		writeAbortRef.current = null;
		pendingUploadLineRef.current = null;
		loadedPackIdRef.current = null;
		setVoicePack(null);
		syncBridgeRef.current.replaceDraft(null, []);
		setSaving(false);
		setSynthBusyId(null);
		setUploadingLineId(null);
		setDeletingAudioId(null);
		syncBridgeRef.current.resetPackFilters();
		callbacksRef.current.onResetTransientUi();
		stopAudition();
		void loadVoicePack(selectedPackId);
		return () => {
			loadAbortRef.current?.abort();
			writeAbortRef.current?.abort();
			writeAbortRef.current = null;
		};
	}, [selectedPackId, loadVoicePack, stopAudition]);

	function canRunAlignedAction(reqPackId: string, requireWritable: boolean): boolean {
		return Boolean(
			reqPackId &&
				reqPackId === selectedPackId &&
				reqPackId === currentPackIdRef.current &&
				!loading &&
				!loadingRef.current &&
				isPackAligned &&
				(!requireWritable || !isReadonly) &&
				writeAbortRef.current === null &&
				!anyWriteBusy,
		);
	}

	async function persistDraft(
		reqPackId: string,
		signal: AbortSignal,
	): Promise<VoicePackView | null> {
		if (
			!reqPackId ||
			reqPackId !== selectedPackId ||
			loading ||
			loadingRef.current ||
			!isPackAligned ||
			isReadonly
		) {
			return null;
		}
		const errMsg = validateVoiceDraftBeforeSave(draftState.groups, draftState.slots);
		if (errMsg) {
			emitFeedback({ ok: false, text: errMsg });
			return null;
		}
		const submittedSerialized = draftState.serialized;
		const payload = buildVoicePackUpdatePayload(draftState.groups, draftState.slots);

		setSaving(true);
		try {
			const updated = await api.updateStudioVoicePack(reqPackId, payload, signal);
			if (signal.aborted || reqPackId !== currentPackIdRef.current) return null;
			loadedPackIdRef.current = updated.packId;
			setVoicePack(updated);
			if (latestDraftSerializedRef.current === submittedSerialized) {
				syncBridgeRef.current.replaceDraft(toDraftGroups(updated), toDraftSlots(updated));
			}
			return updated;
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") return null;
			if (!signal.aborted && reqPackId === currentPackIdRef.current) {
				emitFeedback({
					ok: false,
					text: err instanceof Error ? err.message : "保存台词失败",
				});
			}
			return null;
		} finally {
			if (!signal.aborted) setSaving(false);
		}
	}

	async function handleSaveAll() {
		const reqPackId = selectedPackId;
		if (!canRunAlignedAction(reqPackId, true)) return;
		const ctrl = beginWriteAbort();
		try {
			const updated = await persistDraft(reqPackId, ctrl.signal);
			if (updated && !ctrl.signal.aborted && reqPackId === currentPackIdRef.current) {
				emitFeedback({
					ok: true,
					text: `已保存 ${updated.slots.length} 个场景的全部台词改动`,
				});
			}
		} finally {
			if (writeAbortRef.current === ctrl) writeAbortRef.current = null;
		}
	}

	async function runSynthesize(
		busyId: string,
		payload: Parameters<StudioApiClient["synthesizeStudioVoicePack"]>[1],
		fallbackError: string,
		formatResult: (res: SynthesizeVoicePackResponse) => { ok: boolean; text: string },
	) {
		const reqPackId = selectedPackId;
		if (!canSynthesize || !canRunAlignedAction(reqPackId, true)) return;
		const ctrl = beginWriteAbort();
		try {
			if (isDirty) {
				const saved = await persistDraft(reqPackId, ctrl.signal);
				if (!saved || ctrl.signal.aborted || reqPackId !== currentPackIdRef.current) return;
			}
			setSynthBusyId(busyId);
			setSynthSummary(null);
			const res = await api.synthesizeStudioVoicePack(reqPackId, payload, ctrl.signal);
			if (ctrl.signal.aborted || reqPackId !== currentPackIdRef.current) return;
			loadedPackIdRef.current = res.voicePack.packId;
			setVoicePack(res.voicePack);
			setSynthSummary(res);
			emitFeedback(formatResult(res));
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") return;
			if (!ctrl.signal.aborted && reqPackId === currentPackIdRef.current) {
				emitFeedback({
					ok: false,
					text: err instanceof Error ? err.message : fallbackError,
				});
			}
		} finally {
			if (writeAbortRef.current === ctrl) writeAbortRef.current = null;
			if (!ctrl.signal.aborted) setSynthBusyId((prev) => (prev === busyId ? null : prev));
		}
	}

	async function handleSynthesizeOne(lineId: string) {
		await runSynthesize(lineId, { lineId, force: true }, "台词配音生成失败", (res) =>
			res.failed.length > 0
				? { ok: false, text: `语音生成失败：${res.failed[0]?.error ?? "未知错误"}` }
				: {
						ok: true,
						text: `语音生成完成（耗时 ${(res.elapsedMs / 1000).toFixed(1)} 秒），可点击试听`,
					},
		);
	}

	async function handleBatchSynthesize() {
		await runSynthesize(
			"__batch__",
			{ synthesizeAll: true, force: false },
			"批量生成配音失败",
			(res) => ({
				ok: res.failed.length === 0,
				text: `批量生成完成：成功 ${res.synthesized} 条 · 跳过已有 ${res.skipped} 条 · 失败 ${res.failed.length} 条（耗时 ${(res.elapsedMs / 1000).toFixed(1)} 秒）`,
			}),
		);
	}

	function handleTriggerUploadAudio(lineId: string) {
		const reqPackId = selectedPackId;
		if (!canRunAlignedAction(reqPackId, true)) return;
		pendingUploadLineRef.current = lineId;
		audioInputRef.current?.click();
	}

	async function handleAudioFileSelected(file: File) {
		const lineId = pendingUploadLineRef.current;
		pendingUploadLineRef.current = null;
		const reqPackId = selectedPackId;
		if (!lineId || !canRunAlignedAction(reqPackId, true)) return;
		const ctrl = beginWriteAbort();
		setUploadingLineId(lineId);
		try {
			if (isDirty) {
				const saved = await persistDraft(reqPackId, ctrl.signal);
				if (!saved || ctrl.signal.aborted || reqPackId !== currentPackIdRef.current) return;
			}
			const updated = await api.uploadStudioVoicePackLineAudio(
				reqPackId,
				lineId,
				file,
				ctrl.signal,
			);
			if (ctrl.signal.aborted || reqPackId !== currentPackIdRef.current) return;
			loadedPackIdRef.current = updated.packId;
			setVoicePack(updated);
			emitFeedback({ ok: true, text: `已上传替换音频「${file.name}」` });
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") return;
			if (!ctrl.signal.aborted && reqPackId === currentPackIdRef.current) {
				emitFeedback({
					ok: false,
					text: err instanceof Error ? err.message : "上传替换音频失败",
				});
			}
		} finally {
			if (writeAbortRef.current === ctrl) writeAbortRef.current = null;
			if (!ctrl.signal.aborted) setUploadingLineId((prev) => (prev === lineId ? null : prev));
		}
	}

	async function handleDeleteAudio(lineId: string) {
		const reqPackId = selectedPackId;
		if (!canRunAlignedAction(reqPackId, true)) return;
		const ctrl = beginWriteAbort();
		setDeletingAudioId(lineId);
		try {
			if (activeAuditionLineId === lineId) stopAudition();
			const updated = await api.deleteStudioVoicePackLineAudio(reqPackId, lineId, ctrl.signal);
			if (ctrl.signal.aborted || reqPackId !== currentPackIdRef.current) return;
			loadedPackIdRef.current = updated.packId;
			setVoicePack(updated);
			emitFeedback({ ok: true, text: "已删除该条台词的配音文件" });
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") return;
			if (!ctrl.signal.aborted && reqPackId === currentPackIdRef.current) {
				emitFeedback({
					ok: false,
					text: err instanceof Error ? err.message : "删除配音失败",
				});
			}
		} finally {
			if (writeAbortRef.current === ctrl) writeAbortRef.current = null;
			if (!ctrl.signal.aborted) setDeletingAudioId((prev) => (prev === lineId ? null : prev));
		}
	}

	function handleToggleAudition(line: VoiceDraftLine, audioUrl: string) {
		toggleAudition(line.id, audioUrl);
	}

	function handleDiscardChanges() {
		const reqPackId = selectedPackId;
		if (!voicePack || !canRunAlignedAction(reqPackId, false)) return;
		stopAudition();
		const restoredGroups = toDraftGroups(voicePack);
		const restoredSlots = toDraftSlots(voicePack);
		const restoredResolved = resolveVoicePackGroupsAndMembership({
			groups: restoredGroups,
			slots: restoredSlots,
		});
		syncBridgeRef.current.replaceDraft(restoredGroups, restoredSlots);
		syncBridgeRef.current.reconcileGroupFilter(new Set(restoredResolved.groups.map((g) => g.id)));
		callbacksRef.current.onResetTransientUi();
		emitFeedback({ ok: true, text: "已放弃未保存的台词与分组修改" });
	}

	function triggerRefreshLoad(packId: string) {
		stopAudition();
		callbacksRef.current.onResetTransientUi();
		void loadVoicePack(packId);
	}

	function handleRefreshVoicePack() {
		if (loadingRef.current || writeAbortRef.current !== null || anyWriteBusyRef.current) return;
		if (!isDirty) {
			triggerRefreshLoad(selectedPackId);
			return;
		}
		const targetPackId = selectedPackId;
		void callbacksRef.current
			.confirm({
				title: "刷新语音包",
				message: "当前有未保存的台词修改，刷新将会丢弃未保存内容，确定刷新吗？",
				confirmLabel: "确定刷新",
				tone: "warning",
			})
			.then((ok) => {
				if (
					ok &&
					!loadingRef.current &&
					writeAbortRef.current === null &&
					!anyWriteBusyRef.current &&
					currentPackIdRef.current === targetPackId
				) {
					triggerRefreshLoad(targetPackId);
				}
			});
	}

	return {
		voicePack,
		isPackAligned,
		isDirty,
		isReadonly,
		loading,
		saving,
		synthBusyId,
		uploadingLineId,
		deletingAudioId,
		synthSummary,
		activeAuditionLineId,
		anyWriteBusy,
		audioInputRef,
		stopAudition,
		handleSaveAll,
		handleSynthesizeOne,
		handleBatchSynthesize,
		handleTriggerUploadAudio,
		handleAudioFileSelected,
		handleDeleteAudio,
		handleToggleAudition,
		handleDiscardChanges,
		handleRefreshVoicePack,
	};
}
