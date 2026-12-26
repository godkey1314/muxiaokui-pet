"""Lock-isolated Qwen3-TTS inference engine supporting batch, streaming, cooperative cancel, and warmup."""

from __future__ import annotations

import io
import time
from collections.abc import Callable, Iterator
from pathlib import Path
from typing import Any

import soundfile as sf
from fastapi import HTTPException

from .audio_dsp import float32_to_pcm16le, postprocess_tts_waveform
from .constants import (
    CUSTOM_VOICE_MODEL_TYPE,
    DEFAULT_STREAM_CHUNK_FRAMES,
    LOGGER,
    MAX_SYNTH_TEXT_CHARS,
    MAX_UPLOAD_WAV_BYTES,
)
from .security import PathSandbox
from .stream_iterator import LockedStreamIterator, open_fast_graph_stream, prefetch_first_stream_chunk
from .tts_config import (
    TTSModelMeta,
    classify_stop_reason,
    log_tts_done,
    log_tts_error,
    normalize_language_for_qwen,
    resolve_custom_voice_speaker,
    resolve_generation_plan,
    validate_tts_model_files,
)
from .tts_gate import TTSCancelGate
from .tts_loader import GPUProbe, prime_tts_model, run_eager_tts
from .tts_model_store import TTSModelStore


