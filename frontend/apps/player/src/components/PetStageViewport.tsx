import type {
	CompanionPetState,
	InteractiveStepSnapshot,
	Live2DClientRect,
	PetChromeLayout,
	PetConcreteDropZone,
	PetItemView,
} from "@muxiaokui/shared";
import type { MouseEvent, PointerEvent, ReactNode } from "react";
import { useShallow } from "zustand/react/shallow";
import type { EffectiveStagePose } from "../constants/petLayout.ts";
import { usePlayerRuntime } from "../runtime/playerRuntime.ts";
import { type BrowserChaseCursorState, usePlayerStore } from "../store/usePlayerStore.ts";
import { PetInventoryTray } from "./PetInventoryTray.tsx";
import { PetMinigameTray } from "./PetMinigameTray.tsx";
import { PetUserCapsule } from "./PetUserCapsule.tsx";
import { PlayerGroundShadow, PlayerPetStageOverlay } from "./PlayerPetStageOverlay.tsx";

export interface PetStageViewportProps {
	companionPetState: CompanionPetState;
	chromeLayout: PetChromeLayout;
	isEdgePeeking: boolean;
	peekStageTiltClass: string;
	stageEffectClass: string;
	live2dCanvasOpacity: number;
	equippedItems: readonly PetItemView[];
	effectiveStagePose: EffectiveStagePose;
	activeStepFallbackProps: readonly string[];
	activeInteractive: InteractiveStepSnapshot | null;
	userCapsuleText: string;
	userCapsuleLiveStatus: string | null;
	userCapsulePinned: boolean;
	chatBarVisible: boolean;
	onContextMenu: (e: MouseEvent<HTMLDivElement>) => void;
	onPointerDown: (e: PointerEvent<HTMLDivElement>) => void;
	onPointerMove: (e: PointerEvent<HTMLDivElement>) => void;
	onPointerUp: (e: PointerEvent<HTMLDivElement>) => void;
	onPoseCanvasFadeChange: (hidden: boolean, fadeMs: number) => void;
	onRetryLive2D: () => void;
	topBannerNode: ReactNode;
	comicBubbleNode: ReactNode;
	inventoryTrayNode: ReactNode;
	minigameTrayNode: ReactNode;
	controlsRailNode: ReactNode;
	chatComposerNode: ReactNode;
}

