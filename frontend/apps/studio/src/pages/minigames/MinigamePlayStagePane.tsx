import type { Live2DModelView, MinigameView } from "@muxiaokui/shared";
import { useEffect, useRef, useState } from "react";
import { CHECKERBOARD_BG_STYLE } from "../../components/StudioPickerModal";
import { ZineButton, ZineStamp, ZineTicket } from "../../components/ZineUI";
import {
	type MinigameCompanionEcho,
	MinigameCompanionStage,
	type MinigameStagePreviewSignal,
} from "../../components/minigame/MinigameCompanionStage";
import {
	type MinigameControlSignal,
	MinigameSandboxFrame,
} from "../../components/minigame/MinigameSandboxFrame";

export interface MinigamePlayStagePaneProps {
	loading: boolean;
	selectedGame: MinigameView | null;
	selectedModel: Live2DModelView | null;
	coverBusy: boolean;
	brokenCoverUrls: Readonly<Record<string, boolean>>;
	echo: MinigameCompanionEcho | null;
	previewSignal: MinigameStagePreviewSignal | null;
	onMarkCoverBroken: (url: string) => void;
	onUploadCover: (file: File) => void;
	onResetCover: () => void;
	onIframeEvent: (eventKey: string, payload: Record<string, unknown>) => void;
	onIframeUndeclaredEvent: (eventKey: string, payload: Record<string, unknown>) => void;
	onIframeReportScore: (score: number, meta: Record<string, unknown>) => void;
	onIframeSaveState: (gameId: string, key: string, value: unknown) => void;
	onWaitForStateIdle: (gameId: string) => Promise<void>;
	onSimulateEvent: (eventKey: string) => void;
}

