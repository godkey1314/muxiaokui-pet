import {
	type Live2DHeadTransform,
	PET_ASSET_SCALE_MIN,
	type PetAnimationPlacement,
	type PetAnimationView,
	clampAnimationFadeMs,
	computePoseOverlayTransform,
	isVideoFrameMime,
	normalizePetAnimationPlacement,
} from "@muxiaokui/shared";
import type { CSSProperties, RefObject } from "react";
import { useCallback, useEffect, useRef, useState } from "react";
import { useSpriteFrameDriver } from "./StageEffectsLayers.tsx";
import { computePosePlaybackPlan, hasValidHeadBox, toMotionCss } from "./stageOverlayUtils.ts";

export interface PoseAndPeekState {
	displayedPose: PetAnimationView | null;
	poseActive: boolean;
	poseVisible: boolean;
	poseFadeMs: number;
	posePlacement: PetAnimationPlacement | null;
	poseTransform: ReturnType<typeof computePoseOverlayTransform> | null;
	poseFramesLength: number;
	poseFirstUrl: string;
	poseIsVideo: boolean;
	poseIdentityKey: string;
	posePlayNonce: number;
	lowFrameBoostMotionStyle: CSSProperties | null;
	videoPlaybackRate: number;
	poseImgRef: RefObject<HTMLImageElement | null>;
	poseVideoRef: RefObject<HTMLVideoElement | null>;
	onPoseError: () => void;
}

