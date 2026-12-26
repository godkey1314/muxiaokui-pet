import {
	DEFAULT_BUILTIN_ITEM_CATEGORIES,
	type PetConcreteDropZone,
	type PetEquippedSlotMap,
	type PetItemCategory,
	type PetItemCategorySpec,
	type PetItemView,
	type PetStateVarSpec,
	type PetStateVarValue,
	getPetItemPrimaryImageUrl,
} from "@muxiaokui/shared";
import { createPortal } from "react-dom";

export const CATEGORY_FALLBACK_ICON: Record<string, string> = {
	headwear: "🎀",
	food: "🍙",
	toy: "🪁",
	custom: "✨",
};

export const CATEGORY_HINT: Record<string, { compact: string; full: string }> = {
	headwear: { compact: "点选或拖到头顶", full: "点选穿戴，或拖到头顶触发彩蛋" },
	food: { compact: "拖食物到嘴边", full: "按住食物拖到嘴边投喂" },
	toy: { compact: "拖到身上或晃逗开玩", full: "拖玩具到桌宠身上开玩，风筝也可晃逗追跑" },
	custom: { compact: "拖拽到角色互动", full: "把物品拖到角色身上触发互动" },
};

export interface InventoryCategoryTab {
	key: PetItemCategory;
	label: string;
	icon: string;
}

export function resolveVisibleInventoryTabs(
	categories: readonly PetItemCategorySpec[] | undefined,
	enabledItems: readonly PetItemView[],
): InventoryCategoryTab[] {
	const base = categories && categories.length > 0 ? categories : DEFAULT_BUILTIN_ITEM_CATEGORIES;
	const seen = new Set<string>();
	const tabs: InventoryCategoryTab[] = [];
	for (const c of base) {
		if (seen.has(c.id)) {
			continue;
		}
		seen.add(c.id);
		tabs.push({ key: c.id, label: c.label, icon: c.icon || "✨" });
	}
	for (const item of enabledItems) {
		if (!seen.has(item.category)) {
			seen.add(item.category);
			tabs.push({
				key: item.category,
				label: item.category === "custom" ? "更多" : item.category,
				icon: CATEGORY_FALLBACK_ICON[item.category] ?? "✨",
			});
		}
	}
	return tabs;
}

export function formatInventoryZoneHint(
	item: PetItemView,
	zone: PetConcreteDropZone | null,
): string | null {
	if (zone === null) {
		return null;
	}
	if (zone === "mouth" && item.category === "food") {
		return "张大嘴啦～松手投喂";
	}
	if (zone === "head" && (item.category === "headwear" || item.equippable?.slot === "head")) {
		return "松手戴到头顶～";
	}
	if (zone === "body" && item.category === "toy") {
		return "松手开玩～拉走也可晃逗";
	}
	switch (zone) {
		case "head":
			return "松手放到头顶";
		case "mouth":
			return "松手递到嘴边";
		case "body":
			return "松手互动～";
	}
}

export function InventoryCategoryHudPill({
	hudVar,
	stateValues,
	compact,
}: {
	hudVar: PetStateVarSpec | null;
	stateValues: Readonly<Record<string, PetStateVarValue>>;
	compact: boolean;
}) {
	if (!hudVar?.hud) {
		return null;
	}
	const hud = hudVar.hud;
	const rawVal = stateValues[hudVar.key];
	const numVal = typeof rawVal === "number" && Number.isFinite(rawVal) ? Math.max(0, rawVal) : 0;
	const maxVal =
		hudVar.max != null && Number.isFinite(hudVar.max) && hudVar.max >= 1
			? Math.floor(hudVar.max)
			: 3;
	const isFull = hud.fullFlagKey ? Boolean(stateValues[hud.fullFlagKey]) : numVal >= maxVal;
	const filled = isFull ? maxVal : Math.min(maxVal, Math.floor(numVal));

	return (
		<span
			aria-label={`${hudVar.label} ${filled}/${maxVal}`}
			className={`inline-flex shrink-0 items-center gap-0.5 rounded-full border border-[#5a3e2b]/25 bg-[#fff6e2] font-bold text-[#5a3e2b] ${
				compact ? "px-1.5 py-0 text-[9px]" : "px-2 py-0.5 text-[10px]"
			}`}
		>
			{maxVal <= 6 ? (
				Array.from({ length: maxVal }, (_, idx) => idx + 1).map((slotNum) => (
					<span
						key={`${hudVar.key}-pip-${slotNum}`}
						className={slotNum <= filled ? "opacity-100" : "opacity-30 grayscale"}
					>
						{hud.icon}
					</span>
				))
			) : (
				<span>
					{hud.icon} {filled}/{maxVal}
				</span>
			)}
		</span>
	);
}

export interface InventoryDragVisualState {
	item: PetItemView;
	clientX: number;
	clientY: number;
	dragActive: boolean;
	hitZone: PetConcreteDropZone | null;
}

