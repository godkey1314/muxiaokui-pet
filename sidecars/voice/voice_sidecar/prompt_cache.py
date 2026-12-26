"""In-memory LRU and zero-pickle safetensors disk cache for Qwen3-TTS voice-clone prompts."""

from __future__ import annotations

import hashlib
import json
import os
import threading
from collections import OrderedDict
from pathlib import Path
from typing import Any

import numpy as np
from fastapi import HTTPException

from .audio_dsp import read_wav_mono_float32
from .constants import (
    LOGGER,
    MAX_DISK_PROMPT_CACHE_FILES,
    MAX_PROMPT_CACHE_SIZE,
    MAX_UPLOAD_WAV_BYTES,
    PROMPT_CACHE_SCHEMA,
)


def model_weights_fingerprint(model_dir_str: str) -> list[list[int]]:
    """Return [mtime_ns, size] fingerprints for core TTS weight files so same-path model updates invalidate cache."""
    if not model_dir_str:
        return []
    base = Path(model_dir_str)
    out: list[list[int]] = []
    for rel in (Path("model.safetensors"), Path("speech_tokenizer") / "model.safetensors"):
        candidate = base / rel
        try:
            st = candidate.stat()
            out.append([st.st_mtime_ns, st.st_size])
        except OSError:
            out.append([0, 0])
    return out


def compute_clone_prompt_cache_digest(
    model_dir: str,
    ref_audio_path: Path,
    ref_mtime_ns: int,
    ref_size: int,
    ref_text: str,
    dtype_tag: str,
) -> str:
    payload = json.dumps(
        [
            model_dir,
            model_weights_fingerprint(model_dir),
            str(ref_audio_path),
            ref_mtime_ns,
            ref_size,
            ref_text,
            dtype_tag,
        ],
        ensure_ascii=False,
    ).encode("utf-8")
    return hashlib.sha256(payload).hexdigest()[:32]


def _unlink_quietly(path: Path) -> None:
    try:
        path.unlink()
    except OSError:
        pass


def save_clone_prompt_disk_cache(cache_dir: Path, cache_digest: str, prompt_items: list[Any]) -> None:
    """Persist VoiceClonePromptItem tensors via zero-pickle safetensors with atomic replacement."""
    import torch
    from safetensors.torch import save_file

    if not prompt_items:
        return
    tensors: dict[str, torch.Tensor] = {}
    items_meta: list[dict[str, Any]] = []
    for idx, item in enumerate(prompt_items):
        spk = getattr(item, "ref_spk_embedding", None)
        if not torch.is_tensor(spk):
            return
        tensors[f"item_{idx}_spk"] = spk.detach().contiguous().cpu()
        code = getattr(item, "ref_code", None)
        has_code = code is not None
        if has_code:
            if not torch.is_tensor(code):
                return
            tensors[f"item_{idx}_code"] = code.detach().contiguous().cpu()
        items_meta.append(
            {
                "x_vector_only_mode": bool(getattr(item, "x_vector_only_mode", False)),
                "icl_mode": bool(getattr(item, "icl_mode", True)),
                "ref_text": getattr(item, "ref_text", None),
                "has_ref_code": has_code,
            }
        )

    cache_dir.mkdir(parents=True, exist_ok=True)
    target_path = cache_dir / f"prompt_{cache_digest}.safetensors"
    tmp_path = cache_dir / f"prompt_{cache_digest}.{os.getpid()}.{threading.get_ident()}.tmp"
    metadata = {
        "schema": PROMPT_CACHE_SCHEMA,
        "items": json.dumps(items_meta, ensure_ascii=False),
    }
    try:
        save_file(tensors, str(tmp_path), metadata=metadata)
        os.replace(tmp_path, target_path)
    finally:
        if tmp_path.exists():
            _unlink_quietly(tmp_path)

    try:
        entries = sorted(
            cache_dir.glob("prompt_*.safetensors"),
            key=lambda p: p.stat().st_mtime_ns,
            reverse=True,
        )
        for stale in entries[MAX_DISK_PROMPT_CACHE_FILES:]:
            _unlink_quietly(stale)
    except OSError:
        pass


