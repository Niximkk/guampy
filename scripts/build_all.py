#!/usr/bin/env python3
"""Resume-safe host-only orchestration for the complete Guampy artifact set."""
from __future__ import annotations

import argparse
import fcntl
import hashlib
import json
import os
import signal
import shutil
import stat
import subprocess
import sys
import time
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

ROOT = Path(__file__).resolve().parent.parent
CONFIG_TEMPLATE = ROOT / "config/build-all.example.json"
STAGE_MANIFEST_SCHEMA = 2


class BuildInterrupted(Exception):
    def __init__(self, signum: int):
        self.signum = signum
        super().__init__(f"build interrupted by signal {signum}")


def sha256(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b""):
            h.update(chunk)
    return h.hexdigest()


def git_revision(path: Path) -> str:
    return subprocess.check_output(["git", "-C", str(path), "rev-parse", "HEAD"], text=True).strip()


def canonical(value: Any) -> bytes:
    return json.dumps(value, sort_keys=True, separators=(",", ":")).encode()


def load_config(path: Path) -> tuple[dict[str, Any], Path]:
    try:
        raw = json.loads(path.read_text())
    except (OSError, json.JSONDecodeError) as exc:
        raise ValueError(f"cannot read build configuration {path}: {exc}") from exc
    if not isinstance(raw, dict) or not isinstance(raw.get("workspace"), str):
        raise ValueError("config must contain a string 'workspace'")
    base = path.resolve().parent
    workspace = Path(raw["workspace"]).resolve()
    if workspace == ROOT or ROOT in workspace.parents:
        raise ValueError("workspace must be outside the Guampy checkout to keep generated/private data untracked")
    jobs = raw.get("jobs", os.cpu_count() or 2)
    if isinstance(jobs, bool) or not isinstance(jobs, int) or jobs < 1 or jobs > 256:
        raise ValueError("jobs must be an integer from 1 through 256")
    download_toolchains = raw.get("download_toolchains", True)
    if not isinstance(download_toolchains, bool):
        raise ValueError("download_toolchains must be true or false")
    private = raw.get("private_inputs", {})
    if not isinstance(private, dict):
        raise ValueError("private_inputs must be an object")
    resolved: dict[str, str] = {}
    for key in ("base_boot", "vintf_matrix", "base_dtb", "system_trusted_keys"):
        val = private.get(key, "")
        if not isinstance(val, str):
            raise ValueError(f"private_inputs.{key} must be a path string or empty")
        if val:
            p = Path(val)
            p = (base / p).resolve() if not p.is_absolute() else p.resolve()
            if not p.is_file() or not os.access(p, os.R_OK):
                raise ValueError(f"private_inputs.{key} must point to a readable file")
            resolved[key] = str(p)
        else:
            resolved[key] = ""
    cfg = {"jobs": jobs, "download_toolchains": download_toolchains,
           "build_time": raw.get("build_time", "2026-12-31T00:00:00Z"),
           "private_inputs": resolved}
    try:
        if not isinstance(cfg["build_time"], str):
            raise ValueError
        parsed_time = datetime.fromisoformat(cfg["build_time"].replace("Z", "+00:00"))
        if parsed_time.tzinfo is None:
            raise ValueError
    except (AttributeError, ValueError):
        raise ValueError("build_time must be an ISO-8601 timestamp with a timezone, for example 2026-12-31T00:00:00Z")
    return cfg, workspace