export function PetStageViewport({
	companionPetState,
	chromeLayout,
	isEdgePeeking,
	peekStageTiltClass,
	stageEffectClass,
	live2dCanvasOpacity,
	equippedItems,
	effectiveStagePose,
	activeStepFallbackProps,
	activeInteractive,
	userCapsuleText,
	userCapsuleLiveStatus,
	userCapsulePinned,
	chatBarVisible,
	onContextMenu,
	onPointerDown,
	onPointerMove,
	onPointerUp,
	onPoseCanvasFadeChange,
	onRetryLive2D,
	topBannerNode,
	comicBubbleNode,
	inventoryTrayNode,
	minigameTrayNode,
	controlsRailNode,
	chatComposerNode,
}: PetStageViewportProps) {
	const runtime = usePlayerRuntime();
	const { petEdgeState, stageHeight, fullscreenFaded, live2dStatus, poseCanvasFade, activeLive2D } =
		usePlayerStore(
			useShallow((s) => ({
				petEdgeState: s.petEdgeState,
				stageHeight: s.stageSize.height,
				fullscreenFaded: s.fullscreenFaded,
				live2dStatus: s.live2dStatus,
				poseCanvasFade: s.poseCanvasFade,
				activeLive2D: s.activeLive2D,
			})),
		);
	const { setField } = runtime.store.getState();

	return (
		<div
			ref={runtime.dom.stageRootRef}
			data-testid="pet-stage-root"
			data-pet-state={companionPetState}
			data-edge-state={petEdgeState}
			data-compact={chromeLayout.compact ? "true" : "false"}
			onPointerEnter={() => runtime.feedback.wakePetHover()}
			onPointerLeave={() => runtime.feedback.schedulePetHoverLeave()}
			onFocusCapture={() => runtime.feedback.wakePetHover()}
			onContextMenu={onContextMenu}
			className="relative h-full w-full overflow-hidden bg-transparent select-none"
		>
			{/* Character Stage Wrapper (gently tilts inward when peeking; fades body softly during fullscreen apps) */}
			<div
				style={{ opacity: fullscreenFaded ? 0.38 : 1 }}
				className={`absolute inset-0 origin-bottom transition-[transform,opacity] duration-300 ease-out motion-reduce:transition-none ${peekStageTiltClass}`}
			>
				{/* Independent Grounding Shadow behind character (outside squash scale container) */}
				<PlayerGroundShadow
					headTransformRef={runtime.headBus.headTransformRef}
					subscribeHeadTransform={runtime.headBus.subscribe}
					visible={live2dStatus.phase === "ready" && !isEdgePeeking}
					shadowElRef={runtime.dom.groundShadowElRef}
				/>
				<div className={`absolute inset-0 ${stageEffectClass}`}>
					<div
						ref={runtime.dom.stagePhysicsElRef}
						className="absolute inset-0"
						style={{ transformOrigin: "50% 94%", willChange: "transform" }}
					>
						{/* Transparent Live2D Desktop Pet Canvas (lower 86% leaves clear headroom for comic bubble & inventory tray) */}
						<div
							ref={runtime.dom.live2dHostRef}
							data-testid="player-live2d-stage"
							onPointerDown={onPointerDown}
							onPointerMove={onPointerMove}
							onPointerUp={onPointerUp}
							onPointerCancel={() => {
								runtime.interaction.dragState = null;
							}}
							style={{
								opacity: live2dCanvasOpacity,
								transition: `opacity ${poseCanvasFade.fadeMs}ms ease`,
							}}
							className={`absolute inset-x-0 bottom-0 top-[76px] ${
								live2dStatus.phase === "ready" ? "cursor-grab active:cursor-grabbing" : ""
							}`}
						/>

						{/* 60fps Equipped Items + Cross-Pose Override + Corner-Peek */}
						<PlayerPetStageOverlay
							equippedItems={equippedItems}
							headTransformRef={runtime.headBus.headTransformRef}
							subscribeHeadTransform={runtime.headBus.subscribe}
							activePoseOverride={effectiveStagePose.animation}
							posePlayKey={effectiveStagePose.playKey}
							poseFpsOverride={effectiveStagePose.fpsOverride}
							poseMirrorX={effectiveStagePose.mirrorX}
							activePropOverlays={effectiveStagePose.propOverlays}
							fallbackPropIds={activeStepFallbackProps}
							live2dDisplay={activeLive2D?.display}
							edgePeekState={petEdgeState}
							onPoseCanvasFadeChange={onPoseCanvasFadeChange}
						/>
					</div>
				</div>
			</div>

			{/* Stage Loading / Error Recovery Card */}
			{live2dStatus.phase === "error" && (
				<div className="pointer-events-none absolute inset-0 z-20 flex flex-col items-center justify-center px-6 text-center">
					<div
						ref={runtime.dom.errorCardRef}
						className="pet-bubble pointer-events-auto max-w-[300px] rounded-[22px] px-4 py-3.5 text-xs text-[#3e291c]"
					>
						<div className="font-bold text-[#a52b20]">Live2D 桌宠加载失败</div>
						<p className="mt-1 text-[11px] text-[#7b5d47]">
							{live2dStatus.error || "请检查 WebGL 支持或重新加载"}
						</p>
						<button
							type="button"
							onClick={onRetryLive2D}
							className="pet-candy-btn pet-candy-btn-red mt-2.5 rounded-full px-3.5 py-1 text-[11px] font-semibold"
						>
							重试加载
						</button>
					</div>
				</div>
			)}

			{live2dStatus.phase !== "ready" && live2dStatus.phase !== "error" && (
				<div className="pointer-events-none absolute inset-x-0 bottom-16 z-20 flex flex-col items-center justify-center px-6 text-center">
					<div className="pet-bubble rounded-full px-4 py-2 text-xs font-semibold text-[#5a3e2b]">
						正在唤醒桌宠…
					</div>
				</div>
			)}

			{/* Head-Hugging Stack: System Status Pill + Warm-Cream Comic Speech Bubble + Hand-Pinched Feeding Tray */}
			<div
				ref={runtime.dom.headStackRef}
				className="pointer-events-none absolute z-20 flex flex-col items-center gap-1.5"
				style={{
					left: `${chromeLayout.bubbleCenterXPx}px`,
					width: `${chromeLayout.bubbleMaxWidthPx}px`,
					transform: "translateX(-50%)",
					...(chromeLayout.bubbleAnchorMode === "above_head"
						? {
								bottom: `${chromeLayout.bubbleBottomPx}px`,
								maxHeight: `${Math.max(96, stageHeight - chromeLayout.bubbleBottomPx - 10)}px`,
							}
						: { top: `${chromeLayout.bubbleTopPx}px` }),
				}}
			>
				{topBannerNode}
				{comicBubbleNode}

				{activeInteractive && (
					<div
						ref={runtime.dom.interactivePillRef}
						data-testid="pet-interactive-step-pill"
						className="pet-status-pill pointer-events-auto flex max-w-full items-center gap-2 rounded-full px-2.5 py-1 text-[10.5px] font-bold text-[#3e291c]"
					>
						<div className="min-w-0 flex-1 space-y-0.5">
							<div className="truncate">{activeInteractive.statusHint}</div>
							<div className="h-1.5 w-full overflow-hidden rounded-full bg-[#5a3e2b]/15">
								<div
									className="h-full rounded-full bg-[#e9a93b] transition-[width] duration-75"
									style={{ width: `${Math.round(activeInteractive.progress * 100)}%` }}
								/>
							</div>
						</div>
						<button
							type="button"
							onClick={() => runtime.feedback.resetActivePetPerformance()}
							className="shrink-0 rounded-full border border-[#5a3e2b]/30 bg-[#fffdf8] px-2 py-0.5 text-[10px] font-extrabold text-[#7b5d47] transition hover:bg-[#ffe8be] hover:text-[#3e291c]"
						>
							收起
						</button>
					</div>
				)}

				{inventoryTrayNode}
				{minigameTrayNode}
			</div>

			{controlsRailNode}

			{/* Bottom User Speech/Text Capsule + Chat Composer (hugs shrunk pet feet when scaled down) */}
			{chromeLayout.bottomAnchorTopPx !== null ? (
				<div
					className="pointer-events-none absolute z-20 flex flex-col items-center gap-1.5"
					style={{
						left: `${chromeLayout.bubbleCenterXPx}px`,
						top: `${chromeLayout.bottomAnchorTopPx}px`,
						width: `${chromeLayout.bubbleMaxWidthPx}px`,
						transform: "translateX(-50%)",
					}}
				>
					<PetUserCapsule
						capsuleRef={runtime.dom.userCapsuleRef}
						userText={userCapsuleText}
						liveStatusText={userCapsuleLiveStatus}
						pinned={userCapsulePinned}
						chatBarVisible={chatBarVisible}
						inline
						onDismiss={() => setField("userEcho", "")}
						onVisibilityChange={(v) => setField("userCapsuleVisible", v)}
					/>
					{chatComposerNode}
				</div>
			) : (
				<>
					<PetUserCapsule
						capsuleRef={runtime.dom.userCapsuleRef}
						userText={userCapsuleText}
						liveStatusText={userCapsuleLiveStatus}
						pinned={userCapsulePinned}
						chatBarVisible={chatBarVisible}
						onDismiss={() => setField("userEcho", "")}
						onVisibilityChange={(v) => setField("userCapsuleVisible", v)}
					/>
					{chatComposerNode}
				</>
			)}
		</div>
	);
}

