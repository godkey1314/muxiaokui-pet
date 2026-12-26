import {
	type Live2DHeadTransform,
	type PetAnimationView,
	computeGroundShadow,
	computePropOverlayTransform,
	isVideoFrameMime,
	normalizePetAnimationPlacement,
} from "@muxiaokui/shared";
import type { RefObject } from "react";
import { useEffect, useRef, useState } from "react";
import { BuiltinPropOverlay } from "./BuiltinPropOverlay.tsx";
import {
	type PlayerHeadTransformSubscriber,
	hasValidHeadBox,
	isSameLayoutHeadBox,
	resolveBuiltinPropKind,
	toMotionCss,
} from "./stageOverlayUtils.ts";

export function useSpriteFrameDriver(
	imgRef: RefObject<HTMLImageElement | null>,
	frames: readonly { url: string }[],
	fps: number,
	loop: boolean,
	active: boolean,
	playNonce = 0,
) {
	const fpsRef = useRef(fps);
	fpsRef.current = Number.isFinite(fps) && fps > 0 ? fps : 8;

	useEffect(() => {
		if (!active || frames.length <= 1 || playNonce < 0) {
			return;
		}
		// Reset frame 0 immediately so non-looping poses replay cleanly even when re-triggered during fade-out.
		const firstUrl = frames[0]?.url ?? "";
		if (imgRef.current && firstUrl && imgRef.current.getAttribute("src") !== firstUrl) {
			imgRef.current.src = firstUrl;
		}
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
		let lastNowMs = performance.now();
		let frameCursor = 0;

		const tick = (nowMs: number) => {
			const dtSec = Math.max(0, Math.min(0.25, (nowMs - lastNowMs) / 1000));
			lastNowMs = nowMs;
			frameCursor += dtSec * fpsRef.current;
			const rawIdx = Math.floor(frameCursor);
			const idx = loop ? rawIdx % frames.length : Math.min(frames.length - 1, rawIdx);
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
	}, [active, frames, loop, imgRef, playNonce]);
}

/**
 * Independent grounding shadow layer placed OUTSIDE the squash-stretch container so the floor
 * shadow sits cleanly behind the character without vertical stretching or React render-time ref reads.
 */
export function PlayerGroundShadow({
	headTransformRef,
	subscribeHeadTransform,
	visible,
	shadowElRef,
}: {
	headTransformRef: RefObject<Live2DHeadTransform | null>;
	subscribeHeadTransform: PlayerHeadTransformSubscriber;
	visible: boolean;
	shadowElRef: RefObject<HTMLDivElement | null>;
}) {
	const hostRef = useRef<HTMLDivElement | null>(null);
	const [stageHeight, setStageHeight] = useState(544);
	const [layoutHead, setLayoutHead] = useState<Live2DHeadTransform | null>(
		() => headTransformRef.current,
	);

	useEffect(() => {
		const el = hostRef.current;
		if (!el) {
			return;
		}
		const syncH = () => {
			if (el.clientHeight > 0) {
				setStageHeight((prev) => (prev === el.clientHeight ? prev : el.clientHeight));
			}
		};
		syncH();
		const obs = typeof ResizeObserver !== "undefined" ? new ResizeObserver(syncH) : null;
		obs?.observe(el);
		return () => {
			obs?.disconnect();
		};
	}, []);

	useEffect(() => {
		const applyHead = (head: Live2DHeadTransform | null) => {
			setLayoutHead((prev) => {
				if (!hasValidHeadBox(head)) {
					return prev === null ? prev : null;
				}
				if (isSameLayoutHeadBox(prev, head)) {
					return prev;
				}
				return {
					centerX: head.centerX,
					centerY: head.centerY,
					headWidth: head.headWidth,
					headHeight: head.headHeight,
					angleX: 0,
					angleY: 0,
					angleZ: 0,
					breath: 0,
					bodyAngleZ: 0,
				};
			});
		};
		applyHead(headTransformRef.current);
		return subscribeHeadTransform(applyHead);
	}, [headTransformRef, subscribeHeadTransform]);

	const shadow =
		visible && hasValidHeadBox(layoutHead)
			? computeGroundShadow({ modelWidth: layoutHead.headWidth })
			: null;
	const footY = hasValidHeadBox(layoutHead)
		? Math.min(stageHeight - 10, layoutHead.centerY + layoutHead.headHeight * 0.46)
		: 0;

	return (
		<div
			ref={hostRef}
			className="pointer-events-none absolute inset-x-0 top-[76px] bottom-0 z-0 overflow-hidden"
		>
			{shadow && hasValidHeadBox(layoutHead) && (
				<div
					data-testid="pet-ground-shadow"
					className="pointer-events-none absolute top-0 left-0"
					style={{
						transform: `translate3d(${layoutHead.centerX.toFixed(1)}px, ${footY.toFixed(1)}px, 0) translate(-50%, -50%)`,
					}}
				>
					<div
						ref={shadowElRef}
						className="rounded-full"
						style={{
							width: `${Math.round(shadow.widthPx)}px`,
							height: `${Math.round(shadow.heightPx)}px`,
							background:
								"radial-gradient(ellipse at center, rgba(66, 44, 28, 0.72) 0%, rgba(66, 44, 28, 0.25) 55%, transparent 78%)",
							opacity: shadow.opacity,
							willChange: "transform, opacity",
						}}
					/>
				</div>
			)}
		</div>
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
		const fallbackKind =
			resolveBuiltinPropKind(animation.id) ?? resolveBuiltinPropKind(animation.name);
		return fallbackKind ? <BuiltinPropOverlay kind={fallbackKind} layoutHead={layoutHead} /> : null;
	}

	const placement = normalizePetAnimationPlacement(animation.placement);
	const locked = hasValidHeadBox(layoutHead);
	const tf = locked ? computePropOverlayTransform(placement, layoutHead) : null;
	const sizePx = tf ? Math.max(16, Math.round(tf.size)) : 0;
	const mediaClassName = locked
		? "block max-w-none select-none object-contain"
		: "block max-h-[150px] max-w-[150px] select-none object-contain";
	const mediaStyle = locked ? { width: `${sizePx}px`, height: `${sizePx}px` } : undefined;
	const mediaNode = isVideoProp ? (
		<video
			key={spriteKey}
			src={firstFrameUrl}
			autoPlay
			loop={animation.loop}
			muted
			playsInline
			onError={() => setBrokenKey(spriteKey)}
			style={mediaStyle}
			className={mediaClassName}
		/>
	) : (
		<img
			ref={imgRef}
			src={firstFrameUrl}
			alt={animation.name}
			draggable={false}
			onError={() => setBrokenKey(spriteKey)}
			style={mediaStyle}
			className={mediaClassName}
		/>
	);

	if (tf) {
		return (
			<div
				className="pointer-events-none absolute top-0 left-0"
				style={{ transform: tf.cssTransform, willChange: "transform" }}
			>
				<div style={toMotionCss(placement.motionStyle)}>{mediaNode}</div>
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
			<div style={toMotionCss(placement.motionStyle)}>{mediaNode}</div>
		</div>
	);
}
