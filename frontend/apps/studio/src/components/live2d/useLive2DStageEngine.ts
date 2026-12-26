import {
	DEFAULT_LIVE2D_DISPLAY,
	type Live2DDisplayConfig,
	type Live2DHeadTransform,
	type Live2DLoadedMetadata,
	type Live2DModelView,
	Live2DStageEngine,
	type Live2DStageStatus,
	type VoiceCueAuditionPlayer,
	normalizeLive2DDisplay,
} from "@muxiaokui/shared";
import type { MutableRefObject } from "react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { HeadTransformSubscriber } from "../pet/PetStageOverlay";

export type StageDockTab = "framing" | "expressions" | "lipsync";

const EMPTY_STRING_LIST: readonly string[] = [];

export interface UseLive2DStageEngineParams {
	selectedModel: Live2DModelView | null;
	draftDisplay: Live2DDisplayConfig;
	reloadNonce: number;
	engineRef: MutableRefObject<Live2DStageEngine | null>;
	headTransformRef: MutableRefObject<Live2DHeadTransform | null>;
	auditionPlayerRef: MutableRefObject<VoiceCueAuditionPlayer | null>;
	motionTriggerSeqRef: MutableRefObject<number>;
	beforeLive2DTestRef: MutableRefObject<() => void>;
}

