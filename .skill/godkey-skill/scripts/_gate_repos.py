#!/usr/bin/env python3
"""GodKey Skill — 多独立 Git 仓库工作区配置校验、子仓发现与路径路由。

供 `godkey_gate.py` 与 `_gate_guard.py` 共享，纯 Python 3.8+ 标准库，零外部依赖。
"""

from __future__ import annotations

import os
import re
import subprocess
from pathlib import Path
from typing import Dict, List, Optional, Sequence, Set, Tuple, Type

_WIN_DRIVE_PREFIX_RE = re.compile(r"^[A-Za-z]:")
_BASE_COMMIT_TAG_RE = re.compile(r"<!--\s*godkey-base-commit:\s*(.+?)\s*-->", re.IGNORECASE)
_HEX_COMMIT_RE = re.compile(r"^[0-9a-fA-F]{7,40}$")
_CASE_INSENSITIVE_FS = os.name == "nt" or os.sys.platform == "darwin"


def _norm_key(p: str) -> str:
    s = p.replace("\\", "/").strip().rstrip("/")
    return s.lower() if _CASE_INSENSITIVE_FS else s


def _is_path_within(child: Path, parent: Path) -> bool:
    try:
        child.resolve().relative_to(parent.resolve())
        return True
    except (ValueError, OSError):
        return False


def _to_posix_rel(path: Path, root: Path) -> Optional[str]:
    try:
        rel = path.resolve().relative_to(root.resolve()).as_posix()
        return rel if rel else "."
    except (ValueError, OSError):
        return None


def run_git_in(repo_dir: Path, args: Sequence[str]) -> Tuple[int, str, str]:
    cmd = ["git", "-C", str(repo_dir), "-c", "core.quotepath=false", *args]
    try:
        proc = subprocess.run(
            cmd,
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
            check=False,
        )
        return proc.returncode, proc.stdout, proc.stderr
    except FileNotFoundError:
        return 127, "", "git command not found"


def is_git_repo_dir(repo_dir: Path) -> bool:
    if not repo_dir.is_dir():
        return False
    code, out, _ = run_git_in(repo_dir, ["rev-parse", "--is-inside-work-tree"])
    return code == 0 and out.strip().lower() == "true"


def validate_repos_config(
    raw_repos: object,
    cfg_path: Path,
    err_cls: Type[Exception],
) -> List[str]:
    """校验 `.godkey.json` 中的可选 `repos` 多仓路径/glob 清单。"""
    if raw_repos is None:
        return []
    if not isinstance(raw_repos, list):
        raise err_cls(f"配置项 `repos` 必须为字符串数组：{cfg_path}")

    normalized: List[str] = []
    seen: Set[str] = set()
    for idx, item in enumerate(raw_repos):
        if not isinstance(item, str) or not item.strip():
            raise err_cls(f"配置项 `repos[{idx}]` 必须为非空相对路径或 glob 字符串：{cfg_path}")
        raw = item.strip().replace("\\", "/")
        if raw.startswith(("/", "~", "$")) or _WIN_DRIVE_PREFIX_RE.match(raw):
            raise err_cls(f"配置项 `repos[{idx}]` 不允许绝对路径或环境变量前缀（`{item}`）：{cfg_path}")
        cleaned = raw.rstrip("/") or "."
        if cleaned != ".":
            while cleaned.startswith("./"):
                cleaned = cleaned[2:]
            cleaned = cleaned.rstrip("/") or "."
        parts = [p for p in cleaned.split("/") if p]
        if any(p == ".." for p in parts):
            raise err_cls(f"配置项 `repos[{idx}]` 不允许包含 `..` 路径穿越（`{item}`）：{cfg_path}")
        key = _norm_key(cleaned)
        if key not in seen:
            seen.add(key)
            normalized.append(cleaned)
    return normalized


