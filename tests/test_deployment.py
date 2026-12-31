from __future__ import annotations

import contextlib
import hashlib
import importlib.util
import io
import json
import os
import shutil
import stat
import sys
import tempfile
import subprocess
import signal
import struct
import time
from datetime import datetime, timedelta, timezone
from concurrent.futures import ThreadPoolExecutor
import unittest
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "scripts"))
from deployment import backup, core, inventory, planning, transaction, transport, fixture
from deployment.artifacts import verify_artifacts
from deployment.reattest import EXPECTED_STAGES, reattest_legacy_alpha3
from deployment.bootimg import BootImageError, check_capacity, inspect_boot_image, resolve_partition_capacity
from deployment.cli import cmd_apply, cmd_validate, main, parser

PROFILE = json.loads((ROOT / "devices/motorola/guamp/profile.json").read_text())


def make_boot_v2(kernel=b"KERNEL", ramdisk=b"RAMDISK", dtb=b"DTB", second=b"", recovery_dtbo=b""):
    page = 4096
    header = bytearray(1660)
    header[:8] = b"ANDROID!"
    struct.pack_into("<I", header, 8, len(kernel))
    struct.pack_into("<I", header, 16, len(ramdisk))
    struct.pack_into("<I", header, 24, len(second))
    struct.pack_into("<I", header, 36, page)
    struct.pack_into("<I", header, 40, 2)
    struct.pack_into("<IQI", header, 1632, len(recovery_dtbo), 0, 1660)
    struct.pack_into("<I", header, 1648, len(dtb))
    out = bytearray(header)
    out.extend(bytes(page - len(out)))
    for component in (kernel, ramdisk, second, recovery_dtbo, dtb):
        if component:
            if component is recovery_dtbo:
                struct.pack_into("<Q", out, 1636, len(out))
            out.extend(component)
            out.extend(bytes((-len(out)) % page))
    return bytes(out)


def fixture_inventory(family_match="verified"):
    vals = {
        "ROOT_UID": "0", "MODEL": "moto g(9) play", "CODENAME": "guamp", "ANDROID_RELEASE": "11",
        "ABI": "arm64-v8a", "KERNEL": "4.19.157-perf+", "SECURITY_PATCH": "2022-09-01",
        "FINGERPRINT": PROFILE["reported_device"]["firmware_build_family"], "SLOT": "_a", "BOOT_LOCKED": "0",
        "VERIFIED_BOOT": "orange", "VBMETA_STATE": "unlocked", "DYNAMIC_PARTITIONS": "true", "SELINUX": "Enforcing",
        "MODULE_SIG_ENFORCE": "Y", "MAGISK_VERSION": "30.6", "MAGISK_POST_FS_DATA": "present", "MAGISK_SERVICE_D": "present",
        "MAGISK_BUILD_IDENTITY_PROP_OVERRIDE": "no", "MODULE_FILES": "2", "MODULES_LOADED": "2", "MODINFO_AVAILABLE": "yes",
        "MODULE_VERMAGIC_MATCH": "2", "MODULE_SIGNER_PRESENT": "0", "MODULE_SIG_HASH_PRESENT": "0", "MODULE_SIG_KEY_PRESENT": "0",
        "CGROUP_V1_MOUNTS": "cpu,cpuacct,cpuset,memory,devices,freezer,blkio", "CGROUP2_CONTROLLERS": "pids",
        "DOCKER_CGROUP2_EFFECTIVE": "pids", "DOCKER_CGROUP2_DELEGATED": "pids",
        "DOCKER_CGROUP2_MOUNT": "1", "DOCKER_CLI_VERSION": "docker 27.5.1", "DOCKER_SERVER_VERSION": "27.5.1-guamp.3",
        "DOCKER_COMPOSE_VERSION": "Docker Compose v2.32.4", "CONTAINERD_VERSION": "containerd 1.7.25-guamp.2",
        "RUNC_VERSION": "runc version 1.2.4-guamp.5", "BASH_VERSION": "GNU bash, version 5.3.20",
        "DROPBEAR_VERSION": "Dropbear v2026.95", "CONTAINERS_RUNNING": "4", "CONTAINERS_TOTAL": "4", "VOLUMES_COUNT": "2",
        "DOCKER_ROOT_PERSISTENT": "yes", "LISTENER_PORTS": "53,8022,8080,9000,", "SERVICE_dockerd": "running",
        "SERVICE_containerd": "running", "SERVICE_guamp-netd": "running", "SERVICE_dropbear": "running", "SERVICE_tailscaled": "running",
        "NETNS_dockerd_containerd": "same", "NETNS_dockerd_guamp-netd": "different", "NETNS_dockerd_dropbear": "different",
        "NETNS_dockerd_tailscaled": "different", "NETNS_guamp-netd_dropbear": "same",
    }
    for controller in ("cpu", "cpuacct", "cpuset", "memory", "devices", "freezer", "blkio"):
        vals["CGROUP_ENABLED_" + controller] = "1"
    for key in ("CONFIG_ANDROID_PARANOID_NETWORK", "CONFIG_MODULE_SIG_FORCE", "CONFIG_MODULE_SIG_ALL", "CONFIG_SPECULATIVE_PAGE_FAULT",
                "CONFIG_CGROUPS", "CONFIG_NAMESPACES", "CONFIG_OVERLAY_FS", "CONFIG_VETH", "CONFIG_BRIDGE",
                "CONFIG_BRIDGE_NETFILTER", "CONFIG_TUN", "CONFIG_SECCOMP"):
        vals["KCONFIG_" + key] = "y"
    for name in ("docker", "dockerd", "containerd", "shim", "runc", "netd", "bash", "dropbear"):
        vals["BIN_" + name + "_SHA256"] = hashlib.sha256(name.encode()).hexdigest()
        vals["BIN_" + name + "_MODE"] = "0755"
    if family_match != "verified":
        vals["FINGERPRINT"] = "unrelated-build"
    raw = "\n".join(f"{k}={v}" for k, v in vals.items()) + "\n"
    raw += "PARTITION|boot_a|mmcblk0p36|100663296\nPARTITION|boot_b|mmcblk0p37|100663296\n"
    raw += "PARTITION_HASH|boot_a|" + hashlib.sha256(b"boot").hexdigest() + "\n"
    profile = json.loads(json.dumps(PROFILE))
    result = inventory.parse_remote_output(raw, profile, {"kind": "fixture", "host_key_verification": "not_applicable"})
    # Only simulation fixtures may state that signer and recovery evidence have been verified.
    result["kernel"]["module_signer_relationship"] = "verified"
    result["compatibility"] = core.profile_compatibility(result, profile)
    return result, profile


def fixture_report(status="verified"):
    return {"schema_version": 2, "kind": "guampy-artifact-verification", "status": status,
            "artifact_manifest_digest": "b" * 64, "manifest_schema_version": 2,
            "artifact_count": 1, "architecture_status": "verified", "architecture_checks": [],
            "module_inventory_status": "verified",
            "module_signature_status": "verified", "module_count": 51,
            "kernel_signer_linkage_status": "verified_build_record_linkage",
            "module_signature_presence": "present", "module_signature_presence_count": 51,
            "signer_certificate_sha256": "c" * 64,
            "embedded_kernel_trust_status": "unknown", "live_kernel_acceptance_status": "not_tested",
            "kernel_release": PROFILE["reported_device"]["kernel_release"], "boot_image": {"provenance": "verified"},
            "device_compatibility": "compatible", "profile_id": PROFILE["profile_id"],
            "checks": [], "failures": [], "blockers": [], "limits": []}


def approved_empty_fixture_plan(workspace):
    inv, profile = fixture_inventory()
    plan = planning.make_plan(inv, fixture_report(), profile, ["runtime"], "simulation", [], workspace.workspace_id)
    return plan, planning.make_approval(plan, plan["plan_sha256"], "fixture test")


