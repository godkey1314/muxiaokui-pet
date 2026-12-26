import {
	DEFAULT_PET_ANIMATION_PLACEMENT,
	type Live2DModelLabels,
	type PetAnimationView,
	type StudioApiClient,
	isVideoFrameMime,
} from "@muxiaokui/shared";
import type { Dispatch, SetStateAction } from "react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useConfirm } from "../StudioConfirmDialog";
import { AnimationCreateForm } from "./animationManager/AnimationCreateForm";
import { AnimationDetailEditor } from "./animationManager/AnimationDetailEditor";
import {
	type AnimationFilterKind,
	AnimationInventoryList,
	AnimationManagerTopBar,
} from "./animationManager/AnimationInventoryList";
import {
	type AnimationEditDraft,
	buildAnimationUpdatePayload,
	countAnimationsByKind,
	createAnimationEditDraft,
	isAnimationDraftDirty,
	validateAnimationUploadFiles,
} from "./animationManager/animationDraftHelpers";
import { type AnimationLiveDraftPatch, buildLiveDraftAnimation } from "./animationPanelUtils";

export interface AnimationManagerPanelProps {
	api: StudioApiClient;
	animations: PetAnimationView[];
	loading: boolean;
	expressions?: readonly string[];
	motionGroups?: readonly string[];
	modelLabels?: Live2DModelLabels | null;
	activePoseOverrideId: string | null;
	activePropOverlayIds: readonly string[];
	activeLive2DPerformanceId?: string | null;
	onTogglePosePreview: (anim: PetAnimationView | null) => void;
	onTogglePropPreview: (anim: PetAnimationView) => void;
	onRemovePropPreview: (id: string) => void;
	onToggleLive2DPerformancePreview?: (
		anim: PetAnimationView,
		opts?: { forceApply?: boolean },
	) => void;
	onDraftAnimationChange: (override: { id: string; animation: PetAnimationView } | null) => void;
	onDirtyChange?: (dirty: boolean) => void;
	onAnimationsChange: Dispatch<SetStateAction<PetAnimationView[]>>;
	onRefresh: () => Promise<void>;
	onFeedback: (fb: { ok: boolean; text: string }) => void;
}

const INITIAL_DRAFT: AnimationEditDraft = {
	name: "",
	description: "",
	kind: "pose_override",
	fps: 8,
	loop: true,
	fadeMs: 220,
	placement: { ...DEFAULT_PET_ANIMATION_PLACEMENT },
	live2d: {},
	stageEffect: "none",
	propOverlayIds: [],
	mirrorOnMove: true,
};

