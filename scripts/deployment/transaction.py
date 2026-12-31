"""Fixture-only replacement journal. It is not a device installer or OS sandbox."""
from __future__ import annotations

import fcntl
import hashlib
import os
import re
import secrets
import shutil
import stat
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

from .core import (JOURNAL_SCHEMA, REPO_ROOT, safe_relative_path, strict_json_loads,
                   write_json_atomic, open_directory_nofollow, validate_json_schema)
from .fixture import FixtureWorkspace, _file_record, open_workspace
from .planning import validate_approval, validate_nonoverlapping_targets, validate_plan

STATES = {"created", "prepared", "applying", "interrupted", "completed", "rollback_required", "rolled_back", "recovery_blocked"}
OP_STATES = {"pending", "backup_published", "staged", "replaced", "rolled_back"}
TRANSITIONS = {"created": {"prepared"}, "prepared": {"applying", "rolled_back", "recovery_blocked"},
               "applying": {"interrupted", "completed", "rolled_back", "recovery_blocked"},
               "interrupted": {"rolled_back", "recovery_blocked"},
               "recovery_blocked": {"rolled_back", "recovery_blocked"},
               "completed": {"recovery_blocked"}, "rolled_back": {"recovery_blocked"}}


class TransactionInterrupted(RuntimeError):
    pass


def _event(journal: dict[str, Any], state: str, note: str) -> None:
    if state not in STATES:
        raise ValueError("invalid transaction state")
    current = journal.get("state")
    if current is not None and state not in TRANSITIONS.get(current, set()):
        raise ValueError(f"illegal transaction transition: {current} -> {state}")
    journal["state"] = state
    journal.setdefault("events", []).append({"state": state, "note": note,
                                             "at_utc": datetime.now(timezone.utc).isoformat()})


def _save(path: Path, journal: dict[str, Any]) -> None:
    write_json_atomic(path, journal, 0o600)


def _lock(workspace: FixtureWorkspace):
    path = workspace.journal / ".lock"
    fd = os.open(path, os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o600)
    fcntl.flock(fd, fcntl.LOCK_EX)
    return fd


def _hash_fd(fd: int) -> str:
    digest = hashlib.sha256()
    os.lseek(fd, 0, os.SEEK_SET)
    while True:
        chunk = os.read(fd, 1024 * 1024)
        if not chunk:
            return digest.hexdigest()
        digest.update(chunk)


def _open_regular(root: Path, relative: str, *, write: bool = False) -> tuple[int, os.stat_result]:
    path = safe_relative_path(root, relative, allow_symlink=False)
    flags = (os.O_RDWR if write else os.O_RDONLY) | getattr(os, "O_NOFOLLOW", 0)
    fd = os.open(path, flags)
    st = os.fstat(fd)
    if not stat.S_ISREG(st.st_mode) or st.st_nlink != 1:
        os.close(fd)
        raise ValueError(f"transaction path must be a single-link regular file: {relative}")
    return fd, st


def _assert_record(root: Path, relative: str, expected: dict[str, Any] | None, label: str) -> None:
    actual = _file_record(root, relative, optional=expected is None)
    if actual != expected:
        raise ValueError(f"{label} drift detected: {relative}")


