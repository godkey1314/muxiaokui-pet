export type ModuleMetricId = "core" | "brain" | "local_llm" | "voice";

export type ModuleMetricState = "running" | "starting" | "stopping" | "standby" | "error";

export interface ModuleMetricView {
	id: ModuleMetricId;
	label: string;
	state: ModuleMetricState;
	memoryMb: number;
	vramMb: number;
}

export interface GPUProcessMetricView {
	pid: number;
	name: string;
	moduleId?: ModuleMetricId | "ui";
	moduleLabel?: string;
	isCompanion: boolean;
	vramMb: number;
}

export interface SystemMetricsSnapshot {
	timestampMs: number;
	cpuPercent: number;
	ramUsedGb: number;
	ramTotalGb: number;
	ramPercent: number;
	gpuName?: string;
	vramUsedGb: number;
	vramTotalGb: number;
	vramPercent: number;
	vramAvailable: boolean;
	diskFreeGb?: number | null;
	appTotalMb: number;
	appTotalVramMb: number;
	modules: ModuleMetricView[];
	vramProcesses?: GPUProcessMetricView[];
}

export type DiagnosticLogSource = "all" | "server" | "voice" | "player" | "desktop";
export type DiagnosticLogEntrySource = Exclude<DiagnosticLogSource, "all">;
export type DiagnosticLogLevel = "info" | "warn" | "error";
export type DiagnosticLogLevelFilter = "all" | "warn" | "error";

export interface DiagnosticLogEntry {
	timestamp: string;
	timestampMs: number;
	source: DiagnosticLogEntrySource;
	level: DiagnosticLogLevel;
	module?: string;
	message: string;
	raw?: string;
}

export interface DiagnosticLogSourceInfo {
	id: DiagnosticLogEntrySource;
	label: string;
	filename: string;
	sizeBytes: number;
	updatedMs: number;
	exists: boolean;
}

export interface DiagnosticLogsResponse {
	generatedMs: number;
	logsDir: string;
	sources: DiagnosticLogSourceInfo[];
	entries: DiagnosticLogEntry[];
	totalMatched: number;
	truncated: boolean;
}

export interface ClientDiagnosticEvent {
	timestampMs?: number;
	level: DiagnosticLogLevel;
	category: string;
	event: string;
	detail?: string;
	meta?: Record<string, string | number | boolean | null>;
}

export interface ClientDiagnosticEventsRequest {
	events: ClientDiagnosticEvent[];
}

export interface ClientDiagnosticEventsResponse {
	accepted: number;
}
