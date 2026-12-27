import {
	type CompanionApiClient,
	type ModelView,
	type SensorySlot,
	type SensoryTestResult,
	formatBuiltinTtsSpeakerLabel,
	resolveActiveBuiltinTtsSpeaker,
} from "@muxiaokui/shared";
import type { ReactNode, RefObject } from "react";
import {
	benchmarkBadgeStyle,
	formatBytesCompact,
	formatSizeMB,
	formatSpeed,
} from "../../utils/modelFormat";
import { ElapsedSeconds } from "../ElapsedSeconds";
import { TtsVoiceRefGuide } from "../TtsVoiceRefGuide";
import { DEFAULT_TTS_SAMPLE_TEXT } from "../sensoryCardSupport";

export interface SensoryLocalModelCatalog {
	models: ModelView[];
	busyIds: ReadonlySet<string>;
	activeLocalModel: ModelView | null;
	anyModelDownloading: boolean;
	configuredVoice?: string;
}

export interface SensoryLocalModelStatus {
	switchingMode: boolean;
	savingApi: boolean;
	actionBusy: boolean;
	testing: boolean;
	recordingMic: boolean;
	micBusy: boolean;
	localTestDisabled: boolean;
	localTestDisabledHint?: string;
	testButtonLabel: string;
}

export interface SensoryLocalModelTestState {
	ttsSampleText: string;
	testedTtsText: string | null;
	testResult: SensoryTestResult | null;
	testError: string | null;
	testStartedAtMs: number;
	previewAudioUrl: string | null;
	playingAudio: boolean;
	audioPlayError: string | null;
	resultFocusRef: RefObject<HTMLDivElement | null>;
}

export interface SensoryLocalModelActions {
	onChangeTtsSampleText: (val: string) => void;
	onSelectLocalModel: (modelId: string) => void;
	onSelectLocalVoice?: (voice: string) => void;
	onStartDownload: (modelId: string) => void;
	onCancelDownload: (modelId: string) => void;
	onDeleteModel: (modelId: string) => void;
	onRunRealTest: () => void;
	onCancelTest: () => void;
	onTogglePlayAudio: (url?: string | null) => void;
	onVoiceRefSaved: () => void;
}

export interface SensoryLocalModelListProps {
	api: CompanionApiClient;
	slot: SensorySlot;
	catalog: SensoryLocalModelCatalog;
	status: SensoryLocalModelStatus;
	testState: SensoryLocalModelTestState;
	actions: SensoryLocalModelActions;
	sttTesterNode: ReactNode;
}