def _copy_fd_to_new(source_fd: int, destination: Path, mode: int, expected_sha256: str,
                    expected_target: dict[str, Any] | None = None,
                    metadata: dict[str, Any] | None = None,
                    expected_source: dict[str, Any] | None = None) -> None:
    parent_fd = open_directory_nofollow(destination.parent)
    name = destination.name
    temp_name = f".{name}.guampy-{secrets.token_hex(16)}.tmp"
    fd = os.open(temp_name, os.O_WRONLY | os.O_CREAT | os.O_EXCL | getattr(os, "O_NOFOLLOW", 0), 0o600, dir_fd=parent_fd)
    try:
        source_before = os.fstat(source_fd)
        if not stat.S_ISREG(source_before.st_mode) or source_before.st_nlink != 1 or \
                (expected_source is not None and _record_from_stat(source_before, _hash_fd(source_fd)) != expected_source):
            raise ValueError("source type or metadata changed before staging")
        os.lseek(source_fd, 0, os.SEEK_SET)
        digest = hashlib.sha256()
        while True:
            data = os.read(source_fd, 1024 * 1024)
            if not data:
                break
            digest.update(data)
            view = memoryview(data)
            while view:
                written = os.write(fd, view)
                view = view[written:]
        if metadata:
            os.fchown(fd, metadata["uid"], metadata["gid"])
        os.fchmod(fd, mode)
        if metadata:
            os.utime(fd, ns=(metadata["mtime_ns"], metadata["mtime_ns"]))
        source_after = os.fstat(source_fd)
        if _stat_race_identity(source_before) != _stat_race_identity(source_after):
            raise ValueError("source mutated while staging")
        os.fsync(fd)
        if digest.hexdigest() != expected_sha256:
            raise ValueError("staged bytes changed during copy; replacement not published")
        temp_stat = os.fstat(fd)
        if (not stat.S_ISREG(temp_stat.st_mode) or temp_stat.st_nlink != 1 or
                stat.S_IMODE(temp_stat.st_mode) != mode or
                (metadata is not None and (temp_stat.st_uid != metadata["uid"] or temp_stat.st_gid != metadata["gid"] or
                                           temp_stat.st_mtime_ns != metadata["mtime_ns"]))):
            raise ValueError("staged replacement metadata verification failed")
        current = None
        try:
            target_fd = os.open(name, os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0), dir_fd=parent_fd)
        except FileNotFoundError:
            pass
        else:
            try:
                target_stat = os.fstat(target_fd)
                if not stat.S_ISREG(target_stat.st_mode) or target_stat.st_nlink != 1:
                    raise ValueError("target type or hardlink changed before replacement")
                current = {"sha256": _hash_fd(target_fd), "mode": format(stat.S_IMODE(target_stat.st_mode), "04o"),
                           "uid": target_stat.st_uid, "gid": target_stat.st_gid, "size_bytes": target_stat.st_size,
                           "mtime_ns": target_stat.st_mtime_ns}
            finally:
                os.close(target_fd)
        if current != expected_target:
            raise ValueError("target drift detected immediately before replacement")
        os.close(fd)
        os.replace(temp_name, name, src_dir_fd=parent_fd, dst_dir_fd=parent_fd)
        os.fsync(parent_fd)
    except BaseException:
        try:
            os.close(fd)
        except OSError:
            pass
        try:
            os.unlink(temp_name, dir_fd=parent_fd)
        except FileNotFoundError:
            pass
        raise
    finally:
        os.close(parent_fd)


def _journal_path(workspace: FixtureWorkspace, plan_digest: str) -> Path:
    path = workspace.journal / f"{plan_digest}.json"
    if path.exists() or path.is_symlink():
        raise ValueError("a journal already exists for this plan; inspect or recover it first")
    return path


def _stat_race_identity(st: os.stat_result) -> tuple[int, ...]:
    return (st.st_dev, st.st_ino, st.st_size, st.st_mtime_ns, st.st_ctime_ns,
            stat.S_IMODE(st.st_mode), st.st_uid, st.st_gid, st.st_nlink)


def _record_from_stat(st: os.stat_result, digest: str) -> dict[str, Any]:
    return {"sha256": digest, "mode": format(stat.S_IMODE(st.st_mode), "04o"),
            "uid": st.st_uid, "gid": st.st_gid, "size_bytes": st.st_size,
            "mtime_ns": st.st_mtime_ns}


def _new_record(op: dict[str, Any]) -> dict[str, Any]:
    return {"sha256": op["new_sha256"], "mode": op["replacement_mode"],
            "uid": op["replacement_metadata"]["uid"], "gid": op["replacement_metadata"]["gid"],
            "size_bytes": op["source_record"]["size_bytes"],
            "mtime_ns": op["replacement_metadata"]["mtime_ns"]}


