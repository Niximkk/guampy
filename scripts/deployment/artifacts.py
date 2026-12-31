"""Artifact manifest, mode, architecture, module-signature, and boot checks."""
from __future__ import annotations

import importlib.util
import json
import os
import re
import stat
import subprocess
from pathlib import Path, PurePosixPath
from typing import Any

from .core import (ARTIFACT_REPORT_SCHEMA, digest_json, safe_relative_path,
                   semantic_build_manifest, sha256_file, strict_json_loads)
from .bootimg import BootImageError, check_capacity, inspect_boot_image, resolve_partition_capacity


def load_build_manifest(path: Path) -> tuple[dict[str, Any], str]:
    try:
        raw = path.read_bytes()
        manifest = strict_json_loads(raw.decode("utf-8"))
    except (OSError, json.JSONDecodeError) as exc:
        raise ValueError(f"cannot read build manifest: {exc}") from exc
    if not isinstance(manifest, dict):
        raise ValueError("build manifest must be a JSON object")
    if manifest.get("schema_version") != 2 or manifest.get("project") != "Guampy":
        raise ValueError("unsupported or malformed Guampy build manifest; expected schema version 2")
    if manifest.get("device_access") is not False:
        raise ValueError("build manifest must explicitly declare device_access=false")
    if manifest.get("stage_manifest_schema") != 2:
        raise ValueError("unsupported stage manifest schema; expected version 2")
    if not isinstance(manifest.get("stages"), list) or not isinstance(manifest.get("artifact_sha256"), dict) or not manifest["artifact_sha256"]:
        raise ValueError("build manifest is missing stages or artifact_sha256")
    if not isinstance(manifest.get("source_revisions"), dict) or not manifest["source_revisions"] or not isinstance(manifest.get("toolchains"), dict) or not manifest["toolchains"]:
        raise ValueError("build manifest is missing source revision or toolchain provenance")
    expected_stages = ("bootstrap", "sources", "patches", "runtime-go", "network-daemon", "docker-clis",
                       "kernel-modules", "libseccomp", "runtime", "ssh", "magisk-native", "boot-inputs",
                       "overlay", "boot-image", "stage", "artifact-validation")
    names = [item.get("name") for item in manifest["stages"] if isinstance(item, dict)]
    if len(names) != len(manifest["stages"]) or tuple(names) != expected_stages:
        raise ValueError("build manifest does not contain the complete ordered 16-stage alpha.3 pipeline")
    if not all(isinstance(item.get("outputs"), dict) and bool(item["outputs"]) and isinstance(item.get("inputs"), dict)
               for item in manifest["stages"]):
        raise ValueError("build manifest contains an empty or malformed stage input/output record")
    return manifest, digest_json(semantic_build_manifest(manifest))


def _elf_machine(path: Path) -> int | None:
    """Return ELF e_machine without invoking host binutils; None for non-ELF."""
    with path.open("rb") as stream:
        header = stream.read(20)
    if len(header) < 20 or header[:4] != b"\x7fELF":
        return None
    if header[4] != 2 or header[5] not in (1, 2):
        return -1
    return int.from_bytes(header[18:20], "little" if header[5] == 1 else "big")


