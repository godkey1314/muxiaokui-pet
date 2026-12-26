import type { ModuleMetricView, SystemMetricsSnapshot } from "@muxiaokui/shared";
import { useMemo } from "react";
import { formatMemoryMb } from "../../utils/format";
import { ZineButton, ZineCard, ZineStamp } from "../ZineUI";
import {
	MAX_VRAM_PROCESS_ROWS,
	MODULE_DESCRIPTIONS,
	MODULE_FRIENDLY_NAMES,
	buildVramProcessRows,
	formatGpuProcessName,
	moduleStateStamp,
} from "./runtimeMetricsHelpers";

export interface RuntimeBreakdownCardsProps {
	snapshot: SystemMetricsSnapshot | null;
	modules: readonly ModuleMetricView[];
	hasLiveGpu: boolean;
	totalVramMb: number;
	appTotalVramMb: number;
	sampling: boolean;
	onManualRefresh: () => void;
}

export function RuntimeBreakdownCards({
	snapshot,
	modules,
	hasLiveGpu,
	totalVramMb,
	appTotalVramMb,
	sampling,
	onManualRefresh,
}: RuntimeBreakdownCardsProps) {
	const maxModuleMemMb = useMemo(
		() =>
			Math.max(
				64,
				modules.reduce((acc, m) => Math.max(acc, m.memoryMb), 0),
			),
		[modules],
	);
	const vramProcessRows = useMemo(
		() => buildVramProcessRows(snapshot?.vramProcesses),
		[snapshot?.vramProcesses],
	);
	const maxProcVramMb = useMemo(
		() =>
			Math.max(
				64,
				vramProcessRows.reduce((acc, row) => Math.max(acc, row.proc.vramMb), 0),
			),
		[vramProcessRows],
	);

	return (
		<>
			<ZineCard
				title="各功能模块运行与资源明细"
				subtitle="未开启的高级功能会保持待机省电状态，不额外占用内存与显存"
				headerRight={
					<ZineButton variant="default" size="sm" disabled={sampling} onClick={onManualRefresh}>
						{sampling ? "采集中..." : "立即刷新"}
					</ZineButton>
				}
			>
				{modules.length === 0 ? (
					<div className="py-5 text-center text-xs" style={{ color: "var(--zine-paper-fg-2)" }}>
						正在获取各模块运行数据...
					</div>
				) : (
					<div className="grid gap-3 md:grid-cols-2">
						{modules.map((mod) => {
							const st = moduleStateStamp(mod.state);
							const hasMem = Number.isFinite(mod.memoryMb) && mod.memoryMb > 0;
							const hasVram = Number.isFinite(mod.vramMb) && mod.vramMb > 0;
							const barPct = hasMem
								? Math.max(4, Math.min(100, (mod.memoryMb / maxModuleMemMb) * 100))
								: 0;
							const vramBarPct = hasVram
								? Math.max(
										3,
										Math.min(
											100,
											totalVramMb > 0
												? (mod.vramMb / totalVramMb) * 100
												: (mod.vramMb / Math.max(64, appTotalVramMb || mod.vramMb)) * 100,
										),
									)
								: 0;
							const friendlyName = MODULE_FRIENDLY_NAMES[mod.id] || mod.label;
							const desc = MODULE_DESCRIPTIONS[mod.id] || "桌面伙伴功能模块";
							return (
								<div key={mod.id} className="zine-clean-paper space-y-2 p-3.5 text-xs">
									<div className="flex flex-wrap items-center justify-between gap-2">
										<div className="flex min-w-0 items-center gap-2">
											<span className="truncate font-extrabold">{friendlyName}</span>
											<ZineStamp label={st.label} tone={st.tone} />
										</div>
										<div className="flex shrink-0 flex-wrap items-center justify-end gap-1.5">
											{hasMem && hasVram ? (
												<span className="zine-metric-num inline-flex flex-wrap items-center gap-1 text-xs">
													<span>内存 {formatMemoryMb(mod.memoryMb)}</span>
													<span style={{ color: "var(--zine-paper-fg-3)" }}>·</span>
													<span
														className="rounded px-1.5 py-0.5 text-[11px]"
														style={{
															background: "var(--color-danger-light)",
															color: "var(--color-danger-text)",
														}}
													>
														显存 {formatMemoryMb(mod.vramMb)}
													</span>
												</span>
											) : hasVram ? (
												<span
													className="zine-metric-num rounded px-1.5 py-0.5 text-[11px]"
													style={{
														background: "var(--color-danger-light)",
														color: "var(--color-danger-text)",
													}}
												>
													显存 {formatMemoryMb(mod.vramMb)}
												</span>
											) : hasMem ? (
												<span className="zine-metric-num text-sm">
													内存 {formatMemoryMb(mod.memoryMb)}
												</span>
											) : (
												<span
													className="zine-metric-num text-sm"
													style={{ color: "var(--zine-paper-fg-3)" }}
												>
													未占用
												</span>
											)}
										</div>
									</div>

									<div className="space-y-1.5">
										<div className="zine-progress-track h-2 w-full">
											<div
												className="zine-progress-fill h-full"
												style={{ width: `${barPct.toFixed(1)}%` }}
											/>
										</div>
										{hasVram && (
											<div className="flex items-center gap-2">
												<span
													className="shrink-0 text-[10px] font-bold"
													style={{ color: "var(--color-danger-text)" }}
												>
													显存
												</span>
												<div className="zine-progress-track h-1.5 flex-1">
													<div
														className="h-full rounded-full transition-[width] duration-200"
														style={{
															width: `${vramBarPct.toFixed(1)}%`,
															background: "var(--color-vermilion-500)",
														}}
													/>
												</div>
												{totalVramMb > 0 && (
													<span
														className="zine-metric-num shrink-0 text-[10px]"
														style={{ color: "var(--zine-paper-fg-2)" }}
													>
														{((mod.vramMb / totalVramMb) * 100).toFixed(1)}%
													</span>
												)}
											</div>
										)}
									</div>

									<p className="text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
										{desc}
									</p>
								</div>
							);
						})}
					</div>
				)}
			</ZineCard>

			<ZineCard
				title="显卡显存占用明细（全机进程排行）"
				subtitle="按实际驻留显存统计，方便一眼看清是桌宠应用模块还是电脑其他程序在占用显存"
				headerRight={
					<ZineStamp
						label={`应用合计 ${formatMemoryMb(appTotalVramMb)}`}
						tone={appTotalVramMb > 0 ? "primary" : "neutral"}
					/>
				}
			>
				{!snapshot ? (
					<div className="py-5 text-center text-xs" style={{ color: "var(--zine-paper-fg-2)" }}>
						正在采集全机显卡显存进程明细...
					</div>
				) : vramProcessRows.length === 0 ? (
					<div
						className="zine-clean-paper px-4 py-5 text-center text-xs"
						style={{ color: "var(--zine-paper-fg-2)" }}
					>
						{hasLiveGpu
							? "当前暂无活跃的独立显存占用进程，或显卡驱动暂未上报逐进程显存统计。"
							: "当前为集成显卡或未检测到独立显卡，暂无独立显存进程占用。"}
					</div>
				) : (
					<div className="space-y-2.5">
						<div className="space-y-2">
							{vramProcessRows.map(({ key, proc }, idx) => {
								const displayName = formatGpuProcessName(proc);
								const safeVramMb =
									Number.isFinite(proc.vramMb) && proc.vramMb > 0 ? proc.vramMb : 0;
								const cardSharePct = totalVramMb > 0 ? (safeVramMb / totalVramMb) * 100 : null;
								const barPct =
									safeVramMb > 0
										? Math.max(
												2,
												Math.min(
													100,
													cardSharePct !== null ? cardSharePct : (safeVramMb / maxProcVramMb) * 100,
												),
											)
										: 0;
								return (
									<div key={key} className="zine-clean-paper space-y-1.5 px-3.5 py-2.5 text-xs">
										<div className="flex flex-wrap items-center justify-between gap-2">
											<div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
												<span
													className="zine-metric-num w-5 shrink-0 text-[11px]"
													style={{ color: "var(--zine-paper-fg-3)" }}
												>
													#{idx + 1}
												</span>
												<span className="truncate font-extrabold" title={displayName}>
													{displayName}
												</span>
												<ZineStamp
													label={proc.isCompanion ? "桌宠应用" : "其他程序"}
													tone={proc.isCompanion ? "primary" : "neutral"}
												/>
												<span
													className="font-mono text-[10px]"
													style={{ color: "var(--zine-paper-fg-3)" }}
												>
													PID {proc.pid}
												</span>
											</div>
											<div className="flex shrink-0 items-baseline gap-2">
												<span className="zine-metric-num text-sm">
													{formatMemoryMb(safeVramMb)}
												</span>
												{cardSharePct !== null && (
													<span
														className="zine-metric-num text-[11px]"
														style={{ color: "var(--zine-paper-fg-2)" }}
													>
														{cardSharePct.toFixed(1)}%
													</span>
												)}
											</div>
										</div>
										<div className="zine-progress-track h-1.5 w-full">
											<div
												className={
													proc.isCompanion
														? "zine-progress-fill h-full"
														: "h-full rounded-full transition-[width] duration-200"
												}
												style={
													proc.isCompanion
														? { width: `${barPct.toFixed(1)}%` }
														: {
																width: `${barPct.toFixed(1)}%`,
																background: "var(--zine-paper-fg-3)",
																opacity: 0.7,
															}
												}
											/>
										</div>
									</div>
								);
							})}
						</div>
						<p className="text-[11px]" style={{ color: "var(--zine-paper-fg-3)" }}>
							仅展示显存占用最高的 Top {MAX_VRAM_PROCESS_ROWS}{" "}
							进程；驱动保留与桌面共享缓冲不归属单一进程，因此明细之和可能略低于整卡已用显存。
						</p>
					</div>
				)}
			</ZineCard>
		</>
	);
}
