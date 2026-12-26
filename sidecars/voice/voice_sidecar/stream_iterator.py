"""Lock-owned streaming TTS chunk iterator with race-free disconnect and GPU-step handoff."""

from __future__ import annotations

import threading
import time
from collections.abc import Callable
from typing import Any

import numpy as np
from fastapi import HTTPException

from .audio_dsp import (
    TrailingSilenceGuard,
    apply_stream_gain_and_soft_limit,
    compute_stream_loudness_gain,
    float32_to_pcm16le,
    trim_leading_silence,
)
from .constants import (
    LOGGER,
    MAX_STREAM_LEADING_SILENCE_SEC,
    TTS_REPETITION_PENALTY,
    TTS_TEMPERATURE,
    TTS_TOP_K,
    TTS_TOP_P,
)
from .tts_config import is_max_tokens_suspected, log_tts_done


def open_fast_graph_stream(
    model: Any,
    *,
    is_custom_voice: bool,
    cleaned_text: str,
    qwen_lang: str,
    resolved_speaker: str,
    sampling: dict[str, Any],
    max_new_tokens: int,
    chunk_size: int,
    prompt_items: Any,
    ref_text: str,
) -> Any:
    """Open the FasterQwen3TTS streaming chunk generator for custom_voice or voice-clone models."""
    if is_custom_voice:
        return model.generate_custom_voice_streaming(
            text=cleaned_text,
            speaker=resolved_speaker,
            language=qwen_lang,
            instruct=None,
            chunk_size=chunk_size,
            max_new_tokens=max_new_tokens,
            non_streaming_mode=True,
            do_sample=True,
            temperature=sampling["temperature"],
            top_p=sampling["top_p"],
            top_k=sampling["top_k"],
            repetition_penalty=sampling["repetition_penalty"],
        )
    return model.generate_voice_clone_streaming(
        text=cleaned_text,
        language=qwen_lang,
        voice_clone_prompt=prompt_items,
        ref_text=ref_text.strip(),
        chunk_size=chunk_size,
        max_new_tokens=max_new_tokens,
        non_streaming_mode=True,
        temperature=TTS_TEMPERATURE,
        top_k=TTS_TOP_K,
        top_p=TTS_TOP_P,
        repetition_penalty=TTS_REPETITION_PENALTY,
    )


def prefetch_first_stream_chunk(
    gen: Any,
    *,
    is_cancelled: Callable[[], bool],
    is_custom_voice: bool,
) -> tuple[bytes, int, float | None, TrailingSilenceGuard]:
    """Consume chunks until first voiced audio (or safety silence cap), deriving gain and silence guard."""
    import torch

    first_bytes = b""
    first_sr = 24000
    skipped_samples = 0
    last_silent_chunk: np.ndarray | None = None
    stream_gain: float | None = 1.0 if is_custom_voice else None
    silence_guard: TrailingSilenceGuard | None = None
    with torch.inference_mode():
        for chunk_wav, chunk_sr, _timing in gen:
            if is_cancelled():
                raise HTTPException(status_code=499, detail="tts interrupted")
            first_sr = int(chunk_sr)
            arr = np.asarray(chunk_wav, dtype=np.float32).reshape(-1)
            if arr.size == 0:
                continue
            trimmed, has_speech = trim_leading_silence(arr, first_sr)
            if has_speech and trimmed.size > 0:
                if is_custom_voice:
                    stream_gain = compute_stream_loudness_gain(trimmed, first_sr)
                    trimmed = apply_stream_gain_and_soft_limit(trimmed, stream_gain)
                silence_guard = TrailingSilenceGuard(first_sr)
                trimmed, _ = silence_guard.feed(trimmed)
                first_bytes = float32_to_pcm16le(trimmed)
                break
            skipped_samples += arr.size
            last_silent_chunk = arr
            if skipped_samples >= int(MAX_STREAM_LEADING_SILENCE_SEC * first_sr):
                first_arr = (
                    apply_stream_gain_and_soft_limit(arr, stream_gain) if stream_gain is not None else arr
                )
                silence_guard = TrailingSilenceGuard(first_sr)
                first_arr, _ = silence_guard.feed(first_arr)
                first_bytes = float32_to_pcm16le(first_arr)
                break

    if is_cancelled():
        raise HTTPException(status_code=499, detail="tts interrupted")
    if not first_bytes and last_silent_chunk is not None and last_silent_chunk.size > 0:
        fallback_arr = (
            apply_stream_gain_and_soft_limit(last_silent_chunk, stream_gain)
            if stream_gain is not None
            else last_silent_chunk
        )
        silence_guard = TrailingSilenceGuard(first_sr)
        fallback_arr, _ = silence_guard.feed(fallback_arr)
        first_bytes = float32_to_pcm16le(fallback_arr)
    if not first_bytes:
        raise HTTPException(status_code=500, detail="TTS produced empty audio")
    if silence_guard is None:
        silence_guard = TrailingSilenceGuard(first_sr)
    return first_bytes, first_sr, stream_gain, silence_guard