export function InventoryDragFollower({
	activeDrag,
	brokenUrls,
	categoryIconMap,
	compact,
}: {
	activeDrag: InventoryDragVisualState | null;
	brokenUrls: Readonly<Record<string, boolean>>;
	categoryIconMap: Readonly<Record<string, string>>;
	compact: boolean;
}) {
	if (!activeDrag?.dragActive) {
		return null;
	}
	const dragImgUrl = getPetItemPrimaryImageUrl(activeDrag.item);
	const dragHint = formatInventoryZoneHint(activeDrag.item, activeDrag.hitZone);

	const followerNode = (
		<div
			aria-hidden="true"
			data-testid="pet-item-drag-follower"
			style={{
				transform: `translate3d(${activeDrag.clientX.toFixed(1)}px, ${activeDrag.clientY.toFixed(1)}px, 0) translate(-50%, -50%)`,
			}}
			className="pointer-events-none fixed top-0 left-0 z-[80] flex flex-col items-center"
		>
			{dragHint && (
				<span className="pet-status-pill absolute bottom-full mb-1.5 whitespace-nowrap rounded-full px-2 py-0.5 text-[10px] font-bold text-[#b83226]">
					{dragHint}
				</span>
			)}
			<div
				className={`flex items-center justify-center rounded-full border-2 border-[#5a3e2b] bg-[#fffbf2]/95 shadow-[0_6px_18px_rgba(52,34,22,0.34)] transition-transform duration-100 ${
					compact ? "h-11 w-11" : "h-14 w-14"
				} ${activeDrag.hitZone !== null ? "scale-115 -rotate-6 ring-4 ring-[#e9a93b]/55" : "-rotate-12"}`}
			>
				{dragImgUrl && !brokenUrls[dragImgUrl] ? (
					<img
						src={dragImgUrl}
						alt=""
						draggable={false}
						className={`select-none object-contain ${compact ? "h-8 w-8" : "h-10 w-10"}`}
					/>
				) : (
					<span className={compact ? "text-xl" : "text-2xl"}>
						{categoryIconMap[activeDrag.item.category] ?? "✨"}
					</span>
				)}
			</div>
		</div>
	);

	return typeof document !== "undefined" ? createPortal(followerNode, document.body) : followerNode;
}

export function InventoryItemChip({
	item,
	index,
	compact,
	brokenUrls,
	onMarkBrokenUrl,
	categoryIconMap,
	equippedSlots,
	isBeingDragged,
	onPointerDown,
	onPointerMove,
	onPointerUp,
	onPointerCancel,
}: {
	item: PetItemView;
	index: number;
	compact: boolean;
	brokenUrls: Readonly<Record<string, boolean>>;
	onMarkBrokenUrl: (url: string) => void;
	categoryIconMap: Readonly<Record<string, string>>;
	equippedSlots: Readonly<PetEquippedSlotMap>;
	isBeingDragged: boolean;
	onPointerDown: (item: PetItemView, e: React.PointerEvent<HTMLButtonElement>) => void;
	onPointerMove: (e: React.PointerEvent<HTMLButtonElement>) => void;
	onPointerUp: (e: React.PointerEvent<HTMLButtonElement>) => void;
	onPointerCancel: (e: React.PointerEvent<HTMLButtonElement>) => void;
}) {
	const rawImgUrl = getPetItemPrimaryImageUrl(item);
	const imgUrl = rawImgUrl && !brokenUrls[rawImgUrl] ? rawImgUrl : null;
	const slot = item.equippable?.slot ?? (item.category === "headwear" ? "head" : null);
	const isWorn = Boolean(slot && equippedSlots[slot]?.itemId === item.id);
	const titleText = item.equippable
		? `点击穿戴/卸下「${item.name}」，或按住拖到角色头顶`
		: `按住拖拽「${item.name}」到角色身上互动`;

	return (
		<button
			type="button"
			data-testid={`pet-item-${item.id}`}
			title={titleText}
			onPointerDown={(e) => onPointerDown(item, e)}
			onPointerMove={onPointerMove}
			onPointerUp={onPointerUp}
			onPointerCancel={onPointerCancel}
			onLostPointerCapture={onPointerCancel}
			style={{
				touchAction: "none",
				animationDelay: `${(index % 5) * 0.24}s`,
			}}
			className={`pet-snack-chip group relative flex min-w-0 flex-col items-center transition hover:-translate-y-0.5 ${
				item.draggable ? "cursor-grab active:cursor-grabbing" : "cursor-pointer"
			} ${
				compact
					? "gap-0.5 rounded-xl border-[1.4px] px-0.5 py-1"
					: "gap-0.5 rounded-2xl border-[1.8px] px-1 py-1.5"
			} ${
				isWorn
					? "border-[#c98722] bg-[#fff0c4] ring-1 ring-[#e9a93b]"
					: "border-[#5a3e2b]/40 bg-[#fffdf8] hover:border-[#d94b3e] hover:bg-[#fff6e0]"
			} ${isBeingDragged ? "scale-95 opacity-45" : ""}`}
		>
			{isWorn && (
				<span
					aria-label="佩戴中"
					className="absolute top-0.5 right-0.5 h-2 w-2 rounded-full bg-[#3e9e7a]"
				/>
			)}
			<span
				className={`pet-snack-sway flex items-center justify-center ${
					compact ? "h-6 w-6" : "h-8 w-8"
				}`}
			>
				{imgUrl ? (
					<img
						src={imgUrl}
						alt={item.name}
						draggable={false}
						onError={() => onMarkBrokenUrl(imgUrl)}
						className={`select-none object-contain ${compact ? "h-6 w-6" : "h-8 w-8"}`}
					/>
				) : (
					<span className={compact ? "text-base" : "text-xl"}>
						{categoryIconMap[item.category] ?? "✨"}
					</span>
				)}
			</span>
			<span
				className={`max-w-full truncate font-bold text-[#5a3e2b] ${
					compact ? "text-[9px] leading-tight" : "text-[10px]"
				}`}
			>
				{item.name}
			</span>
		</button>
	);
}
