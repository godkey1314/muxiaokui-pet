import {
	type BootstrapStepStatus,
	type EnvReport,
	type RuntimeBootstrapStatus,
	type RuntimeItemView,
	calcBootstrapPercent,
} from "@muxiaokui/shared";
import { useMemo } from "react";
import {
	ZineButton,
	ZineCard,
	ZineMetricCard,
	ZineProgress,
	ZineStamp,
	type ZineTone,
} from "../components/ZineUI";
import { formatFriendlyRecommendation, formatFriendlyRuntimeComponent } from "../utils/format";

interface EnvMonitorPageProps {
	env: EnvReport | null;
	runtimeItems: RuntimeItemView[];
	bootstrap: RuntimeBootstrapStatus;
	useMirror: boolean;
	onToggleMirror: (next: boolean) => void;
	bootstrapBusy: boolean;
	onStartBootstrap: () => void;
	onCancelBootstrap: () => void;
}

function stepTone(status: BootstrapStepStatus): { text: string; tone: ZineTone } {
	switch (status) {
		case "done":
			return { text: "已完成", tone: "success" };
		case "skipped":
			return { text: "已就绪跳过", tone: "info" };
		case "running":
			return { text: "安装中", tone: "primary" };
		case "cancelled":
			return { text: "已取消", tone: "warning" };
		case "failed":
			return { text: "失败", tone: "danger" };
		default:
			return { text: "待执行", tone: "neutral" };
	}
}

