import {
	DEFAULT_PET_ITEM_ANCHOR,
	type Live2DDisplayConfig,
	type Live2DHeadTransform,
	type PetAnimationView,
	type PetItemView,
	computeHeadwearTransform,
	computeStageOverlayFrame,
	getPetItemPrimaryImageUrl,
} from "@muxiaokui/shared";
import type { RefObject } from "react";
import { useCallback, useEffect, useRef, useState } from "react";
import { BuiltinPropOverlay } from "./stageOverlay/BuiltinPropOverlay.tsx";
import { PoseOverrideLayer, usePoseAndPeekState } from "./stageOverlay/PoseAndPeekLayers.tsx";
import { PropOverlaySprite } from "./stageOverlay/StageEffectsLayers.tsx";
import {
	type BuiltinPropKind,
	type PlayerHeadTransformSubscriber,
	hasValidHeadBox,
	isSameLayoutHeadBox,
	resolveBuiltinPropKind,
} from "./stageOverlay/stageOverlayUtils.ts";

export { PlayerGroundShadow } from "./stageOverlay/StageEffectsLayers.tsx";
export type { PlayerHeadTransformSubscriber } from "./stageOverlay/stageOverlayUtils.ts";

export interface PlayerPetStageOverlayProps {
	equippedItems: readonly PetItemView[];
	headTransformRef: RefObject<Live2DHeadTransform | null>;
	subscribeHeadTransform: PlayerHeadTransformSubscriber;
	activePoseOverride: PetAnimationView | null;
	posePlayKey?: string | number | null;
	poseFpsOverride?: number | null;
	poseMirrorX?: boolean;
	activePropOverlays: readonly PetAnimationView[];
	fallbackPropIds?: readonly string[];
	live2dDisplay?: Live2DDisplayConfig | null;
	edgePeekState?: "normal" | "snapped_bottom" | "peek_left" | "peek_right";
	onPoseCanvasFadeChange?: (hidden: boolean, fadeMs: number) => void;
}

export function PlayerPetStageOverlay({
	equippedItems,
	headTransformRef,
	subscribeHeadTransform,
	activePoseOverride,
	posePlayKey = null,
	poseFpsOverride = null,
	poseMirrorX = false,
	activePropOverlays,
	fallbackPropIds = [],
	live2dDisplay,
	edgePeekState = "normal",
	onPoseCanvasFadeChange,
}: PlayerPetStageOverlayProps) {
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

	const poseState = usePoseAndPeekState({
		activePoseOverride,
		posePlayKey,
		poseFpsOverride,
		layoutHead,
		onPoseCanvasFadeChange,
	});

	const useModelLockedOverlays = hasValidHeadBox(layoutHead);
	const overlayFrame = computeStageOverlayFrame(live2dDisplay);

	// Deduplicate built-in fallback SVG props for IDs that do not have catalog artwork yet.
	const renderedFallbackKinds: BuiltinPropKind[] = [];
	const seenFallbackKinds = new Set<BuiltinPropKind>();
	for (const rawId of fallbackPropIds) {
		const kind = resolveBuiltinPropKind(rawId);
		if (kind && !seenFallbackKinds.has(kind)) {
			seenFallbackKinds.add(kind);
			renderedFallbackKinds.push(kind);
		}
	}

	return (
		<div className="pointer-events-none absolute inset-x-0 top-[76px] bottom-0 z-10 overflow-visible">
			{/* Layer 1: 60fps Equipped Wearable Items */}
			<div
				className="pointer-events-none absolute inset-0"
				style={{
					opacity: poseState.poseVisible && poseState.poseActive ? 0 : 1,
					transition: `opacity ${poseState.poseFadeMs}ms ease`,
				}}
			>
				{equippedItems.map((item) => {
					const itemKey = `${item.id}:${item.versionTag}`;
					const primaryUrl = getPetItemPrimaryImageUrl(item);
					if (!primaryUrl || brokenItemKeys[itemKey]) {
						return null;
					}
					return (
						<img
							key={itemKey}
							ref={getItemRefCallback(item.id)}
							src={primaryUrl}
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

			{/* Layers 2 & 3 lock 1:1 to live Live2D rendered bounds (falling back to overlayFrame only before head metrics arrive) */}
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
				<PoseOverrideLayer
					state={poseState}
					poseMirrorX={poseMirrorX}
					edgePeekState={edgePeekState}
				/>

				{/* Layer 3: Floating Prop Overlays (real frames + bespoke vector fallback) */}
				<div className="pointer-events-none absolute inset-0">
					{activePropOverlays.map((prop) => (
						<PropOverlaySprite
							key={`${prop.id}:${prop.versionTag}`}
							animation={prop}
							layoutHead={layoutHead}
						/>
					))}
					{renderedFallbackKinds.map((kind) => (
						<BuiltinPropOverlay key={`fallback:${kind}`} kind={kind} layoutHead={layoutHead} />
					))}
				</div>
			</div>
		</div>
	);
}
