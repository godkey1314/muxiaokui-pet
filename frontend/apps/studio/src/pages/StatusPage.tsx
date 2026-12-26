import type {
	EnvReport,
	HealthResponse,
	RuntimeBootstrapStatus,
	RuntimeItemView,
	SensoryConfigView,
	SensorySlot,
	SensoryTestResult,
} from "@muxiaokui/shared";
import { useState } from "react";
import { AppUpdatePanel } from "../components/AppUpdatePanel";
import { DiagnosticsLogPanel } from "../components/DiagnosticsLogPanel";
import { RuntimeMetricsPanel } from "../components/RuntimeMetricsPanel";
import { ZineButton } from "../components/ZineUI";
import { EnvMonitorPage } from "./EnvMonitorPage";
import { DiagnosticsPage } from "./WorkspacePages";

type StatusTab = "monitor" | "env" | "services" | "logs" | "update";

interface StatusPageProps {
	visible: boolean;
	env: EnvReport | null;
	health: HealthResponse | null;
	runtimeItems: RuntimeItemView[];
	bootstrap: RuntimeBootstrapStatus;
	useMirror: boolean;
	onToggleMirror: (next: boolean) => void;
	bootstrapBusy: boolean;
	onStartBootstrap: () => void;
	onCancelBootstrap: () => void;
	sensoryConfigs: SensoryConfigView[];
	onTestSlot: (slot: SensorySlot) => Promise<SensoryTestResult>;
	refreshing: boolean;
	onRefresh: () => void;
}

/** One place for "how is the companion running right now": live metrics, runtime components, and self-checks. */
export function StatusPage({
	visible,
	env,
	health,
	runtimeItems,
	bootstrap,
	useMirror,
	onToggleMirror,
	bootstrapBusy,
	onStartBootstrap,
	onCancelBootstrap,
	sensoryConfigs,
	onTestSlot,
	refreshing,
	onRefresh,
}: StatusPageProps) {
	const [tab, setTab] = useState<StatusTab>("monitor");

	return (
		<>
			<div className="flex flex-wrap items-center justify-between gap-3">
				<nav className="flex items-center gap-2" aria-label="运行状态分区">
					<ZineButton
						variant={tab === "monitor" ? "primary" : "default"}
						size="sm"
						onClick={() => setTab("monitor")}
					>
						实时监控
					</ZineButton>
					<ZineButton
						variant={tab === "env" ? "primary" : "default"}
						size="sm"
						onClick={() => setTab("env")}
					>
						运行组件
					</ZineButton>
					<ZineButton
						variant={tab === "services" ? "primary" : "default"}
						size="sm"
						onClick={() => setTab("services")}
					>
						功能自检
					</ZineButton>
					<ZineButton
						variant={tab === "logs" ? "primary" : "default"}
						size="sm"
						onClick={() => setTab("logs")}
					>
						排障日志
					</ZineButton>
					<ZineButton
						variant={tab === "update" ? "primary" : "default"}
						size="sm"
						onClick={() => setTab("update")}
					>
						软件更新
					</ZineButton>
				</nav>
				<ZineButton variant="chrome" size="sm" disabled={refreshing} onClick={onRefresh}>
					{refreshing ? "检查中..." : "重新体检"}
				</ZineButton>
			</div>

			{tab === "monitor" ? (
				<RuntimeMetricsPanel env={env} visible={visible && tab === "monitor"} />
			) : tab === "env" ? (
				<EnvMonitorPage
					env={env}
					runtimeItems={runtimeItems}
					bootstrap={bootstrap}
					useMirror={useMirror}
					onToggleMirror={onToggleMirror}
					bootstrapBusy={bootstrapBusy}
					onStartBootstrap={onStartBootstrap}
					onCancelBootstrap={onCancelBootstrap}
				/>
			) : tab === "services" ? (
				<DiagnosticsPage
					health={health}
					env={env}
					sensoryConfigs={sensoryConfigs}
					onTestSlot={onTestSlot}
				/>
			) : tab === "logs" ? (
				<DiagnosticsLogPanel visible={visible && tab === "logs"} />
			) : (
				<AppUpdatePanel visible={visible && tab === "update"} />
			)}
		</>
	);
}
