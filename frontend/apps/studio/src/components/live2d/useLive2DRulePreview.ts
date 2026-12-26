import {
	type GracefulPetStepResolution,
	type Live2DStageEngine,
	type Live2DStageStatus,
	type PetAnimationView,
	type PetAssetCatalog,
	type PetInteractionRule,
	type PetItemAnchor,
	type PetItemView,
	type PetRuleExecutionState,
	type PetStageEffect,
	VoiceCueAuditionPlayer,
	advanceRuleExecution,
	getRuleTotalSteps,
	isIdleMotionGroup,
	isUntilStateExitStep,
	resolveStepAssetsGracefully,
	startRuleExecution,
} from "@muxiaokui/shared";
import type { MutableRefObject } from "react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { RuleStagePreview } from "./RulePreviewHud";
import {
	capPreviewExecutionState,
	resolveStagePreviewEquippedItems,
	resolveStagePreviewPoseOverride,
	resolveStagePreviewPropOverlays,
	resolveStagePreviewStageEffect,
	useHeadWobblePreviewEffect,
} from "./stagePreviewHelpers";

export interface UseLive2DRulePreviewParams {
	selectedModelKey: string;
	stagePhase: Live2DStageStatus["phase"];
	petItems: readonly PetItemView[];
	animations: readonly PetAnimationView[];
	engineRef: MutableRefObject<Live2DStageEngine | null>;
	auditionPlayerRef: MutableRefObject<VoiceCueAuditionPlayer | null>;
	motionTriggerSeqRef: MutableRefObject<number>;
	petAssetCatalogRef: MutableRefObject<PetAssetCatalog>;
	setActiveExpression: (exp: string | null) => void;
	setLastMotion: (group: string | null) => void;
	releaseMouthTestOverride: () => void;
	setFeedback: (fb: { ok: boolean; text: string } | null) => void;
}

