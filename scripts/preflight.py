#!/usr/bin/env python3
"""Host-only prerequisite report; never contacts a device or network."""
import argparse, json, os, platform, shutil, subprocess, sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
REQUIRED = ["bash", "git", "make", "gcc", "g++", "aarch64-linux-gnu-gcc", "arm-linux-gnueabi-gcc", "python3", "pkg-config", "openssl", "gpg", "gpgv", "file", "readelf", "modinfo", "depmod", "sha256sum", "ar", "ld", "strip", "nproc", "bc", "bison", "flex", "perl", "cpio", "xz", "unzip"]
CONDITIONAL = ["autoconf", "automake", "libtoolize", "curl", "tar", "patch"]

def version(command):
    try:
        p = subprocess.run(command, capture_output=True, text=True, timeout=5)
        return (p.stdout or p.stderr).splitlines()[0][:240] if p.returncode == 0 else "unavailable"
    except (OSError, subprocess.TimeoutExpired): return "unavailable"

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--json", action="store_true")
    args = ap.parse_args()
    linux = platform.system() == "Linux"
    arch_ok = platform.machine().lower() in ("x86_64", "amd64")
    release = Path("/proc/sys/kernel/osrelease").read_text().strip() if Path("/proc/sys/kernel/osrelease").exists() else ""
    wsl2 = "wsl2" in release.lower()
    checks = {name: {"present": shutil.which(name) is not None, "path": shutil.which(name)} for name in REQUIRED + CONDITIONAL}
    checks["git-lfs"] = {"present": shutil.which("git-lfs") is not None, "path": shutil.which("git-lfs")}
    missing = [n for n in REQUIRED if not checks[n]["present"]]
    report = {
        "schema_version": 1, "operation": "preflight", "read_only": True,
        "host": {"system": platform.system(), "machine": platform.machine(), "linux": linux, "wsl2_detected": wsl2, "kernel_release": release},
        "commands": checks,
        "pins": {"go_bootstrap": "1.22.11 (verified stock host toolchain; historical version unknown)", "go_runtime": "1.22.11 (patched from verified source archive)", "go_netd": "1.26.4", "android_ndk": "r21e / 21.4.7075529", "android_clang": "r383902b / AOSP immutable source commit 0e9e7035bf8ad42437c6156e5950eab13655b26c", "zig": "0.13.0 (official release-index SHA-256 pinned)", "magisk_ondk": "r29.3 (official Linux release digest pinned; includes Rust/Cargo)"},
        "blockers": (["Build scripts require a Linux host (native Linux or WSL2)."] if not linux else []) + (["Missing host commands: " + ", ".join(missing)] if missing else []),
        "status": "blocked" if not linux or not arch_ok or missing else "ready"
    }
    if linux and not arch_ok: report["blockers"].insert(0, "The pinned Android NDK and Clang prebuilts target a Linux x86_64 host; this host architecture is unsupported by the recorded workflow.")
    if args.json: print(json.dumps(report, indent=2, sort_keys=True))
    else:
        print(f"Host: {report['host']['system']} {report['host']['machine']} (WSL2={wsl2})")
        print("Required commands: " + ("present" if not missing else "missing " + ", ".join(missing)))
        print("Status: " + report["status"])
        for item in report["blockers"]: print("BLOCKER: " + item)
    return 3 if not linux or not arch_ok or missing else 0
if __name__ == "__main__": sys.exit(main())
