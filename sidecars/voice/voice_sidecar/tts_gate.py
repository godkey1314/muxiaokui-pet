"""Lock-isolated TTS concurrency gate: priority waiter tracking and cooperative cancel generations."""

from __future__ import annotations

import threading
from typing import Any

from .constants import LOGGER


class TTSCancelGate:
    """Self-contained leaf lock/cancel coordinator with zero model or audio dependencies."""

    def __init__(self) -> None:
        self._lock = threading.Lock()
        self._waiters_lock = threading.Lock()
        self._state_lock = threading.Lock()
        self._waiters: int = 0
        self._cancel_gen: int = 0
        self._active_count: int = 0

    @property
    def lock(self) -> threading.Lock:
        return self._lock

    def pending_waiters(self) -> int:
        with self._waiters_lock:
            return self._waiters

    def acquire_priority(self) -> None:
        with self._waiters_lock:
            self._waiters += 1
        try:
            self._lock.acquire()
        finally:
            with self._waiters_lock:
                self._waiters -= 1

    def release(self) -> None:
        self._lock.release()

    def begin_op(self) -> int:
        with self._state_lock:
            self._active_count += 1
            return self._cancel_gen

    def end_op(self) -> None:
        with self._state_lock:
            if self._active_count > 0:
                self._active_count -= 1

    def is_cancelled(self, req_gen: int) -> bool:
        with self._state_lock:
            return self._cancel_gen != req_gen

    def interrupt(self) -> dict[str, Any]:
        with self._state_lock:
            self._cancel_gen += 1
            interrupted = self._active_count > 0
            generation = self._cancel_gen
        LOGGER.info("event=tts_interrupt interrupted=%s generation=%d", interrupted, generation)
        return {"interrupted": interrupted, "generation": generation}
