import {
	DEFAULT_PET_ITEM_ANCHOR,
	PET_ANIMATION_FPS_MAX,
	PET_ANIMATION_FPS_MIN,
	type PetDropZone,
	type PetEquipSlot,
	type PetItemCategory,
	type PetItemCategorySpec,
	type PetItemEquippable,
	type PetItemView,
	type StudioApiClient,
} from "@muxiaokui/shared";
import { useEffect, useRef, useState } from "react";
import { ZineButton, ZineTicket } from "../../ZineUI";
import {
	AssetSpecGuideCard,
	LocalUploadPreviewStrip,
	getRecommendedAssetPx,
} from "../AssetFramesInspector";
import { NumericDraftInput } from "../RuleTriggerForm";
import {
	ITEM_EQUIP_SLOT_OPTIONS,
	ITEM_MAX_FRAMES,
	ITEM_ZONE_OPTIONS,
	defaultZoneForCategory,
	validateItemImageFiles,
} from "./itemWarehouseHelpers";

export interface ItemCreateFormProps {
	api: StudioApiClient;
	effectiveCategories: readonly PetItemCategorySpec[];
	categoryLabelMap: Readonly<Record<string, string>>;
	anyBusy: boolean;
	uploading: boolean;
	hasSelected: boolean;
	beginWrite: () => AbortController | null;
	finishWrite: (ctrl: AbortController) => void;
	onUploadingChange: (busy: boolean) => void;
	onCreated: (created: PetItemView) => void;
	onCancel: () => void;
	onFeedback: (fb: { ok: boolean; text: string }) => void;
}

