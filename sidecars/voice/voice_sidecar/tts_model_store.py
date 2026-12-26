"""Stateful holder for loaded Qwen3-TTS weights, VRAM eviction, model metadata cache, and clone prompt cache."""

from __future__ import annotations

import gc
import threading
from collections.abc import Callable
from pathlib import Path
from typing import Any

from .constants import CUSTOM_VOICE_MODEL_TYPE
from .prompt_cache import VoiceClonePromptCache
from .tts_config import TTSModelMeta, ensure_talker_spk_is_dialect, inspect_tts_model_config
from .tts_loader import GPUProbe, load_tts_model


class TTSModelStore:
    """Owns loaded TTS model instance, hot-path config metadata cache, VRAM eviction, and prompt cache."""

    def __init__(
        self,
        *,
        cache_dir: Path | None = None,
        tts_loader: Callable[[Path, bool], tuple[Any, bool, str]] | None = None,
        gpu_probe: GPUProbe | None = None,
    ) -> None:
        self._tts_loader = tts_loader
        self._gpu_probe = gpu_probe if gpu_probe is not None else GPUProbe()
        self._prompt_cache = VoiceClonePromptCache(cache_dir=cache_dir)
        self._meta_lock = threading.Lock()

        self._model_dir: str = ""
        self._model: Any = None
        self._meta: TTSModelMeta | None = None
        self._is_fast_graph: bool = False
        self._stream_primed: bool = False
        self._device_label: str = "cpu"

    @property
    def is_loaded(self) -> bool:
        return self._model is not None

    @property
    def model(self) -> Any:
        return self._model

    @property
    def is_fast_graph(self) -> bool:
        return self._is_fast_graph

    @property
    def stream_primed(self) -> bool:
        return self._stream_primed

    @property
    def device_label(self) -> str:
        with self._meta_lock:
            return self._device_label

    def status_snapshot(self) -> tuple[bool, str]:
        """Atomically read (is_loaded, device_label) under the short leaf lock for /health."""
        with self._meta_lock:
            return self._model is not None, self._device_label

    def mark_stream_primed(self) -> None:
        self._stream_primed = True

    def get_model_meta(self, model_dir: Path) -> TTSModelMeta:
        target = str(model_dir)
        with self._meta_lock:
            if self._model is not None and self._model_dir == target and self._meta is not None:
                return self._meta
        return inspect_tts_model_config(model_dir)

    def ensure_loaded_locked(self, model_dir: Path) -> Any:
        if self._model is not None and self._model_dir == str(model_dir):
            return self._model

        # Release previous TTS weights from VRAM before loading a different model directory.
        if self._model is not None:
            with self._meta_lock:
                self._model = None
                self._meta = None
                self._model_dir = ""
                self._device_label = "cpu"
            self._is_fast_graph = False
            self._stream_primed = False
            self._prompt_cache.clear()
            gc.collect()
            if self._tts_loader is None:
                import torch

                if torch.cuda.is_available():
                    torch.cuda.empty_cache()

        resolved_meta = inspect_tts_model_config(model_dir)
        is_custom_voice = resolved_meta.model_type == CUSTOM_VOICE_MODEL_TYPE

        if self._tts_loader is not None:
            model, is_fast_graph, device_label = self._tts_loader(model_dir, is_custom_voice)
        else:
            model, is_fast_graph, device_label = load_tts_model(model_dir, is_custom_voice, self._gpu_probe)

        if is_custom_voice:
            ensure_talker_spk_is_dialect(model, is_fast_graph, resolved_meta.spk_ids)

        self._is_fast_graph = is_fast_graph
        self._stream_primed = False
        self._prompt_cache.clear()
        with self._meta_lock:
            self._device_label = device_label
            self._meta = resolved_meta
            self._model_dir = str(model_dir)
            self._model = model
        return self._model

    def get_or_build_clone_prompt_locked(self, ref_audio_path: Path, ref_text: str) -> Any:
        return self._prompt_cache.get_or_build(
            self._model,
            self._model_dir,
            is_fast_graph=self._is_fast_graph,
            ref_audio_path=ref_audio_path,
            ref_text=ref_text,
        )