export function useLive2DStageEngine({
	selectedModel,
	draftDisplay,
	reloadNonce,
	engineRef,
	headTransformRef,
	auditionPlayerRef,
	motionTriggerSeqRef,
	beforeLive2DTestRef,
}: UseLive2DStageEngineParams) {
	const stageHostRef = useRef<HTMLDivElement | null>(null);
	const headTransformListenersRef = useRef<Set<(transform: Live2DHeadTransform | null) => void>>(
		new Set(),
	);

	const [pointerTracking, setPointerTracking] = useState(true);
	const [stageDockTab, setStageDockTab] = useState<StageDockTab>("framing");
	const [stageStatus, setStageStatus] = useState<Live2DStageStatus>({
		phase: "idle",
		modelId: null,
		error: null,
	});
	const [runtimeMeta, setRuntimeMeta] = useState<Live2DLoadedMetadata | null>(null);
	const [activeExpression, setActiveExpression] = useState<string | null>(null);
	const [lastMotion, setLastMotion] = useState<string | null>(null);
	const [mouthSlider, setMouthSlider] = useState(0);
	const [manualMouthActive, setManualMouthActive] = useState(false);
	const [waveSimulating, setWaveSimulating] = useState(false);
	const waveSimulatingRef = useRef(false);
	waveSimulatingRef.current = waveSimulating;

	const subscribeHeadTransform = useCallback<HeadTransformSubscriber>((listener) => {
		headTransformListenersRef.current.add(listener);
		return () => {
			headTransformListenersRef.current.delete(listener);
		};
	}, []);

	// Initialize headless Live2D PixiJS stage engine once on mount.
	useEffect(() => {
		const host = stageHostRef.current;
		if (!host) {
			return;
		}
		const engine = new Live2DStageEngine(host, {
			pointerTracking: true,
			fillRatio: 0.9,
			onStatusChange: (status) => setStageStatus(status),
			onMetadata: (meta) => setRuntimeMeta(meta),
			onMotionFinish: (finishedGroup) => {
				setLastMotion((prev) =>
					prev !== null && (finishedGroup === null || prev === finishedGroup) ? null : prev,
				);
			},
			onFrameTransform: (transform) => {
				headTransformRef.current = transform;
				for (const listener of headTransformListenersRef.current) {
					listener(transform);
				}
			},
		});
		engineRef.current = engine;
		return () => {
			engine.dispose();
			if (engineRef.current === engine) {
				engineRef.current = null;
			}
			headTransformRef.current = null;
		};
	}, [engineRef, headTransformRef]);

	const selectedPreviewUrl = selectedModel?.previewModelUrl || selectedModel?.modelUrl || "";
	const selectedVersionTag = selectedModel?.versionTag ?? "";
	const selectedModelKey = selectedModel ? `${selectedModel.id}:${selectedVersionTag}` : "";
	const selectedModelId = selectedModel?.id ?? "";
	const selectedLipSyncKey = (selectedModel?.lipSyncParams ?? []).join(",");
	const initialLoadDisplayRef = useRef<Live2DDisplayConfig>({ ...DEFAULT_LIVE2D_DISPLAY });
	initialLoadDisplayRef.current = normalizeLive2DDisplay(selectedModel?.display);

	useEffect(() => {
		const engine = engineRef.current;
		if (
			reloadNonce < 0 ||
			!engine ||
			!selectedModelKey ||
			!selectedModelId ||
			!selectedPreviewUrl
		) {
			return;
		}
		engine.setManualMouthOpen(null);
		engine.setTargetRms(0);
		const lipSyncParams = selectedLipSyncKey ? selectedLipSyncKey.split(",") : [];
		void engine.load({
			id: selectedModelId,
			modelUrl: selectedPreviewUrl,
			display: initialLoadDisplayRef.current,
			lipSyncParams,
		});
	}, [
		engineRef,
		selectedModelKey,
		selectedModelId,
		selectedPreviewUrl,
		selectedLipSyncKey,
		reloadNonce,
	]);

	useEffect(() => {
		engineRef.current?.setDisplay(draftDisplay);
	}, [engineRef, draftDisplay]);

	useEffect(() => {
		engineRef.current?.setPointerTracking(pointerTracking);
	}, [engineRef, pointerTracking]);

	// Simulated speech waveform for testing real-time LipSyncSmoother without microphone/TTS.
	useEffect(() => {
		if (!waveSimulating) {
			if (!auditionPlayerRef.current?.isPlaying()) {
				engineRef.current?.setTargetRms(0);
			}
			return;
		}
		auditionPlayerRef.current?.stop();
		setManualMouthActive(false);
		engineRef.current?.setManualMouthOpen(null);
		let rafId = 0;
		const startMs = performance.now();
		const tick = (nowMs: number) => {
			const t = (nowMs - startMs) / 1000;
			const phraseGate = Math.sin(t * 1.45) > -0.45 ? 1 : 0;
			const syllable = Math.abs(Math.sin(t * 13.2) * 0.65 + Math.sin(t * 7.8) * 0.35);
			const rms = phraseGate * (0.04 + syllable * 0.2);
			engineRef.current?.setTargetRms(rms);
			rafId = window.requestAnimationFrame(tick);
		};
		rafId = window.requestAnimationFrame(tick);
		return () => {
			window.cancelAnimationFrame(rafId);
			if (!auditionPlayerRef.current?.isPlaying()) {
				engineRef.current?.setTargetRms(0);
			}
		};
	}, [waveSimulating, engineRef, auditionPlayerRef]);

	const releaseMouthTestOverride = useCallback(() => {
		waveSimulatingRef.current = false;
		setWaveSimulating(false);
		setManualMouthActive(false);
		setMouthSlider(0);
		engineRef.current?.setManualMouthOpen(null);
	}, [engineRef]);

	const handleSelectExpression = useCallback(
		(name: string | null) => {
			beforeLive2DTestRef.current();
			releaseMouthTestOverride();
			setActiveExpression(name);
			void engineRef.current?.playExpression(name);
		},
		[beforeLive2DTestRef, releaseMouthTestOverride, engineRef],
	);

	const handleTriggerMotion = useCallback(
		(group: string) => {
			beforeLive2DTestRef.current();
			releaseMouthTestOverride();
			const engine = engineRef.current;
			if (!engine) {
				setLastMotion(null);
				return;
			}
			const seq = ++motionTriggerSeqRef.current;
			if (engine.isIdleMotionGroup(group)) {
				setLastMotion(null);
				void engine.playMotion(group);
				return;
			}
			setLastMotion(group);
			void engine.playMotion(group).then((started) => {
				if (seq !== motionTriggerSeqRef.current) {
					return;
				}
				if (started) {
					setLastMotion(group);
					return;
				}
				if (engine.getActiveMotionGroup() === group) {
					return;
				}
				setLastMotion((prev) => (prev === group ? null : prev));
			});
		},
		[beforeLive2DTestRef, releaseMouthTestOverride, motionTriggerSeqRef, engineRef],
	);

	const handleChangeStageDockTab = useCallback(
		(nextTab: StageDockTab) => {
			if (nextTab === "expressions") {
				releaseMouthTestOverride();
			}
			setStageDockTab(nextTab);
		},
		[releaseMouthTestOverride],
	);

	const handleMouthSliderChange = useCallback(
		(rawVal: number) => {
			beforeLive2DTestRef.current();
			auditionPlayerRef.current?.stop();
			waveSimulatingRef.current = false;
			setWaveSimulating(false);
			setMouthSlider(rawVal);
			setManualMouthActive(true);
			engineRef.current?.setManualMouthOpen(rawVal);
		},
		[beforeLive2DTestRef, auditionPlayerRef, engineRef],
	);

	const handleReleaseManualMouth = useCallback(() => {
		setManualMouthActive(false);
		setMouthSlider(0);
		engineRef.current?.setManualMouthOpen(null);
	}, [engineRef]);

	const handleToggleWaveSimulating = useCallback(() => {
		const next = !waveSimulatingRef.current;
		if (next) {
			beforeLive2DTestRef.current();
		}
		waveSimulatingRef.current = next;
		setWaveSimulating(next);
	}, [beforeLive2DTestRef]);

	const expressions =
		runtimeMeta && runtimeMeta.expressions.length > 0
			? runtimeMeta.expressions
			: (selectedModel?.expressions ?? EMPTY_STRING_LIST);
	const defaultModelExpression = useMemo(
		() => expressions.find((e) => e.trim().toLowerCase() === "default") ?? null,
		[expressions],
	);
	const selectableExpressions = useMemo(
		() =>
			defaultModelExpression
				? expressions.filter((e) => e !== defaultModelExpression)
				: expressions,
		[expressions, defaultModelExpression],
	);
	const isDefaultExpressionActive =
		activeExpression === null ||
		(defaultModelExpression !== null && activeExpression === defaultModelExpression);
	const motionGroups =
		runtimeMeta && runtimeMeta.motionGroups.length > 0
			? runtimeMeta.motionGroups
			: (selectedModel?.motionGroups ?? EMPTY_STRING_LIST);

	const resetForModelSwitch = useCallback(() => {
		setRuntimeMeta(null);
		setActiveExpression(null);
		motionTriggerSeqRef.current += 1;
		setLastMotion(null);
		setManualMouthActive(false);
		waveSimulatingRef.current = false;
		setWaveSimulating(false);
		setMouthSlider(0);
	}, [motionTriggerSeqRef]);

	return {
		stageHostRef,
		subscribeHeadTransform,
		pointerTracking,
		setPointerTracking,
		stageDockTab,
		stageStatus,
		setRuntimeMeta,
		selectedModelKey,
		activeExpression,
		setActiveExpression,
		lastMotion,
		setLastMotion,
		mouthSlider,
		manualMouthActive,
		waveSimulating,
		expressions,
		defaultModelExpression,
		selectableExpressions,
		isDefaultExpressionActive,
		motionGroups,
		resetForModelSwitch,
		releaseMouthTestOverride,
		handleSelectExpression,
		handleTriggerMotion,
		handleChangeStageDockTab,
		handleMouthSliderChange,
		handleReleaseManualMouth,
		handleToggleWaveSimulating,
	};
}
