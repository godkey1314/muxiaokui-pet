"""Pure audio DSP helpers: WAV I/O, resampling, Whisper mel, silence guards, and loudness leveling."""

from __future__ import annotations

import io
import math
from typing import Any

import numpy as np
import soundfile as sf
from fastapi import HTTPException
from scipy.signal import resample_poly

from .constants import (
    CUSTOM_VOICE_NORMALIZE_PEAK_DB,
    CUSTOM_VOICE_NORMALIZE_TARGET_DB,
    CUSTOM_VOICE_STREAM_GAIN_MAX,
    CUSTOM_VOICE_STREAM_GAIN_MIN,
    LEADING_SILENCE_KEEP_SEC,
    LEADING_SILENCE_THRESHOLD,
    SILENCE_FRAME_SEC,
    SMART_TURN_MAX_SAMPLES,
    TRAILING_SILENCE_KEEP_TAIL_SEC,
    TRAILING_SILENCE_MAX_SEC,
    TRAILING_SILENCE_MIN_VOICED_SEC,
    TRAILING_SILENCE_PEAK_THRESHOLD,
    TRAILING_SILENCE_RMS_THRESHOLD,
)


def _build_whisper_mel_filterbank() -> tuple[np.ndarray, np.ndarray]:
    """Precompute OpenAI Whisper 80-bin Slaney mel filterbank and periodic Hann(400) window."""
    f_sp = 200.0 / 3.0
    min_log_hz = 1000.0
    min_log_mel = min_log_hz / f_sp
    logstep = float(np.log(6.4) / 27.0)

    def _hz_to_mel(f: float) -> float:
        return min_log_mel + float(np.log(f / min_log_hz)) / logstep if f >= min_log_hz else f / f_sp

    def _mel_to_hz(m: np.ndarray) -> np.ndarray:
        return np.where(m >= min_log_mel, min_log_hz * np.exp(logstep * (m - min_log_mel)), f_sp * m)

    mels = np.linspace(_hz_to_mel(0.0), _hz_to_mel(8000.0), 82)
    hzs = _mel_to_hz(mels)
    fftfreqs = np.linspace(0.0, 8000.0, 201)
    fb = np.zeros((80, 201), dtype=np.float64)
    for idx in range(80):
        lower = (fftfreqs - hzs[idx]) / max(1e-8, float(hzs[idx + 1] - hzs[idx]))
        upper = (hzs[idx + 2] - fftfreqs) / max(1e-8, float(hzs[idx + 2] - hzs[idx + 1]))
        fb[idx] = np.maximum(0.0, np.minimum(lower, upper)) * (2.0 / max(1e-8, float(hzs[idx + 2] - hzs[idx])))
    hann = (0.5 - 0.5 * np.cos(2.0 * np.pi * np.arange(400, dtype=np.float64) / 400.0)).astype(np.float64)
    return fb, hann


_WHISPER_MEL_FB, _WHISPER_HANN_WIN = _build_whisper_mel_filterbank()


def compute_whisper_log_mel(audio_16k: np.ndarray) -> np.ndarray:
    """Compute [80, 800] float32 log-mel spectrogram matching WhisperFeatureExtractor(chunk_length=8, do_normalize=True)."""
    wav = np.asarray(audio_16k, dtype=np.float32).reshape(-1)
    if wav.size > SMART_TURN_MAX_SAMPLES:
        wav = wav[-SMART_TURN_MAX_SAMPLES:]
    elif wav.size < SMART_TURN_MAX_SAMPLES:
        wav = np.pad(wav, (SMART_TURN_MAX_SAMPLES - wav.size, 0), mode="constant")
    wav_f64 = wav.astype(np.float64)
    mean = float(np.mean(wav_f64))
    var = float(np.var(wav_f64))
    wav_norm = (wav_f64 - mean) / math.sqrt(var + 1e-7)
    padded = np.pad(wav_norm, (200, 200), mode="reflect")
    frames = np.lib.stride_tricks.sliding_window_view(padded, 400)[::160][:800]
    spec = np.fft.rfft(frames * _WHISPER_HANN_WIN, n=400, axis=1)
    magnitudes = (np.abs(spec) ** 2).T
    mel_spec = _WHISPER_MEL_FB @ magnitudes
    log_spec = np.log10(np.maximum(mel_spec, 1e-10))
    log_spec = np.maximum(log_spec, float(log_spec.max()) - 8.0)
    log_spec = (log_spec + 4.0) / 4.0
    return np.ascontiguousarray(log_spec, dtype=np.float32)


