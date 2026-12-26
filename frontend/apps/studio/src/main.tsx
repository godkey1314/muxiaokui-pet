import {
	type ClientDiagnosticsReporter,
	CompanionApiClient,
	createClientDiagnosticsReporter,
	installGlobalDiagnosticsHandlers,
} from "@muxiaokui/shared";
import { Component, type ErrorInfo, type ReactNode, StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import { StudioConfirmProvider } from "./components/StudioConfirmDialog";
import "./index.css";

interface StudioErrorBoundaryProps {
	reporter: Pick<ClientDiagnosticsReporter, "enqueue">;
	children: ReactNode;
}

interface StudioErrorBoundaryState {
	hasError: boolean;
}

class StudioErrorBoundary extends Component<StudioErrorBoundaryProps, StudioErrorBoundaryState> {
	state: StudioErrorBoundaryState = { hasError: false };

	static getDerivedStateFromError(): StudioErrorBoundaryState {
		return { hasError: true };
	}

	componentDidCatch(error: Error, info: ErrorInfo): void {
		const topFrame = info.componentStack
			?.split("\n")
			.map((line) => line.trim())
			.find(Boolean);
		const name = error?.name || "Error";
		const detail = error?.message ? `${name}: ${error.message}` : String(error ?? name);
		this.props.reporter.enqueue({
			level: "error",
			category: "studio",
			event: "react_render_error",
			detail: detail.slice(0, 500),
			meta: topFrame ? { component: topFrame.slice(0, 120) } : undefined,
		});
	}

	render(): ReactNode {
		if (!this.state.hasError) {
			return this.props.children;
		}
		return (
			<div className="flex h-screen w-screen items-center justify-center p-6">
				<div
					className="max-w-md rounded-2xl p-6 text-center"
					style={{
						background: "var(--color-surface, #fff)",
						border: "2px solid var(--color-danger, #d9534f)",
					}}
				>
					<h1 className="text-lg font-bold">页面发生未预期异常</h1>
					<p className="mt-2 text-sm opacity-80">
						错误摘要已自动记录至排障日志，请点击下方按钮刷新后台页面。
					</p>
					<button
						type="button"
						className="mt-4 rounded-xl px-4 py-2 text-sm font-bold"
						style={{
							background: "var(--color-accent, #2563eb)",
							color: "#fff",
						}}
						onClick={() => window.location.reload()}
					>
						刷新页面
					</button>
				</div>
			</div>
		);
	}
}

const rootEl = document.getElementById("root");
if (!rootEl) {
	throw new Error("Root element #root not found");
}

const diagnosticsApi = new CompanionApiClient();
const diagnosticsReporter = createClientDiagnosticsReporter({
	api: diagnosticsApi,
	defaultCategory: "studio",
});
const uninstallDiagnostics = installGlobalDiagnosticsHandlers(diagnosticsReporter, "studio");
const hotMeta = (import.meta as ImportMeta & { hot?: { dispose(cb: () => void): void } }).hot;
if (hotMeta) {
	hotMeta.dispose(() => {
		uninstallDiagnostics();
		diagnosticsReporter.dispose();
	});
}

createRoot(rootEl).render(
	<StrictMode>
		<StudioErrorBoundary reporter={diagnosticsReporter}>
			<StudioConfirmProvider>
				<App />
			</StudioConfirmProvider>
		</StudioErrorBoundary>
	</StrictMode>,
);