def _verify_module(module: Path, certificate: Path, expected_release: str | None) -> list[str]:
    failures: list[str] = []
    modinfo = next((p for p in (Path("/usr/sbin/modinfo"), Path("/usr/bin/modinfo"), Path("/sbin/modinfo"))
                    if p.is_file() and p.stat().st_uid == 0 and not (p.stat().st_mode & 0o022) and os.access(p, os.X_OK)), None)
    if modinfo is None:
        return [f"{module.name}: trusted modinfo unavailable"]
    try:
        result = subprocess.run([str(modinfo), str(module)], capture_output=True, text=True, timeout=15,
                                env={"PATH": "/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL": "C"})
    except (OSError, subprocess.SubprocessError):
        return [f"{module.name}: modinfo unavailable"]
    if result.returncode:
        failures.append(f"{module.name}: modinfo failed")
        return failures
    fields: dict[str, str] = {}
    for line in result.stdout.splitlines():
        if ":" in line:
            key, value = line.split(":", 1)
            fields[key.strip()] = value.strip()
    vermagic = fields.get("vermagic", "")
    if not vermagic:
        failures.append(f"{module.name}: vermagic missing")
    elif expected_release and vermagic.split()[0] != expected_release:
        failures.append(f"{module.name}: vermagic mismatch")
    if not fields.get("sig_id"):
        failures.append(f"{module.name}: module signature metadata missing")
    if failures:
        return failures
    helper = Path(__file__).resolve().parents[1] / "verify-module-signature.py"
    spec = importlib.util.spec_from_file_location("guampy_module_signature_verify", helper)
    if not spec or not spec.loader:
        return [f"{module.name}: signature verifier unavailable"]
    loaded = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(loaded)
    try:
        loaded.verify(module, certificate)
    except (OSError, ValueError, subprocess.SubprocessError) as exc:
        failures.append(f"{module.name}: signature verification failed ({type(exc).__name__})")
    return failures


def _public_key_der_matches(private_key: Path, certificate: Path) -> bool:
    try:
        openssl = Path("/usr/bin/openssl") if Path("/usr/bin/openssl").is_file() else Path("/bin/openssl")
        st = openssl.stat()
        if st.st_uid != 0 or st.st_mode & 0o022:
            return False
        env = {"PATH": "/usr/bin:/bin", "LC_ALL": "C"}
        private_public = subprocess.run([str(openssl), "pkey", "-in", str(private_key), "-pubout", "-outform", "DER"],
                                        capture_output=True, timeout=15, env=env)
        cert_public_pem = subprocess.run([str(openssl), "x509", "-in", str(certificate), "-pubkey", "-noout"],
                                         capture_output=True, timeout=15, env=env)
        if cert_public_pem.returncode:
            cert_public_pem = subprocess.run([str(openssl), "x509", "-inform", "DER", "-in", str(certificate), "-pubkey", "-noout"],
                                             capture_output=True, timeout=15, env=env)
        if private_public.returncode or cert_public_pem.returncode:
            return False
        cert_public_der = subprocess.run([str(openssl), "pkey", "-pubin", "-outform", "DER"],
                                         input=cert_public_pem.stdout, capture_output=True, timeout=15, env=env)
        return cert_public_der.returncode == 0 and private_public.stdout == cert_public_der.stdout
    except (OSError, subprocess.SubprocessError):
        return False


def _collect_module_inventory(manifest: dict[str, Any], root: Path, outputs: dict[str, dict[str, Any]],
                              expected_count: int) -> tuple[list[Path], list[str]]:
    """Accept only distinct, recorded regular vendor modules from the signing stage."""
    prefix = "kernel/vendor-modules-signed/"
    failures: list[str] = []
    occurrences: dict[str, list[tuple[str, dict[str, Any]]]] = {}
    for stage in manifest["stages"]:
        if not isinstance(stage, dict):
            continue
        name = stage.get("name")
        for relative, item in stage.get("outputs", {}).items():
            if isinstance(relative, str) and relative.endswith(".ko"):
                occurrences.setdefault(relative, []).append((str(name), item if isinstance(item, dict) else {}))
    paths: list[Path] = []
    identities: set[tuple[int, int]] = set()
    for relative, records in sorted(occurrences.items()):
        pure = PurePosixPath(relative)
        if not relative.startswith(prefix) or len(pure.parts) != 3 or pure.suffix != ".ko":
            failures.append(f"{relative}: module is outside the flat signed vendor module tree")
            continue
        if len(records) != 1 or records[0][0] != "kernel-modules":
            failures.append(f"{relative}: module must have one kernel-modules stage record")
            continue
        item = records[0][1]
        if item.get("kind") != "file" or outputs.get(relative) != item or manifest["artifact_sha256"].get(relative) != item.get("sha256"):
            failures.append(f"{relative}: module is not a matching recorded regular file")
            continue
        candidate = root.joinpath(*pure.parts)
        try:
            st = candidate.lstat()
        except OSError:
            failures.append(f"{relative}: module is missing")
            continue
        if not stat.S_ISREG(st.st_mode) or st.st_nlink != 1:
            failures.append(f"{relative}: module must be a single-link regular file")
            continue
        identity = (st.st_dev, st.st_ino)
        if identity in identities:
            failures.append(f"{relative}: module aliases another recorded module inode")
            continue
        identities.add(identity)
        paths.append(candidate)
    module_dir = root / "kernel/vendor-modules-signed"
    try:
        dst = module_dir.lstat()
        if not stat.S_ISDIR(dst.st_mode):
            failures.append("signed vendor module output path is not a directory")
        else:
            actual = {entry.name for entry in module_dir.iterdir() if entry.name.endswith(".ko")}
            recorded = {p.name for p in paths}
            if actual != recorded:
                failures.append("signed vendor module directory does not match the unique recorded module set")
    except OSError:
        failures.append("signed vendor module output directory is missing")
    if len(paths) != expected_count:
        failures.append(f"expected {expected_count} distinct signed vendor modules; found {len(paths)}")
    return paths, failures


