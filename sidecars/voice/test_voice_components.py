"""Independent unit tests for voice_sidecar subcomponents (runs in both .venv-stt and .venv-tts)."""

from __future__ import annotations

import io
import json
import subprocess
import sys
import tempfile
import threading
import unittest
from pathlib import Path
from unittest import mock

import numpy as np
import soundfile as sf
from fastapi import HTTPException

sys.path.insert(0, str(Path(__file__).resolve().parent))

from voice_sidecar.audio_dsp import (  # noqa: E402
    TrailingSilenceGuard,
    apply_stream_gain_and_soft_limit,
    compute_stream_loudness_gain,
    compute_whisper_log_mel,
    float32_to_pcm16le,
    read_wav_mono_float32,
    resample_audio,
    trim_leading_silence,
    trim_trailing_silence,
)
from voice_sidecar.constants import SMART_TURN_MAX_SAMPLES  # noqa: E402
from voice_sidecar.runtime import VoiceRuntime  # noqa: E402
from voice_sidecar.security import (  # noqa: E402
    PathSandbox,
    assert_role_allows,
    is_authorized_bearer,
    normalize_role,
)
from voice_sidecar.stt_turn import STTEngine, TurnEngine, extract_sensevoice_events  # noqa: E402
from voice_sidecar.tts_config import (  # noqa: E402
    classify_stop_reason,
    custom_voice_max_new_tokens,
    custom_voice_sampling_params,
    inspect_tts_model_config,
    resolve_custom_voice_speaker,
    resolve_generation_plan,
)
from voice_sidecar.tts_gate import TTSCancelGate  # noqa: E402
from voice_sidecar.tts_loader import GPUProbe  # noqa: E402
from voice_sidecar.tts_model_store import TTSModelStore  # noqa: E402


def _make_wav_bytes(samples: np.ndarray, sr: int = 16000) -> bytes:
    buf = io.BytesIO()
    sf.write(buf, samples, sr, format="WAV", subtype="PCM_16")
    return buf.getvalue()


