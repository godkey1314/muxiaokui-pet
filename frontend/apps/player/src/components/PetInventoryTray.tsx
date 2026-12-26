import {
	DEFAULT_PET_STAGE_VIEWPORT_H,
	DEFAULT_PET_STAGE_VIEWPORT_W,
	type Live2DClientRect,
	type Live2DHeadTransform,
	type PetConcreteDropZone,
	type PetDropZone,
	type PetEquippedSlotMap,
	type PetItemCategory,
	type PetItemCategorySpec,
	type PetItemView,
	type PetStateVarSpec,
	type PetStateVarValue,
	computePetDropZones,
	measureUntransformedClientRect,
} from "@muxiaokui/shared";
import type { RefObject } from "react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
	CATEGORY_FALLBACK_ICON,
	CATEGORY_HINT,
	InventoryCategoryHudPill,
	InventoryDragFollower,
	type InventoryDragVisualState,
	InventoryItemChip,
	resolveVisibleInventoryTabs,
} from "./inventoryTray/InventoryTrayWidgets";
import {
	advanceItemDragTeaseState,
	resolveItemDisplayHitZone,
	resolveItemReleaseAction,
} from "./petInventoryDrag.ts";

export interface PetInventoryTrayProps {
	open: boolean;
	compact?: boolean;
	trayRef: RefObject<HTMLDivElement | null>;
	headTransformRef: RefObject<Live2DHeadTransform | null>;
	stageHostRef: RefObject<HTMLDivElement | null>;
	items: readonly PetItemView[];
	categories?: readonly PetItemCategorySpec[];
	activeCategory: PetItemCategory;
	onChangeCategory: (category: PetItemCategory) => void;
	stateVars: readonly PetStateVarSpec[];
	stateValues: Readonly<Record<string, PetStateVarValue>>;
	equippedSlots: Readonly<PetEquippedSlotMap>;
	getModelBounds: () => Live2DClientRect | null;
	onClose: () => void;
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
}

interface PendingDragState extends InventoryDragVisualState {
	pointerId: number;
	startX: number;
	startY: number;
	nearMouth: boolean;
	approachedZone: PetConcreteDropZone | null;
	teasedAfterLastApproach: boolean;
}

const DRAG_ACTIVATE_PX = 5;

