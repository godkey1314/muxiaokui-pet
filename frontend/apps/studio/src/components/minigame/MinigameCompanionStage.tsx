import {
	DEFAULT_LIVE2D_DISPLAY,
	type Live2DHeadTransform,
	type Live2DModelView,
	Live2DStageEngine,
	type Live2DStageStatus,
	type MinigameOrientation,
	type PetAnimationView,
	type PetStageEffect,
	VoiceCueAuditionPlayer,
	computeHeadWobbleLookAt,
	normalizeLive2DDisplay,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { ZineStamp } from "../ZineUI";
import { type HeadTransformSubscriber, PetStageOverlay } from "../pet/PetStageOverlay";

export interface MinigameCompanionEcho {
	eventKey: string;
	eventLabel: string;
	source: "iframe" | "simulate";
	status: "matched" | "unbound" | "disabled" | "empty" | "undeclared";
	summary: string;
	bubbleText: string;
	voiceSlotLabel: string;
	voiceLineText: string;
	voiceAudioUrl: string | null;
	voiceLineKey: string;
	timestamp: number;
}

export interface MinigameStagePreviewSignal {
	seq: number;
	kind: "reaction" | "clear";
	expression?: string | null;
	motionGroup?: string | null;
	motionLoop?: boolean;
	poseAnimation?: PetAnimationView | null;
	propOverlays?: readonly PetAnimationView[];
	stageEffect?: PetStageEffect;
	durationMs?: number;
	voiceAudioUrl?: string | null;
	voiceLineKey?: string;
}

export interface MinigameCompanionStageProps {
	model: Live2DModelView | null;
	orientation: MinigameOrientation;
	muted: boolean;
	echo: MinigameCompanionEcho | null;
	previewSignal: MinigameStagePreviewSignal | null;
}

export function MinigameCompanionStage({
	model,
	orientation,
	muted,
	echo,
	previewSignal,
}: MinigameCompanionStageProps) {
	const stageHostRef = useRef<HTMLDivElement | null>(null);
	const engineRef = useRef<Live2DStageEngine | null>(null);
	const auditionPlayerRef = useRef<VoiceCueAuditionPlayer | null>(null);
	const headTransformRef = useRef<Live2DHeadTransform | null>(null);
	const headTransformListenersRef = useRef<Set<(t: Live2DHeadTransform | null) => void>>(new Set());
	const resetTimerRef = useRef<number | null>(null);
	const mutedRef = useRef(muted);
	mutedRef.current = muted;

	const [stageStatus, setStageStatus] = useState<Live2DStageStatus>({
		phase: "idle",
		modelId: null,
		error: null,
	});
	const [auditionPlaying, setAuditionPlaying] = useState(false);
	const [activePose, setActivePose] = useState<PetAnimationView | null>(null);
	const [activePosePlayKey, setActivePosePlayKey] = useState<number>(0);
	const [activeProps, setActiveProps] = useState<readonly PetAnimationView[]>([]);
	const [activeStageEffect, setActiveStageEffect] = useState<PetStageEffect>("none");
	const [poseCanvasFade, setPoseCanvasFade] = useState<{ hidden: boolean; fadeMs: number }>({
		hidden: false,
		fadeMs: 220,
	});

	const subscribeHeadTransform = useCallback<HeadTransformSubscriber>((listener) => {
		headTransformListenersRef.current.add(listener);
		return () => {
			headTransformListenersRef.current.delete(listener);
		};
	}, []);

	const handlePoseCanvasFadeChange = useCallback((hidden: boolean, fadeMs: number) => {
		setPoseCanvasFade({ hidden, fadeMs });
	}, []);

	const clearReactionTimer = useCallback(() => {
		if (resetTimerRef.current !== null) {
			window.clearTimeout(resetTimerRef.current);
			resetTimerRef.current = null;
		}
	}, []);

	const resetLiveVisuals = useCallback(() => {
		clearReactionTimer();
		setActivePose(null);
		setActiveProps([]);
		setActiveStageEffect("none");
		setPoseCanvasFade({ hidden: false, fadeMs: 220 });
		engineRef.current?.stopMotionLoop({ stopActive: true });
		void engineRef.current?.playExpression(null);
	}, [clearReactionTimer]);

	// Mount PixiJS Live2DStageEngine strictly while MinigamesPage is active; dispose immediately on unmount.
	useEffect(() => {
		const host = stageHostRef.current;
		if (!host) {
			return;
		}
		const engine = new Live2DStageEngine(host, {
			pointerTracking: true,
			fillRatio: 0.88,
			onStatusChange: (status) => setStageStatus(status),
			onFrameTransform: (transform) => {
				headTransformRef.current = transform;
				for (const listener of headTransformListenersRef.current) {
					listener(transform);
				}
			},
		});
		engineRef.current = engine;
		return () => {
			clearReactionTimer();
			engine.dispose();
			if (engineRef.current === engine) {
				engineRef.current = null;
			}
			headTransformRef.current = null;
		};
	}, [clearReactionTimer]);

	// Mount dedicated audition player piped directly into Live2D RMS lip-sync.
	useEffect(() => {
		const player = new VoiceCueAuditionPlayer({
			onRms: (rms) => {
				engineRef.current?.setTargetRms(rms);
			},
			onStateChange: (playing) => {
				setAuditionPlaying(playing);
			},
			onError: () => {
				setAuditionPlaying(false);
				engineRef.current?.setTargetRms(0);
			},
		});
		auditionPlayerRef.current = player;
		return () => {
			player.dispose();
			if (auditionPlayerRef.current === player) {
				auditionPlayerRef.current = null;
			}
		};
	}, []);

	useEffect(() => {
		if (muted) {
			auditionPlayerRef.current?.stop();
			engineRef.current?.setTargetRms(0);
		}
	}, [muted]);

	// Load or switch active global Live2D model (`modelUrl` already encodes versionTag).
	const modelId = model?.id ?? "";
	const modelUrl = model?.previewModelUrl || model?.modelUrl || "";
	const lipSyncKey = (model?.lipSyncParams ?? []).join(",");
	const displayScale = model?.display?.scale;
	const displayOffsetX = model?.display?.offsetX;
	const displayOffsetY = model?.display?.offsetY;
	const normalizedDisplay = useMemo(
		() =>
			normalizeLive2DDisplay(
				displayScale != null || displayOffsetX != null || displayOffsetY != null
					? {
							scale: displayScale ?? DEFAULT_LIVE2D_DISPLAY.scale,
							offsetX: displayOffsetX ?? DEFAULT_LIVE2D_DISPLAY.offsetX,
							offsetY: displayOffsetY ?? DEFAULT_LIVE2D_DISPLAY.offsetY,
						}
					: DEFAULT_LIVE2D_DISPLAY,
			),
		[displayScale, displayOffsetX, displayOffsetY],
	);
	const displayRef = useRef(normalizedDisplay);
	displayRef.current = normalizedDisplay;

	useEffect(() => {
		const engine = engineRef.current;
		if (!engine || !modelId || !modelUrl) {
			return;
		}
		resetLiveVisuals();
		auditionPlayerRef.current?.stop();
		engine.setManualMouthOpen(null);
		engine.setTargetRms(0);
		const lipSyncParams = lipSyncKey ? lipSyncKey.split(",") : [];
		void engine.load({
			id: modelId,
			modelUrl,
			display: displayRef.current,
			lipSyncParams,
		});
	}, [modelId, modelUrl, lipSyncKey, resetLiveVisuals]);

	// Keep same-model display framing updates synced into Live2DStageEngine without reloading the model.
	useEffect(() => {
		engineRef.current?.setDisplay(normalizedDisplay);
	}, [normalizedDisplay]);

	// Drive Live2D head wobble during preview reactions with stageEffect === "head_wobble".
	useEffect(() => {
		if (activeStageEffect !== "head_wobble" || stageStatus.phase !== "ready") {
			return;
		}
		const startedAt = Date.now();
		const wobbleTimer = window.setInterval(() => {
			const lookAt = computeHeadWobbleLookAt(Date.now() - startedAt);
			engineRef.current?.setExternalLookAt(lookAt.nx, lookAt.ny);
		}, 65);
		return () => {
			window.clearInterval(wobbleTimer);
			engineRef.current?.setExternalLookAt(0, 0);
		};
	}, [activeStageEffect, stageStatus.phase]);

	// Re-fit Live2D renderer smoothly when switching between portrait and landscape game layouts.
	useLayoutEffect(() => {
		void orientation;
		const rafId = window.requestAnimationFrame(() => {
			engineRef.current?.resize();
		});
		return () => window.cancelAnimationFrame(rafId);
	}, [orientation]);

	// Execute live preview signals (event reactions or picker expression/motion previews).
	useEffect(() => {
		if (!previewSignal) {
			return;
		}
		const engine = engineRef.current;
		if (previewSignal.kind === "clear") {
			auditionPlayerRef.current?.stop();
			engine?.setTargetRms(0);
			resetLiveVisuals();
			return;
		}

		// Reaction preview from game event or manual simulator.
		clearReactionTimer();
		auditionPlayerRef.current?.stop();
		engine?.setTargetRms(0);
		const pose = previewSignal.poseAnimation ?? null;
		const props = previewSignal.propOverlays ?? [];
		const effect = previewSignal.stageEffect ?? "none";
		setActivePose(pose);
		setActivePosePlayKey(previewSignal.seq);
		setActiveProps(props);
		setActiveStageEffect(effect);
		if (engine) {
			void engine.playExpression(previewSignal.expression ?? null);
			if (previewSignal.motionGroup) {
				void engine.playMotion(previewSignal.motionGroup, undefined, {
					loop: Boolean(previewSignal.motionLoop),
				});
			} else {
				engine.stopMotionLoop({ stopActive: true });
			}
		}
		if (previewSignal.voiceAudioUrl && !mutedRef.current) {
			void auditionPlayerRef.current?.play(
				previewSignal.voiceAudioUrl,
				previewSignal.voiceLineKey ?? `preview:${previewSignal.seq}`,
			);
		}
		const holdMs =
			previewSignal.durationMs != null && Number.isFinite(previewSignal.durationMs)
				? Math.max(500, Math.min(30000, Math.round(previewSignal.durationMs)))
				: 3200;
		resetTimerRef.current = window.setTimeout(() => {
			resetTimerRef.current = null;
			setActivePose(null);
			setActiveProps([]);
			setActiveStageEffect("none");
			setPoseCanvasFade({ hidden: false, fadeMs: 220 });
			engineRef.current?.stopMotionLoop({ stopActive: true });
			void engineRef.current?.playExpression(null);
		}, holdMs);
	}, [previewSignal, clearReactionTimer, resetLiveVisuals]);

	const stageEffectClass =
		activeStageEffect === "bounce"
			? "pet-stage-bounce"
			: activeStageEffect === "shake"
				? "pet-stage-shake"
				: "";

	const stageViewport = (
		<div
			className={`relative shrink-0 overflow-hidden rounded-xl border ${
				orientation === "landscape" ? "h-[188px] w-[176px]" : "h-[300px] w-full"
			}`}
			style={{
				borderColor: "color-mix(in srgb, var(--zine-ink-border), transparent 65%)",
				background:
					"radial-gradient(circle at 50% 38%, rgba(255, 248, 228, 0.95), rgba(244, 232, 206, 0.85))",
			}}
		>
			<div className={`relative h-full w-full ${stageEffectClass}`}>
				<div
					ref={stageHostRef}
					className="h-full w-full"
					style={{
						opacity: poseCanvasFade.hidden ? 0 : 1,
						transition: `opacity ${poseCanvasFade.fadeMs}ms ease`,
					}}
				/>
				<PetStageOverlay
					equippedItems={[]}
					headTransformRef={headTransformRef}
					subscribeHeadTransform={subscribeHeadTransform}
					activePoseOverride={activePose}
					posePlayKey={activePosePlayKey}
					activePropOverlays={activeProps}
					live2dDisplay={normalizedDisplay}
					onPoseCanvasFadeChange={handlePoseCanvasFadeChange}
				/>
			</div>

			{!model ? (
				<div className="pointer-events-none absolute inset-0 flex items-center justify-center p-3 text-center text-[11px] font-bold opacity-65">
					未检测到已激活桌宠模型
				</div>
			) : stageStatus.phase === "loading" ? (
				<div className="pointer-events-none absolute inset-0 flex items-center justify-center bg-white/40 text-[11px] font-bold">
					Live2D 预览加载中...
				</div>
			) : stageStatus.phase === "error" ? (
				<div className="pointer-events-none absolute inset-0 flex items-center justify-center bg-rose-50/85 p-3 text-center text-[10px] font-bold text-rose-700">
					{stageStatus.error || "Live2D 预览加载失败"}
				</div>
			) : null}

			<div className="pointer-events-none absolute top-1.5 left-1.5 flex items-center gap-1">
				<span className="rounded-md bg-white/85 px-1.5 py-0.5 text-[9.5px] font-extrabold text-[#5a3e2b] shadow-sm">
					{model ? model.name : "实时陪玩位"}
				</span>
			</div>
		</div>
	);

	const echoCard = (
		<div
			className={`flex min-w-0 flex-col justify-between gap-1.5 rounded-xl border p-2.5 text-[11px] ${
				orientation === "landscape" ? "h-[188px] flex-1 overflow-y-auto" : "min-h-[126px] w-full"
			}`}
			style={{
				borderColor: echo
					? echo.status === "matched"
						? "var(--color-primary)"
						: echo.status === "undeclared"
							? "var(--color-danger)"
							: "var(--color-amber-400)"
					: "color-mix(in srgb, var(--zine-ink-border), transparent 72%)",
				background: echo
					? echo.status === "matched"
						? "color-mix(in srgb, var(--color-periwinkle-100), var(--theme-field-bg) 68%)"
						: echo.status === "undeclared"
							? "var(--color-danger-light)"
							: "var(--color-warning-light)"
					: "rgba(255, 253, 248, 0.85)",
			}}
		>
			{echo ? (
				<div className="space-y-1.5">
					<div className="flex flex-wrap items-center justify-between gap-1.5">
						<div className="flex min-w-0 items-center gap-1.5">
							<ZineStamp
								label={
									echo.status === "undeclared"
										? "未声明事件"
										: echo.source === "iframe"
											? "游戏上报"
											: "手动模拟"
								}
								tone={
									echo.status === "matched"
										? "primary"
										: echo.status === "undeclared"
											? "danger"
											: "warning"
								}
							/>
							<span className="truncate font-extrabold">{echo.eventLabel}</span>
						</div>
						{echo.voiceAudioUrl && (
							<button
								type="button"
								onClick={() => {
									if (auditionPlaying) {
										auditionPlayerRef.current?.stop();
									} else if (echo.voiceAudioUrl) {
										void auditionPlayerRef.current?.play(echo.voiceAudioUrl, echo.voiceLineKey);
									}
								}}
								className="shrink-0 rounded border border-current/25 bg-white/85 px-1.5 py-0.5 text-[10px] font-bold hover:border-amber-500"
							>
								{auditionPlaying ? "停止试听 ■" : "重听配音 ▶"}
							</button>
						)}
					</div>
					<div className="text-[10px] leading-snug opacity-80">{echo.summary}</div>
					{echo.bubbleText && (
						<div className="rounded-lg bg-white/90 px-2 py-1.5 text-[11px] leading-snug font-semibold text-[#3e291c]">
							💬 {echo.bubbleText}
						</div>
					)}
					{echo.voiceSlotLabel && (
						<div className="text-[10px] leading-snug opacity-75">
							🎙 {echo.voiceSlotLabel}
							{echo.voiceLineText ? `：${echo.voiceLineText}` : ""}
						</div>
					)}
				</div>
			) : (
				<div className="flex flex-1 flex-col items-center justify-center gap-1 py-2 text-center opacity-70">
					<div className="text-[11px] font-extrabold">实时陪玩联动舞台</div>
					<div className="text-[10px] leading-relaxed">
						试玩游戏触发事件、点下方模拟按钮，或在右侧选好演出与文案后点模拟，桌宠将在此实时演出
					</div>
				</div>
			)}
		</div>
	);

	if (orientation === "landscape") {
		return (
			<div className="flex w-full max-w-[648px] shrink-0 items-stretch gap-2.5 rounded-xl border border-dashed border-current/20 bg-white/50 p-2">
				{stageViewport}
				{echoCard}
			</div>
		);
	}

	return (
		<div className="flex w-[228px] shrink-0 flex-col gap-2 rounded-xl border border-dashed border-current/20 bg-white/50 p-2">
			{stageViewport}
			{echoCard}
		</div>
	);
}
