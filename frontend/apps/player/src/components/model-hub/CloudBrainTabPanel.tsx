import type {
	BrainBenchmarkResult,
	DSHModelEntry,
	DSHModelReasoning,
	DSHProviderView,
} from "@muxiaokui/shared";
import { benchmarkBadgeStyle } from "../../utils/modelFormat";
import { ModelReasoningControl, ModelReasoningEffortsEditor } from "../ModelReasoningControls";
import {
	CLOUD_CTX_MAX,
	CLOUD_CTX_MIN,
	CLOUD_MAX_TOKENS_MAX,
	CLOUD_MAX_TOKENS_MIN,
} from "../cloudBrainDraft";
import type { ReasoningEffortRow, ReasoningLevelConstraints } from "../modelReasoning";
import { type BrainFeedback, LOCAL_PROVIDER_ID, friendlyProviderName } from "./modelHubTypes";

export function CloudBrainTabPanel({
	sortedProviders,
	isDshStarting,
	dshProvidersReady,
	selectedProviderId,
	selectedProvider,
	customMode,
	onToggleCustomMode,
	onSelectProvider,
	customRouteId,
	onChangeCustomRouteId,
	providerApiProtocol,
	onChangeProviderApiProtocol,
	providerBaseUrl,
	onChangeProviderBaseUrl,
	providerApiKey,
	onChangeProviderApiKey,
	providerClearKey,
	onChangeProviderClearKey,
	candidateModels,
	selectedModelId,
	onSelectModel,
	manualModelId,
	onChangeManualModelId,
	cloudContextWindowInput,
	onChangeCloudContextWindowInput,
	cloudMaxTokensInput,
	onChangeCloudMaxTokensInput,
	reasoningMeta,
	reasoningConstraints,
	effortSelectValue,
	onChangeReasoningEffortDraft,
	reasoningEffortsDraft,
	onChangeReasoningEffortsRows,
	loadingModels,
	brainBusy,
	savingBrain,
	removingBrain,
	testingBrainKey,
	isAnyLocalStarting,
	restartingDsh,
	activeCloudTargetProvider,
	activeCloudModelForTest,
	isCloudDraftDirty,
	displayedCloudBenchmark,
	brainFeedback,
	onFetchBrainModels,
	onSaveAndActivateBrain,
	onRemoveBrainProvider,
	onRestartDsh,
	onTestCloudBrain,
}: {
	sortedProviders: readonly DSHProviderView[];
	isDshStarting: boolean;
	dshProvidersReady: boolean;
	selectedProviderId: string;
	selectedProvider: DSHProviderView | null;
	customMode: boolean;
	onToggleCustomMode: () => void;
	onSelectProvider: (providerId: string) => void;
	customRouteId: string;
	onChangeCustomRouteId: (next: string) => void;
	providerApiProtocol: string;
	onChangeProviderApiProtocol: (next: string) => void;
	providerBaseUrl: string;
	onChangeProviderBaseUrl: (next: string) => void;
	providerApiKey: string;
	onChangeProviderApiKey: (next: string) => void;
	providerClearKey: boolean;
	onChangeProviderClearKey: (next: boolean) => void;
	candidateModels: readonly DSHModelEntry[];
	selectedModelId: string;
	onSelectModel: (modelId: string) => void;
	manualModelId: string;
	onChangeManualModelId: (next: string) => void;
	cloudContextWindowInput: string;
	onChangeCloudContextWindowInput: (next: string) => void;
	cloudMaxTokensInput: string;
	onChangeCloudMaxTokensInput: (next: string) => void;
	reasoningMeta: DSHModelReasoning | undefined;
	reasoningConstraints: ReasoningLevelConstraints;
	effortSelectValue: string;
	onChangeReasoningEffortDraft: (next: string | null) => void;
	reasoningEffortsDraft: ReasoningEffortRow[] | null;
	onChangeReasoningEffortsRows: (rows: ReasoningEffortRow[] | null) => void;
	loadingModels: boolean;
	brainBusy: boolean;
	savingBrain: boolean;
	removingBrain: boolean;
	testingBrainKey: string | null;
	isAnyLocalStarting: boolean;
	restartingDsh: boolean;
	activeCloudTargetProvider: string;
	activeCloudModelForTest: string;
	isCloudDraftDirty: boolean;
	displayedCloudBenchmark: BrainBenchmarkResult | null;
	brainFeedback: BrainFeedback | null;
	onFetchBrainModels: () => Promise<void>;
	onSaveAndActivateBrain: (e: React.FormEvent<HTMLFormElement>) => Promise<void>;
	onRemoveBrainProvider: () => Promise<void>;
	onRestartDsh: () => Promise<void>;
	onTestCloudBrain: () => Promise<void>;
}) {
	return (
		<form onSubmit={onSaveAndActivateBrain} className="space-y-2">
			<div className="space-y-1">
				<div className="flex items-center justify-between gap-2">
					<label
						htmlFor={customMode ? "player-dsh-custom-id" : "player-dsh-provider"}
						className="text-[11px] font-semibold text-[#5a3e2b]"
					>
						服务商
					</label>
					<button
						type="button"
						onClick={onToggleCustomMode}
						className="text-[10.5px] font-semibold text-[#944f08] hover:underline"
					>
						{customMode ? "选择内置" : "+ 自定义地址"}
					</button>
				</div>

				{customMode ? (
					<div className="space-y-1.5">
						<input
							id="player-dsh-custom-id"
							type="text"
							value={customRouteId}
							onChange={(e) => onChangeCustomRouteId(e.target.value)}
							placeholder="名称标识（如 custom）"
							className="w-full rounded-lg border border-[#5a3e2b]/24 bg-white px-2.5 py-1.5 text-[11px] text-[#3e291c] placeholder:text-[#9c826b] focus:border-[#c98722] focus:outline-none"
						/>
						<select
							id="player-dsh-protocol"
							aria-label="接口格式"
							value={providerApiProtocol}
							onChange={(e) => onChangeProviderApiProtocol(e.target.value)}
							className="w-full rounded-lg border border-[#5a3e2b]/24 bg-white px-2.5 py-1.5 text-[11px] text-[#3e291c] focus:border-[#c98722] focus:outline-none"
						>
							<option value="openai-completions">OpenAI 通用格式（最常用）</option>
							<option value="openai-responses">OpenAI Responses</option>
							<option value="anthropic-messages">Anthropic Claude</option>
							<option value="google-generative-ai">Google Gemini</option>
						</select>
						<input
							id="player-dsh-custom-baseurl"
							type="text"
							value={providerBaseUrl}
							onChange={(e) => onChangeProviderBaseUrl(e.target.value)}
							placeholder="接口地址，如 https://api.example.com/v1"
							className="w-full rounded-lg border border-[#5a3e2b]/24 bg-white px-2.5 py-1.5 text-[11px] text-[#3e291c] placeholder:text-[#9c826b] focus:border-[#c98722] focus:outline-none"
						/>
					</div>
				) : (
					<select
						id="player-dsh-provider"
						value={sortedProviders.length === 0 ? "" : selectedProviderId}
						onChange={(e) => onSelectProvider(e.target.value)}
						className="w-full rounded-lg border border-[#5a3e2b]/24 bg-white px-2.5 py-1.5 text-[11px] text-[#3e291c] focus:border-[#c98722] focus:outline-none"
					>
						{sortedProviders.length === 0 && (
							<option value="" disabled>
								{isDshStarting ? "正在准备…" : "等待连接…"}
							</option>
						)}
						{sortedProviders.map((p) => (
							<option key={p.id} value={p.id}>
								{friendlyProviderName(p)}
								{p.hasApiKey ? " ✓" : ""}
							</option>
						))}
					</select>
				)}
			</div>

			<div className="space-y-1">
				<label htmlFor="player-dsh-key" className="block text-[11px] font-semibold text-[#5a3e2b]">
					密钥（{!customMode && selectedProvider?.hasApiKey ? "已填 · 留空不变" : "仅存本机"}）
				</label>
				<input
					id="player-dsh-key"
					type="password"
					autoComplete="new-password"
					value={providerApiKey}
					onChange={(e) => {
						onChangeProviderApiKey(e.target.value);
						if (e.target.value.length > 0 && providerClearKey) {
							onChangeProviderClearKey(false);
						}
					}}
					placeholder={
						!customMode && selectedProvider?.hasApiKey ? "留空保持原密钥" : "粘贴 sk-... 密钥"
					}
					className="w-full rounded-lg border border-[#5a3e2b]/24 bg-white px-2.5 py-1.5 text-[11px] text-[#3e291c] placeholder:text-[#9c826b] focus:border-[#c98722] focus:outline-none"
				/>
				{!customMode && selectedProvider?.hasApiKey && (
					<label className="flex cursor-pointer items-center gap-1.5 text-[10.5px] text-[#7b5d47]">
						<input
							type="checkbox"
							checked={providerClearKey}
							onChange={(e) => {
								onChangeProviderClearKey(e.target.checked);
								if (e.target.checked) {
									onChangeProviderApiKey("");
								}
							}}
							className="accent-[#c98722]"
						/>
						保存时清除密钥
					</label>
				)}
			</div>

			<div className="space-y-1">
				<div className="flex items-center justify-between gap-2">
					<label htmlFor="player-dsh-model" className="text-[11px] font-semibold text-[#5a3e2b]">
						对话模型
					</label>
					<button
						type="button"
						disabled={loadingModels || !dshProvidersReady}
						onClick={() => void onFetchBrainModels()}
						className="text-[10.5px] font-semibold text-[#944f08] hover:underline disabled:opacity-45"
					>
						{loadingModels ? "刷新中…" : "刷新列表"}
					</button>
				</div>

				{candidateModels.length > 0 ? (
					<select
						id="player-dsh-model"
						value={selectedModelId}
						onChange={(e) => onSelectModel(e.target.value)}
						className="w-full rounded-lg border border-[#5a3e2b]/24 bg-white px-2.5 py-1.5 text-[11px] text-[#3e291c] focus:border-[#c98722] focus:outline-none"
					>
						{candidateModels.map((m) => (
							<option key={m.id} value={m.id}>
								{m.name && m.name !== m.id ? `${m.name}` : m.id}
							</option>
						))}
					</select>
				) : (
					<input
						id="player-dsh-model"
						type="text"
						value={manualModelId}
						onChange={(e) => onChangeManualModelId(e.target.value)}
						placeholder={loadingModels ? "加载中…" : "如 deepseek-chat"}
						className="w-full rounded-lg border border-[#5a3e2b]/24 bg-white px-2.5 py-1.5 text-[11px] text-[#3e291c] placeholder:text-[#9c826b] focus:border-[#c98722] focus:outline-none"
					/>
				)}
			</div>

			{reasoningMeta && reasoningMeta.efforts.length > 0 && (
				<ModelReasoningControl
					reasoning={reasoningMeta}
					value={effortSelectValue}
					onChange={onChangeReasoningEffortDraft}
					disabled={brainBusy}
				/>
			)}

			<details className="rounded-xl border border-[#5a3e2b]/14 bg-[#f8f0e0]/50 px-2.5 py-1.5">
				<summary className="cursor-pointer select-none text-[10.5px] font-medium text-[#7b5d47]">
					更多设置
				</summary>
				<div className="mt-2 space-y-1.5">
					{!customMode && (
						<input
							id="player-dsh-baseurl"
							type="text"
							value={providerBaseUrl}
							onChange={(e) => onChangeProviderBaseUrl(e.target.value)}
							placeholder={selectedProvider?.defaultBaseUrl || "自定义地址（留空默认）"}
							className="w-full rounded-lg border border-[#5a3e2b]/22 bg-white px-2 py-1 text-[11px] text-[#3e291c] placeholder:text-[#9c826b] focus:border-[#c98722] focus:outline-none"
						/>
					)}
					{candidateModels.length > 0 && (
						<input
							id="player-dsh-manual-model"
							type="text"
							value={manualModelId}
							onChange={(e) => onChangeManualModelId(e.target.value)}
							placeholder="手动填写模型名（可选）"
							className="w-full rounded-lg border border-[#5a3e2b]/22 bg-white px-2 py-1 text-[11px] text-[#3e291c] placeholder:text-[#9c826b] focus:border-[#c98722] focus:outline-none"
						/>
					)}
					<div className="grid grid-cols-2 gap-1.5">
						<input
							id="player-dsh-ctx-window"
							type="number"
							min={CLOUD_CTX_MIN}
							max={CLOUD_CTX_MAX}
							step={1024}
							value={cloudContextWindowInput}
							onChange={(e) => onChangeCloudContextWindowInput(e.target.value)}
							placeholder="记忆上限（可选）"
							className="w-full rounded-lg border border-[#5a3e2b]/22 bg-white px-2 py-1 text-[10.5px] text-[#3e291c] placeholder:text-[#9c826b] focus:border-[#c98722] focus:outline-none"
						/>
						<input
							id="player-dsh-max-tokens"
							type="number"
							min={CLOUD_MAX_TOKENS_MIN}
							max={CLOUD_MAX_TOKENS_MAX}
							step={256}
							value={cloudMaxTokensInput}
							onChange={(e) => onChangeCloudMaxTokensInput(e.target.value)}
							placeholder="单次字数（可选）"
							className="w-full rounded-lg border border-[#5a3e2b]/22 bg-white px-2 py-1 text-[10.5px] text-[#3e291c] placeholder:text-[#9c826b] focus:border-[#c98722] focus:outline-none"
						/>
					</div>
					{(customMode || (selectedProvider?.settingsPath?.length ?? 0) > 0) && (
						<ModelReasoningEffortsEditor
							rows={reasoningEffortsDraft}
							constraints={reasoningConstraints}
							disabled={brainBusy}
							onChange={onChangeReasoningEffortsRows}
						/>
					)}
					<div className="flex items-center justify-between pt-0.5 text-[10.5px]">
						<button
							type="button"
							disabled={restartingDsh}
							onClick={() => void onRestartDsh()}
							className="font-medium text-[#7b5d47] hover:text-[#3e291c] hover:underline disabled:opacity-45"
						>
							{restartingDsh ? "重启中…" : "重启对话"}
						</button>
						{!customMode &&
							selectedProvider?.configured &&
							(selectedProvider.settingsPath ?? []).length > 0 && (
								<button
									type="button"
									disabled={
										brainBusy ||
										Boolean(testingBrainKey) ||
										isAnyLocalStarting ||
										!dshProvidersReady
									}
									onClick={() => void onRemoveBrainProvider()}
									className="font-medium text-[#a52b20] hover:underline disabled:opacity-45"
								>
									{removingBrain ? "移除中…" : "移除配置"}
								</button>
							)}
					</div>
				</div>
			</details>

			{displayedCloudBenchmark && (
				<div className="space-y-1 rounded-xl border border-[#5a3e2b]/18 bg-[#fffdf8] p-2.5 text-[11px]">
					<div className="flex items-center justify-between gap-2">
						<span className="font-bold text-[#3e291c]">
							{displayedCloudBenchmark.ok
								? `响应 ${(displayedCloudBenchmark.ttftMs / 1000).toFixed(1)}s`
								: "连接未通过"}
						</span>
						<span
							className={`rounded-full border px-2 py-0.5 text-[9.5px] font-semibold ${benchmarkBadgeStyle(displayedCloudBenchmark.rating)}`}
						>
							{displayedCloudBenchmark.ratingLabel}
						</span>
					</div>
					{displayedCloudBenchmark.replyPreview && (
						<p className="rounded-lg bg-[#f6ecda]/70 px-2 py-1 text-[10.5px] text-[#5a3e2b]">
							「{displayedCloudBenchmark.replyPreview}」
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

			<div className="flex gap-1.5 pt-0.5">
				<button
					type="button"
					disabled={
						brainBusy ||
						Boolean(testingBrainKey) ||
						isAnyLocalStarting ||
						!dshProvidersReady ||
						!activeCloudTargetProvider ||
						!activeCloudModelForTest ||
						isCloudDraftDirty
					}
					onClick={() => void onTestCloudBrain()}
					className="rounded-xl border border-[#5a3e2b]/24 bg-[#fffdf8] px-3 py-1.5 text-[11px] font-semibold text-[#5a3e2b] hover:bg-[#fff3d6] disabled:opacity-45"
				>
					{testingBrainKey && !testingBrainKey.startsWith(`${LOCAL_PROVIDER_ID}/`)
						? "测试中…"
						: isCloudDraftDirty
							? "先保存"
							: "测试"}
				</button>
				<button
					type="submit"
					disabled={
						brainBusy || Boolean(testingBrainKey) || isAnyLocalStarting || !dshProvidersReady
					}
					className="pet-candy-btn pet-candy-btn-gold flex-1 rounded-xl py-1.5 text-[11.5px] font-bold disabled:opacity-45"
				>
					{savingBrain ? "保存中…" : "保存并启用"}
				</button>
			</div>
		</form>
	);
}
