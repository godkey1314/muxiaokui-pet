import type { SystemMetricsSnapshot } from "@muxiaokui/shared";
import { useId, useMemo } from "react";
import { formatClockTime, formatMemoryMb } from "../../utils/format";
import { ZineCard, ZineStamp } from "../ZineUI";
import {
	type MetricSample,
	buildPolylinePoints,
	computeAppMemoryCeilingMb,
	pointsToAreaPath,
	pointsToLinePath,
} from "./runtimeMetricsHelpers";

export interface RuntimeTrendChartsProps {
	snapshot: SystemMetricsSnapshot | null;
	history: readonly MetricSample[];
	memPct: number | null;
	gpuPct: number | null;
	cpuPct: number | null;
	hasLiveGpu: boolean;
	runningModuleCount: number;
	totalModuleCount: number;
}

const CHART_W = 540;
const CHART_H = 176;
const PAD_X = 36;
const PAD_TOP = 14;
const PAD_BOTTOM = 24;
const BASELINE_Y = CHART_H - PAD_BOTTOM;

export function RuntimeTrendCharts({
	snapshot,
	history,
	memPct,
	gpuPct,
	cpuPct,
	hasLiveGpu,
	runningModuleCount,
	totalModuleCount,
}: RuntimeTrendChartsProps) {
	const gradIdBase = useId().replace(/[^a-zA-Z0-9_-]/g, "");

	const memPts = useMemo(
		() =>
			buildPolylinePoints(
				history.map((s) => s.memoryPercent),
				CHART_W,
				CHART_H,
				PAD_X,
				PAD_TOP,
				PAD_BOTTOM,
				100,
			),
		[history],
	);
	const gpuPts = useMemo(
		() =>
			buildPolylinePoints(
				history.map((s) => s.gpuPercent),
				CHART_W,
				CHART_H,
				PAD_X,
				PAD_TOP,
				PAD_BOTTOM,
				100,
			),
		[history],
	);
	const cpuPts = useMemo(
		() =>
			buildPolylinePoints(
				history.map((s) => s.cpuPercent),
				CHART_W,
				CHART_H,
				PAD_X,
				PAD_TOP,
				PAD_BOTTOM,
				100,
			),
		[history],
	);

	const appPeakMb = useMemo(
		() => history.reduce((max, s) => Math.max(max, s.appMemoryMb), snapshot?.appTotalMb ?? 0),
		[history, snapshot?.appTotalMb],
	);
	const appCeilingMb = useMemo(() => computeAppMemoryCeilingMb(appPeakMb), [appPeakMb]);
	const appMemPts = useMemo(
		() =>
			buildPolylinePoints(
				history.map((s) => s.appMemoryMb),
				CHART_W,
				CHART_H,
				PAD_X,
				PAD_TOP,
				PAD_BOTTOM,
				appCeilingMb,
			),
		[history, appCeilingMb],
	);

	return (
		<div className="grid gap-5 lg:grid-cols-2">
			<ZineCard
				title="电脑资源实时走势"
				subtitle="每 2 秒自动更新一次，方便查看开聊或开声音后内存与显存的变化"
				headerRight={
					<div className="flex items-center gap-2">
						<ZineStamp
							label={snapshot ? `更新于 ${formatClockTime(snapshot.timestampMs)}` : "等待采样"}
							tone="info"
						/>
					</div>
				}
			>
				<div className="space-y-3">
					<div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-[11px] font-bold">
						<span className="inline-flex items-center gap-1.5">
							<span
								className="inline-block h-2.5 w-2.5 rounded-full"
								style={{ background: "var(--color-periwinkle-500)" }}
							/>
							系统内存：{memPct !== null ? `${memPct}%` : "—"}
						</span>
						{hasLiveGpu && (
							<span className="inline-flex items-center gap-1.5">
								<span
									className="inline-block h-2.5 w-2.5 rounded-full"
									style={{ background: "var(--color-vermilion-500)" }}
								/>
								显卡显存：{gpuPct !== null ? `${gpuPct}%` : "—"}
							</span>
						)}
						<span className="inline-flex items-center gap-1.5">
							<span
								className="inline-block h-2.5 w-2.5 rounded-full"
								style={{ background: "var(--color-green-700)" }}
							/>
							处理器：{cpuPct !== null ? `${cpuPct}%` : "—"}
						</span>
					</div>

					<div className="zine-clean-paper overflow-hidden p-2">
						<svg
							viewBox={`0 0 ${CHART_W} ${CHART_H}`}
							className="block h-[180px] w-full"
							role="img"
							aria-label="电脑资源实时走势图"
						>
							<defs>
								<linearGradient id={`${gradIdBase}-mem`} x1="0" y1="0" x2="0" y2="1">
									<stop offset="0%" stopColor="var(--color-periwinkle-500)" stopOpacity="0.28" />
									<stop offset="100%" stopColor="var(--color-periwinkle-500)" stopOpacity="0.02" />
								</linearGradient>
								<linearGradient id={`${gradIdBase}-gpu`} x1="0" y1="0" x2="0" y2="1">
									<stop offset="0%" stopColor="var(--color-vermilion-500)" stopOpacity="0.24" />
									<stop offset="100%" stopColor="var(--color-vermilion-500)" stopOpacity="0.02" />
								</linearGradient>
							</defs>

							{[0, 25, 50, 75, 100].map((tick) => {
								const y = PAD_TOP + ((100 - tick) / 100) * (CHART_H - PAD_TOP - PAD_BOTTOM);
								return (
									<g key={tick}>
										<line
											x1={PAD_X}
											y1={y}
											x2={CHART_W - PAD_X}
											y2={y}
											stroke="var(--hairline)"
											strokeDasharray={tick === 0 ? undefined : "4 4"}
											strokeWidth={1}
										/>
										<text
											x={PAD_X - 6}
											y={y + 3.5}
											textAnchor="end"
											fontSize="10"
											fill="var(--zine-paper-fg-3)"
										>
											{tick}%
										</text>
									</g>
								);
							})}

							{memPts.length >= 2 && (
								<path d={pointsToAreaPath(memPts, BASELINE_Y)} fill={`url(#${gradIdBase}-mem)`} />
							)}
							{gpuPts.length >= 2 && (
								<path d={pointsToAreaPath(gpuPts, BASELINE_Y)} fill={`url(#${gradIdBase}-gpu)`} />
							)}
							{memPts.length > 0 && (
								<path
									d={pointsToLinePath(memPts)}
									fill="none"
									stroke="var(--color-periwinkle-500)"
									strokeWidth={2.2}
									strokeLinecap="round"
									strokeLinejoin="round"
								/>
							)}
							{gpuPts.length > 0 && (
								<path
									d={pointsToLinePath(gpuPts)}
									fill="none"
									stroke="var(--color-vermilion-500)"
									strokeWidth={2.2}
									strokeLinecap="round"
									strokeLinejoin="round"
								/>
							)}
							{cpuPts.length > 0 && (
								<path
									d={pointsToLinePath(cpuPts)}
									fill="none"
									stroke="var(--color-green-700)"
									strokeWidth={1.8}
									strokeDasharray="5 3"
									strokeLinecap="round"
									strokeLinejoin="round"
								/>
							)}

							{memPts.length > 0 && (
								<circle
									cx={memPts[memPts.length - 1]?.x}
									cy={memPts[memPts.length - 1]?.y}
									r={3.5}
									fill="var(--color-periwinkle-500)"
								/>
							)}
							{gpuPts.length > 0 && (
								<circle
									cx={gpuPts[gpuPts.length - 1]?.x}
									cy={gpuPts[gpuPts.length - 1]?.y}
									r={3.5}
									fill="var(--color-vermilion-500)"
								/>
							)}
							{cpuPts.length > 0 && (
								<circle
									cx={cpuPts[cpuPts.length - 1]?.x}
									cy={cpuPts[cpuPts.length - 1]?.y}
									r={3}
									fill="var(--color-green-700)"
								/>
							)}

							<text x={PAD_X} y={CHART_H - 6} fontSize="10" fill="var(--zine-paper-fg-3)">
								2 分钟前
							</text>
							<text
								x={CHART_W - PAD_X}
								y={CHART_H - 6}
								textAnchor="end"
								fontSize="10"
								fill="var(--zine-paper-fg-3)"
							>
								现在
							</text>
						</svg>
					</div>

					{!hasLiveGpu && snapshot && (
						<p className="text-[11px]" style={{ color: "var(--zine-paper-fg-3)" }}>
							提示：当前显卡暂未提供实时显存使用率，页面已自动隐藏显存曲线，不影响使用。
						</p>
					)}
				</div>
			</ZineCard>

			<ZineCard
				title="应用内存占用走势"
				subtitle="实时统计桌宠主程序及已开启的对话/声音引擎合计内存"
				headerRight={
					<ZineStamp
						label={`已启动 ${runningModuleCount} / ${totalModuleCount || 4} 个模块`}
						tone={runningModuleCount > 1 ? "primary" : "success"}
					/>
				}
			>
				<div className="space-y-3">
					<div className="flex flex-wrap items-center justify-between gap-2 text-[11px] font-bold">
						<span className="inline-flex items-center gap-1.5">
							<span
								className="inline-block h-2.5 w-2.5 rounded-full"
								style={{ background: "var(--color-amber-550)" }}
							/>
							当前合计：{snapshot ? formatMemoryMb(snapshot.appTotalMb) : "采集…"}
						</span>
						<span style={{ color: "var(--zine-paper-fg-2)" }}>
							近期峰值：{appPeakMb > 0 ? formatMemoryMb(appPeakMb) : "—"}
						</span>
					</div>

					<div className="zine-clean-paper overflow-hidden p-2">
						<svg
							viewBox={`0 0 ${CHART_W} ${CHART_H}`}
							className="block h-[180px] w-full"
							role="img"
							aria-label="应用内存占用走势图"
						>
							<defs>
								<linearGradient id={`${gradIdBase}-app`} x1="0" y1="0" x2="0" y2="1">
									<stop offset="0%" stopColor="var(--color-amber-400)" stopOpacity="0.42" />
									<stop offset="100%" stopColor="var(--color-amber-400)" stopOpacity="0.04" />
								</linearGradient>
							</defs>

							{[0, 0.5, 1].map((ratio) => {
								const val = appCeilingMb * ratio;
								const y = PAD_TOP + (1 - ratio) * (CHART_H - PAD_TOP - PAD_BOTTOM);
								return (
									<g key={ratio}>
										<line
											x1={PAD_X}
											y1={y}
											x2={CHART_W - PAD_X}
											y2={y}
											stroke="var(--hairline)"
											strokeDasharray={ratio === 0 ? undefined : "4 4"}
											strokeWidth={1}
										/>
										<text
											x={PAD_X - 6}
											y={y + 3.5}
											textAnchor="end"
											fontSize="9.5"
											fill="var(--zine-paper-fg-3)"
										>
											{val >= 1024 ? `${(val / 1024).toFixed(1)}G` : `${Math.round(val)}M`}
										</text>
									</g>
								);
							})}

							{appMemPts.length >= 2 && (
								<path
									d={pointsToAreaPath(appMemPts, BASELINE_Y)}
									fill={`url(#${gradIdBase}-app)`}
								/>
							)}
							{appMemPts.length > 0 && (
								<path
									d={pointsToLinePath(appMemPts)}
									fill="none"
									stroke="var(--color-amber-550)"
									strokeWidth={2.4}
									strokeLinecap="round"
									strokeLinejoin="round"
								/>
							)}
							{appMemPts.length > 0 && (
								<circle
									cx={appMemPts[appMemPts.length - 1]?.x}
									cy={appMemPts[appMemPts.length - 1]?.y}
									r={3.5}
									fill="var(--color-amber-550)"
								/>
							)}

							<text x={PAD_X} y={CHART_H - 6} fontSize="10" fill="var(--zine-paper-fg-3)">
								2 分钟前
							</text>
							<text
								x={CHART_W - PAD_X}
								y={CHART_H - 6}
								textAnchor="end"
								fontSize="10"
								fill="var(--zine-paper-fg-3)"
							>
								现在
							</text>
						</svg>
					</div>

					<p className="text-[11px]" style={{ color: "var(--zine-paper-fg-3)" }}>
						只陪桌宠互动时仅桌宠主程序运行，内存很轻；开启对话或语音播报后按需启动对应模块。
					</p>
				</div>
			</ZineCard>
		</div>
	);
}
