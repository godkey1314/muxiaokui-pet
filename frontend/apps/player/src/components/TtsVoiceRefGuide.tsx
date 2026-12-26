import { ApiClientError, MicWavRecorder } from "@muxiaokui/shared";
import { type ChangeEvent, useEffect, useRef, useState } from "react";
import { ElapsedSeconds } from "./ElapsedSeconds";
import {
	type ActiveVoicePackState,
	LEVEL_BARS,
	type TtsVoiceRefGuideProps,
	VOICE_REF_MAX_UPLOAD_BYTES,
	base64ToBytes,
} from "./sensoryCardSupport";

export function TtsVoiceRefGuide({ api, disabled = false, onSaved }: TtsVoiceRefGuideProps) {
	const [pack, setPack] = useState<ActiveVoicePackState | null>(null);
	const [loadingPack, setLoadingPack] = useState(true);
	const [refText, setRefText] = useState("");
	const [busy, setBusy] = useState(false);
	const [recording, setRecording] = useState(false);
	const [micBusy, setMicBusy] = useState(false);
	const [micStartedAtMs, setMicStartedAtMs] = useState(0);
	const [micLevel, setMicLevel] = useState(0);
	const [errorMsg, setErrorMsg] = useState<string | null>(null);
	const [notice, setNotice] = useState<string | null>(null);

	const fileInputRef = useRef<HTMLInputElement | null>(null);
	const recorderRef = useRef<MicWavRecorder | null>(null);
	const uploadAbortRef = useRef<AbortController | null>(null);
	const stopGuardRef = useRef(false);
	const unmountedRef = useRef(false);

	useEffect(() => {
		let cancelled = false;
		const ctrl = new AbortController();
		setLoadingPack(true);
		api
			.getActivePack(ctrl.signal)
			.then((res) => {
				if (!cancelled) {
					setPack({
						id: res.id,
						name: res.name,
						hasRefAudio: res.hasRefAudio,
						hasTestVoice: res.hasTestVoice,
					});
				}
			})
			.catch((err: unknown) => {
				if (cancelled || (err instanceof DOMException && err.name === "AbortError")) {
					return;
				}
				if (err instanceof ApiClientError && err.status === 404) {
					setPack(null);
					return;
				}
				setErrorMsg(err instanceof Error ? err.message : "读取声音设置失败");
			})
			.finally(() => {
				if (!cancelled) {
					setLoadingPack(false);
				}
			});
		return () => {
			cancelled = true;
			ctrl.abort();
		};
	}, [api]);

	useEffect(() => {
		unmountedRef.current = false;
		return () => {
			unmountedRef.current = true;
			uploadAbortRef.current?.abort();
			recorderRef.current?.cancel();
		};
	}, []);

	async function saveReference(file: Blob, filename: string) {
		uploadAbortRef.current?.abort();
		const ctrl = new AbortController();
		uploadAbortRef.current = ctrl;
		setBusy(true);
		setErrorMsg(null);
		setNotice(null);
		try {
			const updated = await api.uploadVoiceReferenceAudio(file, filename, {
				refText: refText.trim() || undefined,
				signal: ctrl.signal,
			});
			if (unmountedRef.current || ctrl.signal.aborted) {
				return;
			}
			setPack({
				id: updated.id,
				name: updated.name,
				hasRefAudio: updated.refAudio.exists,
				hasTestVoice: true,
			});
			setNotice("已应用为本次本机语音合成测试的参考音。");
			onSaved();
		} catch (err) {
			if (unmountedRef.current || ctrl.signal.aborted) {
				return;
			}
			setErrorMsg(err instanceof Error ? err.message : "保存声音失败");
		} finally {
			if (uploadAbortRef.current === ctrl) {
				uploadAbortRef.current = null;
				if (!unmountedRef.current) {
					setBusy(false);
				}
			}
		}
	}

	async function handleUseDefault() {
		if (disabled || busy || recording || micBusy) {
			return;
		}
		setBusy(true);
		setErrorMsg(null);
		setNotice(null);
		try {
			const cleared = await api.clearVoiceReferenceAudio();
			if (unmountedRef.current) {
				return;
			}
			setPack({
				id: cleared.id,
				name: cleared.name,
				hasRefAudio: cleared.hasRefAudio,
				hasTestVoice: cleared.hasTestVoice,
			});
			setNotice("已恢复使用默认参考音色。");
			onSaved();
		} catch (err) {
			if (!unmountedRef.current) {
				setErrorMsg(err instanceof Error ? err.message : "恢复默认失败");
			}
		} finally {
			if (!unmountedRef.current) {
				setBusy(false);
			}
		}
	}

	async function handlePickFile(e: ChangeEvent<HTMLInputElement>) {
		const file = e.target.files?.[0];
		e.target.value = "";
		if (!file || disabled || busy || recording || micBusy) {
			return;
		}
		if (file.size > VOICE_REF_MAX_UPLOAD_BYTES) {
			setErrorMsg("音频不能超过 32 MB");
			return;
		}
		await saveReference(file, file.name || "voice-sample");
	}

	async function handleStartRecord() {
		if (disabled || busy || recording || micBusy) {
			return;
		}
		setErrorMsg(null);
		setNotice(null);
		setMicBusy(true);
		if (!recorderRef.current) {
			recorderRef.current = new MicWavRecorder();
		}
		try {
			await recorderRef.current.start({
				onLevel: (level) => {
					if (!unmountedRef.current) {
						setMicLevel(level);
					}
				},
				onAutoStop: () => {
					void handleStopRecord();
				},
			});
			if (unmountedRef.current) {
				recorderRef.current.cancel();
				return;
			}
			setRecording(true);
			setMicStartedAtMs(Date.now());
			setMicLevel(0.05);
		} catch (err) {
			if (!unmountedRef.current) {
				setRecording(false);
				setMicStartedAtMs(0);
				setMicLevel(0);
				setErrorMsg(err instanceof Error ? err.message : "无法开启录音");
			}
		} finally {
			if (!unmountedRef.current) {
				setMicBusy(false);
			}
		}
	}

	async function handleStopRecord() {
		const recorder = recorderRef.current;
		if (stopGuardRef.current || !recorder?.isRecording()) {
			return;
		}
		stopGuardRef.current = true;
		setRecording(false);
		setMicStartedAtMs(0);
		setMicLevel(0);
		setMicBusy(true);
		try {
			const recorded = await recorder.stop();
			URL.revokeObjectURL(recorded.blobUrl);
			if (unmountedRef.current) {
				return;
			}
			const file = new File([base64ToBytes(recorded.wavBase64)], "voice-sample.wav", {
				type: "audio/wav",
			});
			await saveReference(file, "voice-sample.wav");
		} catch (err) {
			if (!unmountedRef.current) {
				setErrorMsg(err instanceof Error ? err.message : "录音处理失败");
			}
		} finally {
			stopGuardRef.current = false;
			if (!unmountedRef.current) {
				setMicBusy(false);
			}
		}
	}

	function handleCancelRecord() {
		recorderRef.current?.cancel();
		setRecording(false);
		setMicStartedAtMs(0);
		setMicLevel(0);
		setMicBusy(false);
	}

	const interactionsDisabled = disabled || busy || micBusy;
	const trimmedRefText = refText.trim();
	const hasRefAudio = pack?.hasRefAudio === true;
	const hasTestVoice = pack?.hasTestVoice === true;

	return (
		<div className="rounded-xl border border-[#c98722]/30 bg-[#fff8e8] p-2.5">
			<div className="flex items-center justify-between gap-2">
				<span className="text-[11.5px] font-bold text-[#3e291c]">我的声音</span>
				{loadingPack ? (
					<span className="text-[10px] text-[#7b5d47]">检查中…</span>
				) : hasRefAudio ? (
					<span className="rounded-full border border-[#3e9e7a]/40 bg-[#e6f7f0] px-1.5 py-0.5 text-[9.5px] font-bold text-[#1f6e50]">
						已就绪
					</span>
				) : (
					<span className="rounded-full border border-[#c98722]/40 bg-[#fff2cc] px-1.5 py-0.5 text-[9.5px] font-bold text-[#8a5108]">
						未设置
					</span>
				)}
			</div>

			<p className="mt-1 text-[10.5px] leading-snug text-[#5a3e2b]">
				{loadingPack
					? "正在检查当前声音设置…"
					: hasTestVoice
						? "当前使用你上传的测试音，试听与说话都会临时用它；点「使用默认」可恢复默认参考音。"
						: hasRefAudio && pack
							? `当前使用「${pack.name}」的默认参考音。想换一种感觉，重新上传或录一段即可。`
							: "本机合成需要一段你的声音：上传一段 5~30 秒清晰说话的音频，或直接录一段，用于本次本机语音合成测试。"}
			</p>

			{recording ? (
				<div className="mt-2 space-y-1.5 rounded-lg border border-[#d94b3e]/30 bg-[#fffdf8] p-2">
					<div className="flex items-center justify-between gap-2 text-[11px]">
						<span className="flex items-center gap-1.5 font-semibold text-[#a52b20]">
							<span className="inline-block h-2 w-2 animate-pulse rounded-full bg-[#d94b3e]" />
							正在录音 <ElapsedSeconds startedAtMs={micStartedAtMs} />
						</span>
						<div
							className="flex h-4 items-end gap-0.5"
							role="img"
							aria-label="录音实时音量"
							title="麦克风音量"
						>
							{LEVEL_BARS.map((bar) => {
								const height = Math.max(18, Math.min(100, Math.round(micLevel * bar.weight * 100)));
								return (
									<span
										key={bar.id}
										style={{ height: `${height}%` }}
										className="w-1 rounded-full bg-[#d94b3e] transition-[height] duration-75"
									/>
								);
							})}
						</div>
					</div>
					<p className="text-[10.5px] leading-snug text-[#7b5d47]">
						{trimmedRefText ? `请照着念：${trimmedRefText}` : "请自然地说几句话（5~30 秒）"}
					</p>
					<div className="flex items-center justify-end gap-1.5">
						<button
							type="button"
							onClick={handleCancelRecord}
							className="rounded-lg border border-[#5a3e2b]/22 bg-[#fffdf8] px-2.5 py-1 text-[11px] font-medium text-[#7b5d47] hover:bg-[#5a3e2b]/8"
						>
							取消
						</button>
						<button
							type="button"
							onClick={() => void handleStopRecord()}
							className="pet-candy-btn pet-candy-btn-red rounded-lg px-2.5 py-1 text-[11px] font-bold"
						>
							说完了
						</button>
					</div>
				</div>
			) : (
				<>
					<label className="mt-2 block text-[10.5px] font-semibold text-[#5a3e2b]">
						这段声音里说了什么？（选填）
						<input
							type="text"
							maxLength={500}
							value={refText}
							disabled={interactionsDisabled || recording}
							onChange={(e) => setRefText(e.target.value)}
							placeholder="例如：你好呀，今天过得怎么样？"
							className="mt-1 w-full rounded-lg border border-[#5a3e2b]/24 bg-white px-2.5 py-1.5 text-[11px] font-normal text-[#3e291c] placeholder:text-[#9c826b] focus:border-[#c98722] focus:outline-none disabled:opacity-50"
						/>
					</label>
					<p className="mt-1 text-[10px] leading-snug text-[#7b5d47]">
						录音时会显示这句话提示你照着读；不填也能生成，填了声音会更贴近。
					</p>
					<div className="mt-2 flex flex-wrap items-center gap-1.5">
						<label
							className={`inline-flex cursor-pointer items-center rounded-lg border border-[#5a3e2b]/22 bg-[#fffdf8] px-2.5 py-1 text-[11px] font-bold text-[#5a3e2b] hover:bg-[#fff3d6] ${
								interactionsDisabled ? "pointer-events-none opacity-45" : ""
							}`}
						>
							<input
								ref={fileInputRef}
								type="file"
								accept=".wav,.mp3,.m4a,.aac,.ogg,.opus,.flac,.webm,audio/*"
								disabled={interactionsDisabled || recording}
								className="sr-only"
								onChange={(e) => void handlePickFile(e)}
							/>
							{busy ? "保存中…" : hasRefAudio ? "换一段音频" : "上传音频"}
						</label>
						<button
							type="button"
							disabled={interactionsDisabled || recording}
							onClick={() => void handleStartRecord()}
							className="pet-candy-btn pet-candy-btn-gold rounded-lg px-2.5 py-1 text-[11px] font-bold disabled:opacity-45"
						>
							{hasRefAudio ? "重新录制" : "录制一段"}
						</button>
						{hasTestVoice && (
							<button
								type="button"
								disabled={interactionsDisabled || recording}
								onClick={() => void handleUseDefault()}
								className="rounded-lg border border-[#5a3e2b]/22 bg-[#fffdf8] px-2.5 py-1 text-[11px] font-bold text-[#5a3e2b] hover:bg-[#fff3d6] disabled:opacity-45"
							>
								使用默认
							</button>
						)}
						{micBusy && !recording && !busy && (
							<span className="text-[10.5px] text-[#7b5d47]">麦克风处理中…</span>
						)}
					</div>
				</>
			)}

			{notice && (
				<output className="mt-1.5 block text-[10.5px] font-semibold text-[#1f6e50]">
					{notice}
				</output>
			)}
			{errorMsg && (
				<p role="alert" className="mt-1.5 text-[10.5px] leading-snug text-[#a52b20]">
					{errorMsg}
				</p>
			)}
		</div>
	);
}
