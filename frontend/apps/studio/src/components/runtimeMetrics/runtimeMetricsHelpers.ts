import type { GPUProcessMetricView, ModuleMetricId, ModuleMetricState } from "@muxiaokui/shared";
import type { ZineTone } from "../ZineUI";

export const MAX_HISTORY_SAMPLES = 60;
export const POLL_INTERVAL_MS = 2000;
export const MAX_VRAM_PROCESS_ROWS = 8;

export interface MetricSample {
	timestampMs: number;
	memoryPercent: number;
	gpuPercent: number | null;
	cpuPercent: number;
	appMemoryMb: number;
}

export interface VramProcessRow {
	key: string;
	proc: GPUProcessMetricView;
}

export const MODULE_DESCRIPTIONS: Record<ModuleMetricId, string> = {
	core: "负责桌宠界面显示、日常互动与各项服务协调",
	brain: "负责对话记忆管理、人设维护与聊天调度",
	local_llm: "离线本地对话模型，不用时自动休眠释放显存",
	voice: "负责听懂语音与实时播报，关闭语音开关后自动释放",
};

export const MODULE_FRIENDLY_NAMES: Record<ModuleMetricId, string> = {
	core: "桌宠主程序",
	brain: "对话大脑服务",
	local_llm: "本地对话模型",
	voice: "语音识别与播报引擎",
};

const KNOWN_GPU_PROCESS_LABELS: Record<string, string> = {
	"dwm.exe": "Windows 桌面合成器",
	"csrss.exe": "Windows 系统子系统",
	"explorer.exe": "Windows 资源管理器",
	"chrome.exe": "Chrome 浏览器",
	"msedge.exe": "Edge 浏览器",
	"firefox.exe": "Firefox 浏览器",
	"msedgewebview2.exe": "WebView2 桌面视图",
	"wallpaper64.exe": "Wallpaper Engine 动态壁纸",
	"wallpaper32.exe": "Wallpaper Engine 动态壁纸",
	"webwallpaper64.exe": "Wallpaper Engine 动态壁纸",
	"webwallpaper32.exe": "Wallpaper Engine 动态壁纸",
	"qq.exe": "QQ",
	"wechatappex.exe": "微信",
	"wechat.exe": "微信",
	"weixin.exe": "微信",
	"discord.exe": "Discord",
	"code.exe": "VS Code",
	"steamwebhelper.exe": "Steam",
	"steam.exe": "Steam",
	"obs64.exe": "OBS Studio",
};

export function formatGpuProcessName(proc: GPUProcessMetricView): string {
	const rawName = proc.name.trim();
	const moduleLabel = proc.moduleLabel?.trim();
	if (moduleLabel) {
		if (rawName && rawName.toLowerCase() !== moduleLabel.toLowerCase()) {
			return `${moduleLabel} (${rawName})`;
		}
		return moduleLabel;
	}
	if (!rawName) {
		return "未知进程";
	}
	const known = KNOWN_GPU_PROCESS_LABELS[rawName.toLowerCase()];
	return known ? `${known} (${rawName})` : rawName;
}

export function moduleStateStamp(state: ModuleMetricState): { label: string; tone: ZineTone } {
	switch (state) {
		case "running":
			return { label: "运行中", tone: "success" };
		case "starting":
			return { label: "启动中", tone: "primary" };
		case "stopping":
			return { label: "释放中", tone: "warning" };
		case "error":
			return { label: "状态异常", tone: "danger" };
		case "standby":
			return { label: "待机省电", tone: "neutral" };
	}
}

export function usageTone(percent: number): ZineTone {
	if (percent >= 88) {
		return "danger";
	}
	if (percent >= 72) {
		return "warning";
	}
	return "success";
}

export function clampPct(value: number): number {
	if (!Number.isFinite(value)) {
		return 0;
	}
	return Math.max(0, Math.min(100, value));
}

export function computeAppMemoryCeilingMb(appPeakMb: number): number {
	const raw = Math.max(256, appPeakMb * 1.25);
	const step = raw >= 2048 ? 512 : raw >= 1024 ? 256 : 128;
	return Math.ceil(raw / step) * step;
}

export function buildVramProcessRows(
	processes: readonly GPUProcessMetricView[] | undefined,
): VramProcessRow[] {
	const sliced = (processes ?? []).slice(0, MAX_VRAM_PROCESS_ROWS);
	const seenCounts = new Map<string, number>();
	return sliced.map((proc) => {
		const baseKey = `${proc.pid}|${proc.name}|${proc.moduleId ?? ""}`;
		const dup = seenCounts.get(baseKey) ?? 0;
		seenCounts.set(baseKey, dup + 1);
		return {
			key: dup === 0 ? baseKey : `${baseKey}#${dup}`,
			proc,
		};
	});
}

export function buildPolylinePoints(
	values: readonly (number | null)[],
	width: number,
	height: number,
	padX: number,
	padTop: number,
	padBottom: number,
	maxValue: number,
): Array<{ x: number; y: number }> {
	const count = values.length;
	if (count === 0) {
		return [];
	}
	const plotW = Math.max(1, width - padX * 2);
	const plotH = Math.max(1, height - padTop - padBottom);
	const safeMax = maxValue > 0 ? maxValue : 100;
	const pts: Array<{ x: number; y: number }> = [];
	for (let i = 0; i < count; i++) {
		const raw = values[i];
		if (raw == null || !Number.isFinite(raw)) {
			continue;
		}
		const ratioX = count === 1 ? 1 : i / (count - 1);
		const clamped = Math.max(0, Math.min(safeMax, raw));
		const x = padX + ratioX * plotW;
		const y = padTop + plotH - (clamped / safeMax) * plotH;
		pts.push({ x, y });
	}
	return pts;
}

export function pointsToLinePath(points: readonly { x: number; y: number }[]): string {
	if (points.length === 0) {
		return "";
	}
	return points
		.map((pt, idx) => `${idx === 0 ? "M" : "L"}${pt.x.toFixed(1)},${pt.y.toFixed(1)}`)
		.join(" ");
}

export function pointsToAreaPath(
	points: readonly { x: number; y: number }[],
	baselineY: number,
): string {
	if (points.length < 2) {
		return "";
	}
	const first = points[0];
	const last = points[points.length - 1];
	if (!first || !last) {
		return "";
	}
	return `${pointsToLinePath(points)} L${last.x.toFixed(1)},${baselineY.toFixed(1)} L${first.x.toFixed(1)},${baselineY.toFixed(1)} Z`;
}
