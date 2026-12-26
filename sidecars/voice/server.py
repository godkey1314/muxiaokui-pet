"""Minimal isolated local voice inference sidecar (STT: sherpa-onnx SenseVoice, TTS: Qwen3-TTS).

Strictly scoped to loopback inference endpoints without business orchestration or persistence.
"""

from __future__ import annotations

import argparse
import logging
import os
import sys
from collections.abc import Callable
from pathlib import Path
from typing import Any

import uvicorn
from fastapi import FastAPI, File, Form, HTTPException, Request, UploadFile
from fastapi.concurrency import run_in_threadpool
from fastapi.responses import JSONResponse, Response, StreamingResponse
from pydantic import BaseModel, Field
from starlette.background import BackgroundTask

from voice_sidecar.constants import (
    DEFAULT_STREAM_CHUNK_FRAMES,
    MAX_HTTP_BODY_BYTES,
    MAX_SYNTH_TEXT_CHARS,
    MAX_UPLOAD_WAV_BYTES,
    SMART_TURN_DEFAULT_THRESHOLD,
)
from voice_sidecar.runtime import VoiceRuntime
from voice_sidecar.security import VALID_ROLES, is_authorized_bearer

# Windows AMD ROCm (gfx1201): hipBLASLt falls back slowly on batch-1 TTS decode GEMMs.
os.environ.setdefault("TORCH_BLAS_PREFER_HIPBLASLT", "0")


class SynthesizeRequest(BaseModel):
    modelDir: str = Field(..., min_length=1)
    text: str = Field(..., min_length=1, max_length=MAX_SYNTH_TEXT_CHARS)
    refAudioPath: str = ""
    refText: str = ""
    language: str = "zh"
    speaker: str = ""
    chunkSize: int = Field(default=DEFAULT_STREAM_CHUNK_FRAMES, ge=2, le=16)


class WarmupRequest(BaseModel):
    ttsModelDir: str = ""
    ttsSpeaker: str = ""
    refAudioPath: str = ""
    refText: str = ""
    sttModelDir: str = ""
    sttLanguage: str = ""
    turnModelPath: str = ""