export function EnvMonitorPage({
	env,
	runtimeItems,
	bootstrap,
	useMirror,
	onToggleMirror,
	bootstrapBusy,
	onStartBootstrap,
	onCancelBootstrap,
}: EnvMonitorPageProps) {
	const runtimeItemMap = useMemo(() => new Map(runtimeItems.map((i) => [i.id, i])), [runtimeItems]);

	if (!env) {
		return (
			<ZineCard title="正在检查运行环境..." subtitle="正在查看电脑配置与内置组件准备情况">
				<div className="py-6 text-center text-xs" style={{ color: "var(--zine-paper-fg-2)" }}>
					正在连接本机桌宠服务...
				</div>
			</ZineCard>
		);
	}

	const totalRuntimes = env.runtimes.length;
	const readyRuntimes = env.runtimes.filter((r) => r.ready).length;
	const missingRuntimes = totalRuntimes - readyRuntimes;

	const showBootstrapSteps =
		bootstrap.active ||
		bootstrap.cancelled ||
		Boolean(bootstrap.error) ||
		bootstrap.steps.some((s) => s.status !== "pending");

	const overallPercent = calcBootstrapPercent(bootstrap);

	return (
		<div className="space-y-6">
			{/* Top 4 KPI Metric Cards */}
			<div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
				<ZineMetricCard
					title="显卡与显存"
					value={
						env.primaryGpu
							? env.primaryGpu.vramGb > 0
								? `${env.primaryGpu.vramGb}`
								: env.primaryGpu.isDiscrete
									? "独立显卡"
									: "集成显卡"
							: "轻装模式"
					}
					suffix={env.primaryGpu && env.primaryGpu.vramGb > 0 ? "GB 显存" : undefined}
					description={
						env.primaryGpu
							? `${env.primaryGpu.name}（${env.primaryGpu.isDiscrete ? "独显" : "集显"}）`
							: "无需独显也能陪伴，聊天可在桌宠内选择云端服务"
					}
					tone={env.primaryGpu?.isDiscrete ? "success" : "warning"}
					icon={<span className="text-[11px] font-extrabold">显卡</span>}
				/>

				<ZineMetricCard
					title="电脑内存与核心"
					value={env.ramGb > 0 ? `${env.ramGb}` : "未知"}
					suffix={env.ramGb > 0 ? "GB" : undefined}
					description={`${env.cpuName || "本机处理器"} · ${env.cpuCores} 线程`}
					tone="primary"
					icon={<span className="text-[11px] font-extrabold">内存</span>}
				/>

				<ZineMetricCard
					title="模型空间剩余"
					value={env.modelsDiskFreeGb != null ? `${env.modelsDiskFreeGb}` : "未知"}
					suffix={env.modelsDiskFreeGb != null ? "GB" : undefined}
					description={
						env.modelsDiskFreeGb != null && env.modelsDiskFreeGb < 15
							? "当前目录空间偏少，建议更换存储位置"
							: "可在桌宠「模型与环境 → 环境与目录」中更改存放位置"
					}
					tone={env.modelsDiskFreeGb != null && env.modelsDiskFreeGb < 15 ? "warning" : "info"}
					icon={<span className="text-[11px] font-extrabold">空间</span>}
				/>

				<ZineMetricCard
					title="内置运行组件"
					value={`${readyRuntimes}`}
					suffix={`/ ${totalRuntimes} 就绪`}
					description={
						missingRuntimes === 0
							? `全部 ${totalRuntimes} 项内置组件已准备就绪`
							: `还有 ${missingRuntimes} 项待补齐，点击下方即可自动装好`
					}
					tone={missingRuntimes === 0 ? "success" : "warning"}
					icon={<span className="text-[11px] font-extrabold">组件</span>}
				/>
			</div>

			{/* Unified One-Click Automated Environment Bootstrap Card */}
			<ZineCard
				surface="emphasis"
				kicker="一键准备"
				title="内置运行组件 · 自动检查与补齐"
				subtitle={`共 ${totalRuntimes} 项内置能力均独立安装在软件目录中，不会影响电脑里其他程序，缺失时可一键自动补齐`}
				headerRight={
					<div className="flex flex-wrap items-center gap-3">
						<label className="flex cursor-pointer items-center gap-1.5 text-xs font-semibold opacity-90">
							<input
								type="checkbox"
								checked={useMirror}
								disabled={bootstrap.active}
								onChange={(e) => onToggleMirror(e.target.checked)}
								className="accent-amber-300"
							/>
							国内高速下载
						</label>
						{bootstrap.active ? (
							<ZineButton variant="danger" disabled={bootstrapBusy} onClick={onCancelBootstrap}>
								{bootstrapBusy ? "停止中..." : "停止补齐"}
							</ZineButton>
						) : missingRuntimes > 0 ? (
							<ZineButton variant="primary" disabled={bootstrapBusy} onClick={onStartBootstrap}>
								{bootstrapBusy ? "启动中..." : `一键补齐缺失组件 (${missingRuntimes} 项)`}
							</ZineButton>
						) : (
							<ZineStamp label="全部组件已就绪" tone="success" />
						)}
					</div>
				}
			>
				{showBootstrapSteps ? (
					<div className="space-y-4">
						<ZineProgress
							percent={overallPercent}
							labelLeft={
								bootstrap.active
									? "正在自动安装缺失组件，请稍候..."
									: bootstrap.cancelled
										? "已暂停本次安装（随时可以重新点击补齐）"
										: bootstrap.error
											? `安装暂停：${bootstrap.error}`
											: bootstrap.steps.some((step) => step.status === "cancelled")
												? "本轮安装已停止（随时可以重新点击补齐）"
												: "本轮组件准备已完成"
							}
							labelRight={`${overallPercent}%`}
						/>

						<div className="grid gap-2.5 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-7">
							{bootstrap.steps.map((step, idx) => {
								const st = stepTone(step.status);
								const friendly = formatFriendlyRuntimeComponent(step.id, step.name, "");
								return (
									<div
										key={step.id}
										className="rounded-xl border border-white/15 bg-black/20 p-3 text-xs"
									>
										<div className="flex items-center justify-between gap-1">
											<span className="font-mono text-[10px] opacity-65">0{idx + 1}</span>
											<ZineStamp label={st.text} tone={st.tone} />
										</div>
										<div className="mt-2 truncate font-bold" title={friendly.name}>
											{friendly.name}
										</div>
										<div className="mt-1 truncate text-[11px] opacity-75">
											{step.error || step.detail || (step.status === "pending" ? "待执行" : "")}
										</div>
									</div>
								);
							})}
						</div>
					</div>
				) : (
					<div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-white/15 bg-black/15 px-4 py-3 text-xs">
						<span>
							{missingRuntimes === 0
								? `全部 ${totalRuntimes} 项内置运行组件均已检查通过，可以正常使用聊天、记忆与本地声音功能。`
								: "不需要手动折腾环境：点击上方「一键补齐缺失组件」，程序会自动跳过已装好的部分并补齐剩余项。"}
						</span>
						<span className="text-[11px] opacity-80">
							下载模型或切换云端服务，可在桌宠「模型配置」中随时操作
						</span>
					</div>
				)}
			</ZineCard>

			{/* Portable Runtimes Inventory Table */}
			<ZineCard
				title="内置运行组件清单"
				subtitle="所有组件均内置在独立沙盒目录中，不改动系统设置，也不与其他软件冲突"
				headerRight={
					<ZineStamp
						label={
							missingRuntimes === 0
								? `${readyRuntimes} / ${totalRuntimes} 正常`
								: `${missingRuntimes} 项待补齐`
						}
						tone={missingRuntimes === 0 ? "success" : "warning"}
					/>
				}
			>
				<div className="overflow-x-auto">
					<table className="w-full border-collapse text-left text-xs">
						<thead>
							<tr className="zine-dashed-bottom" style={{ color: "var(--zine-paper-fg-3)" }}>
								<th className="py-2.5 pr-4 font-extrabold">组件名称</th>
								<th className="py-2.5 pr-4 font-extrabold">作用说明</th>
								<th className="py-2.5 pr-4 font-extrabold">当前状态</th>
								<th className="py-2.5 font-extrabold">检查说明</th>
							</tr>
						</thead>
						<tbody className="zine-table-body">
							{env.runtimes.map((rt) => {
								const dlItem = runtimeItemMap.get(rt.id);
								const step = bootstrap.steps.find((s) => s.id === rt.id);
								const isRunning = step?.status === "running" || dlItem?.download.active === true;
								const isCorrupted =
									!isRunning &&
									!rt.ready &&
									(rt.corrupted === true ||
										dlItem?.status === "corrupted" ||
										dlItem?.status === "ready");
								const friendly = formatFriendlyRuntimeComponent(rt.id, rt.name, rt.requiredFor);

								const stamp = isRunning
									? {
											label: `安装中 ${step?.percent ?? dlItem?.download.percent ?? 0}%`,
											tone: "primary" as ZineTone,
										}
									: rt.ready
										? { label: "已就绪", tone: "success" as ZineTone }
										: isCorrupted
											? { label: "需修复", tone: "danger" as ZineTone }
											: { label: "未安装", tone: "warning" as ZineTone };

								const statusNote = isRunning
									? "正在自动下载并配置..."
									: rt.ready
										? "已通过完整性检查，可正常使用"
										: isCorrupted
											? "文件不完整，可点上方一键补齐自动修复"
											: "等待安装，点击上方一键补齐即可";

								return (
									<tr key={rt.id} className="zine-row">
										<td className="py-3 pr-4 font-bold">{friendly.name}</td>
										<td className="py-3 pr-4" style={{ color: "var(--zine-paper-fg-2)" }}>
											{friendly.purpose}
										</td>
										<td className="py-3 pr-4">
											<ZineStamp label={stamp.label} tone={stamp.tone} />
										</td>
										<td className="py-3 text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
											{statusNote}
										</td>
									</tr>
								);
							})}
						</tbody>
					</table>
				</div>
			</ZineCard>

			{/* Hardware Slot Recommendations */}
			<ZineCard
				title="根据你的电脑推荐的搭配方案"
				subtitle="系统根据显卡与内存情况给出的省心建议，随时可在桌宠「模型配置」中按喜好调整"
			>
				<div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
					{env.recommendations.map((rec) => {
						const friendly = formatFriendlyRecommendation(rec);
						return (
							<div key={rec.slot} className="zine-clean-paper space-y-1.5 p-3.5">
								<div className="flex items-center justify-between gap-2">
									<span className="text-xs font-extrabold">{friendly.title}</span>
									<ZineStamp
										label={friendly.modeLabel}
										tone={
											rec.mode === "local" ? "success" : rec.mode === "api" ? "info" : "neutral"
										}
									/>
								</div>
								<div className="text-xs font-bold" style={{ color: "var(--color-primary)" }}>
									{friendly.scheme}
								</div>
								<p
									className="text-[11px] leading-relaxed"
									style={{ color: "var(--zine-paper-fg-2)" }}
								>
									{friendly.reason}
								</p>
							</div>
						);
					})}
				</div>
			</ZineCard>
		</div>
	);
}
