import type { SensoryConfigView, SensorySlot } from "@muxiaokui/shared";
import type { ReactNode } from "react";
import { ElapsedSeconds } from "../ElapsedSeconds";

export interface SensoryCloudApiDraft {
	endpoint: string;
	modelName: string;
	voice: string;
	apiKey: string;
	clearApiKey: boolean;
	isDraftDirty: boolean;
}

export interface SensoryCloudApiStatus {
	actionBusy: boolean;
	savingApi: boolean;
	testing: boolean;
	recordingMic: boolean;
	micBusy: boolean;
	testStartedAtMs: number;
	testButtonLabel: string;
}

export interface SensoryCloudApiActions {
	onChangeEndpoint: (val: string) => void;
	onChangeModelName: (val: string) => void;
	onChangeVoice: (val: string) => void;
	onChangeApiKey: (val: string) => void;
	onChangeClearApiKey: (checked: boolean) => void;
	onSaveApi: (e: React.FormEvent<HTMLFormElement>) => void;
	onRunRealTest: () => void;
	onCancelTest: () => void;
}

export interface SensoryCloudApiFormProps {
	slot: SensorySlot;
	config: SensoryConfigView;
	modelHint: string;
	draft: SensoryCloudApiDraft;
	status: SensoryCloudApiStatus;
	actions: SensoryCloudApiActions;
	sttTesterNode: ReactNode;
}

export function SensoryCloudApiForm({
	slot,
	config,
	modelHint,
	draft,
	status,
	actions,
	sttTesterNode,
}: SensoryCloudApiFormProps) {
	const { endpoint, modelName, voice, apiKey, clearApiKey, isDraftDirty } = draft;
	const {
		actionBusy,
		savingApi,
		testing,
		recordingMic,
		micBusy,
		testStartedAtMs,
		testButtonLabel,
	} = status;
	const {
		onChangeEndpoint,
		onChangeModelName,
		onChangeVoice,
		onChangeApiKey,
		onChangeClearApiKey,
		onSaveApi,
		onRunRealTest,
		onCancelTest,
	} = actions;
	return (
		<form onSubmit={onSaveApi} className="space-y-2">
			<div className="space-y-1">
				<label
					htmlFor="player-api-endpoint"
					className="block text-[11px] font-semibold text-[#5a3e2b]"
				>
					接口地址
				</label>
				<input
					id="player-api-endpoint"
					type="text"
					value={endpoint}
					onChange={(e) => onChangeEndpoint(e.target.value)}
					placeholder="https://api.example.com/v1"
					className="w-full rounded-lg border border-[#5a3e2b]/24 bg-white px-2.5 py-1.5 text-[11px] text-[#3e291c] placeholder:text-[#9c826b] focus:border-[#c98722] focus:outline-none"
				/>
			</div>

			<div className="space-y-1">
				<label htmlFor="player-api-key" className="block text-[11px] font-semibold text-[#5a3e2b]">
					密钥（{config.hasApiKey ? `已存 ${config.apiKeyMask}` : "未填"}）
				</label>
				<input
					id="player-api-key"
					type="password"
					autoComplete="new-password"
					value={apiKey}
					onChange={(e) => onChangeApiKey(e.target.value)}
					placeholder={config.hasApiKey ? "留空保持不变" : "粘贴密钥"}
					className="w-full rounded-lg border border-[#5a3e2b]/24 bg-white px-2.5 py-1.5 text-[11px] text-[#3e291c] placeholder:text-[#9c826b] focus:border-[#c98722] focus:outline-none"
				/>
			</div>

			<div className={slot === "tts" ? "grid grid-cols-2 gap-1.5" : ""}>
				<div className="space-y-1">
					<label
						htmlFor="player-api-model"
						className="block text-[11px] font-semibold text-[#5a3e2b]"
					>
						模型名
					</label>
					<input
						id="player-api-model"
						type="text"
						value={modelName}
						onChange={(e) => onChangeModelName(e.target.value)}
						placeholder={modelHint}
						className="w-full rounded-lg border border-[#5a3e2b]/24 bg-white px-2.5 py-1.5 text-[11px] text-[#3e291c] placeholder:text-[#9c826b] focus:border-[#c98722] focus:outline-none"
					/>
				</div>
				{slot === "tts" && (
					<div className="space-y-1">
						<label
							htmlFor="player-api-voice"
							className="block text-[11px] font-semibold text-[#5a3e2b]"
						>
							音色（可选）
						</label>
						<input
							id="player-api-voice"
							type="text"
							value={voice}
							onChange={(e) => onChangeVoice(e.target.value)}
							placeholder="alloy"
							className="w-full rounded-lg border border-[#5a3e2b]/24 bg-white px-2.5 py-1.5 text-[11px] text-[#3e291c] placeholder:text-[#9c826b] focus:border-[#c98722] focus:outline-none"
						/>
					</div>
				)}
			</div>

			{config.hasApiKey && (
				<label className="flex cursor-pointer items-center gap-1.5 text-[10.5px] text-[#7b5d47]">
					<input
						type="checkbox"
						checked={clearApiKey}
						onChange={(e) => onChangeClearApiKey(e.target.checked)}
						className="accent-[#c98722]"
					/>
					保存时清除旧密钥
				</label>
			)}

			<div className="flex items-center justify-end gap-1.5 pt-0.5">
				{slot !== "stt" &&
					(testing ? (
						<button
							type="button"
							onClick={onCancelTest}
							className="rounded-lg border border-[#c98722]/40 bg-[#fff2cc] px-2.5 py-1 text-[11px] font-semibold text-[#8a5108]"
						>
							测试中 <ElapsedSeconds startedAtMs={testStartedAtMs} /> · 取消
						</button>
					) : (
						<button
							type="button"
							disabled={actionBusy || isDraftDirty || !config.endpoint}
							onClick={onRunRealTest}
							className="rounded-lg border border-[#5a3e2b]/24 bg-[#fffdf8] px-2.5 py-1 text-[11px] font-semibold text-[#5a3e2b] hover:bg-[#fff3d6] disabled:opacity-45"
						>
							{isDraftDirty ? "先保存" : testButtonLabel}
						</button>
					))}
				<button
					type="submit"
					disabled={actionBusy || testing || recordingMic || micBusy}
					className="pet-candy-btn pet-candy-btn-gold rounded-lg px-3 py-1 text-[11px] font-bold disabled:opacity-45"
				>
					{savingApi ? "保存中…" : "保存"}
				</button>
			</div>

			{slot === "stt" && sttTesterNode}
		</form>
	);
}