def simulate_atomic_replace(workspace: FixtureWorkspace, plan: dict[str, Any], approval: dict[str, Any], *,
                            fault_after: int | None = None) -> dict[str, Any]:
    """Apply only a validated, approved plan to an initialized disposable fixture."""
    workspace = open_workspace(workspace.root)
    digest = validate_plan(plan)
    validate_approval(plan, approval)
    if plan.get("mode") != "simulation" or plan.get("request", {}).get("workspace_id") != workspace.workspace_id:
        raise ValueError("plan is not bound to this initialized fixture workspace")
    operations = [op for op in plan["operations"] if op.get("component") == "fixture"]
    if not operations or len(operations) != len(plan["operations"]):
        raise ValueError("fixture transaction requires only bound fixture operations")
    lock_fd = _lock(workspace)
    try:
        journal_path = _journal_path(workspace, digest)
        txn_id = secrets.token_hex(16)
        rollback_root = workspace.backup / txn_id
        rollback_root.mkdir(mode=0o700)
        journal = {"schema_version": JOURNAL_SCHEMA, "kind": "guampy-transaction-journal",
                   "simulation": True, "workspace_id": workspace.workspace_id, "plan_sha256": digest,
                   "state": "created", "operations": [], "events": [], "rollback_dir": txn_id}
        for index, operation in enumerate(operations, 1):
            expected_source = {"sha256": operation["source_sha256"], "mode": operation["source_mode"],
                               "uid": operation["source_uid"], "gid": operation["source_gid"],
                               "size_bytes": operation["source_size_bytes"], "mtime_ns": operation["source_mtime_ns"]}
            expected_target = None
            if operation["target_exists"]:
                expected_target = {"sha256": operation["target_sha256"], "mode": operation["target_mode"],
                                   "uid": operation["target_uid"], "gid": operation["target_gid"],
                                   "size_bytes": operation["target_size_bytes"], "mtime_ns": operation["target_mtime_ns"]}
            _assert_record(workspace.source, operation["source"], expected_source, "source")
            _assert_record(workspace.target, operation["target"], expected_target, "target")
            journal["operations"].append({"index": index, "source": operation["source"], "target": operation["target"],
                                          "source_record": expected_source, "target_record": expected_target,
                                          "new_sha256": operation["source_sha256"], "replacement_mode": operation["replacement_mode"],
                                          "replacement_metadata": {"uid": operation["replacement_uid"], "gid": operation["replacement_gid"],
                                                                    "mtime_ns": operation["replacement_mtime_ns"]},
                                          "state": "pending", "preimage": f"{index:04d}.before" if expected_target else None})
        _event(journal, "prepared", "all source and target state bound to approved plan")
        _save(journal_path, journal)
        _event(journal, "applying", "fixture simulation started")
        _save(journal_path, journal)
        for op in journal["operations"]:
            _assert_record(workspace.source, op["source"], op["source_record"], "source")
            _assert_record(workspace.target, op["target"], op["target_record"], "target")
            if op["target_record"] is not None:
                src_fd, _ = _open_regular(workspace.target, op["target"], write=False)
                try:
                    preimage = rollback_root / op["preimage"]
                    _copy_fd_to_new(src_fd, preimage, 0o600, op["target_record"]["sha256"], None,
                                    expected_source=op["target_record"])
                    dfd = os.open(rollback_root, os.O_RDONLY | os.O_DIRECTORY)
                    os.fsync(dfd); os.close(dfd)
                finally:
                    os.close(src_fd)
                op["state"] = "backup_published"
                _save(journal_path, journal)
            src_fd, _ = _open_regular(workspace.source, op["source"])
            try:
                dest = safe_relative_path(workspace.target, op["target"], allow_symlink=False)
                dest.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
                op["state"] = "staged"
                _save(journal_path, journal)
                _copy_fd_to_new(src_fd, dest, int(op["replacement_mode"], 8), op["new_sha256"],
                                op["target_record"], op["replacement_metadata"], op["source_record"])
            finally:
                os.close(src_fd)
            actual = _file_record(workspace.target, op["target"])
            if actual != _new_record(op):
                raise ValueError(f"replacement verification failed: {op['target']}")
            op["state"] = "replaced"
            _save(journal_path, journal)
            if fault_after is not None and op["index"] >= fault_after:
                _event(journal, "interrupted", "injected interruption after durable replacement")
                _save(journal_path, journal)
                raise TransactionInterrupted("injected transaction interruption")
        _event(journal, "completed", "fixture replacements verified")
        _save(journal_path, journal)
        return journal
    except BaseException:
        raise
    finally:
        os.close(lock_fd)