def fixture_build(tmp: Path):
    root = tmp / "artifact-root"
    root.mkdir()
    (root / "bin").mkdir()
    executable = root / "bin/tool"
    executable.write_bytes(b"fixture executable")
    executable.chmod(0o755)
    os.symlink("tool", root / "bin/current")
    final_outputs = {
        "bin": {"kind": "directory", "mode": "0755"},
        "bin/tool": {"kind": "file", "mode": "0755", "sha256": core.sha256_file(executable)},
        "bin/current": {"kind": "symlink", "mode": "0777", "target": "tool", "sha256": hashlib.sha256(b"symlink:tool").hexdigest()},
    }
    kernel_outputs = {}
    image = root / "kernel/arch/arm64/boot/Image"
    image.parent.mkdir(parents=True)
    image_data = bytearray(0x3c); image_data[0x38:0x3c] = b"ARM\x64"; image.write_bytes(image_data)
    release = root / "kernel/include/config/kernel.release"; release.parent.mkdir(parents=True); release.write_text("4.19.157-perf+\n")
    config = root / "kernel/.config"; config.write_text('CONFIG_MODULE_SIG_FORCE=y\nCONFIG_MODULE_SIG_KEY="certs/signing_key.pem"\n')
    key = root / "kernel/certs/signing_key.pem"; key.parent.mkdir(parents=True); key.write_bytes(b"fixture private test key")
    cert = root / "kernel/certs/signing_key.x509"; cert.write_bytes(b"fixture public test cert")
    files = [image, release, config, key, cert]
    for index in range(51):
        module = root / "kernel/vendor-modules-signed" / f"module{index:02}.ko"
        module.parent.mkdir(parents=True, exist_ok=True)
        data = bytearray(20); data[:7] = b"\x7fELF\x02\x01\x01"; data[18:20] = (183).to_bytes(2, "little")
        module.write_bytes(data); files.append(module)
    boot = root / "boot/guamp-boot.img"; boot.parent.mkdir(parents=True); boot.write_bytes(make_boot_v2())
    files.append(boot)
    for path in files:
        rel = path.relative_to(root).as_posix()
        kernel_outputs[rel] = {"kind": "file", "mode": format(stat.S_IMODE(path.stat().st_mode), "04o"),
                               "sha256": core.sha256_file(path)}
    for path in [root / "kernel/arch/arm64/boot", root / "kernel/arch/arm64", root / "kernel/arch",
                 root / "kernel/include/config", root / "kernel/include", root / "kernel/certs",
                 root / "kernel/vendor-modules-signed", root / "kernel", root / "boot"]:
        rel = path.relative_to(root).as_posix()
        kernel_outputs[rel] = {"kind": "directory", "mode": format(stat.S_IMODE(path.stat().st_mode), "04o")}
    kernel_outputs = dict(sorted(kernel_outputs.items(), key=lambda item: (item[0].count("/"), item[0])))
    stage_names = ("bootstrap", "sources", "patches", "runtime-go", "network-daemon", "docker-clis",
                   "kernel-modules", "libseccomp", "runtime", "ssh", "magisk-native", "boot-inputs",
                   "overlay", "boot-image", "stage", "artifact-validation")
    stages = [{"name": name, "inputs": {}, "outputs": kernel_outputs if index == 6 else final_outputs if index == len(stage_names) - 1 else
               {f"provenance/{name}": {"kind": "git", "revision": "a" * 40}}}
              for index, name in enumerate(stage_names)]
    artifact_hashes = {rel: item["sha256"] for stage in stages for rel, item in stage["outputs"].items()
                       if item.get("kind") == "file"}
    manifest = {"schema_version": 2, "project": "Guampy", "build_kind": "host-only complete artifact set",
                "device_access": False, "stage_manifest_schema": 2, "source_revisions": {"kernel": "a" * 40},
                "toolchains": {"kernel": "fixture"}, "stages": stages,
                "artifact_sha256": artifact_hashes}
    path = tmp / "build-manifest.json"
    path.write_text(json.dumps(manifest))
    return root, path, manifest


def verify_fixture(manifest_path, root, **kwargs):
    inv, profile = fixture_inventory()
    kwargs.setdefault("inventory", inv)
    kwargs.setdefault("profile", profile)
    with mock.patch("deployment.artifacts._verify_module", return_value=[]), \
         mock.patch("deployment.artifacts._public_key_der_matches", return_value=True):
        return verify_artifacts(manifest_path, root, module_certificate=root/"kernel/certs/signing_key.x509",
                                repo_root=ROOT, **kwargs)


class FakeReadTransport:
    kind = "fixture"
    def __init__(self, raw): self.raw, self.calls = raw, 0
    def read(self, script):
        self.calls += 1
        self.script = script
        return self.raw