def load_clone_prompt_disk_cache(cache_dir: Path, cache_digest: str, target_device: Any) -> list[Any] | None:
    """Load cached VoiceClonePromptItem list from zero-pickle safetensors without holding Windows mmap locks."""
    target_path = cache_dir / f"prompt_{cache_digest}.safetensors"
    if not target_path.is_file():
        return None
    try:
        if target_path.stat().st_size > MAX_UPLOAD_WAV_BYTES:
            _unlink_quietly(target_path)
            return None
        raw = target_path.read_bytes()
        if len(raw) < 8 or len(raw) > MAX_UPLOAD_WAV_BYTES:
            _unlink_quietly(target_path)
            return None
        header_len = int.from_bytes(raw[:8], byteorder="little", signed=False)
        if header_len <= 0 or 8 + header_len > len(raw):
            _unlink_quietly(target_path)
            return None
        header = json.loads(raw[8 : 8 + header_len].decode("utf-8"))
        if not isinstance(header, dict):
            _unlink_quietly(target_path)
            return None
        meta = header.get("__metadata__")
        if not isinstance(meta, dict) or meta.get("schema") != PROMPT_CACHE_SCHEMA:
            _unlink_quietly(target_path)
            return None
        raw_items = json.loads(meta.get("items", "[]"))
        if not isinstance(raw_items, list) or not raw_items:
            _unlink_quietly(target_path)
            return None

        from qwen_tts.inference.qwen3_tts_model import VoiceClonePromptItem
        from safetensors.torch import load as safetensors_load

        tensors = safetensors_load(raw)
        items: list[Any] = []
        for idx, entry in enumerate(raw_items):
            if not isinstance(entry, dict):
                _unlink_quietly(target_path)
                return None
            spk_tensor = tensors.get(f"item_{idx}_spk")
            if spk_tensor is None:
                _unlink_quietly(target_path)
                return None
            if target_device is not None:
                spk_tensor = spk_tensor.to(target_device)
            code_tensor = None
            if entry.get("has_ref_code"):
                code_tensor = tensors.get(f"item_{idx}_code")
                if code_tensor is None:
                    _unlink_quietly(target_path)
                    return None
                if target_device is not None:
                    code_tensor = code_tensor.to(target_device)
            ref_text = entry.get("ref_text")
            if ref_text is not None and not isinstance(ref_text, str):
                _unlink_quietly(target_path)
                return None
            items.append(
                VoiceClonePromptItem(
                    ref_code=code_tensor,
                    ref_spk_embedding=spk_tensor,
                    x_vector_only_mode=bool(entry.get("x_vector_only_mode", False)),
                    icl_mode=bool(entry.get("icl_mode", True)),
                    ref_text=ref_text,
                )
            )
        return items
    except Exception as exc:
        LOGGER.warning("voice clone prompt disk cache unreadable (%s), recomputing: %s", target_path.name, exc)
        _unlink_quietly(target_path)
        return None


class VoiceClonePromptCache:
    """Two-tier (in-memory LRU + zero-pickle safetensors disk) cache for reference-audio clone prompts.

    Not internally synchronized: callers must hold the owning TTS lock across get_or_build/clear.
    """

    def __init__(
        self,
        cache_dir: Path | None = None,
        max_entries: int = MAX_PROMPT_CACHE_SIZE,
    ) -> None:
        self._cache_dir: Path | None = cache_dir.resolve() if cache_dir is not None else None
        self._max_entries = max(1, int(max_entries))
        self._entries: OrderedDict[tuple[str, int, int, str], Any] = OrderedDict()

    def clear(self) -> None:
        self._entries.clear()

    def _put_memory(self, key: tuple[str, int, int, str], items: Any) -> None:
        self._entries[key] = items
        self._entries.move_to_end(key)
        while len(self._entries) > self._max_entries:
            self._entries.popitem(last=False)

    def get_or_build(
        self,
        model: Any,
        model_dir: str,
        *,
        is_fast_graph: bool,
        ref_audio_path: Path,
        ref_text: str,
    ) -> Any:
        stat = ref_audio_path.stat()
        if stat.st_size <= 0 or stat.st_size > MAX_UPLOAD_WAV_BYTES:
            raise HTTPException(status_code=400, detail="reference audio file is empty or exceeds 16 MiB limit")
        cache_key = (str(ref_audio_path), stat.st_mtime_ns, stat.st_size, ref_text)
        cached = self._entries.get(cache_key)
        if cached is not None:
            self._entries.move_to_end(cache_key)
            return cached

        base_model = model.model if is_fast_graph else model
        target_device = getattr(base_model, "device", None)
        dtype_obj = getattr(model, "dtype", None)
        if dtype_obj is None:
            dtype_obj = getattr(getattr(base_model, "model", None), "dtype", None)
        dtype_tag = str(dtype_obj) if dtype_obj is not None else "unknown"

        disk_digest = ""
        if self._cache_dir is not None:
            disk_digest = compute_clone_prompt_cache_digest(
                model_dir,
                ref_audio_path,
                stat.st_mtime_ns,
                stat.st_size,
                ref_text,
                dtype_tag,
            )
            disk_items = load_clone_prompt_disk_cache(self._cache_dir, disk_digest, target_device)
            if disk_items is not None:
                self._put_memory(cache_key, disk_items)
                return disk_items

        raw_ref = ref_audio_path.read_bytes()
        ref_wav, ref_sr = read_wav_mono_float32(raw_ref)
        use_xvec_only = not bool(ref_text.strip())
        if not use_xvec_only:
            # Append 0.5s trailing silence so the final reference phoneme does not bleed into generated onset.
            silence = np.zeros(int(0.5 * ref_sr), dtype=np.float32)
            ref_wav = np.concatenate([ref_wav, silence])
        prompt_items = base_model.create_voice_clone_prompt(
            ref_audio=(ref_wav, ref_sr),
            ref_text=None if use_xvec_only else ref_text.strip(),
            x_vector_only_mode=use_xvec_only,
        )
        if self._cache_dir is not None and disk_digest and isinstance(prompt_items, list):
            try:
                save_clone_prompt_disk_cache(self._cache_dir, disk_digest, prompt_items)
            except Exception as exc:
                LOGGER.warning("failed to write voice clone prompt disk cache: %s", exc)
        self._put_memory(cache_key, prompt_items)
        return prompt_items
