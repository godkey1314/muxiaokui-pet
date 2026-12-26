import { type MinigameView, countUnicodeRunes } from "@muxiaokui/shared";
import { CHECKERBOARD_BG_STYLE } from "../../components/StudioPickerModal";
import { ZineButton, ZineStamp, ZineTicket } from "../../components/ZineUI";
import { formatFileSize } from "../../utils/format";

export interface MinigameOverridesTabProps {
	selectedGame: MinigameView;
	l2SlotCount: number;
	uploadingSlotKey: string | null;
	downloadingSlotKey: string | null;
	draftTexts: Readonly<Record<string, string>>;
	textsDirty: boolean;
	savingTexts: boolean;
	onUploadAssetOverride: (slotKey: string, file: File) => void;
	onDownloadDefaultAsset: (slotKey: string, url: string, defaultPath: string) => void;
	onResetAssetOverride: (slotKey: string) => void;
	onDraftTextChange: (slotKey: string, value: string) => void;
	onSaveTextOverrides: () => void;
	onResetAllTexts: () => void;
}

export function MinigameOverridesTab({
	selectedGame,
	l2SlotCount,
	uploadingSlotKey,
	downloadingSlotKey,
	draftTexts,
	textsDirty,
	savingTexts,
	onUploadAssetOverride,
	onDownloadDefaultAsset,
	onResetAssetOverride,
	onDraftTextChange,
	onSaveTextOverrides,
	onResetAllTexts,
}: MinigameOverridesTabProps) {
	if (l2SlotCount === 0) {
		return (
			<div className="rounded-xl border border-dashed border-current/25 p-6 text-center text-[11px] opacity-70">
				当前小游戏未在 <code>game.json</code> 声明 L2 可替换素材或文案槽位（仅使用 L1 事件协议）。
			</div>
		);
	}

	return (
		<div className="space-y-4">
			{selectedGame.overrides.assets.length > 0 && (
				<div className="space-y-2.5">
					<div className="flex items-center justify-between">
						<span className="font-extrabold">
							可替换贴图槽位（{selectedGame.overrides.assets.length}）
						</span>
						<span className="text-[10px] opacity-65">独立存于 .overrides，不改原游戏包</span>
					</div>
					{selectedGame.overrides.assets.map((slot) => {
						const busy = uploadingSlotKey === slot.key;
						return (
							<div
								key={slot.key}
								className="flex flex-col gap-2.5 rounded-xl border border-current/18 bg-white/80 p-3 sm:flex-row sm:items-center"
							>
								<div
									className="flex h-20 w-20 shrink-0 items-center justify-center overflow-hidden rounded-xl border border-current/20"
									style={CHECKERBOARD_BG_STYLE}
								>
									<img
										src={slot.effectiveUrl}
										alt={slot.label}
										className="max-h-full max-w-full object-contain"
									/>
								</div>

								<div className="min-w-0 flex-1 space-y-1">
									<div className="flex flex-wrap items-center gap-1.5">
										<span className="font-extrabold">{slot.label}</span>
										<ZineTicket label={slot.key} />
										<ZineStamp
											label={slot.overridden ? "已替换" : "默认原图"}
											tone={slot.overridden ? "primary" : "neutral"}
										/>
									</div>
									{slot.description && (
										<div className="text-[11px] opacity-75">{slot.description}</div>
									)}
									<div className="flex flex-wrap items-center gap-2 font-mono text-[10px] opacity-70">
										{slot.recommendedSize && <span>建议：{slot.recommendedSize}</span>}
										{slot.width != null && slot.height != null && slot.width > 0 && (
											<span>
												当前：{slot.width}×{slot.height}
											</span>
										)}
										{slot.sizeBytes != null && slot.sizeBytes > 0 && (
											<span>{formatFileSize(slot.sizeBytes)}</span>
										)}
									</div>
									<div className="flex flex-wrap items-center gap-1.5 pt-1">
										<label className="zine-btn zine-btn-primary inline-flex cursor-pointer items-center px-2.5 py-1 text-[11px] font-bold focus-within:ring-2 focus-within:ring-amber-500">
											<span>{busy ? "上传中..." : "替换图片"}</span>
											<input
												type="file"
												accept="image/png,image/webp,image/gif,image/jpeg"
												disabled={busy}
												className="sr-only"
												onChange={(e) => {
													const f = e.target.files?.[0];
													e.target.value = "";
													if (f) {
														onUploadAssetOverride(slot.key, f);
													}
												}}
											/>
										</label>
										<ZineButton
											variant="default"
											size="sm"
											disabled={downloadingSlotKey !== null}
											onClick={() =>
												onDownloadDefaultAsset(slot.key, slot.defaultUrl, slot.defaultPath)
											}
										>
											{downloadingSlotKey === slot.key ? "下载中..." : "下载默认原图"}
										</ZineButton>
										{slot.overridden && (
											<ZineButton
												variant="danger"
												size="sm"
												disabled={busy}
												onClick={() => onResetAssetOverride(slot.key)}
											>
												还原默认
											</ZineButton>
										)}
									</div>
								</div>
							</div>
						);
					})}
				</div>
			)}

			{selectedGame.overrides.texts.length > 0 && (
				<div className="space-y-2.5">
					<div className="flex flex-wrap items-center justify-between gap-2">
						<span className="font-extrabold">
							可替换文案槽位（{selectedGame.overrides.texts.length}）
						</span>
						<div className="flex items-center gap-1.5">
							<ZineButton
								variant="default"
								size="sm"
								disabled={savingTexts}
								onClick={onResetAllTexts}
							>
								还原全部默认
							</ZineButton>
							<ZineButton
								variant="primary"
								size="sm"
								disabled={savingTexts || !textsDirty}
								onClick={onSaveTextOverrides}
							>
								{savingTexts ? "保存中..." : "保存文案"}
							</ZineButton>
						</div>
					</div>

					<div className="space-y-2">
						{selectedGame.overrides.texts.map((slot) => {
							const val = draftTexts[slot.key] ?? slot.value;
							const limit = slot.maxRunes ?? 120;
							return (
								<label
									key={slot.key}
									className="block space-y-1 rounded-xl border border-current/18 bg-white/80 p-3"
								>
									<div className="flex items-center justify-between gap-2">
										<div className="flex items-center gap-1.5">
											<span className="font-extrabold">{slot.label}</span>
											<ZineTicket label={slot.key} />
										</div>
										<span className="font-mono text-[10px] opacity-70">
											{countUnicodeRunes(val)}/{limit}
										</span>
									</div>
									<input
										type="text"
										value={val}
										placeholder={slot.default}
										onChange={(e) => onDraftTextChange(slot.key, e.target.value)}
										className="h-8 w-full rounded-lg border border-current/25 bg-white px-2.5 text-xs"
									/>
									<div className="text-[10px] opacity-65">默认文案：{slot.default}</div>
								</label>
							);
						})}
					</div>
				</div>
			)}
		</div>
	);
}