class Orchestrator:
    def __init__(self, cfg: dict[str, Any], workspace: Path, dry_run: bool):
        self.cfg, self.w, self.dry_run = cfg, workspace, dry_run
        self.profile = json.loads((ROOT / "devices/motorola/guamp/profile.json").read_text(encoding="utf-8"))
        capacity = self.profile.get("reported_device", {}).get("boot_metadata", {}).get("partition_capacity", {})
        self.boot_capacity = capacity.get("bytes") if type(capacity.get("bytes")) is int else None
        self.boot_capacity_evidence = capacity.get("evidence_class", "unknown")
        self.state = workspace / ".guampy"
        self.logs = self.state / "logs"
        self.manifests = self.state / "stages"
        self.src = workspace / "sources"
        self.tc = workspace / "toolchains"
        self.sdk = workspace / "android-sdk"
        self.kernel = workspace / "kernel"
        self.modules_unsigned = self.kernel / "vendor-modules-unsigned"
        self.modules_signed = self.kernel / "vendor-modules-signed"
        self.runtime = workspace / "runtime"
        self.sshsrc = workspace / "ssh-source"
        self.sshbin = workspace / "ssh-bin"
        self.comp = workspace / "ssh-completion"
        self.bcomp = workspace / "ssh-bash-completion"
        self.libseccomp = workspace / "libseccomp-arm64"
        self.overlay = workspace / "ramdisk.cpio"
        self.boot_inputs = workspace / "boot-inputs"
        self.boot = workspace / "guamp-boot.img"
        self.stage = workspace / "stage"
        self.plan: list[tuple[str, list[tuple[str, dict[str, str]]], list[str], list[Path]]] = []
        self._define_plan()

    def _git(self, name: str) -> Path:
        return self.src / "sources" / name

    def _define_plan(self) -> None:
        s = self.src / "sources"
        tc = self.tc / "installed"
        sdk = self.sdk
        env = lambda **kw: {k: str(v) for k, v in kw.items() if v is not None}
        archives = ["go1.22.11.linux-amd64.tar.gz", "go1.26.4.linux-amd64.tar.gz", "android-ndk-r21e-linux-x86_64.zip", "zig-linux-x86_64-0.13.0.tar.xz", "clang-r383902b.tar.gz", "ondk-r29.3-linux.tar.xz"]
        stages = [
          ("bootstrap", [("bootstrap", env())], [*(f"toolchains/{x}" for x in archives), "android-sdk/ndk/21.4.7075529/source.properties", "android-sdk/ndk/magisk/ONDK_VERSION"], [self.tc, sdk]),
          ("sources", [("sources", env(GUAMP_SOURCE_DIR=self.src))], [*(f"sources/sources/{x}" for x in ("kernel", "techpack-camera", "techpack-display", "techpack-video", "moby", "docker-cli", "docker-compose", "containerd", "runc", "magisk", "libseccomp", "motorola-modules", "qca-wlan", "qca-fw-api", "qca-wifi-host-cmn", "qcom-audio-kernel"))], [self.src]),
          ("patches", [("runtime and kernel patches", env(GUAMP_KERNEL_SRC=self._git("kernel"), GUAMP_MOBY_SRC=self._git("moby"), GUAMP_CONTAINERD_SRC=self._git("containerd"), GUAMP_RUNC_SRC=self._git("runc"))),
                        ("Magisk patches", env(GUAMP_MAGISK_SRC=self._git("magisk")))], ["sources/sources/kernel", "sources/sources/moby", "sources/sources/containerd", "sources/sources/runc", "sources/sources/magisk"], []),
          ("runtime-go", [("patched Go toolchain", env(GUAMP_GO_ARCHIVE=self.tc / "go1.22.11.linux-amd64.tar.gz", GUAMP_GO_WORK=self.w / "go-runtime", GOROOT_BOOTSTRAP=tc / "go-1.22.11"))], ["go-runtime/goroot/bin/go"], [self.w / "go-runtime"]),
          ("network-daemon", [("guamp-netd", env(GUAMP_NETD_GO=tc / "go-1.26.4/bin/go", GUAMP_NETD_OUT=self.w / "guamp-netd"))], ["guamp-netd"], [self.w / "guamp-netd"]),
          ("docker-clis", [("Docker CLI", env(GUAMP_DOCKER_CLI_OUT=self.w / "docker")), ("Docker Compose", env(GUAMP_DOCKER_COMPOSE_OUT=self.w / "docker-compose"))], ["docker", "docker-compose"], [self.w / "docker", self.w / "docker-compose"]),
          ("kernel-modules", [("kernel", env(GUAMP_KERNEL_SRC=self._git("kernel"), GUAMP_CLANG_BIN=tc / "clang-r383902b/bin", GUAMP_NDK_BIN=sdk / "ndk/21.4.7075529/toolchains/llvm/prebuilt/linux-x86_64/bin", GUAMP_SYSTEM_TRUSTED_KEYS=self.cfg["private_inputs"]["system_trusted_keys"] or None, GUAMP_BUILD_DIR=self.kernel, JOBS=self.cfg["jobs"])),
              ("Motorola modules", env(GUAMP_KERNEL_SRC=self._git("kernel"), GUAMP_KERNEL_BUILD_DIR=self.kernel, GUAMP_ANDROID_TOP=self.src / "android-tree", GUAMP_CLANG_BIN=tc / "clang-r383902b/bin", GUAMP_NDK_BIN=sdk / "ndk/21.4.7075529/toolchains/llvm/prebuilt/linux-x86_64/bin")),
              ("Qualcomm audio modules", env(GUAMP_KERNEL_SRC=self._git("kernel"), GUAMP_KERNEL_BUILD_DIR=self.kernel, GUAMP_ANDROID_TOP=self.src / "android-tree", GUAMP_CLANG_BIN=tc / "clang-r383902b/bin", GUAMP_NDK_BIN=sdk / "ndk/21.4.7075529/toolchains/llvm/prebuilt/linux-x86_64/bin")),
              ("Qualcomm WLAN module", env(GUAMP_KERNEL_SRC=self._git("kernel"), GUAMP_KERNEL_BUILD_DIR=self.kernel, GUAMP_ANDROID_TOP=self.src / "android-tree", GUAMP_CLANG_BIN=tc / "clang-r383902b/bin", GUAMP_NDK_BIN=sdk / "ndk/21.4.7075529/toolchains/llvm/prebuilt/linux-x86_64/bin")),
              ("module signing", env(GUAMP_KERNEL_SRC=self._git("kernel"), GUAMP_KERNEL_BUILD_DIR=self.kernel, GUAMP_UNSIGNED_MODULE_DIR=self.modules_unsigned, GUAMP_SIGNED_MODULE_DIR=self.modules_signed, GUAMP_LLVM_STRIP=tc / "clang-r383902b/bin/llvm-strip"))],
              ["kernel/arch/arm64/boot/Image", "kernel/Module.symvers", "kernel/System.map", "kernel/vendor-modules-signed",
               "kernel/certs/signing_key.pem", "kernel/certs/signing_key.x509", "kernel/scripts/sign-file",
               "kernel/include/config/kernel.release"], [self.kernel]),
          ("libseccomp", [("static ARM64 libseccomp", env(GUAMP_LIBSECCOMP_SRC=self._git("libseccomp"), GUAMP_LIBSECCOMP_OUT=self.libseccomp, GUAMP_ZIG_ARCHIVE=self.tc / "zig-linux-x86_64-0.13.0.tar.xz", JOBS=self.cfg["jobs"]))], ["libseccomp-arm64/lib/libseccomp.a"], [self.libseccomp]),
          ("runtime", [("Moby/containerd/runc", env(GUAMP_MOBY_SRC=self._git("moby"), GUAMP_CONTAINERD_SRC=self._git("containerd"), GUAMP_RUNC_SRC=self._git("runc"), GUAMP_LIBSECCOMP_PREFIX=self.libseccomp, GUAMP_ZIG=self.tc / "installed/zig-0.13.0/zig", GUAMP_RUNC_CC=ROOT / "scripts/zig-aarch64-linux-musl-cc", GUAMP_RUNTIME_GO=self.w / "go-runtime/goroot/bin/go", GUAMP_RUNC_GO=tc / "go-1.22.11/bin/go", GUAMP_RUNTIME_OUT=self.runtime, GUAMP_BUILD_TIME=self.cfg["build_time"]))], ["runtime"], [self.runtime]),
          ("ssh", [("verified Dropbear sources", env(GUAMP_DROPBEAR_SOURCE_DIR=self.sshsrc / "dropbear")),
                    ("Dropbear", env(GUAMP_DROPBEAR_SOURCE_DIR=self.sshsrc / "dropbear", GUAMP_DROPBEAR_OUT_DIR=self.sshbin, GUAMP_BUILD_DIR=self.w / "dropbear-work", GUAMP_ANDROID_NDK=sdk / "ndk/21.4.7075529")),
                    ("Bash", env(GUAMP_BASH_SOURCE_DIR=self.sshsrc / "bash", GUAMP_SSH_BIN_OUT_DIR=self.sshbin, GUAMP_BUILD_DIR=self.w / "bash-work", GUAMP_ANDROID_NDK=sdk / "ndk/21.4.7075529", GUAMP_BUILD_JOBS=self.cfg["jobs"])),
                    ("shell launcher", env(GUAMP_SSH_BIN_OUT_DIR=self.sshbin, GUAMP_BUILD_DIR=self.w / "shell-launcher-work", GUAMP_ANDROID_NDK=sdk / "ndk/21.4.7075529")),
                    ("Docker completion", env(GUAMP_COMPLETION_DIR=self.comp)),
                    ("bash-completion", env(GUAMP_BASH_COMPLETION_DIR=self.bcomp))],
                    ["ssh-bin", "ssh-completion", "ssh-bash-completion"],
                    [self.sshsrc, self.sshbin, self.comp, self.bcomp]),
          ("magisk-native", [("Magisk native", env(GUAMP_MAGISK_SRC=self._git("magisk"), GUAMP_ANDROID_SDK_ROOT=sdk, GUAMP_PYTHON="python3"))], ["sources/sources/magisk/native/out/arm64-v8a/magiskboot", "sources/sources/magisk/native/out/x86_64/magiskboot"], [self._git("magisk") / "native/out"]),
          ("boot-inputs", [("extract private boot inputs", env(GUAMP_MAGISKBOOT=self._git("magisk") / "native/out/x86_64/magiskboot", GUAMP_BASE_BOOT=self.cfg["private_inputs"]["base_boot"], GUAMP_BASE_DTB=self.cfg["private_inputs"]["base_dtb"] or None, GUAMP_VINTF_MATRIX=self.cfg["private_inputs"]["vintf_matrix"] or None, GUAMP_BOOT_INPUTS_OUT=self.boot_inputs))], ["boot-inputs/base.dtb", "boot-inputs/compatibility_matrix.4.xml", "boot-inputs/SHA256SUMS"], [self.boot_inputs]),
          ("overlay", [("Magisk ramdisk overlay", env(GUAMP_MAGISKBOOT=self._git("magisk") / "native/out/x86_64/magiskboot", GUAMP_BASE_BOOT=self.cfg["private_inputs"]["base_boot"], GUAMP_SIGNED_MODULE_DIR=self.modules_signed, GUAMP_VINTF_MATRIX=self.boot_inputs / "compatibility_matrix.4.xml", GUAMP_RAMDISK_OUT=self.overlay))], ["ramdisk.cpio", "ramdisk.cpio.manifest"], [self.overlay, Path(str(self.overlay) + ".manifest")]),
          ("boot-image", [("local boot-image repack", env(GUAMP_MAGISKBOOT=self._git("magisk") / "native/out/x86_64/magiskboot", GUAMP_BASE_BOOT=self.cfg["private_inputs"]["base_boot"], GUAMP_KERNEL_IMAGE=self.kernel / "arch/arm64/boot/Image", GUAMP_RAMDISK_CPIO=self.overlay, GUAMP_DTB=self.boot_inputs / "base.dtb", GUAMP_BOOT_OUT=self.boot, GUAMP_BOOT_PARTITION_CAPACITY_BYTES=str(self.boot_capacity or ""), GUAMP_BOOT_CAPACITY_EVIDENCE=self.boot_capacity_evidence))], ["guamp-boot.img"], [self.boot]),
          ("stage", [("Android runtime staging", self._stage_env())], ["stage"], [self.stage]),
          ("artifact-validation", [("validate staged tree", env(GUAMP_STAGE_TO_VALIDATE=self.stage)),
                                   ("validate boot image capacity", env(GUAMP_BOOT_IMAGE=self.boot,
                                    GUAMP_BOOT_PARTITION_CAPACITY_BYTES=str(self.boot_capacity or ""),
                                    GUAMP_BOOT_CAPACITY_EVIDENCE=self.boot_capacity_evidence))], ["stage"], []),
        ]
        self.plan = stages

    @staticmethod
    def _version(command: str) -> str:
        try:
            result = subprocess.run([command, "--version"], text=True, capture_output=True, timeout=5)
            first = (result.stdout or result.stderr).splitlines()
            return first[0][:240] if result.returncode == 0 and first else "unavailable"
        except (OSError, subprocess.TimeoutExpired):
            return "unavailable"

    def _stage_env(self) -> dict[str, str]:
        b = self.sshbin
        return {"GUAMP_STAGE_DIR": str(self.stage), "GUAMP_DOCKER_CLI": str(self.w / "docker"), "GUAMP_DOCKER_COMPOSE": str(self.w / "docker-compose"),
          "GUAMP_DOCKERD": str(self.runtime / "moby/dockerd"), "GUAMP_CONTAINERD": str(self.runtime / "containerd/containerd"), "GUAMP_CONTAINERD_SHIM": str(self.runtime / "containerd/containerd-shim-runc-v2"),
          "GUAMP_RUNC": str(self.runtime / "runc/runc-guamp"), "GUAMP_NETD": str(self.w / "guamp-netd"), "GUAMP_DROPBEAR": str(b / "dropbear"), "GUAMP_DROPBEARKEY": str(b / "dropbearkey"),
          "GUAMP_DROPBEAR_PASSWORD_TOOL": str(b / "guamp-ssh-password"), "GUAMP_SCP": str(b / "scp"), "GUAMP_BASH": str(b / "bash"), "GUAMP_SHELL_LAUNCHER": str(b / "guampy-shell"),
          "GUAMP_BASH_COMPLETION_DIR": str(self.bcomp), "GUAMP_DOCKER_COMPLETION": str(self.comp / "docker")}

    def _script(self, title: str) -> list[str]:
        table = {"bootstrap": [str(ROOT / "scripts/guampy"), "bootstrap", "--dir", str(self.tc), "--sdk-dir", str(self.sdk)] + (["--download"] if self.cfg["download_toolchains"] else []),
          "sources": [str(ROOT / "scripts/fetch-pinned-sources.sh")], "runtime and kernel patches": [str(ROOT / "scripts/verify-pins.sh")], "Magisk patches": [str(ROOT / "scripts/apply-magisk-patch.sh")],
          "patched Go toolchain": [str(ROOT / "scripts/build-runtime-go-toolchain.sh")], "guamp-netd": [str(ROOT / "scripts/build-guamp-netd.sh")], "Docker CLI": [str(ROOT / "scripts/fetch-docker-cli.sh")], "Docker Compose": [str(ROOT / "scripts/fetch-docker-compose.sh")],
          "kernel": [str(ROOT / "scripts/build-kernel.sh")], "Motorola modules": [str(ROOT / "scripts/build-motorola-modules.sh")], "Qualcomm audio modules": [str(ROOT / "scripts/build-audio-modules.sh")], "Qualcomm WLAN module": [str(ROOT / "scripts/build-wlan-module.sh")], "module signing": [str(ROOT / "scripts/sign-kernel-modules.sh")],
          "static ARM64 libseccomp": [str(ROOT / "scripts/build-libseccomp-arm64.sh")], "Moby/containerd/runc": [str(ROOT / "scripts/build-runtime-components.sh")], "verified Dropbear sources": [str(ROOT / "scripts/fetch-dropbear-source.sh")], "Dropbear": [str(ROOT / "networking/guamp-netd/deploy/ssh/build-dropbear.sh")],
          "Bash": [str(ROOT / "networking/guamp-netd/deploy/ssh/build-bash.sh")], "shell launcher": [str(ROOT / "networking/guamp-netd/deploy/ssh/build-shell-launcher.sh")], "Docker completion": [str(ROOT / "scripts/fetch-ssh-docker-completion.sh")], "bash-completion": [str(ROOT / "scripts/fetch-ssh-bash-completion.sh")],
          "Magisk native": [str(ROOT / "scripts/build-magisk-native.sh")], "extract private boot inputs": [str(ROOT / "scripts/extract-magisk-boot-inputs.sh")], "Magisk ramdisk overlay": [str(ROOT / "scripts/build-magisk-ramdisk-overlay.sh")], "local boot-image repack": [str(ROOT / "scripts/repack-guamp-boot.sh")], "Android runtime staging": [str(ROOT / "scripts/stage-android-runtime.sh")], "validate staged tree": [str(ROOT / "scripts/guampy"), "validate-stage"], "validate boot image capacity": [str(ROOT / "scripts/validate-android-boot.py"), "--image", str(self.boot), "--capacity-bytes", str(self.boot_capacity or ""), "--capacity-evidence", self.boot_capacity_evidence]}
        return table[title]

    def _preflight(self) -> None:
        if self.dry_run:
            return
        if self.boot_capacity is None or self.boot_capacity <= 0 or self.boot_capacity_evidence == "unknown":
            raise ValueError("supported guamp profile has no qualified boot partition capacity; no compilation was started")
        missing = [key for key in ("base_boot", "vintf_matrix") if not self.cfg["private_inputs"][key]]
        if missing:
            raise ValueError("complete build requires readable private_inputs: " + ", ".join(missing) + "; no compilation was started")
        preflight = [str(ROOT / "scripts/preflight.py"), "--json", "--full-build"]
        result = subprocess.run(preflight, text=True, capture_output=True)
        try:
            report = json.loads(result.stdout)
        except json.JSONDecodeError:
            detail = result.stderr.strip() or result.stdout.strip() or f"exit {result.returncode}"
            raise ValueError("host preflight failed: " + detail)
        if not isinstance(report, dict):
            raise ValueError("host preflight failed: expected a JSON object")
        blockers = report.get("blockers", [])
        if result.returncode or blockers:
            detail = "; ".join(blockers) if blockers else result.stderr.strip() or f"exit {result.returncode}"
            raise ValueError("host preflight blockers: " + detail)

    def _source_state(self) -> dict[str, str]:
        roots = {name: self._git(name) for name in ("kernel", "techpack-camera", "techpack-display", "techpack-video", "moby", "docker-cli", "docker-compose", "containerd", "runc", "magisk", "libseccomp", "motorola-modules", "qca-wlan", "qca-fw-api", "qca-wifi-host-cmn", "qcom-audio-kernel")}
        result: dict[str, str] = {}
        for name, path in roots.items():
            if not path.exists(): continue
            revision = git_revision(path)
            submodules = subprocess.check_output(["git", "-C", str(path), "submodule", "status", "--recursive"], text=True, stderr=subprocess.DEVNULL).strip()
            diff = subprocess.check_output(["git", "-C", str(path), "diff", "HEAD", "--binary"])
            untracked = subprocess.check_output(["git", "-C", str(path), "ls-files", "--others", "--exclude-standard", "-z"]).decode().split("\0")
            untracked_state = {item: sha256(path / item) for item in untracked if item and (path / item).is_file()}
            state = {"revision": revision, "submodules": submodules,
                     "diff_sha256": hashlib.sha256(diff).hexdigest(), "untracked": untracked_state}
            result[name] = hashlib.sha256(canonical(state)).hexdigest()
        return result

    def _pinned_source_state(self) -> dict[str, str]:
        roots = ("kernel", "techpack-camera", "techpack-display", "techpack-video", "moby", "docker-cli",
                 "docker-compose", "containerd", "runc", "magisk", "libseccomp", "motorola-modules",
                 "qca-wlan", "qca-fw-api", "qca-wifi-host-cmn", "qcom-audio-kernel")
        result = {}
        for name in roots:
            path = self._git(name)
            if not path.exists():
                continue
            revision = git_revision(path)
            submodules = subprocess.check_output(["git", "-C", str(path), "submodule", "status", "--recursive"], text=True, stderr=subprocess.DEVNULL).strip()
            result[name] = revision + ("+submodules:" + hashlib.sha256(submodules.encode()).hexdigest() if submodules else "")
        return result

    def _inputs(self, name: str, deps: dict[str, str]) -> dict[str, Any]:
        command_paths = []
        for title, _ in next(x[1:2] for x in self.plan if x[0] == name)[0]:
            try:
                command_paths.append(Path(self._script(title)[0]))
            except KeyError:
                pass
        common: list[Path] = []
        groups = {
            "bootstrap": ["manifests/", "scripts/bootstrap-toolchains.sh", "scripts/hash-tree.py"],
            "sources": ["manifests/", "scripts/fetch-pinned-sources.sh"],
            "patches": ["kernel/patches/", "runtime/", "deploy/magisk/patches/", "scripts/verify-pins.sh", "scripts/apply-magisk-patch.sh"],
            "runtime-go": ["runtime/go/", "scripts/build-runtime-go-toolchain.sh"],
            "network-daemon": ["networking/guamp-netd/", "scripts/build-guamp-netd.sh"],
            "docker-clis": ["manifests/", "scripts/fetch-docker-cli.sh", "scripts/fetch-docker-compose.sh"],
            "kernel-modules": ["kernel/configs/", "kernel/patches/", "scripts/build-kernel.sh", "scripts/build-motorola-modules.sh", "scripts/build-audio-modules.sh", "scripts/build-wlan-module.sh", "scripts/sign-kernel-modules.sh"],
            "libseccomp": ["scripts/build-libseccomp-arm64.sh", "manifests/versions.tsv"],
            "runtime": ["runtime/", "scripts/build-runtime-components.sh", "scripts/zig-aarch64-linux-musl-cc"],
            "ssh": ["networking/guamp-netd/deploy/ssh/", "scripts/fetch-dropbear-source.sh", "scripts/fetch-ssh-docker-completion.sh", "scripts/fetch-ssh-bash-completion.sh"],
            "magisk-native": ["deploy/magisk/", "scripts/build-magisk-native.sh"],
            "boot-inputs": ["scripts/extract-magisk-boot-inputs.sh"],
            "overlay": ["deploy/magisk/", "scripts/build-magisk-ramdisk-overlay.sh"],
            "boot-image": ["scripts/repack-guamp-boot.sh"],
            "stage": ["scripts/stage-android-runtime.sh"],
            "artifact-validation": ["scripts/validate-staging.py", "scripts/guampy"],
        }
        tracked = subprocess.check_output(["git", "-C", str(ROOT), "ls-files", "-z"]).decode().split("\0")
        selected = groups.get(name, [])
        script_paths = [ROOT / item for item in tracked if item and any(item.startswith(x) if x.endswith("/") else item == x for x in selected)]
        script_paths.extend(common + command_paths + [ROOT / item for item in selected if not item.endswith("/")])
        entries = {p.relative_to(ROOT).as_posix(): sha256(p) for p in sorted(set(script_paths)) if p.is_file()}
        relevant_private = {
            "kernel-modules": ("system_trusted_keys",),
            "boot-inputs": ("base_boot", "base_dtb", "vintf_matrix"),
            "overlay": ("base_boot",),
            "boot-image": ("base_boot",),
        }.get(name, ())
        private = {k: sha256(Path(self.cfg["private_inputs"][k])) for k in relevant_private if self.cfg["private_inputs"][k]}
        command_plan = next(x[1] for x in self.plan if x[0] == name)
        execution_digest = hashlib.sha256(canonical(command_plan)).hexdigest()
        patched = {}
        if name not in ("bootstrap", "sources", "patches"):
            patched = self._source_state()
        source_revisions = {} if name in ("bootstrap", "sources") else (
            self._pinned_source_state() if name == "patches" else self._source_state())
        modes = {p.relative_to(ROOT).as_posix(): p.stat().st_mode & 0o777 for p in script_paths if p.is_file()}
        return {"stage": name, "scripts": entries, "script_modes": modes, "execution_plan_sha256": execution_digest, "dependencies": deps,
                "jobs": self.cfg["jobs"] if name in ("kernel-modules", "libseccomp", "runtime", "ssh") else None,
                "download_toolchains": self.cfg["download_toolchains"] if name == "bootstrap" else None,
                "go_cache_policy": "workspace-private-v1" if name in ("network-daemon", "runtime") else None,
                "build_time": self.cfg["build_time"] if name == "runtime" else None,
                "private_input_sha256": private,
                "patched_source_state": patched,
                "source_revisions": source_revisions}

    def _legacy_outputs(self, paths: list[Path], stage: str | None = None) -> dict[str, str]:
        """Read the v1 content-only representation for explicit safe migration."""
        out: dict[str, str] = {}
        source_state = self._pinned_source_state() if stage == "sources" else {}
        for path in paths:
            if stage == "sources" and path.is_dir() and (path / ".git").exists():
                out[str(path.relative_to(self.w))] = source_state.get(path.name, git_revision(path))
            elif stage == "patches" and path.is_dir() and (path / ".git").exists():
                diff = subprocess.check_output(["git", "-C", str(path), "diff", "--binary", "HEAD"])
                out[str(path.relative_to(self.w))] = hashlib.sha256(diff).hexdigest()
            elif path.is_file(): out[str(path.relative_to(self.w))] = sha256(path)
            elif path.is_dir():
                for child in sorted(path.rglob("*")):
                    if child.is_symlink():
                        out[str(child.relative_to(self.w))] = hashlib.sha256(("symlink:" + os.readlink(child)).encode()).hexdigest()
                    elif child.is_file():
                        out[str(child.relative_to(self.w))] = sha256(child)
        return out

    def _legacy_compatible_outputs(self, paths: list[Path], stage: str | None = None) -> dict[str, str]:
        """Project current outputs onto paths recorded by the v1 stage schema."""
        legacy = self._legacy_outputs(paths, stage)
        if stage == "kernel-modules":
            # V2 adds signer identity and verification tools to the output set.
            # V1 did not hash these; migration validates key/certificate pairing
            # and verifies all existing module signatures before recording them.
            for rel in ("kernel/certs/signing_key.pem", "kernel/certs/signing_key.x509",
                        "kernel/scripts/sign-file", "kernel/include/config/kernel.release"):
                legacy.pop(rel, None)
        return legacy

    def _outputs(self, paths: list[Path], stage: str | None = None) -> dict[str, dict[str, Any]]:
        """Capture contents, file modes, directory modes, and symlink identity."""
        out: dict[str, dict[str, Any]] = {}
        source_state = self._pinned_source_state() if stage == "sources" else {}
        for path in paths:
            key = str(path.relative_to(self.w))
            if stage == "sources" and path.is_dir() and (path / ".git").exists():
                out[key] = {"kind": "git", "revision": source_state.get(path.name, git_revision(path))}
                continue
            if stage == "patches" and path.is_dir() and (path / ".git").exists():
                diff = subprocess.check_output(["git", "-C", str(path), "diff", "--binary", "HEAD"])
                out[key] = {"kind": "git-diff", "sha256": hashlib.sha256(diff).hexdigest()}
                continue
            candidates = [path]
            if path.is_dir() and not path.is_symlink():
                candidates.extend(sorted(path.rglob("*")))
            for item in candidates:
                st = item.lstat()
                item_key = str(item.relative_to(self.w))
                mode = format(stat.S_IMODE(st.st_mode), "04o")
                if stat.S_ISLNK(st.st_mode):
                    target = os.readlink(item)
                    out[item_key] = {"kind": "symlink", "mode": mode, "target": target,
                                     "sha256": hashlib.sha256(("symlink:" + target).encode()).hexdigest()}
                elif stat.S_ISDIR(st.st_mode):
                    out[item_key] = {"kind": "directory", "mode": mode}
                elif stat.S_ISREG(st.st_mode):
                    out[item_key] = {"kind": "file", "mode": mode, "sha256": sha256(item)}
                else:
                    raise ValueError(f"unsupported artifact type in stage output: {item}")
        return out

    def _legacy_modes_valid(self, name: str, outputs: list[Path]) -> bool:
        """Check executable and secret-key invariants before upgrading a v1 cache."""
        executable_outputs = {
            "bootstrap": ["toolchains/installed/go-1.22.11/bin/go", "toolchains/installed/go-1.26.4/bin/go",
                          "toolchains/installed/zig-0.13.0/zig", "toolchains/installed/clang-r383902b/bin/clang"],
            "runtime-go": ["go-runtime/goroot/bin/go"],
            "network-daemon": ["guamp-netd"],
            "docker-clis": ["docker", "docker-compose"],
            "runtime": ["runtime/moby/dockerd", "runtime/containerd/containerd",
                        "runtime/containerd/containerd-shim-runc-v2", "runtime/runc/runc-guamp"],
            "ssh": ["ssh-bin/dropbear", "ssh-bin/dropbearkey", "ssh-bin/guamp-ssh-password",
                    "ssh-bin/scp", "ssh-bin/bash", "ssh-bin/guampy-shell"],
            "magisk-native": ["sources/sources/magisk/native/out/arm64-v8a/magiskboot",
                              "sources/sources/magisk/native/out/x86_64/magiskboot"],
        }
        for rel in executable_outputs.get(name, []):
            path = self.w / rel
            if not path.is_file() or not os.access(path, os.X_OK):
                return False
        for root in outputs:
            if not root.exists() and not root.is_symlink():
                return False
            candidates = [root]
            if root.is_dir() and not root.is_symlink():
                candidates.extend(root.rglob("*"))
            for path in candidates:
                st = path.lstat()
                if not stat.S_ISLNK(st.st_mode) and stat.S_IMODE(st.st_mode) & 0o022:
                    return False
        signing_key = self.kernel / "certs/signing_key.pem"
        if name == "kernel-modules":
            certificate = self.kernel / "certs/signing_key.x509"
            sign_file = self.kernel / "scripts/sign-file"
            release_file = self.kernel / "include/config/kernel.release"
            signed_dir = self.kernel / "vendor-modules-signed"
            if not all(path.is_file() for path in (signing_key, certificate, sign_file, release_file)):
                return False
            if (not stat.S_ISREG(signing_key.lstat().st_mode) or
                    stat.S_IMODE(signing_key.lstat().st_mode) != 0o600 or
                    not os.access(sign_file, os.X_OK)):
                return False
            modules = sorted(signed_dir.glob("*.ko"))
            if not modules:
                return False
            try:
                key_public = subprocess.run(
                    ["openssl", "pkey", "-in", str(signing_key), "-pubout", "-outform", "DER"],
                    check=True, capture_output=True).stdout
                cert_pem = subprocess.run(
                    ["openssl", "x509", "-in", str(certificate), "-pubkey", "-noout"],
                    check=True, capture_output=True).stdout
                cert_public = subprocess.run(
                    ["openssl", "pkey", "-pubin", "-outform", "DER"],
                    input=cert_pem, check=True, capture_output=True).stdout
                if not key_public or key_public != cert_public:
                    return False
                subprocess.run(
                    [sys.executable, str(ROOT / "scripts/verify-module-signature.py"),
                     "--certificate", str(certificate), *map(str, modules)],
                    check=True, capture_output=True, text=True)
            except (OSError, subprocess.SubprocessError):
                return False
        return True

    def _manifest_status(self, name: str, fingerprint: str, legacy_fingerprint: str,
                         outputs: list[Path]) -> str:
        p = self._manifest_path(name)
        if not p.is_file(): return "invalid"
        try: data = json.loads(p.read_text())
        except (OSError, json.JSONDecodeError): return "invalid"
        try:
            current_outputs = self._outputs(outputs, name)
            legacy_outputs = self._legacy_compatible_outputs(outputs, name)
        except (FileNotFoundError, OSError, ValueError):
            return "invalid"
        if data.get("schema_version") == STAGE_MANIFEST_SCHEMA:
            return "valid" if (data.get("fingerprint") == fingerprint and data.get("outputs") == current_outputs and
                                bool(data.get("outputs")) and isinstance(data.get("generation"), str) and
                                data.get("generation") and self._semantic_ok(name)) else "invalid"
        if data.get("schema_version") == 1 and name != "artifact-validation":
            if (data.get("fingerprint") == legacy_fingerprint and data.get("outputs") == legacy_outputs and
                    bool(data.get("outputs")) and self._legacy_modes_valid(name, outputs) and self._semantic_ok(name)):
                return "migrate"
        return "invalid"

    def _write_stage_manifest(self, name: str, fingerprint: str, inputs: dict[str, Any],
                              outputs: dict[str, dict[str, Any]], duration: float,
                              generation: str | None = None) -> str:
        generation = generation or hashlib.sha256(
            f"{name}:{fingerprint}:{time.time_ns()}".encode()).hexdigest()
        record = {"schema_version": STAGE_MANIFEST_SCHEMA, "stage": name, "fingerprint": fingerprint,
                  "generation": generation, "inputs": self._safe_inputs(inputs),
                  "outputs": outputs, "duration_seconds": duration}
        tmp = self._manifest_path(name).with_suffix(".json.tmp")
        tmp.write_text(json.dumps(record, indent=2, sort_keys=True) + "\n")
        os.chmod(tmp, 0o600)
        tmp.replace(self._manifest_path(name))
        return generation

    def _semantic_ok(self, name: str) -> bool:
        if name != "patches": return True
        specs = [("kernel", "kernel/patches/0001-nfs-readpage-callback-type.patch"),
                 ("moby", "runtime/docker/patches/0001-android-runtime-compat.patch"),
                 ("containerd", "runtime/containerd/patches/0001-android-runtime-compat.patch"),
                 ("runc", "runtime/runc/patches/0001-android-runtime-compat.patch"),
                 ("magisk", "deploy/magisk/patches/0001-guamp-magisk-boot-compat.patch"),
                 ("magisk", "deploy/magisk/patches/0002-magisk-build-python-compat.patch")]
        for repo, patch in specs:
            result = subprocess.run(["git", "-C", str(self._git(repo)), "apply", "--reverse", "--check", str(ROOT / patch)], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            if result.returncode: return False
        return True

    def _manifest_path(self, name: str) -> Path:
        return self.manifests / f"{name}.json"

    @staticmethod
    def _safe_inputs(inputs: dict[str, Any]) -> dict[str, Any]:
        result = dict(inputs)
        private = result.pop("private_input_sha256", {})
        if private:
            result["private_inputs_declared"] = sorted(private)
        return result

    def _run(self, name: str, commands: list[tuple[str, dict[str, str]]], expected: list[str]) -> None:
        print(f"==> {name}", flush=True)
        for title, extra in commands:
            cmd = self._script(title)
            if title == "validate staged tree": cmd.append(extra["GUAMP_STAGE_TO_VALIDATE"])
            env = os.environ.copy(); env.update(extra)
            if name in ("network-daemon", "runtime"):
                env["GOCACHE"] = str(self.state / "go-cache")
                Path(env["GOCACHE"]).mkdir(parents=True, exist_ok=True, mode=0o700)
            if name == "kernel-modules": env["JOBS"] = str(self.cfg["jobs"])
            if title in ("Motorola modules", "Qualcomm audio modules", "Qualcomm WLAN module"): env["GUAMP_BUILD_JOBS"] = str(self.cfg["jobs"])
            if title == "Moby/containerd/runc": env["GUAMP_BUILD_TIME"] = self.cfg["build_time"]
            log = self.logs / f"{name}.log"
            print(f"   {title}: log {log}", flush=True)
            with log.open("ab") as stream:
                stream.write(("\n\n$ " + " ".join(cmd) + "\n").encode())
                stream.flush()
                child = subprocess.Popen(cmd, cwd=ROOT, env=env, stdout=stream, stderr=subprocess.STDOUT,
                                         start_new_session=True)
                try:
                    returncode = child.wait()
                except (KeyboardInterrupt, BuildInterrupted) as interrupted:
                    signum = interrupted.signum if isinstance(interrupted, BuildInterrupted) else signal.SIGINT
                    try:
                        os.killpg(child.pid, signum)
                    except ProcessLookupError:
                        pass
                    try:
                        child.wait(timeout=10)
                    except subprocess.TimeoutExpired:
                        try: os.killpg(child.pid, signal.SIGTERM)
                        except ProcessLookupError: pass
                        try:
                            child.wait(timeout=5)
                        except subprocess.TimeoutExpired:
                            try: os.killpg(child.pid, signal.SIGKILL)
                            except ProcessLookupError: pass
                            child.wait()
                    raise
            if returncode:
                raise RuntimeError(f"stage {name} failed during {title} (exit {returncode}); inspect {log}")
        missing = [p for p in expected if not (self.w / p).exists()]
        if missing: raise RuntimeError(f"stage {name} reported success but expected outputs are missing: {', '.join(missing)}")

    def execute(self) -> int:
        self._preflight()
        if self.dry_run:
            print(f"Workspace: {self.w}")
            for name, commands, expected, _owned in self.plan:
                print(f"{name}:")
                for title, extra in commands:
                    print(f"  - {title}: {' '.join(self._script(title))}")
                    if extra: print("    environment keys: " + ", ".join(sorted(extra)))
                print("  outputs: " + ", ".join(expected))
            print("private inputs: base_boot and a firmware-matched vintf_matrix are required; base_dtb may be supplied or extracted from base_boot")
            print("dry-run complete; no files were created or changed")
            return 0
        self.w.mkdir(parents=True, exist_ok=True, mode=0o700)
        for protected in (self.w, self.state, self.logs, self.manifests):
            protected.mkdir(mode=0o700, parents=True, exist_ok=True)
            os.chmod(protected, 0o700)
        lock_path = self.state / "build.lock"
        lock = lock_path.open("a+")
        os.chmod(lock_path, 0o600)
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError as exc:
            lock.close()
            raise RuntimeError(f"another build is using workspace {self.w}") from exc
        try:
            previous_term = signal.getsignal(signal.SIGTERM)
            def on_sigterm(signum, _frame):
                raise BuildInterrupted(signum)
            signal.signal(signal.SIGTERM, on_sigterm)
            try:
                return self._execute_locked()
            finally:
                signal.signal(signal.SIGTERM, previous_term)
        finally:
            lock.close()

    def _execute_locked(self) -> int:
        start_all = time.monotonic(); completed: dict[str, str] = {}; legacy_completed: dict[str, str] = {}; stage_records = []
        previous_final = self.w / "build-manifest.json"
        if previous_final.exists():
            stale_manifest = self.state / "stale" / datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%SZ") / "build-manifest.json"
            stale_manifest.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
            if stale_manifest.exists():
                stale_manifest = stale_manifest.with_name("build-manifest-" + str(time.time_ns()) + ".json")
            shutil.move(str(previous_final), str(stale_manifest))
        for name, commands, expected, owned in self.plan:
            inputs = self._inputs(name, completed)
            fingerprint = hashlib.sha256(canonical(inputs)).hexdigest()
            legacy_inputs = self._inputs(name, legacy_completed)
            legacy_fingerprint = hashlib.sha256(canonical(legacy_inputs)).hexdigest()
            output_paths = [self.w / p for p in expected]
            verify_started = time.monotonic()
            cache_status = self._manifest_status(name, fingerprint, legacy_fingerprint, output_paths)
            if cache_status in ("valid", "migrate"):
                outputs = self._outputs(output_paths, name)
                legacy_outputs = self._legacy_compatible_outputs(output_paths, name)
                legacy_digest = hashlib.sha256(canonical(legacy_outputs)).hexdigest()
                previous = json.loads(self._manifest_path(name).read_text())
                if cache_status == "migrate":
                    generation = self._write_stage_manifest(name, fingerprint, inputs, outputs,
                                                            previous.get("duration_seconds", 0))
                    status = "migrated-v1"
                else:
                    generation = previous["generation"]
                    status = "resumed"
                print(f"==> {name}: {status}; verified manifest + {len(outputs)} mode-aware outputs", flush=True)
                completed[name] = hashlib.sha256(canonical({"generation": generation, "outputs": outputs})).hexdigest()
                legacy_completed[name] = legacy_digest
                stage_records.append({"name": name, "status": status, "fingerprint": fingerprint, "generation": generation, "inputs": self._safe_inputs(inputs), "outputs": outputs,
                    "duration_seconds": previous.get("duration_seconds", 0), "verification_duration_seconds": round(time.monotonic() - verify_started, 3)})
                continue
            # A dangling symlink is still an owned stale artifact and must be
            # quarantined before its replacement stage runs.
            present = [p for p in owned if p.exists() or p.is_symlink()]
            if present:
                stale_dir = self.state / "stale" / datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%S.%fZ") / name
                stale_dir.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
                for item in present:
                    dest = stale_dir / item.relative_to(self.w)
                    dest.parent.mkdir(parents=True, exist_ok=True)
                    if dest.exists(): raise RuntimeError(f"stale artifact quarantine collision: {dest}")
                    shutil.move(str(item), str(dest))
                print(f"{name}: prior outputs moved to {stale_dir}; stage inputs or checksums changed", flush=True)
            started = time.monotonic()
            self._run(name, commands, expected)
            duration = round(time.monotonic() - started, 3)
            outputs = self._outputs(output_paths, name)
            legacy_outputs = self._legacy_compatible_outputs(output_paths, name)
            if not outputs: raise RuntimeError(f"stage {name} produced no checksum-addressable outputs")
            legacy_digest = hashlib.sha256(canonical(legacy_outputs)).hexdigest()
            generation = self._write_stage_manifest(name, fingerprint, inputs, outputs, duration)
            completed[name] = hashlib.sha256(canonical({"generation": generation, "outputs": outputs})).hexdigest()
            legacy_completed[name] = legacy_digest
            stage_records.append({"name": name, "status": "built", "fingerprint": fingerprint, "generation": generation, "outputs": outputs, "duration_seconds": duration, "verification_duration_seconds": 0})
        artifact_hashes = {}
        for record in stage_records:
            if record["name"] in ("sources", "patches"):
                continue
            for key, digest in record["outputs"].items():
                artifact = self.w / key
                if artifact.is_file() and not artifact.is_symlink() and digest.get("kind") == "file":
                    artifact_hashes[key] = digest["sha256"]
        source_state = next((record["outputs"] for record in stage_records if record["name"] == "sources"), {})
        patch_state = next((record["outputs"] for record in stage_records if record["name"] == "patches"), {})
        final = {"schema_version": 2, "stage_manifest_schema": STAGE_MANIFEST_SCHEMA, "project": "Guampy", "build_kind": "host-only complete artifact set", "created_utc": datetime.now(timezone.utc).isoformat(),
                 "host": {"platform": sys.platform, "machine": os.uname().machine, "release": os.uname().release,
                          "tools": {name: self._version(name) for name in ("gcc", "g++", "ld", "make", "python3")}},
                "source_revisions": self._source_state(), "stages": stage_records,
                "toolchains": {"go_bootstrap_runtime": "1.22.11", "go_netd": "1.26.4", "android_ndk": "r21e / 21.4.7075529", "android_clang": "r383902b", "zig": "0.13.0", "magisk_ondk": "r29.3"},
                "artifact_sha256": artifact_hashes,
                "source_state_sha256": source_state,
                "patch_state_sha256": patch_state,
                "total_duration_seconds": round(time.monotonic()-start_all, 3),
                "summed_stage_build_duration_seconds": round(sum(record["duration_seconds"] for record in stage_records), 3),
                 "device_access": False, "reproducibility": "functional inputs and output checksums recorded; cross-host byte identity not claimed"}
        dest = self.w / "build-manifest.json"; tmp = dest.with_suffix(".json.tmp")
        tmp.write_text(json.dumps(final, indent=2, sort_keys=True) + "\n"); os.chmod(tmp, 0o600); tmp.replace(dest)
        print(f"Build complete. Machine manifest: {dest}")
        return 0


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--config", type=Path, default=Path("config/build-all.json"))
    parser.add_argument("--dry-run", action="store_true")
    args = parser.parse_args()
    try:
        cfg, workspace = load_config(args.config.resolve())
        return Orchestrator(cfg, workspace, args.dry_run).execute()
    except BuildInterrupted as exc:
        print(f"guampy build all: interrupted by signal {exc.signum}; completed stage manifests remain resumable", file=sys.stderr)
        return 128 + exc.signum
    except KeyboardInterrupt:
        print("guampy build all: interrupted; completed stage manifests remain resumable", file=sys.stderr)
        return 130
    except (ValueError, RuntimeError, OSError, subprocess.CalledProcessError) as exc:
        print(f"guampy build all: error: {exc}", file=sys.stderr)
        return 3


if __name__ == "__main__":
    raise SystemExit(main())
