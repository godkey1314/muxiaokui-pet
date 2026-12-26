import {
	LEVEL_BADGE_STYLE,
	LEVEL_OPTIONS,
	SOURCE_LABELS,
	SOURCE_OPTIONS,
	formatLogClockMs,
	formatLogFullDateTime,
	useDiagnosticsLogs,
} from "../hooks/useDiagnosticsLogs";
import { formatClockTime, formatFileSize } from "../utils/format";
import { ZineButton, ZineCard, ZineStamp } from "./ZineUI";

interface DiagnosticsLogPanelProps {
	visible: boolean;
}

export function DiagnosticsLogPanel({ visible }: DiagnosticsLogPanelProps) {
	const {
		source,
		setSource,
		level,
		setLevel,
		searchInput,
		setSearchInput,
		autoRefresh,
		setAutoRefresh,
		data,
		errorMsg,
		refreshing,
		exporting,
		feedback,
		setFeedback,
		sourceInfoMap,
		totalSourcesBytes,
		displayRows,
		hasActiveFilters,
		isWarnOrErrorOnly,
		handleManualRefresh,
		handleSearchSubmit,
		handleClearSearch,
		handleResetFilters,
		handleCopyCurrentLogs,
		handleExportBundle,
	} = useDiagnosticsLogs(visible);

	return (
		<div className="space-y-5">
			{errorMsg && (
				<div
					className="flex flex-wrap items-center justify-between gap-2 rounded-xl px-4 py-2.5 text-xs font-bold"
					style={{
						background: "var(--color-warning-light)",
						color: "var(--color-warning-text)",
						border: "1.5px solid var(--color-amber-400)",
					}}
				>
					<span>读取排障日志失败：{errorMsg}</span>
					<ZineButton
						variant="default"
						size="sm"
						disabled={refreshing}
						onClick={handleManualRefresh}
					>
						重试加载
					</ZineButton>
				</div>
			)}

			{feedback && (
				<div
					className="flex flex-wrap items-center justify-between gap-2 rounded-xl px-4 py-2 text-xs font-bold"
					style={{
						background: feedback.ok ? "var(--color-success-light)" : "var(--color-danger-light)",
						color: feedback.ok ? "var(--color-success-text)" : "var(--color-danger-text)",
						border: `1.5px solid ${feedback.ok ? "var(--color-success)" : "var(--color-danger)"}`,
					}}
				>
					<span>{feedback.text}</span>
					<button
						type="button"
						onClick={() => setFeedback(null)}
						className="rounded px-2 py-0.5 text-[11px] opacity-75 hover:opacity-100"
					>
						关闭
					</button>
				</div>
			)}

			<ZineCard
				title="运行排障日志"
				subtitle="集中查看后端服务、语音引擎、桌宠播放与桌面壳的脱敏运行记录（不记录对话正文与密钥）"
				headerRight={
					<div className="flex flex-wrap items-center gap-2">
						<ZineButton
							variant={autoRefresh ? "primary" : "default"}
							size="sm"
							onClick={() => setAutoRefresh((prev) => !prev)}
							title="开启后每 3 秒自动串行拉取最新日志，切换标签或窗口隐藏时自动暂停"
						>
							{autoRefresh ? "自动刷新：开 (3s)" : "自动刷新：关"}
						</ZineButton>
						<ZineButton
							variant="default"
							size="sm"
							disabled={refreshing}
							onClick={handleManualRefresh}
						>
							{refreshing ? "刷新中..." : "立即刷新"}
						</ZineButton>
						<ZineButton
							variant="default"
							size="sm"
							disabled={displayRows.length === 0}
							onClick={() => void handleCopyCurrentLogs()}
						>
							复制当前日志
						</ZineButton>
						<ZineButton
							variant="primary"
							size="sm"
							disabled={exporting}
							onClick={() => void handleExportBundle()}
						>
							{exporting ? "导出中..." : "导出排障包"}
						</ZineButton>
					</div>
				}
			>
				<div className="space-y-4">
					{/* Filter Controls */}
					<div className="zine-clean-paper space-y-3 p-3.5 text-xs">
						{/* Source Filter Group */}
						<div className="flex flex-wrap items-center gap-2">
							<span
								className="shrink-0 text-[11px] font-extrabold"
								style={{ color: "var(--zine-paper-fg-2)" }}
							>
								日志来源：
							</span>
							<div className="flex flex-wrap items-center gap-1.5">
								{SOURCE_OPTIONS.map((opt) => {
									const info = opt.id === "all" ? undefined : sourceInfoMap.get(opt.id);
									const hintText =
										opt.id === "all"
											? data
												? formatFileSize(totalSourcesBytes)
												: undefined
											: info
												? info.exists
													? formatFileSize(info.sizeBytes)
													: "未生成"
												: undefined;
									const tooltip =
										opt.id === "all"
											? data?.logsDir
												? `日志目录：${data.logsDir}`
												: "查看所有来源日志"
											: info
												? `${info.filename} · ${info.exists ? `${formatFileSize(info.sizeBytes)} · 更新于 ${formatClockTime(info.updatedMs)}` : "暂无日志文件"}`
												: opt.label;
									return (
										<ZineButton
											key={opt.id}
											variant={source === opt.id ? "primary" : "default"}
											size="sm"
											title={tooltip}
											onClick={() => setSource(opt.id)}
										>
											<span>{opt.label}</span>
											{hintText && (
												<span className="zine-metric-num text-[10px] opacity-80">{hintText}</span>
											)}
										</ZineButton>
									);
								})}
							</div>
						</div>

						{/* Level Filter + Keyword Search */}
						<div className="zine-dashed-top flex flex-wrap items-center justify-between gap-3 pt-3">
							<div className="flex flex-wrap items-center gap-2">
								<span
									className="shrink-0 text-[11px] font-extrabold"
									style={{ color: "var(--zine-paper-fg-2)" }}
								>
									日志级别：
								</span>
								<div className="flex flex-wrap items-center gap-1.5">
									{LEVEL_OPTIONS.map((opt) => (
										<ZineButton
											key={opt.id}
											variant={level === opt.id ? "primary" : "default"}
											size="sm"
											onClick={() => setLevel(opt.id)}
										>
											{opt.label}
										</ZineButton>
									))}
								</div>
							</div>

							<form
								onSubmit={handleSearchSubmit}
								className="flex min-w-[220px] flex-1 items-center gap-1.5 sm:max-w-sm"
							>
								<input
									name="diagnosticsLogSearch"
									type="text"
									value={searchInput}
									onChange={(e) => setSearchInput(e.target.value)}
									placeholder="搜索关键词（如 tts、stopReason、timeout）..."
									aria-label="搜索排障日志关键词"
									className="w-full rounded-lg border border-current/25 bg-transparent px-2.5 py-1.5 text-xs focus:outline-none"
									style={{ color: "var(--zine-paper-fg)" }}
								/>
								{searchInput.length > 0 && (
									<ZineButton variant="default" size="sm" onClick={handleClearSearch}>
										清空
									</ZineButton>
								)}
							</form>
						</div>

						{/* Source File Metadata Summary */}
						{data && data.sources.length > 0 && (
							<div
								className="zine-dashed-top flex flex-wrap items-center gap-x-4 gap-y-1 pt-2.5 text-[11px]"
								style={{ color: "var(--zine-paper-fg-3)" }}
							>
								{data.sources.map((src) => (
									<span key={src.id} className="inline-flex items-center gap-1 font-mono">
										<span
											className="font-sans font-bold"
											style={{ color: "var(--zine-paper-fg-2)" }}
										>
											{src.label}:
										</span>
										<span>{src.filename}</span>
										<span>({src.exists ? formatFileSize(src.sizeBytes) : "未生成"})</span>
									</span>
								))}
							</div>
						)}
					</div>

					{/* Summary Bar */}
					<div className="flex flex-wrap items-center justify-between gap-2 text-xs">
						<div className="flex flex-wrap items-center gap-2">
							<ZineStamp
								label={data ? `共匹配 ${data.totalMatched} 条` : "等待加载"}
								tone={data && data.totalMatched > 0 ? "info" : "neutral"}
							/>
							{data?.truncated && (
								<span
									className="text-[11px] font-bold"
									style={{ color: "var(--color-warning-text)" }}
								>
									日志较多，当前仅展示最新 {displayRows.length} 条
								</span>
							)}
							<span className="text-[11px]" style={{ color: "var(--zine-paper-fg-3)" }}>
								最新记录在最上方
							</span>
						</div>

						<div
							className="flex flex-wrap items-center gap-3 text-[11px]"
							style={{ color: "var(--zine-paper-fg-3)" }}
						>
							{data?.logsDir && (
								<span className="max-w-[360px] truncate font-mono" title={data.logsDir}>
									目录：{data.logsDir}
								</span>
							)}
							<span>{data ? `更新于 ${formatClockTime(data.generatedMs)}` : "加载中..."}</span>
						</div>
					</div>

					{/* Log Entries List */}
					<div className="zine-clean-paper overflow-hidden">
						{!data && !errorMsg ? (
							<div
								className="py-10 text-center text-xs"
								style={{ color: "var(--zine-paper-fg-2)" }}
							>
								正在读取运行排障日志...
							</div>
						) : displayRows.length === 0 ? (
							<div
								className="space-y-2.5 px-4 py-10 text-center text-xs"
								style={{ color: "var(--zine-paper-fg-2)" }}
							>
								<div>
									{isWarnOrErrorOnly ? "暂无警告与错误记录，运行平稳" : "当前筛选条件下暂无日志"}
								</div>
								{hasActiveFilters && (
									<div>
										<ZineButton variant="default" size="sm" onClick={handleResetFilters}>
											重置筛选条件
										</ZineButton>
									</div>
								)}
							</div>
						) : (
							<div
								className="max-h-[540px] divide-y overflow-y-auto font-mono text-[11.5px] leading-relaxed"
								style={{ borderColor: "var(--hairline)" }}
							>
								{displayRows.map(({ key, entry }) => {
									const lvl = LEVEL_BADGE_STYLE[entry.level] ?? LEVEL_BADGE_STYLE.info;
									const srcLabel = SOURCE_LABELS[entry.source] ?? entry.source;
									const clock = formatLogClockMs(entry.timestampMs, entry.timestamp);
									const fullTime = formatLogFullDateTime(entry.timestampMs, entry.timestamp);
									const body = entry.message || entry.raw || "";
									const rowBg =
										entry.level === "error"
											? "color-mix(in srgb, var(--color-danger-light), transparent 55%)"
											: entry.level === "warn"
												? "color-mix(in srgb, var(--color-warning-light), transparent 55%)"
												: undefined;
									return (
										<div
											key={key}
											className="zine-row flex flex-col gap-1 px-3 py-2 sm:flex-row sm:items-start sm:gap-2.5"
											style={{
												borderLeft: `3px solid ${lvl.accent}`,
												borderTopColor: "var(--hairline)",
												background: rowBg,
											}}
										>
											<div className="flex shrink-0 flex-wrap items-center gap-1.5 pt-0.5">
												<span
													className="inline-flex min-w-[48px] items-center justify-center rounded px-1.5 py-0.5 text-[10px] font-extrabold leading-none"
													style={{
														background: lvl.background,
														color: lvl.color,
														border: `1px solid ${lvl.border}`,
													}}
												>
													{lvl.label}
												</span>
												<span
													className="rounded px-1.5 py-0.5 font-sans text-[10px] font-bold leading-none"
													style={{
														background: "var(--color-cream-200)",
														color: "var(--zine-paper-fg-2)",
													}}
												>
													{srcLabel}
												</span>
												<span
													className="zine-metric-num text-[11px] font-semibold"
													style={{ color: "var(--zine-paper-fg-3)" }}
													title={fullTime}
												>
													{clock}
												</span>
												{entry.module && (
													<span
														className="max-w-[140px] truncate rounded px-1.5 py-0.5 text-[10px] font-bold leading-none"
														style={{
															background: "var(--color-primary-light)",
															color: "var(--color-primary)",
														}}
														title={entry.module}
													>
														{entry.module}
													</span>
												)}
											</div>
											<div
												className="min-w-0 flex-1 whitespace-pre-wrap break-words [overflow-wrap:anywhere]"
												style={{ color: "var(--zine-paper-fg)" }}
											>
												{body}
											</div>
										</div>
									);
								})}
							</div>
						)}
					</div>
				</div>
			</ZineCard>
		</div>
	);
}