export interface MinigameInfoTabProps {
	selectedGame: MinigameView;
	coverBusy: boolean;
	gameActionBusyId: string | null;
	brokenCoverUrls: Readonly<Record<string, boolean>>;
	onMarkCoverBroken: (url: string) => void;
	onUploadCover: (file: File) => void;
	onResetCover: () => void;
	onResetScore: () => void;
}

export function MinigameInfoTab({
	selectedGame,
	coverBusy,
	gameActionBusyId,
	brokenCoverUrls,
	onMarkCoverBroken,
	onUploadCover,
	onResetCover,
	onResetScore,
}: MinigameInfoTabProps) {
	return (
		<div className="space-y-3">
			<div className="flex flex-col gap-3 rounded-xl border border-current/18 bg-white/80 p-3.5 sm:flex-row sm:items-center">
				<div
					className="flex h-16 w-16 shrink-0 items-center justify-center overflow-hidden rounded-xl border border-current/20"
					style={CHECKERBOARD_BG_STYLE}
				>
					{selectedGame.coverUrl && !brokenCoverUrls[selectedGame.coverUrl] ? (
						<img
							src={selectedGame.coverUrl}
							alt={selectedGame.name}
							onError={() => {
								if (selectedGame.coverUrl) {
									onMarkCoverBroken(selectedGame.coverUrl);
								}
							}}
							className="max-h-full max-w-full object-contain"
						/>
					) : (
						<span aria-hidden="true" className="text-2xl">
							🎮
						</span>
					)}
				</div>
				<div className="min-w-0 flex-1 space-y-1.5">
					<div className="flex flex-wrap items-center gap-1.5">
						<span className="font-extrabold">游戏图标（头顶游戏托盘展示）</span>
						<ZineStamp
							label={
								selectedGame.coverOverridden
									? "已自定义"
									: selectedGame.coverUrl
										? "包内默认封面"
										: "默认手柄占位"
							}
							tone={selectedGame.coverOverridden ? "primary" : "neutral"}
						/>
					</div>
					<div className="text-[10.5px] opacity-70">
						支持 PNG / WebP / GIF / JPEG（建议方形图标，存于 .overrides
						不修改原包，内置游戏亦可替换）
					</div>
					<div className="flex flex-wrap items-center gap-1.5 pt-0.5">
						<label className="zine-btn zine-btn-primary inline-flex cursor-pointer items-center px-2.5 py-1 text-[11px] font-bold focus-within:ring-2 focus-within:ring-amber-500">
							<span>{coverBusy ? "上传中..." : "上传 / 替换图标"}</span>
							<input
								type="file"
								accept="image/png,image/webp,image/gif,image/jpeg"
								disabled={coverBusy}
								className="sr-only"
								onChange={(e) => {
									const f = e.target.files?.[0];
									e.target.value = "";
									if (f) {
										onUploadCover(f);
									}
								}}
							/>
						</label>
						{selectedGame.coverOverridden && (
							<ZineButton variant="danger" size="sm" disabled={coverBusy} onClick={onResetCover}>
								恢复默认图标
							</ZineButton>
						)}
					</div>
				</div>
			</div>

			<div className="space-y-2 rounded-xl border border-current/18 bg-white/80 p-3.5">
				<div className="flex flex-wrap items-center justify-between gap-2">
					<span className="text-sm font-extrabold">{selectedGame.name}</span>
					<div className="flex items-center gap-1.5">
						<ZineTicket label={`v${selectedGame.version}`} />
						<ZineTicket label={selectedGame.id} />
					</div>
				</div>
				{selectedGame.description && (
					<p className="text-[11px] leading-relaxed opacity-80">{selectedGame.description}</p>
				)}
				<div className="grid grid-cols-2 gap-2 pt-1 text-[11px]">
					<div>
						<span className="opacity-65">画框规格：</span>
						<span className="font-mono font-bold">
							{selectedGame.frame.orientation === "landscape" ? "横屏" : "竖屏"}{" "}
							{selectedGame.frame.baseWidth}×{selectedGame.frame.baseHeight}
						</span>
					</div>
					<div>
						<span className="opacity-65">作者：</span>
						<span className="font-bold">{selectedGame.author || "内置 / 创作者"}</span>
					</div>
					<div>
						<span className="opacity-65">入口文件：</span>
						<span className="font-mono">{selectedGame.entry}</span>
					</div>
					<div>
						<span className="opacity-65">包体规模：</span>
						<span className="font-mono">
							{selectedGame.fileCount} 文件 · {formatFileSize(selectedGame.totalBytes)}
						</span>
					</div>
				</div>
				{selectedGame.controls.length > 0 && (
					<div className="border-t border-dashed border-current/15 pt-2">
						<div className="mb-1 font-bold opacity-80">操作说明</div>
						<ul className="list-disc space-y-0.5 pl-4 text-[11px] opacity-80">
							{selectedGame.controls.map((c) => (
								<li key={c}>{c}</li>
							))}
						</ul>
					</div>
				)}
			</div>

			<div className="space-y-2 rounded-xl border border-current/18 bg-white/80 p-3.5">
				<div className="flex items-center justify-between">
					<span className="font-extrabold">本地游玩纪录</span>
					<ZineButton
						variant="danger"
						size="sm"
						disabled={
							gameActionBusyId !== null ||
							(selectedGame.record.bestScore === 0 && selectedGame.record.playCount === 0)
						}
						onClick={onResetScore}
					>
						清空纪录
					</ZineButton>
				</div>
				<div className="grid grid-cols-3 gap-2 text-center">
					<div className="rounded-lg bg-amber-500/12 p-2">
						<div className="text-[10px] opacity-70">历史最高分</div>
						<div className="mt-0.5 font-mono text-base font-extrabold">
							{selectedGame.record.bestScore}
						</div>
					</div>
					<div className="rounded-lg bg-black/5 p-2">
						<div className="text-[10px] opacity-70">上次得分</div>
						<div className="mt-0.5 font-mono text-base font-extrabold">
							{selectedGame.record.lastScore}
						</div>
					</div>
					<div className="rounded-lg bg-black/5 p-2">
						<div className="text-[10px] opacity-70">累计游玩</div>
						<div className="mt-0.5 font-mono text-base font-extrabold">
							{selectedGame.record.playCount} 次
						</div>
					</div>
				</div>
			</div>
		</div>
	);
}
