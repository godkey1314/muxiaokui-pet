import {
	type CompanionApiClient,
	type EnvReport,
	type RuntimeBootstrapStatus,
	type SensorySlot,
	type VoiceEnvSlotStatus,
	formatVoiceEnvSizeMb,
	resolveVoiceEnvSlotSnapshot,
} from "@muxiaokui/shared";
import { type ReactNode, useCallback, useState } from "react";
import { VOICE_ENV_SLOT_LABEL, VOICE_ENV_SLOT_SCOPE } from "./sensoryCardSupport";

interface VoiceEnvStatusBarProps {
	api: CompanionApiClient;
	slot: SensorySlot;
	env: EnvReport | null;
	bootstrap: RuntimeBootstrapStatus;
	useMirror: boolean;
}

const BAR_TONE: Record<VoiceEnvSlotStatus, string> = {
	ready: "border-emerald-500/35 bg-emerald-50/80",
	installing: "border-sky-500/35 bg-sky-50/80",
	missing: "border-[#c98722]/40 bg-[#fff7e3]",
	failed: "border-[#d94b3e]/35 bg-[#ffe5e2]",
	stopped: "border-[#c98722]/40 bg-[#fff2cc]",
	unknown: "border-[#5a3e2b]/16 bg-[#fffdf8]",
};

export function VoiceEnvStatusBar(props: VoiceEnvStatusBarProps) {
	const { api, slot, env, bootstrap, useMirror } = props;
	const [requesting, setRequesting] = useState(false);
	const [actionError, setActionError] = useState<string | null>(null);

	const snapshot = resolveVoiceEnvSlotSnapshot(env, bootstrap, slot);
	const label = VOICE_ENV_SLOT_LABEL[slot];
	const scope = VOICE_ENV_SLOT_SCOPE[slot];
	const sizeLabel = formatVoiceEnvSizeMb(snapshot.estimateInstallMb);
	const percent = Math.max(0, Math.min(100, Math.round(snapshot.percent ?? 0)));

	const handleInstall = useCallback(async () => {
		if (requesting) return;
		setRequesting(true);
		setActionError(null);
		try {
			await api.startRuntimeBootstrap(useMirror, scope);
		} catch (err) {
			setActionError(err instanceof Error ? err.message : "启动本地环境安装失败");
		} finally {
			setRequesting(false);
		}
	}, [api, requesting, scope, useMirror]);

	const installButton = (buttonText: string, tone: "gold" | "soft") => (
		<button
			type="button"
			disabled={requesting}
			onClick={() => void handleInstall()}
			className={`shrink-0 rounded-lg px-2.5 py-1 text-[11px] font-bold disabled:opacity-45 ${
				tone === "gold"
					? "pet-candy-btn pet-candy-btn-gold"
					: "border border-[#5a3e2b]/22 bg-[#fffdf8] text-[#5a3e2b] hover:bg-[#fff3d6]"
			}`}
		>
			{requesting ? "启动中…" : buttonText}
		</button>
	);

	let body: ReactNode;
	switch (snapshot.status) {
		case "ready":
			body = (
				<div className="flex items-center justify-between gap-2">
					<span className="font-semibold text-emerald-800">
						本地{label}环境已就绪
						{snapshot.env?.version ? ` · ${snapshot.env.version}` : ""}
					</span>
				</div>
			);
			break;
		case "installing":
			body = (
				<div className="space-y-1.5">
					<div className="flex items-center justify-between gap-2">
						<span className="font-semibold text-[#1f5f86]">
							正在安装本地{label}环境 · {percent}%
						</span>
						{sizeLabel && (
							<span className="shrink-0 text-[10.5px] text-[#4b6b80]">预计约 {sizeLabel}</span>
						)}
					</div>
					<div className="h-1.5 w-full overflow-hidden rounded-full bg-[#d9e8f2]">
						<div
							className="h-full rounded-full bg-sky-500 transition-all"
							style={{ width: `${percent}%` }}
						/>
					</div>
					<p className="text-[10.5px] leading-snug text-[#4b6b80]">
						{snapshot.detail ||
							`正在准备本地${label}环境，可中断，重新点击安装会从已写入部分继续。`}
					</p>
				</div>
			);
			break;
		case "failed":
			body = (
				<div className="space-y-1.5">
					<div className="flex items-center justify-between gap-2">
						<span className="font-semibold text-[#a52b20]">本地{label}环境安装失败</span>
						{installButton("继续安装", "gold")}
					</div>
					<p className="text-[10.5px] leading-snug text-[#a52b20]">
						{snapshot.error || snapshot.detail || "已下载内容会保留，可点击继续安装。"}
					</p>
				</div>
			);
			break;
		case "stopped":
			body = (
				<div className="space-y-1.5">
					<div className="flex items-center justify-between gap-2">
						<span className="font-semibold text-[#8a5108]">本地{label}环境安装已停止</span>
						{installButton("继续安装", "gold")}
					</div>
					<p className="text-[10.5px] leading-snug text-[#8a5108]">
						{snapshot.detail || "已写入的文件会保留，可继续安装。"}
					</p>
				</div>
			);
			break;
		case "missing":
			body = (
				<div className="flex items-center justify-between gap-2">
					<div className="min-w-0">
						<div className="font-semibold text-[#8a5108]">
							尚未安装本地{label}环境{sizeLabel ? `（约 ${sizeLabel}）` : ""}
						</div>
						<p className="text-[10.5px] leading-snug text-[#8a5108]">
							本机模式需要单独的本地环境，安装可中断，下次点击会续传。
						</p>
					</div>
					{installButton(snapshot.env?.corrupted ? "重新安装" : "安装本地环境", "gold")}
				</div>
			);
			break;
		default:
			body = <span className="text-[#7b5d47]">正在检测本地{label}环境…</span>;
			break;
	}
	return (
		<output
			aria-label={`本地${label}环境状态`}
			className={`block rounded-xl border px-2.5 py-2 text-[11px] text-[#3e291c] ${
				BAR_TONE[snapshot.status]
			}`}
		>
			{body}
			{actionError && (
				<p role="alert" className="mt-1 text-[10.5px] text-[#a52b20]">
					{actionError}
				</p>
			)}
		</output>
	);
}
