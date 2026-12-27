import {
	AppUpdateController,
	PROJECT_DOWNLOAD_SHORT_URL,
	PROJECT_GITHUB_REPO_URL,
	PROJECT_SHARE_COPY_TEXT,
	type UpdateRelaunchMode,
	copyProjectTextToClipboard,
	describeUpdateSummary,
	formatUpdateBytes,
	formatUpdateComponentLabel,
	formatUpdateTimestamp,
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
import { useConfirm } from "./StudioConfirmDialog";
import { ZineButton, ZineCard, ZineProgress, ZineStamp, type ZineTone } from "./ZineUI";

interface AppUpdatePanelProps {
	visible: boolean;
}

const RELAUNCH_OPTIONS: ReadonlyArray<{ value: UpdateRelaunchMode; label: string }> = [
	{ value: "auto", label: "自动恢复当前打开的窗口" },
	{ value: "both", label: "确保同时重开桌宠与后台" },
	{ value: "studio", label: "确保重开管理后台（保留已开桌宠）" },
	{ value: "player", label: "确保重开桌宠端（保留已开后台）" },
];

function mapTone(tone: ReturnType<typeof describeUpdateSummary>["tone"]): ZineTone {
	return tone === "idle" ? "neutral" : tone;
}

export function AppUpdatePanel({ visible }: AppUpdatePanelProps) {
	const controller = useMemo(() => new AppUpdateController(), []);
	const snap = useSyncExternalStore(controller.subscribe, controller.getSnapshot);
	const confirm = useConfirm();

	const [relaunchMode, setRelaunchMode] = useState<UpdateRelaunchMode>("auto");
	const [copiedShare, setCopiedShare] = useState(false);
	const copyTimerRef = useRef<number | null>(null);
	const fileInputRef = useRef<HTMLInputElement | null>(null);

	useEffect(() => {
		controller.setVisible(visible);
		return () => controller.setVisible(false);
	}, [controller, visible]);

	useEffect(
		() => () => {
			controller.dispose();
			if (copyTimerRef.current !== null) {
				window.clearTimeout(copyTimerRef.current);
			}
		},
		[controller],
	);

	async function handleCopyShareShortUrl() {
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

	const status = snap.status;
	const summary = describeUpdateSummary(status);
	const hasSource = status?.hasUpdateSource ?? Boolean(status?.config.manifestUrl);
	const busy =
		snap.busy || snap.applyingRestart || Boolean(status && isUpdateBusyState(status.state));

	async function handlePickLocalPatch(e: ChangeEvent<HTMLInputElement>) {
		const file = e.target.files?.[0];
		e.target.value = "";
		if (file) {
			await controller.stageLocalPatch(file);
		}
	}

	async function handleApply() {
		if (!status?.staged) {
			return;
		}
		const targetLabel =
			status.staged.targetVersion && status.staged.targetVersion !== "local-patch"
				? formatUpdateVersion(status.staged.targetVersion)
				: "本地更新包";
		const ok = await confirm({
			title: `重启并更新（${targetLabel}）`,
			message:
				"更新前会自动备份数据，不会影响你的聊天记忆、模型、角色包与语音设置。若新版启动异常将自动回滚。确认立即重启并更新吗？",
			confirmLabel: "重启并更新",
			tone: "warning",
		});
		if (ok) {
			await controller.apply(relaunchMode);
		}
	}

	return (
		<div className="space-y-5">
			{snap.feedback && (
				<div
					role={snap.feedback.ok ? "status" : "alert"}
					className="flex flex-wrap items-center justify-between gap-2 rounded-xl px-4 py-2.5 text-xs font-bold"
					style={{
						background: snap.feedback.ok
							? "var(--color-success-light)"
							: "var(--color-danger-light)",
						color: snap.feedback.ok ? "var(--color-success-text)" : "var(--color-danger-text)",
						border: `1.5px solid ${snap.feedback.ok ? "var(--color-success)" : "var(--color-danger)"}`,
					}}
				>
					<span className="break-all">{snap.feedback.text}</span>
					<button
						type="button"
						onClick={() => controller.clearFeedback()}
						className="rounded px-2 py-0.5 text-[11px] opacity-75 hover:opacity-100"
					>
						关闭
					</button>
				</div>
			)}

			<ZineCard
				title="软件版本与更新"
				subtitle="自动保留你的聊天记忆、模型、角色包、小游戏与语音设置"
				headerRight={
					<div className="flex flex-wrap items-center gap-2">
						<ZineStamp tone={mapTone(summary.tone)} label={summary.badge} />
						<input
							ref={fileInputRef}
							type="file"
							accept=".mkupdate,.zip"
							className="hidden"
							onChange={(e) => void handlePickLocalPatch(e)}
						/>
						<ZineButton
							variant="default"
							size="sm"
							disabled={busy}
							onClick={() => fileInputRef.current?.click()}
						>
							{status?.state === "staging" ? "正在校验..." : "导入本地更新包"}
						</ZineButton>
						{hasSource && (
							<ZineButton
								variant="primary"
								size="sm"
								disabled={busy || snap.loading}
								onClick={() => void controller.check()}
							>
								{status?.state === "checking" ? "检查中..." : "检查更新"}
							</ZineButton>
						)}
					</div>
				}
			>
				<div className="space-y-4 text-xs">
					<div className="zine-clean-paper flex flex-wrap items-center justify-between gap-3 p-3.5">
						<div className="space-y-1">
							<div className="flex flex-wrap items-center gap-2">
								<span className="text-sm font-extrabold">
									当前版本：{formatUpdateVersion(status?.currentVersion)}
								</span>
								{status?.binaryVersion && status.binaryVersion !== status.currentVersion && (
									<span className="text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
										（内核 {formatUpdateVersion(status.binaryVersion)}）
									</span>
								)}
								{status?.channel && <ZineStamp tone="neutral" label={status.channel} />}
								{status?.commit && status.commit !== "unknown" && (
									<span
										className="font-mono text-[11px]"
										style={{ color: "var(--zine-paper-fg-3)" }}
									>
										{status.commit}
									</span>
								)}
							</div>
							<p style={{ color: "var(--zine-paper-fg-2)" }}>{summary.detail}</p>
						</div>
						<div className="flex flex-wrap items-center gap-4">
							{status?.lastCheckedAt && (
								<span className="text-[11px]" style={{ color: "var(--zine-paper-fg-3)" }}>
									最近检查：{formatUpdateTimestamp(status.lastCheckedAt)}
								</span>
							)}
							{hasSource && (
								<label className="flex items-center gap-1.5 font-semibold">
									<input
										type="checkbox"
										checked={status?.config.autoCheck ?? true}
										disabled={!status || snap.savingConfig || snap.applyingRestart}
										onChange={(e) => void controller.setAutoCheck(e.target.checked)}
									/>
									<span>自动检查更新</span>
								</label>
							)}
						</div>
					</div>

					{status?.state === "downloading" && status.progress && (
						<div className="zine-clean-paper space-y-2.5 p-3.5">
							<ZineProgress
								percent={status.progress.percent}
								labelLeft={status.progress.detail || "正在下载更新..."}
								labelRight={`${formatUpdateBytes(status.progress.downloadedBytes)} / ${formatUpdateBytes(status.progress.totalBytes)}（${status.progress.percent}%）`}
							/>
							<div className="flex justify-end">
								<ZineButton
									variant="danger"
									size="sm"
									disabled={snap.busy}
									onClick={() => void controller.cancelDownload()}
								>
									取消下载
								</ZineButton>
							</div>
						</div>
					)}

					{status?.available &&
						(!status.staged || status.staged.targetVersion !== status.available.version) && (
							<div className="zine-clean-paper space-y-3 p-3.5">
								<div className="flex flex-wrap items-center justify-between gap-2">
									<div className="flex flex-wrap items-center gap-2">
										<span className="text-sm font-extrabold">
											发现新版本：{formatUpdateVersion(status.available.version)}
										</span>
										<span className="text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
											大小 {formatUpdateBytes(status.available.totalDownloadBytes)}
										</span>
									</div>
									<div className="flex flex-wrap items-center gap-2">
										{status.available.fallbackPageUrl && (
											<ZineButton
												variant="default"
												size="sm"
												onClick={() =>
													void controller.copyFallbackUrl(status.available?.fallbackPageUrl ?? "")
												}
											>
												复制发布页地址
											</ZineButton>
										)}
										{status.available.canAutoDownload && (
											<ZineButton
												variant="primary"
												size="sm"
												disabled={busy}
												onClick={() => void controller.startDownload()}
											>
												下载更新
											</ZineButton>
										)}
									</div>
								</div>
								{status.available.incompatibleReason && (
									<p className="font-semibold" style={{ color: "var(--color-warning-text)" }}>
										兼容性提示：{status.available.incompatibleReason}
									</p>
								)}
								{status.available.changelog && (
									<pre
										className="max-h-36 overflow-y-auto whitespace-pre-wrap rounded-lg p-2.5 font-sans text-[11px] leading-relaxed"
										style={{ background: "var(--color-cream-100)" }}
									>
										{status.available.changelog}
									</pre>
								)}
								{status.available.voiceDepsChanged && (
									<p className="font-semibold" style={{ color: "var(--color-warning-text)" }}>
										提示：新版本语音依赖有调整，更新完成后如本地语音异常可在「运行组件」执行一次修复。
									</p>
								)}
							</div>
						)}

					{status?.staged && (
						<div
							className="space-y-3 rounded-xl p-4"
							style={{
								background: "var(--color-success-light)",
								border: "1.5px solid var(--color-success)",
							}}
						>
							<div className="flex flex-wrap items-center justify-between gap-3">
								<div className="space-y-1">
									<div
										className="text-sm font-extrabold"
										style={{ color: "var(--color-success-text)" }}
									>
										更新已就绪（{formatUpdateVersion(status.staged.targetVersion)}）
									</div>
									<div className="text-[11px]" style={{ color: "var(--color-success-text)" }}>
										包含内容：{status.staged.components.map(formatUpdateComponentLabel).join("、")}
									</div>
									{status.staged.voiceDepsChanged && (
										<div
											className="text-[11px] font-semibold"
											style={{ color: "var(--color-warning-text)" }}
										>
											提示：该更新包含语音依赖调整，更新后如本地语音异常请在「运行组件」执行一次修复。
										</div>
									)}
								</div>
								<div className="flex flex-wrap items-center gap-2">
									<label htmlFor="studio-update-relaunch-mode" className="text-[11px] font-bold">
										更新后：
									</label>
									<select
										id="studio-update-relaunch-mode"
										value={relaunchMode}
										disabled={busy}
										onChange={(e) => setRelaunchMode(e.target.value as UpdateRelaunchMode)}
										className="rounded-lg border px-2 py-1 text-[11px]"
										style={{
											background: "var(--theme-field-bg)",
											color: "var(--zine-paper-fg)",
											borderColor: "var(--zine-ink-border)",
										}}
									>
										{RELAUNCH_OPTIONS.map((opt) => (
											<option key={opt.value} value={opt.value}>
												{opt.label}
											</option>
										))}
									</select>
									<ZineButton
										variant="primary"
										size="sm"
										disabled={busy}
										onClick={() => void handleApply()}
									>
										{snap.applyingRestart ? "正在重启更新..." : "重启并更新"}
									</ZineButton>
								</div>
							</div>
						</div>
					)}

					{status?.lastResult && (
						<div className="zine-clean-paper flex flex-wrap items-center justify-between gap-2 p-3 text-[11px]">
							<div className="flex flex-wrap items-center gap-2">
								<ZineStamp
									tone={
										status.lastResult.status === "succeeded"
											? "success"
											: status.lastResult.status === "rolled_back"
												? "warning"
												: "danger"
									}
									label={`上次更新：${
										status.lastResult.status === "succeeded"
											? "成功"
											: status.lastResult.status === "rolled_back"
												? "已自动回滚"
												: "失败"
									}`}
								/>
								<span>
									{formatUpdateVersion(status.lastResult.fromVersion)} →{" "}
									{formatUpdateVersion(status.lastResult.targetVersion)}
									{status.lastResult.message ? ` · ${status.lastResult.message}` : ""}
								</span>
							</div>
							<span style={{ color: "var(--zine-paper-fg-3)" }}>
								{formatUpdateTimestamp(status.lastResult.finishedAt)}
							</span>
						</div>
					)}

					<div className="zine-clean-paper flex flex-wrap items-center justify-between gap-3 p-3.5">
						<div className="space-y-1">
							<div className="flex flex-wrap items-center gap-2">
								<span className="font-extrabold">开源仓库与官方高速下载</span>
								<ZineStamp tone="info" label="免费开源 · 禁止商用" />
							</div>
							<div
								className="space-y-0.5 select-text text-[11px]"
								style={{ color: "var(--zine-paper-fg-2)" }}
							>
								<div>开源地址：{PROJECT_GITHUB_REPO_URL}</div>
								<div>安装包下载短链：{PROJECT_DOWNLOAD_SHORT_URL}</div>
							</div>
						</div>
						<div className="flex flex-wrap items-center gap-2">
							<ZineButton
								variant="default"
								size="sm"
								onClick={() => openProjectExternalUrl(PROJECT_GITHUB_REPO_URL)}
							>
								打开 GitHub 仓库 ↗
							</ZineButton>
							<ZineButton
								variant="default"
								size="sm"
								onClick={() => void handleCopyShareShortUrl()}
							>
								{copiedShare ? "✓ 已复制分享短链" : "复制分享下载短链"}
							</ZineButton>
						</div>
					</div>
				</div>
			</ZineCard>
		</div>
	);
}
