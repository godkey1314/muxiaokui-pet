"""Isolated CPU inference engines for SenseVoice STT and Smart Turn v3.2 endpointing."""

from __future__ import annotations

import math
import os
import threading
import time
from collections.abc import Callable
from pathlib import Path
from typing import Any

import numpy as np
from fastapi import HTTPException

from .audio_dsp import compute_whisper_log_mel, read_wav_mono_float32, resample_audio
from .constants import (
    LOGGER,
    SENSEVOICE_EVENT_MAP,
    SENSEVOICE_SAMPLE_RATE,
    SENSEVOICE_TAG_RE,
    SMART_TURN_DEFAULT_THRESHOLD,
    SMART_TURN_SAMPLE_RATE,
)
from .security import PathSandbox


def clean_sensevoice_meta(raw: str | None) -> str:
    val = (raw or "").strip()
    if val.startswith("<|") and val.endswith("|>"):
        val = val[2:-2]
    return val.strip()


def extract_sensevoice_events(raw_event: str | None, raw_text: str | None) -> list[str]:
    """Extract normalized non-default acoustic events (Laughter, Crying, Cough, etc.) from SenseVoice outputs."""
    candidates: list[str] = []
    cleaned_ev = clean_sensevoice_meta(raw_event)
    if cleaned_ev:
        candidates.append(cleaned_ev)
    if raw_text:
        for match in SENSEVOICE_TAG_RE.finditer(raw_text):
            tag = match.group(1).strip()
            if tag:
                candidates.append(tag)
    events: list[str] = []
    seen: set[str] = set()
    for raw_tag in candidates:
        mapped = SENSEVOICE_EVENT_MAP.get(raw_tag.lower())
        if mapped and mapped not in seen:
            seen.add(mapped)
            events.append(mapped)
    return events


def normalize_language_for_sensevoice(raw: str | None) -> str:
    val = (raw or "").strip().lower()
    if val in ("", "auto"):
        return ""
    if val.startswith("zh"):
        return "zh"
    if val.startswith("en"):
        return "en"
    if val.startswith("ja"):
        return "ja"
    if val.startswith("ko"):
        return "ko"
    if val in ("yue", "cantonese"):
        return "yue"
    return ""


class STTEngine:
    """Lock-isolated SenseVoice CPU recognizer."""

    def __init__(
        self,
        sandbox: PathSandbox,
        stt_loader: Callable[[Path, str], Any] | None = None,
    ) -> None:
        self._sandbox = sandbox
        self._stt_loader = stt_loader
        self._lock = threading.Lock()
        self._model_dir: str = ""
        self._language: str = ""
        self._recognizer: Any = None
        self._warmed_key: tuple[str, str] | None = None

    @property
    def is_loaded(self) -> bool:
        return self._recognizer is not None

    def _ensure_loaded_locked(self, resolved: Path, norm_lang: str) -> Any:
        model_path = resolved / "model.int8.onnx"
        tokens_path = resolved / "tokens.txt"
        if not model_path.is_file() or not tokens_path.is_file():
            raise HTTPException(
                status_code=400,
                detail="SenseVoice model directory missing model.int8.onnx or tokens.txt",
            )
        if (
            self._recognizer is None
            or self._model_dir != str(resolved)
            or self._language != norm_lang
        ):
            if self._stt_loader is not None:
                self._recognizer = self._stt_loader(resolved, norm_lang)
            else:
                import sherpa_onnx

                threads = max(1, min(4, os.cpu_count() or 2))
                self._recognizer = sherpa_onnx.OfflineRecognizer.from_sense_voice(
                    model=str(model_path),
                    tokens=str(tokens_path),
                    num_threads=threads,
                    use_itn=True,
                    provider="cpu",
                    language=norm_lang,
                    debug=False,
                )
            self._model_dir = str(resolved)
            self._language = norm_lang
            self._warmed_key = None
        return self._recognizer

    def transcribe(self, model_dir: str, wav_bytes: bytes, language: str = "") -> dict[str, Any]:
        resolved = self._sandbox.assert_allowed(Path(model_dir), "model_dir")
        model_path = resolved / "model.int8.onnx"
        tokens_path = resolved / "tokens.txt"
        if not model_path.is_file() or not tokens_path.is_file():
            raise HTTPException(
                status_code=400,
                detail="SenseVoice model directory missing model.int8.onnx or tokens.txt",
            )

        audio, sr = read_wav_mono_float32(wav_bytes)
        audio_duration_ms = int(round((len(audio) / float(sr)) * 1000.0))
        audio_16k = resample_audio(audio, sr, SENSEVOICE_SAMPLE_RATE)
        norm_lang = normalize_language_for_sensevoice(language)

        with self._lock:
            recognizer = self._ensure_loaded_locked(resolved, norm_lang)
            t0 = time.perf_counter()
            stream = recognizer.create_stream()
            stream.accept_waveform(SENSEVOICE_SAMPLE_RATE, audio_16k)
            recognizer.decode_streams([stream])
            infer_ms = int(round((time.perf_counter() - t0) * 1000.0))
            res = stream.result
            self._warmed_key = (str(resolved), norm_lang)

        raw_text = getattr(res, "text", "") or ""
        cleaned_text = SENSEVOICE_TAG_RE.sub("", raw_text).strip()
        detected_lang = clean_sensevoice_meta(getattr(res, "lang", ""))
        detected_emotion = clean_sensevoice_meta(getattr(res, "emotion", ""))
        detected_events = extract_sensevoice_events(getattr(res, "event", ""), raw_text)
        return {
            "text": cleaned_text,
            "language": detected_lang,
            "emotion": detected_emotion,
            "events": detected_events,
            "audioDurationMs": audio_duration_ms,
            "inferenceMs": infer_ms,
            "device": "cpu",
        }

    def warmup(self, resolved_dir: Path, language: str = "") -> None:
        resolved = self._sandbox.assert_allowed(resolved_dir, "sttModelDir")
        norm_lang = normalize_language_for_sensevoice(language)
        stt_key = (str(resolved), norm_lang)
        with self._lock:
            recognizer = self._ensure_loaded_locked(resolved, norm_lang)
            if self._warmed_key != stt_key:
                try:
                    stream = recognizer.create_stream()
                    dummy_wav = np.zeros(int(SENSEVOICE_SAMPLE_RATE * 0.4), dtype=np.float32)
                    stream.accept_waveform(SENSEVOICE_SAMPLE_RATE, dummy_wav)
                    recognizer.decode_streams([stream])
                except Exception as warm_exc:
                    LOGGER.warning("sensevoice warmup dummy inference skipped: %s", warm_exc)
                self._warmed_key = stt_key