def discover_multi_repos(
    project_root: Path,
    cfg: Optional[Dict],
    doc_root: Optional[Path] = None,
) -> Tuple[List[Tuple[str, Path]], List[str]]:
    """展开 `.godkey.json` `repos` 中声明的子仓路径与 glob，返回 ([(rel_posix, repo_path)], unmatched_patterns)。"""
    if not cfg:
        return [], []
    patterns = cfg.get("repos")
    if not isinstance(patterns, list) or not patterns:
        return [], []

    root_res = project_root.resolve()
    by_key: Dict[str, Tuple[str, Path]] = {}
    unmatched: List[str] = []

    def _add_candidate(cand: Path) -> bool:
        try:
            cand_res = cand.resolve()
        except OSError:
            return False
        if not cand_res.is_dir() or not _is_path_within(cand_res, root_res):
            return False
        if not (cand_res / ".git").exists():
            return False
        if not is_git_repo_dir(cand_res):
            return False
        rel = _to_posix_rel(cand_res, root_res)
        if rel is None:
            return False
        key = _norm_key(rel)
        if key not in by_key:
            by_key[key] = (rel, cand_res)
        return True

    for pat in patterns:
        if not isinstance(pat, str) or not pat.strip():
            continue
        p_norm = pat.strip().replace("\\", "/").rstrip("/") or "."
        matched_any = False
        if p_norm == ".":
            matched_any = _add_candidate(root_res)
        elif any(ch in p_norm for ch in "*?[]"):
            for cand in sorted(root_res.glob(p_norm)):
                if _add_candidate(cand):
                    matched_any = True
        else:
            matched_any = _add_candidate(root_res / p_norm)
        if not matched_any:
            unmatched.append(p_norm)

    # 若 doc_root 本身是位于 project_root 内的独立 Git 仓且尚未被 repos 覆盖，自动并入以确保静态同步校验生效
    if doc_root is not None:
        try:
            doc_res = doc_root.resolve()
            if _is_path_within(doc_res, root_res) and (doc_res / ".git").exists() and is_git_repo_dir(doc_res):
                doc_rel = _to_posix_rel(doc_res, root_res)
                if doc_rel is not None:
                    doc_key = _norm_key(doc_rel)
                    already_covered = any(
                        doc_key == rkey or rkey == "." or doc_key.startswith(f"{rkey}/")
                        for rkey in by_key
                    )
                    if not already_covered:
                        by_key[doc_key] = (doc_rel, doc_res)
        except OSError:
            pass

    repos = sorted(by_key.values(), key=lambda x: x[0])
    return repos, unmatched


def resolve_workspace_repos(
    project_root: Path,
    cfg: Optional[Dict],
    doc_root: Optional[Path] = None,
) -> Tuple[bool, List[Tuple[str, Path]], List[str]]:
    """统一解析工作区 Git 拓扑，返回 (is_multi_repo, [(rel_posix, repo_path)], unmatched_patterns)。"""
    if cfg and isinstance(cfg.get("repos"), list) and cfg["repos"]:
        repos, unmatched = discover_multi_repos(project_root, cfg, doc_root=doc_root)
        return True, repos, unmatched
    if is_git_repo_dir(project_root):
        return False, [(".", project_root.resolve())], []
    return False, [], []


def has_git_context(
    project_root: Path,
    cfg: Optional[Dict] = None,
    doc_root: Optional[Path] = None,
) -> bool:
    _, repos, _ = resolve_workspace_repos(project_root, cfg, doc_root=doc_root)
    return bool(repos)


def resolve_repo_for_path(
    project_root: Path,
    rel_posix: str,
    repos: Sequence[Tuple[str, Path]],
) -> Tuple[Optional[Path], Optional[str], Optional[str]]:
    """将相对 project_root 的 POSIX 路径路由到最长匹配子仓，返回 (repo_path, repo_rel, path_inside_repo)。"""
    if not repos:
        return None, None, None
    clean = rel_posix.replace("\\", "/").lstrip("./")
    clean_key = _norm_key(clean)

    # 按子仓路径深度降序，优先命中更具体的子仓；"." 作为最终兜底
    ordered = sorted(
        repos,
        key=lambda item: (0 if item[0] == "." else 1, len(item[0])),
        reverse=True,
    )
    for repo_rel, repo_path in ordered:
        if repo_rel == ".":
            return repo_path, ".", clean
        rkey = _norm_key(repo_rel)
        if clean_key == rkey:
            return repo_path, repo_rel, "."
        if clean_key.startswith(f"{rkey}/"):
            inner = clean[len(repo_rel) + 1 :]
            return repo_path, repo_rel, inner
    return None, None, None


def parse_base_commit_spec(raw_value: str) -> Tuple[str, Dict[str, str]]:
    """解析单仓 commit ref 或多仓 `repo=sha, repo2=sha2` 映射。"""
    s = raw_value.strip()
    if not s or s.lower() in ("none", "null", "n/a", "-"):
        return "", {}
    if "=" not in s:
        if _HEX_COMMIT_RE.fullmatch(s) or not any(ch.isspace() for ch in s):
            return s, {}
        return "", {}

    mapping: Dict[str, str] = {}
    for token in re.split(r"[,;\s]+", s):
        part = token.strip()
        if not part or "=" not in part:
            continue
        k, v = part.split("=", 1)
        k_clean = k.strip().replace("\\", "/").strip("/")
        v_clean = v.strip()
        if k_clean and v_clean and v_clean.lower() not in ("none", "null"):
            mapping[k_clean] = v_clean
    return "", mapping