def _validate_journal(journal: Any, workspace: FixtureWorkspace) -> None:
    validate_json_schema(journal, REPO_ROOT / "schemas/deployment-journal-v2.schema.json", "transaction journal")
    keys = {"schema_version", "kind", "simulation", "workspace_id", "plan_sha256", "state", "operations", "events", "rollback_dir"}
    if not isinstance(journal, dict) or set(journal) != keys:
        raise ValueError("journal fields are malformed")
    if (journal.get("schema_version") != JOURNAL_SCHEMA or journal.get("kind") != "guampy-transaction-journal" or
            journal.get("simulation") is not True or journal.get("workspace_id") != workspace.workspace_id or
            journal.get("state") not in STATES or not isinstance(journal.get("operations"), list) or
            not isinstance(journal.get("events"), list) or not isinstance(journal.get("rollback_dir"), str)):
        raise ValueError("journal schema, workspace, or state is invalid")
    if not re.fullmatch(r"[0-9a-f]{64}", str(journal.get("plan_sha256"))) or not re.fullmatch(r"[0-9a-f]{32}", journal["rollback_dir"]):
        raise ValueError("journal digest or rollback identity is malformed")
    if not journal["events"] or not journal["operations"]:
        raise ValueError("journal transition history is missing")
    previous = "created"
    for event in journal["events"]:
        if (not isinstance(event, dict) or set(event) != {"state", "note", "at_utc"} or
                event.get("state") not in TRANSITIONS.get(previous, set()) or
                not isinstance(event.get("note"), str) or len(event["note"]) > 240 or
                not isinstance(event.get("at_utc"), str)):
            raise ValueError("journal contains an illegal or malformed state transition")
        try:
            datetime.fromisoformat(event["at_utc"].replace("Z", "+00:00"))
        except (ValueError, TypeError):
            raise ValueError("journal transition timestamp is malformed")
        previous = event["state"]
    if previous != journal["state"]:
        raise ValueError("journal current state does not match its durable transition history")
    seen_targets: set[str] = set()
    record_keys = {"sha256", "mode", "uid", "gid", "size_bytes", "mtime_ns"}
    for index, op in enumerate(journal["operations"], 1):
        if (not isinstance(op, dict) or set(op) != {"index", "source", "target", "source_record", "target_record",
                                          "new_sha256", "replacement_mode", "replacement_metadata", "state", "preimage"} or
                type(op.get("index")) is not int or op.get("index") != index or op.get("state") not in OP_STATES or
                not isinstance(op.get("source"), str) or not isinstance(op.get("target"), str) or
                not re.fullmatch(r"[0-9a-f]{64}", str(op.get("new_sha256"))) or
                not re.fullmatch(r"[0-7]{4}", str(op.get("replacement_mode")))):
            raise ValueError("journal operation record is malformed")
        try:
            safe_relative_path(workspace.source, op["source"], allow_symlink=False)
            safe_relative_path(workspace.target, op["target"], allow_symlink=False)
        except (ValueError, TypeError):
            raise ValueError("journal operation path is unsafe")
        if op["target"] in seen_targets:
            raise ValueError("journal operation targets are not unique")
        seen_targets.add(op["target"])
        source_record, target_record, metadata = op.get("source_record"), op.get("target_record"), op.get("replacement_metadata")
        if (not isinstance(source_record, dict) or set(source_record) != record_keys or
                (target_record is not None and (not isinstance(target_record, dict) or set(target_record) != record_keys)) or
                not isinstance(metadata, dict) or set(metadata) != {"uid", "gid", "mtime_ns"}):
            raise ValueError("journal operation record is malformed")
        for record in (source_record, target_record):
            if record is None:
                continue
            if (not re.fullmatch(r"[0-9a-f]{64}", str(record.get("sha256"))) or
                    not re.fullmatch(r"[0-7]{4}", str(record.get("mode"))) or
                    any(type(record.get(key)) is not int or record[key] < 0 for key in ("uid", "gid", "size_bytes", "mtime_ns"))):
                raise ValueError("journal operation record metadata is malformed")
        if (source_record["sha256"] != op["new_sha256"] or
                any(type(metadata.get(key)) is not int or metadata[key] < 0 for key in ("uid", "gid", "mtime_ns")) or
                op["preimage"] != (f"{index:04d}.before" if target_record is not None else None)):
            raise ValueError("journal operation replacement binding is malformed")
    validate_nonoverlapping_targets([op["target"] for op in journal["operations"]])
    if journal["state"] == "completed" and any(op["state"] != "replaced" for op in journal["operations"]):
        raise ValueError("completed journal has incomplete operation states")
    if journal["state"] == "rolled_back" and any(op["state"] != "rolled_back" for op in journal["operations"]):
        raise ValueError("rolled-back journal has incomplete operation states")