export function ItemCreateForm({
	api,
	effectiveCategories,
	categoryLabelMap,
	anyBusy,
	uploading,
	hasSelected,
	beginWrite,
	finishWrite,
	onUploadingChange,
	onCreated,
	onCancel,
	onFeedback,
}: ItemCreateFormProps) {
	const [uploadFiles, setUploadFiles] = useState<File[]>([]);
	const [uploadName, setUploadName] = useState("");
	const [uploadDesc, setUploadDesc] = useState("");
	const [uploadCategory, setUploadCategory] = useState<PetItemCategory>("food");
	const [uploadDraggable, setUploadDraggable] = useState(true);
	const [uploadZone, setUploadZone] = useState<PetDropZone>("mouth");
	const [uploadOrder, setUploadOrder] = useState(100);
	const [uploadEquippable, setUploadEquippable] = useState(false);
	const [uploadEquipSlot, setUploadEquipSlot] = useState<PetEquipSlot>("head");
	const [uploadFps, setUploadFps] = useState(8);
	const [dragOver, setDragOver] = useState(false);
	const fileInputRef = useRef<HTMLInputElement | null>(null);

	useEffect(() => {
		if (!effectiveCategories.some((c) => c.id === uploadCategory)) {
			setUploadCategory("toy");
		}
	}, [effectiveCategories, uploadCategory]);

	function handleSelectUploadFiles(fileList: FileList | null) {
		const count = fileList?.length ?? 0;
		const validated = validateItemImageFiles(
			fileList,
			`单个物品最多上传 ${ITEM_MAX_FRAMES} 张图片，当前选择了 ${count} 张`,
		);
		if (!validated) return;
		if ("error" in validated) {
			onFeedback({ ok: false, text: validated.error });
			return;
		}
		setUploadFiles(validated.files);
	}

	async function handleCreateItem(e: React.FormEvent<HTMLFormElement>) {
		e.preventDefault();
		if (anyBusy) return;
		if (uploadFiles.length === 0) {
			onFeedback({ ok: false, text: "请先选择 1~32 张透明 PNG / WebP / GIF 物品图片" });
			return;
		}
		const ctrl = beginWrite();
		if (!ctrl) return;
		onUploadingChange(true);
		try {
			const equippable: PetItemEquippable | undefined = uploadEquippable
				? { slot: uploadEquipSlot, anchor: { ...DEFAULT_PET_ITEM_ANCHOR } }
				: undefined;
			const created = await api.createStudioPetItem(
				uploadFiles,
				{
					name: uploadName.trim() || undefined,
					description: uploadDesc.trim() || undefined,
					category: uploadCategory,
					draggable: uploadDraggable,
					preferredZone: uploadZone,
					inventoryOrder: Math.round(uploadOrder),
					equippable,
					enabled: true,
					fps: Math.max(PET_ANIMATION_FPS_MIN, Math.min(PET_ANIMATION_FPS_MAX, uploadFps)),
				},
				ctrl.signal,
			);
			if (ctrl.signal.aborted) return;
			setUploadFiles([]);
			setUploadName("");
			setUploadDesc("");
			onCreated(created);
			onFeedback({
				ok: true,
				text: `已添加${categoryLabelMap[created.category] ?? created.category}「${created.name}」（共 ${created.frameCount} 帧）`,
			});
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") return;
			onFeedback({
				ok: false,
				text: err instanceof Error ? err.message : "上传物品素材失败",
			});
		} finally {
			finishWrite(ctrl);
			onUploadingChange(false);
		}
	}

	return (
		<form
			onSubmit={handleCreateItem}
			className="zine-clean-paper space-y-3 p-3.5 lg:min-h-0 lg:flex-1 lg:overflow-y-auto"
		>
			<div className="zine-dashed-bottom flex items-center justify-between gap-2 pb-2">
				<div>
					<div className="text-sm font-extrabold">新增桌宠物品（1~32 张图）</div>
					<div className="text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
						上传后自动出现在桌宠物品栏对应分页中，支持单图或序列帧
					</div>
				</div>
				<ZineTicket label="PNG / WebP / GIF" />
			</div>

			<input
				ref={fileInputRef}
				name="petItemFrames"
				type="file"
				multiple
				accept=".png,.webp,.gif,image/png,image/webp,image/gif"
				disabled={anyBusy}
				onChange={(e) => {
					handleSelectUploadFiles(e.target.files);
					e.target.value = "";
				}}
				className="hidden"
				aria-label="选择物品图片"
			/>

			<AssetSpecGuideCard kind={uploadCategory} />

			<section
				aria-label="物品图片拖拽上传区"
				onDragOver={(e) => {
					if (anyBusy) return;
					e.preventDefault();
					setDragOver(true);
				}}
				onDragLeave={() => setDragOver(false)}
				onDrop={(e) => {
					e.preventDefault();
					setDragOver(false);
					handleSelectUploadFiles(e.dataTransfer.files);
				}}
				className={`rounded-xl border border-dashed px-3 py-4 text-center transition ${
					dragOver ? "border-amber-400 bg-amber-400/15" : "border-current/25"
				}`}
			>
				<p className="text-[11px] font-bold">
					{uploadFiles.length > 0
						? `已选 ${uploadFiles.length} 张图（已按文件名排序）`
						: "拖入透明背景 PNG / WebP / GIF（单张或序列帧）"}
				</p>
				<LocalUploadPreviewStrip
					files={uploadFiles}
					recommendedPx={getRecommendedAssetPx(uploadCategory)}
				/>
				<div className="mt-2 flex flex-wrap justify-center gap-2">
					<ZineButton
						variant="default"
						size="sm"
						disabled={anyBusy}
						onClick={() => fileInputRef.current?.click()}
					>
						{uploadFiles.length > 0 ? "重新选择图片" : "选择图片"}
					</ZineButton>
					{uploadFiles.length > 0 && (
						<ZineButton
							variant="default"
							size="sm"
							disabled={anyBusy}
							onClick={() => setUploadFiles([])}
						>
							清空已选
						</ZineButton>
					)}
				</div>
			</section>

			<div className="grid gap-2 sm:grid-cols-2">
				<label className="space-y-1">
					<span className="block text-[11px] font-bold">物品名称</span>
					<input
						type="text"
						value={uploadName}
						disabled={anyBusy}
						onChange={(e) => setUploadName(e.target.value)}
						placeholder="如 草莓蛋糕 / 贝雷帽 / 纸飞机"
						className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1.5 text-xs focus:outline-none"
					/>
				</label>
				<label className="space-y-1">
					<span className="block text-[11px] font-bold">物品分类</span>
					<select
						value={uploadCategory}
						disabled={anyBusy}
						onChange={(e) => {
							const nextCat = e.target.value as PetItemCategory;
							setUploadCategory(nextCat);
							setUploadZone(defaultZoneForCategory(nextCat));
							setUploadEquippable(nextCat === "headwear");
						}}
						className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1.5 text-xs focus:outline-none"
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
						value={uploadZone}
						disabled={anyBusy}
						onChange={(e) => setUploadZone(e.target.value as PetDropZone)}
						className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1.5 text-xs focus:outline-none"
					>
						{ITEM_ZONE_OPTIONS.map((z) => (
							<option key={z.value} value={z.value}>
								{z.label}
							</option>
						))}
					</select>
				</label>
				<label className="space-y-1">
					<span className="block text-[11px] font-bold">备注说明（可选）</span>
					<input
						type="text"
						value={uploadDesc}
						disabled={anyBusy}
						onChange={(e) => setUploadDesc(e.target.value)}
						placeholder="描述物品用途或画稿备注"
						className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1.5 text-xs focus:outline-none"
					/>
				</label>
			</div>

			<div className="grid gap-2 sm:grid-cols-3">
				<div className="space-y-1">
					<label htmlFor="upload-item-order" className="block text-[11px] font-bold">
						物品栏排序（越小越靠前）
					</label>
					<NumericDraftInput
						id="upload-item-order"
						syncKey="upload:item:order"
						value={uploadOrder}
						min={0}
						max={9999}
						allowZero
						onCommit={setUploadOrder}
					/>
				</div>
				<div className="space-y-1">
					<label htmlFor="upload-item-fps" className="block text-[11px] font-bold">
						多帧帧率（FPS）
					</label>
					<NumericDraftInput
						id="upload-item-fps"
						syncKey="upload:item:fps"
						value={uploadFps}
						min={PET_ANIMATION_FPS_MIN}
						max={PET_ANIMATION_FPS_MAX}
						integer={false}
						decimals={1}
						onCommit={setUploadFps}
					/>
				</div>
				{uploadEquippable && (
					<label className="space-y-1">
						<span className="block text-[11px] font-bold">穿戴部位</span>
						<select
							value={uploadEquipSlot}
							onChange={(e) => setUploadEquipSlot(e.target.value as PetEquipSlot)}
							className="w-full rounded-lg border border-current/20 bg-transparent px-2 py-1 text-xs focus:outline-none"
						>
							{ITEM_EQUIP_SLOT_OPTIONS.map((slot) => (
								<option key={slot.value} value={slot.value}>
									{slot.label}
								</option>
							))}
						</select>
					</label>
				)}
			</div>

			<div className="flex flex-wrap items-center justify-between gap-2 pt-1">
				<div className="flex flex-wrap items-center gap-3 text-[11px]">
					<label className="inline-flex items-center gap-1.5 font-semibold">
						<input
							type="checkbox"
							checked={uploadDraggable}
							onChange={(e) => setUploadDraggable(e.target.checked)}
						/>
						<span>允许拖到角色身上</span>
					</label>
					<label className="inline-flex items-center gap-1.5 font-semibold">
						<input
							type="checkbox"
							checked={uploadEquippable}
							onChange={(e) => setUploadEquippable(e.target.checked)}
						/>
						<span>支持穿戴到身上</span>
					</label>
				</div>
				<div className="flex items-center gap-1.5">
					{hasSelected && (
						<ZineButton variant="default" size="sm" disabled={anyBusy} onClick={onCancel}>
							取消
						</ZineButton>
					)}
					<ZineButton
						variant="primary"
						size="sm"
						type="submit"
						disabled={anyBusy || uploadFiles.length === 0}
					>
						{uploading ? "上传中..." : "确认新增物品"}
					</ZineButton>
				</div>
			</div>
		</form>
	);
}