class VoiceSidecarComponentTests(unittest.TestCase):
    def test_security_sandbox_role_and_bearer_auth(self) -> None:
        self.assertEqual(normalize_role(" CPU "), "cpu")
        self.assertEqual(normalize_role(""), "all")
        with self.assertRaises(ValueError):
            normalize_role("gpu-invalid")

        assert_role_allows("all", "cpu")
        assert_role_allows("all", "tts")
        assert_role_allows("cpu", "cpu")
        with self.assertRaises(HTTPException) as ctx:
            assert_role_allows("cpu", "tts")
        self.assertEqual(ctx.exception.status_code, 503)

        self.assertFalse(is_authorized_bearer("Bearer tok", ""))
        self.assertFalse(is_authorized_bearer("Basic tok", "tok"))
        self.assertFalse(is_authorized_bearer("Bearer wrong", "tok"))
        self.assertTrue(is_authorized_bearer("Bearer tok", "tok"))

        empty_sandbox = PathSandbox([])
        with self.assertRaises(HTTPException) as ctx_empty:
            empty_sandbox.assert_allowed(Path(__file__), "model")
        self.assertEqual(ctx_empty.exception.status_code, 403)

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            sandbox = PathSandbox([root])
            inside = root / "sub" / "file.bin"
            self.assertEqual(sandbox.assert_allowed(inside, "model"), inside.resolve())
            with self.assertRaises(HTTPException) as ctx_out:
                sandbox.assert_allowed(root.parent / "escape.bin", "model")
            self.assertEqual(ctx_out.exception.status_code, 400)

    def test_tts_cancel_gate_generations_and_priority_waiters(self) -> None:
        gate = TTSCancelGate()
        idle_res = gate.interrupt()
        self.assertFalse(idle_res["interrupted"])
        self.assertEqual(idle_res["generation"], 1)

        gen = gate.begin_op()
        self.assertFalse(gate.is_cancelled(gen))
        active_res = gate.interrupt()
        self.assertTrue(active_res["interrupted"])
        self.assertEqual(active_res["generation"], 2)
        self.assertTrue(gate.is_cancelled(gen))
        gate.end_op()

        # Verify waiter count increments while blocked on acquire_priority and drops to 0 after acquire.
        gate.lock.acquire()
        entered = threading.Event()
        acquired = threading.Event()

        def waiter() -> None:
            entered.set()
            gate.acquire_priority()
            acquired.set()
            gate.release()

        t = threading.Thread(target=waiter)
        t.start()
        self.assertTrue(entered.wait(timeout=2.0))
        for _ in range(100):
            if gate.pending_waiters() > 0:
                break
            threading.Event().wait(0.01)
        self.assertEqual(gate.pending_waiters(), 1)
        gate.lock.release()
        self.assertTrue(acquired.wait(timeout=2.0))
        t.join(timeout=2.0)
        self.assertEqual(gate.pending_waiters(), 0)

    def test_stt_and_turn_engines_independent_construction_and_execution(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            sandbox = PathSandbox([root])

            stt_dir = root / "sensevoice"
            stt_dir.mkdir()
            (stt_dir / "model.int8.onnx").write_bytes(b"ok")
            (stt_dir / "tokens.txt").write_text("0 <blk>\n", encoding="utf-8")

            class _FakeRes:
                text = "<|zh|><|HAPPY|><|Laughter|>你好呀"
                lang = "<|zh|>"
                emotion = "<|HAPPY|>"
                event = "<|Laughter|>"

            class _FakeStream:
                result = _FakeRes()

                def accept_waveform(self, sr: int, wav: np.ndarray) -> None:
                    self.sr = sr
                    self.n = wav.size

            class _FakeRecognizer:
                def create_stream(self) -> _FakeStream:
                    return _FakeStream()

                def decode_streams(self, streams: list[_FakeStream]) -> None:
                    assert len(streams) == 1

            stt = STTEngine(sandbox, stt_loader=lambda _d, _l: _FakeRecognizer())
            self.assertFalse(stt.is_loaded)
            wav_bytes = _make_wav_bytes(np.zeros(4800, dtype=np.float32), sr=24000)
            res = stt.transcribe(str(stt_dir), wav_bytes, language="zh-CN")
            self.assertTrue(stt.is_loaded)
            self.assertEqual(res["text"], "你好呀")
            self.assertEqual(res["language"], "zh")
            self.assertEqual(res["emotion"], "HAPPY")
            self.assertEqual(res["events"], ["Laughter"])
            self.assertEqual(res["device"], "cpu")

            turn_file = root / "smart-turn.onnx"
            turn_file.write_bytes(b"ok")

            class _InMeta:
                name = "input_features"

            class _FakeTurnSess:
                def get_inputs(self) -> list[_InMeta]:
                    return [_InMeta()]

                def run(self, _outs: object, feed: dict[str, np.ndarray]) -> list[np.ndarray]:
                    self.shape = feed["input_features"].shape
                    return [np.array([[0.72]], dtype=np.float32)]

            sess = _FakeTurnSess()
            turn = TurnEngine(sandbox, turn_loader=lambda _p: sess)
            self.assertFalse(turn.is_loaded)
            t_res = turn.analyze_turn(str(turn_file), wav_bytes, threshold=0.5)
            self.assertTrue(turn.is_loaded)
            self.assertEqual(sess.shape, (1, 80, 800))
            self.assertTrue(t_res["complete"])
            self.assertAlmostEqual(t_res["probability"], 0.72, places=4)

            with self.assertRaises(HTTPException) as bad_th:
                turn.analyze_turn(str(turn_file), wav_bytes, threshold=1.0)
            self.assertEqual(bad_th.exception.status_code, 400)

    def test_audio_dsp_and_tts_config_pure_helpers(self) -> None:
        wav_bytes = _make_wav_bytes(np.zeros((1600, 2), dtype=np.float32), sr=48000)
        mono, sr = read_wav_mono_float32(wav_bytes)
        self.assertEqual(sr, 48000)
        self.assertEqual(mono.ndim, 1)
        resampled = resample_audio(mono, 48000, 16000)
        self.assertEqual(resampled.size, 534)

        mel = compute_whisper_log_mel(np.zeros(SMART_TURN_MAX_SAMPLES, dtype=np.float32))
        self.assertEqual(mel.shape, (80, 800))
        pcm = float32_to_pcm16le(np.array([-1.5, 0.0, 1.5], dtype=np.float32))
        self.assertEqual(len(pcm), 6)

        self.assertEqual(extract_sensevoice_events("<|Speech|>", "普通"), [])
        self.assertEqual(classify_stop_reason(1000, 200, trailing_trimmed=True), "trailing_silence")
        self.assertEqual(classify_stop_reason(16000, 200, trailing_trimmed=False), "max_tokens_suspected")
        self.assertEqual(classify_stop_reason(1000, 200, trailing_trimmed=False), "eos")

        # Soft limiter keeps peaks under ceiling and silence guard preserves short pauses.
        gain = compute_stream_loudness_gain(np.full(2400, 0.02, dtype=np.float32), 24000)
        limited = apply_stream_gain_and_soft_limit(np.full(2400, 0.8, dtype=np.float32), gain)
        self.assertLessEqual(float(np.max(np.abs(limited))), 0.999)

        sig = np.concatenate([np.zeros(4800, dtype=np.float32), np.full(2400, 0.2, dtype=np.float32)])
        trimmed, found = trim_leading_silence(sig, 24000)
        self.assertTrue(found)
        self.assertGreater(trimmed.size, 2400)
        kept, cut = trim_trailing_silence(trimmed, 24000)
        self.assertFalse(cut)
        self.assertEqual(kept.size, trimmed.size)

        guard = TrailingSilenceGuard(24000)
        _, trig = guard.feed(np.full(9600, 0.15, dtype=np.float32))
        self.assertFalse(trig)

        with tempfile.TemporaryDirectory() as tmp:
            m_dir = Path(tmp) / "m"
            m_dir.mkdir()
            (m_dir / "config.json").write_text(
                json.dumps({"tts_model_type": "custom_voice", "talker_config": {"spk_id": {"kui": 1}}}),
                encoding="utf-8",
            )
            meta = inspect_tts_model_config(m_dir)
            self.assertEqual(resolve_custom_voice_speaker("", meta.spk_ids), "kui")
            is_cv, spk, sampling, max_tok = resolve_generation_plan(meta, "短句", "")
            self.assertTrue(is_cv)
            self.assertEqual(spk, "kui")
            self.assertEqual(sampling, custom_voice_sampling_params("kui"))
            self.assertEqual(max_tok, custom_voice_max_new_tokens("短句"))

    def test_gpu_probe_thread_safe_without_eager_torch_import(self) -> None:
        probe = GPUProbe()
        self.assertFalse(probe.probed)
        self.assertEqual(probe.backend, "cpu")
        calls = 0
        lock = threading.Lock()
        barrier = threading.Barrier(4)

        class _FakeTorch:
            class version:
                hip = "7.13.0"

            class cuda:
                @staticmethod
                def is_available() -> bool:
                    nonlocal calls
                    with lock:
                        calls += 1
                    return True

                @staticmethod
                def get_device_name(_idx: int) -> str:
                    return "Fake ROCm GPU"

        results: list[tuple[bool, str, str]] = []

        def worker() -> None:
            barrier.wait()
            results.append(probe.probe_once())

        with mock.patch.dict(sys.modules, {"torch": _FakeTorch}):
            threads = [threading.Thread(target=worker) for _ in range(4)]
            for t in threads:
                t.start()
            for t in threads:
                t.join()

        self.assertEqual(calls, 1)
        self.assertEqual(results, [(True, "Fake ROCm GPU", "rocm")] * 4)

    def test_tts_model_store_atomic_snapshot_eviction_and_failed_switch(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            m1 = root / "model_a"
            m2 = root / "model_b"
            m3 = root / "model_fail"
            for d in (m1, m2, m3):
                d.mkdir()
                (d / "config.json").write_text('{"tts_model_type":"base"}', encoding="utf-8")

            loads: list[Path] = []

            def _loader(d: Path, _is_cv: bool) -> tuple[object, bool, str]:
                loads.append(d)
                if d == m3:
                    raise RuntimeError("weights corrupted")
                if d == m1:
                    return ("model-a", True, "rocm-graph (GPU-A)")
                return ("model-b", False, "cpu")

            store = TTSModelStore(tts_loader=_loader)
            self.assertEqual(store.status_snapshot(), (False, "cpu"))

            # First load publishes device_label and model atomically.
            self.assertEqual(store.ensure_loaded_locked(m1), "model-a")
            self.assertEqual(store.status_snapshot(), (True, "rocm-graph (GPU-A)"))
            self.assertTrue(store.is_fast_graph)
            store.mark_stream_primed()
            self.assertTrue(store.stream_primed)

            # Same directory reuses loaded instance without calling loader again.
            self.assertEqual(store.ensure_loaded_locked(m1), "model-a")
            self.assertEqual(len(loads), 1)

            # Switching to another model resets stream_primed and publishes new device_label.
            self.assertEqual(store.ensure_loaded_locked(m2), "model-b")
            self.assertEqual(store.status_snapshot(), (True, "cpu"))
            self.assertFalse(store.is_fast_graph)
            self.assertFalse(store.stream_primed)

            # Switching to a failing model evicts previous model AND resets device_label to "cpu".
            store.ensure_loaded_locked(m1)
            self.assertEqual(store.status_snapshot(), (True, "rocm-graph (GPU-A)"))
            with self.assertRaises(RuntimeError):
                store.ensure_loaded_locked(m3)
            self.assertEqual(store.status_snapshot(), (False, "cpu"))
            self.assertFalse(store.is_loaded)

    def test_voice_runtime_cpu_role_full_path_without_torch(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            stt_dir = root / "sensevoice"
            stt_dir.mkdir()
            (stt_dir / "model.int8.onnx").write_bytes(b"ok")
            (stt_dir / "tokens.txt").write_text("0 <blk>\n", encoding="utf-8")
            turn_file = root / "smart-turn.onnx"
            turn_file.write_bytes(b"ok")

            class _FakeRes:
                text = "<|zh|><|NEUTRAL|>测试语音"
                lang = "<|zh|>"
                emotion = "<|NEUTRAL|>"
                event = ""

            class _FakeStream:
                result = _FakeRes()

                def accept_waveform(self, _sr: int, _wav: np.ndarray) -> None:
                    pass

            class _FakeRec:
                def create_stream(self) -> _FakeStream:
                    return _FakeStream()

                def decode_streams(self, _streams: list[_FakeStream]) -> None:
                    pass

            class _InMeta:
                name = "input_features"

            class _FakeTurn:
                def get_inputs(self) -> list[_InMeta]:
                    return [_InMeta()]

                def run(self, _outs: object, _feed: dict[str, np.ndarray]) -> list[np.ndarray]:
                    return [np.array([[0.85]], dtype=np.float32)]

            def _forbid_tts(*_a: object, **_kw: object) -> tuple[object, bool, str]:
                raise AssertionError("cpu role must never load TTS")

            rt = VoiceRuntime(
                allowed_roots=[root],
                role="cpu",
                tts_loader=_forbid_tts,
                stt_loader=lambda _d, _l: _FakeRec(),
                turn_loader=lambda _p: _FakeTurn(),
            )
            h0 = rt.health()
            self.assertEqual(h0["role"], "cpu")
            self.assertEqual(h0["ttsDevice"], "")
            self.assertFalse(h0["sttLoaded"])
            self.assertFalse(h0["turnLoaded"])

            warm = rt.warmup(
                tts_model_dir=str(root / "ignored_tts"),
                stt_model_dir=str(stt_dir),
                stt_language="zh",
                turn_model_path=str(turn_file),
            )
            self.assertTrue(warm["ok"], warm)
            self.assertTrue(warm["warmed"]["stt"])
            self.assertTrue(warm["warmed"]["turn"])
            self.assertFalse(warm["warmed"]["tts"])

            wav_bytes = _make_wav_bytes(np.zeros(3200, dtype=np.float32), sr=16000)
            stt_res = rt.transcribe(str(stt_dir), wav_bytes, "zh")
            self.assertEqual(stt_res["text"], "测试语音")
            turn_res = rt.analyze_turn(str(turn_file), wav_bytes, 0.5)
            self.assertTrue(turn_res["complete"])

            for fn in (
                lambda: rt.interrupt_tts(),
                lambda: rt.synthesize(str(root), "hi"),
                lambda: rt.prepare_stream(str(root), "hi"),
            ):
                with self.assertRaises(HTTPException) as ctx:
                    fn()
                self.assertEqual(ctx.exception.status_code, 503)

    def test_server_imports_cleanly_in_isolated_subprocess_without_torch(self) -> None:
        # Verifies that server.py and voice_sidecar can import and expose create_app even in .venv-stt (no torch).
        sidecar_dir = Path(__file__).resolve().parent
        code = (
            "import sys; sys.path.insert(0, sys.argv[1]); "
            "import server; app = server.create_app('tok', allowed_roots=[], role='cpu'); "
            "assert 'torch' not in sys.modules; print('ok')"
        )
        proc = subprocess.run(
            [sys.executable, "-c", code, str(sidecar_dir)],
            capture_output=True,
            text=True,
            timeout=15,
            check=False,
        )
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertIn("ok", proc.stdout)


if __name__ == "__main__":
    unittest.main()