def create_app(
    expected_token: str,
    allowed_roots: list[Path] | None = None,
    cache_dir: Path | None = None,
    *,
    role: str = "all",
    tts_loader: Callable[[Path, bool], tuple[Any, bool, str]] | None = None,
    stt_loader: Callable[[Path, str], Any] | None = None,
    turn_loader: Callable[[Path], Any] | None = None,
) -> FastAPI:
    app = FastAPI(title="Muxiaokui Voice Sidecar", docs_url=None, redoc_url=None, openapi_url=None)
    rt = VoiceRuntime(
        allowed_roots=allowed_roots,
        cache_dir=cache_dir,
        role=role,
        tts_loader=tts_loader,
        stt_loader=stt_loader,
        turn_loader=turn_loader,
    )

    @app.middleware("http")
    async def auth_and_size_guard(request: Request, call_next: Any) -> Response:
        if request.url.path != "/health":
            if not is_authorized_bearer(request.headers.get("authorization", ""), expected_token):
                return JSONResponse(status_code=401, content={"detail": "unauthorized"})
            raw_len = request.headers.get("content-length")
            if raw_len is not None:
                try:
                    if int(raw_len) > MAX_HTTP_BODY_BYTES:
                        return JSONResponse(status_code=413, content={"detail": "request body exceeds size limit"})
                except ValueError:
                    return JSONResponse(status_code=400, content={"detail": "invalid content-length"})
        return await call_next(request)

    @app.get("/health")
    def health() -> JSONResponse:
        return JSONResponse(rt.health())

    @app.post("/warmup")
    async def warmup(body: WarmupRequest) -> JSONResponse:
        result = await run_in_threadpool(
            rt.warmup,
            tts_model_dir=body.ttsModelDir,
            ref_audio_path=body.refAudioPath,
            ref_text=body.refText,
            stt_model_dir=body.sttModelDir,
            stt_language=body.sttLanguage,
            turn_model_path=body.turnModelPath,
            tts_speaker=body.ttsSpeaker,
        )
        return JSONResponse(result)

    @app.post("/stt/transcribe")
    async def stt_transcribe(
        file: UploadFile = File(...),
        model_dir: str = Form(...),
        language: str = Form(""),
    ) -> JSONResponse:
        wav_bytes = await file.read(MAX_UPLOAD_WAV_BYTES + 1)
        if len(wav_bytes) > MAX_UPLOAD_WAV_BYTES:
            raise HTTPException(status_code=413, detail="audio file exceeds 16 MiB limit")
        if len(wav_bytes) == 0:
            raise HTTPException(status_code=400, detail="empty audio upload")
        result = await run_in_threadpool(rt.transcribe, model_dir, wav_bytes, language)
        return JSONResponse(result)

    @app.post("/turn/analyze")
    async def turn_analyze(
        file: UploadFile = File(...),
        model_path: str = Form(...),
        threshold: float = Form(SMART_TURN_DEFAULT_THRESHOLD),
    ) -> JSONResponse:
        wav_bytes = await file.read(MAX_UPLOAD_WAV_BYTES + 1)
        if len(wav_bytes) > MAX_UPLOAD_WAV_BYTES:
            raise HTTPException(status_code=413, detail="audio file exceeds 16 MiB limit")
        if len(wav_bytes) == 0:
            raise HTTPException(status_code=400, detail="empty audio upload")
        result = await run_in_threadpool(rt.analyze_turn, model_path, wav_bytes, threshold)
        return JSONResponse(result)

    @app.post("/tts/synthesize")
    def tts_synthesize(body: SynthesizeRequest) -> Response:
        wav_bytes, sr, duration_ms, infer_ms, device_label = rt.synthesize(
            model_dir=body.modelDir,
            text=body.text,
            ref_audio_path=body.refAudioPath,
            ref_text=body.refText,
            language=body.language,
            speaker=body.speaker,
        )
        return Response(
            content=wav_bytes,
            media_type="audio/wav",
            headers={
                "X-Sample-Rate": str(sr),
                "X-Audio-Duration-Ms": str(duration_ms),
                "X-Inference-Ms": str(infer_ms),
                "X-Inference-Device": device_label,
            },
        )

    @app.post("/tts/stream")
    def tts_stream(body: SynthesizeRequest) -> StreamingResponse:
        sr, device_label, chunk_iter, cleanup = rt.prepare_stream(
            model_dir=body.modelDir,
            text=body.text,
            ref_audio_path=body.refAudioPath,
            ref_text=body.refText,
            language=body.language,
            chunk_size=body.chunkSize,
            speaker=body.speaker,
        )
        return StreamingResponse(
            chunk_iter,
            media_type="audio/pcm",
            headers={
                "X-Sample-Rate": str(sr),
                "X-Channels": "1",
                "X-Sample-Format": "s16le",
                "X-Inference-Device": device_label,
            },
            background=BackgroundTask(cleanup) if cleanup is not None else None,
        )

    @app.post("/tts/interrupt")
    async def tts_interrupt() -> JSONResponse:
        return JSONResponse(rt.interrupt_tts())

    return app


def main() -> None:
    parser = argparse.ArgumentParser(description="Local voice inference sidecar")
    parser.add_argument("--host", default="127.0.0.1")
    parser.add_argument("--port", type=int, required=True)
    parser.add_argument("--token-env", default="MUXIAOKUI_VOICE_TOKEN")
    parser.add_argument("--allowed-root", action="append", default=[])
    parser.add_argument("--cache-dir", default="")
    parser.add_argument("--role", choices=VALID_ROLES, default="all")
    args = parser.parse_args()

    token = os.environ.get(args.token_env, "").strip()
    if not token:
        sys.stderr.write(f"error: required auth token env var {args.token_env} is empty\n")
        sys.exit(2)

    roots = [Path(r) for r in args.allowed_root if r and r.strip()]
    if not roots:
        sys.stderr.write("error: at least one --allowed-root directory must be specified\n")
        sys.exit(2)
    cache_dir = Path(args.cache_dir) if args.cache_dir and args.cache_dir.strip() else None
    logging.basicConfig(
        stream=sys.stderr,
        level=logging.INFO,
        format="%(asctime)s level=%(levelname)s module=voice-sidecar %(message)s",
    )
    app = create_app(token, allowed_roots=roots, cache_dir=cache_dir, role=args.role)
    uvicorn.run(app, host=args.host, port=args.port, log_level="warning", access_log=False)


if __name__ == "__main__":
    main()
