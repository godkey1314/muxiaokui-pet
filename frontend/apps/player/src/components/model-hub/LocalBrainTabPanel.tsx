import type {
	BrainBenchmarkResult,
	DSHModelSelection,
	DSHStatusResponse,
	ModelView,
} from "@muxiaokui/shared";
import type { Dispatch, SetStateAction } from "react";
import {
	benchmarkBadgeStyle,
	formatBytesCompact,
	formatSizeMB,
	formatSpeed,
} from "../../utils/modelFormat";
import { ElapsedSeconds } from "../ElapsedSeconds";
import {
	type BrainFeedback,
	LOCAL_CTX_MAX,
	LOCAL_CTX_MIN,
	LOCAL_CTX_PRESETS,
	LOCAL_PROVIDER_ID,
	formatContextK,
} from "./modelHubTypes";

export function LocalBrainTabPanel({
	localLlmModels,
	isLocalBrainSelected,
	defaultModel,
	localBrainReady,
	startingLocalModelId,
	localStartedAtMs,
	effectiveDshStatus,
	dshProvidersReady,
	localCtxDrafts,
	setLocalCtxDrafts,
	testingBrainKey,
	benchmarks,
	busyIds,
	brainBusy,
	isLocalTransitioning,
	displayedLocalBenchmark,
	brainFeedback,
	setBrainFeedback,
	onActivateLocalLlm,
	onTestLocalBrain,
	onLocalDownload,
	onLocalCancel,
	onLocalDelete,
}: {
	localLlmModels: readonly ModelView[];
	isLocalBrainSelected: boolean;
	defaultModel: DSHModelSelection | undefined;
	localBrainReady: boolean;
	startingLocalModelId: string | null;
	localStartedAtMs: number;
	effectiveDshStatus: DSHStatusResponse | null;
	dshProvidersReady: boolean;
	localCtxDrafts: Record<string, string>;
	setLocalCtxDrafts: Dispatch<SetStateAction<Record<string, string>>>;
	testingBrainKey: string | null;
	benchmarks: Record<string, BrainBenchmarkResult>;
	busyIds: ReadonlySet<string>;
	brainBusy: boolean;
	isLocalTransitioning: boolean;
	displayedLocalBenchmark: BrainBenchmarkResult | null;
	brainFeedback: BrainFeedback | null;
	setBrainFeedback: (feedback: BrainFeedback | null) => void;
	onActivateLocalLlm: (modelId: string, requestedContextWindow?: number) => Promise<void>;
	onTestLocalBrain: (modelId: string) => Promise<void>;
	onLocalDownload: (id: string) => Promise<void>;
	onLocalCancel: (id: string) => Promise<void>;
	onLocalDelete: (id: string) => Promise<void>;
}) {
	return (
		<div className="space-y-2">
			{localLlmModels.length === 0 ? (
				<div className="rounded-xl border border-[#5a3e2b]/16 bg-[#fffdf8] px-3 py-2.5 text-center text-[11px] text-[#7b5d47]">
					正在加载列表…
				</div>
			) : (
				localLlmModels.map((m) => {
					const downloading = m.download.active === true;
					const verifying = downloading && m.download.phase === "verifying";
					const resumable =
						!downloading &&
						m.status !== "ready" &&
						m.download.phase === "resumable" &&
						m.download.bytesDownloaded > 0 &&
						m.download.totalBytes > 0;
					const isActiveModel = isLocalBrainSelected && defaultModel?.model === m.id;
					const isRunningModel = isActiveModel && localBrainReady;
					const isCardStarting = startingLocalModelId === m.id;
					const savedLocalPrefCtx = effectiveDshStatus?.localLlm?.contextWindowPrefs?.[m.id];
					const defaultLocalCtx = m.contextWindow ?? 16384;
					const effectivePersistedCtx = savedLocalPrefCtx ?? defaultLocalCtx;
					const draftCtxStr =
						m.id in localCtxDrafts ? localCtxDrafts[m.id] : String(effectivePersistedCtx);
					const trimmedDraftCtx = draftCtxStr.trim();
					const parsedDraftCtx = trimmedDraftCtx === "" ? defaultLocalCtx : Number(trimmedDraftCtx);
					const validDraftCtx =
						Number.isInteger(parsedDraftCtx) &&
						parsedDraftCtx >= LOCAL_CTX_MIN &&
						parsedDraftCtx <= LOCAL_CTX_MAX;
					const hasExplicitInvalidDraft = trimmedDraftCtx !== "" && !validDraftCtx;
					const runningRequestedCtx = isRunningModel
						? (effectiveDshStatus?.localLlm?.requestedContextWindow ??
							effectiveDshStatus?.localLlm?.contextWindow ??
							effectivePersistedCtx)
						: effectivePersistedCtx;
					const hasPendingCtxChange =
						isRunningModel && validDraftCtx && parsedDraftCtx !== runningRequestedCtx;
					const benchKey = `${LOCAL_PROVIDER_ID}/${m.id}`;
					const isTesting = testingBrainKey === benchKey;
					const bench = m.status === "ready" ? benchmarks[benchKey] : undefined;
					const rowBusy =
						busyIds.has(m.id) || brainBusy || Boolean(testingBrainKey) || isLocalTransitioning;

					return (
						<div
							key={m.id}
							className={`space-y-1.5 rounded-xl border p-2.5 transition ${
								isCardStarting
									? "border-[#c98722]/50 bg-[#fff5d8]"
									: isRunningModel
										? "border-[#3e9e7a]/50 bg-[#eefaf4]"
										: "border-[#5a3e2b]/18 bg-[#fffdf8]"
							}`}
						>
							<div className="flex items-start justify-between gap-2">
								<div className="min-w-0 flex-1">
									<div className="flex flex-wrap items-center gap-1">
										<span className="text-[11.5px] font-bold text-[#3e291c]">{m.name}</span>
										{m.recommended && (
											<span className="rounded-full bg-[#fff0c4] px-1.5 py-0.5 text-[9.5px] font-bold text-[#8a5108]">
												推荐
											</span>
										)}
									</div>
									<div className="mt-0.5 text-[10.5px] text-[#7b5d47]">
										{formatSizeMB(m.sizeHintMb)}
									</div>
								</div>
								{verifying ? (
									<span className="shrink-0 text-[10.5px] font-semibold text-[#8a5108]">
										校验 {m.download.verifyPercent ?? 0}%
									</span>
								) : downloading ? (
									<span className="shrink-0 text-[10.5px] font-semibold text-[#944f08]">
										{m.download.percent}%
									</span>
								) : isCardStarting ? (
									<span className="shrink-0 text-[10.5px] font-semibold text-[#8a5108]">
										准备中 <ElapsedSeconds startedAtMs={localStartedAtMs} prefix="" />
									</span>
								) : bench ? (
									<span
										className={`shrink-0 rounded-full border px-2 py-0.5 text-[9.5px] font-semibold ${benchmarkBadgeStyle(bench.rating)}`}
									>
										{bench.ratingLabel}
									</span>
								) : m.status === "ready" ? (
									<span className="shrink-0 text-[10.5px] font-semibold text-[#1f6e50]">
										已就绪
									</span>
								) : resumable ? (
									<span className="shrink-0 text-[10.5px] font-semibold text-[#944f08]">
										已下 {m.download.percent}%
									</span>
								) : (
									<span className="shrink-0 text-[10.5px] text-[#8f715a]">
										{m.status === "corrupted" ? "损坏" : "未下载"}
									</span>
								)}
							</div>

							{downloading && (
								<div className="space-y-1">
									<div className="h-1.5 w-full overflow-hidden rounded-full bg-[#e8dcc6]">
										<div
											className="h-full rounded-full bg-[#3e9e7a] transition-all duration-300"
											style={{
												width: `${Math.max(
													4,
													verifying ? (m.download.verifyPercent ?? 0) : m.download.percent,
												)}%`,
											}}
										/>
									</div>
									<div className="flex items-center justify-between text-[10px] text-[#7b5d47]">
										<span>
											{verifying ? "正在校验…" : formatSpeed(m.download.bytesPerSec) || "正在下载…"}
										</span>
										<button
											type="button"
											disabled={busyIds.has(m.id)}
											onClick={() => void onLocalCancel(m.id)}
											className="font-semibold text-[#a52b20] hover:underline disabled:opacity-45"
										>
											取消
										</button>
									</div>
								</div>
							)}

							{resumable && (
								<div className="space-y-1">
									<div className="h-1.5 w-full overflow-hidden rounded-full bg-[#e8dcc6]">
										<div
											className="h-full rounded-full bg-[#c98722]"
											style={{ width: `${m.download.percent}%` }}
										/>
									</div>
									<div className="text-[10px] text-[#7b5d47]">
										已下载 {formatBytesCompact(m.download.bytesDownloaded)} /{" "}
										{formatBytesCompact(m.download.totalBytes)}
									</div>
								</div>
							)}

							{!downloading && m.download.error && (
								<div role="alert" className="text-[10.5px] text-[#a52b20]">
									{m.download.error}
								</div>
							)}

							{!downloading && (
								<div className="flex flex-wrap items-center justify-between gap-1.5 pt-0.5">
									{m.status === "ready" ? (
										<>
											<div className="flex items-center gap-1.5">
												<button
													type="button"
													disabled={
														rowBusy ||
														(isRunningModel && !hasPendingCtxChange) ||
														!dshProvidersReady
													}
													onClick={() => {
														if (hasExplicitInvalidDraft) {
															setBrainFeedback({
																ok: false,
																text: "记忆长度请在 8K ~ 256K 之间选择",
															});
															return;
														}
														void onActivateLocalLlm(m.id, parsedDraftCtx);
													}}
													className={`rounded-lg px-2.5 py-0.5 text-[10.5px] font-bold transition disabled:opacity-50 ${
														isRunningModel && !hasPendingCtxChange
															? "border border-[#3e9e7a]/40 bg-[#dcf5ea] text-[#1f6e50]"
															: isCardStarting
																? "border border-[#c98722]/40 bg-[#fff0c4] text-[#8a5108]"
																: "pet-candy-btn pet-candy-btn-gold"
													}`}
												>
													{isCardStarting
														? "准备中…"
														: hasPendingCtxChange
															? "应用重启"
															: isRunningModel
																? "使用中"
																: isActiveModel
																	? "重启"
																	: "启用"}
												</button>
												<button
													type="button"
													disabled={rowBusy}
													onClick={() => void onTestLocalBrain(m.id)}
													className="rounded-lg border border-[#5a3e2b]/22 bg-[#fff6e2] px-2 py-0.5 text-[10.5px] font-semibold text-[#5a3e2b] hover:bg-[#ffe8be] disabled:opacity-45"
												>
													{isTesting ? "测试中…" : "测速"}
												</button>
											</div>
											<button
												type="button"
												disabled={rowBusy}
												onClick={() => void onLocalDelete(m.id)}
												className="text-[10.5px] text-[#7b5d47] hover:text-[#a52b20] disabled:opacity-45"
											>
												删除
											</button>
										</>
									) : resumable ? (
										<>
											<button
												type="button"
												disabled={busyIds.has(m.id)}
												onClick={() => void onLocalDownload(m.id)}
												className="pet-candy-btn pet-candy-btn-gold flex-1 rounded-lg py-1 text-[11px] font-bold disabled:opacity-45"
											>
												继续下载
											</button>
											<button
												type="button"
												disabled={busyIds.has(m.id)}
												onClick={() => void onLocalDelete(m.id)}
												className="rounded-lg border border-[#5a3e2b]/20 px-2.5 py-1 text-[10.5px] text-[#7b5d47] hover:text-[#a52b20] disabled:opacity-45"
											>
												清除
											</button>
										</>
									) : (
										<button
											type="button"
											disabled={busyIds.has(m.id)}
											onClick={() => void onLocalDownload(m.id)}
											className="pet-candy-btn pet-candy-btn-gold w-full rounded-lg py-1 text-[11px] font-bold disabled:opacity-45"
										>
											{m.status === "corrupted" ? "重新下载" : "下载"}
										</button>
									)}
								</div>
							)}
							{!downloading && m.status === "ready" && (
								<details className="rounded-lg border border-[#5a3e2b]/12 bg-[#f8f0e0]/60 px-2 py-1">
									<summary className="cursor-pointer select-none text-[10.5px] font-medium text-[#7b5d47]">
										记忆长度（
										{formatContextK(validDraftCtx ? parsedDraftCtx : effectivePersistedCtx)}）
									</summary>
									<div className="mt-1.5 flex flex-wrap items-center gap-1">
										{LOCAL_CTX_PRESETS.map((preset) => {
											const selectedPreset = validDraftCtx && parsedDraftCtx === preset.value;
											return (
												<button
													key={preset.value}
													type="button"
													disabled={rowBusy}
													aria-pressed={selectedPreset}
													onClick={() => {
														setLocalCtxDrafts((prev) => ({
															...prev,
															[m.id]: String(preset.value),
														}));
														void onActivateLocalLlm(m.id, preset.value);
													}}
													className={`rounded-md border px-2 py-0.5 text-[10.5px] font-semibold transition disabled:opacity-45 ${
														selectedPreset
															? "border-[#5a3e2b] bg-[#f8d274] text-[#3e291c]"
															: "border-[#5a3e2b]/20 bg-[#fffdf8] text-[#7b5d47] hover:text-[#3e291c]"
													}`}
												>
													{preset.label}
												</button>
											);
										})}
									</div>
								</details>
							)}
						</div>
					);
				})
			)}

			{displayedLocalBenchmark && (
				<div className="space-y-1 rounded-xl border border-[#5a3e2b]/18 bg-[#fffdf8] p-2.5 text-[11px]">
					<div className="flex items-center justify-between gap-2">
						<span className="font-bold text-[#3e291c]">
							{displayedLocalBenchmark.ok
								? `响应 ${(displayedLocalBenchmark.ttftMs / 1000).toFixed(1)}s`
								: "测试未通过"}
						</span>
						<span
							className={`rounded-full border px-2 py-0.5 text-[9.5px] font-semibold ${benchmarkBadgeStyle(displayedLocalBenchmark.rating)}`}
						>
							{displayedLocalBenchmark.ratingLabel}
						</span>
					</div>
					{displayedLocalBenchmark.replyPreview && (
						<p className="rounded-lg bg-[#f6ecda]/70 px-2 py-1 text-[10.5px] text-[#5a3e2b]">
							「{displayedLocalBenchmark.replyPreview}」
						</p>
					)}
				</div>
			)}

			{brainFeedback && (
				<output
					className={`block text-[11px] font-medium ${brainFeedback.ok ? "text-[#1f6e50]" : "text-[#a52b20]"}`}
				>
					{brainFeedback.text}
				</output>
			)}
		</div>
	);
}