export function AnimationManagerPanel({
	api,
	animations,
	loading,
	expressions = [],
	motionGroups = [],
	modelLabels,
	activePoseOverrideId,
	activePropOverlayIds,
	activeLive2DPerformanceId = null,
	onTogglePosePreview,
	onTogglePropPreview,
	onRemovePropPreview,
	onToggleLive2DPerformancePreview,
	onDraftAnimationChange,
	onDirtyChange,
	onAnimationsChange,
	onRefresh,
	onFeedback,
}: AnimationManagerPanelProps) {
	const confirm = useConfirm();
	const [filterKind, setFilterKind] = useState<AnimationFilterKind>("all");
	const [selectedId, setSelectedId] = useState("");
	const [uploadOpen, setUploadOpen] = useState(false);
	const [uploading, setUploading] = useState(false);
	const [draft, setDraft] = useState<AnimationEditDraft>(INITIAL_DRAFT);
	const [saving, setSaving] = useState(false);
	const [replacingFrames, setReplacingFrames] = useState(false);
	const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);
	const [deletingId, setDeletingId] = useState<string | null>(null);

	const syncedIdRef = useRef<string | null>(null);
	const isDirtyRef = useRef(false);
	const writeAbortRef = useRef<AbortController | null>(null);
	const anyBusy = uploading || saving || replacingFrames || deletingId !== null;

	const beginWrite = useCallback((): AbortController | null => {
		if (writeAbortRef.current !== null) return null;
		const ctrl = new AbortController();
		writeAbortRef.current = ctrl;
		return ctrl;
	}, []);

	const finishWrite = useCallback((ctrl: AbortController) => {
		if (writeAbortRef.current === ctrl) {
			writeAbortRef.current = null;
		}
	}, []);

	useEffect(() => {
		return () => {
			writeAbortRef.current?.abort();
			writeAbortRef.current = null;
			onDirtyChange?.(false);
		};
	}, [onDirtyChange]);

	const filtered = useMemo(
		() => (filterKind === "all" ? animations : animations.filter((a) => a.kind === filterKind)),
		[animations, filterKind],
	);
	const availablePropOverlays = useMemo(
		() => animations.filter((a) => a.kind === "prop_overlay"),
		[animations],
	);
	const selected = useMemo(
		() => animations.find((a) => a.id === selectedId) ?? filtered[0] ?? animations[0] ?? null,
		[animations, filtered, selectedId],
	);
	const countsByKind = useMemo(() => countAnimationsByKind(animations), [animations]);

	useEffect(() => {
		if (!selected) {
			syncedIdRef.current = null;
			onDraftAnimationChange(null);
			return;
		}
		if (syncedIdRef.current !== selected.id) {
			syncedIdRef.current = selected.id;
			setDraft(createAnimationEditDraft(selected));
			onDraftAnimationChange(null);
			return;
		}
		if (!isDirtyRef.current) {
			setDraft(createAnimationEditDraft(selected));
		}
	}, [selected, onDraftAnimationChange]);

	const isDirty = useMemo(() => isAnimationDraftDirty(selected, draft), [selected, draft]);
	isDirtyRef.current = isDirty;

	useEffect(() => {
		onDirtyChange?.(isDirty);
	}, [isDirty, onDirtyChange]);

	const handleSelectAnimation = useCallback(
		(nextId: string) => {
			if (nextId === selected?.id || !isDirtyRef.current) {
				setUploadOpen(false);
				setSelectedId(nextId);
				return;
			}
			void confirm({
				title: "切换演出素材",
				message: "当前素材有未保存的设置修改，切换条目会丢失未保存内容，确定切换吗？",
				confirmLabel: "确定切换",
				tone: "warning",
			}).then((ok) => {
				if (ok) {
					setUploadOpen(false);
					setSelectedId(nextId);
				}
			});
		},
		[selected?.id, confirm],
	);

	function handlePatchDraft(
		patch: Partial<AnimationEditDraft>,
		livePatch?: AnimationLiveDraftPatch,
	) {
		const next = { ...draft, ...patch };
		setDraft(next);
		if (selected && livePatch) {
			onDraftAnimationChange({
				id: selected.id,
				animation: buildLiveDraftAnimation(selected, livePatch, next),
			});
		}
	}

	const validateAnimationFiles = useCallback(
		(fileList: FileList | null): File[] | null => {
			const res = validateAnimationUploadFiles(fileList);
			if (!res) return null;
			if ("error" in res) {
				onFeedback({ ok: false, text: res.error });
				return null;
			}
			return res.files;
		},
		[onFeedback],
	);

	async function handleReplaceFrames(fileList: FileList | null) {
		if (!selected || anyBusy) return;
		const sorted = validateAnimationFiles(fileList);
		if (!sorted) return;
		const ctrl = beginWrite();
		if (!ctrl) return;
		setReplacingFrames(true);
		try {
			const updated = await api.replaceStudioPetAnimationFrames(selected.id, sorted, ctrl.signal);
			if (ctrl.signal.aborted) return;
			onAnimationsChange((prev) => prev.map((a) => (a.id === updated.id ? updated : a)));
			const isUpdatedVideo = isVideoFrameMime(
				updated.frames[0]?.mimeType,
				updated.frames[0]?.filename,
			);
			onFeedback({
				ok: true,
				text: isUpdatedVideo
					? `已替换「${updated.name}」为透明 WebM 循环播片，桌宠端即时生效`
					: `已替换「${updated.name}」的动画素材帧（共 ${updated.frameCount} 张），桌宠端即时生效`,
			});
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") return;
			onFeedback({
				ok: false,
				text: err instanceof Error ? err.message : "替换动画图片帧失败",
			});
		} finally {
			finishWrite(ctrl);
			setReplacingFrames(false);
		}
	}

	async function handleSaveSelected() {
		if (!selected || anyBusy) return;
		const targetId = selected.id;
		const prevKind = selected.kind;
		const trimmedName = draft.name.trim();
		if (!trimmedName) {
			onFeedback({ ok: false, text: "素材名称不能为空" });
			return;
		}
		const ctrl = beginWrite();
		if (!ctrl) return;
		setSaving(true);
		try {
			const payload = buildAnimationUpdatePayload(selected, draft, trimmedName);
			const updated = await api.updateStudioPetAnimation(targetId, payload, ctrl.signal);
			if (ctrl.signal.aborted) return;
			onAnimationsChange((prev) => prev.map((a) => (a.id === updated.id ? updated : a)));
			if (updated.kind !== prevKind) {
				if (prevKind === "pose_override" && activePoseOverrideId === updated.id) {
					onTogglePosePreview(null);
				}
				if (prevKind === "prop_overlay") {
					onRemovePropPreview(updated.id);
				}
			}
			if (syncedIdRef.current === targetId) {
				setDraft(createAnimationEditDraft(updated));
				onDraftAnimationChange(null);
			}
			if (updated.kind === "live2d_performance" && activeLive2DPerformanceId === updated.id) {
				onToggleLive2DPerformancePreview?.(updated, { forceApply: true });
			}
			onFeedback({ ok: true, text: `已保存「${updated.name}」的播放与位置设置` });
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") return;
			onFeedback({
				ok: false,
				text: err instanceof Error ? err.message : "保存动画设置失败",
			});
		} finally {
			finishWrite(ctrl);
			setSaving(false);
		}
	}

	async function handleDelete(item: PetAnimationView) {
		if (anyBusy || item.builtin) return;
		const ctrl = beginWrite();
		if (!ctrl) return;
		setDeletingId(item.id);
		try {
			await api.deleteStudioPetAnimation(item.id, ctrl.signal);
			if (ctrl.signal.aborted) return;
			setConfirmDeleteId(null);
			if (activePoseOverrideId === item.id) onTogglePosePreview(null);
			if (activeLive2DPerformanceId === item.id) onToggleLive2DPerformancePreview?.(item);
			onRemovePropPreview(item.id);
			onAnimationsChange((prev) => prev.filter((a) => a.id !== item.id));
			if (syncedIdRef.current === item.id) {
				syncedIdRef.current = null;
				onDraftAnimationChange(null);
				setSelectedId("");
			}
			onFeedback({ ok: true, text: `已删除素材「${item.name}」` });
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") return;
			onFeedback({
				ok: false,
				text: err instanceof Error ? err.message : "删除素材失败",
			});
		} finally {
			finishWrite(ctrl);
			setDeletingId(null);
		}
	}

	function handleTogglePreview(item: PetAnimationView) {
		const applyPreview = () => {
			setUploadOpen(false);
			setSelectedId(item.id);
			if (item.kind === "live2d_performance") {
				const previewTarget =
					selected && item.id === selected.id
						? {
								...item,
								name: draft.name.trim() || item.name,
								live2d: draft.live2d,
								stageEffect: draft.stageEffect,
								propOverlayIds: draft.propOverlayIds,
							}
						: item;
				onToggleLive2DPerformancePreview?.(previewTarget);
			} else if (item.kind === "pose_override") {
				onTogglePosePreview(activePoseOverrideId === item.id ? null : item);
			} else if (item.kind === "prop_overlay") {
				onTogglePropPreview(item);
			}
		};
		if (item.id === selected?.id || !isDirtyRef.current) {
			applyPreview();
			return;
		}
		void confirm({
			title: "切换试播素材",
			message: "当前素材有未保存的设置修改，切换试播条目会丢失未保存内容，确定切换吗？",
			confirmLabel: "确定切换",
			tone: "warning",
		}).then((ok) => {
			if (ok) applyPreview();
		});
	}

	return (
		<div className="flex flex-1 flex-col gap-3 text-xs lg:min-h-0">
			<AnimationManagerTopBar
				filterKind={filterKind}
				countsByKind={countsByKind}
				uploadOpen={uploadOpen}
				loading={loading}
				anyBusy={anyBusy}
				onFilterKindChange={setFilterKind}
				onToggleUploadOpen={() => setUploadOpen((v) => !v)}
				onRefresh={() => void onRefresh()}
			/>

			<div className="grid flex-1 gap-3 lg:min-h-0 lg:grid-cols-12">
				<AnimationInventoryList
					items={filtered}
					selectedId={selected?.id ?? null}
					uploadOpen={uploadOpen}
					modelLabels={modelLabels}
					activePoseOverrideId={activePoseOverrideId}
					activePropOverlayIds={activePropOverlayIds}
					activeLive2DPerformanceId={activeLive2DPerformanceId}
					confirmDeleteId={confirmDeleteId}
					deletingId={deletingId}
					anyBusy={anyBusy}
					onSelect={handleSelectAnimation}
					onTogglePreview={handleTogglePreview}
					onRequestDelete={setConfirmDeleteId}
					onConfirmDelete={(item) => void handleDelete(item)}
					onCancelDelete={() => setConfirmDeleteId(null)}
				/>

				<div className="flex flex-col lg:col-span-7 lg:min-h-0">
					{uploadOpen || !selected ? (
						<AnimationCreateForm
							api={api}
							anyBusy={anyBusy}
							uploading={uploading}
							hasSelected={Boolean(selected)}
							expressions={expressions}
							motionGroups={motionGroups}
							modelLabels={modelLabels}
							availablePropOverlays={availablePropOverlays}
							beginWrite={beginWrite}
							finishWrite={finishWrite}
							onUploadingChange={setUploading}
							onValidateFiles={validateAnimationFiles}
							onCreated={(created) => {
								onAnimationsChange((prev) => [...prev, created]);
								syncedIdRef.current = null;
								setSelectedId(created.id);
								setUploadOpen(false);
							}}
							onCancel={() => setUploadOpen(false)}
							onFeedback={onFeedback}
						/>
					) : (
						<AnimationDetailEditor
							selected={selected}
							draft={draft}
							isDirty={isDirty}
							anyBusy={anyBusy}
							saving={saving}
							replacingFrames={replacingFrames}
							activeLive2DPerformanceId={activeLive2DPerformanceId}
							expressions={expressions}
							motionGroups={motionGroups}
							modelLabels={modelLabels}
							availablePropOverlays={availablePropOverlays}
							onPatchDraft={handlePatchDraft}
							onKindChange={(nextKind) => {
								if (nextKind !== selected.kind) {
									setDraft((prev) => ({ ...prev, kind: nextKind }));
									if (activePoseOverrideId === selected.id) onTogglePosePreview(null);
									if (activePropOverlayIds.includes(selected.id)) {
										onRemovePropPreview(selected.id);
									}
									onDraftAnimationChange(null);
								} else {
									handlePatchDraft({ kind: nextKind }, { kind: nextKind });
								}
							}}
							onToggleLive2DPreview={() =>
								onToggleLive2DPerformancePreview?.({
									...selected,
									name: draft.name.trim() || selected.name,
									live2d: draft.live2d,
									stageEffect: draft.stageEffect,
									propOverlayIds: draft.propOverlayIds,
								})
							}
							onReplaceFrames={(files) => void handleReplaceFrames(files)}
							onSave={() => void handleSaveSelected()}
							onFeedback={onFeedback}
						/>
					)}
				</div>
			</div>
		</div>
	);
}
