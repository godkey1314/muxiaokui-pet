import {
	type RecordedWavAudio,
	describeMicError,
	encodeMonoSamplesToWavAudio,
	mixToMono,
} from "./wavCodec.ts";

const MIN_RECORD_DURATION_MS = 250;
const MAX_RECORD_DURATION_MS = 30000;

function pickRecorderMimeType(): string {
	if (typeof MediaRecorder === "undefined") {
		return "";
	}
	const candidates = ["audio/webm;codecs=opus", "audio/webm", "audio/ogg;codecs=opus", "audio/mp4"];
	for (const mime of candidates) {
		if (MediaRecorder.isTypeSupported(mime)) {
			return mime;
		}
	}
	return "";
}

/**
 * Headless browser microphone recorder that captures real speech, reports live
 * RMS level for visual feedback, and encodes standard 16kHz mono PCM16 WAV.
 */
export class MicWavRecorder {
	private stream: MediaStream | null = null;
	private audioCtx: AudioContext | null = null;
	private recorder: MediaRecorder | null = null;
	private chunks: Blob[] = [];
	private levelTimer: number | null = null;
	private maxTimer: number | null = null;
	private startedAt = 0;
	private starting = false;
	private active = false;
	private sessionSeq = 0;

	isRecording(): boolean {
		return this.active;
	}

	async start(options?: {
		onLevel?: (level01: number) => void;
		onAutoStop?: () => void;
	}): Promise<void> {
		if (this.active || this.starting) {
			return;
		}
		if (
			typeof navigator === "undefined" ||
			!navigator.mediaDevices ||
			typeof navigator.mediaDevices.getUserMedia !== "function"
		) {
			throw new Error("当前浏览器环境不支持麦克风采集，请改用上传 WAV 测试");
		}
		if (typeof MediaRecorder === "undefined") {
			throw new Error("当前浏览器不支持 MediaRecorder 录音接口");
		}

		this.starting = true;
		const seq = ++this.sessionSeq;

		let stream: MediaStream;
		try {
			stream = await navigator.mediaDevices.getUserMedia({
				audio: {
					channelCount: 1,
					echoCancellation: true,
					noiseSuppression: true,
					autoGainControl: true,
				},
			});
		} catch (err) {
			if (seq === this.sessionSeq) {
				this.starting = false;
			}
			throw new Error(describeMicError(err));
		}

		// If cancel() was called while awaiting microphone permission, immediately release tracks.
		if (seq !== this.sessionSeq) {
			for (const track of stream.getTracks()) {
				track.stop();
			}
			return;
		}

		this.stream = stream;
		this.chunks = [];
		this.startedAt = Date.now();
		this.starting = false;
		this.active = true;

		try {
			const mimeType = pickRecorderMimeType();
			const recorder = mimeType
				? new MediaRecorder(stream, { mimeType })
				: new MediaRecorder(stream);
			recorder.ondataavailable = (ev) => {
				if (ev.data && ev.data.size > 0) {
					this.chunks.push(ev.data);
				}
			};
			this.recorder = recorder;

			if (options?.onLevel && typeof AudioContext !== "undefined") {
				const ctx = new AudioContext();
				this.audioCtx = ctx;
				const source = ctx.createMediaStreamSource(stream);
				const analyser = ctx.createAnalyser();
				analyser.fftSize = 512;
				source.connect(analyser);
				const buf = new Float32Array(analyser.fftSize);
				const onLevel = options.onLevel;
				this.levelTimer = window.setInterval(() => {
					if (seq !== this.sessionSeq || !this.active) {
						return;
					}
					analyser.getFloatTimeDomainData(buf);
					let sumSq = 0;
					for (let i = 0; i < buf.length; i++) {
						sumSq += buf[i] * buf[i];
					}
					const rms = Math.sqrt(sumSq / buf.length);
					// Boost normal voice RMS (~0.02..0.25) into a responsive 0..1 meter.
					onLevel(Math.min(1, rms * 5));
				}, 60);
			}

			recorder.start(100);
			if (options?.onAutoStop) {
				this.maxTimer = window.setTimeout(() => {
					if (seq === this.sessionSeq && this.active) {
						options.onAutoStop?.();
					}
				}, MAX_RECORD_DURATION_MS);
			}
		} catch (err) {
			this.active = false;
			this.cleanupResources();
			throw new Error(describeMicError(err));
		}
	}

	async stop(): Promise<RecordedWavAudio> {
		if (!this.active || !this.recorder) {
			this.active = false;
			this.starting = false;
			this.cleanupResources();
			throw new Error("当前未在录音状态");
		}
		const recorder = this.recorder;
		const elapsedMs = Date.now() - this.startedAt;
		this.active = false;

		let rawBlob: Blob;
		try {
			rawBlob = await new Promise<Blob>((resolve, reject) => {
				const finish = () => {
					const mime = recorder.mimeType || "audio/webm";
					resolve(new Blob(this.chunks, { type: mime }));
				};
				if (recorder.state === "inactive") {
					finish();
					return;
				}
				recorder.onstop = finish;
				recorder.onerror = () => reject(new Error("麦克风录音意外中断"));
				try {
					recorder.stop();
				} catch {
					finish();
				}
			});
		} finally {
			this.cleanupResources();
		}

		if (elapsedMs < MIN_RECORD_DURATION_MS || rawBlob.size === 0) {
			throw new Error("说话时间太短，请至少说半秒钟再结束录音");
		}

		const rawBytes = await rawBlob.arrayBuffer();
		const decodeCtx = new AudioContext();
		let decoded: AudioBuffer;
		try {
			decoded = await decodeCtx.decodeAudioData(rawBytes.slice(0));
		} catch {
			throw new Error("浏览器解码录音音频失败，请重试");
		} finally {
			void decodeCtx.close().catch(() => {});
		}

		const mono = mixToMono(decoded);
		return encodeMonoSamplesToWavAudio(mono, decoded.sampleRate);
	}

	cancel(): void {
		this.sessionSeq++;
		this.starting = false;
		this.active = false;
		if (this.recorder && this.recorder.state !== "inactive") {
			this.recorder.onstop = null;
			this.recorder.onerror = null;
			try {
				this.recorder.stop();
			} catch {
				// Ignore stop errors during teardown.
			}
		}
		this.cleanupResources();
	}

	private cleanupResources(): void {
		if (this.levelTimer !== null) {
			window.clearInterval(this.levelTimer);
			this.levelTimer = null;
		}
		if (this.maxTimer !== null) {
			window.clearTimeout(this.maxTimer);
			this.maxTimer = null;
		}
		if (this.audioCtx) {
			void this.audioCtx.close().catch(() => {});
			this.audioCtx = null;
		}
		if (this.stream) {
			for (const track of this.stream.getTracks()) {
				track.stop();
			}
			this.stream = null;
		}
		this.recorder = null;
		this.chunks = [];
	}
}
