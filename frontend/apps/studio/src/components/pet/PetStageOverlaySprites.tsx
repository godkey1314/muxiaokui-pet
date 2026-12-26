import {
	type Live2DHeadTransform,
	type PetAnimationPlacement,
	type PetAnimationView,
	type PetMotionStyle,
	computeFrameIndex,
	computePoseOverlayTransform,
	computePropOverlayTransform,
	isVideoFrameMime,
	normalizePetAnimationPlacement,
	resolvePetMotionStyleCss,
} from "@muxiaokui/shared";
import { type CSSProperties, type RefObject, useEffect, useRef, useState } from "react";

export const PET_OVERLAY_KEYFRAMES = `
.pet-headwear-img {
	opacity: 0;
}
.pet-headwear-img[data-positioned="1"] {
	opacity: 1;
}
@keyframes pet-overlay-breathe {
	0%, 100% { transform: translateY(0px) scale(1); }
	50% { transform: translateY(-3px) scale(1.012); }
}
@keyframes pet-overlay-float {
	0%, 100% { transform: translate3d(0, 0, 0); }
	50% { transform: translate3d(0, -10px, 0); }
}
@keyframes pet-overlay-orbit {
	0% { transform: rotate(0deg) translateX(14px) rotate(0deg); }
	100% { transform: rotate(360deg) translateX(14px) rotate(-360deg); }
}
@keyframes pet-overlay-shake {
	0%, 100% { transform: translate3d(0, 0, 0) rotate(0deg); }
	20% { transform: translate3d(-4px, -1px, 0) rotate(-4deg); }
	40% { transform: translate3d(4px, 1px, 0) rotate(4deg); }
	60% { transform: translate3d(-3px, 1px, 0) rotate(-3deg); }
	80% { transform: translate3d(3px, -1px, 0) rotate(3deg); }
}
@keyframes pet-overlay-pop {
	0%, 100% { transform: scale(0.92); }
	45% { transform: scale(1.08); }
	70% { transform: scale(0.98); }
}
.pet-stage-bounce {
	animation: pet-stage-bounce 0.62s cubic-bezier(0.28, 0.84, 0.42, 1) infinite;
}
.pet-stage-shake {
	animation: pet-stage-shake 0.42s ease-in-out infinite;
}
@keyframes pet-stage-bounce {
	0%, 100% { transform: translate3d(0, 0, 0) scale(1, 1); }
	35% { transform: translate3d(0, -14px, 0) scale(0.98, 1.03); }
	70% { transform: translate3d(0, 2px, 0) scale(1.02, 0.97); }
}
@keyframes pet-stage-shake {
	0%, 100% { transform: translate3d(0, 0, 0) rotate(0deg); }
	25% { transform: translate3d(-6px, 0, 0) rotate(-1.5deg); }
	50% { transform: translate3d(6px, 0, 0) rotate(1.5deg); }
	75% { transform: translate3d(-4px, 0, 0) rotate(-1deg); }
}
`;

export function resolveMotionStyleObject(style: PetMotionStyle | undefined): CSSProperties {
	const animation = resolvePetMotionStyleCss(style, "pet-overlay");
	return animation ? { animation } : {};
}

export function useSpriteFrameDriver(
	imgRef: RefObject<HTMLImageElement | null>,
	frames: readonly { url: string }[],
	fps: number,
	loop: boolean,
	active: boolean,
	playNonce = 0,
) {
	useEffect(() => {
		if (!active || frames.length <= 1 || playNonce < 0) {
			return;
		}
		// Reset frame 0 immediately so non-looping animations replay cleanly from the start.
		const firstUrl = frames[0]?.url ?? "";
		if (imgRef.current && firstUrl && imgRef.current.getAttribute("src") !== firstUrl) {
			imgRef.current.src = firstUrl;
		}
		// Preload all frame images into browser cache to prevent flicker during frame swaps.
		const preloaded: HTMLImageElement[] = [];
		for (const frame of frames) {
			if (frame.url) {
				const img = new Image();
				img.src = frame.url;
				preloaded.push(img);
			}
		}

		let rafId = 0;
		let lastIndex = 0;
		const startMs = performance.now();

		const tick = (nowMs: number) => {
			const idx = computeFrameIndex(nowMs - startMs, frames.length, fps, loop);
			if (idx >= 0 && idx !== lastIndex) {
				lastIndex = idx;
				const nextUrl = frames[idx]?.url ?? "";
				const el = imgRef.current;
				if (el && nextUrl && el.getAttribute("src") !== nextUrl) {
					el.src = nextUrl;
				}
			}
			if (!loop && idx >= frames.length - 1) {
				return;
			}
			rafId = window.requestAnimationFrame(tick);
		};

		rafId = window.requestAnimationFrame(tick);
		return () => {
			window.cancelAnimationFrame(rafId);
			preloaded.length = 0;
		};
	}, [active, frames, fps, loop, imgRef, playNonce]);
}