export function ConnectedPetInventoryTray(props: {
	compact: boolean;
	getModelBounds: () => Live2DClientRect | null;
	onDragStateChange: (dragging: boolean) => void;
	onItemMove: (
		normX: number,
		normY: number,
		openMouth: boolean,
		hitZone: PetConcreteDropZone | null,
	) => void;
	onDropItem: (item: PetItemView, zone: PetConcreteDropZone) => void;
	onTeaseItem: (item: PetItemView, zone: PetConcreteDropZone) => boolean;
	onToggleEquipItem: (item: PetItemView) => void;
	onUnequipHead: () => void;
}) {
	const runtime = usePlayerRuntime();
	const s = usePlayerStore(
		useShallow((st) => ({
			open: st.inventoryOpen,
			items: st.petItems,
			categories: st.petItemCategories,
			activeCategory: st.inventoryCategory,
			stateVars: st.runtimeSnapshot.stateVars,
			stateValues: st.runtimeSnapshot.stateValues,
			equippedSlots: st.runtimeSnapshot.equippedSlots,
		})),
	);
	const { setField } = runtime.store.getState();
	return (
		<PetInventoryTray
			open={s.open}
			compact={props.compact}
			trayRef={runtime.dom.inventoryTrayRef}
			headTransformRef={runtime.headBus.headTransformRef}
			stageHostRef={runtime.dom.live2dHostRef}
			items={s.items}
			categories={s.categories}
			activeCategory={s.activeCategory}
			onChangeCategory={(c) => setField("inventoryCategory", c)}
			stateVars={s.stateVars}
			stateValues={s.stateValues}
			equippedSlots={s.equippedSlots}
			getModelBounds={props.getModelBounds}
			onClose={() => setField("inventoryOpen", false)}
			onDragStateChange={props.onDragStateChange}
			onItemMove={props.onItemMove}
			onDropItem={props.onDropItem}
			onTeaseItem={props.onTeaseItem}
			onToggleEquipItem={props.onToggleEquipItem}
			onUnequipHead={props.onUnequipHead}
		/>
	);
}