export function useLive2DRulePreview({
	selectedModelKey,
	stagePhase,
	petItems,
	animations,
	engineRef,
	auditionPlayerRef,
	motionTriggerSeqRef,
	petAssetCatalogRef,
	setActiveExpression,
	setLastMotion,
	releaseMouthTestOverride,
	setFeedback,
}: UseLive2DRulePreviewParams) {
	const [previewItemId, setPreviewItemId] = useState<string | null>(null);
	const [draftItemAnchorOverride, setDraftItemAnchorOverride] = useState<{
		id: string;
		anchor: PetItemAnchor;
	} | null>(null);
	const [activePoseOverrideId, setActivePoseOverrideId] = useState<string | null>(null);
	const [activePropOverlayIds, setActivePropOverlayIds] = useState<string[]>([]);
	const [activeLive2DPerformanceId, setActiveLive2DPerformanceId] = useState<string | null>(null);
	const [live2DPerformanceStageEffect, setLive2DPerformanceStageEffect] =
		useState<PetStageEffect>("none");
	const [draftAnimationOverride, setDraftAnimationOverride] = useState<{
		id: string;
		animation: PetAnimationView;
	} | null>(null);
	const [poseCanvasFade, setPoseCanvasFade] = useState<{ hidden: boolean; fadeMs: number }>({
		hidden: false,
		fadeMs: 220,
	});
	const [auditioningLineId, setAuditioningLineId] = useState<string | null>(null);
	const [rulePreview, setRulePreview] = useState<RuleStagePreview | null>(null);

	const rulePreviewExecutionRef = useRef<PetRuleExecutionState | null>(null);
	const rulePreviewTimerRef = useRef<number | null>(null);

	// Initialize VoiceCueAuditionPlayer to feed live RMS directly into Live2DStageEngine lip-sync.
	useEffect(() => {
		const player = new VoiceCueAuditionPlayer({
			onRms: (rms) => {
				engineRef.current?.setTargetRms(rms);
			},
			onStateChange: (playing, lineId) => {
				setAuditioningLineId(playing ? lineId : null);
			},
			onError: (msg) => {
				setAuditioningLineId(null);
				setFeedback({ ok: false, text: msg });
			},
		});
		auditionPlayerRef.current = player;
		return () => {
			player.dispose();
			if (auditionPlayerRef.current === player) {
				auditionPlayerRef.current = null;
			}
		};
	}, [engineRef, auditionPlayerRef, setFeedback]);

	const stopRulePreview = useCallback(
		(resetExpression = true) => {
			if (rulePreviewTimerRef.current !== null) {
				window.clearTimeout(rulePreviewTimerRef.current);
				rulePreviewTimerRef.current = null;
			}
			const wasPlaying = rulePreviewExecutionRef.current !== null;
			rulePreviewExecutionRef.current = null;
			setRulePreview(null);
			if (wasPlaying) {
				auditionPlayerRef.current?.stop();
				setAuditioningLineId(null);
				motionTriggerSeqRef.current += 1;
				engineRef.current?.stopMotionLoop({ stopActive: true });
				setLastMotion(null);
				if (resetExpression) {
					setActiveExpression(null);
					void engineRef.current?.playExpression(null);
				}
			}
		},
		[auditionPlayerRef, motionTriggerSeqRef, setLastMotion, setActiveExpression, engineRef],
	);

	const stopLive2DPerformancePreview = useCallback(
		(resetStage = true) => {
			engineRef.current?.stopMotionLoop({ stopActive: resetStage });
			setActiveLive2DPerformanceId(null);
			setLive2DPerformanceStageEffect("none");
			if (resetStage) {
				setActivePropOverlayIds([]);
				setActiveExpression(null);
				setLastMotion(null);
				void engineRef.current?.playExpression(null);
			}
		},
		[engineRef, setActiveExpression, setLastMotion],
	);

	const clearStageOverlaysForLive2DTest = useCallback(() => {
		if (rulePreviewExecutionRef.current !== null) {
			stopRulePreview(false);
		}
		stopLive2DPerformancePreview(false);
		setActivePoseOverrideId(null);
		setActivePropOverlayIds([]);
		setDraftAnimationOverride(null);
	}, [stopRulePreview, stopLive2DPerformancePreview]);

	const handlePoseCanvasFadeChange = useCallback((hidden: boolean, fadeMs: number) => {
		setPoseCanvasFade({ hidden, fadeMs });
	}, []);

	const handleAuditionAudio = useCallback(
		(url: string, lineId: string) => {
			releaseMouthTestOverride();
			void auditionPlayerRef.current?.play(url, lineId);
		},
		[releaseMouthTestOverride, auditionPlayerRef],
	);

	const handleStopAudition = useCallback(() => {
		auditionPlayerRef.current?.stop();
		setAuditioningLineId(null);
	}, [auditionPlayerRef]);

	const handleTogglePosePreview = useCallback(
		(anim: PetAnimationView | null) => {
			if (rulePreviewExecutionRef.current !== null) {
				stopRulePreview(false);
			}
			if (anim !== null && activeLive2DPerformanceId !== null) {
				stopLive2DPerformancePreview(true);
			}
			setActivePoseOverrideId(anim ? anim.id : null);
		},
		[stopRulePreview, activeLive2DPerformanceId, stopLive2DPerformancePreview],
	);

	const handleToggleLive2DPerformancePreview = useCallback(
		(anim: PetAnimationView, opts?: { forceApply?: boolean }) => {
			if (!opts?.forceApply && activeLive2DPerformanceId === anim.id) {
				stopLive2DPerformancePreview(true);
				return;
			}
			if (rulePreviewExecutionRef.current !== null) stopRulePreview(false);
			releaseMouthTestOverride();
			engineRef.current?.stopMotionLoop({ stopActive: true });
			setActivePoseOverrideId(null);
			setDraftAnimationOverride(null);
			setActiveLive2DPerformanceId(anim.id);
			setLive2DPerformanceStageEffect(anim.stageEffect ?? "none");
			setActivePropOverlayIds(anim.propOverlayIds ? [...anim.propOverlayIds] : []);
			const expr = anim.live2d?.expression?.trim() || null;
			setActiveExpression(expr);
			void engineRef.current?.playExpression(expr);
			const motion = anim.live2d?.motionGroup?.trim() || null;
			if (motion) {
				const seq = ++motionTriggerSeqRef.current;
				const isIdle = isIdleMotionGroup(motion);
				setLastMotion(isIdle ? null : motion);
				void engineRef.current
					?.playMotion(motion, undefined, { loop: Boolean(anim.live2d?.motionLoop) })
					.then((started) => {
						if (seq === motionTriggerSeqRef.current && (!started || isIdle)) {
							setLastMotion(null);
						}
					});
			} else {
				setLastMotion(null);
			}
		},
		[
			activeLive2DPerformanceId,
			stopLive2DPerformancePreview,
			stopRulePreview,
			releaseMouthTestOverride,
			engineRef,
			setActiveExpression,
			motionTriggerSeqRef,
			setLastMotion,
		],
	);

	const handleTogglePropPreview = useCallback(
		(anim: PetAnimationView) => {
			if (rulePreviewExecutionRef.current !== null) {
				stopRulePreview(false);
			}
			setDraftAnimationOverride(null);
			setActivePropOverlayIds((prev) =>
				prev.includes(anim.id) ? prev.filter((id) => id !== anim.id) : [...prev, anim.id],
			);
		},
		[stopRulePreview],
	);

	const handleRemovePropPreview = useCallback((id: string) => {
		setActivePropOverlayIds((prev) =>
			prev.includes(id) ? prev.filter((item) => item !== id) : prev,
		);
	}, []);

	const handlePreviewItemChange = useCallback(
		(id: string | null) => {
			if (id !== null && rulePreviewExecutionRef.current !== null) {
				stopRulePreview(false);
			}
			setPreviewItemId(id);
		},
		[stopRulePreview],
	);

	const applyRuleStepToStage = useCallback(
		(exec: PetRuleExecutionState): GracefulPetStepResolution => {
			const resolution = resolveStepAssetsGracefully(exec.currentStep, petAssetCatalogRef.current);
			auditionPlayerRef.current?.stop();
			setAuditioningLineId(null);
			if (resolution.expression !== null) {
				setActiveExpression(resolution.expression);
				void engineRef.current?.playExpression(resolution.expression);
			} else {
				setActiveExpression(null);
				void engineRef.current?.playExpression(null);
			}
			if (resolution.motionGroup !== null) {
				motionTriggerSeqRef.current += 1;
				setLastMotion(resolution.motionGroup);
				void engineRef.current?.playMotion(resolution.motionGroup, undefined, {
					loop: resolution.motionLoop,
				});
			} else {
				motionTriggerSeqRef.current += 1;
				engineRef.current?.stopMotionLoop({ stopActive: true });
				setLastMotion(null);
			}
			if (resolution.voiceAudioUrl !== null) {
				const lineId = resolution.voiceLine?.id ?? `rule-${exec.ruleId}-step-${exec.stepIndex}`;
				handleAuditionAudio(resolution.voiceAudioUrl, lineId);
			}
			return resolution;
		},
		[
			petAssetCatalogRef,
			auditionPlayerRef,
			setActiveExpression,
			engineRef,
			motionTriggerSeqRef,
			setLastMotion,
			handleAuditionAudio,
		],
	);

	const scheduleRulePreviewTimer = useCallback(
		(exec: PetRuleExecutionState) => {
			if (rulePreviewTimerRef.current !== null) {
				window.clearTimeout(rulePreviewTimerRef.current);
				rulePreviewTimerRef.current = null;
			}
			const delay = Math.max(20, Math.ceil(exec.stepEndsAtMs - performance.now()));
			rulePreviewTimerRef.current = window.setTimeout(() => {
				rulePreviewTimerRef.current = null;
				const current = rulePreviewExecutionRef.current;
				if (!current) {
					return;
				}
				const { next, finished } = isUntilStateExitStep(current.currentStep)
					? advanceRuleExecution(current, performance.now(), { forceAdvance: true })
					: advanceRuleExecution(current, Math.max(performance.now(), current.stepEndsAtMs));
				if (finished || next === null) {
					stopRulePreview(true);
					return;
				}
				const cappedNext = capPreviewExecutionState(next);
				rulePreviewExecutionRef.current = cappedNext;
				setRulePreview({ execution: cappedNext, resolution: applyRuleStepToStage(cappedNext) });
				scheduleRulePreviewTimer(cappedNext);
			}, delay);
		},
		[applyRuleStepToStage, stopRulePreview],
	);

	const handleSkipRulePreviewStep = useCallback(() => {
		if (rulePreviewTimerRef.current !== null) {
			window.clearTimeout(rulePreviewTimerRef.current);
			rulePreviewTimerRef.current = null;
		}
		const current = rulePreviewExecutionRef.current;
		if (!current) {
			return;
		}
		const { next, finished } = advanceRuleExecution(current, performance.now(), {
			forceAdvance: true,
		});
		if (finished || next === null) {
			stopRulePreview(true);
			return;
		}
		const cappedNext = capPreviewExecutionState(next);
		rulePreviewExecutionRef.current = cappedNext;
		setRulePreview({ execution: cappedNext, resolution: applyRuleStepToStage(cappedNext) });
		scheduleRulePreviewTimer(cappedNext);
	}, [applyRuleStepToStage, scheduleRulePreviewTimer, stopRulePreview]);

	const startRulePreview = useCallback(
		(rule: PetInteractionRule) => {
			if (getRuleTotalSteps(rule) === 0) {
				setFeedback({ ok: false, text: `规则「${rule.name || "未命名"}」还没有配置动作步骤` });
				return;
			}
			stopRulePreview(false);
			stopLive2DPerformancePreview(false);
			releaseMouthTestOverride();
			const initial = capPreviewExecutionState(startRuleExecution(rule, performance.now()));
			rulePreviewExecutionRef.current = initial;
			setRulePreview({ execution: initial, resolution: applyRuleStepToStage(initial) });
			scheduleRulePreviewTimer(initial);
		},
		[
			applyRuleStepToStage,
			releaseMouthTestOverride,
			scheduleRulePreviewTimer,
			stopRulePreview,
			stopLive2DPerformancePreview,
			setFeedback,
		],
	);
	useEffect(() => {
		if (selectedModelKey) {
			stopRulePreview(false);
			stopLive2DPerformancePreview(false);
		}
	}, [selectedModelKey, stopRulePreview, stopLive2DPerformancePreview]);

	useEffect(
		() => () => {
			stopRulePreview(false);
			stopLive2DPerformancePreview(false);
		},
		[stopRulePreview, stopLive2DPerformancePreview],
	);

	const activeStageEquippedItems = useMemo(
		() =>
			resolveStagePreviewEquippedItems(
				petItems,
				previewItemId,
				draftItemAnchorOverride,
				rulePreview,
			),
		[petItems, previewItemId, draftItemAnchorOverride, rulePreview],
	);

	const activeStagePoseOverride = useMemo(
		() =>
			resolveStagePreviewPoseOverride(
				animations,
				activePoseOverrideId,
				draftAnimationOverride,
				rulePreview,
			),
		[animations, activePoseOverrideId, draftAnimationOverride, rulePreview],
	);

	const activeStageEffect = resolveStagePreviewStageEffect(
		rulePreview,
		activeStagePoseOverride,
		live2DPerformanceStageEffect,
	);
	const previewStepIndex = rulePreview?.execution.stepIndex ?? 0;

	useHeadWobblePreviewEffect(activeStageEffect, previewStepIndex, stagePhase, engineRef);

	const activeStagePropOverlays = resolveStagePreviewPropOverlays(
		animations,
		activePropOverlayIds,
		draftAnimationOverride,
		rulePreview,
		activeStagePoseOverride,
	);
	const activeLive2DPerformance = activeLive2DPerformanceId
		? (animations.find((a) => a.id === activeLive2DPerformanceId) ?? null)
		: null;
	useEffect(() => {
		if (activeLive2DPerformanceId && !activeLive2DPerformance) {
			stopLive2DPerformancePreview(true);
		}
	}, [activeLive2DPerformanceId, activeLive2DPerformance, stopLive2DPerformancePreview]);
	const hasAnyStagePreviewOverlay = Boolean(
		rulePreview ||
			activeLive2DPerformanceId ||
			activeStagePoseOverride ||
			activeStagePropOverlays.length > 0 ||
			previewItemId ||
			auditioningLineId,
	);

	const handleClearStageOverlays = useCallback(() => {
		stopRulePreview(true);
		stopLive2DPerformancePreview(true);
		setActivePoseOverrideId(null);
		setActivePropOverlayIds([]);
		setPreviewItemId(null);
		setDraftItemAnchorOverride(null);
		setDraftAnimationOverride(null);
		handleStopAudition();
	}, [stopRulePreview, stopLive2DPerformancePreview, handleStopAudition]);

	const resetCharacterOverlays = useCallback(() => {
		stopLive2DPerformancePreview(false);
		setPreviewItemId(null);
		setDraftItemAnchorOverride(null);
		setActivePoseOverrideId(null);
		setActivePropOverlayIds([]);
		setDraftAnimationOverride(null);
	}, [stopLive2DPerformancePreview]);

	return {
		previewItemId,
		setDraftItemAnchorOverride,
		activePoseOverrideId,
		activePropOverlayIds,
		activeLive2DPerformanceId,
		activeLive2DPerformance,
		setDraftAnimationOverride,
		poseCanvasFade,
		auditioningLineId,
		rulePreview,
		activeStageEffect,
		activeStageEquippedItems,
		activeStagePoseOverride,
		activeStagePropOverlays,
		hasAnyStagePreviewOverlay,
		stopRulePreview,
		clearStageOverlaysForLive2DTest,
		handlePoseCanvasFadeChange,
		handleTogglePosePreview,
		handleTogglePropPreview,
		handleToggleLive2DPerformancePreview,
		handleRemovePropPreview,
		handlePreviewItemChange,
		handleSkipRulePreviewStep,
		startRulePreview,
		handleClearStageOverlays,
		resetCharacterOverlays,
	};
}
