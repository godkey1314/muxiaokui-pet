"""GPU capability probe, Qwen3-TTS model weight loading, HIP/CUDA graph capture, and warmup priming."""

from __future__ import annotations

import gc
import os
import threading
from pathlib import Path
from typing import Any

from .constants import (
    CUSTOM_VOICE_PREDICTOR_TEMPERATURE,
    CUSTOM_VOICE_PREDICTOR_TOP_K,
    CUSTOM_VOICE_PREDICTOR_TOP_P,
    FAST_GRAPH_MAX_SEQ_LEN,
    FAST_GRAPH_PREDICTOR_TEMPERATURE,
    FAST_GRAPH_PREDICTOR_TOP_K,
    FAST_GRAPH_PREDICTOR_TOP_P,
    LOGGER,
    TTS_REPETITION_PENALTY,
    TTS_TEMPERATURE,
    TTS_TOP_K,
    TTS_TOP_P,
)
from .tts_config import TTSModelMeta, custom_voice_sampling_params

# Windows AMD ROCm (gfx1201): hipBLASLt falls back slowly on batch-1 TTS decode GEMMs.
os.environ.setdefault("TORCH_BLAS_PREFER_HIPBLASLT", "0")


class GPUProbe:
    """Thread-safe one-shot GPU accelerator probe that never triggers torch imports until first probe."""

    def __init__(self) -> None:
        self._lock = threading.Lock()
        self._probed = False
        self._available = False
        self._name = ""
        self._backend = "cpu"

    @property
    def probed(self) -> bool:
        return self._probed

    @property
    def available(self) -> bool:
        return self._available

    @property
    def name(self) -> str:
        return self._name

    @property
    def backend(self) -> str:
        return self._backend

    def probe_once(self) -> tuple[bool, str, str]:
        if self._probed:
            return self._available, self._name, self._backend
        with self._lock:
            if self._probed:
                return self._available, self._name, self._backend
            gpu_ok = False
            gpu_name = ""
            backend = "cpu"
            try:
                import torch

                if torch.cuda.is_available():
                    gpu_ok = True
                    gpu_name = torch.cuda.get_device_name(0)
                    backend = "rocm" if getattr(torch.version, "hip", None) else "cuda"
            except Exception:
                gpu_ok = False
                gpu_name = ""
                backend = "cpu"
            self._available = gpu_ok
            self._name = gpu_name
            self._backend = backend
            self._probed = True
            return self._available, self._name, self._backend


def load_qwen_tts_to_device(
    model_dir: Path,
    device: str,
    dtype: Any,
    attn_implementation: str,
) -> Any:
    """Load Qwen3-TTS weights on host RAM first, then bulk-transfer to target device.

    On Windows ROCm, HuggingFace device_map='cuda:0' copies speech_tokenizer's 496 tensors
    synchronously one-by-one (~15s). Loading with device_map=None and moving both the main
    model and its non-submodule speech_tokenizer in bulk cuts load time to ~6s.
    """
    import torch
    from qwen_tts import Qwen3TTSModel

    base_model = Qwen3TTSModel.from_pretrained(
        str(model_dir),
        device_map=None,
        dtype=dtype,
        attn_implementation=attn_implementation,
    )
    target = torch.device(device)
    base_model.model.to(target)
    base_model.device = target
    speech_tokenizer = getattr(base_model.model, "speech_tokenizer", None)
    if speech_tokenizer is not None:
        st_model = getattr(speech_tokenizer, "model", None)
        if st_model is not None:
            st_model.to(target)
        speech_tokenizer.device = target
    return base_model