class TTSEngine:
    """Self-contained Qwen3-TTS engine composing TTSCancelGate and TTSModelStore."""

    def __init__(
        self,
        sandbox: PathSandbox,
        *,
        cache_dir: Path | None = None,
        tts_loader: Callable[[Path, bool], tuple[Any, bool, str]] | None = None,
        gpu_probe: GPUProbe | None = None,
        gate: TTSCancelGate | None = None,
    ) -> None:
        self._sandbox = sandbox
        self._gate = gate if gate is not None else TTSCancelGate()
        self._store = TTSModelStore(cache_dir=cache_dir, tts_loader=tts_loader, gpu_probe=gpu_probe)

    def status_snapshot(self) -> tuple[bool, str]:
        return self._store.status_snapshot()

    def interrupt(self) -> dict[str, Any]:
        return self._gate.interrupt()

    def _validate_inputs(
        self,
        model_dir: str,
        text: str,
        ref_audio_path: str,
    ) -> tuple[str, Path, Path | None, TTSModelMeta]:
        cleaned_text = text.strip()
        if not cleaned_text:
            raise HTTPException(status_code=400, detail="text must not be empty")
        if len(cleaned_text) > MAX_SYNTH_TEXT_CHARS:
            raise HTTPException(status_code=400, detail="text exceeds length limit")

        resolved_model = self._sandbox.assert_allowed(Path(model_dir), "modelDir")
        meta = self._store.get_model_meta(resolved_model)
        validate_tts_model_files(
            resolved_model,
            meta=meta,
            missing_detail="Qwen3-TTS model directory missing required files (model.safetensors / config.json)",
            missing_tok_detail="Qwen3-TTS model directory missing speech_tokenizer/model.safetensors",
        )
        if meta.model_type == CUSTOM_VOICE_MODEL_TYPE:
            return cleaned_text, resolved_model, None, meta

        raw_ref = (ref_audio_path or "").strip()
        if not raw_ref or raw_ref.lower().startswith(("http://", "https://")):
            raise HTTPException(status_code=400, detail="refAudioPath must be a local file path")
        resolved_ref = self._sandbox.assert_allowed(Path(raw_ref), "refAudioPath")
        if not resolved_ref.is_file():
            raise HTTPException(status_code=400, detail="reference audio file does not exist")
        if resolved_ref.stat().st_size > MAX_UPLOAD_WAV_BYTES:
            raise HTTPException(status_code=400, detail="reference audio file exceeds 16 MiB limit")
        return cleaned_text, resolved_model, resolved_ref, meta

    def _prepare_locked_model(
        self,
        resolved_model: Path,
        resolved_ref: Path | None,
        *,
        is_custom_voice: bool,
        ref_text: str,
        req_gen: int,
    ) -> tuple[Any, Any, str]:
        if self._gate.is_cancelled(req_gen):
            raise HTTPException(status_code=499, detail="tts interrupted")
        model = self._store.ensure_loaded_locked(resolved_model)
        prompt_items = None
        if not is_custom_voice:
            assert resolved_ref is not None
            prompt_items = self._store.get_or_build_clone_prompt_locked(resolved_ref, ref_text)
        if self._gate.is_cancelled(req_gen):
            raise HTTPException(status_code=499, detail="tts interrupted")
        return model, prompt_items, self._store.device_label

    def synthesize(
        self,
        model_dir: str,
        text: str,
        ref_audio_path: str = "",
        ref_text: str = "",
        language: str = "zh",
        speaker: str = "",
    ) -> tuple[bytes, int, int, int, str]:
        cleaned_text, resolved_model, resolved_ref, meta = self._validate_inputs(model_dir, text, ref_audio_path)
        qwen_lang = normalize_language_for_qwen(language)
        is_custom_voice, resolved_speaker, sampling, max_new_tokens = resolve_generation_plan(
            meta, cleaned_text, speaker
        )
        req_gen = self._gate.begin_op()
        lock_acquired = False
        text_chars = len(cleaned_text)
        t_infer_start: float | None = None
        infer_ms = 0
        device_label = self._store.device_label
        try:
            try:
                self._gate.acquire_priority()
                lock_acquired = True
                if self._gate.is_cancelled(req_gen):
                    raise HTTPException(status_code=499, detail="tts interrupted")
                import torch

                model, prompt_items, device_label = self._prepare_locked_model(
                    resolved_model,
                    resolved_ref,
                    is_custom_voice=is_custom_voice,
                    ref_text=ref_text,
                    req_gen=req_gen,
                )
                t_infer_start = time.perf_counter()
                with torch.inference_mode():
                    wavs, sr = run_eager_tts(
                        model,
                        is_fast_graph=self._store.is_fast_graph,
                        is_custom_voice=is_custom_voice,
                        cleaned_text=cleaned_text,
                        qwen_lang=qwen_lang,
                        resolved_speaker=resolved_speaker,
                        sampling=sampling,
                        max_new_tokens=max_new_tokens,
                        prompt_items=prompt_items,
                        ref_text=ref_text,
                    )
                if torch.cuda.is_available():
                    torch.cuda.synchronize()
                if self._gate.is_cancelled(req_gen):
                    raise HTTPException(status_code=499, detail="tts interrupted")
                infer_ms = int(round((time.perf_counter() - t_infer_start) * 1000.0))
                device_label = self._store.device_label
            finally:
                if lock_acquired:
                    self._gate.release()
                self._gate.end_op()

            wav, trailing_trimmed = postprocess_tts_waveform(wavs, int(sr), is_custom_voice=is_custom_voice)
            audio_duration_ms = int(round((len(wav) / float(sr)) * 1000.0))
            log_tts_done(
                "tts_synth_done",
                model_type=meta.model_type,
                chars=text_chars,
                max_new_tokens=max_new_tokens,
                audio_ms=audio_duration_ms,
                ttfa_ms=infer_ms,
                infer_ms=infer_ms,
                stop_reason=classify_stop_reason(audio_duration_ms, max_new_tokens, trailing_trimmed=trailing_trimmed),
                device=device_label,
            )
            out_buf = io.BytesIO()
            sf.write(out_buf, wav, int(sr), format="WAV", subtype="PCM_16")
            return out_buf.getvalue(), int(sr), audio_duration_ms, infer_ms, device_label
        except Exception as exc:
            loaded_now, current_dev = self._store.status_snapshot()
            log_tts_error(
                "tts_synth_done",
                exc,
                model_type=meta.model_type,
                chars=text_chars,
                max_new_tokens=max_new_tokens,
                t_infer_start=t_infer_start,
                fallback_infer_ms=infer_ms,
                device=current_dev if loaded_now else device_label,
            )
            raise

    def prepare_stream(
        self,
        model_dir: str,
        text: str,
        ref_audio_path: str = "",
        ref_text: str = "",
        language: str = "zh",
        chunk_size: int = DEFAULT_STREAM_CHUNK_FRAMES,
        speaker: str = "",
    ) -> tuple[int, str, Iterator[bytes], Callable[[], None] | None]:
        cleaned_text, resolved_model, resolved_ref, meta = self._validate_inputs(model_dir, text, ref_audio_path)
        qwen_lang = normalize_language_for_qwen(language)
        is_custom_voice, resolved_speaker, sampling, max_new_tokens = resolve_generation_plan(
            meta, cleaned_text, speaker
        )
        bounded_chunk = max(2, min(16, int(chunk_size)))

        # Hold the TTS lock across first-chunk prefetch and hand ownership to LockedStreamIterator
        # so X-Sample-Rate matches the decoded chunk and lock release is guaranteed on any disconnect or interrupt.
        req_gen = self._gate.begin_op()
        lock_acquired = False
        handed_off = False
        op_ended = False
        gen = None
        text_chars = len(cleaned_text)
        device_label = self._store.device_label
        t_infer_start: float | None = None
        try:
            self._gate.acquire_priority()
            lock_acquired = True
            if self._gate.is_cancelled(req_gen):
                raise HTTPException(status_code=499, detail="tts interrupted")
            import torch

            active_model, prompt_items, device_label = self._prepare_locked_model(
                resolved_model,
                resolved_ref,
                is_custom_voice=is_custom_voice,
                ref_text=ref_text,
                req_gen=req_gen,
            )
            t_infer_start = time.perf_counter()
            if self._store.is_fast_graph:
                gen = open_fast_graph_stream(
                    active_model,
                    is_custom_voice=is_custom_voice,
                    cleaned_text=cleaned_text,
                    qwen_lang=qwen_lang,
                    resolved_speaker=resolved_speaker,
                    sampling=sampling,
                    max_new_tokens=max_new_tokens,
                    chunk_size=bounded_chunk,
                    prompt_items=prompt_items,
                    ref_text=ref_text,
                )
                first_bytes, first_sr, stream_gain, silence_guard = prefetch_first_stream_chunk(
                    gen,
                    is_cancelled=lambda: self._gate.is_cancelled(req_gen),
                    is_custom_voice=is_custom_voice,
                )
                ttfa_ms = int(round((time.perf_counter() - t_infer_start) * 1000.0))
                self._store.mark_stream_primed()
                stream_iter = LockedStreamIterator(
                    self._gate.lock,
                    gen,
                    first_bytes,
                    is_cancelled=lambda: self._gate.is_cancelled(req_gen),
                    on_close=self._gate.end_op,
                    audio_gain=stream_gain,
                    silence_guard=silence_guard,
                    sample_rate=first_sr,
                    log_meta={
                        "model_type": meta.model_type,
                        "chars": text_chars,
                        "max_new_tokens": max_new_tokens,
                        "start_time": t_infer_start,
                        "ttfa_ms": ttfa_ms,
                        "device": device_label,
                    },
                )
                handed_off = True
                return first_sr, device_label, stream_iter, stream_iter.close

            with torch.inference_mode():
                wavs, sr = run_eager_tts(
                    active_model,
                    is_fast_graph=self._store.is_fast_graph,
                    is_custom_voice=is_custom_voice,
                    cleaned_text=cleaned_text,
                    qwen_lang=qwen_lang,
                    resolved_speaker=resolved_speaker,
                    sampling=sampling,
                    max_new_tokens=max_new_tokens,
                    prompt_items=prompt_items,
                    ref_text=ref_text,
                )
            if self._gate.is_cancelled(req_gen):
                raise HTTPException(status_code=499, detail="tts interrupted")
            infer_ms = int(round((time.perf_counter() - t_infer_start) * 1000.0))
            raw_wav, trailing_trimmed = postprocess_tts_waveform(wavs, int(sr), is_custom_voice=is_custom_voice)
            payload = float32_to_pcm16le(raw_wav) if raw_wav.size > 0 else b""
            if not payload:
                raise HTTPException(status_code=500, detail="TTS produced empty audio")
            audio_ms = int(round((raw_wav.size / float(int(sr))) * 1000.0))
            self._gate.release()
            lock_acquired = False
            op_ended = True
            self._gate.end_op()
            log_tts_done(
                "tts_stream_done",
                model_type=meta.model_type,
                chars=text_chars,
                max_new_tokens=max_new_tokens,
                audio_ms=audio_ms,
                ttfa_ms=infer_ms,
                infer_ms=infer_ms,
                stop_reason=classify_stop_reason(audio_ms, max_new_tokens, trailing_trimmed=trailing_trimmed),
                device=device_label,
            )
            return int(sr), device_label, iter([payload]), None
        except Exception as exc:
            if not handed_off:
                try:
                    if gen is not None and hasattr(gen, "close"):
                        gen.close()
                except Exception as close_exc:
                    LOGGER.warning("stream generator cleanup after prefetch error failed: %s", close_exc)
                finally:
                    if lock_acquired:
                        self._gate.release()
                    if not op_ended:
                        self._gate.end_op()
                loaded_now, current_dev = self._store.status_snapshot()
                log_tts_error(
                    "tts_stream_done",
                    exc,
                    model_type=meta.model_type,
                    chars=text_chars,
                    max_new_tokens=max_new_tokens,
                    t_infer_start=t_infer_start,
                    fallback_infer_ms=0,
                    device=current_dev if loaded_now else device_label,
                )
            raise

    def resolve_warmup_targets(
        self,
        tts_model_dir: str,
        ref_audio_path: str,
    ) -> tuple[Path | None, Path | None, TTSModelMeta | None]:
        """Synchronously validate warmup TTS paths against the sandbox before spawning background workers."""
        resolved_tts: Path | None = None
        tts_meta: TTSModelMeta | None = None
        is_custom_voice = False
        if tts_model_dir.strip():
            resolved_tts = self._sandbox.assert_allowed(Path(tts_model_dir.strip()), "ttsModelDir")
            tts_meta = self._store.get_model_meta(resolved_tts)
            is_custom_voice = tts_meta.model_type == CUSTOM_VOICE_MODEL_TYPE

        # Fine-tuned custom_voice models never consume refAudioPath; ignore any legacy value without rejecting warmup.
        resolved_ref: Path | None = None
        if not is_custom_voice and ref_audio_path.strip():
            raw_ref = ref_audio_path.strip()
            if raw_ref.lower().startswith(("http://", "https://")):
                raise HTTPException(status_code=400, detail="refAudioPath must be a local file path")
            resolved_ref = self._sandbox.assert_allowed(Path(raw_ref), "refAudioPath")
        return resolved_tts, resolved_ref, tts_meta

    def warmup(
        self,
        resolved_tts: Path,
        *,
        resolved_ref: Path | None = None,
        ref_text: str = "",
        tts_speaker: str = "",
        preloaded_meta: TTSModelMeta | None = None,
    ) -> tuple[dict[str, bool], str | None]:
        """Preload TTS weights, clone prompt, and optionally run the 4-token vocoder primer if no live waiter exists.

        Returns (warmed_progress, error_detail) so completed stages (e.g. model weights loaded into VRAM)
        are still reported accurately even if a subsequent stage (such as clone prompt extraction) fails.
        """
        warmed: dict[str, bool] = {}
        try:
            resolved_tts = self._sandbox.assert_allowed(resolved_tts, "ttsModelDir")
            meta = preloaded_meta if preloaded_meta is not None else self._store.get_model_meta(resolved_tts)
            validate_tts_model_files(
                resolved_tts,
                meta=meta,
                missing_detail="TTS model directory missing required files",
                missing_tok_detail="TTS model directory missing speech_tokenizer/model.safetensors",
            )
            is_custom_voice = meta.model_type == CUSTOM_VOICE_MODEL_TYPE
            if not is_custom_voice and resolved_ref is not None:
                resolved_ref = self._sandbox.assert_allowed(resolved_ref, "refAudioPath")
            resolved_speaker = (
                resolve_custom_voice_speaker(tts_speaker, meta.spk_ids, meta.default_speaker) if is_custom_voice else ""
            )

            prompt_items = None
            can_prime = False
            with self._gate.lock:
                model = self._store.ensure_loaded_locked(resolved_tts)
                warmed["tts"] = True
                if is_custom_voice:
                    if self._store.stream_primed:
                        warmed["customVoice"] = True
                    else:
                        warmed["customVoice"] = False
                        can_prime = (
                            self._store.is_fast_graph and hasattr(model, "generate_custom_voice_streaming")
                        ) or hasattr(model, "generate_custom_voice")
                elif resolved_ref is not None and resolved_ref.is_file():
                    prompt_items = self._store.get_or_build_clone_prompt_locked(resolved_ref, ref_text)
                    warmed["clonePrompt"] = True
                    can_prime = (
                        self._store.is_fast_graph
                        and not self._store.stream_primed
                        and hasattr(model, "generate_voice_clone_streaming")
                    )

            # Release the TTS lock before the optional primer so any live user
            # TTS request queued during cold load takes priority instead of waiting behind dummy audio.
            if can_prime and self._gate.pending_waiters() == 0:
                with self._gate.lock:
                    if (
                        self._store.model is model
                        and not self._store.stream_primed
                        and self._gate.pending_waiters() == 0
                    ):
                        primed = prime_tts_model(
                            model,
                            is_fast_graph=self._store.is_fast_graph,
                            is_custom_voice=is_custom_voice,
                            meta=meta,
                            resolved_speaker=resolved_speaker,
                            prompt_items=prompt_items,
                            ref_text=ref_text,
                        )
                        if primed:
                            self._store.mark_stream_primed()
                            if is_custom_voice:
                                warmed["customVoice"] = True
            return warmed, None
        except Exception as exc:
            return warmed, str(getattr(exc, "detail", exc))
