"""Lock-free facade composing isolated CPU (STT/Turn) and GPU (TTS) voice inference engines."""

from __future__ import annotations

import threading
import time
from collections.abc import Callable, Iterator
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from typing import Any

from .constants import DEFAULT_STREAM_CHUNK_FRAMES, SMART_TURN_DEFAULT_THRESHOLD
from .security import PathSandbox, assert_role_allows, normalize_role
from .stt_turn import STTEngine, TurnEngine
from .tts_engine import TTSEngine
from .tts_gate import TTSCancelGate
from .tts_loader import GPUProbe


class VoiceRuntime:
    """Role-gated coordinator holding zero locks of its own; delegates to self-contained sub-engines."""

    def __init__(
        self,
        allowed_roots: list[Path] | None = None,
        cache_dir: Path | None = None,
        *,
        role: str = "all",
        tts_loader: Callable[[Path, bool], tuple[Any, bool, str]] | None = None,
        stt_loader: Callable[[Path, str], Any] | None = None,
        turn_loader: Callable[[Path], Any] | None = None,
        tts_gate: TTSCancelGate | None = None,
    ) -> None:
        self.role: str = normalize_role(role)
        self.sandbox = PathSandbox(allowed_roots)
        self.gpu_probe = GPUProbe()
        self.stt = STTEngine(self.sandbox, stt_loader=stt_loader)
        self.turn = TurnEngine(self.sandbox, turn_loader=turn_loader)
        self.tts = TTSEngine(
            self.sandbox,
            cache_dir=cache_dir,
            tts_loader=tts_loader,
            gpu_probe=self.gpu_probe,
            gate=tts_gate,
        )

    def _tts_status_summary(self) -> tuple[bool, str]:
        loaded, device_label = self.tts.status_snapshot()
        if loaded:
            return True, device_label
        if self.role == "cpu":
            return False, ""
        return False, self.gpu_probe.backend

    def health(self) -> dict[str, Any]:
        # Keep /health fast and never trigger heavy torch/ROCm imports on readiness probes.
        tts_loaded, tts_device = self._tts_status_summary()
        return {
            "status": "ok",
            "role": self.role,
            "gpuProbed": self.gpu_probe.probed,
            "gpuAvailable": self.gpu_probe.available,
            "gpuName": self.gpu_probe.name,
            "sttLoaded": self.stt.is_loaded,
            "turnLoaded": self.turn.is_loaded,
            "ttsLoaded": tts_loaded,
            "ttsDevice": tts_device,
        }

    def interrupt_tts(self) -> dict[str, Any]:
        assert_role_allows(self.role, "tts")
        return self.tts.interrupt()

    def transcribe(self, model_dir: str, wav_bytes: bytes, language: str = "") -> dict[str, Any]:
        assert_role_allows(self.role, "cpu")
        return self.stt.transcribe(model_dir, wav_bytes, language)

    def analyze_turn(
        self,
        model_path: str,
        wav_bytes: bytes,
        threshold: float = SMART_TURN_DEFAULT_THRESHOLD,
    ) -> dict[str, Any]:
        assert_role_allows(self.role, "cpu")
        return self.turn.analyze_turn(model_path, wav_bytes, threshold)

    def synthesize(
        self,
        model_dir: str,
        text: str,
        ref_audio_path: str = "",
        ref_text: str = "",
        language: str = "zh",
        speaker: str = "",
    ) -> tuple[bytes, int, int, int, str]:
        assert_role_allows(self.role, "tts")
        return self.tts.synthesize(
            model_dir=model_dir,
            text=text,
            ref_audio_path=ref_audio_path,
            ref_text=ref_text,
            language=language,
            speaker=speaker,
        )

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
        assert_role_allows(self.role, "tts")
        return self.tts.prepare_stream(
            model_dir=model_dir,
            text=text,
            ref_audio_path=ref_audio_path,
            ref_text=ref_text,
            language=language,
            chunk_size=chunk_size,
            speaker=speaker,
        )

    def warmup(
        self,
        tts_model_dir: str = "",
        ref_audio_path: str = "",
        ref_text: str = "",
        stt_model_dir: str = "",
        stt_language: str = "",
        turn_model_path: str = "",
        tts_speaker: str = "",
    ) -> dict[str, Any]:
        """Preload local CPU (Smart Turn + SenseVoice) and GPU (Qwen3-TTS + clone/custom_voice) assets in parallel."""
        t_start = time.perf_counter()
        allow_gpu = self.role in ("all", "tts")
        allow_cpu = self.role in ("all", "cpu")

        resolved_tts: Path | None = None
        resolved_ref: Path | None = None
        tts_meta = None
        if allow_gpu:
            resolved_tts, resolved_ref, tts_meta = self.tts.resolve_warmup_targets(tts_model_dir, ref_audio_path)

        resolved_stt: Path | None = None
        if allow_cpu and stt_model_dir.strip():
            resolved_stt = self.sandbox.assert_allowed(Path(stt_model_dir.strip()), "sttModelDir")

        resolved_turn: Path | None = None
        if allow_cpu and turn_model_path.strip():
            resolved_turn = self.sandbox.assert_allowed(Path(turn_model_path.strip()), "turnModelPath")

        warmed: dict[str, bool] = {"tts": False, "clonePrompt": False, "stt": False, "turn": False}
        errors: dict[str, str] = {}
        res_lock = threading.Lock()

        def _warm_cpu() -> None:
            if resolved_turn is not None:
                try:
                    self.turn.warmup(resolved_turn)
                    with res_lock:
                        warmed["turn"] = True
                except Exception as exc:
                    with res_lock:
                        errors["turn"] = getattr(exc, "detail", str(exc))
            if resolved_stt is not None:
                try:
                    self.stt.warmup(resolved_stt, stt_language)
                    with res_lock:
                        warmed["stt"] = True
                except Exception as exc:
                    with res_lock:
                        errors["stt"] = getattr(exc, "detail", str(exc))

        def _warm_gpu() -> None:
            if resolved_tts is None:
                return
            tts_warmed, tts_err = self.tts.warmup(
                resolved_tts,
                resolved_ref=resolved_ref,
                ref_text=ref_text,
                tts_speaker=tts_speaker,
                preloaded_meta=tts_meta,
            )
            with res_lock:
                warmed.update(tts_warmed)
                if tts_err is not None:
                    errors["tts"] = tts_err

        has_cpu = resolved_turn is not None or resolved_stt is not None
        has_gpu = resolved_tts is not None
        if has_cpu and has_gpu:
            with ThreadPoolExecutor(max_workers=2) as pool:
                f_cpu = pool.submit(_warm_cpu)
                f_gpu = pool.submit(_warm_gpu)
                f_cpu.result()
                f_gpu.result()
        elif has_cpu:
            _warm_cpu()
        elif has_gpu:
            _warm_gpu()

        elapsed_ms = int(round((time.perf_counter() - t_start) * 1000.0))
        _tts_loaded, tts_device = self._tts_status_summary()
        return {
            "ok": len(errors) == 0,
            "elapsedMs": elapsed_ms,
            "warmed": warmed,
            "errors": errors,
            "ttsDevice": tts_device,
        }
