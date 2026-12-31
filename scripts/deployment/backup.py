"""Protected host-side backup primitives; real device reads are not executed."""
from __future__ import annotations

import hashlib
import json
import os
import re
import shutil
import stat
from pathlib import Path, PurePosixPath
from typing import Any

from .core import (BACKUP_SCHEMA, REPO_ROOT, safe_external_destination,
                   safe_relative_path, sha256_file, write_json_atomic, strict_json_loads, fsync_dir, validate_json_schema)
from .fixture import FixtureWorkspace, open_workspace
from .planning import validate_approval, validate_plan


def backup_plan(plan: dict[str, Any], destination: Path, repo_root: Path = REPO_ROOT) -> dict[str, Any]:
    target = safe_external_destination(destination, repo_root)
    return {"schema_version": BACKUP_SCHEMA, "kind": "guampy-backup-plan",
            "plan_sha256": plan.get("plan_sha256"), "device_inventory_digest": plan.get("target", {}).get("inventory_digest"),
            "destination": str(target), "execution": "not_performed",
            "preservation_requirements": plan.get("backup_requirements", []),
            "excluded_by_default": ["SSH private keys and auth contents are not collected by inventory",
                                    "Docker volumes are not copied live without application consistency guarantees"],
            "status": "planned"}


def backup_anchor(workspace: FixtureWorkspace, destination: Path) -> Path:
    return workspace.journal / ("backup-" + destination.name + ".anchor.json")


def create_fixture_backup(workspace: FixtureWorkspace, destination: Path, relative_files: list[str], *,
                          plan: dict[str, Any], approval: dict[str, Any],
                          fault_after: int | None = None) -> dict[str, Any]:
    workspace = open_workspace(workspace.root)
    plan_sha256 = validate_plan(plan)
    validate_approval(plan, approval)
    if plan.get("mode") != "simulation" or plan.get("request", {}).get("workspace_id") != workspace.workspace_id:
        raise ValueError("fixture backup requires an approved simulation plan bound to this workspace")
    device_inventory_digest = plan["target"]["inventory_digest"]
    if not relative_files:
        raise ValueError("fixture backup requires at least one explicit file")
    source = workspace.source
    dest = safe_external_destination(destination)
    anchor = backup_anchor(workspace, dest)
    if dest.parent != workspace.backup:
        raise ValueError("fixture backup destination must be a direct child of its dedicated backup subtree")
    if dest.exists():
        raise ValueError("backup destination must not already exist")
    entries: list[dict[str, Any]] = []
    total = 0
    sources: list[tuple[Path, str, os.stat_result]] = []
    for relative in relative_files:
        src = safe_relative_path(source, relative)
        st = src.lstat()
        if not stat.S_ISREG(st.st_mode) or st.st_nlink != 1:
            raise ValueError(f"unsupported backup source type: {relative}")
        size = st.st_size
        total += size
        sources.append((src, relative, st))
    parent = dest.parent
    parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    if shutil.disk_usage(parent).free < total + 65536:
        raise ValueError("insufficient free space for protected backup")
    dest.mkdir(mode=0o700)
    os.chmod(dest, 0o700)
    fsync_dir(parent)
    manifest = {"schema_version": BACKUP_SCHEMA, "kind": "guampy-host-backup", "status": "in_progress",
                "simulation": True, "plan_sha256": plan_sha256, "device_inventory_digest": device_inventory_digest,
                "files": [], "complete": False}
    manifest_path = dest / "backup-manifest.json"
    write_json_atomic(manifest_path, manifest)
    try:
        for index, (src, relative, st) in enumerate(sources, 1):
            out = safe_relative_path(dest, relative)
            out.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
            fd = os.open(src, os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0))
            try:
                before = os.fstat(fd)
                if _source_identity(before) != _source_identity(st) or before.st_nlink != 1:
                    raise ValueError(f"backup source changed before copy: {relative}")
                with out.open("xb") as stream:
                    digest = hashlib.sha256()
                    while True:
                        chunk = os.read(fd, 1024 * 1024)
                        if not chunk:
                            break
                        digest.update(chunk)
                        stream.write(chunk)
                    stream.flush()
                    os.fsync(stream.fileno())
                after = os.fstat(fd)
                if _source_identity(before) != _source_identity(after) or after.st_nlink != 1:
                    raise ValueError(f"backup source mutated during copy: {relative}")
            finally:
                os.close(fd)
            os.chmod(out, 0o600)
            entry = {"path": relative, "kind": "file", "size_bytes": st.st_size,
                     "original_mode": format(stat.S_IMODE(st.st_mode), "04o"), "backup_mode": "0600",
                     "uid": st.st_uid, "gid": st.st_gid, "mtime_ns": st.st_mtime_ns,
                     "sha256": sha256_file(out)}
            manifest["files"].append(entry)
            write_json_atomic(manifest_path, manifest)
            if fault_after is not None and index >= fault_after:
                raise InterruptedError("injected backup interruption")
        # Persist every copied leaf and directory before publishing the completion
        # record. The manifest itself is then atomically replaced and fsynced.
        for directory in sorted((p for p in dest.rglob("*") if p.is_dir() and not p.is_symlink()),
                                key=lambda p: len(p.parts), reverse=True):
            fsync_dir(directory)
        fsync_dir(dest)
        if anchor.exists() or anchor.is_symlink():
            raise ValueError("backup integrity anchor must be a new external file")
        complete_manifest = {**manifest, "status": "complete", "complete": True}
        manifest_bytes = (json.dumps(complete_manifest, indent=2, sort_keys=True, ensure_ascii=False) + "\n").encode("utf-8")
        anchor_record = {"schema_version": 1, "kind": "guampy-backup-integrity-anchor",
                         "backup_manifest_sha256": hashlib.sha256(manifest_bytes).hexdigest(), "plan_sha256": plan_sha256,
                         "backup_name": dest.name}
        # Anchor first: a crash can leave an anchor plus an incomplete manifest,
        # which validation rejects, but cannot leave a completion record lacking
        # its separately stored digest anchor.
        write_json_atomic(anchor, anchor_record, 0o600)
        manifest = complete_manifest
        write_json_atomic(manifest_path, manifest)
        return manifest
    except BaseException:
        manifest["status"] = "incomplete"
        manifest["complete"] = False
        write_json_atomic(manifest_path, manifest)
        raise