def recover_simulated_transaction(workspace: FixtureWorkspace, journal_path: Path) -> dict[str, Any]:
    workspace = open_workspace(workspace.root)
    journal_path = journal_path.absolute()
    if journal_path.parent != workspace.journal or journal_path.is_symlink():
        raise ValueError("journal must be a regular file in the fixture journal subtree")
    lock_fd = _lock(workspace)
    try:
        st = journal_path.lstat()
        if not stat.S_ISREG(st.st_mode) or st.st_uid != os.getuid() or stat.S_IMODE(st.st_mode) != 0o600:
            raise ValueError("journal must be an owned regular mode-0600 file")
        journal = strict_json_loads(journal_path.read_text(encoding="utf-8"))
        _validate_journal(journal, workspace)
        if journal["state"] == "completed":
            try:
                drift = any(_file_record(workspace.target, op["target"], optional=True) != _new_record(op)
                            for op in journal["operations"])
            except OSError:
                drift = True
            if drift:
                _persist_recovery_failure(journal_path, journal, "completed transaction target drift detected")
                raise ValueError("completed transaction target drift detected")
            return {"status": journal["state"], "changed": False, "journal": journal}
        if journal["state"] == "rolled_back":
            try:
                drift = any(_file_record(workspace.target, op["target"], optional=True) != op["target_record"]
                            for op in journal["operations"])
            except OSError:
                drift = True
            if drift:
                _persist_recovery_failure(journal_path, journal, "rolled-back transaction target drift detected")
                raise ValueError("rolled-back transaction target drift detected")
            return {"status": journal["state"], "changed": False, "journal": journal}
        rollback_root = workspace.backup / journal["rollback_dir"]
        if rollback_root.is_symlink() or (rollback_root.exists() and (not rollback_root.is_dir() or stat.S_IMODE(rollback_root.stat().st_mode) != 0o700)):
            _persist_recovery_failure(journal_path, journal, "rollback directory is unsafe")
            raise ValueError("rollback directory is unsafe")
        for op in reversed(journal["operations"]):
            try:
                target = safe_relative_path(workspace.target, op["target"], allow_symlink=False)
                actual = _file_record(workspace.target, op["target"], optional=True)
                if op["state"] == "rolled_back":
                    if actual != op["target_record"]:
                        raise ValueError(f"previously rolled-back target drift detected: {op['target']}")
                    continue
                if op["target_record"] is None:
                    if actual is None:
                        op["state"] = "rolled_back"
                    elif actual == _new_record(op):
                        target.unlink()
                        dfd = os.open(target.parent, os.O_RDONLY | os.O_DIRECTORY); os.fsync(dfd); os.close(dfd)
                        op["state"] = "rolled_back"
                    else:
                        raise ValueError(f"target drift prevents rollback: {op['target']}")
                else:
                    old = op["target_record"]
                    if actual == old:
                        op["state"] = "rolled_back"
                    elif actual == _new_record(op):
                        pfd, pst = _open_regular(rollback_root, op["preimage"])
                        try:
                            if _hash_fd(pfd) != old["sha256"] or pst.st_nlink != 1:
                                raise ValueError("rollback preimage is missing or corrupt")
                            _copy_fd_to_new(pfd, target, int(old["mode"], 8), old["sha256"], actual, old)
                        finally:
                            os.close(pfd)
                        restored = _file_record(workspace.target, op["target"])
                        if restored != old:
                            raise ValueError("restored target failed content or mode verification")
                        op["state"] = "rolled_back"
                    else:
                        raise ValueError(f"target drift prevents rollback: {op['target']}")
                _save(journal_path, journal)
            except (OSError, ValueError) as exc:
                _persist_recovery_failure(journal_path, journal,
                                          f"recovery blocked for operation {op.get('index')}: {type(exc).__name__}: {exc}")
                raise ValueError(f"recovery is blocked for operation {op.get('index')}: {exc}") from exc
        if not all(op["state"] == "rolled_back" for op in journal["operations"]):
            raise ValueError("rollback incomplete; journal remains recoverable")
        _event(journal, "rolled_back", "all fixture targets restored and verified")
        _save(journal_path, journal)
        return {"status": "rolled_back", "changed": True, "journal": journal}
    finally:
        os.close(lock_fd)


def _persist_recovery_failure(journal_path: Path, journal: dict[str, Any], note: str) -> None:
    if journal["state"] in ("completed", "rolled_back"):
        _event(journal, "recovery_blocked", note[:240])
    elif journal["state"] != "recovery_blocked":
        _event(journal, "recovery_blocked", note[:240])
    elif not journal["events"] or journal["events"][-1].get("note") != note[:240]:
        _event(journal, "recovery_blocked", note[:240])
    _save(journal_path, journal)
