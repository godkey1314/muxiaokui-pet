import type { EnvReport, ModuleMetricView } from "@muxiaokui/shared";
import { formatMemoryMb } from "../utils/format";
import { ZineButton, ZineMetricCard } from "./ZineUI";
import { RuntimeBreakdownCards } from "./runtimeMetrics/RuntimeBreakdownCards";
import { RuntimeTrendCharts } from "./runtimeMetrics/RuntimeTrendCharts";
import { clampPct, usageTone } from "./runtimeMetrics/runtimeMetricsHelpers";
import { useRuntimeMetricsPolling } from "./runtimeMetrics/useRuntimeMetricsPolling";

interface RuntimeMetricsPanelProps {
	env: EnvReport | null;
	visible: boolean;
}

export function RuntimeMetricsPanel({ env, visible }: RuntimeMetricsPanelProps) {
	const { snapshot, history, errorMsg, sampling, handleManualRefresh } =
		useRuntimeMetricsPolling(visible);

	const memPct = snapshot ? Math.round(clampPct(snapshot.ramPercent)) : null;
	const cpuPct = snapshot ? Math.round(clampPct(snapshot.cpuPercent)) : null;
	const hasLiveGpu = Boolean(snapshot?.vramAvailable && snapshot.vramTotalGb > 0);
	const gpuPct = hasLiveGpu && snapshot ? Math.round(clampPct(snapshot.vramPercent)) : null;
	const primaryGpu = env?.primaryGpu ?? null;
	const diskFreeGb = snapshot?.diskFreeGb ?? env?.modelsDiskFreeGb ?? null;

	const modules: readonly ModuleMetricView[] = snapshot?.modules ?? [];
	const runningModuleCount = modules.filter(
		(m) => m.state === "running" || m.state === "starting",
	).length;
	const totalVramMb =
		hasLiveGpu && snapshot && snapshot.vramTotalGb > 0 ? snapshot.vramTotalGb * 1024 : 0;
	const appTotalVramMb =
		snapshot && Number.isFinite(snapshot.appTotalVramMb) && snapshot.appTotalVramMb > 0
			? snapshot.appTotalVramMb
			: 0;
	const gpuCardDescription =
		hasLiveGpu && snapshot
			? `${snapshot.gpuName || primaryGpu?.name || "独立显卡"} · ${
					appTotalVramMb > 0 ? `应用合计占用 ${formatMemoryMb(appTotalVramMb)}` : "应用当前未占显存"
				}`
			: snapshot?.gpuName ||
				primaryGpu?.name ||
				(primaryGpu?.isDiscrete === false
					? "当前为集成显卡，建议使用云端对话"
					: "未检测到独立显卡，不影响基础桌宠运行");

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
					<span>实时监控暂时连接异常：{errorMsg}</span>
					<ZineButton variant="default" size="sm" disabled={sampling} onClick={handleManualRefresh}>
						重试采集
					</ZineButton>
				</div>
			)}

			<div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
				<ZineMetricCard
					title="系统内存占用"
					value={memPct !== null ? `${memPct}%` : "采集…"}
					suffix={
						snapshot && snapshot.ramTotalGb > 0
							? `${snapshot.ramUsedGb.toFixed(1)} / ${snapshot.ramTotalGb.toFixed(0)} GB`
							: undefined
					}
					description={
						snapshot
							? `应用当前合计占用 ${formatMemoryMb(snapshot.appTotalMb)}`
							: "正在读取电脑内存占用"
					}
					tone={memPct !== null ? usageTone(memPct) : "primary"}
					icon={<span className="text-[11px] font-extrabold">内存</span>}
				/>

				<ZineMetricCard
					title="显卡显存占用"
					value={
						gpuPct !== null
							? `${gpuPct}%`
							: primaryGpu && primaryGpu.vramGb > 0
								? `${primaryGpu.vramGb} GB`
								: "轻装模式"
					}
					suffix={
						hasLiveGpu && snapshot
							? `${snapshot.vramUsedGb.toFixed(1)} / ${snapshot.vramTotalGb.toFixed(0)} GB`
							: primaryGpu?.isDiscrete
								? "总显存"
								: undefined
					}
					description={gpuCardDescription}
					tone={gpuPct !== null ? usageTone(gpuPct) : primaryGpu?.isDiscrete ? "info" : "neutral"}
					icon={<span className="text-[11px] font-extrabold">显存</span>}
				/>

				<ZineMetricCard
					title="处理器使用率"
					value={cpuPct !== null ? `${cpuPct}%` : "采集…"}
					suffix={env && env.cpuCores > 0 ? `${env.cpuCores} 线程` : undefined}
					description={env?.cpuName || "实时监控电脑处理器繁忙程度"}
					tone={cpuPct !== null ? usageTone(cpuPct) : "primary"}
					icon={<span className="text-[11px] font-extrabold">核心</span>}
				/>

				<ZineMetricCard
					title="模型存储空间"
					value={diskFreeGb != null ? `${diskFreeGb}` : "检查中"}
					suffix={diskFreeGb != null ? "GB 可用" : undefined}
					description={
						diskFreeGb != null && diskFreeGb < 15
							? "可用空间偏紧，建议清理磁盘或更换存放目录"
							: "用于存放本地对话与语音模型，空间充裕"
					}
					tone={diskFreeGb != null && diskFreeGb < 15 ? "warning" : "info"}
					icon={<span className="text-[11px] font-extrabold">空间</span>}
				/>
			</div>

			<RuntimeTrendCharts
				snapshot={snapshot}
				history={history}
				memPct={memPct}
				gpuPct={gpuPct}
				cpuPct={cpuPct}
				hasLiveGpu={hasLiveGpu}
				runningModuleCount={runningModuleCount}
				totalModuleCount={modules.length}
			/>

			<RuntimeBreakdownCards
				snapshot={snapshot}
				modules={modules}
				hasLiveGpu={hasLiveGpu}
				totalVramMb={totalVramMb}
				appTotalVramMb={appTotalVramMb}
				sampling={sampling}
				onManualRefresh={handleManualRefresh}
			/>
		</div>
	);
}