def _source_identity(st: os.stat_result) -> tuple[int, ...]:
    """Transient copy-race identity; ctime is checked but not persisted as restorable metadata."""
    return (st.st_dev, st.st_ino, st.st_size, st.st_mtime_ns, st.st_ctime_ns,
            stat.S_IMODE(st.st_mode), st.st_uid, st.st_gid)


def _read_private_regular(path: Path) -> tuple[bytes, os.stat_result]:
    fd = os.open(path, os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0))
    try:
        before = os.fstat(fd)
        if (not stat.S_ISREG(before.st_mode) or before.st_nlink != 1 or before.st_uid != os.getuid() or
                stat.S_IMODE(before.st_mode) != 0o600):
            raise ValueError("private backup metadata file has unsafe type, owner, mode, or link count")
        chunks = []
        while True:
            block = os.read(fd, 1024 * 1024)
            if not block:
                break
            chunks.append(block)
        after = os.fstat(fd)
        if _source_identity(before) != _source_identity(after):
            raise ValueError("private backup metadata changed while reading")
        return b"".join(chunks), after
    finally:
        os.close(fd)


def _hash_backup_file(path: Path) -> tuple[str, os.stat_result]:
    before = path.lstat()
    if (not stat.S_ISREG(before.st_mode) or before.st_nlink != 1 or before.st_uid != os.getuid() or
            stat.S_IMODE(before.st_mode) != 0o600):
        raise ValueError("backup artifact has unsafe type, owner, mode, or link count")
    fd = os.open(path, os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0))
    try:
        opened = os.fstat(fd)
        if _source_identity(before) != _source_identity(opened):
            raise ValueError("backup artifact changed while opening")
        digest = hashlib.sha256()
        while True:
            chunk = os.read(fd, 1024 * 1024)
            if not chunk:
                break
            digest.update(chunk)
        after = os.fstat(fd)
        if _source_identity(opened) != _source_identity(after):
            raise ValueError("backup artifact changed while hashing")
        return digest.hexdigest(), after
    finally:
        os.close(fd)


