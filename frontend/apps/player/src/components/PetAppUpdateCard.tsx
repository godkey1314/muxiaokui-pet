import {
	AppUpdateClient,
	AppUpdateController,
	PROJECT_GITHUB_REPO_URL,
	PROJECT_SHARE_COPY_TEXT,
	copyProjectTextToClipboard,
	describeUpdateSummary,
	formatUpdateBytes,
	formatUpdateVersion,
	isUpdateBusyState,
	openProjectExternalUrl,
} from "@muxiaokui/shared";
import {
	type ChangeEvent,
	useEffect,
	useMemo,
	useRef,
	useState,
	useSyncExternalStore,
} from "react";

interface PetAppUpdateCardProps {
	baseUrl: string;
}

/** Minimalist cream-styled seamless update card for Player (isolated from PetEnvPanel re-renders). */
export function PetAppUpdateCard({ baseUrl }: PetAppUpdateCardProps) {
	const [confirmingApply, setConfirmingApply] = useState(false);
	const [copiedShare, setCopiedShare] = useState(false);
	const copyTimerRef = useRef<number | null>(null);
	const patchInputRef = useRef<HTMLInputElement | null>(null);

	const controller = useMemo(
		() => new AppUpdateController(new AppUpdateClient(baseUrl)),
		[baseUrl],
	);
	const snap = useSyncExternalStore(controller.subscribe, controller.getSnapshot);

	useEffect(() => {
		controller.setVisible(true);
		return () => {
			controller.dispose();
			if (copyTimerRef.current !== null) {
				window.clearTimeout(copyTimerRef.current);
			}
		};
	}, [controller]);

	async function handleCopyShareLink() {
		const ok = await copyProjectTextToClipboard(PROJECT_SHARE_COPY_TEXT);
		if (!ok) {
			return;
		}
		setCopiedShare(true);
		if (copyTimerRef.current !== null) {
			window.clearTimeout(copyTimerRef.current);
		}
		copyTimerRef.current = window.setTimeout(() => {
			copyTimerRef.current = null;
			setCopiedShare(false);
		}, 2200);
	}

	const st = snap.status;
	const hasStaged = Boolean(st?.staged);

	useEffect(() => {
		if (!hasStaged) {
			setConfirmingApply(false);
		}
	}, [hasStaged]);

	async function handleStagePatchFile(e: ChangeEvent<HTMLInputElement>) {
		const file = e.target.files?.[0];
		e.target.value = "";
		if (file) {
			await controller.stageLocalPatch(file);
		}
	}

	const summary = describeUpdateSummary(st);
	const isBusy = snap.busy || snap.applyingRestart || Boolean(st && isUpdateBusyState(st.state));
	const hasSource = st?.hasUpdateSource ?? Boolean(st?.config.manifestUrl);
	const tipText = snap.feedback?.text ?? summary.detail;
	const tipError =
		(snap.feedback !== null && !snap.feedback.ok) ||
		(snap.feedback === null && summary.tone === "danger");

	const showAvailableBanner = Boolean(
		st?.available &&
			(st.state === "available" || st.state === "error") &&
			(!st.staged || st.staged.targetVersion !== st.available.version),
	);
	const stagedLabel =
		st?.staged && st.staged.targetVersion !== "local-patch"
			? formatUpdateVersion(st.staged.targetVersion)
			: "本地更新包";

	return (
		<div className="space-y-2 rounded-xl border border-[#5a3e2b]/18 bg-[#fffdf8] px-3 py-2.5">
			<div className="flex items-start justify-between gap-2">
				<div className="min-w-0 flex-1">
					<div className="flex items-center gap-1.5 text-[11px] font-semibold text-[#3e291c]">
						<span>软件版本</span>
						<span className="rounded-full border border-[#5a3e2b]/20 bg-[#fff5e1] px-1.5 text-[9.5px] font-bold text-[#6d4e37]">
							{st ? formatUpdateVersion(st.currentVersion) : "…"}
						</span>
					</div>
					<div
						className={
							tipError
								? "mt-0.5 break-all select-text text-[10px] font-medium leading-snug text-[#a52b20]"
								: "mt-0.5 truncate text-[10px] text-[#7b5d47]"
						}
						title={tipText}
					>
						{tipText}
					</div>
				</div>
				<div className="flex shrink-0 items-center gap-1">
					<input
						ref={patchInputRef}
						type="file"
						accept=".mkupdate,.zip"
						className="hidden"
						onChange={(e) => void handleStagePatchFile(e)}
					/>
					{st?.state === "downloading" ? (
						<button
							type="button"
							disabled={snap.busy}
							onClick={() => void controller.cancelDownload()}
							className="rounded-lg border border-[#d94b3e]/35 bg-[#ffe5e2] px-2 py-1 text-[10px] font-semibold text-[#a52b20] hover:bg-[#ffd2cd] disabled:opacity-50"
						>
							取消
						</button>
					) : (
						<>
							{hasSource && (
								<button
									type="button"
									disabled={isBusy || snap.loading}
									onClick={() => void controller.check()}
									className="rounded-lg border border-[#5a3e2b]/25 bg-[#fff6e2] px-2 py-1 text-[10px] font-semibold text-[#5a3e2b] transition hover:bg-[#ffe8be] disabled:opacity-50"
								>
									检查更新
								</button>
							)}
							<button
								type="button"
								disabled={isBusy}
								onClick={() => patchInputRef.current?.click()}
								className="rounded-lg border border-[#5a3e2b]/22 bg-white px-2 py-1 text-[10px] font-medium text-[#5a3e2b] transition hover:bg-[#f6ecda] disabled:opacity-50"
							>
								导入更新包
							</button>
						</>
					)}
				</div>
			</div>

			{st?.state === "downloading" && st.progress && (
				<div className="space-y-1">
					<div className="h-1.5 w-full overflow-hidden rounded-full bg-[#e8dcc6]">
						<div
							className="h-full rounded-full bg-[#3e9e7a] transition-all duration-300"
							style={{
								width: `${Math.max(4, Math.min(100, st.progress.percent))}%`,
							}}
						/>
					</div>
					<div className="flex justify-between text-[9.5px] text-[#7b5d47]">
						<span>{st.progress.percent}%</span>
						<span>
							{formatUpdateBytes(st.progress.downloadedBytes)} /{" "}
							{formatUpdateBytes(st.progress.totalBytes)}
						</span>
					</div>
				</div>
			)}

			{showAvailableBanner && st?.available && (
				<div className="space-y-1 rounded-lg bg-[#fff6e2] px-2.5 py-1.5 text-[10px]">
					<div className="flex items-center justify-between gap-2">
						<span className="truncate font-semibold text-[#5a3e2b]">
							新版本 {formatUpdateVersion(st.available.version)}
							{st.available.canAutoDownload
								? `（${formatUpdateBytes(st.available.totalDownloadBytes)}）`
								: ""}
						</span>
						{st.available.canAutoDownload ? (
							<button
								type="button"
								disabled={isBusy}
								onClick={() => void controller.startDownload()}
								className="pet-candy-btn pet-candy-btn-gold shrink-0 rounded-lg px-2 py-0.5 text-[10px] font-bold disabled:opacity-50"
							>
								立即下载
							</button>
						) : st.available.fallbackPageUrl ? (
							<button
								type="button"
								onClick={() => void controller.copyFallbackUrl(st.available?.fallbackPageUrl ?? "")}
								className="shrink-0 rounded-lg border border-[#5a3e2b]/25 bg-white px-2 py-0.5 text-[10px] font-semibold text-[#5a3e2b] hover:bg-[#f6ecda]"
							>
								复制下载页
							</button>
						) : null}
					</div>
					{st.available.incompatibleReason && (
						<div className="text-[9.5px] leading-snug text-[#945815]">
							{st.available.incompatibleReason}
						</div>
					)}
				</div>
			)}

			{st?.staged && (
				<div className="space-y-1.5 rounded-lg border border-[#3e9e7a]/35 bg-[#e6f7f0] px-2.5 py-2 text-[10px] text-[#1f6e50]">
					<div className="flex items-center justify-between gap-2">
						<span className="truncate font-semibold">更新已就绪（{stagedLabel}）</span>
						{!confirmingApply && (
							<button
								type="button"
								disabled={isBusy}
								onClick={() => setConfirmingApply(true)}
								className="pet-candy-btn pet-candy-btn-gold shrink-0 rounded-lg px-2 py-0.5 text-[10px] font-bold disabled:opacity-50"
							>
								{snap.applyingRestart ? "更新中…" : "重启并更新"}
							</button>
						)}
					</div>
					{st.staged.voiceDepsChanged && (
						<div className="text-[9.5px] leading-snug text-[#7e5828]">
							提示：更新后如本地语音异常，可在「语音识别 / 语音合成」页修复语音环境。
						</div>
					)}
					{confirmingApply && (
						<div className="space-y-1.5 border-t border-[#3e9e7a]/25 pt-1.5 text-[#3e291c]">
							<div>重启更新会自动保留你的聊天记忆、模型与角色设定，是否立即更新？</div>
							<div className="flex justify-end gap-1.5">
								<button
									type="button"
									onClick={() => setConfirmingApply(false)}
									className="rounded-lg border border-[#5a3e2b]/22 bg-white px-2 py-0.5 text-[10px] font-medium text-[#7b5d47]"
								>
									稍后再说
								</button>
								<button
									type="button"
									disabled={isBusy}
									onClick={() => {
										setConfirmingApply(false);
										void controller.apply("player");
									}}
									className="pet-candy-btn pet-candy-btn-gold rounded-lg px-2 py-0.5 text-[10px] font-bold disabled:opacity-50"
								>
									确认更新
								</button>
							</div>
						</div>
					)}
				</div>
			)}

			<div className="flex flex-wrap items-center justify-between gap-1.5 border-t border-[#5a3e2b]/14 pt-2 text-[10px]">
				<span className="text-[#7b5d47]">免费开源 · 欢迎分享</span>
				<div className="flex items-center gap-1">
					<button
						type="button"
						onClick={() => openProjectExternalUrl(PROJECT_GITHUB_REPO_URL)}
						className="rounded-lg border border-[#5a3e2b]/20 bg-white px-2 py-0.5 text-[10px] font-medium text-[#5a3e2b] transition hover:bg-[#f6ecda]"
					>
						GitHub 开源 ↗
					</button>
					<button
						type="button"
						onClick={() => void handleCopyShareLink()}
						className="rounded-lg border border-[#5a3e2b]/22 bg-[#fff6e2] px-2 py-0.5 text-[10px] font-semibold text-[#5a3e2b] transition hover:bg-[#ffe8be]"
					>
						{copiedShare ? "✓ 已复制短链" : "复制下载链接"}
					</button>
				</div>
			</div>
		</div>
	);
}