class TurnEngine:
    """Lock-isolated Smart Turn v3.2 CPU ONNX endpoint detector."""

    def __init__(
        self,
        sandbox: PathSandbox,
        turn_loader: Callable[[Path], Any] | None = None,
    ) -> None:
        self._sandbox = sandbox
        self._turn_loader = turn_loader
        self._lock = threading.Lock()
        self._model_path: str = ""
        self._session: Any = None
        self._warmed_path: str = ""

    @property
    def is_loaded(self) -> bool:
        return self._session is not None

    def _ensure_loaded_locked(self, resolved: Path) -> Any:
        if not resolved.is_file():
            raise HTTPException(status_code=400, detail="Smart Turn ONNX model file does not exist")
        if self._session is None or self._model_path != str(resolved):
            if self._turn_loader is not None:
                self._session = self._turn_loader(resolved)
            else:
                import onnxruntime as ort

                opts = ort.SessionOptions()
                opts.graph_optimization_level = ort.GraphOptimizationLevel.ORT_ENABLE_ALL
                opts.intra_op_num_threads = max(1, min(2, os.cpu_count() or 1))
                opts.inter_op_num_threads = 1
                self._session = ort.InferenceSession(
                    str(resolved),
                    sess_options=opts,
                    providers=["CPUExecutionProvider"],
                )
            self._model_path = str(resolved)
            self._warmed_path = ""
        return self._session

    def analyze_turn(
        self,
        model_path: str,
        wav_bytes: bytes,
        threshold: float = SMART_TURN_DEFAULT_THRESHOLD,
    ) -> dict[str, Any]:
        if not math.isfinite(threshold) or threshold <= 0.0 or threshold >= 1.0:
            raise HTTPException(status_code=400, detail="threshold must be a finite number in (0, 1)")
        resolved = self._sandbox.assert_allowed(Path(model_path), "model_path")
        if not resolved.is_file():
            raise HTTPException(status_code=400, detail="Smart Turn ONNX model file does not exist")

        audio, sr = read_wav_mono_float32(wav_bytes)
        audio_duration_ms = int(round((len(audio) / float(sr)) * 1000.0))
        audio_16k = resample_audio(audio, sr, SMART_TURN_SAMPLE_RATE)
        features = compute_whisper_log_mel(audio_16k)[None, ...]

        with self._lock:
            session = self._ensure_loaded_locked(resolved)
            input_name = session.get_inputs()[0].name
            t0 = time.perf_counter()
            raw_out = session.run(None, {input_name: features})[0]
            infer_ms = int(round((time.perf_counter() - t0) * 1000.0))
            self._warmed_path = str(resolved)

        prob = float(np.asarray(raw_out, dtype=np.float32).reshape(-1)[0])
        if not math.isfinite(prob):
            prob = 1.0
        prob = max(0.0, min(1.0, prob))
        return {
            "complete": prob >= threshold,
            "probability": round(prob, 4),
            "threshold": threshold,
            "audioDurationMs": audio_duration_ms,
            "inferenceMs": infer_ms,
            "device": "cpu",
        }

    def warmup(self, resolved_path: Path) -> None:
        resolved = self._sandbox.assert_allowed(resolved_path, "turnModelPath")
        with self._lock:
            session = self._ensure_loaded_locked(resolved)
            if self._warmed_path != str(resolved):
                try:
                    inputs = session.get_inputs()
                    if inputs:
                        dummy_mel = np.zeros((1, 80, 800), dtype=np.float32)
                        session.run(None, {inputs[0].name: dummy_mel})
                except Exception as warm_exc:
                    LOGGER.warning("smart turn warmup dummy inference skipped: %s", warm_exc)
                self._warmed_path = str(resolved)