def read_wav_mono_float32(raw_bytes: bytes) -> tuple[np.ndarray, int]:
    try:
        audio, sr = sf.read(io.BytesIO(raw_bytes), dtype="float32", always_2d=False)
    except Exception as exc:
        raise HTTPException(status_code=400, detail=f"invalid wav audio: {exc}") from exc
    if audio.size == 0 or sr <= 0:
        raise HTTPException(status_code=400, detail="empty audio waveform")
    if audio.ndim > 1:
        audio = np.mean(audio, axis=-1, dtype=np.float32)
    return np.ascontiguousarray(audio, dtype=np.float32), int(sr)


def resample_audio(audio: np.ndarray, orig_sr: int, target_sr: int) -> np.ndarray:
    if orig_sr == target_sr:
        return audio
    divisor = math.gcd(orig_sr, target_sr)
    up = target_sr // divisor
    down = orig_sr // divisor
    resampled = resample_poly(audio, up, down)
    return np.ascontiguousarray(resampled, dtype=np.float32)


def float32_to_pcm16le(samples: np.ndarray) -> bytes:
    clipped = np.clip(np.asarray(samples, dtype=np.float32), -1.0, 1.0)
    scaled = np.where(clipped < 0.0, clipped * 32768.0, clipped * 32767.0)
    return np.round(scaled).clip(-32768, 32767).astype("<i2").tobytes()


def trim_leading_silence(
    samples: np.ndarray,
    sr: int,
    threshold: float = LEADING_SILENCE_THRESHOLD,
    keep_sec: float = LEADING_SILENCE_KEEP_SEC,
) -> tuple[np.ndarray, bool]:
    """Strip dead leading silence emitted by autoregressive TTS while keeping a natural onset margin."""
    arr = np.asarray(samples, dtype=np.float32).reshape(-1)
    if arr.size == 0:
        return arr, False
    hits = np.flatnonzero(np.abs(arr) >= threshold)
    if hits.size == 0:
        return np.empty(0, dtype=np.float32), False
    keep_samples = max(0, int(round(keep_sec * max(1, sr))))
    start = max(0, int(hits[0]) - keep_samples)
    return np.ascontiguousarray(arr[start:], dtype=np.float32), True


def _frame_voiced_flags(
    arr: np.ndarray,
    frame_samples: int,
    rms_threshold: float,
    peak_threshold: float,
) -> list[tuple[int, bool]]:
    """Classify sequential fixed-size frames as voiced when RMS or peak exceeds threshold."""
    out: list[tuple[int, bool]] = []
    n_full = arr.size // frame_samples
    rem = arr.size % frame_samples
    if n_full > 0:
        frames = arr[: n_full * frame_samples].reshape(n_full, frame_samples)
        peaks = np.max(np.abs(frames), axis=1)
        rmss = np.sqrt(np.mean(frames * frames, axis=1))
        flags = (peaks >= peak_threshold) | (rmss >= rms_threshold)
        for is_voiced in flags.tolist():
            out.append((frame_samples, bool(is_voiced)))
    if rem > 0:
        tail = arr[n_full * frame_samples :]
        tail_peak = float(np.max(np.abs(tail)))
        tail_rms = float(np.sqrt(np.mean(tail * tail)))
        out.append((rem, tail_peak >= peak_threshold or tail_rms >= rms_threshold))
    return out


