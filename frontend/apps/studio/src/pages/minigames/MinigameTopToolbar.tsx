import type { Live2DModelView, MinigameDiagnosticIssue, MinigameView } from "@muxiaokui/shared";
import { type ChangeEvent, useRef } from "react";
import { ZineButton, ZineStamp } from "../../components/ZineUI";

export interface MinigameTopToolbarProps {
	games: readonly MinigameView[];
	selectedGame: MinigameView | null;
	selectedModel: Live2DModelView | null;
	loading: boolean;
	importBusy: boolean;
	gameActionBusyId: string | null;
	exportingGameId: string | null;
	feedback: { ok: boolean; text: string } | null;
	importDiagnostics: readonly MinigameDiagnosticIssue[];
	onSelectGame: (gameId: string) => void;
	onToggleGameEnabled: (game: MinigameView) => void;
	onExportGame: (game: MinigameView) => void;
	onDeleteGame: (game: MinigameView) => void;
	onImportZipChange: (ev: ChangeEvent<HTMLInputElement>) => void;
	onOpenGuide: () => void;
	onRefresh: () => void;
	onDismissFeedback: () => void;
	onDismissDiagnostics: () => void;
}

export function MinigameTopToolbar({
	games,
	selectedGame,
	selectedModel,
	loading,
	importBusy,
	gameActionBusyId,
	exportingGameId,
	feedback,
	importDiagnostics,
	onSelectGame,
	onToggleGameEnabled,
	onExportGame,
	onDeleteGame,
	onImportZipChange,
	onOpenGuide,
	onRefresh,
	onDismissFeedback,
	onDismissDiagnostics,
}: MinigameTopToolbarProps) {
	const importInputRef = useRef<HTMLInputElement | null>(null);

	return (
		<>
			<div className="zine-paper-card flex shrink-0 flex-wrap items-center justify-between gap-2.5 px-4 py-2.5 [color-scheme:light]">
				<div className="flex flex-wrap items-center gap-2">
					<h1 className="text-sm font-extrabold">小游戏管理台</h1>
					{games.length > 0 ? (
						<div className="flex flex-wrap items-center gap-1.5">
							<label className="flex items-center gap-1.5 text-[11px] font-bold">
								<span className="opacity-75">当前小游戏：</span>
								<select
									aria-label="选择当前小游戏"
									value={selectedGame?.id ?? ""}
									onChange={(e) => onSelectGame(e.target.value)}
									className="h-7 max-w-[260px] rounded-lg border border-current/25 bg-white/90 px-2 text-xs font-bold focus:border-amber-500 focus:outline-none"
								>
									{games.map((g) => (
										<option key={g.id} value={g.id}>
											{g.name}（{g.frame.orientation === "landscape" ? "横屏" : "竖屏"}{" "}
											{g.frame.baseWidth}×{g.frame.baseHeight}
											{g.enabled ? "" : " · 已隐藏"}）
										</option>
									))}
								</select>
							</label>
							{selectedGame && (
								<>
									<button
										type="button"
										disabled={gameActionBusyId !== null}
										onClick={() => onToggleGameEnabled(selectedGame)}
										className="h-7 rounded-lg border px-2 text-[11px] font-bold transition disabled:opacity-50"
										style={{
											borderColor: selectedGame.enabled
												? "var(--color-success)"
												: "color-mix(in srgb, var(--zine-ink-border), transparent 65%)",
											background: selectedGame.enabled
												? "var(--color-success-light)"
												: "rgba(255,255,255,0.8)",
											color: selectedGame.enabled ? "var(--color-success-text)" : "inherit",
										}}
									>
										{selectedGame.enabled ? "已启用" : "已隐藏"}
									</button>
									{!selectedGame.builtin && (
										<>
											<button
												type="button"
												disabled={exportingGameId !== null}
												onClick={() => onExportGame(selectedGame)}
												className="h-7 rounded-lg border px-2 text-[11px] font-bold transition disabled:opacity-50"
												style={{
													borderColor:
														"color-mix(in srgb, var(--zine-ink-border), transparent 65%)",
													background: "rgba(255,255,255,0.8)",
												}}
											>
												{exportingGameId === selectedGame.id ? "导出中..." : "导出 .zip"}
											</button>
											<button
												type="button"
												disabled={gameActionBusyId !== null}
												onClick={() => onDeleteGame(selectedGame)}
												className="h-7 rounded-lg border border-rose-500/35 px-2 text-[11px] font-bold text-rose-600 transition hover:bg-rose-500/10 disabled:opacity-50"
											>
												删除
											</button>
										</>
									)}
								</>
							)}
						</div>
					) : (
						<ZineStamp label={loading ? "扫描中..." : "暂无游戏"} tone="neutral" />
					)}
					<ZineStamp
						label={`当前桌宠：${selectedModel ? selectedModel.name : "未加载"}`}
						tone="info"
					/>
				</div>

				<div className="flex flex-wrap items-center gap-2">
					<input
						ref={importInputRef}
						type="file"
						accept=".zip,application/zip"
						className="hidden"
						onChange={onImportZipChange}
					/>
					<ZineButton
						variant="primary"
						size="sm"
						disabled={importBusy || loading}
						onClick={() => importInputRef.current?.click()}
					>
						{importBusy ? "体检导入中..." : "+ 导入小游戏 (.zip)"}
					</ZineButton>
					<ZineButton variant="default" size="sm" onClick={onOpenGuide}>
						制作指南 / 提示词
					</ZineButton>
					<ZineButton variant="default" size="sm" disabled={loading} onClick={onRefresh}>
						刷新
					</ZineButton>
				</div>
			</div>

			{feedback && (
				<div
					className="flex shrink-0 items-center justify-between gap-2 rounded-xl px-3.5 py-2 text-xs font-bold"
					style={{
						background: feedback.ok ? "var(--color-success-light)" : "var(--color-danger-light)",
						color: feedback.ok ? "var(--color-success-text)" : "var(--color-danger-text)",
						border: `1.5px solid ${feedback.ok ? "var(--color-success)" : "var(--color-danger)"}`,
					}}
				>
					<span>{feedback.text}</span>
					<button
						type="button"
						aria-label="关闭提示"
						onClick={onDismissFeedback}
						className="px-1 font-bold opacity-70 hover:opacity-100"
					>
						×
					</button>
				</div>
			)}

			{importDiagnostics.length > 0 && (
				<div
					className="shrink-0 space-y-1 rounded-xl px-3.5 py-2.5 text-[11px]"
					style={{
						background: "var(--color-warning-light)",
						color: "var(--color-warning-text)",
						border: "1.5px solid var(--color-amber-400)",
					}}
				>
					<div className="flex items-center justify-between">
						<span className="font-extrabold">
							小游戏包协议体检报告（{importDiagnostics.length} 项）
						</span>
						<button
							type="button"
							onClick={onDismissDiagnostics}
							className="text-[10px] font-bold underline"
						>
							收起
						</button>
					</div>
					<ul className="list-disc space-y-0.5 pl-4">
						{importDiagnostics.map((d, idx) => (
							<li key={`${d.field}-${idx}`}>
								<span className="font-mono font-bold">
									[{d.level === "error" ? "错误" : "提示"}] {d.field}
								</span>
								：{d.message}
							</li>
						))}
					</ul>
				</div>
			)}
		</>
	);
}
