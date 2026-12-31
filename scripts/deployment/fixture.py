"""Explicit disposable host fixture workspaces; not an OS security sandbox."""
from __future__ import annotations

import json
import hashlib
import os
import stat
import uuid
from dataclasses import dataclass
from pathlib import Path

from .core import safe_external_destination, strict_json_loads, write_json_atomic

MARKER = ".guampy-fixture.json"
FIXTURE_SCHEMA = 1
SUBTREES = ("source", "target", "backup", "journal")


@dataclass(frozen=True)
class FixtureWorkspace:
    root: Path
    workspace_id: str
    source: Path
    target: Path
    backup: Path
    journal: Path


def initialize(path: Path) -> FixtureWorkspace:
    candidate = safe_external_destination(path)
    if candidate.exists() or candidate.is_symlink():
        raise ValueError("fixture workspace must not already exist")
    candidate.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    if candidate.parent.is_symlink() or stat.S_IMODE(candidate.parent.stat().st_mode) & 0o077:
        raise ValueError("fixture parent must be private and not symlinked")
    candidate.mkdir(mode=0o700)
    os.chmod(candidate, 0o700)
    for name in SUBTREES:
        (candidate / name).mkdir(mode=0o700)
    marker = {"schema_version": FIXTURE_SCHEMA, "kind": "guampy-disposable-fixture",
              "workspace_id": str(uuid.uuid4()), "owner_uid": os.getuid(),
              "subtrees": list(SUBTREES), "simulation_only": True}
    write_json_atomic(candidate / MARKER, marker, 0o600)
    return open_workspace(candidate)


def open_workspace(path: Path) -> FixtureWorkspace:
    root = safe_external_destination(path).resolve(strict=True)
    st = root.lstat()
    if not stat.S_ISDIR(st.st_mode) or stat.S_IMODE(st.st_mode) != 0o700 or st.st_uid != os.getuid():
        raise ValueError("fixture root must be an owned mode-0700 directory")
    marker_path = root / MARKER
    marker_st = marker_path.lstat()
    if not stat.S_ISREG(marker_st.st_mode) or marker_st.st_uid != os.getuid() or stat.S_IMODE(marker_st.st_mode) != 0o600:
        raise ValueError("fixture marker must be an owned regular mode-0600 file")
    marker = strict_json_loads(marker_path.read_text(encoding="utf-8"))
    if (not isinstance(marker, dict) or set(marker) != {"schema_version", "kind", "workspace_id", "owner_uid", "subtrees", "simulation_only"} or
            marker.get("schema_version") != FIXTURE_SCHEMA or marker.get("kind") != "guampy-disposable-fixture" or
            marker.get("simulation_only") is not True or marker.get("owner_uid") != os.getuid() or
            marker.get("subtrees") != list(SUBTREES) or not isinstance(marker.get("workspace_id"), str)):
        raise ValueError("invalid fixture marker")
    paths = {name: root / name for name in SUBTREES}
    seen: set[tuple[int, int]] = set()
    for child in paths.values():
        cst = child.lstat()
        if (not stat.S_ISDIR(cst.st_mode) or stat.S_IMODE(cst.st_mode) != 0o700 or
                cst.st_uid != os.getuid() or cst.st_dev != st.st_dev or os.path.ismount(child)):
            raise ValueError("fixture subtrees must be private directories on the workspace filesystem, not mount points")
        identity = (cst.st_dev, cst.st_ino)
        if identity in seen:
            raise ValueError("fixture subtrees overlap")
        seen.add(identity)
        if child.parent != root:
            raise ValueError("fixture subtrees must be owned real mode-0700 directories")
    return FixtureWorkspace(root, marker["workspace_id"], paths["source"], paths["target"], paths["backup"], paths["journal"])


def _file_record(root: Path, relative: str, *, optional: bool = False) -> dict[str, object] | None:
    from .core import safe_relative_path
    path = safe_relative_path(root, relative, allow_symlink=False)
    try:
        before = path.lstat()
    except FileNotFoundError:
        if optional:
            return None
        raise ValueError(f"fixture source is missing: {relative}")
    if not stat.S_ISREG(before.st_mode) or before.st_nlink != 1:
        raise ValueError(f"fixture path must be a single-link regular file: {relative}")
    fd = os.open(path, os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0))
    try:
        opened = os.fstat(fd)
        if _race_identity(opened) != _race_identity(before):
            raise ValueError(f"fixture file changed while opening: {relative}")
        digest = hashlib.sha256()
        while True:
            chunk = os.read(fd, 1024 * 1024)
            if not chunk:
                break
            digest.update(chunk)
        after = os.fstat(fd)
        if _race_identity(opened) != _race_identity(after):
            raise ValueError(f"fixture file changed while hashing: {relative}")
    finally:
        os.close(fd)
    return {"sha256": digest.hexdigest(), "mode": format(stat.S_IMODE(before.st_mode), "04o"),
            "uid": before.st_uid, "gid": before.st_gid, "size_bytes": before.st_size,
            "mtime_ns": before.st_mtime_ns}


def _race_identity(st: os.stat_result) -> tuple[int, ...]:
    return (st.st_dev, st.st_ino, st.st_size, st.st_mtime_ns, st.st_ctime_ns,
            stat.S_IMODE(st.st_mode), st.st_uid, st.st_gid, st.st_nlink)


def capture_replacements(workspace: FixtureWorkspace, pairs: list[dict[str, str]]) -> list[dict[str, object]]:
    records = []
    seen = set()
    for pair in pairs:
        if set(pair) != {"source", "target"}:
            raise ValueError("replacement pair must contain source and target")
        source, target = pair["source"], pair["target"]
        if target in seen:
            raise ValueError("replacement targets must be unique")
        seen.add(target)
        src = _file_record(workspace.source, source)
        dst = _file_record(workspace.target, target, optional=True)
        records.append({"source": source, "target": target, "source_sha256": src["sha256"],
                        "source_mode": src["mode"], "source_uid": src["uid"], "source_gid": src["gid"],
                        "source_size_bytes": src["size_bytes"], "source_mtime_ns": src["mtime_ns"],
                        "target_exists": dst is not None,
                        "target_sha256": dst["sha256"] if dst else None,
                        "target_mode": dst["mode"] if dst else None,
                        "target_uid": dst["uid"] if dst else None,
                        "target_gid": dst["gid"] if dst else None,
                        "target_size_bytes": dst["size_bytes"] if dst else None,
                        "target_mtime_ns": dst["mtime_ns"] if dst else None,
                        "replacement_mode": dst["mode"] if dst else src["mode"],
                        "replacement_uid": dst["uid"] if dst else src["uid"],
                        "replacement_gid": dst["gid"] if dst else src["gid"],
                        "replacement_mtime_ns": src["mtime_ns"]})
    return records
