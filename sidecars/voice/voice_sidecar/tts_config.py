"""Pure Qwen3-TTS model metadata inspection, speaker/sampling resolution, and telemetry logging."""

from __future__ import annotations

import json
import math
import time
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any

from fastapi import HTTPException

from .constants import (
    CUSTOM_VOICE_DEFAULT_REPETITION_PENALTY,
    CUSTOM_VOICE_DEFAULT_TEMPERATURE,
    CUSTOM_VOICE_DEFAULT_TOP_K,
    CUSTOM_VOICE_DEFAULT_TOP_P,
    CUSTOM_VOICE_MAX_NEW_TOKENS,
    CUSTOM_VOICE_MIN_NEW_TOKENS,
    CUSTOM_VOICE_MODEL_TYPE,
    LOGGER,
)


@dataclass(frozen=True)
class TTSModelMeta:
    model_type: str = "base"
    spk_ids: dict[str, int] = field(default_factory=dict)
    default_speaker: str = ""
    speaker_sampling: dict[str, dict[str, Any]] = field(default_factory=dict)


def _parse_sampling_entry(raw: Any) -> dict[str, Any]:
    if not isinstance(raw, dict):
        return {}
    out: dict[str, Any] = {}
    temp = raw.get("temperature")
    if isinstance(temp, (int, float)) and not isinstance(temp, bool) and math.isfinite(float(temp)) and float(temp) > 0:
        out["temperature"] = float(temp)
    top_p = raw.get("topP")
    if top_p is None:
        top_p = raw.get("top_p")
    if (
        isinstance(top_p, (int, float))
        and not isinstance(top_p, bool)
        and math.isfinite(float(top_p))
        and 0.0 < float(top_p) <= 1.0
    ):
        out["top_p"] = float(top_p)
    top_k = raw.get("topK")
    if top_k is None:
        top_k = raw.get("top_k")
    if isinstance(top_k, int) and not isinstance(top_k, bool) and top_k > 0:
        out["top_k"] = int(top_k)
    rep = raw.get("repetitionPenalty")
    if rep is None:
        rep = raw.get("repetition_penalty")
    if isinstance(rep, (int, float)) and not isinstance(rep, bool) and math.isfinite(float(rep)) and float(rep) > 0:
        out["repetition_penalty"] = float(rep)
    return out


def inspect_tts_model_config(model_dir: Path) -> TTSModelMeta:
    """Read tts_model_type / talker_config.spk_id from config.json and optional sampling config from model-meta.json."""
    cfg_path = model_dir / "config.json"
    if not cfg_path.is_file():
        return TTSModelMeta()
    try:
        raw = json.loads(cfg_path.read_text(encoding="utf-8"))
    except Exception:
        return TTSModelMeta()
    if not isinstance(raw, dict):
        return TTSModelMeta()
    raw_type = raw.get("tts_model_type")
    model_type = raw_type.strip().lower() if isinstance(raw_type, str) and raw_type.strip() else "base"
    spk_ids: dict[str, int] = {}
    talker_cfg = raw.get("talker_config")
    if isinstance(talker_cfg, dict):
        raw_spk = talker_cfg.get("spk_id")
        if isinstance(raw_spk, dict):
            for key, val in raw_spk.items():
                if isinstance(key, str) and key.strip() and isinstance(val, int) and not isinstance(val, bool):
                    spk_ids[key.strip()] = val

    default_speaker = ""
    speaker_sampling: dict[str, dict[str, Any]] = {}
    meta_path = model_dir / "model-meta.json"
    if meta_path.is_file():
        try:
            meta_raw = json.loads(meta_path.read_text(encoding="utf-8"))
        except Exception:
            meta_raw = None
        if isinstance(meta_raw, dict):
            raw_default = meta_raw.get("defaultSpeaker")
            if isinstance(raw_default, str) and raw_default.strip():
                default_speaker = raw_default.strip()
            raw_sampling = meta_raw.get("speakerSampling")
            if isinstance(raw_sampling, dict):
                for spk_name, entry in raw_sampling.items():
                    if isinstance(spk_name, str) and spk_name.strip():
                        parsed_entry = _parse_sampling_entry(entry)
                        if parsed_entry:
                            speaker_sampling[spk_name.strip()] = parsed_entry

    return TTSModelMeta(
        model_type=model_type,
        spk_ids=spk_ids,
        default_speaker=default_speaker,
        speaker_sampling=speaker_sampling,
    )