export function ConnectedPetMinigameTray(props: {
	compact: boolean;
	onSelectGame: (gameId: string) => void;
}) {
	const runtime = usePlayerRuntime();
	const s = usePlayerStore(
		useShallow((st) => ({
			open: st.minigameTrayOpen,
			games: st.minigames,
			loading: st.minigamesLoading,
			activeGameId: st.activeMinigameId,
		})),
	);
	return (
		<PetMinigameTray
			open={s.open}
			compact={props.compact}
			trayRef={runtime.dom.minigameTrayRef}
			games={s.games}
			loading={s.loading}
			activeGameId={s.activeGameId}
			onSelectGame={props.onSelectGame}
			onClose={() => runtime.store.getState().setField("minigameTrayOpen", false)}
		/>
	);
}

export function ConnectedPetBrowserChaseCursor() {
	const runtime = usePlayerRuntime();
	const cursor = usePlayerStore((st) => st.browserChaseCursor);
	if (runtime.isPetShell || !cursor) {
		return null;
	}
	return <PetBrowserChaseCursor cursor={cursor} />;
}

export function PetBrowserChaseCursor({ cursor }: { cursor: BrowserChaseCursorState }) {
	return (
		<div
			aria-hidden="true"
			className="pointer-events-none fixed z-50"
			style={{
				left: `${cursor.x - 42}px`,
				top: `${cursor.y - 42}px`,
				width: "84px",
				height: "84px",
				transform: `rotate(${cursor.tiltDeg.toFixed(1)}deg)`,
			}}
		>
			{cursor.imageUrl ? (
				<img
					src={cursor.imageUrl}
					alt=""
					draggable={false}
					className="h-full w-full object-contain drop-shadow-[0_4px_8px_rgba(62,41,28,0.28)]"
				/>
			) : (
				<div className="flex h-full w-full items-center justify-center rounded-full border-2 border-[#5a3e2b] bg-[#fff5e1]/90 text-3xl shadow-md">
					🪁
				</div>
			)}
		</div>
	);
}