class TrailingSilenceGuard:
    """Detects sustained post-speech silence to stop runaway autoregressive TTS cleanly."""

    def __init__(
        self,
        sample_rate: int,
        rms_threshold: float = TRAILING_SILENCE_RMS_THRESHOLD,
        peak_threshold: float = TRAILING_SILENCE_PEAK_THRESHOLD,
        max_silence_sec: float = TRAILING_SILENCE_MAX_SEC,
        keep_tail_sec: float = TRAILING_SILENCE_KEEP_TAIL_SEC,
        min_voiced_sec: float = TRAILING_SILENCE_MIN_VOICED_SEC,
    ) -> None:
        self.sample_rate = max(1, int(sample_rate))
        self.rms_threshold = float(rms_threshold)
        self.peak_threshold = float(peak_threshold)
        self.max_silence_samples = max(1, int(round(max(0.0, max_silence_sec) * self.sample_rate)))
        self.keep_tail_samples = max(0, int(round(max(0.0, keep_tail_sec) * self.sample_rate)))
        self.min_voiced_samples = max(1, int(round(max(0.0, min_voiced_sec) * self.sample_rate)))
        self._frame_samples = max(1, int(round(SILENCE_FRAME_SEC * self.sample_rate)))
        self._voiced_samples = 0
        self._trailing_silence_samples = 0
        self._triggered = False

    @property
    def triggered(self) -> bool:
        return self._triggered

    @property
    def has_sufficient_speech(self) -> bool:
        return self._voiced_samples >= self.min_voiced_samples

    def feed(self, samples: np.ndarray) -> tuple[np.ndarray, bool]:
        arr = np.asarray(samples, dtype=np.float32).reshape(-1)
        if self._triggered:
            return np.empty(0, dtype=np.float32), True
        if arr.size == 0:
            return arr, False

        prev_silence_before_chunk = self._trailing_silence_samples
        last_voiced_end_in_chunk: int | None = None
        offset = 0
        for flen, is_voiced in _frame_voiced_flags(
            arr,
            self._frame_samples,
            self.rms_threshold,
            self.peak_threshold,
        ):
            if is_voiced:
                self._voiced_samples += flen
                self._trailing_silence_samples = 0
                last_voiced_end_in_chunk = offset + flen
            elif self._voiced_samples >= self.min_voiced_samples:
                self._trailing_silence_samples += flen
                if self._trailing_silence_samples >= self.max_silence_samples:
                    self._triggered = True
                    if last_voiced_end_in_chunk is not None:
                        cut_idx = min(arr.size, last_voiced_end_in_chunk + self.keep_tail_samples)
                    else:
                        rem_keep = max(0, self.keep_tail_samples - prev_silence_before_chunk)
                        cut_idx = min(arr.size, rem_keep)
                    return np.ascontiguousarray(arr[:cut_idx], dtype=np.float32), True
            offset += flen
        return np.ascontiguousarray(arr, dtype=np.float32), False


def trim_trailing_silence(
    samples: np.ndarray,
    sr: int,
    rms_threshold: float = TRAILING_SILENCE_RMS_THRESHOLD,
    peak_threshold: float = TRAILING_SILENCE_PEAK_THRESHOLD,
    max_silence_sec: float = TRAILING_SILENCE_MAX_SEC,
    keep_tail_sec: float = TRAILING_SILENCE_KEEP_TAIL_SEC,
    min_voiced_sec: float = TRAILING_SILENCE_MIN_VOICED_SEC,
) -> tuple[np.ndarray, bool]:
    """Trim runaway trailing silence (>= max_silence_sec) after valid speech while keeping natural tail."""
    arr = np.asarray(samples, dtype=np.float32).reshape(-1)
    if arr.size == 0:
        return arr, False
    sr_safe = max(1, int(sr))
    frame_samples = max(1, int(round(SILENCE_FRAME_SEC * sr_safe)))
    max_silence_samples = max(1, int(round(max(0.0, max_silence_sec) * sr_safe)))
    keep_tail_samples = max(0, int(round(max(0.0, keep_tail_sec) * sr_safe)))
    min_voiced_samples = max(1, int(round(max(0.0, min_voiced_sec) * sr_safe)))

    voiced_samples = 0
    last_voiced_end = 0
    offset = 0
    for flen, is_voiced in _frame_voiced_flags(arr, frame_samples, rms_threshold, peak_threshold):
        offset += flen
        if is_voiced:
            voiced_samples += flen
            last_voiced_end = offset

    if voiced_samples < min_voiced_samples:
        return arr, False

    trailing_silence = arr.size - last_voiced_end
    if trailing_silence < max_silence_samples:
        return arr, False

    cut_end = min(arr.size, last_voiced_end + keep_tail_samples)
    return np.ascontiguousarray(arr[:cut_end], dtype=np.float32), True