export function MinigamePlayStagePane({
	loading,
	selectedGame,
	selectedModel,
	coverBusy,
	brokenCoverUrls,
	echo,
	previewSignal,
	onMarkCoverBroken,
	onUploadCover,
	onResetCover,
	onIframeEvent,
	onIframeUndeclaredEvent,
	onIframeReportScore,
	onIframeSaveState,
	onWaitForStateIdle,
	onSimulateEvent,
}: MinigamePlayStagePaneProps) {
	const [muted, setMuted] = useState(false);
	const [reloadNonce, setReloadNonce] = useState(0);
	const [controlSignal, setControlSignal] = useState<MinigameControlSignal | null>(null);
	const reloadSeqRef = useRef(0);
	const selectedGameIdRef = useRef(selectedGame?.id ?? "");
	useEffect(() => {
		selectedGameIdRef.current = selectedGame?.id ?? "";
	}, [selectedGame?.id]);

	return (
		<section className="zine-paper-card flex min-h-0 flex-col overflow-hidden lg:col-span-7 [color-scheme:light]">
			{!selectedGame ? (
				<div className="flex flex-1 flex-col items-center justify-center gap-2 p-6 text-center opacity-70">
					<div className="font-extrabold">
						{loading ? "正在扫描小游戏目录..." : "暂未发现可用小游戏"}
					</div>
					{!loading && (
						<div className="text-[11px]">
							点击右上角「制作指南 / 提示词」下载空白模板或导入合规 .zip 包
						</div>
					)}
				</div>
			) : (
				<>
					<div className="zine-dashed-bottom flex shrink-0 flex-wrap items-center justify-between gap-2 px-3.5 py-2.5">
						<div className="flex min-w-0 flex-wrap items-center gap-2">
							<div
								className="flex h-8 w-8 shrink-0 items-center justify-center overflow-hidden rounded-lg border border-current/20"
								style={CHECKERBOARD_BG_STYLE}
								title={selectedGame.coverOverridden ? "当前使用自定义游戏图标" : "游戏图标"}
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
										className="h-full w-full object-contain"
									/>
								) : (
									<span aria-hidden="true" className="text-sm">
										🎮
									</span>
								)}
							</div>
							<span className="truncate font-extrabold">{selectedGame.name}</span>
							<ZineTicket
								label={`${selectedGame.frame.orientation === "landscape" ? "横屏" : "竖屏"} ${selectedGame.frame.baseWidth}×${selectedGame.frame.baseHeight}`}
							/>
							<ZineStamp
								label={selectedGame.builtin ? "内置" : "导入"}
								tone={selectedGame.builtin ? "info" : "neutral"}
							/>
							<span className="text-[11px] font-bold opacity-75">
								🏆 最高分 {selectedGame.record.bestScore} · 玩过 {selectedGame.record.playCount} 次
							</span>
						</div>
						<div className="flex shrink-0 flex-wrap items-center gap-1.5">
							<label className="zine-btn inline-flex cursor-pointer items-center px-2 py-1 text-[11px] font-bold focus-within:ring-2 focus-within:ring-amber-500">
								<span>{coverBusy ? "上传中..." : "换图标"}</span>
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
								<ZineButton variant="default" size="sm" disabled={coverBusy} onClick={onResetCover}>
									恢复默认图标
								</ZineButton>
							)}
							<ZineButton
								variant="default"
								size="sm"
								onClick={() =>
									setControlSignal((prev) => ({
										action: "restart",
										seq: (prev?.seq ?? 0) + 1,
									}))
								}
							>
								重开
							</ZineButton>
							<ZineButton
								variant={muted ? "danger" : "default"}
								size="sm"
								onClick={() => setMuted((v) => !v)}
							>
								{muted ? "已静音" : "声音开"}
							</ZineButton>
							<ZineButton
								variant="default"
								size="sm"
								onClick={() => {
									const targetId = selectedGame.id;
									const seq = ++reloadSeqRef.current;
									void onWaitForStateIdle(targetId).then(() => {
										if (reloadSeqRef.current === seq && selectedGameIdRef.current === targetId) {
											setReloadNonce((n) => n + 1);
										}
									});
								}}
								title="重新加载沙盒页面"
							>
								重载
							</ZineButton>
						</div>
					</div>

					<div className="min-h-0 flex-1 overflow-auto p-3">
						<div
							className={
								selectedGame.frame.orientation === "landscape"
									? "flex min-h-full flex-col items-center justify-start gap-3"
									: "flex min-h-full flex-wrap items-start justify-center gap-3 xl:flex-nowrap"
							}
						>
							<MinigameSandboxFrame
								game={selectedGame}
								muted={muted}
								reloadNonce={reloadNonce}
								controlSignal={controlSignal}
								onEvent={onIframeEvent}
								onUndeclaredEvent={onIframeUndeclaredEvent}
								onReportScore={onIframeReportScore}
								onSaveState={onIframeSaveState}
							/>

							<MinigameCompanionStage
								model={selectedModel}
								orientation={selectedGame.frame.orientation}
								muted={muted}
								echo={echo}
								previewSignal={previewSignal}
							/>
						</div>
					</div>

					<div className="zine-dashed-top shrink-0 space-y-1.5 bg-white/70 px-3.5 py-2">
						<div className="flex items-center justify-between gap-2">
							<span className="text-[11px] font-extrabold">手动模拟事件联调</span>
							<span className="text-[10px] opacity-65">
								点击直接按当前草稿驱动上方 Live2D 桌宠实时演出
							</span>
						</div>
						<div className="flex max-h-[64px] flex-wrap gap-1 overflow-y-auto pr-0.5">
							{selectedGame.events.length === 0 ? (
								<span className="text-[10.5px] opacity-65">
									该小游戏未在 game.json 中声明陪玩事件（可在 game.json 的 events[]
									中自定义后覆盖更新导入）
								</span>
							) : (
								selectedGame.events.map((ev) => (
									<button
										key={ev.key}
										type="button"
										onClick={() => onSimulateEvent(ev.key)}
										className="rounded-md border border-current/20 bg-white px-2 py-0.5 text-[10px] font-bold transition hover:border-amber-500 hover:bg-amber-500/10"
										title={`模拟触发 ${ev.key}`}
									>
										▶ {ev.label}
									</button>
								))
							)}
						</div>
					</div>
				</>
			)}
		</section>
	);
}
