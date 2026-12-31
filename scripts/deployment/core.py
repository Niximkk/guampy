"""Canonical data, path safety, and compatibility decisions."""
from __future__ import annotations

import hashlib
import json
import os
import re
import secrets
import stat
from pathlib import Path, PurePosixPath
from typing import Any

INVENTORY_SCHEMA = 1
PLAN_SCHEMA = 2
BACKUP_SCHEMA = 2
JOURNAL_SCHEMA = 2
ARTIFACT_REPORT_SCHEMA = 2
REPO_ROOT = Path(__file__).resolve().parents[2]
VALID_STATUSES = {"verified", "unknown", "unavailable", "incompatible", "historical"}


def canonical_json(value: Any) -> bytes:
    return json.dumps(value, sort_keys=True, separators=(",", ":"), ensure_ascii=False,
                      allow_nan=False).encode("utf-8")


def digest_bytes(value: bytes) -> str:
    return hashlib.sha256(value).hexdigest()


def digest_json(value: Any) -> str:
    return digest_bytes(canonical_json(value))


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            h.update(block)
    return h.hexdigest()


def read_json(path: Path, what: str) -> dict[str, Any]:
    try:
        value = strict_json_loads(path.read_text(encoding="utf-8"))
    except (OSError, UnicodeError, json.JSONDecodeError, ValueError) as exc:
        raise ValueError(f"cannot read {what}: {exc}") from exc
    if not isinstance(value, dict):
        raise ValueError(f"{what} must be a JSON object")
    return value


def _unique_object(pairs: list[tuple[str, Any]]) -> dict[str, Any]:
    result: dict[str, Any] = {}
    for key, value in pairs:
        if key in result:
            raise ValueError(f"duplicate JSON key: {key}")
        result[key] = value
    return result


def _reject_constant(value: str) -> None:
    raise ValueError(f"non-finite JSON number is forbidden: {value}")


def strict_json_loads(text: str) -> Any:
    return json.loads(text, object_pairs_hook=_unique_object, parse_constant=_reject_constant)


def validate_json_schema(value: Any, schema_path: Path, what: str) -> None:
    """Validate the deliberately small JSON Schema subset used by Guampy schemas."""
    schema = strict_json_loads(schema_path.read_text(encoding="utf-8"))

    def visit(node: Any, rule: dict[str, Any], where: str) -> None:
        typ = rule.get("type")
        matches = {"object": lambda v: isinstance(v, dict), "array": lambda v: isinstance(v, list),
                   "string": lambda v: isinstance(v, str), "integer": lambda v: isinstance(v, int) and not isinstance(v, bool),
                   "boolean": lambda v: isinstance(v, bool), "null": lambda v: v is None}
        if isinstance(typ, list):
            if not any(item in matches and matches[item](node) for item in typ):
                raise ValueError(f"{what} schema type error at {where}: expected one of {typ}")
        elif typ in matches and not matches[typ](node):
            raise ValueError(f"{what} schema type error at {where}: expected {typ}")
        if "const" in rule and node != rule["const"]:
            raise ValueError(f"{what} schema constant mismatch at {where}")
        if "enum" in rule and node not in rule["enum"]:
            raise ValueError(f"{what} schema enum mismatch at {where}")
        if typ == "object":
            props = rule.get("properties", {})
            missing = set(rule.get("required", [])) - set(node)
            if missing:
                raise ValueError(f"{what} schema required fields missing at {where}: {', '.join(sorted(missing))}")
            if rule.get("additionalProperties") is False and set(node) - set(props):
                raise ValueError(f"{what} schema has unknown fields at {where}")
            for key, sub in props.items():
                if key in node:
                    visit(node[key], sub, where + "." + key)
        if typ == "array":
            if len(node) < rule.get("minItems", 0) or ("maxItems" in rule and len(node) > rule["maxItems"]):
                raise ValueError(f"{what} schema array length mismatch at {where}")
            if "items" in rule:
                for index, item in enumerate(node):
                    visit(item, rule["items"], f"{where}[{index}]")
        if typ == "string" and "pattern" in rule and not re.fullmatch(rule["pattern"], node):
            raise ValueError(f"{what} schema pattern mismatch at {where}")
        if typ == "integer":
            if "minimum" in rule and node < rule["minimum"]:
                raise ValueError(f"{what} schema integer below minimum at {where}")
            if "maximum" in rule and node > rule["maximum"]:
                raise ValueError(f"{what} schema integer above maximum at {where}")

    if not isinstance(schema, dict):
        raise ValueError(f"{what} schema file is malformed")
    visit(value, schema, "$" )