def build_fast_graph_tts(
    model_dir: Path,
    device: str,
    dtype: Any,
    attn_implementation: str = "sdpa",
    max_seq_len: int = FAST_GRAPH_MAX_SEQ_LEN,
    is_custom_voice: bool = False,
) -> Any:
    """Construct FasterQwen3TTS from bulk-loaded weights and capture CUDA/HIP graphs with 1 warmup pass."""
    from faster_qwen3_tts import FasterQwen3TTS
    from faster_qwen3_tts.predictor_graph import PredictorGraph
    from faster_qwen3_tts.talker_graph import TalkerGraph

    base_model = load_qwen_tts_to_device(
        model_dir,
        device=device,
        dtype=dtype,
        attn_implementation=attn_implementation,
    )
    talker = base_model.model.talker
    talker_config = base_model.model.config.talker_config
    predictor = talker.code_predictor
    pred_config = predictor.model.config
    talker_hidden = talker_config.hidden_size

    # PredictorGraph bakes sampling parameters into the captured CUDA/HIP graph,
    # so custom_voice tuning must be applied before capture() without altering base defaults.
    pred_top_k = CUSTOM_VOICE_PREDICTOR_TOP_K if is_custom_voice else FAST_GRAPH_PREDICTOR_TOP_K
    pred_top_p = CUSTOM_VOICE_PREDICTOR_TOP_P if is_custom_voice else FAST_GRAPH_PREDICTOR_TOP_P
    pred_temp = CUSTOM_VOICE_PREDICTOR_TEMPERATURE if is_custom_voice else FAST_GRAPH_PREDICTOR_TEMPERATURE

    predictor_graph = PredictorGraph(
        predictor,
        pred_config,
        talker_hidden,
        device=device,
        dtype=dtype,
        do_sample=True,
        top_k=pred_top_k,
        top_p=pred_top_p,
        temperature=pred_temp,
    )
    talker_graph = TalkerGraph(
        talker.model,
        talker_config,
        device=device,
        dtype=dtype,
        max_seq_len=max_seq_len,
    )
    fast_model = FasterQwen3TTS(
        base_model=base_model,
        predictor_graph=predictor_graph,
        talker_graph=talker_graph,
        device=device,
        dtype=dtype,
        max_seq_len=max_seq_len,
    )
    if not hasattr(fast_model, "_warmed_up"):
        raise RuntimeError("FasterQwen3TTS incompatible version: missing _warmed_up attribute")
    fast_model.predictor_graph.capture(num_warmup=1)
    fast_model.talker_graph.capture(prefill_len=128, num_warmup=1)
    fast_model._warmed_up = True
    return fast_model


def load_tts_model(
    model_dir: Path,
    is_custom_voice: bool,
    gpu_probe: GPUProbe,
) -> tuple[Any, bool, str]:
    """Load Qwen3-TTS with tiered fallback: CUDA/HIP graph -> eager GPU (sdpa/eager) -> CPU float32."""
    import torch

    gpu_ok, gpu_name, gpu_backend = gpu_probe.probe_once()
    is_hip = gpu_backend == "rocm"
    accel_prefix = gpu_backend if gpu_ok else "cpu"

    if gpu_ok:
        # Disable MIOpen/cuDNN exhaustive Conv1d auto-tuning on variable-length 12Hz vocoder inputs;
        # on AMD Windows ROCm (gfx1201) this cuts speech_tokenizer.decode from ~50s to <0.1s per sentence.
        if is_hip:
            torch.backends.cudnn.enabled = False

        fast_model = None
        fast_err: str | None = None
        try:
            fast_model = build_fast_graph_tts(
                model_dir,
                device="cuda:0",
                dtype=torch.bfloat16,
                attn_implementation="sdpa",
                max_seq_len=FAST_GRAPH_MAX_SEQ_LEN,
                is_custom_voice=is_custom_voice,
            )
            device_label = f"{accel_prefix}-graph ({gpu_name})" if gpu_name else f"{accel_prefix}-graph"
            return fast_model, True, device_label
        except Exception as exc:
            fast_err = str(exc)
            fast_model = None
        # Release VRAM strictly outside the except block so exc.__traceback__ frames no longer pin GPU tensors.
        if fast_err is not None:
            LOGGER.warning("FasterQwen3TTS graph init failed, falling back to eager GPU path: %s", fast_err)
            gc.collect()
            if torch.cuda.is_available():
                torch.cuda.empty_cache()

        for attn_impl in ("sdpa", "eager"):
            eager_err: str | None = None
            try:
                eager_model = load_qwen_tts_to_device(
                    model_dir,
                    device="cuda:0",
                    dtype=torch.bfloat16,
                    attn_implementation=attn_impl,
                )
                device_label = f"{accel_prefix} ({gpu_name})" if gpu_name else accel_prefix
                return eager_model, False, device_label
            except Exception as exc:
                eager_err = str(exc)
            if eager_err is not None:
                LOGGER.warning("Qwen3TTS GPU load (%s) failed: %s", attn_impl, eager_err)
                gc.collect()
                if torch.cuda.is_available():
                    torch.cuda.empty_cache()

    from qwen_tts import Qwen3TTSModel

    cpu_model = Qwen3TTSModel.from_pretrained(
        str(model_dir),
        device_map="cpu",
        dtype=torch.float32,
        attn_implementation="eager",
    )
    return cpu_model, False, "cpu"


