import {
	type SensoryConfigView,
	type SensoryMode,
	type SensorySlot,
	type UpdateSensoryRequest,
	isVoiceEnvInstalling,
	isVoiceSlotEnvReady,
	selectReadyLocalModel,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useRef, useState } from "react";
import { VoiceEnvStatusBar } from "./VoiceEnvStatusBar";
import { SensoryCloudApiForm } from "./sensory/SensoryCloudApiForm";
import { SensoryLocalModelList } from "./sensory/SensoryLocalModelList";
import { SensorySttLiveTester } from "./sensory/SensorySttLiveTester";
import { SensoryTestResultCard } from "./sensory/SensoryTestResultCard";
import { useSensoryLiveTester } from "./sensory/useSensoryLiveTester";
import { type SensoryCapabilityCardProps, resolveProviderIdForMode } from "./sensoryCardSupport";

export const SENSORY_SLOT_META: Record<SensorySlot, { title: string; modelHint: string }> = {
	stt: {
		title: "语音识别",
		modelHint: "whisper-1",
	},
	tts: {
		title: "语音合成",
		modelHint: "tts-1",
	},
};

export function SensoryCapabilityCard({
	api,
	slot,
	config,
	models,
	busyIds,
	onConfigUpdated,
	onStartDownload,
	onCancelDownload,
	onDeleteModel,
	externalError,
	onClearExternalError,
	env,
	bootstrap,
	useMirror,
}: SensoryCapabilityCardProps) {
	const [endpoint, setEndpoint] = useState("");
	const [modelName, setModelName] = useState("");
	const [voice, setVoice] = useState("");
	const [apiKey, setApiKey] = useState("");
	const [clearApiKey, setClearApiKey] = useState(false);
	const [switchingMode, setSwitchingMode] = useState(false);
	const [savingApi, setSavingApi] = useState(false);
	const [localError, setLocalError] = useState<string | null>(null);

	const configRef = useRef<SensoryConfigView | null>(config);
	configRef.current = config;
	const modeSeqRef = useRef(0);
	const unmountAbortRef = useRef<AbortController | null>(null);

	const getUnmountSignal = useCallback(() => {
		if (!unmountAbortRef.current || unmountAbortRef.current.signal.aborted) {
			unmountAbortRef.current = new AbortController();
		}
		return unmountAbortRef.current.signal;
	}, []);

	useEffect(() => {
		unmountAbortRef.current = new AbortController();
		return () => {
			unmountAbortRef.current?.abort();
		};
	}, []);

	const mode: SensoryMode = config?.mode ?? "local";
	const localEnvReady = isVoiceSlotEnvReady(env, slot) && !isVoiceEnvInstalling(bootstrap, slot);
	const anyModelBusy = models.some((m) => busyIds.has(m.id));
	const anyModelDownloading = models.some((m) => m.download.active === true);
	const activeLocalModel =
		selectReadyLocalModel(models, slot, config?.providerId, { requireReady: true }) ?? null;
	const actionBusy = anyModelBusy || switchingMode || savingApi;
	const meta = SENSORY_SLOT_META[slot];

	const tester = useSensoryLiveTester({
		api,
		slot,
		mode,
		localEnvReady,
		actionBusy,
		activeLocalModelId: mode === "local" ? (activeLocalModel?.id ?? "") : "",
		localDownloadActive: mode === "local" && anyModelDownloading,
		onClearExternalError,
		onLocalError: setLocalError,
		getUnmountSignal,
	});

	// Reset local draft & test state only when persisted config values actually change.
	const configSyncKey = `${slot}:${config?.mode ?? ""}:${config?.providerId ?? ""}:${config?.endpoint ?? ""}:${config?.model ?? ""}:${config?.voice ?? ""}:${config?.hasApiKey ? "1" : "0"}:${config?.apiKeyMask ?? ""}`;
	const { resetTestState, resetFilePickerState } = tester;
	useEffect(() => {
		if (configSyncKey.length === 0) {
			return;
		}
		resetTestState();
		resetFilePickerState();
		setLocalError(null);
		const latest = configRef.current;
		setEndpoint(latest?.endpoint ?? "");
		setModelName(latest?.model ?? "");
		setVoice(latest?.voice ?? "");
		setApiKey("");
		setClearApiKey(false);
	}, [configSyncKey, resetFilePickerState, resetTestState]);

	const isDraftDirty = Boolean(
		config &&
			(endpoint !== config.endpoint ||
				modelName !== config.model ||
				voice !== (config.voice ?? "") ||
				apiKey.length > 0 ||
				clearApiKey),
	);

	async function handleSelectLocalModel(modelId: string, nextVoice?: string) {
		if (
			!config ||
			!modelId ||
			actionBusy ||
			tester.testing ||
			tester.recordingMic ||
			tester.micBusy
		) {
			return;
		}
		const targetVoice = nextVoice ?? config.voice ?? "";
		if (
			config.mode === "local" &&
			config.providerId === modelId &&
			(config.voice ?? "") === targetVoice
		) {
			return;
		}
		setSwitchingMode(true);
		setLocalError(null);
		onClearExternalError();
		tester.resetTestState();
		const reqSeq = ++modeSeqRef.current;
		const signal = getUnmountSignal();
		try {
			const updated = await api.updateSensoryConfig(
				slot,
				{
					mode: "local",
					providerId: modelId,
					endpoint: config.endpoint,
					model: config.model,
					voice: targetVoice,
				},
				signal,
			);
			if (!signal.aborted && reqSeq === modeSeqRef.current) {
				onConfigUpdated(updated);
			}
		} catch (err) {
			if (!(err instanceof DOMException && err.name === "AbortError")) {
				if (!signal.aborted && reqSeq === modeSeqRef.current) {
					setLocalError(err instanceof Error ? err.message : "切换本地模型失败");
				}
			}
		} finally {
			if (!signal.aborted && reqSeq === modeSeqRef.current) {
				setSwitchingMode(false);
			}
		}
	}

	async function handleToggleMode(nextMode: SensoryMode) {
		if (!config || config.mode === nextMode || actionBusy || tester.testing) {
			return;
		}
		setSwitchingMode(true);
		setLocalError(null);
		onClearExternalError();
		tester.resetTestState();
		const reqSeq = ++modeSeqRef.current;
		const nextProvider = resolveProviderIdForMode(
			slot,
			nextMode,
			config.providerId,
			models.map((m) => m.id),
			activeLocalModel?.id,
		);
		const signal = getUnmountSignal();
		try {
			const updated = await api.updateSensoryConfig(
				slot,
				{
					mode: nextMode,
					providerId: nextProvider,
					endpoint: config.endpoint,
					model: config.model,
					voice: config.voice ?? "",
				},
				signal,
			);
			if (!signal.aborted && reqSeq === modeSeqRef.current) {
				onConfigUpdated(updated);
			}
		} catch (err) {
			if (!(err instanceof DOMException && err.name === "AbortError")) {
				if (!signal.aborted && reqSeq === modeSeqRef.current) {
					setLocalError(err instanceof Error ? err.message : "切换模式失败");
				}
			}
		} finally {
			if (!signal.aborted && reqSeq === modeSeqRef.current) {
				setSwitchingMode(false);
			}
		}
	}

	async function handleSaveApi(e: React.FormEvent<HTMLFormElement>) {
		e.preventDefault();
		if (!config || actionBusy || tester.testing) {
			return;
		}
		setSavingApi(true);
		setLocalError(null);
		onClearExternalError();
		tester.resetTestState();
		const reqSeq = ++modeSeqRef.current;
		const payload: UpdateSensoryRequest = {
			mode: "api",
			providerId: config.providerId || "custom",
			endpoint,
			model: modelName,
			voice,
			apiKey: apiKey || undefined,
			clearApiKey: clearApiKey || undefined,
		};
		const signal = getUnmountSignal();
		try {
			const updated = await api.updateSensoryConfig(slot, payload, signal);
			if (!signal.aborted && reqSeq === modeSeqRef.current) {
				setEndpoint(updated.endpoint);
				setModelName(updated.model);
				setVoice(updated.voice ?? "");
				setApiKey("");
				setClearApiKey(false);
				onConfigUpdated(updated);
			}
		} catch (err) {
			if (!(err instanceof DOMException && err.name === "AbortError")) {
				if (!signal.aborted && reqSeq === modeSeqRef.current) {
					setLocalError(err instanceof Error ? err.message : "保存接口配置失败");
				}
			}
		} finally {
			if (!signal.aborted && reqSeq === modeSeqRef.current) {
				setSavingApi(false);
			}
		}
	}

	const combinedError = localError || externalError;
	const testButtonLabel = slot === "stt" ? "试一下识别" : "试听效果";
	const localTestDisabled = actionBusy || !localEnvReady;
	const localTestDisabledHint = !localEnvReady ? "本地环境安装完成后再试" : undefined;
	const canRunApiSttTest = Boolean(!actionBusy && !isDraftDirty && config?.endpoint);
	const isLocalTtsMode = mode === "local" && slot === "tts";

	const makeSttTester = (disabled: boolean, disabledHint?: string) => (
		<SensorySttLiveTester
			disabled={disabled}
			disabledHint={disabledHint}
			micBusy={tester.micBusy}
			recordingMic={tester.recordingMic}
			micStartedAtMs={tester.micStartedAtMs}
			micLevel={tester.micLevel}
			testing={tester.testing}
			testStartedAtMs={tester.testStartedAtMs}
			sttFileName={tester.sttFileName}
			sttSource={tester.sttSource}
			fileInputRef={tester.fileInputRef}
			onStartMicTest={() => void tester.handleStartMicTest()}
			onStopMicAndTranscribe={() => void tester.handleStopMicAndTranscribe()}
			onCancelMic={tester.handleCancelMic}
			onCancelTest={tester.handleCancelTest}
			onPickSttWav={(e) => void tester.handlePickSttWav(e)}
			onRunQuickSample={() => void tester.runRealTestWithPayload({}, "sample")}
		/>
	);

	return (
		<div className="mt-2.5 space-y-2.5 text-[#3e291c]">
			<div className="flex rounded-xl border border-[#5a3e2b]/20 bg-[#f4ead7] p-0.5">
				{(
					[
						{ value: "local", label: "本机免费" },
						{ value: "api", label: "云端服务" },
					] as const
				).map((opt) => (
					<button
						key={opt.value}
						type="button"
						disabled={actionBusy || tester.testing || tester.recordingMic || tester.micBusy}
						aria-pressed={mode === opt.value}
						onClick={() => void handleToggleMode(opt.value)}
						className={`flex-1 rounded-lg py-1 text-[11.5px] transition ${
							mode === opt.value
								? "bg-[#fffdf8] font-bold text-[#3e291c] shadow-xs"
								: "font-medium text-[#7b5d47] hover:text-[#3e291c]"
						}`}
					>
						{opt.label}
					</button>
				))}
			</div>

			{mode === "local" && (
				<VoiceEnvStatusBar
					api={api}
					slot={slot}
					env={env}
					bootstrap={bootstrap}
					useMirror={useMirror}
				/>
			)}

			{combinedError && (
				<div
					role="alert"
					className="rounded-xl border border-[#d94b3e]/35 bg-[#ffe5e2] px-2.5 py-1.5 text-[11px] font-medium text-[#a52b20]"
				>
					{combinedError}
				</div>
			)}

			{mode === "local" && (
				<SensoryLocalModelList
					api={api}
					slot={slot}
					catalog={{
						models,
						busyIds,
						activeLocalModel,
						anyModelDownloading,
						configuredVoice: config?.voice ?? "",
					}}
					status={{
						switchingMode,
						savingApi,
						actionBusy,
						testing: tester.testing,
						recordingMic: tester.recordingMic,
						micBusy: tester.micBusy,
						localTestDisabled,
						localTestDisabledHint,
						testButtonLabel,
					}}
					testState={{
						ttsSampleText: tester.ttsSampleText,
						testedTtsText: tester.testedTtsText,
						testResult: tester.testResult,
						testError: tester.testError,
						testStartedAtMs: tester.testStartedAtMs,
						previewAudioUrl: tester.previewAudioUrl,
						playingAudio: tester.playingAudio,
						audioPlayError: tester.audioPlayError,
						resultFocusRef: tester.resultFocusRef,
					}}
					actions={{
						onChangeTtsSampleText: tester.setTtsSampleText,
						onSelectLocalModel: (id) => void handleSelectLocalModel(id),
						onSelectLocalVoice: (spk) =>
							void handleSelectLocalModel(activeLocalModel?.id ?? "", spk),
						onStartDownload,
						onCancelDownload,
						onDeleteModel,
						onRunRealTest: () => void tester.handleRunRealTest(),
						onCancelTest: tester.handleCancelTest,
						onTogglePlayAudio: tester.handleTogglePlayAudio,
						onVoiceRefSaved: tester.resetTestState,
					}}
					sttTesterNode={makeSttTester(localTestDisabled, localTestDisabledHint)}
				/>
			)}

			{mode === "api" && config && (
				<SensoryCloudApiForm
					slot={slot}
					config={config}
					modelHint={meta.modelHint}
					draft={{
						endpoint,
						modelName,
						voice,
						apiKey,
						clearApiKey,
						isDraftDirty,
					}}
					status={{
						actionBusy,
						savingApi,
						testing: tester.testing,
						recordingMic: tester.recordingMic,
						micBusy: tester.micBusy,
						testStartedAtMs: tester.testStartedAtMs,
						testButtonLabel,
					}}
					actions={{
						onChangeEndpoint: (val) => {
							setEndpoint(val);
							tester.resetTestState();
						},
						onChangeModelName: (val) => {
							setModelName(val);
							tester.resetTestState();
						},
						onChangeVoice: (val) => {
							setVoice(val);
							tester.resetTestState();
						},
						onChangeApiKey: (val) => {
							setApiKey(val);
							if (val.length > 0 && clearApiKey) {
								setClearApiKey(false);
							}
							tester.resetTestState();
						},
						onChangeClearApiKey: (checked) => {
							setClearApiKey(checked);
							if (checked) {
								setApiKey("");
							}
							tester.resetTestState();
						},
						onSaveApi: (e) => void handleSaveApi(e),
						onRunRealTest: () => void tester.handleRunRealTest(),
						onCancelTest: tester.handleCancelTest,
					}}
					sttTesterNode={makeSttTester(
						!canRunApiSttTest,
						isDraftDirty ? "请先保存配置" : !config.endpoint ? "请先填写地址并保存" : undefined,
					)}
				/>
			)}

			{tester.testError && (
				<div
					ref={tester.resultFocusRef}
					role="alert"
					className="rounded-xl border border-[#d94b3e]/35 bg-[#ffe5e2] px-2.5 py-1.5 text-[11px] text-[#a52b20]"
				>
					{tester.testError}
				</div>
			)}

			{!isLocalTtsMode && tester.testResult && (
				<SensoryTestResultCard
					slot={slot}
					testResult={tester.testResult}
					testError={tester.testError}
					micWarning={tester.micWarning}
					sttSource={tester.sttSource}
					micPreviewUrl={tester.micPreviewUrl}
					previewAudioUrl={tester.previewAudioUrl}
					playingAudio={tester.playingAudio}
					audioPlayError={tester.audioPlayError}
					resultFocusRef={tester.resultFocusRef}
					onTogglePlayAudio={tester.handleTogglePlayAudio}
				/>
			)}
		</div>
	);
}