def compute_active_rms(samples: np.ndarray, sr: int) -> float:
    y = np.asarray(samples, dtype=np.float32).reshape(-1)
    if y.size == 0:
        return 0.0
    hop = max(1, int(max(1, sr) * 0.02))
    if y.size >= hop * 4:
        n = y.size // hop
        frames = y[: n * hop].reshape(n, hop)
        rms = np.sqrt(np.mean(frames**2, axis=1) + 1e-12)
        thr = max(1e-4, float(np.percentile(rms, 80)) * 0.15)
        active = frames[rms >= thr].reshape(-1)
        if active.size > hop:
            return float(np.sqrt(np.mean(active**2) + 1e-12))
    return float(np.sqrt(np.mean(y**2) + 1e-12))


def normalize_active_rms(
    samples: np.ndarray,
    sr: int,
    target_db: float = CUSTOM_VOICE_NORMALIZE_TARGET_DB,
    peak_db: float = CUSTOM_VOICE_NORMALIZE_PEAK_DB,
) -> np.ndarray:
    """Normalize active-speech loudness for fine-tuned custom_voice models with safe peak limiting."""
    y = np.asarray(samples, dtype=np.float32).reshape(-1)
    if y.size == 0:
        return y
    cur_rms = compute_active_rms(y, sr)
    gain = min(10.0 ** (18.0 / 20.0), (10.0 ** (target_db / 20.0)) / max(cur_rms, 1e-7))
    out = y * gain
    peak_lin = 10.0 ** (peak_db / 20.0)
    mx = float(np.max(np.abs(out)))
    if mx > peak_lin:
        out = out * (peak_lin / mx)
    return np.ascontiguousarray(np.clip(out, -0.999, 0.999), dtype=np.float32)


def compute_stream_loudness_gain(
    first_voiced_chunk: np.ndarray,
    sr: int,
    target_db: float = CUSTOM_VOICE_NORMALIZE_TARGET_DB,
) -> float:
    """Estimate a bounded linear gain from the first voiced streaming chunk to match batch loudness safely."""
    cur_rms = compute_active_rms(first_voiced_chunk, sr)
    if cur_rms <= 1e-7:
        return 1.0
    raw_gain = (10.0 ** (target_db / 20.0)) / cur_rms
    return float(max(CUSTOM_VOICE_STREAM_GAIN_MIN, min(CUSTOM_VOICE_STREAM_GAIN_MAX, raw_gain)))


def apply_stream_gain_and_soft_limit(
    samples: np.ndarray,
    gain: float,
    peak_db: float = CUSTOM_VOICE_NORMALIZE_PEAK_DB,
) -> np.ndarray:
    """Apply fixed linear gain plus smooth per-sample soft peak limiting to prevent chunk-boundary steps."""
    y = np.asarray(samples, dtype=np.float32).reshape(-1)
    if y.size == 0:
        return y
    out = y * float(gain)
    peak_lin = float(10.0 ** (peak_db / 20.0))
    knee = peak_lin * 0.85
    headroom = max(1e-4, peak_lin - knee)
    abs_out = np.abs(out)
    over = abs_out > knee
    if np.any(over):
        excess = abs_out[over] - knee
        limited = knee + headroom * np.tanh(excess / headroom)
        out = out.copy()
        out[over] = np.sign(out[over]) * limited
    return np.ascontiguousarray(np.clip(out, -0.999, 0.999), dtype=np.float32)


def postprocess_tts_waveform(wavs: Any, sr: int, *, is_custom_voice: bool) -> tuple[np.ndarray, bool]:
    if not wavs or len(wavs[0]) == 0:
        raise HTTPException(status_code=500, detail="TTS produced empty audio")
    sr_int = int(sr)
    wav = np.clip(np.asarray(wavs[0], dtype=np.float32).reshape(-1), -1.0, 1.0)
    trimmed, has_speech = trim_leading_silence(wav, sr_int)
    if has_speech and trimmed.size > 0:
        wav = trimmed
    wav, trailing_trimmed = trim_trailing_silence(wav, sr_int)
    if is_custom_voice and wav.size > 0:
        wav = normalize_active_rms(
            wav,
            sr_int,
            target_db=CUSTOM_VOICE_NORMALIZE_TARGET_DB,
            peak_db=CUSTOM_VOICE_NORMALIZE_PEAK_DB,
        )
        if not trailing_trimmed:
            wav, trailing_trimmed = trim_trailing_silence(wav, sr_int)
    return wav, trailing_trimmed
