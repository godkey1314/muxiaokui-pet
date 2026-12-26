export interface AppVersionResponse {
	service: string;
	version: string;
	commit: string;
	buildTime: string;
	channel: string;
	os: string;
	arch: string;
}

export type UpdateState =
	| "idle"
	| "checking"
	| "available"
	| "downloading"
	| "staging"
	| "staged"
	| "applying"
	| "error";

export type UpdateRelaunchMode = "" | "auto" | "player" | "studio" | "both";
export type AppUpdateSummaryTone = "idle" | "info" | "success" | "warning" | "danger";

export interface UpdateCheckRequest {
	manifestUrl?: string;
}

export interface UpdateApplyRequest {
	relaunchMode?: UpdateRelaunchMode;
}

export interface UpdateConfig {
	manifestUrl: string;
	channel: string;
	autoCheck: boolean;
}

export type UpdateConfigPatch = Partial<UpdateConfig>;

export interface AppUpdateFeedback {
	ok: boolean;
	text: string;
}

export interface AppUpdateSummary {
	tone: AppUpdateSummaryTone;
	badge: string;
	detail: string;
}

export interface UpdateAvailableInfo {
	version: string;
	channel?: string;
	publishedAt?: string;
	changelog?: string;
	fallbackPageUrl?: string;
	incompatibleReason?: string;
	voiceDepsChanged: boolean;
	requiredPackageIds: string[];
	totalDownloadBytes: number;
	signatureVerified: boolean;
	canAutoDownload: boolean;
	requiresManualReinstall: boolean;
}

export interface UpdateDownloadProgress {
	currentPackageId?: string;
	completedFiles: number;
	totalFiles: number;
	downloadedBytes: number;
	totalBytes: number;
	percent: number;
	detail?: string;
}

export interface UpdateStagedInfo {
	targetVersion: string;
	source: "online" | "local";
	components: string[];
	voiceDepsChanged: boolean;
	stagedAt: string;
}

export interface UpdateLastResult {
	status: "succeeded" | "rolled_back" | "failed";
	fromVersion: string;
	targetVersion: string;
	rolledBack: boolean;
	message?: string;
	backupDir?: string;
	finishedAt: string;
}

export interface UpdateStatus {
	currentVersion: string;
	binaryVersion: string;
	commit: string;
	channel: string;
	state: UpdateState;
	config: UpdateConfig;
	hasUpdateSource?: boolean;
	hasUpdate: boolean;
	available?: UpdateAvailableInfo;
	progress?: UpdateDownloadProgress;
	staged?: UpdateStagedInfo;
	lastResult?: UpdateLastResult;
	lastCheckedAt?: string;
	error?: string;
}

export interface UpdateCancelResponse {
	cancelled: boolean;
	status: UpdateStatus;
}

export interface AppUpdateControllerSnapshot {
	status: UpdateStatus | null;
	loading: boolean;
	busy: boolean;
	savingConfig: boolean;
	applyingRestart: boolean;
	feedback: AppUpdateFeedback | null;
}

const CHANNEL_PATTERN = /^[A-Za-z0-9._+-]{1,32}$/;
const LOCAL_HOST_RE = /^(localhost|.*\.localhost|metadata\.google\.internal|metadata\.goog)$/;
const PRIVATE_OR_MULTICAST_IPV6_RE =
	/^(::1?$|::ffff:|fe[89ab][0-9a-f]:|f[cd][0-9a-f]{2}:|ff[0-9a-f]{2}:)/;

const COMPONENT_LABELS: Record<string, string> = {
	"player-dist": "桌宠界面",
	"studio-dist": "管理后台界面",
	"voice-sidecar": "语音引擎脚本",
	"usage-doc": "使用说明",
	server: "核心服务程序",
	"pet-launcher": "桌宠启动器",
	"studio-launcher": "后台启动器",
};

export const formatUpdateComponentLabel = (id: string): string => COMPONENT_LABELS[id] ?? id;

export function formatUpdateVersion(raw: string | null | undefined): string {
	const trimmed = raw?.trim() ?? "";
	if (!trimmed) return "--";
	if (trimmed === "local-patch") return "本地更新包";
	return trimmed.startsWith("v") || trimmed.startsWith("V")
		? `v${trimmed.slice(1)}`
		: `v${trimmed}`;
}