def validate_backup(workspace: FixtureWorkspace, directory: Path, *, expected_plan_digest: str | None = None) -> dict[str, Any]:
    workspace = open_workspace(workspace.root)
    directory = safe_external_destination(directory)
    if directory.parent != workspace.backup:
        raise ValueError("backup must be a direct child of its fixture backup subtree")
    anchor_path = backup_anchor(workspace, directory)
    directory_stat = directory.lstat()
    if not stat.S_ISDIR(directory_stat.st_mode) or stat.S_IMODE(directory_stat.st_mode) != 0o700 or directory_stat.st_uid != os.getuid():
        raise ValueError("backup directory must be a real directory with mode 0700")
    manifest_path = directory / "backup-manifest.json"
    try:
        manifest_stat = manifest_path.lstat()
    except OSError as exc:
        raise ValueError("backup manifest missing or inaccessible") from exc
    try:
        manifest_bytes, manifest_stat = _read_private_regular(manifest_path)
        manifest = strict_json_loads(manifest_bytes.decode("utf-8"))
    except (OSError, ValueError) as exc:
        raise ValueError(f"backup manifest missing or malformed: {exc}") from exc
    if manifest.get("schema_version") != BACKUP_SCHEMA or manifest.get("kind") != "guampy-host-backup":
        raise ValueError("unsupported backup manifest schema")
    validate_json_schema(manifest, REPO_ROOT / "schemas/deployment-backup-v2.schema.json", "backup manifest")
    if set(manifest) != {"schema_version", "kind", "status", "simulation", "plan_sha256", "device_inventory_digest", "files", "complete"}:
        raise ValueError("backup manifest has unknown or missing fields")
    if manifest.get("simulation") is not True:
        raise ValueError("real device backup manifests are not supported by this alpha.4 validator")
    if (not isinstance(manifest.get("plan_sha256"), str) or not re.fullmatch(r"[0-9a-f]{64}", manifest["plan_sha256"]) or
            not isinstance(manifest.get("device_inventory_digest"), str) or
            not re.fullmatch(r"[0-9a-f]{64}", manifest["device_inventory_digest"])):
        raise ValueError("backup plan or inventory digest is malformed")
    if not manifest.get("complete") or manifest.get("status") != "complete":
        raise ValueError("backup is incomplete or interrupted")
    if expected_plan_digest and manifest.get("plan_sha256") != expected_plan_digest:
        raise ValueError("backup belongs to a different deployment plan")
    try:
        ast = anchor_path.lstat()
    except OSError as exc:
        raise ValueError("backup integrity anchor is missing or inaccessible") from exc
    try:
        anchor_bytes, ast = _read_private_regular(anchor_path)
        anchor = strict_json_loads(anchor_bytes.decode("utf-8"))
        validate_json_schema(anchor, REPO_ROOT / "schemas/deployment-backup-anchor-v1.schema.json", "backup integrity anchor")
    except (OSError, UnicodeError, ValueError) as exc:
        raise ValueError("backup integrity anchor is missing, malformed, or unsafe") from exc
    if (not isinstance(anchor, dict) or set(anchor) != {"schema_version", "kind", "backup_manifest_sha256", "plan_sha256", "backup_name"} or
            anchor.get("schema_version") != 1 or anchor.get("kind") != "guampy-backup-integrity-anchor" or
            anchor.get("backup_name") != directory.name or anchor.get("plan_sha256") != manifest.get("plan_sha256") or
            anchor.get("backup_manifest_sha256") != hashlib.sha256(manifest_bytes).hexdigest()):
        raise ValueError("backup integrity anchor is missing, unsafe, or mismatched")
    failures=[]
    entries = manifest.get("files", [])
    if not isinstance(entries, list):
        raise ValueError("backup manifest files field must be an array")
    expected_paths: set[str] = set()
    for item in entries:
        if (not isinstance(item, dict) or set(item) != {"path", "kind", "size_bytes", "original_mode", "backup_mode", "uid", "gid", "mtime_ns", "sha256"} or
                not isinstance(item.get("path"), str)):
            failures.append("malformed backup manifest entry")
            continue
        if item["path"] in expected_paths:
            failures.append(f"duplicate backup manifest path: {item['path']}")
        expected_paths.add(item["path"])
        rel=item.get("path")
        try: target=safe_relative_path(directory, rel)
        except (ValueError, TypeError) as exc:
            failures.append(str(exc)); continue
        try: st=target.lstat()
        except OSError:
            failures.append(f"missing backup artifact: {rel}"); continue
        if item.get("kind")=="file":
            try:
                actual_digest, opened_stat = _hash_backup_file(target)
            except (OSError, ValueError) as exc:
                failures.append(f"backup artifact unsafe or unreadable: {rel}")
                continue
            if (opened_stat.st_size != item.get("size_bytes") or actual_digest != item.get("sha256")):
                failures.append(f"backup artifact integrity or mode failure: {rel}")
        else:
            failures.append(f"unsupported backup item kind: {rel}")
    actual_paths: set[str] = set()
    for current, dirs, files in os.walk(directory, followlinks=False):
        current_path = Path(current)
        for name in list(dirs):
            item_path = current_path / name
            dst = item_path.lstat()
            if not stat.S_ISDIR(dst.st_mode) or stat.S_IMODE(dst.st_mode) != 0o700 or dst.st_uid != os.getuid():
                failures.append(f"backup directory mode, owner, or type failure: {item_path.relative_to(directory)}")
            rel = item_path.relative_to(directory).as_posix()
            if item_path.is_symlink():
                actual_paths.add(rel)
                dirs.remove(name)
        for name in files:
            item_path = current_path / name
            fst = item_path.lstat()
            if not stat.S_ISREG(fst.st_mode) or fst.st_nlink != 1 or fst.st_uid != os.getuid():
                failures.append(f"backup file type, owner, or link-count failure: {item_path.relative_to(directory)}")
            rel = item_path.relative_to(directory).as_posix()
            if rel != "backup-manifest.json":
                actual_paths.add(rel)
    if actual_paths != expected_paths:
        failures.append("backup contains unlisted or missing paths")
    if failures:
        raise ValueError("backup validation failed: " + "; ".join(failures))
    return {"status":"verified", "files":len(manifest.get("files",[])), "plan_sha256":manifest.get("plan_sha256"),
            "device_inventory_digest":manifest.get("device_inventory_digest"), "simulation":bool(manifest.get("simulation"))}