def write_json_atomic(path: Path, value: dict[str, Any], mode: int = 0o600) -> None:
    if path.name in ("", ".", "..") or "/" in path.name:
        raise ValueError("atomic JSON destination must be a single path component")
    if not path.parent.is_dir():
        raise ValueError("atomic JSON destination parent must already exist as a directory")
    dir_fd = open_directory_nofollow(path.parent)
    temp_name = f".{path.name}.guampy-{secrets.token_hex(16)}.tmp"
    flags = os.O_WRONLY | os.O_CREAT | os.O_EXCL | getattr(os, "O_NOFOLLOW", 0)
    fd: int | None = None
    created = False
    try:
        fd = os.open(temp_name, flags, mode, dir_fd=dir_fd)
        created = True
        stream = os.fdopen(fd, "w", encoding="utf-8")
        fd = None
        with stream:
            json.dump(value, stream, indent=2, sort_keys=True, ensure_ascii=False)
            stream.write("\n")
            stream.flush()
            os.fsync(stream.fileno())
        os.chmod(temp_name, mode, dir_fd=dir_fd, follow_symlinks=False)
        os.replace(temp_name, path.name, src_dir_fd=dir_fd, dst_dir_fd=dir_fd)
        os.fsync(dir_fd)
    except BaseException:
        if fd is not None:
            try:
                os.close(fd)
            except OSError:
                pass
        if created:
            try:
                os.unlink(temp_name, dir_fd=dir_fd)
            except FileNotFoundError:
                pass
        raise
    finally:
        os.close(dir_fd)


def open_directory_nofollow(path: Path) -> int:
    absolute = path.absolute()
    fd = os.open("/", os.O_RDONLY | getattr(os, "O_DIRECTORY", 0))
    try:
        for part in absolute.parts[1:]:
            next_fd = os.open(part, os.O_RDONLY | getattr(os, "O_DIRECTORY", 0) | getattr(os, "O_NOFOLLOW", 0), dir_fd=fd)
            os.close(fd)
            fd = next_fd
        return fd
    except BaseException:
        os.close(fd)
        raise


def fsync_dir(path: Path) -> None:
    fd = os.open(path, os.O_RDONLY | getattr(os, "O_DIRECTORY", 0))
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def semantic_inventory(inventory: dict[str, Any]) -> dict[str, Any]:
    """Remove presentation/collection volatility, retaining all deployment inputs."""
    value = json.loads(json.dumps(inventory))
    value.pop("collected_utc", None)
    transport = value.get("transport")
    if isinstance(transport, dict):
        transport.pop("kind", None)
        transport.pop("target_alias", None)
    return value


def semantic_build_manifest(manifest: dict[str, Any]) -> dict[str, Any]:
    if manifest.get("schema_version") != 2 or manifest.get("project") != "Guampy":
        raise ValueError("expected a Guampy build-manifest schema version 2")
    stages = []
    for stage in manifest.get("stages", []):
        if not isinstance(stage, dict):
            raise ValueError("build manifest contains a malformed stage record")
        stages.append({k: stage.get(k) for k in ("name", "inputs", "outputs")})
    return {
        "schema_version": manifest["schema_version"],
        "stage_manifest_schema": manifest.get("stage_manifest_schema"),
        "project": manifest["project"],
        "source_revisions": manifest.get("source_revisions"),
        "toolchains": manifest.get("toolchains"),
        "stages": stages,
        "artifact_sha256": manifest.get("artifact_sha256"),
    }


def safe_relative_path(root: Path, relative: str, *, allow_symlink: bool = True) -> Path:
    p = PurePosixPath(relative)
    if p.is_absolute() or not p.parts or any(part in ("", ".", "..") for part in p.parts):
        raise ValueError(f"unsafe relative path: {relative!r}")
    target = root.joinpath(*p.parts)
    current = root
    for part in p.parts[:-1]:
        current = current / part
        if current.is_symlink():
            raise ValueError(f"symlinked parent component is not allowed: {relative}")
    if not allow_symlink and target.is_symlink():
        raise ValueError(f"symlink is not allowed: {relative}")
    # Resolve existing parent components without following the leaf itself.
    parent = target.parent.resolve(strict=False)
    base = root.resolve(strict=True)
    if parent != base and base not in parent.parents:
        raise ValueError(f"path escapes artifact root: {relative}")
    return target


def safe_external_destination(path: Path, repo_root: Path = REPO_ROOT) -> Path:
    candidate = path.expanduser().absolute()
    probe = candidate
    while probe != probe.parent:
        if probe.is_symlink():
            raise ValueError("destination path must not traverse symlinks")
        probe = probe.parent
    resolved = candidate.resolve(strict=False)
    repo = repo_root.resolve()
    if resolved == repo or repo in resolved.parents:
        raise ValueError("deployment state and backups must be outside the repository")
    return resolved