class DeploymentTests(unittest.TestCase):
    def test_boot_v2_structure_and_component_boundaries(self):
        with tempfile.TemporaryDirectory() as td:
            image = Path(td) / "boot.img"
            image.write_bytes(make_boot_v2(kernel=b"k" * 4097, ramdisk=b"r" * 8193, dtb=b"d" * 4096))
            result = inspect_boot_image(image)
            self.assertEqual(result["header_version"], 2)
            self.assertEqual(result["page_size"], 4096)
            self.assertEqual([item["name"] for item in result["components"]],
                             ["kernel", "ramdisk", "second", "recovery_dtbo", "dtb"])
            self.assertEqual(result["structural_status"], "valid")

    def test_boot_v2_structural_parser_rejects_malformed_and_trailing_images(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td); valid = bytearray(make_boot_v2())
            cases = []
            bad = bytearray(valid); bad[:8] = b"NOTBOOT!"; cases.append(bad)
            bad = bytearray(valid); struct.pack_into("<I", bad, 40, 1); cases.append(bad)
            bad = bytearray(valid); struct.pack_into("<I", bad, 36, 8192); cases.append(bad)
            bad = bytearray(valid); struct.pack_into("<I", bad, 1644, 1659); cases.append(bad)
            bad = bytearray(valid); struct.pack_into("<I", bad, 8, 0xffffffff); cases.append(bad)
            cases.append(valid + b"unexpected")
            for index, data in enumerate(cases):
                with self.subTest(index=index):
                    path = root / f"bad-{index}.img"; path.write_bytes(data)
                    with self.assertRaises(BootImageError): inspect_boot_image(path)

    def test_boot_v2_validates_bounded_avb_footer_without_claiming_authenticity(self):
        with tempfile.TemporaryDirectory() as td:
            path = Path(td) / "boot-avb.img"; base = make_boot_v2()
            vbmeta = b"AVB0" + bytes(4092)
            footer = bytearray(64); footer[:4] = b"AVBf"
            struct.pack_into(">IIQQQ", footer, 4, 1, 0, len(base), len(base), len(vbmeta))
            path.write_bytes(base + vbmeta + footer)
            result = inspect_boot_image(path)
            self.assertEqual(result["avb"]["status"], "structurally_bounded_not_cryptographically_verified")

    def test_boot_capacity_exact_oversize_unknown_conflict_and_firmware_status(self):
        info = {"size_bytes": 100}
        self.assertEqual(check_capacity(info, 101, evidence="profile_declared")["status"], "fits_observed_capacity")
        self.assertEqual(check_capacity(info, 100, evidence="freshly_observed")["status"], "fits_observed_capacity")
        self.assertEqual(check_capacity(info, 99, evidence="historically_observed")["status"], "oversized")
        self.assertEqual(check_capacity(info, None, evidence="unknown")["status"], "unknown")
        inv = {"boot": {"active_slot": "_a", "partitions": [{"name": "boot_a", "size_bytes": 99}]},
               "firmware": {"profile_family_match_status": "incompatible"}}
        profile = {"reported_device": {"boot_metadata": {"partition_capacity": {"bytes": 100,
                    "evidence_class": "historically_observed"}}}}
        self.assertEqual(resolve_partition_capacity(inv, profile)["status"], "conflict")
        inv["boot"]["partitions"][0]["size_bytes"] = 100
        resolved = resolve_partition_capacity(inv, profile)
        self.assertEqual(resolved["evidence"], "freshly_observed")
        self.assertEqual(resolved["firmware_status"], "incompatible")
        self.assertEqual(resolve_partition_capacity(None, {})["status"], "unknown")

    def test_boot_validator_cli_fails_unknown_and_oversized_capacity(self):
        with tempfile.TemporaryDirectory() as td:
            image = Path(td) / "boot.img"; image.write_bytes(make_boot_v2())
            base = [sys.executable, str(ROOT / "scripts/validate-android-boot.py"), "--image", str(image)]
            unknown = subprocess.run(base + ["--json"], capture_output=True, text=True)
            self.assertEqual(unknown.returncode, 3)
            self.assertIn('"status": "unknown"', unknown.stdout)
            fits = subprocess.run(base + ["--capacity-bytes", str(image.stat().st_size), "--capacity-evidence", "profile_declared"], capture_output=True, text=True)
            self.assertEqual(fits.returncode, 0, fits.stderr)
            oversized = subprocess.run(base + ["--capacity-bytes", str(image.stat().st_size - 1), "--capacity-evidence", "freshly_observed"], capture_output=True, text=True)
            self.assertEqual(oversized.returncode, 3)

    def test_fresh_firmware_mismatch_remains_a_boot_blocker(self):
        with tempfile.TemporaryDirectory() as td:
            root, manifest, _ = fixture_build(Path(td)); inv, profile = fixture_inventory()
            inv["firmware"]["profile_family_match_status"] = "incompatible"
            report = verify_fixture(manifest, root, inventory=inv, profile=profile)
            self.assertTrue(any("capacity or its firmware applicability" in b for b in report["blockers"]))

    def test_module_signing_script_strips_deployment_copy_before_signing(self):
        with tempfile.TemporaryDirectory() as td:
            base = Path(td); bindir = base / "bin"; bindir.mkdir()
            kernel = base / "kernel"; (kernel / "certs").mkdir(parents=True); (kernel / "scripts").mkdir()
            (kernel / "include/config").mkdir(parents=True); (kernel / "include/config/kernel.release").write_text("4.19.157-perf+\n")
            (kernel / "certs/signing_key.pem").write_text("test key"); (kernel / "certs/signing_key.x509").write_text("test cert")
            unsigned = base / "unsigned"; unsigned.mkdir(); (unsigned / "test.ko").write_text("module")
            signed = base / "signed"
            strip = base / "llvm-strip"
            strip.write_text("#!/bin/sh\n[ \"$1\" = --strip-debug ] || exit 9\nprintf '\\nSTRIPPED' >> \"$2\"\n"); strip.chmod(0o755)
            sign_file = kernel / "scripts/sign-file"
            sign_file.write_text("#!/bin/sh\ngrep -q STRIPPED \"$4\" || exit 8\nprintf '\\nSIGNED' >> \"$4\"\n"); sign_file.chmod(0o755)
            modinfo = bindir / "modinfo"
            modinfo.write_text("#!/bin/sh\nfield=$2; file=$3\ncase $field in signer) grep -q SIGNED \"$file\" && echo 'fixture signer';; sig_hashalgo) grep -q SIGNED \"$file\" && echo sha512;; vermagic) echo '4.19.157-perf+ SMP';; esac\n")
            modinfo.chmod(0o755)
            fake_python = bindir / "python3"; fake_python.write_text("#!/bin/sh\nexit 0\n"); fake_python.chmod(0o755)
            env = {**os.environ, "PATH": str(bindir) + os.pathsep + os.environ.get("PATH", ""),
                   "GUAMP_KERNEL_SRC": str(base / "source"), "GUAMP_KERNEL_BUILD_DIR": str(kernel),
                   "GUAMP_UNSIGNED_MODULE_DIR": str(unsigned), "GUAMP_SIGNED_MODULE_DIR": str(signed),
                   "GUAMP_LLVM_STRIP": str(strip)}
            result = subprocess.run(["bash", str(ROOT / "scripts/sign-kernel-modules.sh")], env=env,
                                    capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
            self.assertIn("STRIPPED", (signed / "test.ko").read_text())
            self.assertIn("SIGNED", (signed / "test.ko").read_text())
            self.assertEqual((unsigned / "test.ko").read_text(), "module")

    def test_alpha3_reattestation_preserves_original_manifest_and_separates_current_modes(self):
        with tempfile.TemporaryDirectory() as td:
            base = Path(td); root = base / "artifacts"; root.mkdir()
            records = {}
            for index in range(130):
                path = root / f"file-{index:03}.bin"; path.write_bytes(f"artifact-{index}".encode())
                records[path.name] = hashlib.sha256(path.read_bytes()).hexdigest()
            manifest = {"schema_version": 1, "project": "Guampy", "artifact_sha256": records,
                        "stages": [{"name": name, "outputs": {}} for name in EXPECTED_STAGES]}
            manifest_path = base / "build-manifest-v1.json"; original = json.dumps(manifest).encode()
            manifest_path.write_bytes(original)
            report = reattest_legacy_alpha3(manifest_path, root, PROFILE)
            self.assertEqual(report["historical_integrity"]["matched_hash_count"], 130)
            self.assertEqual(report["historical_integrity"]["original_manifest_sha256"], hashlib.sha256(original).hexdigest())
            self.assertEqual(report["current_observations"][0]["currently_observed_type"], "regular_file")
            self.assertIn("currently_observed_mode", report["current_observations"][0])
            self.assertEqual(manifest_path.read_bytes(), original)

    def test_alpha3_reattestation_rejects_any_original_hash_drift(self):
        with tempfile.TemporaryDirectory() as td:
            base = Path(td); root = base / "artifacts"; root.mkdir(); records = {}
            for index in range(130):
                path = root / f"file-{index:03}.bin"; path.write_bytes(f"artifact-{index}".encode())
                records[path.name] = hashlib.sha256(path.read_bytes()).hexdigest()
            manifest = {"schema_version": 1, "project": "Guampy", "artifact_sha256": records,
                        "stages": [{"name": name, "outputs": {}} for name in EXPECTED_STAGES]}
            manifest_path = base / "manifest.json"; manifest_path.write_text(json.dumps(manifest))
            (root / "file-064.bin").write_text("changed")
            report = reattest_legacy_alpha3(manifest_path, root, PROFILE)
            self.assertEqual(len(report["historical_integrity"]["mismatches"]), 1)
            self.assertNotEqual(report["historical_integrity"]["matched_hash_count"], 130)

    def test_module_inventory_rejects_symlink_hardlink_duplicate_location_and_missing(self):
        cases = ("symlink", "hardlink", "duplicate_stage_record", "unexpected_location", "missing")
        for case in cases:
            with self.subTest(case=case), tempfile.TemporaryDirectory() as td:
                base = Path(td); root, manifest_path, manifest = fixture_build(base)
                module_dir = root / "kernel/vendor-modules-signed"
                target = module_dir / "module50.ko"
                if case == "symlink":
                    target.unlink(); target.symlink_to("module00.ko")
                    manifest["stages"][6]["outputs"]["kernel/vendor-modules-signed/module50.ko"] = {
                        "kind": "symlink", "mode": "0777", "target": "module00.ko",
                        "sha256": hashlib.sha256(b"symlink:module00.ko").hexdigest()}
                    manifest["artifact_sha256"].pop("kernel/vendor-modules-signed/module50.ko", None)
                elif case == "hardlink":
                    target.unlink(); os.link(module_dir / "module00.ko", target)
                    manifest["stages"][6]["outputs"]["kernel/vendor-modules-signed/module50.ko"]["sha256"] = core.sha256_file(target)
                    manifest["artifact_sha256"]["kernel/vendor-modules-signed/module50.ko"] = core.sha256_file(target)
                elif case == "duplicate_stage_record":
                    manifest["stages"][7]["outputs"]["kernel/vendor-modules-signed/module00.ko"] = dict(
                        manifest["stages"][6]["outputs"]["kernel/vendor-modules-signed/module00.ko"])
                elif case == "unexpected_location":
                    rogue = root / "other/rogue.ko"; rogue.parent.mkdir(); rogue.write_bytes((module_dir / "module00.ko").read_bytes())
                    rel = "other/rogue.ko"; item = {"kind": "file", "mode": "0644", "sha256": core.sha256_file(rogue)}
                    manifest["stages"][6]["outputs"][rel] = item; manifest["artifact_sha256"][rel] = item["sha256"]
                else:
                    target.unlink(); manifest["stages"][6]["outputs"].pop("kernel/vendor-modules-signed/module50.ko")
                    manifest["artifact_sha256"].pop("kernel/vendor-modules-signed/module50.ko")
                manifest_path.write_text(json.dumps(manifest))
                report = verify_fixture(manifest_path, root)
                self.assertEqual(report["module_inventory_status"], "invalid")
                self.assertEqual(report["module_signature_status"], "invalid")

    def test_nested_replacement_targets_rejected_before_backup_or_replace(self):
        with tempfile.TemporaryDirectory() as td:
            base = Path(td); workspace = fixture.initialize(base / "workspace")
            (workspace.source / "one").write_text("one"); (workspace.source / "two").write_text("two")
            replacements = fixture.capture_replacements(workspace, [
                {"source": "one", "target": "node"}, {"source": "two", "target": "node/child"}])
            inv, profile = fixture_inventory()
            with self.assertRaisesRegex(ValueError, "overlap by ancestry"):
                planning.make_plan(inv, fixture_report(), profile, ["runtime"], "simulation", replacements, workspace.workspace_id)
            self.assertEqual(list(workspace.backup.iterdir()), [])
            self.assertEqual(list(workspace.journal.iterdir()), [])
            with self.assertRaisesRegex(ValueError, "canonical"):
                planning.validate_nonoverlapping_targets(["node", "node//child"])

    def test_malformed_journal_nested_targets_rejected(self):
        with tempfile.TemporaryDirectory() as td:
            base = Path(td); workspace = fixture.initialize(base / "workspace")
            (workspace.source / "one").write_text("one"); (workspace.source / "two").write_text("two")
            inv, profile = fixture_inventory()
            replacements = fixture.capture_replacements(workspace, [
                {"source": "one", "target": "first"}, {"source": "two", "target": "second"}])
            plan = planning.make_plan(inv, fixture_report(), profile, ["runtime"], "simulation", replacements, workspace.workspace_id)
            approval = planning.make_approval(plan, plan["plan_sha256"], "nested journal")
            with self.assertRaises(transaction.TransactionInterrupted):
                transaction.simulate_atomic_replace(workspace, plan, approval, fault_after=1)
            journal_path = workspace.journal / (plan["plan_sha256"] + ".json")
            journal = core.read_json(journal_path, "journal")
            journal["operations"][0]["target"] = "node"
            journal["operations"][1]["target"] = "node/child"
            core.write_json_atomic(journal_path, journal)
            with self.assertRaisesRegex(ValueError, "overlap by ancestry"):
                transaction.recover_simulated_transaction(workspace, journal_path)

    def test_recovery_persists_unexpected_not_directory_and_resumes_after_resolution(self):
        with tempfile.TemporaryDirectory() as td:
            base = Path(td); workspace = fixture.initialize(base / "workspace")
            (workspace.source / "payload").write_text("new")
            inv, profile = fixture_inventory()
            replacements = fixture.capture_replacements(workspace, [{"source": "payload", "target": "parent/child"}])
            plan = planning.make_plan(inv, fixture_report(), profile, ["runtime"], "simulation", replacements, workspace.workspace_id)
            approval = planning.make_approval(plan, plan["plan_sha256"], "recovery error")
            with self.assertRaises(transaction.TransactionInterrupted):
                transaction.simulate_atomic_replace(workspace, plan, approval, fault_after=1)
            journal_path = workspace.journal / (plan["plan_sha256"] + ".json")
            parent = workspace.target / "parent"
            (parent / "child").unlink(); parent.rmdir(); parent.write_text("unrelated")
            with self.assertRaisesRegex(ValueError, "recovery is blocked"):
                transaction.recover_simulated_transaction(workspace, journal_path)
            journal = core.read_json(journal_path, "journal")
            self.assertEqual(journal["state"], "recovery_blocked")
            self.assertIn("NotADirectoryError", journal["events"][-1]["note"])
            self.assertEqual(parent.read_text(), "unrelated")
            parent.unlink()
            result = transaction.recover_simulated_transaction(workspace, journal_path)
            self.assertEqual(result["status"], "rolled_back")
    def test_audit_regression_duplicate_json_keys_are_rejected(self):
        with tempfile.TemporaryDirectory() as td:
            path = Path(td) / "duplicate.json"
            path.write_text('{"x": 1, "x": 2}')
            with self.assertRaisesRegex(ValueError, "duplicate"):
                core.read_json(path, "fixture")

    def test_audit_regression_nonfinite_json_numbers_are_rejected(self):
        for value in ("NaN", "Infinity", "-Infinity"):
            with self.subTest(value=value), tempfile.TemporaryDirectory() as td:
                path = Path(td) / "nonfinite.json"
                path.write_text('{"value":' + value + "}")
                with self.assertRaisesRegex(ValueError, "non-finite"):
                    core.read_json(path, "fixture")

    def test_audit_regression_fixture_rejects_mounted_or_overlapping_subtrees(self):
        with tempfile.TemporaryDirectory() as td:
            workspace = fixture.initialize(Path(td) / "workspace")
            with mock.patch("deployment.fixture.os.path.ismount", side_effect=lambda p: Path(p) == workspace.target):
                with self.assertRaisesRegex(ValueError, "mount|overlap"):
                    fixture.open_workspace(workspace.root)

    def test_audit_regression_cgroup_disabled_v1_controller_is_incompatible(self):
        vals = {"ROOT_UID": "0", "MODEL": "moto g(9) play", "CODENAME": "guamp", "ANDROID_RELEASE": "11",
                "ABI": "arm64-v8a", "KERNEL": "4.19.157-perf+", "CGROUP_V1_MOUNTS": "cpu,cpuacct,cpuset,memory,devices,freezer,blkio",
                "CGROUP2_CONTROLLERS": "pids", "DOCKER_CGROUP2_EFFECTIVE": "pids", "DOCKER_CGROUP2_DELEGATED": "pids",
                "DOCKER_CGROUP2_MOUNT": "1"}
        for controller in ("cpu", "cpuacct", "cpuset", "memory", "devices", "freezer", "blkio"):
            vals["CGROUP_ENABLED_" + controller] = "0" if controller == "devices" else "1"
        raw = "\n".join(f"{k}={v}" for k, v in vals.items()) + "\n"
        result = inventory.parse_remote_output(raw, PROFILE, {"kind": "fixture"})
        self.assertEqual(result["cgroups"]["status"], "incompatible")

    def test_audit_regression_file_record_detects_metadata_change_while_hashing(self):
        with tempfile.TemporaryDirectory() as td:
            workspace = fixture.initialize(Path(td) / "workspace")
            path = workspace.source / "state"
            path.write_bytes(b"x" * 8192)
            real_read, changed = fixture.os.read, False
            def mutate(fd, size):
                nonlocal changed
                data = real_read(fd, size)
                if data and not changed:
                    changed = True
                    path.chmod(0o600)
                return data
            with mock.patch.object(fixture.os, "read", side_effect=mutate):
                with self.assertRaisesRegex(ValueError, "changed while hashing"):
                    fixture._file_record(workspace.source, "state")

    def test_audit_regression_atomic_writer_does_not_follow_temp_symlink(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td); sentinel = root / "sentinel"; sentinel.write_text("keep")
            target = root / "record.json"
            (root / "record.json.tmp").symlink_to(sentinel)
            core.write_json_atomic(target, {"safe": True})
            self.assertEqual(sentinel.read_text(), "keep")
            self.assertEqual(json.loads(target.read_text()), {"safe": True})

    def test_audit_regression_atomic_writer_preserves_preexisting_random_temp_collision(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td); target = root / "record.json"
            collision = root / ".record.json.guampy-known.tmp"
            collision.write_text("owned by fixture")
            with mock.patch.object(core.secrets, "token_hex", return_value="known"):
                with self.assertRaises(FileExistsError):
                    core.write_json_atomic(target, {"value": "new"})
            self.assertEqual(collision.read_text(), "owned by fixture")
            self.assertFalse(target.exists())

    def test_audit_regression_recomputed_digest_cannot_remove_reconstructed_blockers(self):
        inv, profile = fixture_inventory()
        report = fixture_report()
        plan = planning.make_plan(inv, report, profile, ["runtime"], "real")
        payload = {k:v for k,v in plan.items() if k not in {"plan_sha256", "presentation"}}
        payload["hard_blockers"] = []
        forged = {**payload, "plan_sha256": core.digest_bytes(core.canonical_json(payload)), "presentation": plan["presentation"]}
        with self.assertRaisesRegex(ValueError, "blocker|semantic"):
            planning.make_approval(forged, forged["plan_sha256"], "fixture")

    def test_audit_regression_new_target_drift_cannot_be_reported_rolled_back(self):
        with tempfile.TemporaryDirectory() as td:
            base = Path(td); workspace = fixture.initialize(base / "workspace")
            (workspace.source / "new").write_text("created")
            inv, profile = fixture_inventory()
            report = fixture_report()
            replacements = fixture.capture_replacements(workspace, [{"source": "new", "target": "new"}])
            plan = planning.make_plan(inv, report, profile, ["runtime"], "simulation", replacements, workspace.workspace_id)
            approval = planning.make_approval(plan, plan["plan_sha256"], "fixture")
            journal = workspace.journal / (plan["plan_sha256"] + ".json")
            with self.assertRaises(transaction.TransactionInterrupted):
                transaction.simulate_atomic_replace(workspace, plan, approval, fault_after=1)
            (workspace.target / "new").write_text("unrelated drift")
            with self.assertRaisesRegex(ValueError, "drift"):
                transaction.recover_simulated_transaction(workspace, journal)

    def test_audit_regression_rollback_preserves_same_bytes_with_changed_target_metadata(self):
        with tempfile.TemporaryDirectory() as td:
            workspace = fixture.initialize(Path(td) / "workspace")
            (workspace.source / "file").write_text("replacement")
            target = workspace.target / "file"
            target.write_text("previous")
            replacements = fixture.capture_replacements(workspace, [{"source": "file", "target": "file"}])
            inv, profile = fixture_inventory()
            plan = planning.make_plan(inv, fixture_report(), profile, ["runtime"], "simulation",
                                      replacements, workspace.workspace_id)
            approval = planning.make_approval(plan, plan["plan_sha256"], "rollback test")
            journal = workspace.journal / (plan["plan_sha256"] + ".json")
            with self.assertRaises(transaction.TransactionInterrupted):
                transaction.simulate_atomic_replace(workspace, plan, approval, fault_after=1)
            os.utime(target, ns=(target.stat().st_atime_ns, target.stat().st_mtime_ns + 2_000_000_000))
            with self.assertRaisesRegex(ValueError, "drift"):
                transaction.recover_simulated_transaction(workspace, journal)
            self.assertEqual(target.read_text(), "replacement")

    def test_audit_regression_new_target_same_bytes_metadata_drift_is_not_removed(self):
        with tempfile.TemporaryDirectory() as td:
            workspace = fixture.initialize(Path(td) / "workspace")
            (workspace.source / "new").write_text("created")
            inv, profile = fixture_inventory()
            replacements = fixture.capture_replacements(workspace, [{"source": "new", "target": "new"}])
            plan = planning.make_plan(inv, fixture_report(), profile, ["runtime"], "simulation",
                                      replacements, workspace.workspace_id)
            approval = planning.make_approval(plan, plan["plan_sha256"], "rollback test")
            journal = workspace.journal / (plan["plan_sha256"] + ".json")
            with self.assertRaises(transaction.TransactionInterrupted):
                transaction.simulate_atomic_replace(workspace, plan, approval, fault_after=1)
            target = workspace.target / "new"
            os.utime(target, ns=(target.stat().st_atime_ns, target.stat().st_mtime_ns + 2_000_000_000))
            with self.assertRaisesRegex(ValueError, "drift"):
                transaction.recover_simulated_transaction(workspace, journal)
            self.assertTrue(target.exists())

    def test_audit_regression_recovery_rejects_completed_journal_target_drift(self):
        with tempfile.TemporaryDirectory() as td:
            workspace = fixture.initialize(Path(td) / "workspace")
            (workspace.source / "new").write_text("created")
            inv, profile = fixture_inventory()
            replacements = fixture.capture_replacements(workspace, [{"source": "new", "target": "new"}])
            plan = planning.make_plan(inv, fixture_report(), profile, ["runtime"], "simulation",
                                      replacements, workspace.workspace_id)
            approval = planning.make_approval(plan, plan["plan_sha256"], "journal test")
            transaction.simulate_atomic_replace(workspace, plan, approval)
            (workspace.target / "new").write_text("unexpected")
            journal = workspace.journal / (plan["plan_sha256"] + ".json")
            with self.assertRaisesRegex(ValueError, "completed transaction target drift"):
                transaction.recover_simulated_transaction(workspace, journal)

    def test_audit_regression_journal_rejects_malformed_nested_operation_record(self):
        with tempfile.TemporaryDirectory() as td:
            workspace = fixture.initialize(Path(td) / "workspace")
            (workspace.source / "new").write_text("created")
            inv, profile = fixture_inventory()
            replacements = fixture.capture_replacements(workspace, [{"source": "new", "target": "new"}])
            plan = planning.make_plan(inv, fixture_report(), profile, ["runtime"], "simulation",
                                      replacements, workspace.workspace_id)
            approval = planning.make_approval(plan, plan["plan_sha256"], "journal test")
            with self.assertRaises(transaction.TransactionInterrupted):
                transaction.simulate_atomic_replace(workspace, plan, approval, fault_after=1)
            journal_path = workspace.journal / (plan["plan_sha256"] + ".json")
            journal = core.read_json(journal_path, "journal")
            journal["operations"][0]["source_record"]["extra"] = True
            core.write_json_atomic(journal_path, journal)
            with self.assertRaisesRegex(ValueError, "journal operation record"):
                transaction.recover_simulated_transaction(workspace, journal_path)

    def test_audit_regression_ssh_option_like_target_rejected_and_adb_serial_redacted(self):
        with self.assertRaises(ValueError):
            transport.ssh_argv("ssh", "-oProxyCommand=touch", "true")
        self.assertNotIn("DEVICE123456", core.redact_transport_error("device DEVICE123456 offline"))

    def test_transport_rejects_partial_inventory_and_redacts_target_timeout(self):
        with self.assertRaisesRegex(ValueError,"partial"):
            inventory.collect_inventory(FakeReadTransport("CODENAME=guamp\n"),PROFILE)
        with mock.patch.object(transport.subprocess,"run",side_effect=subprocess.TimeoutExpired(["ssh"],2)):
            with self.assertRaisesRegex(transport.DeviceAccessError,"timed out after 2 seconds"):
                transport._run_readonly(["ssh","private-alias"],2,"SSH",("private-alias",))

    def test_transport_failure_redacts_serial_address_and_private_path(self):
        error = subprocess.CompletedProcess(["adb"], 1, "", "device DEVICE123456 at 198.51.100.23 failed C:\\Users\\operator\\.ssh\\key")
        with mock.patch.object(transport.subprocess, "run", return_value=error):
            with self.assertRaises(transport.DeviceAccessError) as raised:
                transport._run_readonly(["adb", "-s", "DEVICE123456"], 2, "ADB", ("DEVICE123456",))
        message = str(raised.exception)
        for value in ("DEVICE123456", "198.51.100.23", "operator", "C:\\Users"):
            self.assertNotIn(value, message)

    def test_cli_errors_redact_private_input_paths(self):
        with tempfile.TemporaryDirectory() as td:
            private = Path(td) / "operator-private-path" / "manifest.json"
            stderr = io.StringIO()
            with contextlib.redirect_stderr(stderr):
                status = main(["verify-artifacts", "--manifest", str(private), "--root", td])
            self.assertNotEqual(status, 0)
            self.assertNotIn(str(private), stderr.getvalue())
            self.assertNotIn("operator-private-path", stderr.getvalue())

    def test_cli_argument_errors_redact_identifier_values(self):
        stderr = io.StringIO()
        with contextlib.redirect_stderr(stderr):
            with self.assertRaises(SystemExit):
                main(["inspect-device", "--timeout", "DEVICE123456"])
        self.assertNotIn("DEVICE123456", stderr.getvalue())

    def test_audit_regression_backup_nested_directory_permissions_are_checked(self):
        with tempfile.TemporaryDirectory() as td:
            base = Path(td); workspace = fixture.initialize(base/"workspace"); source=workspace.source
            (source / "nested").mkdir(); (source / "nested/a").write_text("a")
            dest = workspace.backup / "backup"
            plan, approval = approved_empty_fixture_plan(workspace)
            backup.create_fixture_backup(workspace, dest, ["nested/a"], plan=plan, approval=approval)
            (dest / "nested").chmod(0o777)
            with self.assertRaisesRegex(ValueError, "directory|permission|mode"):
                backup.validate_backup(workspace, dest)

    def test_audit_regression_backup_manifest_rewrite_cannot_substitute_contents(self):
        with tempfile.TemporaryDirectory() as td:
            base=Path(td); workspace=fixture.initialize(base/"workspace"); src=workspace.source; (src/"state").write_text("original")
            dest=workspace.backup/"backup"
            plan, approval = approved_empty_fixture_plan(workspace)
            backup.create_fixture_backup(workspace,dest,["state"],plan=plan,approval=approval)
            (dest/"state").write_text("substituted")
            manifest=core.read_json(dest/"backup-manifest.json","backup")
            manifest["files"][0]["sha256"]=core.sha256_file(dest/"state")
            manifest["files"][0]["size_bytes"]=(dest/"state").stat().st_size
            core.write_json_atomic(dest/"backup-manifest.json",manifest)
            with self.assertRaisesRegex(ValueError,"anchor"):
                backup.validate_backup(workspace,dest,expected_plan_digest=plan["plan_sha256"])

    def test_audit_regression_backup_directories_are_synced_before_complete_manifest(self):
        with tempfile.TemporaryDirectory() as td:
            workspace = fixture.initialize(Path(td) / "workspace")
            (workspace.source / "nested").mkdir()
            (workspace.source / "nested" / "state").write_text("state")
            dest = workspace.backup / "ordered"
            plan, approval = approved_empty_fixture_plan(workspace)
            events = []
            real_write, real_sync = backup.write_json_atomic, backup.fsync_dir
            def record_write(path, value, mode=0o600):
                if value.get("kind") == "guampy-backup-integrity-anchor":
                    events.append("anchor")
                if path.name == "backup-manifest.json" and value.get("complete"):
                    events.append("complete")
                return real_write(path, value, mode)
            def record_sync(path):
                events.append("sync:" + Path(path).name)
                return real_sync(path)
            with mock.patch.object(backup, "write_json_atomic", side_effect=record_write), \
                 mock.patch.object(backup, "fsync_dir", side_effect=record_sync):
                backup.create_fixture_backup(workspace, dest, ["nested/state"], plan=plan, approval=approval)
            self.assertIn("complete", events)
            self.assertLess(events.index("sync:nested"), events.index("complete"))
            self.assertLess(events.index("anchor"), events.index("complete"))

    def test_audit_regression_backup_detects_metadata_change_during_copy(self):
        with tempfile.TemporaryDirectory() as td:
            workspace = fixture.initialize(Path(td) / "workspace")
            source = workspace.source / "state"
            source.write_text("state")
            plan, approval = approved_empty_fixture_plan(workspace)
            real_read = backup.os.read
            changed = False
            def mutate_after_read(fd, size):
                nonlocal changed
                data = real_read(fd, size)
                if data and not changed:
                    changed = True
                    source.chmod(0o600)
                return data
            with mock.patch.object(backup.os, "read", side_effect=mutate_after_read):
                with self.assertRaisesRegex(ValueError, "mutated during copy"):
                    backup.create_fixture_backup(workspace, workspace.backup / "changing", ["state"],
                        plan=plan, approval=approval)

    def test_audit_regression_parallel_json_publications_leave_valid_document(self):
        with tempfile.TemporaryDirectory() as td:
            path=Path(td)/"state.json"
            with ThreadPoolExecutor(max_workers=8) as pool:
                list(pool.map(lambda i: core.write_json_atomic(path,{"writer":i,"data":"x"*4096}),range(40)))
            value=core.read_json(path,"state")
            self.assertIn(value["writer"],range(40)); self.assertEqual(len(value["data"]),4096)
            self.assertFalse(list(Path(td).glob("*.tmp")))

    def test_process_kill_during_json_publication_preserves_previous_file(self):
        with tempfile.TemporaryDirectory() as td:
            base = Path(td); destination = base / "state.json"; ready = base / "write-started"
            core.write_json_atomic(destination, {"generation": "previous"})
            child = """import sys,time
from pathlib import Path
sys.path.insert(0,sys.argv[1])
from deployment import core
ready=Path(sys.argv[3])
def pause(value,stream,**kwargs):
 stream.write('{\"partial\":'); stream.flush(); ready.write_text('ready'); time.sleep(90)
core.json.dump=pause
core.write_json_atomic(Path(sys.argv[2]),{'generation':'new'})
"""
            env = {**os.environ, "PYTHONPATH": str(ROOT / "scripts"), "PYTHONDONTWRITEBYTECODE": "1"}
            proc = subprocess.Popen([sys.executable, "-c", child, str(ROOT / "scripts"), str(destination), str(ready)],
                                    env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            deadline = time.monotonic() + 10
            while time.monotonic() < deadline and not ready.exists() and proc.poll() is None:
                time.sleep(0.02)
            self.assertTrue(ready.exists(), "writer did not reach unpublished temporary file")
            proc.send_signal(signal.SIGKILL); proc.wait(timeout=5)
            self.assertEqual(core.read_json(destination, "state"), {"generation": "previous"})
            temps = list(base.glob(".state.json.guampy-*.tmp"))
            self.assertEqual(len(temps), 1)
            self.assertEqual(stat.S_IMODE(temps[0].stat().st_mode), 0o600)

    def test_atomic_json_rejects_symlinked_destination_directory(self):
        with tempfile.TemporaryDirectory() as td:
            base=Path(td); real=base/"real"; real.mkdir(); alias=base/"alias"; alias.symlink_to(real,target_is_directory=True)
            with self.assertRaises(OSError): core.write_json_atomic(alias/"record.json",{"value":1})
            self.assertFalse((real/"record.json").exists())

    def test_audit_regression_atomic_json_does_not_create_through_symlinked_parent(self):
        with tempfile.TemporaryDirectory() as td:
            base = Path(td); real = base / "real"; real.mkdir()
            alias = base / "alias"; alias.symlink_to(real, target_is_directory=True)
            with self.assertRaises((OSError, ValueError)):
                core.write_json_atomic(alias / "new-directory" / "record.json", {"value": 1})
            self.assertFalse((real / "new-directory").exists())

    def test_transaction_lock_serializes_competing_apply_attempts(self):
        with tempfile.TemporaryDirectory() as td:
            base=Path(td); workspace=fixture.initialize(base/"workspace")
            (workspace.source/"file").write_text("new"); (workspace.target/"file").write_text("old")
            inv,profile=fixture_inventory(); plan=planning.make_plan(inv,fixture_report(),profile,["runtime"],"simulation",
                fixture.capture_replacements(workspace,[{"source":"file","target":"file"}]),workspace.workspace_id)
            approval=planning.make_approval(plan,plan["plan_sha256"],"race test")
            def run(_):
                try: return transaction.simulate_atomic_replace(workspace,plan,approval)["state"]
                except ValueError as exc: return str(exc)
            with ThreadPoolExecutor(max_workers=2) as pool:
                results=list(pool.map(run,range(2)))
            self.assertEqual(results.count("completed"),1)
            self.assertTrue(any("journal already exists" in str(x) for x in results))

    def test_approved_replacement_rejects_source_and_target_state_drift(self):
        for drift in ("source", "target"):
            with self.subTest(drift=drift), tempfile.TemporaryDirectory() as td:
                base=Path(td); workspace=fixture.initialize(base/"workspace")
                (workspace.source/"file").write_text("new"); (workspace.target/"file").write_text("old")
                inv,profile=fixture_inventory(); plan=planning.make_plan(inv,fixture_report(),profile,["runtime"],"simulation",
                    fixture.capture_replacements(workspace,[{"source":"file","target":"file"}]),workspace.workspace_id)
                approval=planning.make_approval(plan,plan["plan_sha256"],"drift test")
                changed=workspace.source/"file" if drift=="source" else workspace.target/"file"
                changed.write_text("changed after approval")
                with self.assertRaisesRegex(ValueError,"drift"):
                    transaction.simulate_atomic_replace(workspace,plan,approval)
                self.assertEqual((workspace.target/"file").read_text(),"changed after approval" if drift=="target" else "old")

    def test_process_signals_after_replace_leave_recoverable_journal(self):
        for sig in (signal.SIGINT, signal.SIGTERM, signal.SIGKILL):
            with self.subTest(signal=sig), tempfile.TemporaryDirectory() as td:
                base=Path(td); workspace=fixture.initialize(base/"workspace")
                (workspace.source/"file").write_text("new"); old=workspace.target/"file"; old.write_text("old")
                inv,profile=fixture_inventory(); plan=planning.make_plan(inv,fixture_report(),profile,["runtime"],"simulation",
                    fixture.capture_replacements(workspace,[{"source":"file","target":"file"}]),workspace.workspace_id)
                approval=planning.make_approval(plan,plan["plan_sha256"],"signal test")
                plan_path=base/"plan.json"; approval_path=base/"approval.json"; ready=base/"ready"
                plan_path.write_text(json.dumps(plan)); approval_path.write_text(json.dumps(approval))
                child = """import sys,time
sys.path.insert(0,sys.argv[1])
from pathlib import Path
from deployment import transaction,planning,fixture
plan=planning.validate_plan(__import__('deployment.core',fromlist=['read_json']).read_json(Path(sys.argv[3]),'plan'))
obj=__import__('deployment.core',fromlist=['read_json'])
p=obj.read_json(Path(sys.argv[3]),'plan'); a=obj.read_json(Path(sys.argv[4]),'approval'); ws=fixture.open_workspace(Path(sys.argv[2]))
original=transaction._save
def pause(path,journal):
    if any(op.get('state')=='replaced' for op in journal.get('operations',[])):
        Path(sys.argv[5]).write_text('ready'); time.sleep(90)
    original(path,journal)
transaction._save=pause
transaction.simulate_atomic_replace(ws,p,a)
"""
                env={**os.environ,"PYTHONPATH":str(ROOT/"scripts"),"PYTHONDONTWRITEBYTECODE":"1"}
                proc=subprocess.Popen([sys.executable,"-c",child,str(ROOT/"scripts"),str(workspace.root),str(plan_path),str(approval_path),str(ready)],env=env,
                                      stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
                deadline=time.monotonic()+15
                while time.monotonic()<deadline and not ready.exists() and proc.poll() is None:
                    time.sleep(0.02)
                self.assertTrue(ready.exists(),"child did not reach post-replace/pre-journal boundary")
                proc.send_signal(sig)
                try: proc.wait(timeout=5)
                except subprocess.TimeoutExpired: proc.kill(); proc.wait(timeout=5)
                journal=workspace.journal/(plan["plan_sha256"]+".json")
                result=transaction.recover_simulated_transaction(workspace,journal)
                self.assertEqual(result["status"],"rolled_back")
                self.assertEqual(old.read_text(),"old")

    def test_process_signals_during_backup_never_publish_complete_backup(self):
        for sig in (signal.SIGINT, signal.SIGTERM, signal.SIGKILL):
            with self.subTest(signal=sig), tempfile.TemporaryDirectory() as td:
                base = Path(td); workspace = fixture.initialize(base / "workspace")
                (workspace.source / "state").write_bytes(b"x" * 4096)
                ready = base / "copy-started"; destination = workspace.backup / "interrupted"
                plan, approval = approved_empty_fixture_plan(workspace)
                plan_path, approval_path = base / "plan.json", base / "approval.json"
                plan_path.write_text(json.dumps(plan)); approval_path.write_text(json.dumps(approval))
                child = """import sys,time
from pathlib import Path
sys.path.insert(0,sys.argv[1])
from deployment import backup,fixture,core
ws=fixture.open_workspace(Path(sys.argv[2])); ready=Path(sys.argv[3]); dest=Path(sys.argv[4])
plan=core.read_json(Path(sys.argv[5]),'plan'); approval=core.read_json(Path(sys.argv[6]),'approval')
real=backup.os.read
def pause(fd,size):
 data=real(fd,size)
 if data and not ready.exists():
  ready.write_text('ready'); time.sleep(90)
 return data
backup.os.read=pause
backup.create_fixture_backup(ws,dest,['state'],plan=plan,approval=approval)
"""
                env = {**os.environ, "PYTHONPATH": str(ROOT / "scripts"), "PYTHONDONTWRITEBYTECODE": "1"}
                proc = subprocess.Popen([sys.executable, "-c", child, str(ROOT / "scripts"),
                    str(workspace.root), str(ready), str(destination), str(plan_path), str(approval_path)], env=env,
                    stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
                deadline = time.monotonic() + 10
                while time.monotonic() < deadline and not ready.exists() and proc.poll() is None:
                    time.sleep(0.02)
                self.assertTrue(ready.exists(), "backup child did not reach file-copy boundary")
                proc.send_signal(sig)
                try: proc.wait(timeout=5)
                except subprocess.TimeoutExpired: proc.kill(); proc.wait(timeout=5)
                self.assertFalse(backup.backup_anchor(workspace, destination).exists())
                with self.assertRaises(ValueError): backup.validate_backup(workspace, destination)

    def test_audit_regression_plan_rejects_duplicate_and_unknown_fields_after_digest_recompute(self):
        inv,profile=fixture_inventory(); plan=planning.make_plan(inv,fixture_report(),profile,["runtime"],"simulation")
        payload={k:v for k,v in plan.items() if k not in {"plan_sha256","presentation"}}
        payload["unexpected"]="surprise"
        forged={**payload,"plan_sha256":core.digest_bytes(core.canonical_json(payload)),"presentation":plan["presentation"]}
        with self.assertRaisesRegex(ValueError,"unknown fields"):
            planning.validate_plan(forged)
        with tempfile.TemporaryDirectory() as td:
            p=Path(td)/"dup.json"; p.write_text('{"schema_version":2,"schema_version":2}')
            with self.assertRaisesRegex(ValueError,"duplicate"):
                core.read_json(p,"plan")

    def test_audit_regression_plan_rejects_nonstring_paths_even_with_recomputed_digest(self):
        with tempfile.TemporaryDirectory() as td:
            workspace = fixture.initialize(Path(td) / "workspace")
            (workspace.source / "file").write_text("new")
            inv, profile = fixture_inventory()
            replacements = fixture.capture_replacements(workspace, [{"source": "file", "target": "file"}])
            plan = planning.make_plan(inv, fixture_report(), profile, ["runtime"], "simulation",
                                      replacements, workspace.workspace_id)
            payload = {key: value for key, value in plan.items() if key not in {"plan_sha256", "presentation"}}
            payload["request"]["replacements"][0]["source"] = 7
            payload["operations"][0]["source"] = 7
            forged = {**payload, "plan_sha256": core.digest_bytes(core.canonical_json(payload)),
                      "presentation": plan["presentation"]}
            with self.assertRaisesRegex(ValueError, "path|replacement"):
                planning.validate_plan(forged)

    def test_audit_regression_plan_rejects_unsupported_schema_version(self):
        inv, profile = fixture_inventory()
        plan = planning.make_plan(inv, fixture_report(), profile, ["runtime"], "simulation")
        plan["schema_version"] = 999
        with self.assertRaisesRegex(ValueError, "schema|const"):
            planning.validate_plan(plan)

    def test_audit_regression_fake_path_tools_cannot_verify_invalid_module_signature(self):
        helper_path=ROOT/"scripts/verify-module-signature.py"
        spec=importlib.util.spec_from_file_location("sig_test_helper",helper_path)
        helper=importlib.util.module_from_spec(spec); spec.loader.exec_module(helper)
        with tempfile.TemporaryDirectory() as td:
            base=Path(td); fake=base/"fake"; fake.mkdir(); marker=base/"called"
            for name in ("openssl","modinfo"):
                tool=fake/name; tool.write_text(f"#!/bin/sh\necho called >> '{marker}'\nexit 0\n"); tool.chmod(0o755)
            key=base/"key.pem"; cert=base/"cert.pem"
            subprocess.run(["/usr/bin/openssl","req","-x509","-newkey","rsa:2048","-nodes","-subj","/CN=fixture",
                            "-keyout",str(key),"-out",str(cert),"-days","1"],capture_output=True,check=True,
                           env={"PATH":"/usr/bin:/bin","LC_ALL":"C"})
            module=base/"bad.ko"; trailer=b"~Module signature appended~\n"
            module.write_bytes(b"ELF fixture payload"+b"notpkcs7"+bytes(8)+(8).to_bytes(4,"big")+trailer)
            with mock.patch.dict(os.environ,{"PATH":str(fake)}):
                with self.assertRaises(ValueError): helper.verify(module,cert)
                deployment_artifacts=__import__("deployment.artifacts",fromlist=["_verify_module"])
                failures=deployment_artifacts._verify_module(module,cert,None)
            self.assertTrue(failures)
            self.assertFalse(marker.exists())

    def test_audit_regression_module_verifier_requires_exact_signer_certificate(self):
        helper_path = ROOT / "scripts/verify-module-signature.py"
        spec = importlib.util.spec_from_file_location("sig_exact_cert_test", helper_path)
        helper = importlib.util.module_from_spec(spec); spec.loader.exec_module(helper)
        with tempfile.TemporaryDirectory() as td:
            base = Path(td); key = base / "key.pem"; cert = base / "cert.pem"
            other_key = base / "other-key.pem"; other_cert = base / "other-cert.pem"
            env = {"PATH": "/usr/bin:/bin", "LC_ALL": "C"}
            for out_key, out_cert, name in ((key, cert, "expected"), (other_key, other_cert, "other")):
                subprocess.run(["/usr/bin/openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes",
                    "-subj", f"/CN={name}", "-keyout", str(out_key), "-out", str(out_cert), "-days", "1"],
                    capture_output=True, check=True, env=env)
            payload = base / "payload"; payload.write_bytes(b"module payload")
            signature = base / "signature.der"
            subprocess.run(["/usr/bin/openssl", "cms", "-sign", "-binary", "-in", str(payload),
                "-signer", str(cert), "-inkey", str(key), "-outform", "DER", "-out", str(signature),
                "-nosmimecap", "-noattr"], capture_output=True, check=True, env=env)
            sig = signature.read_bytes()
            module = base / "module.ko"
            module.write_bytes(payload.read_bytes() + sig + bytes(8) + len(sig).to_bytes(4, "big") + helper.TRAILER)
            helper.verify(module, cert)
            with self.assertRaisesRegex(ValueError, "PKCS#7 verification failed"):
                helper.verify(module, other_cert)

    def test_inventory_redacts_fingerprint_and_rejects_mismatch_or_unknown(self):
        inv, profile = fixture_inventory("mismatch")
        self.assertEqual(inv["firmware"]["profile_family_match_status"], "incompatible")
        self.assertNotIn("unrelated-build", json.dumps(inv))
        self.assertEqual(inv["compatibility"]["status"], "incompatible")
        self.assertFalse(inv["privacy"]["serial_collected"])
        unknown = dict(inv)
        unknown["firmware"] = {"profile_family_match_status": "unknown"}
        self.assertEqual(core.profile_compatibility(unknown, profile)["status"], "unknown")

    def test_inventory_missing_values_remain_unknown(self):
        parsed = inventory.parse_remote_output("CODENAME=guamp\n", PROFILE, {"kind": "fixture"})
        self.assertEqual(parsed["device"]["model"], "unknown")
        self.assertEqual(parsed["firmware"]["profile_family_match_status"], "unknown")
        self.assertEqual(parsed["cgroups"]["status"], "unknown")
        self.assertIn("unavailable or incomplete", parsed["cgroups"]["summary"])
        self.assertNotEqual(parsed["compatibility"]["status"], "compatible")

    def test_ssh_argv_keeps_windows_identity_and_strict_host_verification(self):
        argv = transport.ssh_argv("/mnt/c/Windows/OpenSSH/ssh.exe", "guamp-admin", "printf ok",
                                  identity=r"C:\Users\operator\.ssh\key", config=r"C:\Users\operator\.ssh\config")
        self.assertIn("-oStrictHostKeyChecking=yes", argv)
        self.assertIn("-oBatchMode=yes", argv)
        self.assertEqual(argv[argv.index("-i") + 1], r"C:\Users\operator\.ssh\key")
        self.assertEqual(argv[argv.index("-F") + 1], r"C:\Users\operator\.ssh\config")
        with self.assertRaises(ValueError):
            transport.ssh_argv("ssh", "host;reboot", "true")

    def test_fake_ssh_transport_is_read_only_and_never_echoes_target(self):
        with tempfile.TemporaryDirectory() as td:
            fake = Path(td) / "fake-ssh"
            fake.write_text("#!/bin/sh\nprintf 'CODENAME=guamp\\n'\n")
            fake.chmod(0o755)
            ssh = transport.SSHTransport("test-alias", str(fake), timeout=3)
            self.assertEqual(ssh.read("getprop ro.product.device"), "CODENAME=guamp\n")

    def test_transport_access_failure_is_distinct_from_compatibility_blocker(self):
        with mock.patch.object(transport.subprocess, "run", side_effect=OSError("connection refused")):
            with self.assertRaises(transport.DeviceAccessError):
                transport._run_readonly(["ssh", "alias"], 2, "SSH")

    def test_fake_adb_transport_uses_su_and_never_adb_root(self):
        with tempfile.TemporaryDirectory() as td:
            fake = Path(td) / "fake-adb"
            log = Path(td) / "args"
            fake.write_text("#!/bin/sh\nif [ \"$1\" = devices ]; then echo 'List of devices attached'; echo 'fixture\tdevice'; exit 0; fi\nprintf '%s\\n' \"$@\" > \"$FAKE_ADB_LOG\"\nprintf 'CODENAME=guamp\\n'\n")
            fake.chmod(0o755)
            with mock.patch.dict(os.environ, {"FAKE_ADB_LOG": str(log)}):
                adb = transport.ADBTransport(str(fake))
                self.assertEqual(adb.read("id -u"), "CODENAME=guamp\n")
            args = log.read_text()
            self.assertIn("su -c", args)
            self.assertNotIn("root\n", args)
            self.assertNotIn("push", args)
            self.assertNotIn("reboot", args)

    def test_fastboot_transport_has_no_command_path(self):
        with self.assertRaises(PermissionError):
            transport.FastbootTransport.reject("flash")

    def test_artifact_manifest_checks_file_mode_and_symlink(self):
        with tempfile.TemporaryDirectory() as td:
            base = Path(td)
            root, manifest_path, _ = fixture_build(base)
            report = verify_fixture(manifest_path, root)
            self.assertEqual(report["status"], "blocked")
            self.assertEqual(report["boot_image"]["capacity"]["status"], "fits_observed_capacity")
            self.assertEqual(report["module_signature_status"], "verified")
            self.assertEqual(report["kernel_signer_linkage_status"], "verified_build_record_linkage")
            self.assertEqual(report["embedded_kernel_trust_status"], "unknown")
            self.assertEqual(report["live_kernel_acceptance_status"], "not_tested")
            (root / "bin/current").unlink()
            os.symlink("missing", root / "bin/current")
            self.assertEqual(verify_fixture(manifest_path, root)["status"], "invalid")

    def test_artifact_mode_content_missing_and_malformed_manifest_fail(self):
        with tempfile.TemporaryDirectory() as td:
            base = Path(td)
            root, manifest_path, _ = fixture_build(base)
            (root / "bin/tool").chmod(0o644)
            self.assertEqual(verify_fixture(manifest_path, root)["status"], "invalid")
            (root / "bin/tool").chmod(0o755)
            (root / "bin/tool").write_bytes(b"changed")
            self.assertEqual(verify_fixture(manifest_path, root)["status"], "invalid")
            (root / "bin/tool").write_bytes(b"fixture executable")
            (root / "bin/tool").unlink()
            self.assertEqual(verify_fixture(manifest_path, root)["status"], "invalid")
            manifest_path.write_text("{")
            with self.assertRaises(ValueError):
                verify_fixture(manifest_path, root)

    def test_artifact_unsafe_path_and_wrong_schema_are_rejected(self):
        with tempfile.TemporaryDirectory() as td:
            base = Path(td)
            root, manifest_path, manifest = fixture_build(base)
            manifest["stages"][0]["outputs"]["../outside"] = {"kind": "file", "mode": "0600", "sha256": "0" * 64}
            manifest_path.write_text(json.dumps(manifest))
            self.assertEqual(verify_fixture(manifest_path, root)["status"], "invalid")
            manifest["schema_version"] = 1
            manifest_path.write_text(json.dumps(manifest))
            with self.assertRaisesRegex(ValueError, "schema version 2"):
                verify_fixture(manifest_path, root)

    def test_artifact_manifest_requires_complete_ordered_pipeline_and_arm64_elf(self):
        with tempfile.TemporaryDirectory() as td:
            base = Path(td)
            pipeline_case = base / "pipeline-case"
            pipeline_case.mkdir()
            root, manifest_path, manifest = fixture_build(pipeline_case)
            manifest["stages"].pop()
            manifest_path.write_text(json.dumps(manifest))
            with self.assertRaisesRegex(ValueError, "complete ordered 16-stage"):
                verify_fixture(manifest_path, root)
            arch_case = base / "arch-case"
            arch_case.mkdir()
            root, manifest_path, manifest = fixture_build(arch_case)
            # ELF64, little-endian, e_machine=62 (x86-64), which must not pass ARM64 validation.
            header = bytearray(20)
            header[:7] = b"\x7fELF\x02\x01\x01"
            header[18:20] = (62).to_bytes(2, "little")
            tool = root / "stage/data/adb/homeserver/bin/docker"
            tool.parent.mkdir(parents=True)
            tool.write_bytes(header)
            tool.chmod(0o755)
            manifest["stages"][-1]["outputs"]["stage/data/adb/homeserver/bin/docker"] = {
                "kind": "file", "mode": "0755", "sha256": core.sha256_file(tool)}
            manifest["artifact_sha256"]["stage/data/adb/homeserver/bin/docker"] = core.sha256_file(tool)
            manifest_path.write_text(json.dumps(manifest))
            report = verify_fixture(manifest_path, root, profile=PROFILE)
            self.assertEqual(report["status"], "invalid")
            self.assertEqual(report["architecture_status"], "incompatible")

    def test_stage_manifest_schema_v2_is_mandatory(self):
        with tempfile.TemporaryDirectory() as td:
            root, manifest_path, manifest = fixture_build(Path(td))
            manifest["stage_manifest_schema"] = 1
            manifest_path.write_text(json.dumps(manifest))
            with self.assertRaisesRegex(ValueError, "stage manifest schema"):
                verify_fixture(manifest_path, root)

    def test_plan_digest_is_deterministic_and_semantic_changes_invalidate(self):
        inv, profile = fixture_inventory()
        report = fixture_report()
        first = planning.make_plan(inv, report, profile, ["runtime"], "simulation")
        inv["collected_utc"] = "different volatile timestamp"
        second = planning.make_plan(inv, report, profile, ["runtime"], "simulation")
        self.assertEqual(first["plan_sha256"], second["plan_sha256"])
        inv["device"]["kernel_release"] = "changed"
        third = planning.make_plan(inv, report, profile, ["runtime"], "simulation")
        self.assertNotEqual(first["plan_sha256"], third["plan_sha256"])
        forged = dict(third); forged["target"] = {**third["target"], "kernel_release": "forged"}
        with self.assertRaises(ValueError):
            planning.validate_plan(forged)

    def test_read_only_validation_treats_tailscale_as_optional(self):
        inv, _ = fixture_inventory()
        inv["runtime"]["services"]["tailscaled"] = "unavailable"
        with tempfile.TemporaryDirectory() as td:
            path = Path(td) / "inventory.json"
            path.write_text(json.dumps(inv))
            args = parser().parse_args(["validate", "--inventory", str(path), "--json"])
            stdout = io.StringIO()
            with contextlib.redirect_stdout(stdout):
                code = cmd_validate(args)
            report = json.loads(stdout.getvalue())
        self.assertEqual(code, 0)
        self.assertEqual(report["status"], "valid")
        optional = next(x for x in report["checks"] if x["name"] == "optional_service_tailscaled")
        self.assertEqual(optional["status"], "unknown")

    def test_approval_is_digest_bound_and_never_overrides_blockers(self):
        inv, profile = fixture_inventory()
        report = fixture_report()
        plan = planning.make_plan(inv, report, profile, ["runtime"], "simulation")
        with self.assertRaisesRegex(ValueError, "typed approval digest"):
            planning.make_approval(plan, "0" * 64, "test")
        approval = planning.make_approval(plan, plan["plan_sha256"], "fixture operator")
        planning.validate_approval(plan, approval)
        modified = dict(plan)
        modified["components"] = ["kernel"]
        with self.assertRaisesRegex(ValueError, "semantic|digest mismatch"):
            planning.validate_approval(modified, approval)
        blocked = dict(plan, hard_blockers=["firmware unknown"])
        blocked["plan_sha256"] = core.digest_bytes(core.canonical_json({k:v for k,v in blocked.items() if k not in {"plan_sha256","presentation"}}))
        with self.assertRaisesRegex(ValueError, "semantic|cannot approve"):
            planning.make_approval(blocked, blocked["plan_sha256"], "fixture operator")

    def test_backup_protected_permissions_completeness_and_corruption(self):
        with tempfile.TemporaryDirectory() as td:
            base = Path(td); workspace=fixture.initialize(base/"workspace"); source=workspace.source; dest=workspace.backup/"private-backup"
            secret_fixture = source / "state"; secret_fixture.write_text("fixture only"); secret_fixture.chmod(0o640)
            plan, approval = approved_empty_fixture_plan(workspace)
            result = backup.create_fixture_backup(workspace, dest, ["state"], plan=plan, approval=approval)
            self.assertTrue(result["complete"])
            self.assertEqual(stat.S_IMODE(dest.stat().st_mode), 0o700)
            self.assertEqual(stat.S_IMODE((dest / "state").stat().st_mode), 0o600)
            self.assertEqual(backup.validate_backup(workspace, dest, expected_plan_digest=plan["plan_sha256"])["status"], "verified")
            (dest / "unexpected").write_text("unlisted")
            with self.assertRaisesRegex(ValueError, "unlisted or missing"):
                backup.validate_backup(workspace, dest)
            (dest / "unexpected").unlink()
            (dest / "state").write_text("tampered")
            with self.assertRaisesRegex(ValueError, "integrity"):
                backup.validate_backup(workspace, dest)

    def test_backup_interruption_and_insufficient_space(self):
        with tempfile.TemporaryDirectory() as td:
            base=Path(td); workspace=fixture.initialize(base/"workspace"); source=workspace.source
            (source/"a").write_text("a"); (source/"b").write_text("b"); dest=workspace.backup/"interrupted"
            plan, approval = approved_empty_fixture_plan(workspace)
            with self.assertRaises(InterruptedError):
                    backup.create_fixture_backup(workspace,dest,["a","b"],plan=plan,approval=approval,fault_after=1)
            with self.assertRaisesRegex(ValueError,"incomplete"):
                backup.validate_backup(workspace,dest)
            with mock.patch.object(backup.shutil,"disk_usage",return_value=type("Usage",(),{"free":1})()):
                with self.assertRaisesRegex(ValueError,"insufficient free space"):
                    backup.create_fixture_backup(workspace,workspace.backup/"too-small",["a"],plan=plan,approval=approval)

    def test_backup_rejects_unsafe_paths_and_symlink_escape(self):
        with tempfile.TemporaryDirectory() as td:
            base=Path(td); workspace=fixture.initialize(base/"workspace"); source=workspace.source; (source/"inside").write_text("x")
            (source/"escape").symlink_to(base / "outside")
            plan, approval = approved_empty_fixture_plan(workspace)
            for rel in ("../outside", "escape"):
                with self.assertRaises(ValueError):
                    backup.create_fixture_backup(workspace,workspace.backup/("b"+str(len(rel))),[rel],plan=plan,approval=approval)
            with self.assertRaisesRegex(ValueError, "direct child"):
                backup.create_fixture_backup(workspace,source/"nested-backup",["inside"],plan=plan,approval=approval)

    def test_simulated_atomic_replacement_rollback_and_idempotency(self):
        with tempfile.TemporaryDirectory() as td:
            base=Path(td); workspace=fixture.initialize(base/"workspace")
            old=workspace.target/"bin"; old.write_text("old"); old.chmod(0o751); staged_file=workspace.source/"bin"; staged_file.write_text("new"); staged_file.chmod(0o755)
            original_stat=old.stat()
            inv, profile=fixture_inventory()
            report=fixture_report()
            replacement=fixture.capture_replacements(workspace,[{"source":"bin","target":"bin"}])
            plan=planning.make_plan(inv,report,profile,["runtime"],"simulation",replacement,workspace.workspace_id)
            approval=planning.make_approval(plan,plan["plan_sha256"],"fixture")
            journal=workspace.journal/(plan["plan_sha256"]+".json")
            with self.assertRaises(transaction.TransactionInterrupted):
                transaction.simulate_atomic_replace(workspace,plan,approval,fault_after=1)
            self.assertEqual(old.read_text(),"new")
            recovered=transaction.recover_simulated_transaction(workspace,journal)
            self.assertEqual(recovered["status"],"rolled_back")
            self.assertEqual(old.read_text(),"old")
            self.assertEqual(stat.S_IMODE(old.stat().st_mode),0o751)
            self.assertEqual((old.stat().st_uid,old.stat().st_gid),(original_stat.st_uid,original_stat.st_gid))
            self.assertEqual(transaction.recover_simulated_transaction(workspace,journal)["changed"],False)

    def test_simulated_apply_requires_exact_plan_bound_replacements(self):
        inv, profile=fixture_inventory()
        report=fixture_report()
        with tempfile.TemporaryDirectory() as td:
            base=Path(td); workspace=fixture.initialize(base/"workspace")
            (workspace.target/"bin").write_text("old"); (workspace.source/"new").write_text("new")
            replacement=fixture.capture_replacements(workspace,[{"source":"new","target":"bin"}])
            plan=planning.make_plan(inv,report,profile,["runtime"],"simulation",replacement,workspace.workspace_id)
            approval=planning.make_approval(plan,plan["plan_sha256"],"fixture operator")
            plan_path=base/"plan.json"; approval_path=base/"approval.json"
            plan_path.write_text(json.dumps(plan)); approval_path.write_text(json.dumps(approval))
            good=parser().parse_args(["apply","--simulate","--plan",str(plan_path),"--approval",str(approval_path),"--fixture",str(workspace.root)])
            self.assertEqual(cmd_apply(good),0)
            self.assertEqual((workspace.target/"bin").read_text(),"new")

    def test_simulation_cannot_target_repository_or_overlap_stage(self):
        with tempfile.TemporaryDirectory() as td:
            base=Path(td); unsafe=base/"arbitrary"; unsafe.mkdir()
            with self.assertRaisesRegex(ValueError, "must not already exist"):
                fixture.initialize(unsafe)

    def test_blocked_real_apply_and_recover_never_construct_transport(self):
        inv, profile=fixture_inventory()
        report=fixture_report()
        plan=planning.make_plan(inv,report,profile,["runtime"],"real")
        with tempfile.TemporaryDirectory() as td:
            p=Path(td); plan_path=p/"plan.json"; approval_path=p/"approval.json"
            created = datetime.now(timezone.utc)
            plan_path.write_text(json.dumps(plan)); approval_path.write_text(json.dumps({"schema_version": 2, "kind": "guampy-plan-approval",
                "plan_sha256": plan["plan_sha256"], "operator_label": "test", "created_utc": created.isoformat(),
                "expires_utc": (created + timedelta(minutes=5)).isoformat(), "approval_scope": "exact_plan_digest_only; hard blockers remain non-overridable"}))
            args=parser().parse_args(["apply","--plan",str(plan_path),"--approval",str(approval_path)])
            with mock.patch("deployment.cli.SSHTransport") as ssh, mock.patch("deployment.cli.ADBTransport") as adb:
                with self.assertRaisesRegex(ValueError,"hard safety blockers|approval cannot override"):
                    cmd_apply(args)
                ssh.assert_not_called(); adb.assert_not_called()
            args=parser().parse_args(["recover"])
            with self.assertRaisesRegex(ValueError,"real device recovery is disabled"):
                from deployment.cli import cmd_recover
                cmd_recover(args)

    def test_no_force_option_and_transport_error_redaction(self):
        with self.assertRaises(SystemExit):
            parser().parse_args(["apply","--force"])
        clean=core.redact_transport_error(r"ssh failed for admin@192.0.2.2 at C:\Users\private\key")
        self.assertNotIn("192.0.2.2",clean); self.assertNotIn("C:\\Users",clean); self.assertNotIn("admin@",clean)


if __name__ == "__main__":
    unittest.main()