export function hasValidHeadBox(head: Live2DHeadTransform | null): head is Live2DHeadTransform {
	return (
		head !== null &&
		Number.isFinite(head.centerX) &&
		Number.isFinite(head.centerY) &&
		Number.isFinite(head.headWidth) &&
		Number.isFinite(head.headHeight) &&
		head.headWidth > 0 &&
		head.headHeight > 0
	);
}

export function PropOverlaySprite({
	animation,
	layoutHead,
}: {
	animation: PetAnimationView;
	layoutHead: Live2DHeadTransform | null;
}) {
	const imgRef = useRef<HTMLImageElement | null>(null);
	const [brokenKey, setBrokenKey] = useState<string | null>(null);
	const firstFrame = animation.frames[0];
	const firstFrameUrl = firstFrame?.url ?? "";
	const isVideoProp = isVideoFrameMime(firstFrame?.mimeType, firstFrame?.filename);
	const spriteKey = `${animation.id}:${animation.versionTag}:${firstFrameUrl}`;
	const hasFrames = animation.frames.length > 0 && Boolean(firstFrameUrl);
	const broken = brokenKey === spriteKey;

	useSpriteFrameDriver(
		imgRef,
		animation.frames,
		animation.fps,
		animation.loop,
		hasFrames && !broken && !isVideoProp,
	);

	if (!hasFrames || broken) {
		return null;
	}

	const placement = normalizePetAnimationPlacement(animation.placement);
	if (hasValidHeadBox(layoutHead)) {
		const tf = computePropOverlayTransform(placement, layoutHead);
		const sizePx = Math.max(16, Math.round(tf.size));
		return (
			<div
				className="pointer-events-none absolute top-0 left-0"
				style={{
					transform: tf.cssTransform,
					willChange: "transform",
				}}
			>
				<div style={resolveMotionStyleObject(placement.motionStyle)}>
					{isVideoProp ? (
						<video
							key={spriteKey}
							src={firstFrameUrl}
							autoPlay
							loop={animation.loop}
							muted
							playsInline
							onError={() => setBrokenKey(spriteKey)}
							style={{ width: `${sizePx}px`, height: `${sizePx}px` }}
							className="block max-w-none select-none object-contain"
						/>
					) : (
						<img
							ref={imgRef}
							src={firstFrameUrl}
							alt={animation.name}
							draggable={false}
							onError={() => setBrokenKey(spriteKey)}
							style={{ width: `${sizePx}px`, height: `${sizePx}px` }}
							className="block max-w-none select-none object-contain"
						/>
					)}
				</div>
			</div>
		);
	}

	const leftPct = 50 + placement.offsetX * 45;
	const topPct = 50 + placement.offsetY * 45;

	return (
		<div
			className="pointer-events-none absolute"
			style={{
				left: `${leftPct.toFixed(2)}%`,
				top: `${topPct.toFixed(2)}%`,
				transform: `translate(-50%, -50%) rotate(${placement.rotation.toFixed(2)}deg) scale(${placement.scale.toFixed(3)})`,
				willChange: "transform",
			}}
		>
			<div style={resolveMotionStyleObject(placement.motionStyle)}>
				{isVideoProp ? (
					<video
						key={spriteKey}
						src={firstFrameUrl}
						autoPlay
						loop={animation.loop}
						muted
						playsInline
						onError={() => setBrokenKey(spriteKey)}
						className="block max-h-[150px] max-w-[150px] select-none object-contain"
					/>
				) : (
					<img
						ref={imgRef}
						src={firstFrameUrl}
						alt={animation.name}
						draggable={false}
						onError={() => setBrokenKey(spriteKey)}
						className="block max-h-[150px] max-w-[150px] select-none object-contain"
					/>
				)}
			</div>
		</div>
	);
}

