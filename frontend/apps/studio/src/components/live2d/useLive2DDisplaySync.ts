import {
	DEFAULT_LIVE2D_DISPLAY,
	type Live2DDisplayConfig,
	type Live2DModelView,
	type StudioApiClient,
	normalizeLive2DDisplay,
} from "@muxiaokui/shared";
import type { CSSProperties, MutableRefObject } from "react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";

export type StageBackdropMode = "dark" | "light" | "checker";

export const STAGE_BACKDROP_STYLES: Record<StageBackdropMode, CSSProperties> = {
	dark: {
		background:
			"radial-gradient(circle at 50% 35%, rgba(92, 114, 186, 0.28), rgba(17, 21, 34, 0.96) 72%)",
	},
	light: {
		background:
			"radial-gradient(circle at 50% 30%, rgba(255, 252, 245, 0.98), rgba(232, 226, 214, 0.95) 78%)",
	},
	checker: {
		backgroundColor: "#d6d3cb",
		backgroundImage:
			"linear-gradient(45deg, #b8b4aa 25%, transparent 25%), linear-gradient(-45deg, #b8b4aa 25%, transparent 25%), linear-gradient(45deg, transparent 75%, #b8b4aa 75%), linear-gradient(-45deg, transparent 75%, #b8b4aa 75%)",
		backgroundSize: "24px 24px",
		backgroundPosition: "0 0, 0 12px, 12px -12px, -12px 0",
	},
};

export function displayEquals(a: Live2DDisplayConfig, b: Live2DDisplayConfig): boolean {
	return (
		Math.abs(a.scale - b.scale) < 0.001 &&
		Math.abs(a.offsetX - b.offsetX) < 0.001 &&
		Math.abs(a.offsetY - b.offsetY) < 0.001
	);
}

export interface UseLive2DDisplaySyncParams {
	api: StudioApiClient;
	selectedModel: Live2DModelView | null;
	syncedModelIdRef: MutableRefObject<string | null>;
	updateModelInState: (updated: Live2DModelView) => void;
	setFeedback: (fb: { ok: boolean; text: string } | null) => void;
}

