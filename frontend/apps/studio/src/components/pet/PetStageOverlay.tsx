import {
	DEFAULT_PET_ITEM_ANCHOR,
	type Live2DDisplayConfig,
	type Live2DHeadTransform,
	type PetAnimationView,
	type PetItemView,
	clampAnimationFadeMs,
	computeHeadwearTransform,
	computeStageOverlayFrame,
	getPetItemPrimaryImageUrl,
	isVideoFrameMime,
	normalizePetAnimationPlacement,
} from "@muxiaokui/shared";
import type { RefObject } from "react";
import { useCallback, useEffect, useRef, useState } from "react";
import {
	PET_OVERLAY_KEYFRAMES,
	PoseOverrideLayer,
	PropOverlaySprite,
	hasValidHeadBox,
	useSpriteFrameDriver,
} from "./PetStageOverlaySprites";

export type HeadTransformSubscriber = (
	listener: (transform: Live2DHeadTransform | null) => void,
) => () => void;

export interface PetStageOverlayProps {
	equippedItems: readonly PetItemView[];
	headTransformRef: RefObject<Live2DHeadTransform | null>;
	subscribeHeadTransform: HeadTransformSubscriber;
	activePoseOverride: PetAnimationView | null;
	posePlayKey?: number | string;
	activePropOverlays: readonly PetAnimationView[];
	live2dDisplay?: Live2DDisplayConfig | null;
	onPoseCanvasFadeChange?: (hidden: boolean, fadeMs: number) => void;
}