export interface PoseOverrideLayerProps {
	displayedPose: PetAnimationView;
	posePlacement: PetAnimationPlacement;
	layoutHead: Live2DHeadTransform | null;
	poseVisible: boolean;
	poseFadeMs: number;
	poseIsVideo: boolean;
	poseFirstUrl: string;
	poseIdentityKey: string;
	posePlayNonce: number;
	poseImgRef: RefObject<HTMLImageElement | null>;
	onBroken: () => void;
}

export function PoseOverrideLayer({
	displayedPose,
	posePlacement,
	layoutHead,
	poseVisible,
	poseFadeMs,
	poseIsVideo,
	poseFirstUrl,
	poseIdentityKey,
	posePlayNonce,
	poseImgRef,
	onBroken,
}: PoseOverrideLayerProps) {
	const poseTransform = hasValidHeadBox(layoutHead)
		? computePoseOverlayTransform(posePlacement, layoutHead)
		: null;
	const motionStyle =
		displayedPose.frames.length === 1 && !poseIsVideo
			? { animation: "pet-overlay-breathe 3.2s ease-in-out infinite" }
			: resolveMotionStyleObject(posePlacement.motionStyle);

	return (
		<div
			className={`pointer-events-none absolute inset-0 ${
				poseTransform ? "" : "flex items-center justify-center"
			}`}
			style={{
				opacity: poseVisible ? 1 : 0,
				transition: `opacity ${poseFadeMs}ms ease`,
			}}
		>
			{poseTransform ? (
				<div
					className="pointer-events-none absolute top-0 left-0"
					style={{
						transform: poseTransform.cssTransform,
						willChange: "transform",
					}}
				>
					<div style={motionStyle}>
						{poseIsVideo ? (
							<video
								key={`${poseIdentityKey}:${posePlayNonce}`}
								src={poseFirstUrl}
								autoPlay
								loop={displayedPose.loop}
								muted
								playsInline
								onError={onBroken}
								style={{
									width: `${Math.max(24, Math.round(poseTransform.size))}px`,
									height: `${Math.max(24, Math.round(poseTransform.size))}px`,
								}}
								className="block max-w-none select-none object-contain"
							/>
						) : (
							<img
								ref={poseImgRef}
								src={poseFirstUrl}
								alt={displayedPose.name}
								draggable={false}
								onError={onBroken}
								style={{
									width: `${Math.max(24, Math.round(poseTransform.size))}px`,
									height: `${Math.max(24, Math.round(poseTransform.size))}px`,
								}}
								className="block max-w-none select-none object-contain"
							/>
						)}
					</div>
				</div>
			) : (
				<div
					style={{
						transform: `translate3d(${(posePlacement.offsetX * 160).toFixed(1)}px, ${(posePlacement.offsetY * 160).toFixed(1)}px, 0) rotate(${posePlacement.rotation.toFixed(2)}deg) scale(${posePlacement.scale.toFixed(3)})`,
						willChange: "transform",
					}}
				>
					<div style={motionStyle}>
						{poseIsVideo ? (
							<video
								key={`${poseIdentityKey}:${posePlayNonce}`}
								src={poseFirstUrl}
								autoPlay
								loop={displayedPose.loop}
								muted
								playsInline
								onError={onBroken}
								className="block max-h-[min(370px,86cqh)] max-w-[min(370px,86cqw)] select-none object-contain"
							/>
						) : (
							<img
								ref={poseImgRef}
								src={poseFirstUrl}
								alt={displayedPose.name}
								draggable={false}
								onError={onBroken}
								className="block max-h-[min(370px,86cqh)] max-w-[min(370px,86cqw)] select-none object-contain"
							/>
						)}
					</div>
				</div>
			)}
		</div>
	);
}