export function useLive2DDisplaySync({
	api,
	selectedModel,
	syncedModelIdRef,
	updateModelInState,
	setFeedback,
}: UseLive2DDisplaySyncParams) {
	const [draftDisplay, setDraftDisplay] = useState<Live2DDisplayConfig>({
		...DEFAULT_LIVE2D_DISPLAY,
	});
	const [savingDisplay, setSavingDisplay] = useState(false);

	const draftDisplayRef = useRef(draftDisplay);
	draftDisplayRef.current = draftDisplay;
	const previewThrottleTimerRef = useRef<number | null>(null);
	const lastPreviewSentAtRef = useRef(0);
	const pendingPreviewRef = useRef<{ modelId: string; display: Live2DDisplayConfig } | null>(null);
	const previewAbortRef = useRef<AbortController | null>(null);
	const autoSaveTimerRef = useRef<number | null>(null);
	const displaySaveAbortRef = useRef<AbortController | null>(null);

	const selectedModelId = selectedModel?.id ?? "";
	const selectedSavedScale = selectedModel?.display.scale;
	const selectedSavedOffsetX = selectedModel?.display.offsetX;
	const selectedSavedOffsetY = selectedModel?.display.offsetY;

	const savedDisplay = useMemo(
		() =>
			normalizeLive2DDisplay(
				selectedSavedScale != null && selectedSavedOffsetX != null && selectedSavedOffsetY != null
					? {
							scale: selectedSavedScale,
							offsetX: selectedSavedOffsetX,
							offsetY: selectedSavedOffsetY,
						}
					: undefined,
			),
		[selectedSavedScale, selectedSavedOffsetX, selectedSavedOffsetY],
	);
	const displayDirty = selectedModel !== null && !displayEquals(draftDisplay, savedDisplay);

	const clearPendingDisplaySync = useCallback(() => {
		if (previewThrottleTimerRef.current !== null) {
			window.clearTimeout(previewThrottleTimerRef.current);
			previewThrottleTimerRef.current = null;
		}
		if (autoSaveTimerRef.current !== null) {
			window.clearTimeout(autoSaveTimerRef.current);
			autoSaveTimerRef.current = null;
		}
		pendingPreviewRef.current = null;
		previewAbortRef.current?.abort();
		previewAbortRef.current = null;
		if (displaySaveAbortRef.current !== null) {
			displaySaveAbortRef.current.abort();
			displaySaveAbortRef.current = null;
			setSavingDisplay(false);
		}
	}, []);

	useEffect(() => {
		return () => {
			clearPendingDisplaySync();
		};
	}, [clearPendingDisplaySync]);

	const prevSelectedIdRef = useRef(selectedModelId);
	useEffect(() => {
		if (prevSelectedIdRef.current !== selectedModelId) {
			prevSelectedIdRef.current = selectedModelId;
			clearPendingDisplaySync();
		}
	}, [selectedModelId, clearPendingDisplaySync]);

	const flushLivePreview = useCallback(() => {
		const pending = pendingPreviewRef.current;
		if (!pending) {
			return;
		}
		pendingPreviewRef.current = null;
		lastPreviewSentAtRef.current = performance.now();
		previewAbortRef.current?.abort();
		const ctrl = new AbortController();
		previewAbortRef.current = ctrl;
		void api.previewStudioLive2DDisplay(pending.modelId, pending.display, ctrl.signal).catch(() => {
			// Best-effort live preview; debounced save persists authoritative value right after.
		});
	}, [api]);

	const persistDisplay = useCallback(
		async (targetId: string, submittedDisplay: Live2DDisplayConfig, showFeedback: boolean) => {
			displaySaveAbortRef.current?.abort();
			const ctrl = new AbortController();
			displaySaveAbortRef.current = ctrl;
			setSavingDisplay(true);
			if (showFeedback) {
				setFeedback(null);
			}
			try {
				const updated = await api.updateStudioLive2D(
					targetId,
					{ display: submittedDisplay },
					ctrl.signal,
				);
				if (ctrl.signal.aborted) {
					return;
				}
				updateModelInState(updated);
				if (
					syncedModelIdRef.current === targetId &&
					displayEquals(draftDisplayRef.current, submittedDisplay)
				) {
					setDraftDisplay(normalizeLive2DDisplay(updated.display));
				}
				if (showFeedback) {
					setFeedback({
						ok: true,
						text: `已保存并同步「${updated.name}」的画面位置与大小（缩放 ${updated.display.scale.toFixed(2)}x）`,
					});
				}
			} catch (err) {
				if (ctrl.signal.aborted || (err instanceof DOMException && err.name === "AbortError")) {
					return;
				}
				setFeedback({
					ok: false,
					text: err instanceof Error ? err.message : "保存构图参数失败",
				});
			} finally {
				if (displaySaveAbortRef.current === ctrl) {
					displaySaveAbortRef.current = null;
					setSavingDisplay(false);
				}
			}
		},
		[api, syncedModelIdRef, updateModelInState, setFeedback],
	);

	const applyDraftDisplayChange = useCallback(
		(nextDisplay: Live2DDisplayConfig) => {
			const normalized = normalizeLive2DDisplay(nextDisplay);
			setDraftDisplay(normalized);
			if (!selectedModel || !selectedModel.active) {
				return;
			}
			const targetId = selectedModel.id;
			// 1. Throttled (~40ms) real-time SSE preview broadcast so Player responds immediately while dragging.
			pendingPreviewRef.current = { modelId: targetId, display: normalized };
			const elapsed = performance.now() - lastPreviewSentAtRef.current;
			if (elapsed >= 40) {
				if (previewThrottleTimerRef.current !== null) {
					window.clearTimeout(previewThrottleTimerRef.current);
					previewThrottleTimerRef.current = null;
				}
				flushLivePreview();
			} else if (previewThrottleTimerRef.current === null) {
				previewThrottleTimerRef.current = window.setTimeout(
					() => {
						previewThrottleTimerRef.current = null;
						flushLivePreview();
					},
					Math.max(10, 40 - elapsed),
				);
			}

			// 2. Debounced (380ms) quiet persistence so the new framing survives restarts automatically.
			if (autoSaveTimerRef.current !== null) {
				window.clearTimeout(autoSaveTimerRef.current);
			}
			autoSaveTimerRef.current = window.setTimeout(() => {
				autoSaveTimerRef.current = null;
				void persistDisplay(targetId, normalized, false);
			}, 380);
		},
		[selectedModel, flushLivePreview, persistDisplay],
	);

	const handleSaveDisplay = useCallback(async () => {
		if (!selectedModel || savingDisplay) {
			return;
		}
		if (autoSaveTimerRef.current !== null) {
			window.clearTimeout(autoSaveTimerRef.current);
			autoSaveTimerRef.current = null;
		}
		const targetId = selectedModel.id;
		const submittedDisplay = normalizeLive2DDisplay(draftDisplay);
		await persistDisplay(targetId, submittedDisplay, true);
	}, [selectedModel, savingDisplay, draftDisplay, persistDisplay]);

	const abandonedPreviewRef = useRef<{
		active: boolean;
		modelId: string;
		displayDirty: boolean;
		savedDisplay: Live2DDisplayConfig;
	}>({
		active: false,
		modelId: "",
		displayDirty: false,
		savedDisplay,
	});
	abandonedPreviewRef.current = {
		active: Boolean(selectedModel?.active),
		modelId: selectedModel?.id ?? "",
		displayDirty,
		savedDisplay,
	};

	const rollbackAbandonedActivePreview = useCallback(() => {
		const snap = abandonedPreviewRef.current;
		if (!snap.active || !snap.displayDirty || !snap.modelId) {
			return;
		}
		snap.displayDirty = false;
		clearPendingDisplaySync();
		void api.previewStudioLive2DDisplay(snap.modelId, snap.savedDisplay).catch(() => {
			// Best-effort revert so Player does not remain stuck on an abandoned draft preview.
		});
	}, [api, clearPendingDisplaySync]);

	useEffect(() => {
		return () => {
			rollbackAbandonedActivePreview();
		};
	}, [rollbackAbandonedActivePreview]);

	return {
		draftDisplay,
		setDraftDisplay,
		savingDisplay,
		displayDirty,
		applyDraftDisplayChange,
		handleSaveDisplay,
		rollbackAbandonedActivePreview,
	};
}
