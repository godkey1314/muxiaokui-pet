"""Unit tests for voice sidecar auth/size middleware, allowed-root confinement, and GPU probe lock."""

from __future__ import annotations

import os
import subprocess
import sys
import threading
import unittest
from pathlib import Path
from unittest import mock

from fastapi.testclient import TestClient

sys.path.insert(0, str(Path(__file__).resolve().parent))
import server  # noqa: E402
from voice_sidecar import (  # noqa: E402
    audio_dsp,
    constants,
    prompt_cache,
    runtime,
    security,
    stream_iterator,
    stt_turn,
    tts_config,
    tts_engine,
    tts_gate,
    tts_loader,
    tts_model_store,
)


def _write_test_wav(path: Path, samples: int = 2400, sr: int = 24000) -> None:
    import io
    import numpy as np
    import soundfile as sf

    buf = io.BytesIO()
    sf.write(buf, np.zeros(samples, dtype=np.float32), sr, format="WAV", subtype="PCM_16")
    path.write_bytes(buf.getvalue())


class VoiceSidecarSecurityAndConcurrencyTests(unittest.TestCase):
    def test_auth_middleware_blocks_missing_and_wrong_tokens_before_body_parse(self) -> None:
        app = server.create_app(expected_token="secret-token-xyz")
        client = TestClient(app)

        # /health remains accessible on loopback for supervisor readiness probes.
        health = client.get("/health")
        self.assertEqual(health.status_code, 200)
        self.assertEqual(health.json().get("status"), "ok")

        # Missing or wrong Bearer token rejected at middleware layer (401).
        r1 = client.post("/stt/transcribe")
        self.assertEqual(r1.status_code, 401)
        r2 = client.post("/tts/synthesize", headers={"Authorization": "Bearer wrong"}, json={})
        self.assertEqual(r2.status_code, 401)

        # Fail-closed when expected_token is empty.
        app_empty = server.create_app(expected_token="")
        c_empty = TestClient(app_empty)
        r3 = c_empty.post("/tts/synthesize", json={})
        self.assertEqual(r3.status_code, 401)

    def test_content_length_middleware_rejects_oversized_payload(self) -> None:
        app = server.create_app(expected_token="secret-token-xyz")
        client = TestClient(app)
        resp = client.post(
            "/stt/transcribe",
            headers={
                "Authorization": "Bearer secret-token-xyz",
                "Content-Length": str(constants.MAX_HTTP_BODY_BYTES + 1024),
            },
            content=b"small",
        )
        self.assertEqual(resp.status_code, 413)

    def test_allowed_root_blocks_path_escape(self) -> None:
        allowed = Path(__file__).resolve().parent
        app = server.create_app(expected_token="tok-1", allowed_roots=[allowed])
        client = TestClient(app)
        resp = client.post(
            "/tts/synthesize",
            headers={"Authorization": "Bearer tok-1"},
            json={
                "modelDir": str(allowed.parent),
                "text": "你好",
                "refAudioPath": str(allowed / "server.py"),
            },
        )
        self.assertEqual(resp.status_code, 400)
        self.assertIn("outside allowed", resp.json().get("detail", ""))

    def test_probe_gpu_once_thread_safe_single_execution(self) -> None:
        probe = tts_loader.GPUProbe()
        calls = 0
        call_lock = threading.Lock()
        barrier = threading.Barrier(4)

        class FakeTorch:
            class version:
                hip = None

            class cuda:
                @staticmethod
                def is_available() -> bool:
                    nonlocal calls
                    with call_lock:
                        calls += 1
                    return True

                @staticmethod
                def get_device_name(_idx: int) -> str:
                    return "Fake RTX GPU"

        results: list[tuple[bool, str, str]] = []

        def worker() -> None:
            barrier.wait()
            results.append(probe.probe_once())

        with mock.patch.dict(sys.modules, {"torch": FakeTorch}):
            threads = [threading.Thread(target=worker) for _ in range(4)]
            for t in threads:
                t.start()
            for t in threads:
                t.join()

        self.assertEqual(calls, 1)
        self.assertEqual(len(results), 4)
        for ok, name, backend in results:
            self.assertTrue(ok)
            self.assertEqual(name, "Fake RTX GPU")
            self.assertEqual(backend, "cuda")

    def test_cli_exits_nonzero_when_token_env_missing(self) -> None:
        env = dict(os.environ)
        env.pop("MUXIAOKUI_VOICE_TOKEN", None)
        proc = subprocess.run(
            [sys.executable, str(Path(__file__).resolve().parent / "server.py"), "--port", "18999"],
            env=env,
            capture_output=True,
            text=True,
            timeout=10,
            check=False,
        )
        self.assertEqual(proc.returncode, 2)

    def test_cli_exits_nonzero_when_allowed_root_missing(self) -> None:
        env = dict(os.environ)
        env["MUXIAOKUI_VOICE_TOKEN"] = "tok-nonempty"
        proc = subprocess.run(
            [sys.executable, str(Path(__file__).resolve().parent / "server.py"), "--port", "18999"],
            env=env,
            capture_output=True,
            text=True,
            timeout=10,
            check=False,
        )
        self.assertEqual(proc.returncode, 2)

    def test_empty_allowed_roots_fails_closed(self) -> None:
        app = server.create_app(expected_token="tok-1", allowed_roots=[])
        client = TestClient(app)
        resp = client.post(
            "/tts/synthesize",
            headers={"Authorization": "Bearer tok-1"},
            json={
                "modelDir": str(Path(__file__).resolve().parent),
                "text": "你好",
                "refAudioPath": str(Path(__file__).resolve()),
            },
        )
        self.assertEqual(resp.status_code, 403)

    def test_locked_stream_iterator_releases_lock_without_iteration_and_on_close_error(self) -> None:
        # Case 1: Client disconnects before first next() call (unstarted generator scenario).
        lock1 = threading.Lock()
        lock1.acquire()
        closed_flag = False

        class DummyGen:
            def close(self) -> None:
                nonlocal closed_flag
                closed_flag = True

        it1 = stream_iterator.LockedStreamIterator(lock1, DummyGen(), b"\x00\x01")
        it1.close()
        it1.close()  # idempotent
        self.assertTrue(closed_flag)
        self.assertTrue(lock1.acquire(blocking=False))
        lock1.release()

        # Case 2: Underlying gen.close() raises exception — lock MUST still be released.
        lock2 = threading.Lock()
        lock2.acquire()

        class FailingCloseGen:
            def close(self) -> None:
                raise RuntimeError("cuda cleanup boom")

        it2 = stream_iterator.LockedStreamIterator(lock2, FailingCloseGen(), b"\x00\x01")
        it2.close()
        self.assertTrue(lock2.acquire(blocking=False))
        lock2.release()

    def test_sensevoice_event_extraction_and_whisper_mel_shape(self) -> None:
        import numpy as np

        # Default Speech / unknown tags are suppressed; acoustic events are normalized & deduplicated.
        self.assertEqual(stt_turn.extract_sensevoice_events("<|Speech|>", "你好呀"), [])
        self.assertEqual(
            stt_turn.extract_sensevoice_events("<|Laughter|>", "<|zh|><|HAPPY|><|Laughter|>哈哈哈<|Cough|>"),
            ["Laughter", "Cough"],
        )
        self.assertEqual(
            stt_turn.extract_sensevoice_events("<|crying|>", "<|Sigh|>唉"),
            ["Crying", "Sigh"],
        )

        # Short (<8s), exact (8s), and long (>8s) inputs all map cleanly to [80, 800] finite float32.
        for length in (400, 16000, constants.SMART_TURN_MAX_SAMPLES, constants.SMART_TURN_MAX_SAMPLES + 24000):
            wav = (0.2 * np.sin(np.linspace(0.0, 20.0, length, dtype=np.float32))).astype(np.float32)
            mel = audio_dsp.compute_whisper_log_mel(wav)
            self.assertEqual(mel.shape, (80, 800))
            self.assertEqual(mel.dtype, np.float32)
            self.assertTrue(np.all(np.isfinite(mel)))

    def test_turn_analyze_security_and_real_cpu_onnx_inference(self) -> None:
        import io
        import numpy as np
        import soundfile as sf

        repo_root = Path(__file__).resolve().parents[2]
        smart_turn_dir = repo_root / ".runtime" / "smart-turn"
        model_file = smart_turn_dir / "smart-turn-v3.2-cpu.onnx"
        allowed = [smart_turn_dir] if smart_turn_dir.is_dir() else [Path(__file__).resolve().parent]
        app = server.create_app(expected_token="tok-turn", allowed_roots=allowed)
        client = TestClient(app)

        # /health reports turnLoaded flag.
        self.assertIn("turnLoaded", client.get("/health").json())

        # Unauthenticated request blocked with 401.
        self.assertEqual(client.post("/turn/analyze").status_code, 401)

        wav_buf = io.BytesIO()
        sf.write(wav_buf, np.zeros(16000, dtype=np.float32), 16000, format="WAV", subtype="PCM_16")
        wav_bytes = wav_buf.getvalue()

        # Path outside allowed roots rejected with 400.
        r_escape = client.post(
            "/turn/analyze",
            headers={"Authorization": "Bearer tok-turn"},
            data={"model_path": str(Path(__file__).resolve().parents[1] / "README.md")},
            files={"file": ("u.wav", wav_bytes, "audio/wav")},
        )
        self.assertEqual(r_escape.status_code, 400)

        # Invalid threshold rejected with 400.
        r_bad_th = client.post(
            "/turn/analyze",
            headers={"Authorization": "Bearer tok-turn"},
            data={"model_path": str(model_file), "threshold": "1.5"},
            files={"file": ("u.wav", wav_bytes, "audio/wav")},
        )
        self.assertEqual(r_bad_th.status_code, 400)

        # Real Smart Turn v3.2 CPU ONNX inference when bundled runtime file exists.
        if model_file.is_file():
            ref_wav = repo_root / "packs" / "demo" / "ref.wav"
            payload = ref_wav.read_bytes() if ref_wav.is_file() else wav_bytes
            resp = client.post(
                "/turn/analyze",
                headers={"Authorization": "Bearer tok-turn"},
                data={"model_path": str(model_file), "threshold": "0.5"},
                files={"file": ("ref.wav", payload, "audio/wav")},
            )
            self.assertEqual(resp.status_code, 200, resp.text)
            body = resp.json()
            self.assertEqual(body["device"], "cpu")
            self.assertIsInstance(body["complete"], bool)
            self.assertGreaterEqual(body["probability"], 0.0)
            self.assertLessEqual(body["probability"], 1.0)
            self.assertGreaterEqual(body["inferenceMs"], 0)
            self.assertTrue(client.get("/health").json().get("turnLoaded"))

    def test_prepare_stream_empty_audio_raises_500_and_releases_lock(self) -> None:
        import tempfile
        from fastapi import HTTPException

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            model_dir = root / "tts_model"
            (model_dir / "speech_tokenizer").mkdir(parents=True)
            (model_dir / "config.json").write_text("{}", encoding="utf-8")
            (model_dir / "model.safetensors").write_bytes(b"ok")
            (model_dir / "speech_tokenizer" / "model.safetensors").write_bytes(b"ok")
            ref_wav = root / "ref.wav"
            _write_test_wav(ref_wav)

            class _FakeBase:
                def create_voice_clone_prompt(self, **_kw: object) -> list[object]:
                    return []

            class _EmptyStreamModel:
                model = _FakeBase()

                def generate_voice_clone_streaming(self, **_kw: object) -> object:
                    return iter([])

            gate = tts_gate.TTSCancelGate()
            rt = runtime.VoiceRuntime(
                allowed_roots=[root],
                tts_loader=lambda _d, _cv: (_EmptyStreamModel(), True, "cpu"),
                tts_gate=gate,
            )
            with self.assertRaises(HTTPException) as ctx:
                rt.prepare_stream(str(model_dir), "测试", str(ref_wav), "", "zh", 4)
            self.assertEqual(ctx.exception.status_code, 500)
            # Lock MUST be released after empty-audio error.
            self.assertTrue(gate.lock.acquire(blocking=False))
            gate.lock.release()

    def test_health_does_not_block_on_gpu_probe_or_torch_import(self) -> None:
        rt = runtime.VoiceRuntime()
        with mock.patch.object(
            rt.gpu_probe, "probe_once", side_effect=AssertionError("health must not invoke probe_once")
        ):
            snap = rt.health()
        self.assertEqual(snap["status"], "ok")
        self.assertFalse(snap["gpuProbed"])
        self.assertFalse(snap["ttsLoaded"])

    def test_warmup_enforces_auth_sandbox_and_runs_cpu_gpu_preload(self) -> None:
        import tempfile

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            tts_dir = root / "tts_model"
            (tts_dir / "speech_tokenizer").mkdir(parents=True)
            (tts_dir / "config.json").write_text("{}", encoding="utf-8")
            (tts_dir / "model.safetensors").write_bytes(b"ok")
            (tts_dir / "speech_tokenizer" / "model.safetensors").write_bytes(b"ok")
            stt_dir = root / "stt_model"
            stt_dir.mkdir()
            (stt_dir / "model.int8.onnx").write_bytes(b"ok")
            (stt_dir / "tokens.txt").write_text("a 0\n", encoding="utf-8")
            turn_file = root / "smart-turn.onnx"
            turn_file.write_bytes(b"ok")
            ref_wav = root / "ref.wav"
            _write_test_wav(ref_wav)

            app = server.create_app(expected_token="tok-warm", allowed_roots=[root])
            client = TestClient(app)

            # 1. Missing token -> 401.
            self.assertEqual(client.post("/warmup", json={}).status_code, 401)

            # 2. Path outside allowed_roots -> 400.
            r_escape = client.post(
                "/warmup",
                headers={"Authorization": "Bearer tok-warm"},
                json={"ttsModelDir": str(root.parent)},
            )
            self.assertEqual(r_escape.status_code, 400)
            self.assertIn("outside allowed", r_escape.json().get("detail", ""))

            # 3. Valid paths run CPU & GPU preloaders CONCURRENTLY (verified by a 2-party Barrier)
            # and prime the streaming vocoder once on fast-graph models.
            called = {"tts": 0, "prompt": 0, "prime": 0, "prime_closed": 0, "stt": 0, "turn": 0}
            lock = threading.Lock()
            barrier = threading.Barrier(2, timeout=2.0)

            class _FakeBasePrompt:
                def create_voice_clone_prompt(self, **_kw: object) -> list[str]:
                    with lock:
                        called["prompt"] += 1
                    return ["cached"]

            class _FakeFastGraphModel:
                model = _FakeBasePrompt()

                def generate_voice_clone_streaming(self, **kw: object) -> object:
                    with lock:
                        called["prime"] += 1
                    assert kw.get("max_new_tokens") == 4
                    assert kw.get("chunk_size") == 4

                    class _Gen:
                        def __iter__(self) -> object:
                            return self

                        def __next__(self) -> tuple[object, int, dict[str, object]]:
                            return [0.0, 0.0], 24000, {}

                        def close(self) -> None:
                            with lock:
                                called["prime_closed"] += 1

                    return _Gen()

            def fake_tts(_dir: Path, _is_cv: bool) -> tuple[object, bool, str]:
                barrier.wait()
                with lock:
                    called["tts"] += 1
                return _FakeFastGraphModel(), True, "rocm-graph"

            def fake_stt(_dir: Path, _lang: str) -> object:
                with lock:
                    called["stt"] += 1
                return object()

            def fake_turn(_path: Path) -> object:
                barrier.wait()
                with lock:
                    called["turn"] += 1
                return object()

            rt = runtime.VoiceRuntime(
                allowed_roots=[root],
                tts_loader=fake_tts,
                stt_loader=fake_stt,
                turn_loader=fake_turn,
            )
            res = rt.warmup(
                tts_model_dir=str(tts_dir),
                ref_audio_path=str(ref_wav),
                ref_text="测试台词",
                stt_model_dir=str(stt_dir),
                stt_language="zh",
                turn_model_path=str(turn_file),
            )

            self.assertTrue(res["ok"], res)
            self.assertEqual(called, {"tts": 1, "prompt": 1, "prime": 1, "prime_closed": 1, "stt": 1, "turn": 1})
            self.assertEqual(res["warmed"], {"tts": True, "clonePrompt": True, "stt": True, "turn": True})
            self.assertEqual(res["ttsDevice"], "rocm-graph")

            # 4. End-to-end FastAPI POST /warmup route binds real payload fields & surfaces partial errors.
            def failing_turn(_path: Path) -> object:
                raise RuntimeError("turn load boom")

            authed_app = server.create_app(
                expected_token="tok-warm",
                allowed_roots=[root],
                tts_loader=lambda _d, _cv: (_FakeFastGraphModel(), True, "rocm-graph"),
                stt_loader=fake_stt,
                turn_loader=failing_turn,
            )
            authed_client = TestClient(authed_app)
            r_ok = authed_client.post(
                "/warmup",
                headers={"Authorization": "Bearer tok-warm"},
                json={
                    "ttsModelDir": str(tts_dir),
                    "refAudioPath": str(ref_wav),
                    "refText": "测试台词",
                    "sttModelDir": str(stt_dir),
                    "sttLanguage": "zh",
                    "turnModelPath": str(turn_file),
                },
            )
            self.assertEqual(r_ok.status_code, 200, r_ok.text)
            body = r_ok.json()
            self.assertFalse(body["ok"])
            self.assertTrue(body["warmed"]["tts"])
            self.assertTrue(body["warmed"]["stt"])
            self.assertFalse(body["warmed"]["turn"])
            self.assertIn("turn load boom", body["errors"].get("turn", ""))

    def test_clone_prompt_disk_cache_roundtrip_invalidation_and_corrupt_recovery(self) -> None:
        import io
        import tempfile

        import numpy as np
        import soundfile as sf
        import torch
        from qwen_tts.inference.qwen3_tts_model import VoiceClonePromptItem

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            cache_dir = root / "voice-cache"
            ref_wav = root / "ref.wav"
            wav_buf = io.BytesIO()
            sf.write(wav_buf, np.zeros(2400, dtype=np.float32), 24000, format="WAV", subtype="PCM_16")
            ref_wav.write_bytes(wav_buf.getvalue())

            build_calls = 0

            class _FakeBaseModel:
                device = torch.device("cpu")

                class model:
                    dtype = torch.bfloat16

                def create_voice_clone_prompt(
                    self,
                    ref_audio: object,
                    ref_text: str | None,
                    x_vector_only_mode: bool,
                ) -> list[VoiceClonePromptItem]:
                    nonlocal build_calls
                    build_calls += 1
                    spk = torch.tensor([0.25, -0.5, 0.75, 1.0], dtype=torch.bfloat16)
                    code = None if x_vector_only_mode else torch.tensor([[1, 2], [3, 4]], dtype=torch.int64)
                    return [
                        VoiceClonePromptItem(
                            ref_code=code,
                            ref_spk_embedding=spk,
                            x_vector_only_mode=x_vector_only_mode,
                            icl_mode=not x_vector_only_mode,
                            ref_text=ref_text,
                        )
                    ]

            base = _FakeBaseModel()

            # 1. Cold build persists zero-pickle safetensors cache for both ICL and x-vector modes.
            model_dir_key = str(root / "qwen-model")
            cache1 = prompt_cache.VoiceClonePromptCache(cache_dir=cache_dir)
            items_icl = cache1.get_or_build(
                base, model_dir_key, is_fast_graph=False, ref_audio_path=ref_wav, ref_text="你好世界"
            )
            items_xvec = cache1.get_or_build(
                base, model_dir_key, is_fast_graph=False, ref_audio_path=ref_wav, ref_text=""
            )
            self.assertEqual(build_calls, 2)
            cached_files = list(cache_dir.glob("prompt_*.safetensors"))
            self.assertEqual(len(cached_files), 2)

            # 2. Fresh cache instance hits disk cache without calling create_voice_clone_prompt.
            cache2 = prompt_cache.VoiceClonePromptCache(cache_dir=cache_dir)
            loaded_icl = cache2.get_or_build(
                base, model_dir_key, is_fast_graph=False, ref_audio_path=ref_wav, ref_text="你好世界"
            )
            loaded_xvec = cache2.get_or_build(
                base, model_dir_key, is_fast_graph=False, ref_audio_path=ref_wav, ref_text=""
            )
            self.assertEqual(build_calls, 2)
            self.assertTrue(torch.equal(loaded_icl[0].ref_spk_embedding, items_icl[0].ref_spk_embedding))
            self.assertTrue(torch.equal(loaded_icl[0].ref_code, items_icl[0].ref_code))
            self.assertEqual(loaded_icl[0].ref_text, "你好世界")
            self.assertFalse(loaded_icl[0].x_vector_only_mode)
            self.assertTrue(loaded_icl[0].icl_mode)
            self.assertIsNone(loaded_xvec[0].ref_code)
            self.assertTrue(loaded_xvec[0].x_vector_only_mode)
            self.assertFalse(loaded_xvec[0].icl_mode)

            # 3. Corrupt disk cache file falls back cleanly to recompute and heals cache.
            for f in cached_files:
                f.write_bytes(b"corrupted-not-safetensors")
            cache3 = prompt_cache.VoiceClonePromptCache(cache_dir=cache_dir)
            healed = cache3.get_or_build(
                base, model_dir_key, is_fast_graph=False, ref_audio_path=ref_wav, ref_text="你好世界"
            )
            self.assertEqual(build_calls, 3)
            self.assertTrue(torch.equal(healed[0].ref_spk_embedding, items_icl[0].ref_spk_embedding))

            # 4. Modifying reference audio size/mtime invalidates cache key.
            wav_buf2 = io.BytesIO()
            sf.write(wav_buf2, np.ones(3600, dtype=np.float32) * 0.1, 24000, format="WAV", subtype="PCM_16")
            ref_wav.write_bytes(wav_buf2.getvalue())
            cache4 = prompt_cache.VoiceClonePromptCache(cache_dir=cache_dir)
            cache4.get_or_build(
                base, model_dir_key, is_fast_graph=False, ref_audio_path=ref_wav, ref_text="你好世界"
            )
            self.assertEqual(build_calls, 4)

            # 5. Updating TTS model weights in-place at the same directory invalidates cache key.
            model_dir = root / "qwen-model"
            (model_dir / "speech_tokenizer").mkdir(parents=True, exist_ok=True)
            (model_dir / "model.safetensors").write_bytes(b"weights-v1")
            (model_dir / "speech_tokenizer" / "model.safetensors").write_bytes(b"tok-v1")
            d1 = prompt_cache.compute_clone_prompt_cache_digest(
                str(model_dir), ref_wav, 100, 200, "你好", "torch.bfloat16"
            )
            (model_dir / "model.safetensors").write_bytes(b"weights-v2-updated")
            d2 = prompt_cache.compute_clone_prompt_cache_digest(
                str(model_dir), ref_wav, 100, 200, "你好", "torch.bfloat16"
            )
            self.assertNotEqual(d1, d2)

            # 6. Structurally valid safetensors with wrong schema is evicted from disk on read.
            from safetensors.torch import save_file

            bad_digest = "deadbeef" * 4
            bad_file = cache_dir / f"prompt_{bad_digest}.safetensors"
            save_file({"item_0_spk": torch.zeros(4)}, str(bad_file), metadata={"schema": "old_v0"})
            self.assertTrue(bad_file.is_file())
            self.assertIsNone(prompt_cache.load_clone_prompt_disk_cache(cache_dir, bad_digest, torch.device("cpu")))
            self.assertFalse(bad_file.exists())

    def test_warmup_idempotent_primer_and_yields_to_live_tts_waiter(self) -> None:
        import tempfile

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            tts_dir = root / "tts_model"
            (tts_dir / "speech_tokenizer").mkdir(parents=True)
            (tts_dir / "config.json").write_text("{}", encoding="utf-8")
            (tts_dir / "model.safetensors").write_bytes(b"ok")
            (tts_dir / "speech_tokenizer" / "model.safetensors").write_bytes(b"ok")
            ref_wav = root / "ref.wav"
            _write_test_wav(ref_wav)

            class _StubBasePrompt:
                def create_voice_clone_prompt(self, **_kw: object) -> list[str]:
                    return ["p"]

            # Case A: Repeated warmup skips duplicate streaming vocoder primer.
            prime_calls = 0

            class _FastModel:
                model = _StubBasePrompt()

                def generate_voice_clone_streaming(self, **kw: object) -> object:
                    nonlocal prime_calls
                    if kw.get("text") == "你好":
                        prime_calls += 1
                    return iter([([0.1, -0.1], 24000, {})])

            model_inst = _FastModel()
            rt = runtime.VoiceRuntime(
                allowed_roots=[root],
                tts_loader=lambda _d, _cv: (model_inst, True, "rocm-graph"),
            )
            r1 = rt.warmup(tts_model_dir=str(tts_dir), ref_audio_path=str(ref_wav), ref_text="台词")
            r2 = rt.warmup(tts_model_dir=str(tts_dir), ref_audio_path=str(ref_wav), ref_text="台词")
            self.assertTrue(r1["ok"] and r2["ok"])
            self.assertEqual(prime_calls, 1)

            # Case B: Live user prepare_stream queued during cold load causes warmup to skip primer immediately.
            in_load = threading.Event()
            release_load = threading.Event()
            b_prime_calls = 0
            b_user_calls = 0

            class _YieldModel:
                model = _StubBasePrompt()

                def generate_voice_clone_streaming(self, **kw: object) -> object:
                    nonlocal b_prime_calls, b_user_calls
                    if kw.get("text") == "用户实时请求":
                        b_user_calls += 1
                    else:
                        b_prime_calls += 1
                    return iter([([0.2, -0.2], 24000, {})])

            yield_model = _YieldModel()

            def blocking_load(_dir: Path, _cv: bool) -> tuple[object, bool, str]:
                in_load.set()
                release_load.wait(timeout=3.0)
                return yield_model, True, "rocm-graph"

            gate2 = tts_gate.TTSCancelGate()
            rt2 = runtime.VoiceRuntime(allowed_roots=[root], tts_loader=blocking_load, tts_gate=gate2)
            stream_result: dict[str, object] = {}

            def run_live_stream() -> None:
                sr, _dev, chunk_iter, cleanup = rt2.prepare_stream(
                    str(tts_dir), "用户实时请求", str(ref_wav), "台词", "zh", 4
                )
                first = next(chunk_iter)
                if cleanup is not None:
                    cleanup()
                stream_result["sr"] = sr
                stream_result["bytes"] = len(first)

            t_warm = threading.Thread(
                target=rt2.warmup,
                kwargs={"tts_model_dir": str(tts_dir), "ref_audio_path": str(ref_wav), "ref_text": "台词"},
            )
            t_warm.start()
            self.assertTrue(in_load.wait(timeout=2.0))

            t_user = threading.Thread(target=run_live_stream)
            t_user.start()
            # Wait until live user request is waiting on the TTS lock.
            deadline = threading.Event()
            for _ in range(100):
                if gate2.pending_waiters() > 0:
                    break
                deadline.wait(0.01)
            self.assertGreater(gate2.pending_waiters(), 0)
            release_load.set()
            t_warm.join(timeout=3.0)
            t_user.join(timeout=3.0)

            self.assertEqual(b_user_calls, 1)
            self.assertEqual(b_prime_calls, 0)
            self.assertEqual(stream_result.get("sr"), 24000)
            self.assertGreater(int(stream_result.get("bytes", 0)), 0)

    def test_load_qwen_tts_to_device_moves_main_model_and_speech_tokenizer(self) -> None:
        import torch

        moved: list[tuple[str, torch.device]] = []

        class _SubModule:
            def __init__(self, tag: str) -> None:
                self.tag = tag

            def to(self, dev: torch.device) -> object:
                moved.append((self.tag, dev))
                return self

        class _SpeechTokenizer:
            def __init__(self) -> None:
                self.model = _SubModule("speech_tokenizer")
                self.device = torch.device("cpu")

        class _InnerModel(_SubModule):
            def __init__(self) -> None:
                super().__init__("main")
                self.speech_tokenizer = _SpeechTokenizer()

        class _Wrapper:
            def __init__(self) -> None:
                self.model = _InnerModel()
                self.device = torch.device("cpu")

        fake_wrapper = _Wrapper()
        captured_kwargs: dict[str, object] = {}

        class _FakeQwen3TTSModel:
            @staticmethod
            def from_pretrained(_path: str, **kwargs: object) -> _Wrapper:
                captured_kwargs.update(kwargs)
                return fake_wrapper

        fake_qwen_module = type("qwen_tts", (), {"Qwen3TTSModel": _FakeQwen3TTSModel})
        with mock.patch.dict(sys.modules, {"qwen_tts": fake_qwen_module}):
            out = tts_loader.load_qwen_tts_to_device(
                Path("dummy_model"),
                device="cpu",
                dtype=torch.bfloat16,
                attn_implementation="sdpa",
            )

        self.assertIs(out, fake_wrapper)
        self.assertIsNone(captured_kwargs.get("device_map"))
        self.assertEqual(captured_kwargs.get("dtype"), torch.bfloat16)
        self.assertEqual(captured_kwargs.get("attn_implementation"), "sdpa")
        self.assertEqual(moved, [("main", torch.device("cpu")), ("speech_tokenizer", torch.device("cpu"))])
        self.assertEqual(fake_wrapper.device, torch.device("cpu"))
        self.assertEqual(fake_wrapper.model.speech_tokenizer.device, torch.device("cpu"))

    def test_trim_leading_silence_onset_margin_and_all_silent_fallback(self) -> None:
        import numpy as np

        sr = 24000
        # 200ms dead silence + 100ms voiced tone -> keeps exactly 30ms (720 samples) onset margin.
        silence = np.zeros(int(sr * 0.20), dtype=np.float32)
        voiced = np.full(int(sr * 0.10), 0.25, dtype=np.float32)
        trimmed, found = audio_dsp.trim_leading_silence(np.concatenate([silence, voiced]), sr)
        self.assertTrue(found)
        expected_len = int(round(constants.LEADING_SILENCE_KEEP_SEC * sr)) + voiced.size
        self.assertEqual(trimmed.size, expected_len)
        self.assertAlmostEqual(float(trimmed[-1]), 0.25, places=5)

        # Short 10ms leading silence (< 30ms keep_sec) starts at sample 0 without truncation.
        short_sil = np.zeros(int(sr * 0.01), dtype=np.float32)
        trimmed_short, found_short = audio_dsp.trim_leading_silence(np.concatenate([short_sil, voiced]), sr)
        self.assertTrue(found_short)
        self.assertEqual(trimmed_short.size, short_sil.size + voiced.size)

        # Pure silence returns empty array and found=False.
        empty_arr, found_sil = audio_dsp.trim_leading_silence(np.zeros(4800, dtype=np.float32), sr)
        self.assertFalse(found_sil)
        self.assertEqual(empty_arr.size, 0)

    def test_tts_sampling_kwargs_passed_and_leading_silence_trimmed_in_stream_and_batch(self) -> None:
        import io
        import tempfile

        import numpy as np
        import soundfile as sf

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            tts_dir = root / "tts_model"
            (tts_dir / "speech_tokenizer").mkdir(parents=True)
            (tts_dir / "config.json").write_text("{}", encoding="utf-8")
            (tts_dir / "model.safetensors").write_bytes(b"ok")
            (tts_dir / "speech_tokenizer" / "model.safetensors").write_bytes(b"ok")
            ref_wav = root / "ref.wav"
            _write_test_wav(ref_wav)

            captured_batch: dict[str, object] = {}
            captured_stream: dict[str, object] = {}

            class _BaseStub:
                def create_voice_clone_prompt(self, **_kw: object) -> list[str]:
                    return ["p"]

            class _InspectModel:
                model = _BaseStub()

                def generate_voice_clone(self, **kw: object) -> tuple[list[np.ndarray], int]:
                    captured_batch.update(kw)
                    sil = np.zeros(4800, dtype=np.float32)
                    voice = np.full(2400, 0.2, dtype=np.float32)
                    return [np.concatenate([sil, voice])], 24000

                def generate_voice_clone_streaming(self, **kw: object) -> object:
                    captured_stream.update(kw)
                    # Chunk 1 is pure silence (should be skipped); Chunk 2 has 100ms silence + 50ms voice.
                    yield np.zeros(2400, dtype=np.float32), 24000, {}
                    yield np.concatenate([np.zeros(2400, dtype=np.float32), np.full(1200, 0.3, dtype=np.float32)]), 24000, {}

            model_inst = _InspectModel()
            rt = runtime.VoiceRuntime(
                allowed_roots=[root],
                tts_loader=lambda _d, _cv: (model_inst, True, "rocm-graph"),
            )
            wav_bytes, sr, _dur, _inf, _dev = rt.synthesize(str(tts_dir), "测试自然度参数", str(ref_wav), "台词", "zh")
            self.assertEqual(sr, 24000)
            audio, read_sr = sf.read(io.BytesIO(wav_bytes), dtype="float32")
            self.assertEqual(read_sr, 24000)
            # Leading 200ms silence trimmed down to 30ms (720 samples) + 2400 voiced samples = 3120 samples.
            self.assertEqual(audio.size, 720 + 2400)

            s_sr, _s_dev, chunk_iter, cleanup = rt.prepare_stream(str(tts_dir), "测试流式参数", str(ref_wav), "台词", "zh", 4)
            try:
                chunks = list(chunk_iter)
            finally:
                if cleanup is not None:
                    cleanup()
            self.assertEqual(s_sr, 24000)
            self.assertEqual(len(chunks), 1)
            # 720 margin + 1200 voiced = 1920 int16 samples = 3840 bytes.
            self.assertEqual(len(chunks[0]), (720 + 1200) * 2)

            for cap in (captured_batch, captured_stream):
                self.assertAlmostEqual(float(cap["temperature"]), constants.TTS_TEMPERATURE, places=4)
                self.assertEqual(cap["top_k"], constants.TTS_TOP_K)
                self.assertAlmostEqual(float(cap["top_p"]), constants.TTS_TOP_P, places=4)
                self.assertAlmostEqual(float(cap["repetition_penalty"]), constants.TTS_REPETITION_PENALTY, places=4)

    def test_tts_interrupt_endpoint_auth_prestream_499_and_midstream_lock_release(self) -> None:
        import tempfile

        import numpy as np
        from fastapi import HTTPException
        from fastapi.testclient import TestClient

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            app = server.create_app("test-secret-tok", allowed_roots=[root])
            client = TestClient(app)

            # 1. Unauthorized POST /tts/interrupt returns 401; authorized idle call returns interrupted=False.
            r_unauth = client.post("/tts/interrupt")
            self.assertEqual(r_unauth.status_code, 401)
            r_idle = client.post("/tts/interrupt", headers={"Authorization": "Bearer test-secret-tok"})
            self.assertEqual(r_idle.status_code, 200)
            body_idle = r_idle.json()
            self.assertFalse(body_idle["interrupted"])
            self.assertGreaterEqual(int(body_idle["generation"]), 1)

            # 2. Pre-stream interrupt during first chunk generation raises HTTP 499 and releases _tts_lock.
            tts_dir = root / "tts_model"
            (tts_dir / "speech_tokenizer").mkdir(parents=True)
            (tts_dir / "config.json").write_text("{}", encoding="utf-8")
            (tts_dir / "model.safetensors").write_bytes(b"ok")
            (tts_dir / "speech_tokenizer" / "model.safetensors").write_bytes(b"ok")
            ref_wav = root / "ref.wav"
            _write_test_wav(ref_wav)

            gen_closed = False
            interrupt_flag = {"first": True}
            rt_holder: list[runtime.VoiceRuntime] = []

            class _BaseStub:
                def create_voice_clone_prompt(self, **_kw: object) -> list[str]:
                    return ["p"]

            class _SlowStreamModel:
                model = _BaseStub()

                def generate_voice_clone_streaming(self, **_kw: object) -> object:
                    def _gen() -> object:
                        nonlocal gen_closed
                        try:
                            if interrupt_flag["first"]:
                                res = rt_holder[0].interrupt_tts()
                                assert res["interrupted"] is True
                            yield np.full(1200, 0.2, dtype=np.float32), 24000, {}
                            yield np.full(1200, 0.2, dtype=np.float32), 24000, {}
                            yield np.full(1200, 0.2, dtype=np.float32), 24000, {}
                        finally:
                            gen_closed = True

                    return _gen()

            gate = tts_gate.TTSCancelGate()
            rt = runtime.VoiceRuntime(
                allowed_roots=[root],
                tts_loader=lambda _d, _cv: (_SlowStreamModel(), True, "rocm-graph"),
                tts_gate=gate,
            )
            rt_holder.append(rt)

            with self.assertRaises(HTTPException) as ctx:
                rt.prepare_stream(str(tts_dir), "首块被打断", str(ref_wav), "台词", "zh", 4)
            self.assertEqual(ctx.exception.status_code, 499)
            self.assertTrue(gen_closed)
            # Lock must be completely released after 499 abort.
            self.assertTrue(gate.lock.acquire(blocking=False))
            gate.lock.release()

            # 3. Mid-stream interrupt aborts cooperative iterator before remaining chunks and releases TTS lock.
            gen_closed = False
            interrupt_flag["first"] = False
            _sr, _dev, chunk_iter, cleanup = rt.prepare_stream(str(tts_dir), "中途打断", str(ref_wav), "台词", "zh", 4)
            first_chunk = next(chunk_iter)
            self.assertGreater(len(first_chunk), 0)
            int_res = rt.interrupt_tts()
            self.assertTrue(int_res["interrupted"])
            remaining = list(chunk_iter)
            if cleanup is not None:
                cleanup()
            self.assertEqual(remaining, [])
            self.assertTrue(gen_closed)
            self.assertTrue(gate.lock.acquire(blocking=False))
            gate.lock.release()

    def test_locked_stream_iterator_close_during_active_gpu_step_does_not_release_lock_early(self) -> None:
        import numpy as np

        lock = threading.Lock()
        lock.acquire()
        entered_step = threading.Event()
        release_step = threading.Event()
        gen_closed = False
        on_close_hits = 0

        def _slow_gpu_gen() -> object:
            nonlocal gen_closed
            try:
                entered_step.set()
                release_step.wait(timeout=3.0)
                yield np.full(1200, 0.1, dtype=np.float32), 24000, {}
                yield np.full(1200, 0.2, dtype=np.float32), 24000, {}
            finally:
                gen_closed = True

        def _on_close() -> None:
            nonlocal on_close_hits
            on_close_hits += 1

        it = stream_iterator.LockedStreamIterator(lock, _slow_gpu_gen(), b"", on_close=_on_close)
        worker_err: list[BaseException] = []

        def _worker() -> None:
            try:
                list(it)
            except BaseException as exc:
                worker_err.append(exc)

        t = threading.Thread(target=_worker)
        t.start()
        self.assertTrue(entered_step.wait(timeout=2.0))

        # Simulate Starlette BackgroundTask calling close() from another thread while worker is inside GPU step.
        it.close()
        # CRITICAL P0-1 invariant: _tts_lock MUST remain held while worker is still inside the generator!
        self.assertFalse(lock.acquire(blocking=False))
        self.assertFalse(gen_closed)
        self.assertEqual(on_close_hits, 0)

        # Once worker finishes the in-flight GPU step, __next__() observes close request, closes gen, and releases lock.
        release_step.set()
        t.join(timeout=3.0)
        self.assertFalse(t.is_alive())
        self.assertEqual(worker_err, [])
        self.assertTrue(gen_closed)
        self.assertEqual(on_close_hits, 1)
        self.assertTrue(lock.acquire(blocking=False))
        lock.release()

    def test_custom_voice_detection_validation_sampling_rms_and_fast_graph_predictor(self) -> None:
        import io
        import json
        import tempfile

        import numpy as np
        import soundfile as sf
        import torch

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            # 1. Dual-slot custom_voice model with model-meta.json driving defaultSpeaker & per-speaker sampling.
            cv_dir = root / "voice_2slot"
            (cv_dir / "speech_tokenizer").mkdir(parents=True)
            (cv_dir / "config.json").write_text(
                json.dumps(
                    {
                        "tts_model_type": "custom_voice",
                        "talker_config": {
                            "spk_id": {
                                "alpha_slot": 3000,
                                "beta_slot": 3001,
                            }
                        },
                    }
                ),
                encoding="utf-8",
            )
            (cv_dir / "model-meta.json").write_text(
                json.dumps(
                    {
                        "defaultSpeaker": "beta_slot",
                        "speakerSampling": {
                            "beta_slot": {
                                "temperature": 0.68,
                                "topP": 0.88,
                                "topK": 30,
                                "repetitionPenalty": 1.05,
                            },
                            "alpha_slot": {
                                "temperature": 0.74,
                                "topP": 0.90,
                                "topK": 38,
                                "repetitionPenalty": 1.06,
                            },
                        },
                    }
                ),
                encoding="utf-8",
            )
            (cv_dir / "model.safetensors").write_bytes(b"ok")
            (cv_dir / "speech_tokenizer" / "model.safetensors").write_bytes(b"ok")

            # 2. Custom_voice model WITHOUT model-meta.json -> neutral default sampling & sorted first speaker.
            nometa_dir = root / "voice_nometa"
            (nometa_dir / "speech_tokenizer").mkdir(parents=True)
            (nometa_dir / "config.json").write_text(
                json.dumps(
                    {
                        "tts_model_type": "custom_voice",
                        "talker_config": {"spk_id": {"zeta_voice": 3001, "delta_voice": 3000}},
                    }
                ),
                encoding="utf-8",
            )
            (nometa_dir / "model.safetensors").write_bytes(b"ok")
            (nometa_dir / "speech_tokenizer" / "model.safetensors").write_bytes(b"ok")

            # 3. Custom_voice model with EMPTY spk_id -> must be rejected with HTTP 400.
            empty_spk_dir = root / "voice_empty_spk"
            (empty_spk_dir / "speech_tokenizer").mkdir(parents=True)
            (empty_spk_dir / "config.json").write_text(
                json.dumps({"tts_model_type": "custom_voice", "talker_config": {"spk_id": {}}}),
                encoding="utf-8",
            )
            (empty_spk_dir / "model.safetensors").write_bytes(b"ok")
            (empty_spk_dir / "speech_tokenizer" / "model.safetensors").write_bytes(b"ok")

            # 4. Base voice-cloning model directory.
            base_dir = root / "qwen3_base"
            (base_dir / "speech_tokenizer").mkdir(parents=True)
            (base_dir / "config.json").write_text(json.dumps({"tts_model_type": "base"}), encoding="utf-8")
            (base_dir / "model.safetensors").write_bytes(b"ok")
            (base_dir / "speech_tokenizer" / "model.safetensors").write_bytes(b"ok")

            meta = tts_config.inspect_tts_model_config(cv_dir)
            self.assertEqual(meta.model_type, "custom_voice")
            self.assertEqual(meta.spk_ids, {"alpha_slot": 3000, "beta_slot": 3001})
            self.assertEqual(meta.default_speaker, "beta_slot")
            self.assertEqual(tts_config.resolve_custom_voice_speaker("", meta.spk_ids, meta.default_speaker), "beta_slot")
            self.assertEqual(tts_config.resolve_custom_voice_speaker("unknown", meta.spk_ids, meta.default_speaker), "beta_slot")
            self.assertEqual(tts_config.resolve_custom_voice_speaker("ALPHA_SLOT", meta.spk_ids, meta.default_speaker), "alpha_slot")
            self.assertEqual(tts_config.resolve_custom_voice_speaker("", {"zeta": 1, "alpha": 2}, ""), "alpha")
            self.assertEqual(tts_config.resolve_custom_voice_speaker("any", {}, "beta_slot"), "")

            # Verify dynamic max_new_tokens clamping bounds: short -> 160, mid -> int(len*8)+64, 60-80 chars ample, overlong -> 720.
            self.assertEqual(tts_config.custom_voice_max_new_tokens("短句"), constants.CUSTOM_VOICE_MIN_NEW_TOKENS)
            self.assertEqual(tts_config.custom_voice_max_new_tokens("短句"), 160)
            mid_text = "今天风很轻，我们慢慢聊一会儿吧，顺便看看晚霞。"
            self.assertEqual(
                tts_config.custom_voice_max_new_tokens(mid_text),
                min(720, max(160, int(len(mid_text) * 8.0) + 64)),
            )
            self.assertEqual(tts_config.custom_voice_max_new_tokens("长" * 60), 544)
            self.assertEqual(tts_config.custom_voice_max_new_tokens("长" * 80), 704)
            self.assertEqual(tts_config.custom_voice_max_new_tokens("长" * 120), constants.CUSTOM_VOICE_MAX_NEW_TOKENS)
            self.assertEqual(tts_config.custom_voice_max_new_tokens("长" * 120), 720)

            # Verify stream loudness gain bounds [0.5, 4.0].
            quiet_chunk = (0.005 * np.cos(np.linspace(0.0, 10.0 * np.pi, 4800, dtype=np.float32))).astype(np.float32)
            loud_chunk = (0.50 * np.cos(np.linspace(0.0, 10.0 * np.pi, 4800, dtype=np.float32))).astype(np.float32)
            self.assertAlmostEqual(audio_dsp.compute_stream_loudness_gain(quiet_chunk, 24000), 4.0, places=4)
            self.assertAlmostEqual(audio_dsp.compute_stream_loudness_gain(loud_chunk, 24000), 0.5, places=4)

            batch_calls: list[dict[str, object]] = []
            stream_calls: list[dict[str, object]] = []
            loaded_models: list[tuple[Path, object, bool]] = []
            fast_mode = {"enabled": True}

            class _FakeTalkerCfg:
                def __init__(self, spk_map: dict[str, int]) -> None:
                    self.spk_id = dict(spk_map)
                    # Intentionally omit one key to verify defensive spk_is_dialect backfill.
                    self.spk_is_dialect: dict[str, object] | None = None

            class _FakeCustomVoiceModel:
                def __init__(self, spk_map: dict[str, int], *, fast_graph: bool) -> None:
                    talker_cfg = _FakeTalkerCfg(spk_map)
                    inner = type("_Inner", (), {"config": type("_Cfg", (), {"talker_config": talker_cfg})()})()
                    if fast_graph:
                        self.model = type("_BaseWrap", (), {"model": inner})()
                    else:
                        self.model = inner
                    self.talker_cfg = talker_cfg

                def generate_custom_voice(self, **kw: object) -> tuple[list[np.ndarray], int]:
                    batch_calls.append(dict(kw))
                    sil = np.zeros(3600, dtype=np.float32)
                    t = np.linspace(0.0, 20.0 * np.pi, 7200, dtype=np.float32)
                    voice = (0.025 * np.cos(t)).astype(np.float32)
                    return [np.concatenate([sil, voice])], 24000

                def generate_custom_voice_streaming(self, **kw: object) -> object:
                    stream_calls.append(dict(kw))
                    t = np.linspace(0.0, 10.0 * np.pi, 2400, dtype=np.float32)
                    # Chunk 0: pure silence (skipped).
                    yield np.zeros(1200, dtype=np.float32), 24000, {}
                    # Chunk 1: quiet speech (0.025 cosine -> RMS ~ 0.0177 -> gain ~ 4.0 capped).
                    yield (0.025 * np.cos(t)).astype(np.float32), 24000, {}
                    # Chunk 2: same quiet level (must receive identical gain without chunk-boundary step).
                    yield (0.025 * np.cos(t)).astype(np.float32), 24000, {}
                    # Chunk 3: loud transient spike (0.60 * gain > 1.0 -> must soft-limit below peak_db=-1.0 & 0.999).
                    yield (0.60 * np.cos(t)).astype(np.float32), 24000, {}

            def inject_tts_loader(model_path: Path, is_custom: bool) -> tuple[object, bool, str]:
                cfg_meta = tts_config.inspect_tts_model_config(model_path)
                is_fast = fast_mode["enabled"]
                inst = _FakeCustomVoiceModel(cfg_meta.spk_ids, fast_graph=is_fast)
                loaded_models.append((model_path, inst, is_custom))
                return inst, is_fast, ("rocm-graph" if is_fast else "cpu")

            app = server.create_app(
                expected_token="tok-cv",
                allowed_roots=[root],
                tts_loader=inject_tts_loader,
            )
            client = TestClient(app)
            headers = {"Authorization": "Bearer tok-cv"}

            # Base model without refAudioPath MUST still return HTTP 400 on both endpoints.
            r_base_syn = client.post(
                "/tts/synthesize",
                headers=headers,
                json={"modelDir": str(base_dir), "text": "基础克隆缺参考音"},
            )
            self.assertEqual(r_base_syn.status_code, 400)
            self.assertIn("refAudioPath", r_base_syn.json().get("detail", ""))

            r_base_stream = client.post(
                "/tts/stream",
                headers=headers,
                json={"modelDir": str(base_dir), "text": "基础流式缺参考音", "refAudioPath": ""},
            )
            self.assertEqual(r_base_stream.status_code, 400)

            # Empty spk_id custom_voice model MUST return HTTP 400 on both endpoints.
            for ep in ("/tts/synthesize", "/tts/stream"):
                r_empty = client.post(
                    ep,
                    headers=headers,
                    json={"modelDir": str(empty_spk_dir), "text": "无音色槽"},
                )
                self.assertEqual(r_empty.status_code, 400, r_empty.text)
                self.assertIn("spk_id", r_empty.json().get("detail", ""))

            # Default speaker resolved from model-meta.json ("beta_slot") on mid_text.
            r_default = client.post(
                "/tts/synthesize",
                headers=headers,
                json={"modelDir": str(cv_dir), "text": mid_text, "language": "zh"},
            )
            self.assertEqual(r_default.status_code, 200, r_default.text)
            wav_default, sr_default = sf.read(io.BytesIO(r_default.content), dtype="float32")
            self.assertEqual(sr_default, 24000)
            self.assertEqual(wav_default.size, 720 + 7200)
            self.assertGreater(float(np.max(np.abs(wav_default))), 0.05)
            self.assertLessEqual(float(np.max(np.abs(wav_default))), 0.999)

            # Verify defensive talker_config.spk_is_dialect backfill ran during _ensure_tts_loaded_locked.
            self.assertEqual(len(loaded_models), 1)
            cv_inst = loaded_models[0][1]
            self.assertEqual(cv_inst.talker_cfg.spk_is_dialect, {"alpha_slot": False, "beta_slot": False})

            # Hot-path metadata cache: subsequent request for the same loaded modelDir must NOT re-read config.json.
            long_text = "今天阳光很好，风也很温柔呀！" * 5
            with mock.patch.object(
                tts_model_store,
                "inspect_tts_model_config",
                side_effect=AssertionError("hot path must reuse cached model metadata"),
            ):
                r_alpha = client.post(
                    "/tts/synthesize",
                    headers=headers,
                    json={
                        "modelDir": str(cv_dir),
                        "text": long_text,
                        "language": "zh",
                        "speaker": "alpha_slot",
                    },
                )
                self.assertEqual(r_alpha.status_code, 200, r_alpha.text)

                # Streaming endpoint with fast_graph applies bounded gain + peak soft-limit consistently across chunks.
                r_stream = client.post(
                    "/tts/stream",
                    headers=headers,
                    json={
                        "modelDir": str(cv_dir),
                        "text": mid_text,
                        "language": "zh",
                        "speaker": "alpha_slot",
                        "chunkSize": 6,
                    },
                )
                self.assertEqual(r_stream.status_code, 200, r_stream.text)
                self.assertEqual(r_stream.headers.get("X-Sample-Rate"), "24000")

            pcm_samples = np.frombuffer(r_stream.content, dtype="<i2").astype(np.float32) / 32768.0
            self.assertEqual(pcm_samples.size, 2400 * 3)
            chunk1 = pcm_samples[:2400]
            chunk2 = pcm_samples[2400:4800]
            chunk3 = pcm_samples[4800:]
            rms1 = float(np.sqrt(np.mean(chunk1**2)))
            rms2 = float(np.sqrt(np.mean(chunk2**2)))
            # Quiet 0.025 cosine (RMS 0.0177) boosted by bounded gain 4.0 -> RMS ~ 0.0707; chunk1 == chunk2 (no step).
            self.assertGreater(rms1, 0.06)
            self.assertAlmostEqual(rms1, rms2, places=3)
            # Loud chunk3 (0.60 * 4.0 = 2.40) soft-limited below peak_db=-1.0 (0.8913) and 0.999 clip.
            peak_lin = float(10.0 ** (constants.CUSTOM_VOICE_NORMALIZE_PEAK_DB / 20.0))
            self.assertLessEqual(float(np.max(np.abs(chunk3))), peak_lin + 0.002)
            self.assertLessEqual(float(np.max(np.abs(chunk3))), 0.999)

            # Model without model-meta.json resolves sorted first speaker ("delta_voice") + neutral defaults.
            r_nometa = client.post(
                "/tts/synthesize",
                headers=headers,
                json={"modelDir": str(nometa_dir), "text": "你好", "language": "zh"},
            )
            self.assertEqual(r_nometa.status_code, 200, r_nometa.text)

            # Streaming endpoint fallback when NOT fast_graph -> generate_custom_voice via shared eager path.
            fast_mode["enabled"] = False
            r_stream_eager = client.post(
                "/tts/stream",
                headers=headers,
                json={"modelDir": str(cv_dir), "text": "非快图回退", "language": "zh"},
            )
            self.assertEqual(r_stream_eager.status_code, 200, r_stream_eager.text)
            self.assertGreater(len(r_stream_eager.content), 0)

            self.assertEqual(len(batch_calls), 4)
            default_kw, alpha_kw, nometa_kw, eager_stream_kw = batch_calls
            self.assertEqual(default_kw["speaker"], "beta_slot")
            self.assertIsNone(default_kw["instruct"])
            self.assertEqual(default_kw["language"], "Chinese")
            self.assertTrue(default_kw["non_streaming_mode"])
            self.assertTrue(default_kw["do_sample"])
            self.assertAlmostEqual(float(default_kw["temperature"]), 0.68, places=4)
            self.assertAlmostEqual(float(default_kw["top_p"]), 0.88, places=4)
            self.assertEqual(default_kw["top_k"], 30)
            self.assertAlmostEqual(float(default_kw["repetition_penalty"]), 1.05, places=4)
            self.assertEqual(default_kw["max_new_tokens"], min(720, max(160, int(len(mid_text) * 8.0) + 64)))

            self.assertEqual(alpha_kw["speaker"], "alpha_slot")
            self.assertIsNone(alpha_kw["instruct"])
            self.assertAlmostEqual(float(alpha_kw["temperature"]), 0.74, places=4)
            self.assertAlmostEqual(float(alpha_kw["top_p"]), 0.90, places=4)
            self.assertEqual(alpha_kw["top_k"], 38)
            self.assertAlmostEqual(float(alpha_kw["repetition_penalty"]), 1.06, places=4)
            self.assertEqual(alpha_kw["max_new_tokens"], min(720, max(160, int(len(long_text) * 8.0) + 64)))

            self.assertEqual(nometa_kw["speaker"], "delta_voice")
            self.assertIsNone(nometa_kw["instruct"])
            self.assertAlmostEqual(float(nometa_kw["temperature"]), constants.CUSTOM_VOICE_DEFAULT_TEMPERATURE, places=4)
            self.assertAlmostEqual(float(nometa_kw["top_p"]), constants.CUSTOM_VOICE_DEFAULT_TOP_P, places=4)
            self.assertEqual(nometa_kw["top_k"], constants.CUSTOM_VOICE_DEFAULT_TOP_K)
            self.assertEqual(nometa_kw["max_new_tokens"], 160)

            self.assertEqual(eager_stream_kw["speaker"], "beta_slot")
            self.assertIsNone(eager_stream_kw["instruct"])

            self.assertEqual(len(stream_calls), 1)
            sc = stream_calls[0]
            self.assertEqual(sc["speaker"], "alpha_slot")
            self.assertIsNone(sc["instruct"])
            self.assertEqual(sc["language"], "Chinese")
            self.assertTrue(sc["non_streaming_mode"])
            self.assertTrue(sc["do_sample"])
            self.assertEqual(sc["chunk_size"], 6)
            self.assertAlmostEqual(float(sc["temperature"]), 0.74, places=4)
            self.assertAlmostEqual(float(sc["top_p"]), 0.90, places=4)
            self.assertEqual(sc["top_k"], 38)
            self.assertAlmostEqual(float(sc["repetition_penalty"]), 1.06, places=4)
            self.assertEqual(sc["max_new_tokens"], min(720, max(160, int(len(mid_text) * 8.0) + 64)))

            # Verify _build_fast_graph_tts passes custom_voice PredictorGraph params before capture()
            # while leaving base defaults intact.
            pred_inits: list[dict[str, object]] = []

            class _StubPredGraph:
                def __init__(self, *_a: object, **kw: object) -> None:
                    self.captured = False
                    self.temperature = kw.get("temperature")
                    self.top_p = kw.get("top_p")
                    self.top_k = kw.get("top_k")
                    pred_inits.append(dict(kw))

                def capture(self, num_warmup: int = 1) -> None:
                    self.captured = True

            class _StubTalkerGraph:
                def __init__(self, *_a: object, **_kw: object) -> None:
                    pass

                def capture(self, prefill_len: int = 128, num_warmup: int = 1) -> None:
                    pass

            class _StubFastModel:
                def __init__(self, **kw: object) -> None:
                    self.predictor_graph = kw["predictor_graph"]
                    self.talker_graph = kw["talker_graph"]
                    self._warmed_up = False

            class _StubBase:
                class model:
                    class config:
                        class talker_config:
                            hidden_size = 2048

                    class talker:
                        model = object()

                        class code_predictor:
                            class model:
                                config = object()

            fake_fq = type("faster_qwen3_tts", (), {"FasterQwen3TTS": _StubFastModel})
            fake_pg = type("faster_qwen3_tts.predictor_graph", (), {"PredictorGraph": _StubPredGraph})
            fake_tg = type("faster_qwen3_tts.talker_graph", (), {"TalkerGraph": _StubTalkerGraph})

            with (
                mock.patch.dict(
                    sys.modules,
                    {
                        "faster_qwen3_tts": fake_fq,
                        "faster_qwen3_tts.predictor_graph": fake_pg,
                        "faster_qwen3_tts.talker_graph": fake_tg,
                    },
                ),
                mock.patch.object(tts_loader, "load_qwen_tts_to_device", return_value=_StubBase()),
            ):
                m_cv = tts_loader.build_fast_graph_tts(cv_dir, "cpu", torch.float32, is_custom_voice=True)
                m_base = tts_loader.build_fast_graph_tts(base_dir, "cpu", torch.float32, is_custom_voice=False)

            self.assertTrue(m_cv.predictor_graph.captured)
            self.assertTrue(m_base.predictor_graph.captured)
            self.assertEqual(len(pred_inits), 2)
            self.assertAlmostEqual(float(pred_inits[0]["temperature"]), 0.60, places=4)
            self.assertAlmostEqual(float(pred_inits[0]["top_p"]), 0.85, places=4)
            self.assertEqual(pred_inits[0]["top_k"], 25)
            self.assertAlmostEqual(float(pred_inits[1]["temperature"]), constants.FAST_GRAPH_PREDICTOR_TEMPERATURE, places=4)
            self.assertAlmostEqual(float(pred_inits[1]["top_p"]), constants.FAST_GRAPH_PREDICTOR_TOP_P, places=4)
            self.assertEqual(pred_inits[1]["top_k"], constants.FAST_GRAPH_PREDICTOR_TOP_K)

    def test_warmup_cpu_dummy_inference_and_gpu_custom_voice_primer(self) -> None:
        import json
        import tempfile

        import numpy as np

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            cv_dir = root / "cv_model"
            (cv_dir / "speech_tokenizer").mkdir(parents=True)
            (cv_dir / "config.json").write_text(
                json.dumps(
                    {
                        "tts_model_type": "custom_voice",
                        "talker_config": {
                            "spk_id": {"slot_a": 3000, "slot_b": 3001}
                        },
                    }
                ),
                encoding="utf-8",
            )
            (cv_dir / "model-meta.json").write_text(
                json.dumps({"defaultSpeaker": "slot_b"}),
                encoding="utf-8",
            )
            (cv_dir / "model.safetensors").write_bytes(b"ok")
            (cv_dir / "speech_tokenizer" / "model.safetensors").write_bytes(b"ok")

            stt_dir = root / "stt_model"
            stt_dir.mkdir()
            (stt_dir / "model.int8.onnx").write_bytes(b"ok")
            (stt_dir / "tokens.txt").write_text("a 0\n", encoding="utf-8")

            turn_file = root / "smart-turn.onnx"
            turn_file.write_bytes(b"ok")

            turn_runs: list[tuple[str, tuple[int, ...], str]] = []
            stt_runs: list[tuple[int, int, str]] = []
            cv_prime_calls: list[dict[str, object]] = []
            cv_prime_closed = 0

            class _InputMeta:
                name = "input_features"

            class _FakeTurnSession:
                def get_inputs(self) -> list[_InputMeta]:
                    return [_InputMeta()]

                def run(self, _outputs: object, feed: dict[str, np.ndarray]) -> list[np.ndarray]:
                    for k, arr in feed.items():
                        turn_runs.append((k, tuple(arr.shape), str(arr.dtype)))
                    return [np.array([[0.1]], dtype=np.float32)]

            class _FakeStream:
                def __init__(self) -> None:
                    self.sr = 0
                    self.samples = 0
                    self.dtype = ""

                def accept_waveform(self, sr: int, wav: np.ndarray) -> None:
                    self.sr = sr
                    self.samples = int(wav.size)
                    self.dtype = str(wav.dtype)

            class _FakeRecognizer:
                def create_stream(self) -> _FakeStream:
                    return _FakeStream()

                def decode_streams(self, streams: list[_FakeStream]) -> None:
                    for s in streams:
                        stt_runs.append((s.sr, s.samples, s.dtype))

            class _FakeCustomFastModel:
                def generate_custom_voice_streaming(self, **kw: object) -> object:
                    cv_prime_calls.append(dict(kw))

                    class _Gen:
                        def __iter__(self) -> object:
                            return self

                        def __next__(self) -> tuple[object, int, dict[str, object]]:
                            return np.zeros(480, dtype=np.float32), 24000, {}

                        def close(self) -> None:
                            nonlocal cv_prime_closed
                            cv_prime_closed += 1

                    return _Gen()

            app = server.create_app(
                expected_token="tok-cv-warm",
                allowed_roots=[root],
                tts_loader=lambda _d, _cv: (_FakeCustomFastModel(), True, "rocm-graph"),
                stt_loader=lambda _d, _l: _FakeRecognizer(),
                turn_loader=lambda _p: _FakeTurnSession(),
            )
            client = TestClient(app)

            # Even if a legacy/out-of-root refAudioPath is passed alongside a custom_voice model,
            # /warmup MUST ignore it instead of rejecting with HTTP 400.
            resp1 = client.post(
                "/warmup",
                headers={"Authorization": "Bearer tok-cv-warm"},
                json={
                    "ttsModelDir": str(cv_dir),
                    "ttsSpeaker": "slot_a",
                    "refAudioPath": str(root.parent / "outside_ignored.wav"),
                    "sttModelDir": str(stt_dir),
                    "sttLanguage": "zh",
                    "turnModelPath": str(turn_file),
                },
            )
            self.assertEqual(resp1.status_code, 200, resp1.text)
            body1 = resp1.json()
            self.assertTrue(body1["ok"], body1)
            self.assertTrue(body1["warmed"]["tts"])
            self.assertTrue(body1["warmed"]["customVoice"])
            self.assertFalse(body1["warmed"]["clonePrompt"])
            self.assertTrue(body1["warmed"]["stt"])
            self.assertTrue(body1["warmed"]["turn"])

            # Repeat warmup must be idempotent: skip duplicate CPU dummy runs and GPU primer.
            resp2 = client.post(
                "/warmup",
                headers={"Authorization": "Bearer tok-cv-warm"},
                json={
                    "ttsModelDir": str(cv_dir),
                    "ttsSpeaker": "slot_a",
                    "sttModelDir": str(stt_dir),
                    "sttLanguage": "zh",
                    "turnModelPath": str(turn_file),
                },
            )
            self.assertEqual(resp2.status_code, 200)
            self.assertTrue(resp2.json()["warmed"]["customVoice"])

            self.assertEqual(turn_runs, [("input_features", (1, 80, 800), "float32")])
            self.assertEqual(stt_runs, [(16000, 6400, "float32")])
            self.assertEqual(len(cv_prime_calls), 1)
            self.assertEqual(cv_prime_closed, 1)
            prime_kw = cv_prime_calls[0]
            self.assertEqual(prime_kw["text"], "热身。")
            self.assertEqual(prime_kw["speaker"], "slot_a")
            self.assertEqual(prime_kw["language"], "Chinese")
            self.assertIsNone(prime_kw["instruct"])
            self.assertEqual(prime_kw["max_new_tokens"], 4)
            self.assertTrue(prime_kw["non_streaming_mode"])

            # Non-fast-graph custom_voice warmup falls back to generate_custom_voice (using defaultSpeaker from model-meta.json),
            # and CPU dummy inference errors only log warnings without failing warmup.
            eager_prime_calls: list[dict[str, object]] = []

            class _FakeCustomEagerModel:
                def generate_custom_voice(self, **kw: object) -> tuple[list[np.ndarray], int]:
                    eager_prime_calls.append(dict(kw))
                    return [np.zeros(480, dtype=np.float32)], 24000

            class _FailingDummyTurn:
                def get_inputs(self) -> list[_InputMeta]:
                    return [_InputMeta()]

                def run(self, *_a: object, **_kw: object) -> object:
                    raise RuntimeError("ort warm boom")

            class _FailingDummySTT:
                def create_stream(self) -> object:
                    raise RuntimeError("stt warm boom")

            app_eager = server.create_app(
                expected_token="tok-eager",
                allowed_roots=[root],
                tts_loader=lambda _d, _cv: (_FakeCustomEagerModel(), False, "cpu"),
                stt_loader=lambda _d, _l: _FailingDummySTT(),
                turn_loader=lambda _p: _FailingDummyTurn(),
            )
            eager_client = TestClient(app_eager)
            res_eager_http = eager_client.post(
                "/warmup",
                headers={"Authorization": "Bearer tok-eager"},
                json={
                    "ttsModelDir": str(cv_dir),
                    "sttModelDir": str(stt_dir),
                    "sttLanguage": "zh",
                    "turnModelPath": str(turn_file),
                },
            )
            self.assertEqual(res_eager_http.status_code, 200, res_eager_http.text)
            res_eager = res_eager_http.json()
            self.assertTrue(res_eager["ok"], res_eager)
            self.assertTrue(res_eager["warmed"]["tts"])
            self.assertTrue(res_eager["warmed"]["customVoice"])
            self.assertTrue(res_eager["warmed"]["stt"])
            self.assertTrue(res_eager["warmed"]["turn"])
            self.assertEqual(len(eager_prime_calls), 1)
            self.assertEqual(eager_prime_calls[0]["speaker"], "slot_b")
            self.assertIsNone(eager_prime_calls[0]["instruct"])
            self.assertEqual(eager_prime_calls[0]["text"], "热身。")
            self.assertEqual(eager_prime_calls[0]["max_new_tokens"], 4)

            # Active TTS waiter queued during custom_voice warmup causes primer to yield immediately.
            yield_prime_calls = 0
            yield_user_calls = 0
            cv_in_load = threading.Event()
            cv_release_load = threading.Event()

            class _YieldCustomModel:
                def generate_custom_voice_streaming(self, **kw: object) -> object:
                    nonlocal yield_prime_calls, yield_user_calls
                    if kw.get("text") == "热身。":
                        yield_prime_calls += 1
                    else:
                        yield_user_calls += 1
                    return iter([(np.full(480, 0.2, dtype=np.float32), 24000, {})])

            def _blocking_cv_load(_d: Path, _cv: bool) -> tuple[object, bool, str]:
                cv_in_load.set()
                cv_release_load.wait(timeout=3.0)
                return _YieldCustomModel(), True, "rocm-graph"

            gate_yield = tts_gate.TTSCancelGate()
            rt_yield = runtime.VoiceRuntime(
                allowed_roots=[root], tts_loader=_blocking_cv_load, tts_gate=gate_yield
            )
            warm_res_box: dict[str, object] = {}

            def _run_cv_warm() -> None:
                warm_res_box["res"] = rt_yield.warmup(tts_model_dir=str(cv_dir))

            def _run_cv_live() -> None:
                _s, _d, it_live, clean_live = rt_yield.prepare_stream(str(cv_dir), "实时请求", "", "", "zh", 4)
                next(it_live)
                if clean_live is not None:
                    clean_live()

            t_cv_w = threading.Thread(target=_run_cv_warm)
            t_cv_w.start()
            self.assertTrue(cv_in_load.wait(timeout=2.0))
            t_cv_u = threading.Thread(target=_run_cv_live)
            t_cv_u.start()
            for _ in range(100):
                if gate_yield.pending_waiters() > 0:
                    break
                threading.Event().wait(0.01)
            self.assertGreater(gate_yield.pending_waiters(), 0)
            cv_release_load.set()
            t_cv_w.join(timeout=3.0)
            t_cv_u.join(timeout=3.0)

            res_yield = warm_res_box["res"]
            assert isinstance(res_yield, dict)
            self.assertTrue(res_yield["ok"])
            self.assertTrue(res_yield["warmed"]["tts"])
            self.assertFalse(res_yield["warmed"]["customVoice"])
            self.assertEqual(yield_prime_calls, 0)
            self.assertEqual(yield_user_calls, 1)

    def test_trailing_silence_guard_preserves_natural_pauses_and_min_voiced(self) -> None:
        import numpy as np

        sr = 24000
        voiced = (0.15 * np.sin(np.linspace(0.0, 20.0 * np.pi, int(sr * 0.4), dtype=np.float32))).astype(np.float32)
        pause_06s = np.zeros(int(sr * 0.6), dtype=np.float32)
        pause_10s = np.zeros(int(sr * 1.0), dtype=np.float32)

        # 1. Natural 0.6s and 1.0s pauses followed by resumed speech must NEVER trigger early stop.
        guard = audio_dsp.TrailingSilenceGuard(sr)
        for chunk in (voiced, pause_06s, voiced, pause_10s, voiced):
            out, triggered = guard.feed(chunk)
            self.assertFalse(triggered)
            self.assertFalse(guard.triggered)
            self.assertEqual(out.size, chunk.size)

        # 2. Sub-min_voiced_sec (<0.12s) brief sound followed by 2.0s silence must NOT trigger early stop.
        guard_short = audio_dsp.TrailingSilenceGuard(sr)
        brief_click = np.full(int(sr * 0.06), 0.1, dtype=np.float32)
        long_sil = np.zeros(int(sr * 2.0), dtype=np.float32)
        out_b, trig_b = guard_short.feed(brief_click)
        self.assertFalse(trig_b)
        self.assertEqual(out_b.size, brief_click.size)
        out_s, trig_s = guard_short.feed(long_sil)
        self.assertFalse(trig_s)
        self.assertEqual(out_s.size, long_sil.size)

        # 3. Single chunk containing 0.4s speech + 2.0s runaway silence trims cleanly to 0.4s + 0.18s tail.
        guard_single = audio_dsp.TrailingSilenceGuard(sr)
        combined = np.concatenate([voiced, long_sil])
        out_c, trig_c = guard_single.feed(combined)
        self.assertTrue(trig_c)
        self.assertTrue(guard_single.triggered)
        expected_keep = voiced.size + int(round(constants.TRAILING_SILENCE_KEEP_TAIL_SEC * sr))
        self.assertEqual(out_c.size, expected_keep)

        # Further chunks after trigger return empty immediately.
        out_after, trig_after = guard_single.feed(voiced)
        self.assertTrue(trig_after)
        self.assertEqual(out_after.size, 0)

    def test_streaming_trailing_silence_early_stop_lock_release_and_redacted_logs(self) -> None:
        import json
        import tempfile

        import numpy as np

        sr = 24000
        secret_text = "秘密私密对话原文SECRET_TOKEN_XYZ，这是一段测试长句用来验证六十到八十字的预算与流式尾静音早停不会泄露原文内容。"
        self.assertGreaterEqual(len(secret_text), 60)
        self.assertLessEqual(len(secret_text), 80)

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            cv_dir = root / "cv_model"
            (cv_dir / "speech_tokenizer").mkdir(parents=True)
            (cv_dir / "config.json").write_text(
                json.dumps(
                    {
                        "tts_model_type": "custom_voice",
                        "talker_config": {"spk_id": {"kui": 3000}},
                    }
                ),
                encoding="utf-8",
            )
            (cv_dir / "model.safetensors").write_bytes(b"ok")
            (cv_dir / "speech_tokenizer" / "model.safetensors").write_bytes(b"ok")

            pulled_chunks = 0
            gen_closed = False
            captured_kwargs: dict[str, object] = {}

            class _RunawayStreamModel:
                def generate_custom_voice_streaming(self, **kw: object) -> object:
                    captured_kwargs.update(kw)

                    def _gen() -> object:
                        nonlocal pulled_chunks, gen_closed
                        try:
                            # Chunk 1: 0.4s voiced speech.
                            pulled_chunks += 1
                            yield (0.12 * np.sin(np.linspace(0.0, 16.0 * np.pi, int(sr * 0.4), dtype=np.float32))).astype(np.float32), sr, {}
                            # Chunk 2: 0.6s natural pause (must continue).
                            pulled_chunks += 1
                            yield np.zeros(int(sr * 0.6), dtype=np.float32), sr, {}
                            # Chunk 3: 0.3s resumed speech (resets silence counter).
                            pulled_chunks += 1
                            yield (0.12 * np.sin(np.linspace(0.0, 12.0 * np.pi, int(sr * 0.3), dtype=np.float32))).astype(np.float32), sr, {}
                            # Chunks 4..12: runaway 0.4s silence blocks (should stop at 4th silence block = 1.6s).
                            for _ in range(9):
                                pulled_chunks += 1
                                yield np.zeros(int(sr * 0.4), dtype=np.float32), sr, {}
                        finally:
                            gen_closed = True

                    return _gen()

            gate = tts_gate.TTSCancelGate()
            rt = runtime.VoiceRuntime(
                allowed_roots=[root],
                tts_loader=lambda _d, _cv: (_RunawayStreamModel(), True, "rocm-graph"),
                tts_gate=gate,
            )

            with self.assertLogs("muxiaokui.voice", level="INFO") as logs:
                out_sr, _dev, chunk_iter, cleanup = rt.prepare_stream(
                    str(cv_dir), secret_text, "", "", "zh", 6, "kui"
                )
                self.assertEqual(out_sr, sr)
                chunks = list(chunk_iter)
                if cleanup is not None:
                    cleanup()
                # Also verify /tts/interrupt logs structured event.
                int_res = rt.interrupt_tts()
                self.assertFalse(int_res["interrupted"])

            # 60-80 char sentence must receive generous max_new_tokens (> 500, far above legacy 220).
            self.assertEqual(
                captured_kwargs.get("max_new_tokens"),
                min(720, max(160, int(len(secret_text) * 8.0) + 64)),
            )
            self.assertGreater(int(captured_kwargs["max_new_tokens"]), 500)
            # Generator must stop early after chunk 7 (3 speech/pause + 4*0.4s silence = 1.6s), never pulling all 12 chunks.
            self.assertEqual(pulled_chunks, 7)
            self.assertTrue(gen_closed)
            self.assertGreater(len(chunks), 0)
            # TTS lock must be released cleanly.
            self.assertTrue(gate.lock.acquire(blocking=False))
            gate.lock.release()

            joined_logs = "\n".join(logs.output)
            self.assertIn("event=tts_stream_done", joined_logs)
            self.assertIn("stopReason=trailing_silence", joined_logs)
            self.assertIn(f"chars={len(secret_text)}", joined_logs)
            self.assertIn("event=tts_interrupt", joined_logs)
            # Privacy invariant: raw spoken text must NEVER appear in logs.
            self.assertNotIn("SECRET_TOKEN_XYZ", joined_logs)
            self.assertNotIn("秘密私密对话原文", joined_logs)

            # Streaming near-ceiling voiced audio (no trailing silence) must emit stopReason=max_tokens_suspected.
            class _CeilingStreamModel:
                def generate_custom_voice_streaming(self, **kw: object) -> object:
                    max_tok = int(kw["max_new_tokens"])
                    total_samples = int(round((max_tok / 12.0) * 0.97 * sr))
                    half = total_samples // 2
                    t1 = np.linspace(0.0, 100.0 * np.pi, half, dtype=np.float32)
                    t2 = np.linspace(0.0, 100.0 * np.pi, total_samples - half, dtype=np.float32)
                    yield (0.15 * np.sin(t1)).astype(np.float32), sr, {}
                    yield (0.15 * np.sin(t2)).astype(np.float32), sr, {}

            rt_ceil = runtime.VoiceRuntime(
                allowed_roots=[root],
                tts_loader=lambda _d, _cv: (_CeilingStreamModel(), True, "rocm-graph"),
            )
            with self.assertLogs("muxiaokui.voice", level="INFO") as ceil_logs:
                _sr_c, _dev_c, it_c, clean_c = rt_ceil.prepare_stream(str(cv_dir), "流式天花板测试", "", "", "zh", 6, "kui")
                list(it_c)
                if clean_c is not None:
                    clean_c()
            ceil_joined = "\n".join(ceil_logs.output)
            self.assertIn("event=tts_stream_done", ceil_joined)
            self.assertIn("stopReason=max_tokens_suspected", ceil_joined)
            self.assertNotIn("流式天花板测试", ceil_joined)

    def test_batch_trailing_silence_trim_normal_tail_and_max_tokens_suspected_log(self) -> None:
        import io
        import json
        import tempfile

        import numpy as np
        import soundfile as sf

        sr = 24000
        voiced_05s = (0.15 * np.sin(np.linspace(0.0, 20.0 * np.pi, int(sr * 0.5), dtype=np.float32))).astype(np.float32)
        short_tail_05s = np.zeros(int(sr * 0.5), dtype=np.float32)
        long_tail_22s = np.zeros(int(sr * 2.2), dtype=np.float32)

        # Direct unit check of trim_trailing_silence:
        # 1. Normal 0.5s tail (<1.6s) is preserved intact.
        normal_wav = np.concatenate([voiced_05s, short_tail_05s])
        kept_wav, trimmed_normal = audio_dsp.trim_trailing_silence(normal_wav, sr)
        self.assertFalse(trimmed_normal)
        self.assertEqual(kept_wav.size, normal_wav.size)

        # 2. Runaway 2.2s tail (>=1.6s) is trimmed to speech + 0.18s natural tail.
        runaway_wav = np.concatenate([voiced_05s, long_tail_22s])
        cut_wav, trimmed_runaway = audio_dsp.trim_trailing_silence(runaway_wav, sr)
        self.assertTrue(trimmed_runaway)
        self.assertEqual(cut_wav.size, voiced_05s.size + int(round(constants.TRAILING_SILENCE_KEEP_TAIL_SEC * sr)))

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            cv_dir = root / "cv_model"
            (cv_dir / "speech_tokenizer").mkdir(parents=True)
            (cv_dir / "config.json").write_text(
                json.dumps(
                    {
                        "tts_model_type": "custom_voice",
                        "talker_config": {"spk_id": {"kui": 3000}},
                    }
                ),
                encoding="utf-8",
            )
            (cv_dir / "model.safetensors").write_bytes(b"ok")
            (cv_dir / "speech_tokenizer" / "model.safetensors").write_bytes(b"ok")

            mode = {"kind": "runaway"}

            class _BatchTestModel:
                def generate_custom_voice(self, **kw: object) -> tuple[list[np.ndarray], int]:
                    if mode["kind"] == "runaway":
                        return [np.concatenate([voiced_05s, long_tail_22s])], sr
                    if mode["kind"] == "normal":
                        return [np.concatenate([voiced_05s, short_tail_05s])], sr
                    # Near-ceiling continuous voiced audio (~98% of max_new_tokens / 12Hz) triggers max_tokens_suspected.
                    max_tok = int(kw["max_new_tokens"])
                    samples = int(round((max_tok / 12.0) * 0.98 * sr))
                    t = np.linspace(0.0, 200.0 * np.pi, samples, dtype=np.float32)
                    return [(0.15 * np.sin(t)).astype(np.float32)], sr

            rt = runtime.VoiceRuntime(
                allowed_roots=[root],
                tts_loader=lambda _d, _cv: (_BatchTestModel(), False, "cpu"),
            )

            # A. Batch runaway trailing silence -> trimmed + WARNING stopReason=trailing_silence, no text leaked.
            with self.assertLogs("muxiaokui.voice", level="INFO") as logs_runaway:
                wav_bytes, out_sr, dur_ms, _inf, _dev = rt.synthesize(str(cv_dir), "绝密批量正文A", language="zh")
            self.assertEqual(out_sr, sr)
            audio_a, _ = sf.read(io.BytesIO(wav_bytes), dtype="float32")
            self.assertEqual(audio_a.size, voiced_05s.size + int(round(constants.TRAILING_SILENCE_KEEP_TAIL_SEC * sr)))
            self.assertLess(dur_ms, 800)
            out_a = "\n".join(logs_runaway.output)
            self.assertIn("event=tts_synth_done", out_a)
            self.assertIn("stopReason=trailing_silence", out_a)
            self.assertNotIn("绝密批量正文A", out_a)

            # B. Batch normal short tail -> untouched + INFO stopReason=eos.
            mode["kind"] = "normal"
            with self.assertLogs("muxiaokui.voice", level="INFO") as logs_normal:
                wav_b, _sr, _dur_b, _inf_b, _dev_b = rt.synthesize(str(cv_dir), "普通短尾句", language="zh")
            audio_b, _ = sf.read(io.BytesIO(wav_b), dtype="float32")
            self.assertEqual(audio_b.size, normal_wav.size)
            out_b = "\n".join(logs_normal.output)
            self.assertIn("stopReason=eos", out_b)
            self.assertNotIn("普通短尾句", out_b)

            # C. Batch near max_new_tokens ceiling without trailing silence -> WARNING stopReason=max_tokens_suspected.
            mode["kind"] = "ceiling"
            with self.assertLogs("muxiaokui.voice", level="INFO") as logs_ceil:
                rt.synthesize(str(cv_dir), "撞天花板测试", language="zh")
            out_c = "\n".join(logs_ceil.output)
            self.assertIn("stopReason=max_tokens_suspected", out_c)
            self.assertNotIn("撞天花板测试", out_c)

    def test_role_isolation_cpu_and_tts_modes(self) -> None:
        import io
        import tempfile

        import numpy as np
        import soundfile as sf

        def _forbid_loader(*_args: object, **_kwargs: object) -> object:
            raise AssertionError("forbidden cross-role loader invoked")

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            tts_dir = root / "tts_model"
            (tts_dir / "speech_tokenizer").mkdir(parents=True)
            (tts_dir / "config.json").write_text('{"tts_model_type":"custom_voice","talker_config":{"spk_id":{"kui":3000}}}', encoding="utf-8")
            (tts_dir / "model.safetensors").write_bytes(b"ok")
            (tts_dir / "speech_tokenizer" / "model.safetensors").write_bytes(b"ok")
            stt_dir = root / "stt_model"
            stt_dir.mkdir(parents=True)
            (stt_dir / "model.int8.onnx").write_bytes(b"ok")
            (stt_dir / "tokens.txt").write_text("0 <blk>\n", encoding="utf-8")
            turn_file = root / "smart-turn.onnx"
            turn_file.write_bytes(b"ok")

            wav_buf = io.BytesIO()
            sf.write(wav_buf, np.zeros(1600, dtype=np.float32), 16000, format="WAV", subtype="PCM_16")
            wav_bytes = wav_buf.getvalue()

            # 1. CPU role via public create_app: exposes role="cpu", blocks all /tts/* with 503,
            # and real HTTP POST /warmup with ttsModelDir skips TTS loader completely (never touches GPU).
            cpu_app = server.create_app(
                expected_token="tok-cpu",
                allowed_roots=[root],
                role="cpu",
                tts_loader=_forbid_loader,
            )
            cpu_client = TestClient(cpu_app)
            health_cpu = cpu_client.get("/health")
            self.assertEqual(health_cpu.status_code, 200)
            self.assertEqual(health_cpu.json().get("role"), "cpu")

            for ep, payload in (
                ("/tts/synthesize", {"modelDir": str(tts_dir), "text": "你好"}),
                ("/tts/stream", {"modelDir": str(tts_dir), "text": "你好"}),
                ("/tts/interrupt", {}),
            ):
                resp = cpu_client.post(ep, headers={"Authorization": "Bearer tok-cpu"}, json=payload)
                self.assertEqual(resp.status_code, 503, f"cpu role must reject {ep}: {resp.text}")

            warm_cpu_resp = cpu_client.post(
                "/warmup",
                headers={"Authorization": "Bearer tok-cpu"},
                json={"ttsModelDir": str(tts_dir)},
            )
            self.assertEqual(warm_cpu_resp.status_code, 200, warm_cpu_resp.text)
            warm_cpu = warm_cpu_resp.json()
            self.assertTrue(warm_cpu["ok"])
            self.assertEqual(
                warm_cpu["warmed"],
                {"tts": False, "clonePrompt": False, "stt": False, "turn": False},
            )
            self.assertEqual(warm_cpu["ttsDevice"], "")

            # 2. TTS role via public create_app: exposes role="tts", blocks /stt/* & /turn/* with 503,
            # and real HTTP POST /warmup with sttModelDir/turnModelPath skips CPU loaders completely.
            tts_app = server.create_app(
                expected_token="tok-tts",
                allowed_roots=[root],
                role="tts",
                stt_loader=_forbid_loader,
                turn_loader=_forbid_loader,
            )
            tts_client = TestClient(tts_app)
            health_tts = tts_client.get("/health")
            self.assertEqual(health_tts.status_code, 200)
            self.assertEqual(health_tts.json().get("role"), "tts")

            r_stt = tts_client.post(
                "/stt/transcribe",
                headers={"Authorization": "Bearer tok-tts"},
                data={"model_dir": str(stt_dir), "language": "zh"},
                files={"file": ("u.wav", wav_bytes, "audio/wav")},
            )
            self.assertEqual(r_stt.status_code, 503)

            r_turn = tts_client.post(
                "/turn/analyze",
                headers={"Authorization": "Bearer tok-tts"},
                data={"model_path": str(turn_file), "threshold": "0.5"},
                files={"file": ("u.wav", wav_bytes, "audio/wav")},
            )
            self.assertEqual(r_turn.status_code, 503)

            warm_tts_resp = tts_client.post(
                "/warmup",
                headers={"Authorization": "Bearer tok-tts"},
                json={"sttModelDir": str(stt_dir), "turnModelPath": str(turn_file)},
            )
            self.assertEqual(warm_tts_resp.status_code, 200, warm_tts_resp.text)
            warm_tts = warm_tts_resp.json()
            self.assertTrue(warm_tts["ok"])
            self.assertEqual(
                warm_tts["warmed"],
                {"tts": False, "clonePrompt": False, "stt": False, "turn": False},
            )

    def test_warmup_partial_failure_preserves_loaded_tts_and_direct_sandbox_enforces_ref(self) -> None:
        import tempfile

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            tts_dir = root / "base_tts"
            (tts_dir / "speech_tokenizer").mkdir(parents=True)
            (tts_dir / "config.json").write_text('{"tts_model_type":"base"}', encoding="utf-8")
            (tts_dir / "model.safetensors").write_bytes(b"ok")
            (tts_dir / "speech_tokenizer" / "model.safetensors").write_bytes(b"ok")
            bad_ref = root / "corrupt.wav"
            bad_ref.write_bytes(b"not-a-valid-wav")

            app = server.create_app(
                expected_token="tok-part",
                allowed_roots=[root],
                tts_loader=lambda _d, _cv: (object(), False, "rocm (Fake)"),
            )
            client = TestClient(app)

            # P1-1: model loads into VRAM successfully, then corrupt ref.wav fails clone prompt extraction.
            # /warmup MUST preserve warmed.tts=True consistent with /health ttsLoaded=True.
            r_warm = client.post(
                "/warmup",
                headers={"Authorization": "Bearer tok-part"},
                json={"ttsModelDir": str(tts_dir), "refAudioPath": str(bad_ref)},
            )
            self.assertEqual(r_warm.status_code, 200, r_warm.text)
            body = r_warm.json()
            self.assertFalse(body["ok"])
            self.assertTrue(body["warmed"]["tts"])
            self.assertFalse(body["warmed"]["clonePrompt"])
            self.assertIn("tts", body["errors"])
            self.assertEqual(body["ttsDevice"], "rocm (Fake)")
            health = client.get("/health").json()
            self.assertTrue(health["ttsLoaded"])
            self.assertEqual(health["ttsDevice"], "rocm (Fake)")

            # P2-1: direct TTSEngine.warmup rejects refAudioPath outside PathSandbox without loading model.
            loaded_count = 0

            def _counting_loader(_d: Path, _cv: bool) -> tuple[object, bool, str]:
                nonlocal loaded_count
                loaded_count += 1
                return object(), False, "cpu"

            engine = tts_engine.TTSEngine(security.PathSandbox([root]), tts_loader=_counting_loader)
            warmed, err = engine.warmup(tts_dir, resolved_ref=root.parent / "outside.wav")
            self.assertEqual(warmed, {})
            self.assertIsNotNone(err)
            assert err is not None
            self.assertIn("outside allowed", err)
            self.assertEqual(loaded_count, 0)

    def test_synthesize_interrupt_before_lock_avoids_torch_and_mid_run_logs_real_device(self) -> None:
        import json
        import tempfile

        import numpy as np
        from fastapi import HTTPException

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            cv_dir = root / "cv_tts"
            (cv_dir / "speech_tokenizer").mkdir(parents=True)
            (cv_dir / "config.json").write_text(
                json.dumps({"tts_model_type": "custom_voice", "talker_config": {"spk_id": {"kui": 1}}}),
                encoding="utf-8",
            )
            (cv_dir / "model.safetensors").write_bytes(b"ok")
            (cv_dir / "speech_tokenizer" / "model.safetensors").write_bytes(b"ok")

            # Case 1 (P2-2): Interrupt while queued on TTS lock aborts with HTTP 499 BEFORE importing torch.
            gate = tts_gate.TTSCancelGate()
            engine = tts_engine.TTSEngine(
                security.PathSandbox([root]),
                tts_loader=lambda _d, _cv: (object(), False, "rocm-graph"),
                gate=gate,
            )
            gate.lock.acquire()
            err_box: list[BaseException] = []

            def _queued_synth() -> None:
                try:
                    # Simulate missing torch inside this thread: if cancelled check runs first, torch is never imported.
                    with mock.patch.dict(sys.modules, {"torch": None}):
                        engine.synthesize(str(cv_dir), "排队被打断", language="zh")
                except BaseException as exc:
                    err_box.append(exc)

            t = threading.Thread(target=_queued_synth)
            t.start()
            for _ in range(100):
                if gate.pending_waiters() > 0:
                    break
                threading.Event().wait(0.01)
            self.assertEqual(gate.pending_waiters(), 1)
            int_res = engine.interrupt()
            self.assertTrue(int_res["interrupted"])
            gate.lock.release()
            t.join(timeout=3.0)
            self.assertEqual(len(err_box), 1)
            self.assertIsInstance(err_box[0], HTTPException)
            assert isinstance(err_box[0], HTTPException)
            self.assertEqual(err_box[0].status_code, 499)

            # Case 2 (P2-2): Interrupt during model load/inference raises 499 and logs actual loaded device.
            engine_holder: list[tts_engine.TTSEngine] = []

            class _InterruptingModel:
                def generate_custom_voice(self, **_kw: object) -> tuple[list[np.ndarray], int]:
                    engine_holder[0].interrupt()
                    return [np.full(1200, 0.2, dtype=np.float32)], 24000

            engine2 = tts_engine.TTSEngine(
                security.PathSandbox([root]),
                tts_loader=lambda _d, _cv: (_InterruptingModel(), False, "rocm (RX 9070 XT)"),
            )
            engine_holder.append(engine2)
            with self.assertLogs("muxiaokui.voice", level="INFO") as logs:
                with self.assertRaises(HTTPException) as ctx2:
                    engine2.synthesize(str(cv_dir), "推理中被打断", language="zh")
            self.assertEqual(ctx2.exception.status_code, 499)
            joined = "\n".join(logs.output)
            self.assertIn("stopReason=cancelled", joined)
            self.assertIn("device=rocm (RX 9070 XT)", joined)

    def test_load_tts_model_fallback_chain_and_rocm_cudnn_guard(self) -> None:
        empty_cache_calls = 0

        class _FakeBackends:
            class cudnn:
                enabled = True

        class _FakeTorch:
            bfloat16 = "bf16"
            float32 = "f32"
            backends = _FakeBackends

            class version:
                hip = "7.13.0"

            class cuda:
                @staticmethod
                def is_available() -> bool:
                    return True

                @staticmethod
                def get_device_name(_idx: int) -> str:
                    return "Radeon RX 9070 XT"

                @staticmethod
                def empty_cache() -> None:
                    nonlocal empty_cache_calls
                    empty_cache_calls += 1

        eager_attempts: list[str] = []

        def _fake_eager(_dir: Path, device: str, dtype: object, attn_implementation: str) -> object:
            eager_attempts.append(attn_implementation)
            if attn_implementation == "sdpa":
                raise RuntimeError("sdpa unsupported")
            return ("eager-gpu-model", device, dtype, attn_implementation)

        # 1. ROCm sets cudnn.enabled = False; fast-graph fails -> sdpa fails -> eager GPU succeeds.
        probe = tts_loader.GPUProbe()
        with (
            mock.patch.dict(sys.modules, {"torch": _FakeTorch}),
            mock.patch.object(tts_loader, "build_fast_graph_tts", side_effect=RuntimeError("graph boom")),
            mock.patch.object(tts_loader, "load_qwen_tts_to_device", side_effect=_fake_eager),
        ):
            model, is_fast, label = tts_loader.load_tts_model(Path("m"), True, probe)
        self.assertFalse(_FakeBackends.cudnn.enabled)
        self.assertFalse(is_fast)
        self.assertEqual(eager_attempts, ["sdpa", "eager"])
        self.assertEqual(label, "rocm (Radeon RX 9070 XT)")
        self.assertEqual(model, ("eager-gpu-model", "cuda:0", "bf16", "eager"))
        self.assertGreaterEqual(empty_cache_calls, 2)

        # 2. All GPU paths fail -> falls back cleanly to CPU float32 eager.
        cpu_calls: list[dict[str, object]] = []

        class _FakeCPUQwen:
            @staticmethod
            def from_pretrained(path: str, **kw: object) -> object:
                cpu_calls.append({"path": path, **kw})
                return "cpu-model"

        fake_qwen_mod = type("qwen_tts", (), {"Qwen3TTSModel": _FakeCPUQwen})
        with (
            mock.patch.dict(sys.modules, {"torch": _FakeTorch, "qwen_tts": fake_qwen_mod}),
            mock.patch.object(tts_loader, "build_fast_graph_tts", side_effect=RuntimeError("graph boom")),
            mock.patch.object(tts_loader, "load_qwen_tts_to_device", side_effect=RuntimeError("gpu oom")),
        ):
            model_cpu, is_fast_cpu, label_cpu = tts_loader.load_tts_model(Path("m_cpu"), False, probe)
        self.assertEqual(model_cpu, "cpu-model")
        self.assertFalse(is_fast_cpu)
        self.assertEqual(label_cpu, "cpu")
        self.assertEqual(cpu_calls[0]["device_map"], "cpu")
        self.assertEqual(cpu_calls[0]["dtype"], "f32")


if __name__ == "__main__":
    unittest.main()
