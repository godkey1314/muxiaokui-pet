import {
	type CompanionApiClient,
	MicWavRecorder,
	type SensoryMode,
	type SensorySlot,
	type SensoryTestRequest,
	type SensoryTestResult,
	arrayBufferToBase64,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useRef, useState } from "react";
import { DEFAULT_TTS_SAMPLE_TEXT, MAX_UPLOAD_WAV_BYTES } from "../sensoryCardSupport";
import { useSensoryPreviewAudio } from "./useSensoryPreviewAudio";

export type SttTestSource = "mic" | "file" | "sample";

export interface UseSensoryLiveTesterOptions {
	api: CompanionApiClient;
	slot: SensorySlot;
	mode: SensoryMode;
	localEnvReady: boolean;
	actionBusy: boolean;
	activeLocalModelId: string;
	localDownloadActive: boolean;
	onClearExternalError: () => void;
	onLocalError: (msg: string | null) => void;
	getUnmountSignal: () => AbortSignal;
}

export function useSensoryLiveTester({
	api,
	slot,
	mode,
	localEnvReady,
	actionBusy,
	activeLocalModelId,
	localDownloadActive,
	onClearExternalError,
	onLocalError,
	getUnmountSignal,
}: UseSensoryLiveTesterOptions) {
	const [ttsSampleText, setTtsSampleText] = useState(DEFAULT_TTS_SAMPLE_TEXT);
	const [testedTtsText, setTestedTtsText] = useState<string | null>(null);
	const [sttFileName, setSttFileName] = useState("");
	const [sttSource, setSttSource] = useState<SttTestSource>("mic");
	const [micBusy, setMicBusy] = useState(false);
	const [recordingMic, setRecordingMic] = useState(false);
	const [micStartedAtMs, setMicStartedAtMs] = useState(0);
	const [micLevel, setMicLevel] = useState(0);
	const [micPreviewUrl, setMicPreviewUrl] = useState<string | null>(null);
	const [micWarning, setMicWarning] = useState<string | null>(null);

	const [testing, setTesting] = useState(false);
	const [testStartedAtMs, setTestStartedAtMs] = useState(0);
	const [testResult, setTestResult] = useState<SensoryTestResult | null>(null);
	const [testResultSeq, setTestResultSeq] = useState(0);
	const [testError, setTestError] = useState<string | null>(null);

	const autoStopHandlerRef = useRef<() => void>(() => {});
	const testSeqRef = useRef(0);
	const testAbortRef = useRef<AbortController | null>(null);
	const micPreviewUrlRef = useRef<string | null>(null);
	const micRecorderRef = useRef<MicWavRecorder | null>(null);
	const fileInputRef = useRef<HTMLInputElement | null>(null);
	const resultFocusRef = useRef<HTMLDivElement | null>(null);

	const audio = useSensoryPreviewAudio({ slot, testResult, testResultSeq });

	const stopMicRecorder = useCallback(() => {
		micRecorderRef.current?.cancel();
		setMicBusy(false);
		setRecordingMic(false);
		setMicStartedAtMs(0);
		setMicLevel(0);
	}, []);

	const clearMicPreview = useCallback(() => {
		if (micPreviewUrlRef.current) {
			URL.revokeObjectURL(micPreviewUrlRef.current);
			micPreviewUrlRef.current = null;
		}
		setMicPreviewUrl(null);
		setMicWarning(null);
	}, []);

	const resetTestState = useCallback(() => {
		++testSeqRef.current;
		testAbortRef.current?.abort();
		testAbortRef.current = null;
		stopMicRecorder();
		audio.resetPreviewAudio();
		clearMicPreview();
		setTesting(false);
		setTestStartedAtMs(0);
		setTestResult(null);
		setTestResultSeq(0);
		setTestedTtsText(null);
		setTestError(null);
	}, [audio.resetPreviewAudio, clearMicPreview, stopMicRecorder]);

	const resetFilePickerState = useCallback(() => {
		setSttFileName("");
		setSttSource("mic");
		if (fileInputRef.current) {
			fileInputRef.current.value = "";
		}
	}, []);

	useEffect(() => {
		return () => {
			testAbortRef.current?.abort();
			stopMicRecorder();
			clearMicPreview();
		};
	}, [clearMicPreview, stopMicRecorder]);

	const prevLocalRuntimeRef = useRef({
		modelId: activeLocalModelId,
		downloading: localDownloadActive,
	});
	useEffect(() => {
		const prev = prevLocalRuntimeRef.current;
		const modelChanged = prev.modelId !== activeLocalModelId;
		const enteredDownloading = !prev.downloading && localDownloadActive;
		prevLocalRuntimeRef.current = {
			modelId: activeLocalModelId,
			downloading: localDownloadActive,
		};
		if (modelChanged || enteredDownloading) {
			resetTestState();
		}
	}, [activeLocalModelId, localDownloadActive, resetTestState]);

	useEffect(() => {
		if (testResultSeq === 0 && !testError && !audio.audioPlayError) {
			return;
		}
		if (audio.isPreviewAudioPending && !testError) {
			return;
		}
		const reduceMotion =
			typeof window !== "undefined" &&
			window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
		resultFocusRef.current?.scrollIntoView({
			block: "nearest",
			behavior: reduceMotion ? "auto" : "smooth",
		});
	}, [testResultSeq, audio.isPreviewAudioPending, testError, audio.audioPlayError]);

	async function runRealTestWithPayload(payload: SensoryTestRequest, source?: SttTestSource) {
		if (testing || actionBusy) {
			return;
		}
		audio.stopAndCleanupAudio();
		testAbortRef.current?.abort();
		const ctrl = new AbortController();
		testAbortRef.current = ctrl;
		const seq = ++testSeqRef.current;

		if (source) {
			setSttSource(source);
		}
		setTesting(true);
		setTestStartedAtMs(Date.now());
		setTestError(null);
		setTestResult(null);
		setTestResultSeq(0);
		setTestedTtsText(null);

		try {
			const res = await api.testSensorySlot(slot, payload, ctrl.signal);
			if (!ctrl.signal.aborted && seq === testSeqRef.current) {
				if (slot === "tts") {
					setTestedTtsText(payload.text?.trim() || DEFAULT_TTS_SAMPLE_TEXT);
				}
				setTestResult(res);
				setTestResultSeq(seq);
			}
		} catch (err) {
			if (!(err instanceof DOMException && err.name === "AbortError")) {
				if (!ctrl.signal.aborted && seq === testSeqRef.current) {
					setTestError(err instanceof Error ? err.message : "真实推理测试失败");
				}
			}
		} finally {
			if (!ctrl.signal.aborted && seq === testSeqRef.current) {
				setTesting(false);
				setTestStartedAtMs(0);
			}
		}
	}

	async function handleRunRealTest() {
		if (mode === "local" && !localEnvReady) {
			return;
		}
		const payload: SensoryTestRequest = {};
		if (slot === "tts") {
			payload.text = ttsSampleText.trim() || DEFAULT_TTS_SAMPLE_TEXT;
		}
		await runRealTestWithPayload(payload, slot === "stt" ? "sample" : undefined);
	}

	async function handleStartMicTest() {
		if (micBusy || recordingMic || testing || actionBusy) {
			return;
		}
		setMicBusy(true);
		onLocalError(null);
		setTestError(null);
		setTestResult(null);
		onClearExternalError();
		audio.stopAndCleanupAudio();
		clearMicPreview();

		const signal = getUnmountSignal();
		const seq = ++testSeqRef.current;
		if (!micRecorderRef.current) {
			micRecorderRef.current = new MicWavRecorder();
		}
		try {
			await micRecorderRef.current.start({
				onLevel: (lvl) => {
					if (!signal.aborted && seq === testSeqRef.current) {
						setMicLevel(lvl);
					}
				},
				onAutoStop: () => {
					autoStopHandlerRef.current();
				},
			});
			if (signal.aborted || seq !== testSeqRef.current) {
				micRecorderRef.current.cancel();
				return;
			}
			setSttSource("mic");
			setRecordingMic(true);
			setMicStartedAtMs(Date.now());
			setMicLevel(0.05);
		} catch (err) {
			if (!signal.aborted && seq === testSeqRef.current) {
				setRecordingMic(false);
				setMicStartedAtMs(0);
				setMicLevel(0);
				onLocalError(err instanceof Error ? err.message : "无法开启麦克风");
			}
		} finally {
			if (!signal.aborted && seq === testSeqRef.current) {
				setMicBusy(false);
			}
		}
	}

	async function handleStopMicAndTranscribe() {
		if (micBusy || !micRecorderRef.current?.isRecording()) {
			return;
		}
		setMicBusy(true);
		setRecordingMic(false);
		setMicStartedAtMs(0);
		setMicLevel(0);

		const signal = getUnmountSignal();
		const seq = testSeqRef.current;
		try {
			const recorded = await micRecorderRef.current.stop();
			if (signal.aborted || seq !== testSeqRef.current) {
				URL.revokeObjectURL(recorded.blobUrl);
				return;
			}
			clearMicPreview();
			micPreviewUrlRef.current = recorded.blobUrl;
			setMicPreviewUrl(recorded.blobUrl);
			setMicWarning(
				recorded.peakLevel < 0.008
					? "麦克风收音极弱，请检查系统默认麦克风是否静音或凑近重说。"
					: null,
			);
			setMicBusy(false);
			await runRealTestWithPayload(
				{ audioBase64: recorded.wavBase64, audioMime: "audio/wav" },
				"mic",
			);
		} catch (err) {
			if (!signal.aborted && seq === testSeqRef.current) {
				setMicBusy(false);
				onLocalError(err instanceof Error ? err.message : "录音处理失败");
			}
		}
	}
	autoStopHandlerRef.current = () => {
		void handleStopMicAndTranscribe();
	};

	function handleCancelMic() {
		++testSeqRef.current;
		stopMicRecorder();
		onLocalError(null);
	}

	function handleCancelTest() {
		++testSeqRef.current;
		testAbortRef.current?.abort();
		testAbortRef.current = null;
		setTesting(false);
		setTestStartedAtMs(0);
	}

	async function handlePickSttWav(e: React.ChangeEvent<HTMLInputElement>) {
		const file = e.target.files?.[0];
		if (!file || micBusy || recordingMic || testing || actionBusy) {
			return;
		}
		if (file.size > MAX_UPLOAD_WAV_BYTES) {
			onLocalError("测试音频不能超过 8 MB");
			e.target.value = "";
			return;
		}
		onLocalError(null);
		clearMicPreview();
		const signal = getUnmountSignal();
		const seq = ++testSeqRef.current;
		try {
			const buf = await file.arrayBuffer();
			if (signal.aborted || seq !== testSeqRef.current) {
				return;
			}
			const wavBase64 = arrayBufferToBase64(buf);
			setSttFileName(file.name);
			e.target.value = "";
			await runRealTestWithPayload(
				{ audioBase64: wavBase64, audioMime: file.type || "audio/wav" },
				"file",
			);
		} catch {
			if (!signal.aborted && seq === testSeqRef.current) {
				onLocalError("读取本地测试音频失败");
			}
		}
	}

	return {
		ttsSampleText,
		setTtsSampleText,
		testedTtsText,
		sttFileName,
		sttSource,
		micBusy,
		recordingMic,
		micStartedAtMs,
		micLevel,
		micPreviewUrl,
		micWarning,
		previewAudioUrl: audio.previewAudioUrl,
		testing,
		testStartedAtMs,
		testResult,
		testError,
		playingAudio: audio.playingAudio,
		audioPlayError: audio.audioPlayError,
		fileInputRef,
		resultFocusRef,
		resetTestState,
		resetFilePickerState,
		runRealTestWithPayload,
		handleRunRealTest,
		handleStartMicTest,
		handleStopMicAndTranscribe,
		handleCancelMic,
		handleCancelTest,
		handlePickSttWav,
		handleTogglePlayAudio: audio.handleTogglePlayAudio,
	};
}