export function PetInventoryTray({
	open,
	compact = false,
	trayRef,
	headTransformRef,
	stageHostRef,
	items,
	categories,
	activeCategory,
	onChangeCategory,
	stateVars,
	stateValues,
	equippedSlots,
	getModelBounds,
	onClose,
	onDragStateChange,
	onItemMove,
	onDropItem,
	onTeaseItem,
	onToggleEquipItem,
	onUnequipHead,
}: PetInventoryTrayProps) {
	const [brokenUrls, setBrokenUrls] = useState<Record<string, boolean>>({});
	const [activeDrag, setActiveDrag] = useState<PendingDragState | null>(null);
	const dragRef = useRef<PendingDragState | null>(null);

	const onDragStateChangeRef = useRef(onDragStateChange);
	onDragStateChangeRef.current = onDragStateChange;
	const onItemMoveRef = useRef(onItemMove);
	onItemMoveRef.current = onItemMove;
	const onDropItemRef = useRef(onDropItem);
	onDropItemRef.current = onDropItem;
	const onTeaseItemRef = useRef(onTeaseItem);
	onTeaseItemRef.current = onTeaseItem;
	const onToggleEquipItemRef = useRef(onToggleEquipItem);
	onToggleEquipItemRef.current = onToggleEquipItem;
	const getModelBoundsRef = useRef(getModelBounds);
	getModelBoundsRef.current = getModelBounds;

	const enabledItems = useMemo(
		() =>
			items
				.filter((item) => item.enabled)
				.sort((a, b) => a.inventoryOrder - b.inventoryOrder || a.id.localeCompare(b.id)),
		[items],
	);

	const visibleTabs = useMemo(
		() => resolveVisibleInventoryTabs(categories, enabledItems),
		[categories, enabledItems],
	);

	const activeCategoryIconMap = useMemo(() => {
		const m: Record<string, string> = { ...CATEGORY_FALLBACK_ICON };
		for (const tab of visibleTabs) {
			m[tab.key] = tab.icon;
		}
		return m;
	}, [visibleTabs]);

	const effectiveCategory = useMemo(
		() =>
			visibleTabs.some((tab) => tab.key === activeCategory)
				? activeCategory
				: (visibleTabs[0]?.key ?? "food"),
		[visibleTabs, activeCategory],
	);

	const categoryItems = useMemo(
		() => enabledItems.filter((item) => item.category === effectiveCategory),
		[enabledItems, effectiveCategory],
	);

	const categoryHudVar = useMemo(
		() => stateVars.find((sv) => sv.hud?.category === effectiveCategory) ?? null,
		[stateVars, effectiveCategory],
	);

	const markBrokenUrl = useCallback((url: string) => {
		setBrokenUrls((prev) => ({ ...prev, [url]: true }));
	}, []);

	const computePointerTarget = useCallback(
		(clientX: number, clientY: number, preferredZone?: PetDropZone) => {
			const head = headTransformRef.current;
			const hostRect = measureUntransformedClientRect(stageHostRef.current);
			const bounds = getModelBoundsRef.current();
			const vpW = typeof window !== "undefined" ? window.innerWidth : DEFAULT_PET_STAGE_VIEWPORT_W;
			const vpH = typeof window !== "undefined" ? window.innerHeight : DEFAULT_PET_STAGE_VIEWPORT_H;

			return computePetDropZones({
				clientX,
				clientY,
				head,
				hostRect: hostRect ? { left: hostRect.left, top: hostRect.top } : null,
				modelBounds: bounds,
				viewportWidth: vpW,
				viewportHeight: vpH,
				preferredZone,
			});
		},
		[headTransformRef, stageHostRef],
	);

	const abortDrag = useCallback(() => {
		const cur = dragRef.current;
		if (!cur) {
			return;
		}
		const wasActive = cur.dragActive;
		dragRef.current = null;
		setActiveDrag(null);
		if (wasActive) {
			onDragStateChangeRef.current(false);
		}
	}, []);

	useEffect(() => {
		if (!open) {
			abortDrag();
		}
	}, [open, abortDrag]);

	useEffect(() => {
		const handleBlur = () => abortDrag();
		window.addEventListener("blur", handleBlur);
		return () => {
			window.removeEventListener("blur", handleBlur);
			abortDrag();
		};
	}, [abortDrag]);

	function handleItemPointerDown(item: PetItemView, e: React.PointerEvent<HTMLButtonElement>) {
		if (e.button !== 0) {
			return;
		}
		e.preventDefault();
		e.stopPropagation();
		try {
			e.currentTarget.setPointerCapture(e.pointerId);
		} catch {
			// Ignore synthetic events without active pointer IDs.
		}
		dragRef.current = {
			item,
			pointerId: e.pointerId,
			startX: e.clientX,
			startY: e.clientY,
			clientX: e.clientX,
			clientY: e.clientY,
			dragActive: false,
			hitZone: null,
			nearMouth: false,
			approachedZone: null,
			teasedAfterLastApproach: false,
		};
	}

	function handleItemPointerMove(e: React.PointerEvent<HTMLButtonElement>) {
		const cur = dragRef.current;
		if (!cur || cur.pointerId !== e.pointerId || !cur.item.draggable) {
			return;
		}
		e.stopPropagation();

		let dragActive = cur.dragActive;
		if (!dragActive) {
			const moved = Math.hypot(e.clientX - cur.startX, e.clientY - cur.startY);
			if (moved < DRAG_ACTIVATE_PX) {
				return;
			}
			dragActive = true;
			onDragStateChangeRef.current(true);
		}

		const target = computePointerTarget(e.clientX, e.clientY, cur.item.preferredZone);
		const isFood = cur.item.category === "food";
		const nearMouth = target.mouth.hit;
		const effectiveZone: PetConcreteDropZone | null = target.matchedZone;
		const displayHitZone = resolveItemDisplayHitZone(cur.item.category, nearMouth, effectiveZone);

		const teaseMove = advanceItemDragTeaseState({
			itemCategory: cur.item.category,
			nearMouth,
			effectiveZone,
			farFromPreferred: target.farFromPreferred,
			approachedZone: cur.approachedZone,
			teasedAfterLastApproach: cur.teasedAfterLastApproach,
		});

		const next: PendingDragState = {
			...cur,
			clientX: e.clientX,
			clientY: e.clientY,
			dragActive: true,
			hitZone: displayHitZone,
			nearMouth,
			approachedZone: teaseMove.approachedZone,
			teasedAfterLastApproach: teaseMove.teasedAfterLastApproach,
		};
		dragRef.current = next;

		if (teaseMove.teaseZoneToEmit !== null) {
			const shouldAbort = onTeaseItemRef.current(cur.item, teaseMove.teaseZoneToEmit);
			if (shouldAbort) {
				try {
					if (e.currentTarget.hasPointerCapture(e.pointerId)) {
						e.currentTarget.releasePointerCapture(e.pointerId);
					}
				} catch {
					// Ignore capture release errors.
				}
				abortDrag();
				return;
			}
		}
		setActiveDrag(next);
		onItemMoveRef.current(target.normX, target.normY, isFood && nearMouth, displayHitZone);
	}

	function handleItemPointerUp(e: React.PointerEvent<HTMLButtonElement>) {
		const cur = dragRef.current;
		if (!cur || cur.pointerId !== e.pointerId) {
			return;
		}
		e.stopPropagation();
		try {
			if (e.currentTarget.hasPointerCapture(e.pointerId)) {
				e.currentTarget.releasePointerCapture(e.pointerId);
			}
		} catch {
			// Ignore capture release errors.
		}

		dragRef.current = null;
		setActiveDrag(null);

		if (!cur.dragActive) {
			if (cur.item.equippable || cur.item.category === "headwear") {
				onToggleEquipItemRef.current(cur.item);
			}
			return;
		}

		onDragStateChangeRef.current(false);
		const target = computePointerTarget(e.clientX, e.clientY, cur.item.preferredZone);
		const releaseAction = resolveItemReleaseAction({
			itemCategory: cur.item.category,
			dropZone: target.matchedZone,
			nearMouth: target.mouth.hit,
			approachedZone: cur.approachedZone,
			teasedAfterLastApproach: cur.teasedAfterLastApproach,
		});
		if (releaseAction.kind === "drop") {
			onDropItemRef.current(cur.item, releaseAction.zone);
		} else if (releaseAction.kind === "tease") {
			onTeaseItemRef.current(cur.item, releaseAction.zone);
		}
	}

	function handleItemPointerCancel(e: React.PointerEvent<HTMLButtonElement>) {
		const cur = dragRef.current;
		if (!cur || cur.pointerId !== e.pointerId) {
			return;
		}
		abortDrag();
	}

	if (!open) {
		return null;
	}

	const hintSpec = CATEGORY_HINT[effectiveCategory] ?? CATEGORY_HINT.custom;
	const hasWornHeadwear = Boolean(equippedSlots.head);

	return (
		<>
			<div
				ref={trayRef}
				data-testid="pet-inventory-tray"
				className={`pet-feeding-tray pet-bubble-pop pointer-events-auto relative w-full max-w-full text-[#3e291c] select-none ${
					compact ? "rounded-[18px] px-2 py-1.5" : "rounded-[22px] px-3 py-2"
				}`}
			>
				<div className={`flex items-center justify-between gap-1.5 ${compact ? "mb-1" : "mb-1.5"}`}>
					<div className="flex min-w-0 flex-wrap items-center gap-1">
						{visibleTabs.map((tab) => {
							const active = effectiveCategory === tab.key;
							return (
								<button
									key={tab.key}
									type="button"
									data-testid={`pet-inventory-tab-${tab.key}`}
									onClick={() => onChangeCategory(tab.key)}
									className={`inline-flex items-center gap-0.5 rounded-full border font-bold transition ${
										compact ? "px-1.5 py-0.5 text-[9.5px]" : "px-2 py-0.5 text-[10.5px]"
									} ${
										active
											? "border-[#5a3e2b] bg-[#f8d274] text-[#3e291c]"
											: "border-[#5a3e2b]/22 bg-[#fffdf8] text-[#7b5d47] hover:border-[#c98722] hover:text-[#3e291c]"
									}`}
								>
									<span aria-hidden="true">{tab.icon}</span>
									<span>{tab.label}</span>
								</button>
							);
						})}
					</div>
					<button
						type="button"
						aria-label="收起物品栏"
						onClick={onClose}
						className={`flex shrink-0 items-center justify-center rounded-full border border-[#5a3e2b]/30 bg-[#fff5e1] font-bold text-[#7b5d47] transition hover:bg-[#ffe8be] hover:text-[#3e291c] ${
							compact ? "h-4 w-4 text-[10px]" : "h-5 w-5 text-[12px]"
						}`}
					>
						×
					</button>
				</div>

				<div
					className={`flex flex-wrap items-center justify-between gap-1 font-bold ${
						compact ? "mb-1 text-[9.5px]" : "mb-1.5 text-[10.5px]"
					}`}
				>
					<span className="truncate text-[#7b5d47]">
						{compact ? hintSpec.compact : hintSpec.full}
					</span>
					<div className="flex shrink-0 items-center gap-1">
						<InventoryCategoryHudPill
							hudVar={categoryHudVar}
							stateValues={stateValues}
							compact={compact}
						/>
						{effectiveCategory === "headwear" && hasWornHeadwear && (
							<button
								type="button"
								onClick={onUnequipHead}
								className="rounded-full border border-[#5a3e2b]/30 bg-[#fff6e2] px-2 py-0.5 text-[9.5px] font-bold text-[#7b5d47] transition hover:bg-[#ffe8be] hover:text-[#3e291c]"
							>
								卸下头饰
							</button>
						)}
					</div>
				</div>

				{categoryItems.length === 0 ? (
					<div className="rounded-xl border border-dashed border-[#5a3e2b]/25 bg-[#fffdf8]/70 px-3 py-3 text-center text-[10.5px] font-medium text-[#7b5d47]">
						该分类暂无启用物品
					</div>
				) : (
					<div
						className={`pet-cream-scroll grid max-h-[156px] overflow-y-auto pr-0.5 ${
							compact ? "grid-cols-4 gap-1" : "grid-cols-5 gap-1.5"
						}`}
					>
						{categoryItems.map((item, idx) => (
							<InventoryItemChip
								key={item.id}
								item={item}
								index={idx}
								compact={compact}
								brokenUrls={brokenUrls}
								onMarkBrokenUrl={markBrokenUrl}
								categoryIconMap={activeCategoryIconMap}
								equippedSlots={equippedSlots}
								isBeingDragged={Boolean(activeDrag?.dragActive && activeDrag.item.id === item.id)}
								onPointerDown={handleItemPointerDown}
								onPointerMove={handleItemPointerMove}
								onPointerUp={handleItemPointerUp}
								onPointerCancel={handleItemPointerCancel}
							/>
						))}
					</div>
				)}
			</div>

			<InventoryDragFollower
				activeDrag={activeDrag}
				brokenUrls={brokenUrls}
				categoryIconMap={activeCategoryIconMap}
				compact={compact}
			/>
		</>
	);
}