export function usePoseAndPeekState({
	activePoseOverride,
	posePlayKey,
	poseFpsOverride,
	layoutHead,
	onPoseCanvasFadeChange,
}: {
	activePoseOverride: PetAnimationView | null;
	posePlayKey: string | number | null;
	poseFpsOverride: number | null;
	layoutHead: Live2DHeadTransform | null;
	onPoseCanvasFadeChange?: (hidden: boolean, fadeMs: number) => void;
}): PoseAndPeekState {
	const onPoseCanvasFadeChangeRef = useRef(onPoseCanvasFadeChange);
	onPoseCanvasFadeChangeRef.current = onPoseCanvasFadeChange;
	const activePoseOverrideRef = useRef(activePoseOverride);
	activePoseOverrideRef.current = activePoseOverride;

	const [displayedPoseSnapshot, setDisplayedPoseSnapshot] = useState<PetAnimationView | null>(null);
	const [poseVisible, setPoseVisible] = useState(false);
	const [posePlayNonce, setPosePlayNonce] = useState(0);
	const [poseBrokenKey, setPoseBrokenKey] = useState<string | null>(null);
	const poseImgRef = useRef<HTMLImageElement | null>(null);
	const poseVideoRef = useRef<HTMLVideoElement | null>(null);
	const fadeOutTimerRef = useRef<number | null>(null);
	const fadeInRafRef = useRef<number | null>(null);
	const lastFadeMsRef = useRef(220);

	const activePoseHasFrames = Boolean(
		activePoseOverride && activePoseOverride.frames.length > 0 && activePoseOverride.frames[0]?.url,
	);
	const poseIdentityKey =
		activePoseOverride && activePoseHasFrames
			? `${activePoseOverride.id}:${activePoseOverride.versionTag}`
			: "";
	const posePlaybackKey = poseIdentityKey ? `${poseIdentityKey}:${posePlayKey ?? ""}` : "";
	const poseBroken = poseIdentityKey.length > 0 && poseBrokenKey === poseIdentityKey;

	useEffect(() => {
		if (fadeOutTimerRef.current !== null) {
			window.clearTimeout(fadeOutTimerRef.current);
			fadeOutTimerRef.current = null;
		}
		if (fadeInRafRef.current !== null) {
			window.cancelAnimationFrame(fadeInRafRef.current);
			fadeInRafRef.current = null;
		}

		const currentPose = activePoseOverrideRef.current;
		if (posePlaybackKey && currentPose && !poseBroken) {
			const fadeMs = clampAnimationFadeMs(currentPose.fadeMs);
			lastFadeMsRef.current = fadeMs;
			setDisplayedPoseSnapshot(currentPose);
			setPosePlayNonce((n) => n + 1);
			onPoseCanvasFadeChangeRef.current?.(true, fadeMs);
			fadeInRafRef.current = window.requestAnimationFrame(() => {
				fadeInRafRef.current = null;
				setPoseVisible(true);
			});
		} else {
			const fadeMs = poseBroken
				? 0
				: clampAnimationFadeMs(currentPose?.fadeMs ?? lastFadeMsRef.current);
			setPoseVisible(false);
			onPoseCanvasFadeChangeRef.current?.(false, fadeMs);
			if (fadeMs <= 0) {
				setDisplayedPoseSnapshot(null);
			} else {
				fadeOutTimerRef.current = window.setTimeout(() => {
					fadeOutTimerRef.current = null;
					setDisplayedPoseSnapshot(null);
				}, fadeMs);
			}
		}

		return () => {
			if (fadeOutTimerRef.current !== null) {
				window.clearTimeout(fadeOutTimerRef.current);
				fadeOutTimerRef.current = null;
			}
			if (fadeInRafRef.current !== null) {
				window.cancelAnimationFrame(fadeInRafRef.current);
				fadeInRafRef.current = null;
			}
		};
	}, [posePlaybackKey, poseBroken]);

	useEffect(() => {
		return () => {
			onPoseCanvasFadeChangeRef.current?.(false, 0);
		};
	}, []);

	const displayedPose =
		displayedPoseSnapshot &&
		activePoseOverride &&
		displayedPoseSnapshot.id === activePoseOverride.id &&
		activePoseHasFrames
			? activePoseOverride
			: displayedPoseSnapshot;

	const poseFrames = displayedPose?.frames ?? [];
	const poseFirstFrame = poseFrames[0];
	const poseFirstUrl = poseFirstFrame?.url ?? "";
	const poseIsVideo = isVideoFrameMime(poseFirstFrame?.mimeType, poseFirstFrame?.filename);
	const poseActive = Boolean(displayedPose && poseFirstUrl && !poseBroken);

	const { effectivePoseFps, lowFrameBoostMotionStyle, videoPlaybackRate } = computePosePlaybackPlan(
		{
			fps: displayedPose?.fps ?? 0,
			frameCount: poseFrames.length,
			isVideo: poseIsVideo,
		},
		poseFpsOverride,
	);

	useSpriteFrameDriver(
		poseImgRef,
		poseFrames,
		effectivePoseFps,
		displayedPose?.loop ?? true,
		poseActive && !poseIsVideo,
		posePlayNonce,
	);

	useEffect(() => {
		void poseIdentityKey;
		void posePlayNonce;
		const videoEl = poseVideoRef.current;
		if (!videoEl || !poseActive || !poseIsVideo) {
			return;
		}
		try {
			videoEl.playbackRate = videoPlaybackRate;
		} catch {
			// Ignore unsupported playbackRate ranges.
		}
	}, [poseActive, poseIsVideo, poseIdentityKey, posePlayNonce, videoPlaybackRate]);

	const posePlacement = displayedPose
		? normalizePetAnimationPlacement(displayedPose.placement)
		: null;
	const poseFadeMs = clampAnimationFadeMs(displayedPose?.fadeMs);
	const poseTransform =
		posePlacement && hasValidHeadBox(layoutHead)
			? computePoseOverlayTransform(posePlacement, layoutHead)
			: null;

	const onPoseError = useCallback(() => {
		setPoseBrokenKey(poseIdentityKey);
		setPoseVisible(false);
		onPoseCanvasFadeChangeRef.current?.(false, 0);
	}, [poseIdentityKey]);

	return {
		displayedPose,
		poseActive,
		poseVisible,
		poseFadeMs,
		posePlacement,
		poseTransform,
		poseFramesLength: poseFrames.length,
		poseFirstUrl,
		poseIsVideo,
		poseIdentityKey,
		posePlayNonce,
		lowFrameBoostMotionStyle,
		videoPlaybackRate,
		poseImgRef,
		poseVideoRef,
		onPoseError,
	};
}