def _match_speaker_key(candidate: str, spk_ids: dict[str, int]) -> str:
    trimmed = (candidate or "").strip()
    if not trimmed or not spk_ids:
        return ""
    if trimmed in spk_ids:
        return trimmed
    lowered = trimmed.lower()
    for key in spk_ids:
        if key.lower() == lowered:
            return key
    return ""


def resolve_custom_voice_speaker(
    requested: str,
    spk_ids: dict[str, int],
    default_speaker: str = "",
) -> str:
    if not spk_ids:
        return ""
    matched_req = _match_speaker_key(requested, spk_ids)
    if matched_req:
        return matched_req
    matched_default = _match_speaker_key(default_speaker, spk_ids)
    if matched_default:
        return matched_default
    return sorted(spk_ids.keys())[0]


def custom_voice_sampling_params(
    speaker: str,
    speaker_sampling: dict[str, dict[str, Any]] | None = None,
) -> dict[str, Any]:
    params: dict[str, Any] = {
        "temperature": CUSTOM_VOICE_DEFAULT_TEMPERATURE,
        "top_p": CUSTOM_VOICE_DEFAULT_TOP_P,
        "top_k": CUSTOM_VOICE_DEFAULT_TOP_K,
        "repetition_penalty": CUSTOM_VOICE_DEFAULT_REPETITION_PENALTY,
    }
    if not speaker_sampling:
        return params
    entry = speaker_sampling.get(speaker)
    if entry is None:
        spk_lower = speaker.lower()
        for key, val in speaker_sampling.items():
            if key.lower() == spk_lower:
                entry = val
                break
    if isinstance(entry, dict):
        for k in ("temperature", "top_p", "top_k", "repetition_penalty"):
            if k in entry:
                params[k] = entry[k]
    return params


def custom_voice_max_new_tokens(cleaned_text: str) -> int:
    # Generous safety ceiling (~3x normal speech rate) prevents truncating normal sentences
    # while TrailingSilenceGuard handles early stop if EOS is missed.
    return min(
        CUSTOM_VOICE_MAX_NEW_TOKENS,
        max(CUSTOM_VOICE_MIN_NEW_TOKENS, int(len(cleaned_text) * 8.0) + 64),
    )


def normalize_language_for_qwen(raw: str | None) -> str:
    val = (raw or "").strip().lower()
    mapping = {
        "": "Chinese",
        "auto": "Auto",
        "zh": "Chinese",
        "zh-cn": "Chinese",
        "zh-tw": "Chinese",
        "chinese": "Chinese",
        "en": "English",
        "en-us": "English",
        "english": "English",
        "ja": "Japanese",
        "japanese": "Japanese",
        "ko": "Korean",
        "korean": "Korean",
    }
    return mapping.get(val, "Auto")


def ensure_talker_spk_is_dialect(model: Any, is_fast_graph: bool, spk_ids: dict[str, int]) -> None:
    """Populate missing talker_config.spk_is_dialect entries so upstream direct indexing never raises KeyError."""
    wrapper = getattr(model, "model", None) if is_fast_graph else model
    inner = getattr(wrapper, "model", None)
    cfg = getattr(inner, "config", None)
    talker_cfg = getattr(cfg, "talker_config", None)
    if talker_cfg is None:
        return
    dialect_map = getattr(talker_cfg, "spk_is_dialect", None)
    if not isinstance(dialect_map, dict):
        dialect_map = {}
        talker_cfg.spk_is_dialect = dialect_map
    keys: set[str] = {k.lower() for k in spk_ids}
    raw_spk = getattr(talker_cfg, "spk_id", None)
    if isinstance(raw_spk, dict):
        for k in raw_spk:
            if isinstance(k, str) and k.strip():
                keys.add(k.strip().lower())
    for key in keys:
        if key not in dialect_map:
            dialect_map[key] = False


