import type {
	EnvReport,
	HealthResponse,
	SensoryConfigView,
	SensorySlot,
	SensoryTestResult,
} from "@muxiaokui/shared";
import { useState } from "react";
import { ZineButton, ZineCard, ZineStamp } from "../../components/ZineUI";
import { formatModeLabel, resolvePlayerUrl, slotDisplayName } from "../../utils/format";

export interface DiagnosticsPageProps {
	health: HealthResponse | null;
	env: EnvReport | null;
	sensoryConfigs: SensoryConfigView[];
	onTestSlot: (slot: SensorySlot) => Promise<SensoryTestResult>;
}

export function DiagnosticsPage({ health, env, sensoryConfigs, onTestSlot }: DiagnosticsPageProps) {
	const [testingSlot, setTestingSlot] = useState<SensorySlot | null>(null);
	const [results, setResults] = useState<Partial<Record<SensorySlot, SensoryTestResult>>>({});
	const [errors, setErrors] = useState<Partial<Record<SensorySlot, string>>>({});

	async function handleTest(slot: SensorySlot) {
		if (testingSlot) {
			return;
		}
		setTestingSlot(slot);
		setErrors((prev) => ({ ...prev, [slot]: undefined }));
		try {
			const res = await onTestSlot(slot);
			setResults((prev) => ({ ...prev, [slot]: res }));
		} catch (err) {
			setErrors((prev) => ({
				...prev,
				[slot]: err instanceof Error ? err.message : "连通性自检失败",
			}));
		} finally {
			setTestingSlot(null);
		}
	}

	return (
		<div className="space-y-6">
			<ZineCard
				title="桌面伙伴运行概况"
				subtitle="快速查看主程序连接状态、独立环境与本地模型存储情况"
				headerRight={
					<a
						href={resolvePlayerUrl()}
						target="_blank"
						rel="noopener noreferrer"
						className="zine-btn zine-btn-primary px-3.5 py-1.5 text-xs no-underline"
					>
						打开桌宠 ↗
					</a>
				}
			>
				<div className="grid gap-3 sm:grid-cols-3">
					<div className="zine-clean-paper p-3.5 text-xs">
						<div style={{ color: "var(--zine-paper-fg-3)" }}>主程序状态</div>
						<div className="mt-1 flex items-center gap-2 font-extrabold">
							<span>桌面伙伴</span>
							<ZineStamp
								label={health?.status === "ok" ? "运行正常" : "未连接"}
								tone={health?.status === "ok" ? "success" : "danger"}
							/>
						</div>
						<div className="mt-1 text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
							当前版本 {health?.version ?? "—"} · 仅在本机运行，保护隐私
						</div>
					</div>

					<div className="zine-clean-paper p-3.5 text-xs">
						<div style={{ color: "var(--zine-paper-fg-3)" }}>独立运行环境</div>
						<div className="mt-1 flex items-center gap-2 font-bold">
							<span>内置沙盒环境</span>
							<ZineStamp
								label={
									env?.runtimes.every((r) => r.ready) ? "全部就绪" : env ? "有待补齐项" : "检查中"
								}
								tone={env?.runtimes.every((r) => r.ready) ? "success" : "warning"}
							/>
						</div>
						<div className="mt-1 text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
							与电脑其他软件完全隔离，不会改动系统环境
						</div>
					</div>

					<div className="zine-clean-paper p-3.5 text-xs">
						<div style={{ color: "var(--zine-paper-fg-3)" }}>本地模型存储</div>
						<div className="mt-1 font-bold">
							{env?.modelsDiskFreeGb != null
								? `当前位置剩余 ${env.modelsDiskFreeGb} GB`
								: "正在检查剩余空间"}
						</div>
						<div className="mt-1 text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
							可在桌宠「模型与环境 → 环境与目录」中查看或更换存放盘符
						</div>
					</div>
				</div>
			</ZineCard>

			<ZineCard
				title="声音功能连通性检查"
				subtitle="一键测试语音识别与声音播报是否工作正常；对话模型可在「DSH 控制台」或桌宠「模型配置」中切换。"
			>
				<div className="grid gap-3 md:grid-cols-2">
					{sensoryConfigs.map((cfg) => {
						const res = results[cfg.slot];
						const errText = errors[cfg.slot];
						return (
							<div
								key={cfg.slot}
								className="zine-clean-paper flex flex-col justify-between space-y-3 p-4 text-xs"
							>
								<div className="space-y-1.5">
									<div className="flex items-center justify-between gap-2">
										<span className="font-extrabold">{slotDisplayName(cfg.slot)}</span>
										<ZineStamp
											label={formatModeLabel(cfg.mode)}
											tone={
												cfg.mode === "local" ? "success" : cfg.mode === "api" ? "info" : "neutral"
											}
										/>
									</div>
									<div className="truncate text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
										{cfg.mode === "api"
											? cfg.endpoint
												? "当前方式：已配置云端声音服务"
												: "尚未填写云端服务地址"
											: cfg.mode === "local"
												? "当前方式：本机离线引擎"
												: "当前未开启此项能力"}
									</div>
									{cfg.mode === "api" && (
										<div className="text-[11px]" style={{ color: "var(--zine-paper-fg-3)" }}>
											访问密钥：{cfg.hasApiKey ? "已配置" : "尚未填写"}
										</div>
									)}
								</div>

								<div className="space-y-2">
									<ZineButton
										variant="default"
										size="sm"
										disabled={testingSlot !== null}
										onClick={() => void handleTest(cfg.slot)}
									>
										{testingSlot === cfg.slot ? "检测中..." : "立即测试"}
									</ZineButton>

									{errText && (
										<div
											className="text-[11px] font-semibold"
											style={{ color: "var(--color-danger-text)" }}
										>
											检测失败：{errText}
										</div>
									)}
									{res && (
										<div
											className="text-[11px] font-semibold"
											style={{
												color: res.ok ? "var(--color-success-text)" : "var(--color-danger-text)",
											}}
										>
											{res.ok ? "检测通过" : "暂未就绪"}（耗时{" "}
											{res.latencyMs >= 1000
												? `${(res.latencyMs / 1000).toFixed(1)} 秒`
												: `${res.latencyMs} 毫秒`}
											）：{res.detail}
										</div>
									)}
								</div>
							</div>
						);
					})}
				</div>
			</ZineCard>
		</div>
	);
}