export function formatUpdateTimestamp(raw: string | null | undefined): string {
	const trimmed = raw?.trim() ?? "";
	if (!trimmed) return "";
	const date = new Date(trimmed);
	if (Number.isNaN(date.getTime())) return trimmed;
	const pad = (n: number) => String(n).padStart(2, "0");
	return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`;
}

export function formatUpdateBytes(bytes: number): string {
	if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
	if (bytes < 1024) return `${Math.round(bytes)} B`;
	if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
	return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
}

export const isUpdateBusyState = (state: UpdateState): boolean =>
	state === "checking" || state === "downloading" || state === "staging" || state === "applying";

const mkSummary = (
	tone: AppUpdateSummaryTone,
	badge: string,
	detail: string,
): AppUpdateSummary => ({ tone, badge, detail });

const STATIC_SUMMARIES: Partial<Record<UpdateState, AppUpdateSummary>> = {
	checking: mkSummary("info", "检查中", "正在检查有没有新版本…"),
	staging: mkSummary("info", "校验中", "正在校验并解压本地更新包…"),
	applying: mkSummary("warning", "正在更新", "正在备份数据并原地更新，程序将在几秒内自动重启…"),
};

export function describeUpdateSummary(status: UpdateStatus | null): AppUpdateSummary {
	if (!status) return mkSummary("idle", "读取中", "正在获取当前版本与更新状态…");
	const { state, progress, staged, available, lastResult, currentVersion, config } = status;
	const fixed = STATIC_SUMMARIES[state];
	if (fixed) return fixed;
	const curVer = formatUpdateVersion(currentVersion);
	if (state === "downloading") {
		const pct = progress?.percent ?? 0;
		const detail = progress?.detail?.trim() || `正在下载更新包（${pct}%）…`;
		return mkSummary("info", `下载中 ${pct}%`, detail);
	}
	if (state === "staged") {
		const ver = staged?.targetVersion;
		const label = ver && ver !== "local-patch" ? formatUpdateVersion(ver) : "本地更新包";
		return mkSummary(
			"success",
			"待重启更新",
			`${label} 已校验就绪，点击即可无损更新并自动保留全部数据`,
		);
	}
	if (state === "available") {
		if (!available) return mkSummary("info", "有新版本", "检测到可安装的新版本");
		const nextVer = formatUpdateVersion(available.version);
		if (available.requiresManualReinstall) {
			const msg = available.incompatibleReason || "当前版本过旧，请前往发布页下载完整包升级";
			return mkSummary("warning", `需手动升级 ${nextVer}`, msg);
		}
		if (!available.canAutoDownload) {
			const msg = "检测到新版本，可前往发布页获取或导入本地更新包";
			return mkSummary("warning", `发现 ${nextVer}`, msg);
		}
		const bytes = formatUpdateBytes(available.totalDownloadBytes);
		return mkSummary("info", `发现 ${nextVer}`, `需下载 ${bytes}，不会影响你的聊天记忆与模型`);
	}
	if (state === "error") {
		const msg = status.error?.trim() || "检查或准备更新时遇到问题，可稍后重试";
		return mkSummary("danger", "更新异常", msg);
	}
	if (lastResult?.status === "rolled_back") {
		const fallback = `上次更新未通过自检，已自动恢复到 ${curVer}`;
		return mkSummary("warning", "已自动回滚", lastResult.message?.trim() || fallback);
	}
	if (status.lastCheckedAt) {
		return mkSummary("success", "已是最新", `当前已是最新版本 ${curVer}`);
	}
	const hasSource = status.hasUpdateSource ?? Boolean(config.manifestUrl);
	const hint = hasSource ? "点击检查更新，或导入本地更新包" : "可导入本地更新包进行升级";
	return mkSummary("idle", curVer, hint);
}

export function validateLocalPatchFileName(filename: string): string | null {
	const lower = filename.trim().toLowerCase();
	if (!lower) return "请选择有效的本地更新包文件";
	if (lower.endsWith(".mkupdate") || lower.endsWith(".zip")) return null;
	return "仅支持 .mkupdate 或 .zip 格式的本地更新包";
}

export function validateUpdateChannelInput(channel: string): string | null {
	const trimmed = channel.trim();
	return CHANNEL_PATTERN.test(trimmed) ? null : "更新通道仅允许 1~32 位字母、数字与 . _ + -";
}

function isPrivateOrLocalHost(rawHost: string): boolean {
	const host = rawHost
		.toLowerCase()
		.replace(/^\[|\]$/g, "")
		.replace(/\.$/, "");
	if (!host || LOCAL_HOST_RE.test(host)) return true;
	if (host.includes(":")) return PRIVATE_OR_MULTICAST_IPV6_RE.test(host);
	const ipv4 = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(host);
	if (!ipv4) return false;
	const octets = ipv4.slice(1).map((p) => Number.parseInt(p, 10));
	const [a, b] = octets;
	if (octets.some((n) => n > 255) || a === 0 || a === 10 || a === 127 || a >= 224) return true;
	return (
		(a === 100 && b >= 64 && b <= 127) ||
		(a === 169 && b === 254) ||
		(a === 172 && b >= 16 && b <= 31) ||
		(a === 192 && b === 168)
	);
}

/** Validates an optional remote manifest URL before sending to the backend (empty string is allowed to clear). */
export function validateManifestUrlInput(raw: string): string | null {
	const trimmed = raw.trim();
	if (!trimmed) return null;
	let parsed: URL;
	try {
		parsed = new URL(trimmed);
	} catch {
		return "更新清单地址格式无效，请填写完整的 https:// 地址";
	}
	if (parsed.protocol !== "https:") return "更新清单地址仅支持 https:// 协议";
	if (parsed.username || parsed.password) return "更新清单地址不能包含账号或密码";
	return isPrivateOrLocalHost(parsed.hostname) ? "更新清单地址不能指向本机或内网地址" : null;
}