def is_max_tokens_suspected(audio_ms: int, max_new_tokens: int) -> bool:
    if max_new_tokens < 100 or audio_ms <= 0:
        return False
    budget_ms = (max_new_tokens / 12.0) * 1000.0
    return float(audio_ms) >= budget_ms * 0.94


def resolve_generation_plan(
    meta: TTSModelMeta,
    cleaned_text: str,
    speaker: str,
) -> tuple[bool, str, dict[str, Any], int]:
    """Resolve (is_custom_voice, resolved_speaker, sampling_params, max_new_tokens) from model metadata."""
    is_custom_voice = meta.model_type == CUSTOM_VOICE_MODEL_TYPE
    if is_custom_voice:
        resolved_speaker = resolve_custom_voice_speaker(speaker, meta.spk_ids, meta.default_speaker)
        sampling = custom_voice_sampling_params(resolved_speaker, meta.speaker_sampling)
        max_new_tokens = custom_voice_max_new_tokens(cleaned_text)
        return True, resolved_speaker, sampling, max_new_tokens
    return False, "", {}, min(1024, max(128, len(cleaned_text) * 14))


def classify_stop_reason(audio_ms: int, max_new_tokens: int, *, trailing_trimmed: bool) -> str:
    if trailing_trimmed:
        return "trailing_silence"
    if is_max_tokens_suspected(audio_ms, max_new_tokens):
        return "max_tokens_suspected"
    return "eos"


def log_tts_done(
    event: str,
    *,
    model_type: str,
    chars: int,
    max_new_tokens: int,
    audio_ms: int,
    ttfa_ms: int,
    infer_ms: int,
    stop_reason: str,
    device: str,
) -> None:
    log_fn = LOGGER.warning if stop_reason in ("trailing_silence", "max_tokens_suspected", "error") else LOGGER.info
    log_fn(
        "event=%s modelType=%s chars=%d maxNewTokens=%d audioMs=%d ttfaMs=%d inferMs=%d stopReason=%s device=%s",
        event,
        model_type,
        chars,
        max_new_tokens,
        audio_ms,
        ttfa_ms,
        infer_ms,
        stop_reason,
        device,
    )


def validate_tts_model_files(
    resolved_model: Path,
    *,
    meta: TTSModelMeta,
    missing_detail: str,
    missing_tok_detail: str,
) -> None:
    if not (resolved_model / "model.safetensors").is_file() or not (resolved_model / "config.json").is_file():
        raise HTTPException(status_code=400, detail=missing_detail)
    if not (resolved_model / "speech_tokenizer" / "model.safetensors").is_file():
        raise HTTPException(status_code=400, detail=missing_tok_detail)
    if meta.model_type == CUSTOM_VOICE_MODEL_TYPE and not meta.spk_ids:
        raise HTTPException(
            status_code=400,
            detail="custom_voice model config.json declares no speakers in talker_config.spk_id",
        )


def log_tts_error(
    event: str,
    exc: Exception,
    *,
    model_type: str,
    chars: int,
    max_new_tokens: int,
    t_infer_start: float | None,
    fallback_infer_ms: int,
    device: str,
) -> None:
    err_infer_ms = (
        int(round((time.perf_counter() - t_infer_start) * 1000.0))
        if t_infer_start is not None
        else fallback_infer_ms
    )
    stop_reason = "cancelled" if isinstance(exc, HTTPException) and exc.status_code == 499 else "error"
    log_tts_done(
        event,
        model_type=model_type,
        chars=chars,
        max_new_tokens=max_new_tokens,
        audio_ms=0,
        ttfa_ms=0,
        infer_ms=err_infer_ms,
        stop_reason=stop_reason,
        device=device,
    )