def run_eager_tts(
    model: Any,
    *,
    is_fast_graph: bool,
    is_custom_voice: bool,
    cleaned_text: str,
    qwen_lang: str,
    resolved_speaker: str,
    sampling: dict[str, Any],
    max_new_tokens: int,
    prompt_items: Any,
    ref_text: str,
) -> tuple[Any, int]:
    """Execute non-streaming Qwen3-TTS inference for either custom_voice or voice-clone models."""
    if is_custom_voice:
        # Fine-tuned custom_voice models must strictly pass instruct=None to preserve speaker timbre.
        return model.generate_custom_voice(
            text=cleaned_text,
            speaker=resolved_speaker,
            language=qwen_lang,
            instruct=None,
            non_streaming_mode=True,
            do_sample=True,
            temperature=sampling["temperature"],
            top_p=sampling["top_p"],
            top_k=sampling["top_k"],
            repetition_penalty=sampling["repetition_penalty"],
            max_new_tokens=max_new_tokens,
        )
    kwargs: dict[str, Any] = {
        "text": cleaned_text,
        "language": qwen_lang,
        "voice_clone_prompt": prompt_items,
        "non_streaming_mode": True,
        "temperature": TTS_TEMPERATURE,
        "top_k": TTS_TOP_K,
        "top_p": TTS_TOP_P,
        "repetition_penalty": TTS_REPETITION_PENALTY,
        "max_new_tokens": max_new_tokens,
    }
    if is_fast_graph:
        kwargs["ref_text"] = ref_text.strip()
    return model.generate_voice_clone(**kwargs)


def prime_tts_model(
    model: Any,
    *,
    is_fast_graph: bool,
    is_custom_voice: bool,
    meta: TTSModelMeta,
    resolved_speaker: str,
    prompt_items: Any,
    ref_text: str,
) -> bool:
    """Run a 4-token warmup pass to compile streaming vocoder kernels; returns True on completion."""
    prime_gen = None
    try:
        import torch

        with torch.inference_mode():
            if is_custom_voice:
                sampling = custom_voice_sampling_params(resolved_speaker, meta.speaker_sampling)
                if is_fast_graph and hasattr(model, "generate_custom_voice_streaming"):
                    prime_gen = model.generate_custom_voice_streaming(
                        text="热身。",
                        speaker=resolved_speaker,
                        language="Chinese",
                        instruct=None,
                        chunk_size=4,
                        max_new_tokens=4,
                        non_streaming_mode=True,
                        do_sample=True,
                        temperature=sampling["temperature"],
                        top_p=sampling["top_p"],
                        top_k=sampling["top_k"],
                        repetition_penalty=sampling["repetition_penalty"],
                    )
                    for _chunk_wav, _chunk_sr, _timing in prime_gen:
                        return True
                    return False
                if hasattr(model, "generate_custom_voice"):
                    model.generate_custom_voice(
                        text="热身。",
                        speaker=resolved_speaker,
                        language="Chinese",
                        instruct=None,
                        max_new_tokens=4,
                        non_streaming_mode=True,
                        do_sample=True,
                        temperature=sampling["temperature"],
                        top_p=sampling["top_p"],
                        top_k=sampling["top_k"],
                        repetition_penalty=sampling["repetition_penalty"],
                    )
                    return True
                return False
            if is_fast_graph:
                prime_gen = model.generate_voice_clone_streaming(
                    text="你好",
                    language="Chinese",
                    voice_clone_prompt=prompt_items,
                    ref_text=ref_text.strip(),
                    chunk_size=4,
                    max_new_tokens=4,
                    non_streaming_mode=True,
                    temperature=TTS_TEMPERATURE,
                    top_k=TTS_TOP_K,
                    top_p=TTS_TOP_P,
                    repetition_penalty=TTS_REPETITION_PENALTY,
                )
                for _chunk_wav, _chunk_sr, _timing in prime_gen:
                    return True
            return False
    except Exception as prime_exc:
        LOGGER.warning("tts warmup primer skipped: %s", prime_exc)
        return False
    finally:
        if prime_gen is not None and hasattr(prime_gen, "close"):
            try:
                prime_gen.close()
            except Exception:
                pass