export function PoseOverrideLayer({
	state,
	poseMirrorX,
	edgePeekState = "normal",
}: {
	state: PoseAndPeekState;
	poseMirrorX: boolean;
	edgePeekState?: "normal" | "snapped_bottom" | "peek_left" | "peek_right";
}) {
	const { displayedPose, poseActive, posePlacement, poseTransform, poseIsVideo } = state;
	if (!displayedPose || !poseActive || !posePlacement) {
		return null;
	}

	const isEdgePeeking = edgePeekState === "peek_left" || edgePeekState === "peek_right";
	const effectiveMirrorX =
		isEdgePeeking && edgePeekState === "peek_left" ? !poseMirrorX : poseMirrorX;
	const motionStyle =
		state.poseFramesLength === 1 && !poseIsVideo
			? { animation: "pet-pose-breathe 3.2s ease-in-out infinite" }
			: (state.lowFrameBoostMotionStyle ?? toMotionCss(posePlacement.motionStyle));

	const peekSizePx = Math.max(
		24,
		Math.round(poseTransform ? poseTransform.size : 210 * posePlacement.scale),
	);
	const mediaStyle: CSSProperties = isEdgePeeking
		? {
				width: `${peekSizePx}px`,
				height: `${peekSizePx}px`,
				transform: effectiveMirrorX ? "scaleX(-1)" : undefined,
			}
		: poseTransform
			? {
					width: `${Math.max(24, Math.round(poseTransform.size))}px`,
					height: `${Math.max(24, Math.round(poseTransform.size))}px`,
					transform: effectiveMirrorX ? "scaleX(-1)" : undefined,
				}
			: { transform: effectiveMirrorX ? "scaleX(-1)" : undefined };

	const mediaClassName = isEdgePeeking
		? "block max-w-none select-none object-contain drop-shadow-[0_4px_10px_rgba(66,44,28,0.22)]"
		: poseTransform
			? "block max-w-none select-none object-contain"
			: "block max-h-[370px] max-w-[370px] select-none object-contain";

	const mediaNode = poseIsVideo ? (
		<video
			ref={state.poseVideoRef}
			key={`${state.poseIdentityKey}:${state.posePlayNonce}`}
			src={state.poseFirstUrl}
			autoPlay
			loop={displayedPose.loop}
			muted
			playsInline
			onLoadedMetadata={(e) => {
				try {
					e.currentTarget.playbackRate = state.videoPlaybackRate;
				} catch {
					// Ignore unsupported playbackRate ranges.
				}
			}}
			onError={state.onPoseError}
			style={mediaStyle}
			className={mediaClassName}
		/>
	) : (
		<img
			ref={state.poseImgRef}
			src={state.poseFirstUrl}
			alt={displayedPose.name}
			draggable={false}
			onError={state.onPoseError}
			style={mediaStyle}
			className={mediaClassName}
		/>
	);

	if (isEdgePeeking) {
		const dirSign = edgePeekState === "peek_left" ? -1 : 1;
		const refSpan = poseTransform
			? poseTransform.size / Math.max(PET_ASSET_SCALE_MIN, posePlacement.scale)
			: 220;
		const offsetXPx = posePlacement.offsetX * refSpan * 0.45 * dirSign;
		const offsetYPx = posePlacement.offsetY * refSpan * 0.45;
		const rotationDeg = posePlacement.rotation * dirSign;
		const peekPlacementTransform = `translate3d(${offsetXPx.toFixed(2)}px, ${offsetYPx.toFixed(2)}px, 0) rotate(${rotationDeg.toFixed(2)}deg)`;
		return (
			<div
				className="pointer-events-none absolute inset-0"
				style={{
					opacity: state.poseVisible ? 1 : 0,
					transition: `opacity ${state.poseFadeMs}ms ease`,
				}}
			>
				<div
					data-testid="pet-edge-peek-pose"
					className="pointer-events-none absolute inset-y-0 flex items-center"
					style={
						edgePeekState === "peek_right"
							? { right: "calc(62% - 14px)", justifyContent: "flex-end" }
							: { left: "calc(62% - 14px)", justifyContent: "flex-start" }
					}
				>
					<div
						className={
							edgePeekState === "peek_right" ? "pet-edge-peek-right" : "pet-edge-peek-left"
						}
					>
						<div style={{ transform: peekPlacementTransform, willChange: "transform" }}>
							<div style={motionStyle}>{mediaNode}</div>
						</div>
					</div>
				</div>
			</div>
		);
	}

	return (
		<div
			className={`pointer-events-none absolute inset-0 ${
				poseTransform ? "" : "flex items-center justify-center"
			}`}
			style={{
				opacity: state.poseVisible ? 1 : 0,
				transition: `opacity ${state.poseFadeMs}ms ease`,
			}}
		>
			{poseTransform ? (
				<div
					className="pointer-events-none absolute top-0 left-0"
					style={{ transform: poseTransform.cssTransform, willChange: "transform" }}
				>
					<div style={motionStyle}>{mediaNode}</div>
				</div>
			) : (
				<div
					style={{
						transform: `translate3d(${(posePlacement.offsetX * 160).toFixed(1)}px, ${(posePlacement.offsetY * 160).toFixed(1)}px, 0) rotate(${posePlacement.rotation.toFixed(2)}deg) scale(${posePlacement.scale.toFixed(3)})`,
						willChange: "transform",
					}}
				>
					<div style={motionStyle}>{mediaNode}</div>
				</div>
			)}
		</div>
	);
}
