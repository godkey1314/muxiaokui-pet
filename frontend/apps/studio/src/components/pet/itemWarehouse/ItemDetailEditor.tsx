import {
	DEFAULT_PET_ITEM_ANCHOR,
	PET_ANIMATION_FPS_MAX,
	PET_ANIMATION_FPS_MIN,
	PET_ASSET_OFFSET_MAX,
	PET_ASSET_OFFSET_MIN,
	PET_ASSET_ROTATION_MAX,
	PET_ASSET_ROTATION_MIN,
	PET_ASSET_SCALE_MAX,
	PET_ASSET_SCALE_MIN,
	type PetDropZone,
	type PetEquipSlot,
	type PetItemAnchor,
	type PetItemCategory,
	type PetItemCategorySpec,
	type PetItemView,
} from "@muxiaokui/shared";
import { useRef } from "react";
import { formatFileSize } from "../../../utils/format";
import { ZineButton, ZineStamp, ZineTicket } from "../../ZineUI";
import { AssetFramesStrip } from "../AssetFramesInspector";
import { NumericDraftInput } from "../RuleTriggerForm";
import {
	ITEM_EQUIP_SLOT_OPTIONS,
	ITEM_ZONE_OPTIONS,
	type ItemEditDraft,
	totalItemBytes,
} from "./itemWarehouseHelpers";

export interface ItemDetailEditorProps {
	selected: PetItemView;
	effectiveCategories: readonly PetItemCategorySpec[];
	draft: ItemEditDraft;
	previewItemId: string | null;
	isDirty: boolean;
	anyBusy: boolean;
	saving: boolean;
	replacingFrames: boolean;
	onPatchDraft: (patch: Partial<ItemEditDraft>) => void;
	onEquippableEnabledChange: (next: boolean) => void;
	onAnchorPatch: (patch: Partial<PetItemAnchor>) => void;
	onToggleWearPreview: () => void;
	onReplaceFrames: (files: FileList | null) => void;
	onSave: () => void;
	onFeedback: (fb: { ok: boolean; text: string }) => void;
}