export function PetStageOverlay({
	equippedItems,
	headTransformRef,
	subscribeHeadTransform,
	activePoseOverride,
	posePlayKey,
	activePropOverlays,
	live2dDisplay,
	onPoseCanvasFadeChange,
}: PetStageOverlayProps) {
	// Zero-re-render 60fps equipped-item tracking: store active items, DOM refs, cached ref callbacks,
	// and last written integer widths in refs so React renders never overwrite imperative positioning.
	const itemsRef = useRef<readonly PetItemView[]>(equippedItems);
	itemsRef.current = equippedItems;
	const itemElMapRef = useRef<Map<string, HTMLImageElement>>(new Map());
	const lastWidthMapRef = useRef<Map<string, number>>(new Map());
	const refCallbacksRef = useRef<Map<string, (el: HTMLImageElement | null) => void>>(new Map());
	const [brokenItemKeys, setBrokenItemKeys] = useState<Record<string, boolean>>({});
	const [layoutHead, setLayoutHead] = useState<Live2DHeadTransform | null>(
		() => headTransformRef.current,
	);

	const syncLayoutHeadBox = useCallback((head: Live2DHeadTransform | null) => {
		setLayoutHead((prev) => {
			if (!hasValidHeadBox(head)) {
				return prev === null ? prev : null;
			}
			if (
				prev &&
				Math.abs(prev.centerX - head.centerX) < 0.5 &&
				Math.abs(prev.centerY - head.centerY) < 0.5 &&
				Math.abs(prev.headWidth - head.headWidth) < 0.5 &&
				Math.abs(prev.headHeight - head.headHeight) < 0.5
			) {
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
	}, []);

	const applyHeadwearTransforms = useCallback(
		(head: Live2DHeadTransform | null, items: readonly PetItemView[]) => {
			const elMap = itemElMapRef.current;
			if (!hasValidHeadBox(head)) {
				for (const el of elMap.values()) {
					el.dataset.positioned = "0";
				}
				return;
			}
			const widthCache = lastWidthMapRef.current;
			for (const item of items) {
				const el = elMap.get(item.id);
				if (!el) {
					continue;
				}
				const tf = computeHeadwearTransform(
					item.equippable?.anchor ?? DEFAULT_PET_ITEM_ANCHOR,
					head,
					item.equippable?.slot ?? "head",
				);
				el.style.transform = tf.cssTransform;
				const nextWidth = Math.max(12, Math.round(tf.width));
				if (widthCache.get(item.id) !== nextWidth) {
					widthCache.set(item.id, nextWidth);
					el.style.width = `${nextWidth}px`;
				}
				el.dataset.positioned = "1";
			}
		},
		[],
	);

	useEffect(() => {
		syncLayoutHeadBox(headTransformRef.current);
		return subscribeHeadTransform((head) => {
			applyHeadwearTransforms(head, itemsRef.current);
			syncLayoutHeadBox(head);
		});
	}, [subscribeHeadTransform, applyHeadwearTransforms, syncLayoutHeadBox, headTransformRef]);

	// Re-apply immediately whenever equipped item list or draft anchor values change,
	// and prune cached ref callbacks for removed items.
	useEffect(() => {
		const activeIds = new Set(equippedItems.map((item) => item.id));
		for (const id of refCallbacksRef.current.keys()) {
			if (!activeIds.has(id)) {
				refCallbacksRef.current.delete(id);
				lastWidthMapRef.current.delete(id);
			}
		}
		applyHeadwearTransforms(headTransformRef.current, equippedItems);
	}, [equippedItems, headTransformRef, applyHeadwearTransforms]);

	const getItemRefCallback = useCallback(
		(id: string) => {
			let cb = refCallbacksRef.current.get(id);
			if (!cb) {
				cb = (el: HTMLImageElement | null) => {
					if (el) {
						itemElMapRef.current.set(id, el);
						lastWidthMapRef.current.delete(id);
						applyHeadwearTransforms(headTransformRef.current, itemsRef.current);
					} else {
						itemElMapRef.current.delete(id);
						lastWidthMapRef.current.delete(id);
					}
				};
				refCallbacksRef.current.set(id, cb);
			}
			return cb;
		},
		[applyHeadwearTransforms, headTransformRef],
	);

	// Smooth fade-in / fade-out lifecycle for pose_override animations.
	const onPoseCanvasFadeChangeRef = useRef(onPoseCanvasFadeChange);
	onPoseCanvasFadeChangeRef.current = onPoseCanvasFadeChange;
	const activePoseOverrideRef = useRef(activePoseOverride);
	activePoseOverrideRef.current = activePoseOverride;

	const [displayedPoseSnapshot, setDisplayedPoseSnapshot] = useState<PetAnimationView | null>(null);
	const [poseVisible, setPoseVisible] = useState(false);
	const [posePlayNonce, setPosePlayNonce] = useState(0);
	const [poseBrokenKey, setPoseBrokenKey] = useState<string | null>(null);
	const poseImgRef = useRef<HTMLImageElement | null>(null);
	const fadeOutTimerRef = useRef<number | null>(null);
	const fadeInRafRef = useRef<number | null>(null);
	const lastFadeMsRef = useRef(220);

	const activePoseHasFrames = Boolean(
		activePoseOverride && activePoseOverride.frames.length > 0 && activePoseOverride.frames[0]?.url,
	);
	const poseIdentityKey =
		activePoseOverride && activePoseHasFrames
			? `${activePoseOverride.id}:${activePoseOverride.versionTag}:${posePlayKey ?? ""}`
			: "";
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
		if (poseIdentityKey && currentPose && !poseBroken) {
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
	}, [poseIdentityKey, poseBroken]);

	useEffect(() => {
		return () => {
			onPoseCanvasFadeChangeRef.current?.(false, 0);
		};
	}, []);

	// While live-editing placement/fps/fadeMs sliders on the active pose, render latest props without re-running fade lifecycle.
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

	useSpriteFrameDriver(
		poseImgRef,
		poseFrames,
		displayedPose?.fps ?? 8,
		displayedPose?.loop ?? true,
		poseActive && !poseIsVideo,
		posePlayNonce,
	);

	const stageNotices: string[] = [];
	if (activePoseOverride && !activePoseHasFrames) {
		stageNotices.push(`整身动作「${activePoseOverride.name}」缺少可用图片（桌宠端会自动跳过）`);
	} else if (activePoseOverride && poseBroken) {
		stageNotices.push(`整身动作「${activePoseOverride.name}」加载失败，已自动回退原形象`);
	}
	for (const prop of activePropOverlays) {
		if (prop.frames.length === 0 || !prop.frames[0]?.url) {
			stageNotices.push(`特效「${prop.name}」缺少可用图片（桌宠端会自动跳过）`);
		}
	}

	const posePlacement = displayedPose
		? normalizePetAnimationPlacement(displayedPose.placement)
		: null;
	const poseFadeMs = clampAnimationFadeMs(displayedPose?.fadeMs);
	const useModelLockedOverlays = hasValidHeadBox(layoutHead);
	const overlayFrame = computeStageOverlayFrame(live2dDisplay);

	return (
		<div
			className="pointer-events-none absolute inset-0 overflow-hidden"
			style={{ containerType: "size" }}
		>
			<style>{PET_OVERLAY_KEYFRAMES}</style>

			{/* Layer 1: Equipped Items (60fps DOM transform tracking; hidden cleanly while pose_override covers stage) */}
			<div
				className="pointer-events-none absolute inset-0"
				style={{
					opacity: poseVisible && poseActive ? 0 : 1,
					transition: `opacity ${poseFadeMs}ms ease`,
				}}
			>
				{equippedItems.map((item) => {
					const itemUrl = getPetItemPrimaryImageUrl(item);
					const itemKey = `${item.id}:${item.versionTag}:${itemUrl ?? ""}`;
					if (!itemUrl || brokenItemKeys[itemKey]) {
						return null;
					}
					return (
						<img
							key={itemKey}
							ref={getItemRefCallback(item.id)}
							src={itemUrl}
							alt={item.name}
							draggable={false}
							className="pet-headwear-img"
							onError={() =>
								setBrokenItemKeys((prev) => ({
									...prev,
									[itemKey]: true,
								}))
							}
							style={{
								position: "absolute",
								top: 0,
								left: 0,
								height: "auto",
								maxWidth: "none",
								pointerEvents: "none",
								userSelect: "none",
								willChange: "transform",
							}}
						/>
					);
				})}
			</div>

			{/* Layers 2 & 3 lock 1:1 to live Live2D rendered bounds (matching Player stage identically) */}
			<div
				className="pointer-events-none absolute inset-0"
				style={
					useModelLockedOverlays
						? undefined
						: {
								transform: overlayFrame.cssTransform,
								transformOrigin: "50% 50%",
								willChange: "transform",
							}
				}
			>
				{/* Layer 2: Cross-Pose Override Animation */}
				{displayedPose && poseActive && posePlacement && (
					<PoseOverrideLayer
						displayedPose={displayedPose}
						posePlacement={posePlacement}
						layoutHead={layoutHead}
						poseVisible={poseVisible}
						poseFadeMs={poseFadeMs}
						poseIsVideo={poseIsVideo}
						poseFirstUrl={poseFirstUrl}
						poseIdentityKey={poseIdentityKey}
						posePlayNonce={posePlayNonce}
						poseImgRef={poseImgRef}
						onBroken={() => {
							setPoseBrokenKey(poseIdentityKey);
							setPoseVisible(false);
							onPoseCanvasFadeChangeRef.current?.(false, 0);
						}}
					/>
				)}

				{/* Layer 3: Floating Prop Overlays */}
				<div className="pointer-events-none absolute inset-0">
					{activePropOverlays.map((prop) => (
						<PropOverlaySprite
							key={`${prop.id}:${prop.versionTag}`}
							animation={prop}
							layoutHead={layoutHead}
						/>
					))}
				</div>
			</div>

			{/* Layer 4: Gentle Missing-Frame / Fallback Notice (zero broken images) */}
			{stageNotices.length > 0 && (
				<div className="pointer-events-none absolute top-3 right-3 flex max-w-[260px] flex-col items-end gap-1">
					{stageNotices.map((msg) => (
						<div
							key={msg}
							className="rounded-lg px-2.5 py-1 text-[10px] font-bold shadow-sm backdrop-blur-sm"
							style={{
								background: "var(--color-warning-light)",
								color: "var(--color-warning-text)",
								border: "1px solid var(--color-amber-400)",
							}}
						>
							{msg}
						</div>
					))}
				</div>
			)}
		</div>
	);
}