def verify_artifacts(manifest_path: Path, artifact_root: Path, *, inventory: dict[str, Any] | None = None,
                     module_certificate: Path | None = None, profile: dict[str, Any] | None = None,
                     repo_root: Path | None = None) -> dict[str, Any]:
    manifest, manifest_digest = load_build_manifest(manifest_path)
    root = artifact_root.resolve(strict=True)
    repo = (repo_root or Path(__file__).resolve().parents[2]).resolve()
    if root == repo or repo in root.parents:
        raise ValueError("artifact root must be outside the repository")
    failures: list[str] = []
    blockers: list[str] = []
    checks: list[dict[str, Any]] = []
    outputs: dict[str, dict[str, Any]] = {}
    architecture_checks: list[dict[str, Any]] = []
    expected_arch = (profile or {}).get("reported_device", {}).get("userspace_architecture", "arm64-v8a")
    expected_machine = 183 if expected_arch == "arm64-v8a" else None
    target_elf_names = {"docker", "dockerd", "containerd", "containerd-shim-runc-v2", "runc-guamp",
                        "guamp-netd", "dropbear", "dropbearkey", "guamp-ssh-password", "scp", "bash",
                        "guampy-shell", "docker-compose"}
    for stage in manifest["stages"]:
        if not isinstance(stage, dict) or not isinstance(stage.get("outputs"), dict):
            failures.append("malformed stage output record")
            continue
        for relative, item in stage["outputs"].items():
            if not isinstance(relative, str) or not isinstance(item, dict):
                failures.append("malformed artifact path record")
                continue
            try:
                target = safe_relative_path(root, relative)
            except ValueError as exc:
                failures.append(str(exc))
                continue
            kind = item.get("kind")
            if kind in ("git", "git-diff"):
                # Source records are provenance, not output files in the build directory.
                continue
            recorded_mode = item.get("mode")
            if not isinstance(recorded_mode, str) or not re.fullmatch(r"[0-7]{4}", recorded_mode):
                failures.append(f"{relative}: required file mode is missing or malformed")
                continue
            try:
                st = target.lstat()
            except OSError:
                failures.append(f"{relative}: artifact is missing")
                continue
            mode = format(stat.S_IMODE(st.st_mode), "04o")
            if mode != recorded_mode:
                failures.append(f"{relative}: mode differs from build manifest")
                continue
            if kind == "file":
                if not stat.S_ISREG(st.st_mode):
                    failures.append(f"{relative}: expected a regular file")
                    continue
                expected = item.get("sha256")
                actual = sha256_file(target)
                if not isinstance(expected, str) or not re.fullmatch(r"[0-9a-f]{64}", expected):
                    failures.append(f"{relative}: malformed SHA-256 in manifest")
                    continue
                if actual != expected:
                    failures.append(f"{relative}: SHA-256 mismatch")
                    continue
                machine = _elf_machine(target)
                staged_native = "/homeserver/lab/bin/" in relative or relative.endswith("/homeserver/bin/docker")
                staged_native = staged_native or ("/homeserver/ssh/bin/" in relative and target.name in {
                    "dropbear", "dropbearkey", "guamp-ssh-password", "scp", "bash", "guampy-shell"})
                target_elf = target.name in target_elf_names and (staged_native or relative.startswith("runtime/") or
                              relative.startswith("ssh-bin/") or relative == target.name)
                if (target.suffix == ".ko" or target_elf) and machine is None:
                    failures.append(f"{relative}: expected Android ARM64 ELF artifact is not an ELF file")
                    continue
                if machine is not None and (target.suffix == ".ko" or target_elf):
                    arch_ok = expected_machine is not None and machine == expected_machine
                    architecture_checks.append({"path": relative, "elf_machine": machine,
                                                "status": "verified" if arch_ok else "incompatible"})
                    if not arch_ok:
                        failures.append(f"{relative}: ELF machine does not match expected {expected_arch}")
                outputs[relative] = item
            elif kind == "directory":
                if not stat.S_ISDIR(st.st_mode):
                    failures.append(f"{relative}: expected a directory")
                    continue
            elif kind == "symlink":
                if not stat.S_ISLNK(st.st_mode):
                    failures.append(f"{relative}: expected a symlink")
                    continue
                link = os.readlink(target)
                if link != item.get("target") or PurePosixPath(link).is_absolute():
                    failures.append(f"{relative}: symlink target differs or is absolute")
                    continue
                resolved = (target.parent / link).resolve(strict=False)
                if resolved != root and root not in resolved.parents:
                    failures.append(f"{relative}: symlink escapes artifact root")
                    continue
                outputs[relative] = item
            else:
                failures.append(f"{relative}: unsupported artifact kind")
                continue
            check = {"path": relative, "kind": kind, "mode": mode, "status": "verified"}
            if kind == "file":
                check["sha256"] = item.get("sha256")
            elif kind == "symlink":
                check["target"] = item.get("target")
            checks.append(check)

    expected_hashes = manifest["artifact_sha256"]
    if any(not isinstance(k, str) or not isinstance(v, str) or not re.fullmatch(r"[0-9a-f]{64}", v)
           for k, v in expected_hashes.items()):
        failures.append("artifact_sha256 contains malformed keys or digests")
    for relative, expected in expected_hashes.items():
        item = outputs.get(relative)
        if not item or item.get("kind") != "file" or item.get("sha256") != expected:
            failures.append(f"{relative}: top-level artifact digest does not match a verified file record")

    expected_module_count = (profile or {}).get("reported_device", {}).get("expected_signed_vendor_module_count", 51)
    modules, module_inventory_failures = _collect_module_inventory(manifest, root, outputs, expected_module_count)
    failures.extend(module_inventory_failures)
    kernel_release: str | None = None
    for relative in outputs:
        if relative.endswith("/include/config/kernel.release"):
            kernel_release = (root / relative).read_text(encoding="utf-8", errors="replace").strip()
            break
    expected_kernel = (profile or {}).get("reported_device", {}).get("kernel_release")
    if kernel_release is None:
        failures.append("kernel.release output is missing")
    kernel_images = [p for p in outputs if p.endswith("/arch/arm64/boot/Image")]
    if len(kernel_images) != 1:
        failures.append("expected exactly one ARM64 kernel Image output")
    else:
        with (root / kernel_images[0]).open("rb") as stream:
            stream.seek(0x38)
            image_magic = stream.read(4)
        if image_magic != b"ARM\x64":
            failures.append("kernel Image ARM64 header magic is missing")
    if expected_kernel and kernel_release and kernel_release != expected_kernel:
        failures.append("artifact kernel release does not match the guamp profile")
    if inventory and kernel_release and inventory.get("device", {}).get("kernel_release") != kernel_release:
        blockers.append("artifact kernel release does not match observed device kernel")
    signature_failures: list[str] = []
    signer_linkage = "not_applicable"
    module_signature_presence_count = 0
    if module_inventory_failures:
        signature_status = "invalid"
        signer_linkage = "invalid"
        signature_failures.extend(module_inventory_failures)
    elif modules:
        trailer = b"~Module signature appended~\n"
        for module in modules:
            with module.open("rb") as stream:
                stream.seek(-len(trailer), os.SEEK_END) if module.stat().st_size >= len(trailer) else stream.seek(0)
                if stream.read() == trailer:
                    module_signature_presence_count += 1
        if module_certificate is None:
            candidates = [root / p for p in outputs if p.endswith("/certs/signing_key.x509")]
            if len(candidates) == 1:
                module_certificate = candidates[0]
        if module_certificate is None or not module_certificate.is_file():
            signature_status = "unknown"
            blockers.append("module signer certificate is missing")
        else:
            # The certificate must itself be a manifest-recorded output.
            try:
                cert_rel = module_certificate.resolve().relative_to(root).as_posix()
            except ValueError:
                signature_status = "unknown"
                blockers.append("module certificate is outside artifact root")
            else:
                cert_record = outputs.get(cert_rel)
                if not cert_record or cert_record.get("kind") != "file" or sha256_file(module_certificate) != cert_record.get("sha256"):
                    signature_status = "invalid"
                    signature_failures.append("module certificate is not a verified build output")
                else:
                    for module in modules:
                        signature_failures.extend(_verify_module(module, module_certificate, kernel_release))
                    signature_status = "verified" if not signature_failures else "invalid"
                    key_candidates = [root / p for p in outputs if p.endswith("/certs/signing_key.pem")]
                    config_candidates = [root / p for p in outputs if p == "kernel/.config" or p.endswith("/kernel/.config")]
                    image_candidates = [p for p in outputs if p.endswith("/Image")]
                    cert_candidates = [p for p in outputs if p.endswith("/certs/signing_key.x509")]
                    if len(key_candidates) == len(config_candidates) == len(image_candidates) == len(cert_candidates) == 1:
                        key_path, config_path = key_candidates[0], config_candidates[0]
                        config_text = config_path.read_text(encoding="utf-8", errors="replace")
                        kconfig_ok = ("CONFIG_MODULE_SIG_FORCE=y" in config_text and
                                      'CONFIG_MODULE_SIG_KEY="certs/signing_key.pem"' in config_text)
                        cert_same = cert_candidates[0] == cert_rel and _public_key_der_matches(key_path, module_certificate)
                        kernel_stage = next((s for s in manifest["stages"] if image_candidates[0] in s.get("outputs", {}) and cert_candidates[0] in s.get("outputs", {})), None)
                        module_paths = {module.relative_to(root).as_posix() for module in modules}
                        same_stage = bool(kernel_stage and module_paths <= set(kernel_stage.get("outputs", {})))
                        signer_linkage = "verified_build_record_linkage" if kconfig_ok and cert_same and same_stage else "invalid"
                        if signer_linkage == "invalid":
                            failures.append("module signing certificate is not linked to the manifest kernel build outputs")
                    else:
                        signer_linkage = "unknown"
                        blockers.append("kernel signing key/config/certificate build linkage is incomplete")
    else:
        signature_status = "not_applicable" if not failures else "unknown"
    failures.extend(signature_failures)

    boot_image_paths = [p for p in outputs if Path(p).name in {"guamp-boot.img", "boot.img"}]
    if not boot_image_paths:
        failures.append("boot image output is missing")
    elif len(boot_image_paths) > 1:
        failures.append("boot image output is ambiguous")
    boot_images = [root / p for p in boot_image_paths]
    boot_check: dict[str, Any] = {"status": "unknown", "structural_status": "unknown",
                                  "capacity": {"status": "unknown"}, "provenance": "unknown"}
    if len(boot_images) == 1:
        image = boot_images[0]
        slot = (inventory or {}).get("boot", {}).get("active_slot")
        part_name = "boot" + slot if slot in ("_a", "_b") else None
        part = next((p for p in (inventory or {}).get("boot", {}).get("partitions", []) if p.get("name") == part_name), None)
        resolved_capacity = resolve_partition_capacity(inventory, profile or {})
        try:
            image_info = inspect_boot_image(image)
            capacity_result = check_capacity(image_info, resolved_capacity.get("bytes"),
                                             evidence=resolved_capacity.get("evidence", "unknown"))
            if resolved_capacity["status"] == "conflict":
                capacity_result = {**capacity_result, **resolved_capacity, "status": "conflict"}
                failures.append("boot partition capacity conflicts with the historical profile observation")
            if capacity_result["status"] == "oversized":
                failures.append("boot image exceeds the available partition capacity evidence")
            elif capacity_result["status"] == "unknown" or resolved_capacity.get("firmware_status") != "verified":
                blockers.append("boot partition capacity or its firmware applicability is unresolved")
            boot_check = {"status": "incompatible" if capacity_result["status"] in ("oversized", "conflict") else
                          "structurally_valid_capacity_unknown" if capacity_result["status"] == "unknown" else "structurally_valid",
                          "structural_status": "valid", "size_bytes": image_info["size_bytes"],
                          "header_version": image_info["header_version"], "page_size": image_info["page_size"],
                          "components": image_info["components"], "avb": image_info["avb"],
                          "target_partition": part_name or "unknown", "capacity": {**capacity_result,
                           "target_partition": resolved_capacity.get("target_partition", "unknown"),
                           "firmware_status": resolved_capacity.get("firmware_status", "unknown")},
                          "provenance": "unknown; build manifest does not expose firmware identity or partition binding"}
        except (OSError, BootImageError) as exc:
            failures.append(f"boot image structure is invalid: {type(exc).__name__}: {exc}")
            boot_check = {**boot_check, "status": "invalid", "structural_status": "invalid",
                          "size_bytes": image.stat().st_size,
                          "target_partition": part_name or "unknown"}
        if boot_check.get("status") == "incompatible":
            failures.append("boot image exceeds observed target partition capacity")
        blockers.append("boot image firmware and target-partition provenance are unresolved")

    device_compatibility = "unknown"
    if inventory and profile:
        from .core import profile_compatibility
        device_compatibility = profile_compatibility(inventory, profile)["status"]
        if device_compatibility != "compatible":
            blockers.append("observed device does not satisfy all verified guamp profile requirements")

    status = "invalid" if failures else "blocked" if blockers else "verified"
    cert_digest = sha256_file(module_certificate) if module_certificate is not None and module_certificate.is_file() else None
    return {"schema_version": ARTIFACT_REPORT_SCHEMA, "kind": "guampy-artifact-verification",
            "status": status, "artifact_manifest_digest": manifest_digest,
            "manifest_schema_version": manifest["schema_version"], "artifact_count": len(checks),
            "architecture_status": "incompatible" if any(x["status"] == "incompatible" for x in architecture_checks) else "verified" if architecture_checks else "unknown",
            "architecture_checks": architecture_checks,
            "module_inventory_status": "invalid" if module_inventory_failures else "verified" if modules else "unknown",
            "module_signature_status": signature_status, "module_count": len(modules),
            "kernel_signer_linkage_status": signer_linkage,
            "module_signature_presence": "present" if module_signature_presence_count == len(modules) and modules else
                                         "partial" if module_signature_presence_count else "missing_or_unavailable",
            "module_signature_presence_count": module_signature_presence_count,
            "signer_certificate_sha256": cert_digest,
            "embedded_kernel_trust_status": "unknown", "live_kernel_acceptance_status": "not_tested",
            "kernel_release": kernel_release or "unknown", "boot_image": boot_check,
            "device_compatibility": device_compatibility,
            "profile_id": "motorola-guamp-android11-arm64", "checks": checks,
            "failures": sorted(set(failures)), "blockers": sorted(set(blockers)),
            "limits": ["manifest hashes do not prove who created the manifest",
                       "boot image firmware provenance and partition relationship require separate verified evidence"]}
