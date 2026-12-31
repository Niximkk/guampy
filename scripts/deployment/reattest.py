"""Read-only re-attestation of the legacy alpha.3 top-level manifest."""
from __future__ import annotations

import hashlib
import importlib.util
import json
import os
import re
import stat
import subprocess
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

from .artifacts import _public_key_der_matches, _verify_module
from .bootimg import BootImageError, check_capacity, inspect_boot_image
from .core import REPO_ROOT, safe_relative_path, strict_json_loads

EXPECTED_STAGES = ("bootstrap", "sources", "patches", "runtime-go", "network-daemon", "docker-clis",
                   "kernel-modules", "libseccomp", "runtime", "ssh", "magisk-native", "boot-inputs",
                   "overlay", "boot-image", "stage", "artifact-validation")


def _sha256(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(block)
    return digest.hexdigest()


def reattest_legacy_alpha3(manifest_path: Path, artifact_root: Path,
                           profile: dict[str, Any]) -> dict[str, Any]:
    """Compare all v1 recorded file hashes and record *current* metadata separately."""
    raw = manifest_path.read_bytes()
    manifest = strict_json_loads(raw.decode("utf-8"))
    if (not isinstance(manifest, dict) or manifest.get("schema_version") != 1 or manifest.get("project") != "Guampy" or
            not isinstance(manifest.get("stages"), list) or not isinstance(manifest.get("artifact_sha256"), dict)):
        raise ValueError("expected the historical alpha.3 top-level schema-v1 build manifest")
    if tuple(stage.get("name") for stage in manifest["stages"] if isinstance(stage, dict)) != EXPECTED_STAGES:
        raise ValueError("historical manifest does not contain the ordered 16-stage pipeline")
    root = artifact_root.resolve(strict=True)
    if root == REPO_ROOT.resolve() or REPO_ROOT.resolve() in root.parents:
        raise ValueError("historical artifact root must be outside the repository")
    recorded = manifest["artifact_sha256"]
    if len(recorded) != 130:
        raise ValueError(f"historical alpha.3 manifest expected 130 file hashes; found {len(recorded)}")
    stage_records: dict[str, dict[str, str]] = {}
    for stage in manifest["stages"]:
        if not isinstance(stage.get("outputs"), dict):
            raise ValueError("historical stage output map is malformed")
        stage_records[stage["name"]] = stage["outputs"]
    observed: list[dict[str, Any]] = []
    mismatches: list[str] = []
    for relative, expected in sorted(recorded.items()):
        if not isinstance(relative, str) or not isinstance(expected, str) or not re.fullmatch(r"[0-9a-f]{64}", expected):
            mismatches.append("malformed original hash record")
            continue
        try:
            path = safe_relative_path(root, relative, allow_symlink=False)
            st = path.lstat()
        except (OSError, ValueError):
            mismatches.append(f"{relative}: missing or unsafe")
            continue
        if not stat.S_ISREG(st.st_mode) or st.st_nlink != 1:
            mismatches.append(f"{relative}: expected a single-link regular file")
            continue
        actual = _sha256(path)
        if actual != expected:
            mismatches.append(f"{relative}: original content hash mismatch")
        observed.append({"path": relative, "original_recorded_sha256": expected,
                         "currently_observed_sha256": actual,
                         "currently_observed_type": "regular_file",
                         "currently_observed_mode": format(stat.S_IMODE(st.st_mode), "04o"),
                         "currently_observed_size_bytes": st.st_size})
    stage_observations: list[dict[str, Any]] = []
    for relative in sorted({path for outputs in stage_records.values() for path in outputs}):
        try:
            path = safe_relative_path(root, relative)
            st = path.lstat()
        except (OSError, ValueError):
            stage_observations.append({"path": relative, "currently_observed_type": "missing_or_unsafe"})
            continue
        if stat.S_ISLNK(st.st_mode):
            stage_observations.append({"path": relative, "currently_observed_type": "symlink",
                                       "currently_observed_mode": format(stat.S_IMODE(st.st_mode), "04o"),
                                       "currently_observed_symlink_target": os.readlink(path)})
        else:
            kind = "regular_file" if stat.S_ISREG(st.st_mode) else "directory" if stat.S_ISDIR(st.st_mode) else "other"
            stage_observations.append({"path": relative, "currently_observed_type": kind,
                                       "currently_observed_mode": format(stat.S_IMODE(st.st_mode), "04o"),
                                       "currently_observed_nlink": st.st_nlink})
    module_relatives = sorted(path for path in recorded if path.startswith("kernel/vendor-modules-signed/") and path.endswith(".ko"))
    module_paths = [root / relative for relative in module_relatives]
    module_failures: list[str] = []
    if len(module_paths) != 51:
        module_failures.append(f"expected 51 recorded signed vendor modules; found {len(module_paths)}")
    module_stage = stage_records.get("kernel-modules", {})
    if any(module_stage.get(relative) != recorded.get(relative) for relative in module_relatives):
        module_failures.append("signed module set does not correspond to kernel-modules stage records")
    module_inodes: set[tuple[int, int]] = set()
    for relative, path in zip(module_relatives, module_paths):
        try:
            st = path.lstat()
        except OSError:
            module_failures.append(f"{relative}: module is unavailable")
            continue
        if not stat.S_ISREG(st.st_mode) or st.st_nlink != 1 or (st.st_dev, st.st_ino) in module_inodes:
            module_failures.append(f"{relative}: module is not a distinct single-link regular file")
        module_inodes.add((st.st_dev, st.st_ino))
    if not mismatches:
        release_path = root / "kernel/include/config/kernel.release"
        release = release_path.read_text(encoding="utf-8").strip() if release_path.is_file() else None
        cert = root / "kernel/certs/signing_key.x509"
        key = root / "kernel/certs/signing_key.pem"
        for module in module_paths:
            module_failures.extend(_verify_module(module, cert, release))
        signer_key_linkage = _public_key_der_matches(key, cert) if key.is_file() and cert.is_file() else False
        config_path = root / "kernel/.config"
        config = config_path.read_text(encoding="utf-8", errors="replace") if config_path.is_file() else ""
        config_linkage = ('CONFIG_MODULE_SIG_FORCE=y' in config and
                          'CONFIG_MODULE_SIG_KEY="certs/signing_key.pem"' in config)
        image_path = root / "kernel/arch/arm64/boot/Image"
        cert_bytes_present = bool(image_path.is_file() and cert.is_file() and cert.read_bytes() in image_path.read_bytes())
    else:
        signer_key_linkage = False
        config_linkage = False
        cert_bytes_present = False
        release = None
        module_failures.append("module signatures not evaluated because original artifact hashes did not all match")
    boot_path = root / "guamp-boot.img"
    boot_info: dict[str, Any]
    try:
        boot_info = inspect_boot_image(boot_path)
        capacity = profile.get("reported_device", {}).get("boot_metadata", {}).get("partition_capacity", {})
        cap_bytes = capacity.get("bytes") if type(capacity.get("bytes")) is int else None
        boot_info["capacity_comparison"] = check_capacity(
            boot_info, cap_bytes, evidence=capacity.get("evidence_class", "unknown"))
    except (OSError, BootImageError) as exc:
        boot_info = {"structural_status": "invalid", "error": type(exc).__name__}
    blockers = [
        "original schema-v1 build manifest is unsigned; source/build provenance is not authenticated",
        "current file modes are re-attested observations, not historical build-time metadata",
        "firmware input identity and exact boot partition relationship remain unresolved",
        "embedded certificate bytes do not establish kernel trusted-keyring membership or live module acceptance",
    ]
    if isinstance(boot_info.get("capacity_comparison"), dict) and boot_info["capacity_comparison"].get("status") == "oversized":
        blockers.append("historical boot image exceeds the profile's historically observed partition capacity")
    return {"schema_version": 1, "kind": "guampy-alpha3-historical-reattestation",
            "attested_utc": datetime.now(timezone.utc).isoformat(),
            "historical_integrity": {"original_manifest_sha256": hashlib.sha256(raw).hexdigest(),
                                     "original_manifest_schema_version": 1, "original_hash_count": len(recorded),
                                     "matched_hash_count": len(recorded) - len(mismatches),
                                     "mismatches": mismatches},
            "current_observations": observed,
            "current_stage_path_observations": stage_observations,
            "module_evidence": {"recorded_module_count": len(module_paths),
                                "signature_status": "verified" if not module_failures else "invalid_or_unavailable",
                                "signature_failures": module_failures,
                                "recorded_certificate_sha256": _sha256(root / "kernel/certs/signing_key.x509") if (root / "kernel/certs/signing_key.x509").is_file() else None,
                                "build_key_certificate_public_key_match": "verified" if signer_key_linkage else "unknown_or_invalid",
                                "config_records_forced_signature_and_certificate_path": config_linkage,
                                "certificate_bytes_in_generated_kernel_image": cert_bytes_present,
                                "live_kernel_trust": "unknown"},
            "boot_image": boot_info,
            "firmware_provenance": "unresolved",
            "deployment_status": "blocked",
            "deployment_blockers": blockers}