export function SensoryLocalModelList({
	api,
	slot,
	catalog,
	status,
	testState,
	actions,
	sttTesterNode,
}: SensoryLocalModelListProps) {
	const { models, busyIds, activeLocalModel, anyModelDownloading, configuredVoice } = catalog;
	const {
		switchingMode,
		savingApi,
		actionBusy,
		testing,
		recordingMic,
		micBusy,
		localTestDisabled,
		localTestDisabledHint,
		testButtonLabel,
	} = status;
	const {
		ttsSampleText,
		testedTtsText,
		testResult,
		testError,
		testStartedAtMs,
		previewAudioUrl,
		playingAudio,
		audioPlayError,
		resultFocusRef,
	} = testState;
	const {
		onChangeTtsSampleText,
		onSelectLocalModel,
		onSelectLocalVoice,
		onStartDownload,
		onCancelDownload,
		onDeleteModel,
		onRunRealTest,
		onCancelTest,
		onTogglePlayAudio,
		onVoiceRefSaved,
	} = actions;
	if (models.length === 0) {
		return (
			<div className="rounded-xl border border-[#5a3e2b]/16 bg-[#fffdf8] p-2.5 text-center text-[11px] text-[#7b5d47]">
				正在加载列表…
			</div>
		);
	}

	const showInlineLocalTts = slot === "tts" && !anyModelDownloading && Boolean(activeLocalModel);
	const showTtsVoiceRefGuide =
		slot === "tts" &&
		activeLocalModel !== null &&
		activeLocalModel.modelType !== "custom_voice" &&
		(activeLocalModel.speakers?.length ?? 0) === 0;
	const hasReadyTtsPreview = slot === "tts" && testResult?.ok === true && Boolean(previewAudioUrl);
	const normalizedSampleText = ttsSampleText.trim() || DEFAULT_TTS_SAMPLE_TEXT;
	const isTtsSampleChanged = testedTtsText !== null && normalizedSampleText !== testedTtsText;
	const activeBuiltinSpeaker = resolveActiveBuiltinTtsSpeaker(
		activeLocalModel?.speakers,
		configuredVoice,
	);

	return (
		<div className="space-y-2">
			{models.map((m) => {
				const downloading = m.download.active === true;
				const rowBusy = busyIds.has(m.id) || switchingMode || savingApi;
				const isActiveModel = activeLocalModel?.id === m.id;
				const isResumable =
					!downloading &&
					m.status !== "ready" &&
					m.download.phase === "resumable" &&
					m.download.bytesDownloaded > 0 &&
					m.download.totalBytes > 0;
				const showSwitchButton = m.status === "ready" && models.length > 1 && !isActiveModel;
				const showDeleteButton = m.status === "ready" && !m.readOnly;
				const showActionRow =
					!downloading && (m.status !== "ready" || showSwitchButton || showDeleteButton);
				return (
					<div
						key={m.id}
						className={`space-y-1.5 rounded-xl border p-2.5 transition ${
							isActiveModel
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
									{isActiveModel && (
										<span className="rounded-full bg-[#dcf5ea] px-1.5 py-0.5 text-[9.5px] font-bold text-[#1f6e50]">
											使用中
										</span>
									)}
								</div>
								<div className="mt-0.5 text-[10.5px] text-[#7b5d47]">
									{formatSizeMB(m.sizeHintMb)}
								</div>
							</div>
							{downloading ? (
								<span className="shrink-0 text-[10.5px] font-semibold text-[#944f08]">
									{m.download.phase === "verifying"
										? `校验 ${m.download.verifyPercent ?? 0}%`
										: `${m.download.percent}%`}
								</span>
							) : m.status === "ready" ? (
								<span className="shrink-0 text-[10.5px] font-semibold text-[#1f6e50]">已就绪</span>
							) : isResumable ? (
								<span className="shrink-0 text-[10.5px] font-semibold text-[#944f08]">
									已下 {m.download.percent}%
								</span>
							) : (
								<span className="shrink-0 text-[10.5px] text-[#8f715a]">
									{m.status === "corrupted" ? "文件损坏" : "未下载"}
								</span>
							)}
						</div>

						{isResumable && (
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

						{downloading && (
							<div className="space-y-1">
								<div className="h-1.5 w-full overflow-hidden rounded-full bg-[#e8dcc6]">
									<div
										className="h-full rounded-full bg-[#3e9e7a] transition-all duration-300"
										style={{
											width: `${Math.max(
												4,
												m.download.phase === "verifying"
													? (m.download.verifyPercent ?? 0)
													: m.download.percent,
											)}%`,
										}}
									/>
								</div>
								<div className="flex items-center justify-between text-[10px] text-[#7b5d47]">
									<span>
										{m.download.phase === "verifying"
											? "正在校验…"
											: formatSpeed(m.download.bytesPerSec) || "正在下载…"}
									</span>
									<button
										type="button"
										disabled={rowBusy}
										onClick={() => onCancelDownload(m.id)}
										className="font-semibold text-[#a52b20] hover:underline disabled:opacity-45"
									>
										取消
									</button>
								</div>
							</div>
						)}

						{!downloading && m.download.error && (
							<div role="alert" className="text-[10.5px] text-[#a52b20]">
								{m.download.error}
							</div>
						)}

						{showActionRow && (
							<div className="flex flex-wrap items-center justify-end gap-1.5 pt-0.5">
								{m.status === "ready" ? (
									<>
										{showSwitchButton && (
											<button
												type="button"
												disabled={actionBusy || testing || recordingMic || micBusy}
												onClick={() => onSelectLocalModel(m.id)}
												className="pet-candy-btn pet-candy-btn-gold rounded-lg px-2.5 py-0.5 text-[10.5px] font-bold disabled:opacity-45"
											>
												切换使用
											</button>
										)}
										{showDeleteButton && (
											<button
												type="button"
												disabled={rowBusy || testing || recordingMic || micBusy}
												onClick={() => onDeleteModel(m.id)}
												className="rounded-lg border border-[#5a3e2b]/20 px-2 py-0.5 text-[10.5px] text-[#7b5d47] transition hover:border-[#d94b3e]/45 hover:text-[#a52b20] disabled:opacity-45"
											>
												删除
											</button>
										)}
									</>
								) : (
									<>
										{isResumable && !m.readOnly && (
											<button
												type="button"
												disabled={rowBusy}
												onClick={() => onDeleteModel(m.id)}
												className="rounded-lg border border-[#5a3e2b]/20 px-2 py-1 text-[10.5px] text-[#7b5d47] hover:text-[#a52b20] disabled:opacity-45"
											>
												清除
											</button>
										)}
										<button
											type="button"
											disabled={rowBusy}
											onClick={() => onStartDownload(m.id)}
											className="pet-candy-btn pet-candy-btn-gold rounded-lg px-3 py-1 text-[11px] font-bold disabled:opacity-45"
										>
											{rowBusy ? "准备中…" : isResumable ? "继续下载" : "下载"}
										</button>
									</>
								)}
							</div>
						)}
					</div>
				);
			})}

			{!anyModelDownloading && activeLocalModel && slot === "stt" && (
				<div className="rounded-xl border border-[#5a3e2b]/16 bg-[#fffdf8] p-2.5">
					{sttTesterNode}
				</div>
			)}

			{showInlineLocalTts && (
				<div
					ref={!testError ? resultFocusRef : undefined}
					className="space-y-1.5 rounded-xl border border-[#5a3e2b]/16 bg-[#fffdf8] p-2.5"
				>
					{showTtsVoiceRefGuide && (
						<TtsVoiceRefGuide
							api={api}
							disabled={actionBusy || testing}
							onSaved={onVoiceRefSaved}
						/>
					)}
					{(activeLocalModel?.speakers?.length ?? 0) > 1 && onSelectLocalVoice && (
						<div className="flex items-center justify-between gap-2 rounded-lg border border-[#5a3e2b]/16 bg-[#faf2e1] px-2.5 py-1.5">
							<span className="shrink-0 text-[10.5px] font-bold text-[#5a3e2b]">内置音色</span>
							<select
								aria-label="选择内置语音合成音色"
								disabled={actionBusy || testing}
								value={activeBuiltinSpeaker}
								onChange={(e) => onSelectLocalVoice(e.target.value)}
								className="min-w-0 flex-1 rounded-md border border-[#5a3e2b]/24 bg-white px-2 py-0.5 text-[11px] font-semibold text-[#3e291c] focus:border-[#c98722] focus:outline-none disabled:opacity-50"
							>
								{(activeLocalModel?.speakers ?? []).map((spk) => (
									<option key={spk} value={spk}>
										{formatBuiltinTtsSpeakerLabel(spk)}
									</option>
								))}
							</select>
						</div>
					)}
					{!hasReadyTtsPreview && (
						<p className="text-[10px] leading-snug text-[#8a5108]">
							首次试听需加载本地声音模型，约 10~60 秒，请保持窗口开启；加载后再次试听会更快。
						</p>
					)}
					<input
						id="player-tts-local-sample"
						aria-label="语音试听文本"
						type="text"
						maxLength={200}
						value={ttsSampleText}
						onChange={(e) => onChangeTtsSampleText(e.target.value)}
						onKeyDown={(e) => {
							if (
								e.key === "Enter" &&
								!e.nativeEvent.isComposing &&
								!testing &&
								!localTestDisabled
							) {
								e.preventDefault();
								onRunRealTest();
							}
						}}
						placeholder={DEFAULT_TTS_SAMPLE_TEXT}
						className="w-full rounded-lg border border-[#5a3e2b]/24 bg-white px-2.5 py-1.5 text-[11px] text-[#3e291c] placeholder:text-[#9c826b] focus:border-[#c98722] focus:outline-none"
					/>
					<div className="flex flex-wrap items-center justify-between gap-1.5">
						<div className="flex min-w-0 flex-wrap items-center gap-1.5">
							{testResult?.ok && (
								<>
									{previewAudioUrl ? (
										<button
											type="button"
											onClick={() => onTogglePlayAudio(previewAudioUrl)}
											className="pet-candy-btn pet-candy-btn-gold rounded-lg px-2.5 py-1 text-[11px] font-bold"
										>
											{playingAudio ? "■ 停止" : "▶ 重听"}
										</button>
									) : (
										<span className="text-[10.5px] font-bold text-[#3e291c]">测试通过</span>
									)}
									<span className="text-[10.5px] font-semibold text-[#5a3e2b]">
										{`总耗时（含首次加载）${(testResult.latencyMs / 1000).toFixed(1)}s · 合成/推理耗时 ${((testResult.firstAudioMs ?? testResult.latencyMs) / 1000).toFixed(1)}s`}
									</span>
									<span
										className={`rounded-full border px-1.5 py-0.5 text-[10px] font-semibold ${benchmarkBadgeStyle(
											testResult.rating ?? "optimal",
										)}`}
									>
										{testResult.ratingLabel || "流畅"}
									</span>
								</>
							)}
							{testResult && !testResult.ok && (
								<>
									<span className="text-[10.5px] font-bold text-[#a52b20]">
										测试未通过 · {(testResult.latencyMs / 1000).toFixed(1)}s
									</span>
									<span
										className={`rounded-full border px-1.5 py-0.5 text-[10px] font-semibold ${benchmarkBadgeStyle(
											testResult.rating ?? "error",
										)}`}
									>
										{testResult.ratingLabel || "异常"}
									</span>
								</>
							)}
						</div>
						<div className="ml-auto flex shrink-0 items-center">
							{testing ? (
								<button
									type="button"
									onClick={onCancelTest}
									className="rounded-lg border border-[#c98722]/40 bg-[#fff2cc] px-2.5 py-1 text-[11px] font-semibold text-[#8a5108]"
								>
									正在加载声音模型…首次较慢，已等待 <ElapsedSeconds startedAtMs={testStartedAtMs} />{" "}
									· 取消
								</button>
							) : hasReadyTtsPreview && !isTtsSampleChanged ? (
								<button
									type="button"
									disabled={localTestDisabled}
									title={localTestDisabledHint}
									onClick={onRunRealTest}
									className="rounded-lg border border-[#5a3e2b]/24 bg-[#fffdf8] px-2.5 py-1 text-[11px] font-semibold text-[#5a3e2b] hover:bg-[#fff3d6] disabled:opacity-45"
								>
									重新生成
								</button>
							) : (
								<button
									type="button"
									disabled={localTestDisabled}
									title={localTestDisabledHint}
									onClick={onRunRealTest}
									className="pet-candy-btn pet-candy-btn-gold rounded-lg px-3 py-1 text-[11px] font-bold disabled:opacity-45"
								>
									{testButtonLabel}
								</button>
							)}
						</div>
					</div>
					{testResult && !testResult.ok && testResult.detail && (
						<div role="alert" className="text-[10.5px] leading-snug text-[#a52b20]">
							{testResult.detail}
						</div>
					)}
					{audioPlayError && (
						<div role="alert" className="text-[10.5px] text-[#a52b20]">
							{audioPlayError}
						</div>
					)}
				</div>
			)}
		</div>
	);
}
