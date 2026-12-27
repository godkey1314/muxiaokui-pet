import {
	type CompanionFeatureFlags,
	DEFAULT_COMPANION_FEATURES,
	type EnvReport,
	type ModelView,
	type RuntimeBootstrapStatus,
	type SensoryConfigView,
	type StudioApiClient,
	type VoiceRuntimeStatus,
	deriveTtsEngineGate,
	formatBuiltinTtsSpeakerLabel,
	resolveActiveBuiltinTtsSpeaker,
	resolveCompanionCapabilities,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";

export interface StudioTtsEngineFeedback {
	ok: boolean;
	text: string;
}

export interface StudioTtsEngineImportResult {
	ok: boolean;
	message: string;
}

export interface StudioTtsEngineState {
	loaded: boolean;
	modelsLoaded: boolean;
	featuresLoaded: boolean;
	loadError: string | null;
	models: ModelView[];
	modelsDir: string;
	ttsConfig: SensoryConfigView | null;
	features: CompanionFeatureFlags | null;
	voiceRuntime: VoiceRuntimeStatus | null;
	selectedModelId: string;
	selectedModel: ModelView | null;
	speakers: string[];
	selectedSpeaker: string;
	canSynthesize: boolean;
	synthBlockedReason: string;
	voiceSpeakEnabled: boolean;
	voiceSpeakBusy: boolean;
	voiceSpeakStatusText: string;
	modelBusyId: string | null;
	refresh: () => Promise<void>;
	startDownload: (id: string) => Promise<void>;
	cancelDownload: (id: string) => Promise<void>;
	deleteModel: (id: string) => Promise<void>;
	selectModel: (id: string) => Promise<void>;
	selectSpeaker: (speaker: string) => Promise<void>;
	importModel: (sourceDir: string) => Promise<StudioTtsEngineImportResult>;
	setVoiceSpeakEnabled: (next: boolean) => Promise<void>;
}

function errorText(err: unknown, fallback: string): string {
	return err instanceof Error && err.message.trim().length > 0 ? err.message : fallback;
}

export function useStudioTtsEngine(
	api: StudioApiClient,
	onFeedback?: (fb: StudioTtsEngineFeedback) => void,
	useMirror = true,
): StudioTtsEngineState {
	const [models, setModels] = useState<ModelView[]>([]);
	const [modelsDir, setModelsDir] = useState("");
	const [ttsConfig, setTtsConfig] = useState<SensoryConfigView | null>(null);
	const [features, setFeatures] = useState<CompanionFeatureFlags | null>(null);
	const [voiceRuntime, setVoiceRuntime] = useState<VoiceRuntimeStatus | null>(null);
	const [env, setEnv] = useState<EnvReport | null>(null);
	const [bootstrap, setBootstrap] = useState<RuntimeBootstrapStatus>({ active: false, steps: [] });
	const [loaded, setLoaded] = useState(false);
	const [modelsLoaded, setModelsLoaded] = useState(false);
	const [featuresLoaded, setFeaturesLoaded] = useState(false);
	const [sensoryLoaded, setSensoryLoaded] = useState(false);
	const [loadError, setLoadError] = useState<string | null>(null);
	const [modelBusyId, setModelBusyId] = useState<string | null>(null);
	const [voiceSpeakBusy, setVoiceSpeakBusy] = useState(false);

	const feedbackRef = useRef(onFeedback);
	feedbackRef.current = onFeedback;
	const emitFeedback = useCallback((fb: StudioTtsEngineFeedback) => {
		feedbackRef.current?.(fb);
	}, []);

	const loadAbortRef = useRef<AbortController | null>(null);
	const loadSeqRef = useRef(0);

	const refresh = useCallback(async (): Promise<void> => {
		loadAbortRef.current?.abort();
		const ctrl = new AbortController();
		loadAbortRef.current = ctrl;
		const seq = ++loadSeqRef.current;
		const results = await Promise.allSettled([
			api.getModels(ctrl.signal),
			api.getSensoryConfigs(ctrl.signal),
			api.getCompanionFeatures(ctrl.signal),
			api.getVoiceRuntimeStatus(ctrl.signal),
			api.getEnv({ refresh: false, signal: ctrl.signal }),
			api.getRuntimeItems(ctrl.signal),
		]);
		if (ctrl.signal.aborted || seq !== loadSeqRef.current) {
			return;
		}
		const [modelsRes, configsRes, featuresRes, voiceRes, envRes, runtimeRes] = results;
		let anyFulfilled = false;
		const failures: string[] = [];
		if (modelsRes.status === "fulfilled") {
			setModels(modelsRes.value.items.filter((item) => item.slot === "tts"));
			setModelsDir(modelsRes.value.modelsDir);
			setModelsLoaded(true);
			anyFulfilled = true;
		} else {
			failures.push(errorText(modelsRes.reason, "加载语音模型列表失败"));
		}
		if (configsRes.status === "fulfilled") {
			setTtsConfig(configsRes.value.items.find((item) => item.slot === "tts") ?? null);
			setSensoryLoaded(true);
			anyFulfilled = true;
		} else {
			failures.push(errorText(configsRes.reason, "读取语音合成配置失败"));
		}
		if (featuresRes.status === "fulfilled") {
			setFeatures(featuresRes.value);
			setFeaturesLoaded(true);
			anyFulfilled = true;
		} else {
			failures.push(errorText(featuresRes.reason, "读取语音播报开关失败"));
		}
		if (voiceRes.status === "fulfilled") {
			setVoiceRuntime(voiceRes.value);
			anyFulfilled = true;
		} else {
			failures.push(errorText(voiceRes.reason, "读取语音引擎运行状态失败"));
		}
		// Env probe and bootstrap progress keep the last snapshot on failure, while still surfacing
		// the refresh error so the panel can offer a retry instead of silently stalling.
		if (envRes.status === "fulfilled") {
			setEnv(envRes.value);
		} else {
			failures.push(errorText(envRes.reason, "读取本地声音环境失败"));
		}
		if (runtimeRes.status === "fulfilled") {
			setBootstrap(runtimeRes.value.bootstrap);
		} else {
			failures.push(errorText(runtimeRes.reason, "读取运行环境安装进度失败"));
		}
		if (anyFulfilled) {
			setLoaded(true);
		}
		setLoadError(failures.length > 0 ? `语音模型状态刷新失败：${failures[0]}` : null);
	}, [api]);

	useEffect(() => {
		void refresh();
		return () => {
			loadAbortRef.current?.abort();
		};
	}, [refresh]);

	// Shared loopback SSE stream keeps Studio in sync with Player model switches, broadcast toggles and voice runtime.
	useEffect(() => {
		if (typeof EventSource === "undefined") {
			return;
		}
		const es = new EventSource("/api/pet/events");
		let hadOpen = false;
		let timerId: number | null = null;
		const scheduleRefresh = () => {
			if (timerId !== null) {
				return;
			}
			timerId = window.setTimeout(() => {
				timerId = null;
				void refresh();
			}, 150);
		};
		es.onopen = () => {
			if (hadOpen) {
				scheduleRefresh();
			}
			hadOpen = true;
		};
		es.onmessage = (event: MessageEvent<string>) => {
			if (!event.data) {
				return;
			}
			try {
				const parsed = JSON.parse(event.data) as { type?: string };
				if (parsed.type === "companion_state_changed" || parsed.type === "runtime_changed") {
					scheduleRefresh();
				}
			} catch {
				// Ignore malformed heartbeat frames.
			}
		};
		return () => {
			es.close();
			if (timerId !== null) {
				window.clearTimeout(timerId);
			}
		};
	}, [refresh]);

	const anyDownloading = models.some((item) => item.download?.active === true);
	useEffect(() => {
		if (!anyDownloading) {
			return;
		}
		const timerId = window.setInterval(() => {
			void refresh();
		}, 1000);
		return () => window.clearInterval(timerId);
	}, [anyDownloading, refresh]);

	const gate = useMemo(() => deriveTtsEngineGate(models, ttsConfig), [models, ttsConfig]);
	const selectedSpeaker = useMemo(
		() => resolveActiveBuiltinTtsSpeaker(gate.speakers, ttsConfig?.voice),
		[gate.speakers, ttsConfig?.voice],
	);

	const ttsMode = ttsConfig?.mode ?? "local";
	const capabilities = useMemo(
		() =>
			resolveCompanionCapabilities({
				features: features ?? DEFAULT_COMPANION_FEATURES,
				featureWriteInFlight: voiceSpeakBusy,
				voiceCallTransitioning: false,
				env,
				bootstrap,
				dshStatus: null,
				voiceRuntimeStatus: voiceRuntime,
				sensory: {
					sttMode: "disabled",
					ttsMode,
					sttReady: false,
					ttsReady: ttsMode === "api" && Boolean(ttsConfig?.endpoint.trim()),
					loaded: sensoryLoaded,
				},
				needsBrainSetup: false,
			}),
		[features, voiceSpeakBusy, env, bootstrap, voiceRuntime, ttsMode, ttsConfig, sensoryLoaded],
	);
	const voiceSpeakStatusText =
		features === null ? "正在读取语音播报状态…" : capabilities.voiceSpeak.statusText;

	async function startDownload(id: string): Promise<void> {
		if (modelBusyId !== null) {
			return;
		}
		const target = models.find((item) => item.id === id);
		setModelBusyId(id);
		try {
			await api.startModelDownload(id, useMirror);
			emitFeedback({ ok: true, text: `已开始下载语音模型「${target?.name ?? id}」` });
			await refresh();
		} catch (err) {
			emitFeedback({ ok: false, text: errorText(err, "启动语音模型下载失败") });
		} finally {
			setModelBusyId(null);
		}
	}

	async function cancelDownload(id: string): Promise<void> {
		if (modelBusyId !== null) {
			return;
		}
		setModelBusyId(id);
		try {
			await api.cancelModelDownload(id);
			emitFeedback({ ok: true, text: "已取消语音模型下载" });
			await refresh();
		} catch (err) {
			emitFeedback({ ok: false, text: errorText(err, "取消语音模型下载失败") });
		} finally {
			setModelBusyId(null);
		}
	}

	async function deleteModel(id: string): Promise<void> {
		if (modelBusyId !== null) {
			return;
		}
		const target = models.find((item) => item.id === id);
		setModelBusyId(id);
		try {
			await api.deleteModel(id);
			emitFeedback({ ok: true, text: `已删除语音模型「${target?.name ?? id}」` });
			await refresh();
		} catch (err) {
			emitFeedback({ ok: false, text: errorText(err, "删除语音模型失败") });
		} finally {
			setModelBusyId(null);
		}
	}

	async function selectModel(id: string): Promise<void> {
		if (modelBusyId !== null) {
			return;
		}
		const target = models.find((item) => item.id === id);
		if (!target || target.status !== "ready") {
			return;
		}
		setModelBusyId(id);
		try {
			const saved = await api.updateSensoryConfig("tts", {
				mode: "local",
				providerId: id,
				endpoint: ttsConfig?.endpoint ?? "",
				model: ttsConfig?.model ?? "",
				voice: ttsConfig?.voice ?? "",
			});
			setTtsConfig(saved);
			emitFeedback({
				ok: true,
				text: `已选用语音模型「${target.name}」，在「台词与语音包」合成配音时将使用该模型`,
			});
			await refresh();
		} catch (err) {
			emitFeedback({ ok: false, text: errorText(err, "选用语音模型失败") });
		} finally {
			setModelBusyId(null);
		}
	}

	async function selectSpeaker(speaker: string): Promise<void> {
		const active = gate.selectedModel;
		const trimmed = speaker.trim();
		if (modelBusyId !== null || !active || trimmed === "" || trimmed === selectedSpeaker) {
			return;
		}
		setModelBusyId(active.id);
		try {
			const saved = await api.updateSensoryConfig("tts", {
				mode: "local",
				providerId: active.id,
				endpoint: ttsConfig?.endpoint ?? "",
				model: ttsConfig?.model ?? "",
				voice: trimmed,
			});
			setTtsConfig(saved);
			emitFeedback({
				ok: true,
				text: `已切换内置播报音色为「${formatBuiltinTtsSpeakerLabel(trimmed)}」`,
			});
			await refresh();
		} catch (err) {
			emitFeedback({ ok: false, text: errorText(err, "切换内置音色失败") });
		} finally {
			setModelBusyId(null);
		}
	}

	const importBusyRef = useRef(false);

	async function importModel(sourceDir: string): Promise<StudioTtsEngineImportResult> {
		const trimmed = sourceDir.trim();
		if (trimmed === "") {
			return { ok: false, message: "请填写本地模型文件夹的完整路径" };
		}
		if (importBusyRef.current) {
			return { ok: false, message: "正在导入本地模型，请稍候…" };
		}
		importBusyRef.current = true;
		try {
			const res = await api.importStudioLocalModel(trimmed);
			const message = `已导入本地语音模型「${res.model.name}」，可点击「使用此模型」启用`;
			emitFeedback({ ok: true, text: message });
			await refresh();
			return { ok: true, message };
		} catch (err) {
			const message = errorText(err, "导入本地语音模型失败");
			emitFeedback({ ok: false, text: message });
			return { ok: false, message };
		} finally {
			importBusyRef.current = false;
		}
	}

	async function setVoiceSpeakEnabled(next: boolean): Promise<void> {
		if (voiceSpeakBusy) {
			return;
		}
		setVoiceSpeakBusy(true);
		try {
			const updated = await api.updateCompanionFeatures({ voiceSpeakEnabled: next });
			setFeatures(updated);
			emitFeedback({
				ok: true,
				text: next ? "已开启对话语音播报（与桌宠实时联动）" : "已关闭对话语音播报",
			});
			await refresh();
		} catch (err) {
			emitFeedback({ ok: false, text: errorText(err, "切换对话语音播报失败") });
		} finally {
			setVoiceSpeakBusy(false);
		}
	}

	return {
		loaded,
		modelsLoaded,
		featuresLoaded,
		loadError,
		models,
		modelsDir,
		ttsConfig,
		features,
		voiceRuntime,
		selectedModelId: gate.selectedModelId,
		selectedModel: gate.selectedModel,
		speakers: gate.speakers,
		selectedSpeaker,
		canSynthesize: gate.canSynthesize,
		synthBlockedReason: gate.synthBlockedReason,
		voiceSpeakEnabled: features?.voiceSpeakEnabled ?? false,
		voiceSpeakBusy,
		voiceSpeakStatusText,
		modelBusyId,
		refresh,
		startDownload,
		cancelDownload,
		deleteModel,
		selectModel,
		selectSpeaker,
		importModel,
		setVoiceSpeakEnabled,
	};
}