def read_base_commits_from_file(progress_path: Path) -> Tuple[str, Dict[str, str]]:
    """从 `02-进展.md` 读取 `godkey-base-commit`（同时兼容单仓与多仓 `repo=sha` 格式）。"""
    if not progress_path.is_file():
        return "", {}
    text = progress_path.read_text(encoding="utf-8", errors="replace")
    m = _BASE_COMMIT_TAG_RE.search(text)
    if not m:
        return "", {}
    return parse_base_commit_spec(m.group(1))


def match_repo_base_commit(
    repo_rel: str,
    all_repo_rels: Sequence[str],
    base_map: Dict[str, str],
    single_base: Optional[str] = None,
) -> Optional[str]:
    """为指定子仓匹配基线 commit：精确相对路径优先，其次唯一目录基名（兼容手写短名），最后回退 single_base。"""
    if base_map:
        rkey = _norm_key(repo_rel)
        for k, v in base_map.items():
            if _norm_key(k) == rkey:
                return v
        # 兼容手写短名（如 `ai_stock_biz=e9aa438` 匹配 `ai_stock_backend/ai_stock_biz`），仅当基名在工作区唯一时生效
        base_name = Path(repo_rel).name
        bkey = _norm_key(base_name)
        same_base_count = sum(1 for r in all_repo_rels if _norm_key(Path(r).name) == bkey)
        if same_base_count == 1:
            for k, v in base_map.items():
                if "/" not in k and _norm_key(k) == bkey:
                    return v
    if single_base:
        return single_base
    return None


def get_multi_head_commits(repos: Sequence[Tuple[str, Path]]) -> str:
    """生成多仓基线摘要 `repo1=sha1, repo2=sha2`。"""
    pairs: List[str] = []
    for repo_rel, repo_path in repos:
        code, out, _ = run_git_in(repo_path, ["rev-parse", "--short=12", "HEAD"])
        sha = out.strip() if code == 0 else ""
        if sha:
            pairs.append(f"{repo_rel}={sha}")
    return ", ".join(pairs)


def repo_has_uncommitted_changes(repo_dir: Path) -> bool:
    code, out, _ = run_git_in(repo_dir, ["status", "--porcelain"])
    return code == 0 and bool(out.strip())


def any_repo_has_uncommitted_changes(
    project_root: Path,
    cfg: Optional[Dict] = None,
    doc_root: Optional[Path] = None,
) -> bool:
    """检测工作区（单仓或配置的多仓）是否存在未提交改动。"""
    _, repos, _ = resolve_workspace_repos(project_root, cfg, doc_root=doc_root)
    for _, repo_path in repos:
        if repo_has_uncommitted_changes(repo_path):
            return True
    return False


def workspace_covers_path(
    project_root: Path,
    cfg: Optional[Dict],
    target_dir: Path,
    doc_root: Optional[Path] = None,
) -> bool:
    """判断配置了 `repos` 的多仓父工作区是否覆盖指定子目录。"""
    if not cfg or not cfg.get("repos"):
        return False
    repos, _ = discover_multi_repos(project_root, cfg, doc_root=doc_root)
    target_res = target_dir.resolve()
    for _, repo_path in repos:
        if _is_path_within(target_res, repo_path):
            return True
    if doc_root is not None and _is_path_within(target_res, doc_root):
        return True
    return False


def format_repos_config_summary(
    project_root: Path,
    cfg: Optional[Dict],
    doc_root: Optional[Path] = None,
) -> List[str]:
    """供 `audit` 子命令打印的多仓库拓扑摘要。"""
    if not cfg or not cfg.get("repos"):
        return []
    repos, unmatched = discover_multi_repos(project_root, cfg, doc_root=doc_root)
    dirty = [rel for rel, rp in repos if repo_has_uncommitted_changes(rp)]
    lines: List[str] = ["\n--- 多仓库拓扑（.godkey.json repos）---"]
    preview = ", ".join(rel for rel, _ in repos[:8])
    if len(repos) > 8:
        preview += f" ...（共 {len(repos)} 个）"
    lines.append(f"  已纳入 Git 子仓 ({len(repos)}): {preview if repos else '（无）'}")
    lines.append(f"  当前含未提交改动子仓 ({len(dirty)}): {', '.join(dirty) if dirty else '（全部干净）'}")
    if unmatched:
        lines.append(f"  ⚠️ repos 中存在未匹配到任何 Git 仓库的路径/glob：{', '.join(unmatched)}")
    return lines