class LockedStreamIterator:
    """Guarantees idempotent, race-free TTS lock release even when client disconnects mid-GPU step."""

    def __init__(
        self,
        lock: threading.Lock,
        gen: Any,
        first_bytes: bytes,
        *,
        is_cancelled: Callable[[], bool] | None = None,
        on_close: Callable[[], None] | None = None,
        audio_gain: float | None = None,
        silence_guard: TrailingSilenceGuard | None = None,
        sample_rate: int = 24000,
        log_meta: dict[str, Any] | None = None,
    ) -> None:
        self._lock = lock
        self._gen = gen
        self._first_bytes: bytes | None = first_bytes
        self._is_cancelled = is_cancelled
        self._on_close = on_close
        self._audio_gain = audio_gain
        self._silence_guard = silence_guard
        self._sample_rate = max(1, int(sample_rate))
        self._log_meta = dict(log_meta) if log_meta is not None else None
        self._emitted_samples = 0
        self._eof = False
        self._stop_reason = ""
        self._close_requested = False
        self._in_next = False
        self._finalized = False
        self._close_lock = threading.Lock()

    def _cancelled(self) -> bool:
        return self._close_requested or self._finalized or (self._is_cancelled is not None and self._is_cancelled())

    def __iter__(self) -> LockedStreamIterator:
        return self

    def __next__(self) -> bytes:
        first_out: bytes | None = None
        with self._close_lock:
            if self._finalized or self._close_requested or (self._is_cancelled is not None and self._is_cancelled()):
                if not self._stop_reason:
                    self._stop_reason = "cancelled"
                self._close_requested = True
                gen, on_close, should_finalize = self._claim_finalize_locked()
            else:
                if self._first_bytes is not None:
                    out = self._first_bytes
                    self._first_bytes = None
                    if out:
                        self._emitted_samples += len(out) // 2
                        if self._silence_guard is not None and self._silence_guard.triggered:
                            self._stop_reason = "trailing_silence"
                            self._close_requested = True
                            first_out = out
                            gen, on_close, should_finalize = self._claim_finalize_locked()
                        else:
                            return out
                if first_out is None:
                    if self._silence_guard is not None and self._silence_guard.triggered:
                        self._stop_reason = "trailing_silence"
                        self._close_requested = True
                        gen, on_close, should_finalize = self._claim_finalize_locked()
                    else:
                        gen = self._gen
                        if gen is None:
                            self._eof = True
                            self._close_requested = True
                            gen, on_close, should_finalize = self._claim_finalize_locked()
                        else:
                            self._in_next = True
                            on_close = None
                            should_finalize = False

        if should_finalize:
            self._run_finalize(gen, on_close)
            if first_out is not None:
                return first_out
            raise StopIteration
        if self._close_requested or self._finalized:
            raise StopIteration

        exhausted_or_failed = False
        try:
            import torch

            with torch.inference_mode():
                for chunk_wav, _chunk_sr, _timing in gen:
                    if self._cancelled():
                        if not self._stop_reason:
                            self._stop_reason = "cancelled"
                        exhausted_or_failed = True
                        raise StopIteration
                    arr = np.asarray(chunk_wav, dtype=np.float32).reshape(-1)
                    if arr.size == 0:
                        continue
                    if self._audio_gain is not None:
                        arr = apply_stream_gain_and_soft_limit(arr, self._audio_gain)
                    if self._silence_guard is not None:
                        arr, guard_triggered = self._silence_guard.feed(arr)
                        if guard_triggered:
                            self._stop_reason = "trailing_silence"
                            exhausted_or_failed = True
                            if arr.size > 0:
                                pcm = float32_to_pcm16le(arr)
                                self._emitted_samples += len(pcm) // 2
                                return pcm
                            raise StopIteration
                    if arr.size > 0:
                        pcm = float32_to_pcm16le(arr)
                        self._emitted_samples += len(pcm) // 2
                        return pcm
            self._eof = True
            exhausted_or_failed = True
            raise StopIteration
        except StopIteration:
            exhausted_or_failed = True
            raise
        except Exception:
            self._stop_reason = "error"
            exhausted_or_failed = True
            raise
        finally:
            fin_gen = None
            fin_on_close = None
            do_finalize = False
            with self._close_lock:
                self._in_next = False
                if exhausted_or_failed or self._close_requested or self._cancelled():
                    if not self._stop_reason and not self._eof:
                        self._stop_reason = "cancelled"
                    self._close_requested = True
                    fin_gen, fin_on_close, do_finalize = self._claim_finalize_locked()
            if do_finalize:
                self._run_finalize(fin_gen, fin_on_close)

    def close(self) -> None:
        with self._close_lock:
            self._close_requested = True
            if self._finalized:
                return
            if not self._stop_reason and not self._eof:
                self._stop_reason = "cancelled"
            # If a worker thread is currently executing inside the GPU generator, defer generator close
            # and TTS lock release to its finally block so the lock is NEVER released while GPU runs.
            if self._in_next:
                return
            gen, on_close, do_finalize = self._claim_finalize_locked()
        if do_finalize:
            self._run_finalize(gen, on_close)

    def _claim_finalize_locked(self) -> tuple[Any, Callable[[], None] | None, bool]:
        if self._finalized:
            return None, None, False
        self._finalized = True
        gen = self._gen
        self._gen = None
        self._first_bytes = None
        on_close = self._on_close
        self._on_close = None
        return gen, on_close, True

    def _run_finalize(self, gen: Any, on_close: Callable[[], None] | None) -> None:
        try:
            if gen is not None and hasattr(gen, "close"):
                gen.close()
        except Exception as exc:
            LOGGER.warning("stream generator close raised error: %s", exc)
        finally:
            try:
                self._lock.release()
            finally:
                if on_close is not None:
                    on_close()
                self._emit_done_log()

    def _emit_done_log(self) -> None:
        meta = self._log_meta
        if meta is None:
            return
        self._log_meta = None
        audio_ms = int(round((self._emitted_samples / float(self._sample_rate)) * 1000.0))
        start_time = float(meta.get("start_time", time.perf_counter()))
        infer_ms = max(0, int(round((time.perf_counter() - start_time) * 1000.0)))
        ttfa_ms = int(meta.get("ttfa_ms", 0))
        max_new_tokens = int(meta.get("max_new_tokens", 0))
        stop_reason = self._stop_reason
        if not stop_reason:
            stop_reason = "max_tokens_suspected" if is_max_tokens_suspected(audio_ms, max_new_tokens) else "eos"
        log_tts_done(
            "tts_stream_done",
            model_type=str(meta.get("model_type", "base")),
            chars=int(meta.get("chars", 0)),
            max_new_tokens=max_new_tokens,
            audio_ms=audio_ms,
            ttfa_ms=ttfa_ms,
            infer_ms=infer_ms,
            stop_reason=stop_reason,
            device=str(meta.get("device", "unknown")),
        )

    def __del__(self) -> None:
        self.close()
