export interface RecordedWavAudio {
	wavBase64: string;
	blobUrl: string;
	durationMs: number;
	sampleRate: number;
	peakLevel: number;
}

export const TARGET_SAMPLE_RATE = 16000;

export function arrayBufferToBase64(buf: ArrayBuffer): string {
	const bytes = new Uint8Array(buf);
	const chunkSize = 0x2000;
	const parts: string[] = [];
	for (let i = 0; i < bytes.length; i += chunkSize) {
		const slice = bytes.subarray(i, i + chunkSize);
		parts.push(String.fromCharCode(...slice));
	}
	return globalThis.btoa(parts.join(""));
}

export function decodeBase64ToBlobUrl(b64: string, mime: string): string | null {
	try {
		const binary = globalThis.atob(b64);
		const bytes = new Uint8Array(binary.length);
		for (let i = 0; i < binary.length; i++) {
			bytes[i] = binary.charCodeAt(i);
		}
		const blob = new Blob([bytes], { type: mime || "audio/wav" });
		return URL.createObjectURL(blob);
	} catch {
		return null;
	}
}

export function downsampleMono(
	input: Float32Array,
	srcRate: number,
	dstRate: number,
): Float32Array {
	if (srcRate === dstRate || input.length === 0) {
		return input;
	}
	const ratio = srcRate / dstRate;
	const outLen = Math.max(1, Math.round(input.length / ratio));
	const output = new Float32Array(outLen);
	if (ratio > 1) {
		// Box-filter averaging over each decimation window reduces high-frequency aliasing.
		for (let i = 0; i < outLen; i++) {
			const start = Math.floor(i * ratio);
			const end = Math.min(input.length, Math.max(start + 1, Math.floor((i + 1) * ratio)));
			let sum = 0;
			for (let j = start; j < end; j++) {
				sum += input[j] ?? 0;
			}
			output[i] = sum / (end - start);
		}
		return output;
	}
	for (let i = 0; i < outLen; i++) {
		const pos = i * ratio;
		const idx = Math.floor(pos);
		const frac = pos - idx;
		const a = input[idx] ?? 0;
		const b = input[Math.min(idx + 1, input.length - 1)] ?? a;
		output[i] = a + (b - a) * frac;
	}
	return output;
}

export function mixToMono(audioBuffer: AudioBuffer): Float32Array {
	if (audioBuffer.numberOfChannels <= 1) {
		return audioBuffer.getChannelData(0);
	}
	const len = audioBuffer.length;
	const mixed = new Float32Array(len);
	const channels = audioBuffer.numberOfChannels;
	for (let ch = 0; ch < channels; ch++) {
		const data = audioBuffer.getChannelData(ch);
		for (let i = 0; i < len; i++) {
			mixed[i] += data[i] / channels;
		}
	}
	return mixed;
}

export function concatFloat32Chunks(chunks: readonly Float32Array[]): Float32Array {
	let total = 0;
	for (const c of chunks) {
		total += c.length;
	}
	const out = new Float32Array(total);
	let offset = 0;
	for (const c of chunks) {
		out.set(c, offset);
		offset += c.length;
	}
	return out;
}

export function encodeMonoPcm16Wav(samples: Float32Array, sampleRate: number): ArrayBuffer {
	const byteLength = 44 + samples.length * 2;
	const buffer = new ArrayBuffer(byteLength);
	const view = new DataView(buffer);

	const writeAscii = (offset: number, str: string) => {
		for (let i = 0; i < str.length; i++) {
			view.setUint8(offset + i, str.charCodeAt(i));
		}
	};

	writeAscii(0, "RIFF");
	view.setUint32(4, 36 + samples.length * 2, true);
	writeAscii(8, "WAVE");
	writeAscii(12, "fmt ");
	view.setUint32(16, 16, true); // PCM chunk size
	view.setUint16(20, 1, true); // PCM format
	view.setUint16(22, 1, true); // mono
	view.setUint32(24, sampleRate, true);
	view.setUint32(28, sampleRate * 2, true); // byte rate
	view.setUint16(32, 2, true); // block align
	view.setUint16(34, 16, true); // bits per sample
	writeAscii(36, "data");
	view.setUint32(40, samples.length * 2, true);

	let offset = 44;
	for (let i = 0; i < samples.length; i++) {
		const clamped = Math.max(-1, Math.min(1, samples[i]));
		view.setInt16(offset, clamped < 0 ? clamped * 0x8000 : clamped * 0x7fff, true);
		offset += 2;
	}
	return buffer;
}

export function encodeMonoSamplesToWavAudio(
	monoSamples: Float32Array,
	srcSampleRate: number,
): RecordedWavAudio {
	const resampled = downsampleMono(monoSamples, srcSampleRate, TARGET_SAMPLE_RATE);
	let peak = 0;
	for (let i = 0; i < resampled.length; i++) {
		const abs = Math.abs(resampled[i]);
		if (abs > peak) {
			peak = abs;
		}
	}
	const wavBuf = encodeMonoPcm16Wav(resampled, TARGET_SAMPLE_RATE);
	const wavBlob = new Blob([wavBuf], { type: "audio/wav" });
	return {
		wavBase64: arrayBufferToBase64(wavBuf),
		blobUrl: URL.createObjectURL(wavBlob),
		durationMs: Math.round((resampled.length / TARGET_SAMPLE_RATE) * 1000),
		sampleRate: TARGET_SAMPLE_RATE,
		peakLevel: peak,
	};
}

export function pcm16LeChunkToFloat32(
	chunk: Uint8Array,
	carryByte: number | null,
): { samples: Float32Array; nextCarry: number | null; rms: number } {
	let merged: Uint8Array;
	if (carryByte !== null) {
		merged = new Uint8Array(chunk.length + 1);
		merged[0] = carryByte;
		merged.set(chunk, 1);
	} else {
		merged = chunk;
	}
	const sampleCount = Math.floor(merged.length / 2);
	const nextCarry = merged.length % 2 === 1 ? (merged[merged.length - 1] ?? null) : null;
	const samples = new Float32Array(sampleCount);
	const view = new DataView(merged.buffer, merged.byteOffset, sampleCount * 2);
	let sumSq = 0;
	for (let i = 0; i < sampleCount; i++) {
		const s = view.getInt16(i * 2, true) / 32768;
		samples[i] = s;
		sumSq += s * s;
	}
	const rms = sampleCount > 0 ? Math.sqrt(sumSq / sampleCount) : 0;
	return { samples, nextCarry, rms };
}

export function describeMicError(err: unknown): string {
	if (err instanceof DOMException) {
		if (err.name === "NotAllowedError" || err.name === "PermissionDeniedError") {
			return "麦克风权限被拒绝，请在浏览器地址栏允许麦克风访问后重试";
		}
		if (err.name === "NotFoundError" || err.name === "DevicesNotFoundError") {
			return "未检测到可用麦克风设备，请检查系统录音设备或改用上传 WAV 测试";
		}
		if (err.name === "NotReadableError" || err.name === "TrackStartError") {
			return "麦克风正被其他程序占用，无法启动录音";
		}
	}
	if (err instanceof Error && err.message) {
		return err.message;
	}
	return "无法启动麦克风录音";
}