export function ItemDetailEditor({
	selected,
	effectiveCategories,
	draft,
	previewItemId,
	isDirty,
	anyBusy,
	saving,
	replacingFrames,
	onPatchDraft,
	onEquippableEnabledChange,
	onAnchorPatch,
	onToggleWearPreview,
	onReplaceFrames,
	onSave,
	onFeedback,
}: ItemDetailEditorProps) {
	const replaceFramesInputRef = useRef<HTMLInputElement | null>(null);

	return (
		<div className="zine-clean-paper space-y-3 p-3.5 lg:min-h-0 lg:flex-1 lg:overflow-y-auto">
			<div className="zine-dashed-bottom flex flex-wrap items-center justify-between gap-2 pb-2.5">
				<div className="min-w-0 flex-1">
					<div className="flex flex-wrap items-center gap-1.5">
						<span className="truncate text-sm font-extrabold">{selected.name}</span>
						<ZineTicket label={selected.id} />
						{selected.builtin && <ZineStamp label="内置" tone="info" />}
					</div>
					<div className="text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
						{selected.frameCount} 张图 · {formatFileSize(totalItemBytes(selected))} ·
						内置与自定义物品均支持直接替换图片帧
					</div>
				</div>
				<div className="flex shrink-0 items-center gap-1.5">
					<input
						ref={replaceFramesInputRef}
						type="file"
						multiple
						accept=".png,.webp,.gif,image/png,image/webp,image/gif"
						disabled={anyBusy}
						onChange={(e) => {
							onReplaceFrames(e.target.files);
							e.target.value = "";
						}}
						className="hidden"
						aria-label="替换物品图片帧"
					/>
					<ZineButton
						variant="default"
						size="sm"
						disabled={anyBusy}
						onClick={() => replaceFramesInputRef.current?.click()}
					>
						{replacingFrames ? "替换中..." : "替换图片帧"}
					</ZineButton>
					<ZineButton variant="primary" size="sm" disabled={anyBusy || !isDirty} onClick={onSave}>
						{saving ? "保存中..." : isDirty ? "保存设置" : "已保存"}
					</ZineButton>
				</div>
			</div>

			<AssetFramesStrip
				assetId={selected.id}
				assetName={selected.name}
				frames={selected.frames}
				specKind={draft.category}
				onFeedback={onFeedback}
			/>

			<div className="grid gap-2 sm:grid-cols-2">
				<label className="space-y-1">
					<span className="block text-[11px] font-bold">物品名称</span>
					<input
						type="text"
						value={draft.name}
						onChange={(e) => onPatchDraft({ name: e.target.value })}
						className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1 text-xs focus:outline-none"
					/>
				</label>
				<label className="space-y-1">
					<span className="block text-[11px] font-bold">物品分类</span>
					<select
						value={draft.category}
						onChange={(e) => onPatchDraft({ category: e.target.value as PetItemCategory })}
						className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1 text-xs focus:outline-none"
					>
						{effectiveCategories.map((opt) => (
							<option key={opt.id} value={opt.id}>
								{opt.icon} {opt.label}
							</option>
						))}
					</select>
				</label>
			</div>

			<div className="grid gap-2 sm:grid-cols-2">
				<label className="space-y-1">
					<span className="block text-[11px] font-bold">拖拽偏好区域</span>
					<select
						value={draft.preferredZone}
						onChange={(e) => onPatchDraft({ preferredZone: e.target.value as PetDropZone })}
						className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1 text-xs focus:outline-none"
					>
						{ITEM_ZONE_OPTIONS.map((z) => (
							<option key={z.value} value={z.value}>
								{z.label}
							</option>
						))}
					</select>
				</label>
				<label className="space-y-1">
					<span className="block text-[11px] font-bold">备注说明</span>
					<input
						type="text"
						value={draft.description}
						onChange={(e) => onPatchDraft({ description: e.target.value })}
						className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1 text-xs focus:outline-none"
					/>
				</label>
			</div>

			<div className="grid gap-2 sm:grid-cols-2">
				<div className="space-y-1">
					<label htmlFor="edit-item-order" className="block text-[11px] font-bold">
						物品栏排序（越小越靠前）
					</label>
					<NumericDraftInput
						id="edit-item-order"
						syncKey={`${selected.id}:order`}
						value={draft.inventoryOrder}
						min={0}
						max={9999}
						allowZero
						onCommit={(inventoryOrder) => onPatchDraft({ inventoryOrder })}
					/>
				</div>
				<div className="space-y-1">
					<label htmlFor="edit-item-fps" className="block text-[11px] font-bold">
						多帧帧率（FPS）
					</label>
					<NumericDraftInput
						id="edit-item-fps"
						syncKey={`${selected.id}:fps`}
						value={draft.fps}
						min={PET_ANIMATION_FPS_MIN}
						max={PET_ANIMATION_FPS_MAX}
						integer={false}
						decimals={1}
						onCommit={(fps) => onPatchDraft({ fps })}
					/>
				</div>
			</div>

			<div className="flex flex-wrap items-center gap-4 text-[11px]">
				<label className="inline-flex cursor-pointer items-center gap-1.5 font-bold">
					<input
						type="checkbox"
						checked={draft.enabled}
						onChange={(e) => onPatchDraft({ enabled: e.target.checked })}
					/>
					<span>在物品栏启用</span>
				</label>
				<label className="inline-flex cursor-pointer items-center gap-1.5 font-bold">
					<input
						type="checkbox"
						checked={draft.draggable}
						onChange={(e) => onPatchDraft({ draggable: e.target.checked })}
					/>
					<span>允许拖到角色身上</span>
				</label>
				<label className="inline-flex cursor-pointer items-center gap-1.5 font-bold">
					<input
						type="checkbox"
						checked={draft.equippableEnabled}
						onChange={(e) => onEquippableEnabledChange(e.target.checked)}
					/>
					<span>支持穿戴（如帽子/头饰）</span>
				</label>
			</div>

			{draft.equippableEnabled && (
				<div className="zine-dashed-top space-y-2.5 pt-2.5">
					<div className="flex flex-wrap items-center justify-between gap-2">
						<span className="font-extrabold">穿戴部位与贴合位置（拖动实时预览）</span>
						<div className="flex items-center gap-1.5">
							<button
								type="button"
								onClick={() => onAnchorPatch({ ...DEFAULT_PET_ITEM_ANCHOR })}
								className="rounded border border-current/20 px-2 py-0.5 text-[10px] font-bold opacity-80 hover:opacity-100"
							>
								恢复默认位置
							</button>
							<ZineButton
								variant={previewItemId === selected.id ? "primary" : "default"}
								size="sm"
								onClick={onToggleWearPreview}
							>
								{previewItemId === selected.id ? "停止试戴" : "左侧舞台试戴"}
							</ZineButton>
						</div>
					</div>

					<label className="block space-y-1">
						<span className="block text-[11px] font-bold">穿戴部位</span>
						<select
							value={draft.equipSlot}
							onChange={(e) => onPatchDraft({ equipSlot: e.target.value as PetEquipSlot })}
							className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1 text-xs focus:outline-none"
						>
							{ITEM_EQUIP_SLOT_OPTIONS.map((slot) => (
								<option key={slot.value} value={slot.value}>
									{slot.label}
								</option>
							))}
						</select>
					</label>

					<div className="grid gap-2 sm:grid-cols-2">
						<label className="space-y-1">
							<div className="flex justify-between font-mono text-[11px]">
								<span>左右位置</span>
								<span>{Math.round(draft.anchor.offsetX * 100)}%</span>
							</div>
							<input
								type="range"
								min={PET_ASSET_OFFSET_MIN}
								max={PET_ASSET_OFFSET_MAX}
								step={0.02}
								value={draft.anchor.offsetX}
								onChange={(e) => onAnchorPatch({ offsetX: Number(e.target.value) })}
								className="w-full accent-amber-500"
							/>
						</label>
						<label className="space-y-1">
							<div className="flex justify-between font-mono text-[11px]">
								<span>上下位置</span>
								<span>{Math.round(draft.anchor.offsetY * 100)}%</span>
							</div>
							<input
								type="range"
								min={PET_ASSET_OFFSET_MIN}
								max={PET_ASSET_OFFSET_MAX}
								step={0.02}
								value={draft.anchor.offsetY}
								onChange={(e) => onAnchorPatch({ offsetY: Number(e.target.value) })}
								className="w-full accent-amber-500"
							/>
						</label>
						<label className="space-y-1">
							<div className="flex justify-between font-mono text-[11px]">
								<span>大小缩放</span>
								<span>{draft.anchor.scale.toFixed(2)}x</span>
							</div>
							<input
								type="range"
								min={PET_ASSET_SCALE_MIN}
								max={PET_ASSET_SCALE_MAX}
								step={0.05}
								value={draft.anchor.scale}
								onChange={(e) => onAnchorPatch({ scale: Number(e.target.value) })}
								className="w-full accent-amber-500"
							/>
						</label>
						<label className="space-y-1">
							<div className="flex justify-between font-mono text-[11px]">
								<span>倾斜角度</span>
								<span>{Math.round(draft.anchor.rotation)}°</span>
							</div>
							<input
								type="range"
								min={PET_ASSET_ROTATION_MIN}
								max={PET_ASSET_ROTATION_MAX}
								step={1}
								value={draft.anchor.rotation}
								onChange={(e) => onAnchorPatch({ rotation: Number(e.target.value) })}
								className="w-full accent-amber-500"
							/>
						</label>
					</div>
				</div>
			)}
		</div>
	);
}