def profile_compatibility(inventory: dict[str, Any], profile: dict[str, Any]) -> dict[str, Any]:
    expected = profile.get("reported_device", {})
    observed = inventory.get("device", {})
    checks: list[dict[str, Any]] = []

    def check(name: str, actual: Any, wanted: Any, *, unknown_if_missing: bool = True) -> None:
        if actual is None or actual == "" or actual == "unknown":
            status = "unknown" if unknown_if_missing else "unavailable"
        elif name == "selinux" and isinstance(actual, str) and isinstance(wanted, str):
            status = "verified" if actual.lower() == wanted.lower() else "incompatible"
        else:
            status = "verified" if actual == wanted else "incompatible"
        checks.append({"name": name, "status": status, "expected": wanted, "observed": actual or "unavailable"})

    model = observed.get("model")
    if isinstance(model, str) and re.search(r"G\s*\(?9\)?\s*Play", model, re.I):
        model_status = "verified"
    elif model:
        model_status = "incompatible"
    else:
        model_status = "unknown"
    checks.append({"name": "model_family", "status": model_status, "observed": model or "unavailable"})
    check("codename", observed.get("codename"), expected.get("codename"))
    check("android_release", observed.get("android_release"), expected.get("android_release"))
    check("architecture", observed.get("architecture"), expected.get("userspace_architecture"))
    check("kernel_release", observed.get("kernel_release"), expected.get("kernel_release"))
    check("selinux", inventory.get("security", {}).get("selinux"), expected.get("selinux"))

    fw = inventory.get("firmware", {})
    family_status = fw.get("profile_family_match_status", "unknown")
    if family_status not in {"verified", "incompatible", "unknown", "unavailable"}:
        family_status = "unknown"
    checks.append({"name": "firmware_family", "status": family_status,
                   "expected": expected.get("firmware_build_family"),
                   "observed": "redacted; only comparison result is retained"})
    provenance = expected.get("firmware_provenance", {}).get("status", "unknown")
    checks.append({"name": "firmware_provenance", "status": "verified" if provenance == "verified" else "unknown",
                   "observed": provenance})

    cgroup = inventory.get("cgroups", {})
    checks.append({"name": "cgroup_layout", "status": cgroup.get("status", "unknown"),
                   "observed": cgroup.get("summary", "unavailable")})
    kernel = inventory.get("kernel", {})
    required = expected.get("kernel_requirements", [])
    config = kernel.get("config", {})
    for key in required:
        if not key.startswith("CONFIG_"):
            continue
        value = config.get(key)
        status = "verified" if value is True else "incompatible" if value is False else "unknown"
        checks.append({"name": key, "status": status, "observed": value if value is not None else "unavailable"})
    if "namespaces, cgroups, overlayfs, veth, bridge/netfilter, TUN and seccomp support" in required:
        for key in ("CONFIG_NAMESPACES", "CONFIG_CGROUPS", "CONFIG_OVERLAY_FS", "CONFIG_VETH", "CONFIG_BRIDGE",
                    "CONFIG_BRIDGE_NETFILTER", "CONFIG_TUN", "CONFIG_SECCOMP"):
            value = config.get(key)
            status = "verified" if value is True else "incompatible" if value is False else "unknown"
            checks.append({"name": key, "status": status, "observed": value if value is not None else "unavailable"})
    module_state = kernel.get("module_signature_enforcement", "unknown")
    checks.append({"name": "module_signature_enforcement",
                   "status": "verified" if module_state == "verified" else "incompatible" if module_state == "incompatible" else "unknown",
                   "observed": module_state})
    checks.append({"name": "module_signer_relationship",
                   "status": kernel.get("module_signer_relationship", "unknown"),
                   "observed": "must be cryptographically linked to the built kernel trust certificate"})

    statuses = {c["status"] for c in checks}
    result = "incompatible" if "incompatible" in statuses else "unknown" if statuses & {"unknown", "unavailable"} else "compatible"
    return {"schema_version": 1, "status": result, "checks": checks,
            "hard_blockers": [f"{c['name']}: {c['status']}" for c in checks if c["status"] != "verified"]}


def redact_transport_error(text: str, identifiers: tuple[str, ...] = ()) -> str:
    """Do not echo targets, addresses, identities, or local private paths."""
    clean = re.sub(r"[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+", "<target>", text)
    clean = re.sub(r"\b(?:\d{1,3}\.){3}\d{1,3}\b", "<address>", clean)
    clean = re.sub(r"\b[0-9]{8,20}\b", "<device-id>", clean)
    clean = re.sub(r"\b(?=[A-Za-z0-9_-]{8,}\b)(?=[A-Za-z0-9_-]*[A-Za-z])(?=[A-Za-z0-9_-]*\d)[A-Za-z0-9_-]+\b", "<device-id>", clean)
    clean = re.sub(r"(?i)\b(?:password|token|secret|authorization|identityfile)=?\S+", "<redacted>", clean)
    clean = re.sub(r"(?i)(?:[0-9a-f]{1,4}:){2,}[0-9a-f:]{1,}", "<address>", clean)
    clean = re.sub(r"(?:[A-Za-z]:\\|/)[^\s:'\"]+", "<path>", clean)
    for identifier in identifiers:
        if identifier:
            clean = clean.replace(identifier, "<device>" )
    return clean[:400]
