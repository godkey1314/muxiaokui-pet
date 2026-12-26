"""Authentication, role gating, and allowed-root filesystem confinement."""

from __future__ import annotations

import hmac
from collections.abc import Iterable
from pathlib import Path

from fastapi import HTTPException

VALID_ROLES = ("all", "cpu", "tts")


def normalize_role(role: str) -> str:
    norm = (role or "all").strip().lower()
    if norm not in VALID_ROLES:
        raise ValueError(f"unsupported voice sidecar role: {role!r}")
    return norm


def assert_role_allows(role: str, capability: str) -> None:
    if role == "all" or role == capability:
        return
    raise HTTPException(
        status_code=503,
        detail=f"voice sidecar role '{role}' does not serve '{capability}' endpoints",
    )


def is_authorized_bearer(auth_header: str, expected_token: str) -> bool:
    if not expected_token:
        return False
    if not auth_header.startswith("Bearer "):
        return False
    provided = auth_header[len("Bearer ") :]
    return hmac.compare_digest(provided, expected_token)


class PathSandbox:
    """Fail-closed confinement ensuring all model and audio paths remain under allowed roots."""

    def __init__(self, allowed_roots: Iterable[Path] | None = None) -> None:
        self._roots: tuple[Path, ...] = tuple(p.resolve() for p in (allowed_roots or ()))

    def assert_allowed(self, target: Path, label: str) -> Path:
        if not self._roots:
            raise HTTPException(status_code=403, detail=f"{label} blocked: no allowed roots configured")
        resolved = target.resolve()
        for root in self._roots:
            try:
                resolved.relative_to(root)
                return resolved
            except ValueError:
                continue
        raise HTTPException(status_code=400, detail=f"{label} is outside allowed workspace directories")
