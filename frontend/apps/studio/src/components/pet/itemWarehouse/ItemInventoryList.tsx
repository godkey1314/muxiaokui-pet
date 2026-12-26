import { type PetItemView, getPetItemPrimaryImageUrl } from "@muxiaokui/shared";
import { formatFileSize } from "../../../utils/format";
import { ZineButton, ZineStamp, ZineTicket } from "../../ZineUI";
import { ITEM_THUMB_CHECKERBOARD_STYLE, totalItemBytes } from "./itemWarehouseHelpers";

export interface ItemInventoryListProps {
	items: readonly PetItemView[];
	selectedId: string | null;
	uploadOpen: boolean;
	previewItemId: string | null;
	categoryLabelMap: Readonly<Record<string, string>>;
	confirmDeleteId: string | null;
	deletingId: string | null;
	anyBusy: boolean;
	onSelect: (id: string) => void;
	onToggleWearPreview: (item: PetItemView, isPinned: boolean) => void;
	onQuickToggleEnabled: (item: PetItemView) => void;
	onRequestDelete: (id: string) => void;
	onConfirmDelete: (item: PetItemView) => void;
	onCancelDelete: () => void;
}

export function ItemInventoryList({
	items,
	selectedId,
	uploadOpen,
	previewItemId,
	categoryLabelMap,
	confirmDeleteId,
	deletingId,
	anyBusy,
	onSelect,
	onToggleWearPreview,
	onQuickToggleEnabled,
	onRequestDelete,
	onConfirmDelete,
	onCancelDelete,
}: ItemInventoryListProps) {
	return (
		<div className="flex min-w-0 flex-col gap-2 lg:col-span-5 lg:min-h-0">
			<div className="flex shrink-0 items-center justify-between gap-2 px-0.5">
				<span className="shrink-0 whitespace-nowrap font-extrabold">
					物品列表（{items.length}）
				</span>
				<span className="truncate text-[11px]" style={{ color: "var(--zine-paper-fg-3)" }}>
					按物品栏顺序排列
				</span>
			</div>

			{items.length === 0 ? (
				<div
					className="zine-clean-paper flex flex-1 items-center justify-center p-4 text-center text-[11px]"
					style={{ color: "var(--zine-paper-fg-2)" }}
				>
					当前分类下暂无物品。点击上方「+ 新增物品」上传透明 PNG / WebP / GIF。
				</div>
			) : (
				<div className="max-h-[420px] space-y-2 overflow-y-auto pr-1 lg:max-h-none lg:min-h-0 lg:flex-1">
					{items.map((item) => {
						const isSelected = !uploadOpen && selectedId === item.id;
						const isConfirming = confirmDeleteId === item.id;
						const isPinned = previewItemId === item.id;
						const imgUrl = getPetItemPrimaryImageUrl(item);
						const canWearPreview = Boolean(item.equippable);
						return (
							<div
								key={item.id}
								className="zine-clean-paper space-y-2 p-2.5 transition"
								style={{
									borderWidth: "1.5px",
									borderColor: isSelected ? "var(--color-primary)" : undefined,
									background: isSelected
										? "color-mix(in srgb, var(--color-periwinkle-100), var(--theme-field-bg) 68%)"
										: undefined,
									opacity: item.enabled ? 1 : 0.72,
								}}
							>
								<div className="flex items-start gap-2.5">
									<button
										type="button"
										onClick={() => onSelect(item.id)}
										className="flex h-11 w-11 shrink-0 items-center justify-center overflow-hidden rounded-lg border border-current/20"
										style={ITEM_THUMB_CHECKERBOARD_STYLE}
										title={`编辑「${item.name}」`}
									>
										{imgUrl ? (
											<img
												src={imgUrl}
												alt={item.name}
												className="max-h-full max-w-full object-contain"
											/>
										) : (
											<span className="text-[10px] opacity-60">缺图</span>
										)}
									</button>

									<div className="min-w-0 flex-1 space-y-1">
										<div className="flex items-start justify-between gap-1.5">
											<button
												type="button"
												onClick={() => onSelect(item.id)}
												className="min-w-0 flex-1 text-left"
											>
												<div className="truncate font-extrabold">{item.name}</div>
												<div
													className="truncate text-[10px]"
													style={{ color: "var(--zine-paper-fg-2)" }}
												>
													{item.frameCount} 张图 · {formatFileSize(totalItemBytes(item))}
												</div>
											</button>
											<div className="flex shrink-0 flex-wrap justify-end gap-1">
												<ZineStamp
													label={categoryLabelMap[item.category] ?? item.category}
													tone={
														item.category === "headwear"
															? "primary"
															: item.category === "food"
																? "warning"
																: item.category === "toy"
																	? "info"
																	: "neutral"
													}
												/>
												<ZineStamp
													label={item.enabled ? "启用" : "停用"}
													tone={item.enabled ? "success" : "neutral"}
												/>
											</div>
										</div>

										{(item.equippable || item.draggable) && (
											<div className="flex flex-wrap items-center gap-1">
												{item.equippable && <ZineTicket label="可穿戴" />}
												{item.draggable && <ZineTicket label="可拖拽" />}
											</div>
										)}
									</div>
								</div>

								<div className="zine-dashed-top flex flex-wrap items-center gap-1.5 pt-2">
									{canWearPreview && (
										<ZineButton
											variant={isPinned ? "primary" : "default"}
											size="sm"
											onClick={() => onToggleWearPreview(item, isPinned)}
										>
											{isPinned ? "取消试戴" : "舞台试戴"}
										</ZineButton>
									)}
									<ZineButton
										variant="default"
										size="sm"
										disabled={anyBusy}
										onClick={() => onQuickToggleEnabled(item)}
									>
										{item.enabled ? "停用" : "启用"}
									</ZineButton>
									{!item.builtin &&
										(isConfirming ? (
											<>
												<ZineButton
													variant="danger"
													size="sm"
													disabled={anyBusy}
													onClick={() => onConfirmDelete(item)}
												>
													{deletingId === item.id ? "删除中..." : "确认删除"}
												</ZineButton>
												<ZineButton variant="default" size="sm" onClick={onCancelDelete}>
													取消
												</ZineButton>
											</>
										) : (
											<ZineButton
												variant="danger"
												size="sm"
												disabled={anyBusy}
												onClick={() => onRequestDelete(item.id)}
											>
												删除
											</ZineButton>
										))}
								</div>
							</div>
						);
					})}
				</div>
			)}
		</div>
	);
}
