#!/usr/bin/env python3
"""Privacy-conscious, read-only Guampy host/device inventory."""
import argparse, json, os, re, shutil, subprocess, sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
PROFILE = json.loads((ROOT / "devices/motorola/guamp/profile.json").read_text())
HYBRID_V1_CONTROLLERS = {"cpu", "memory", "cpuset", "blkio", "cpuacct", "devices", "freezer"}


def classify_cgroup_layout(v1_mount_options: str | None, cgroup2_controllers: str | None,
                           cgroup2_mounts: int | None) -> dict:
    """Classify only observable controller availability; missing observations stay unknown."""
    if v1_mount_options is None or cgroup2_controllers is None or cgroup2_mounts is None:
        return {"status": "unknown", "observed_v1_mount_options": v1_mount_options or "unavailable",
                "observed_cgroup2_controllers": cgroup2_controllers or "unavailable",
                "observed_cgroup2_mounts": cgroup2_mounts}
    v1 = {token for token in re.split(r"[,;:\s]+", v1_mount_options) if token}
    v2 = set(cgroup2_controllers.split())
    missing_v1 = sorted(HYBRID_V1_CONTROLLERS - v1)
    missing_v2 = [] if "pids" in v2 else ["pids"]
    missing = missing_v1 + ["cgroup2:" + item for item in missing_v2]
    status = "supported" if cgroup2_mounts > 0 and not missing else "unsupported"
    return {"status": status, "observed_v1_mount_options": v1_mount_options,
            "observed_cgroup2_controllers": sorted(v2), "observed_cgroup2_mounts": cgroup2_mounts,
            "missing_required_controllers": missing}

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--json", action="store_true")
    ap.add_argument("--adb", metavar="PATH", help="explicit ADB executable; no ADB command runs without this option")
    ap.add_argument("--include-serial", action="store_true", help="include device serial in report (sensitive; opt-in)")
    a = ap.parse_args()
    out = {"schema_version": 1, "read_only": True, "profile_id": PROFILE["profile_id"], "host": {"project": "guampy", "adb_requested": bool(a.adb)}, "device": None, "checks": [], "privacy": {"serial_included": bool(a.include_serial)}}
    if not a.adb:
        out["status"] = "host_only"
        print(json.dumps(out, indent=2) if a.json else "No device queried. Pass --adb PATH to run read-only inventory.")
        return 0
    adb = a.adb
    if not (Path(adb).is_file() and os.access(adb, os.X_OK)) and shutil.which(adb) is None:
        print(f"error: ADB executable not found: {adb}", file=sys.stderr); return 5
    adb = shutil.which(adb) or adb
    try:
        devices = subprocess.run([adb, "devices", "-l"], capture_output=True, text=True, timeout=15, check=True).stdout.splitlines()
    except (OSError, subprocess.SubprocessError) as e:
        print(f"error: ADB inventory failed: {e}", file=sys.stderr); return 5
    rows = [line.split() for line in devices[1:] if line.strip() and "\tdevice" in line]
    if len(rows) != 1:
        out["status"] = "unknown" if not rows else "ambiguous"
        out["device_count"] = len(rows)
        print(json.dumps(out, indent=2) if a.json else f"Expected one authorized device, found {len(rows)}.")
        return 5
    serial = rows[0][0]
    shell = 'printf "ROOT_UID=%s\\n" "$(id -u)"; printf "MODEL=%s\\n" "$(getprop ro.product.model)"; printf "CODENAME=%s\\n" "$(getprop ro.product.device)"; printf "ANDROID=%s\\n" "$(getprop ro.build.version.release)"; printf "FINGERPRINT=%s\\n" "$(getprop ro.build.fingerprint)"; printf "ARCH=%s\\n" "$(uname -m)"; printf "KERNEL=%s\\n" "$(uname -r)"; printf "SELINUX=%s\\n" "$(getenforce)"; printf "SLOT_SUFFIX=%s\\n" "$(getprop ro.boot.slot_suffix)"; printf "BOOTLOADER_LOCKED=%s\\n" "$(getprop ro.boot.flash.locked)"; printf "VERIFIED_BOOT_STATE=%s\\n" "$(getprop ro.boot.verifiedbootstate)"; printf "CGROUP2=%s\\n" "$(grep -c " - cgroup2 " /proc/mounts)"; printf "CGROUP_V1_MOUNT_OPTIONS=%s\\n" "$(awk \'$3 == "cgroup" {printf "%s%s", sep, $4; sep=";"}\' /proc/mounts)"; printf "CGROUP2_CONTROLLERS=%s\\n" "$(cat /sys/fs/cgroup/cgroup.controllers 2>/dev/null || true)"; printf "CGROUP2_SUBTREE_CONTROL=%s\\n" "$(cat /sys/fs/cgroup/cgroup.subtree_control 2>/dev/null || true)"; printf "MAGISK=%s\\n" "$(magisk -v 2>/dev/null || true)"; printf "MODULE_COUNT=%s\\n" "$(find /vendor/lib/modules -type f -name "*.ko" 2>/dev/null | wc -l)"; for k in CONFIG_ANDROID_PARANOID_NETWORK CONFIG_MODULE_SIG_FORCE CONFIG_MODULE_SIG_ALL CONFIG_SPECULATIVE_PAGE_FAULT; do if [ -r /proc/config.gz ]; then v=$(zcat /proc/config.gz 2>/dev/null | grep -m1 "^$k=" || true); [ -n "$v" ] || v=not_set; else v=unavailable; fi; printf "KCONFIG_%s=%s\\n" "$k" "$v"; done'
    try:
        raw = subprocess.run([adb, "-s", serial, "shell", "su -c '" + shell.replace("'", "'\\''") + "'"], capture_output=True, text=True, timeout=25, check=True).stdout
    except (OSError, subprocess.SubprocessError) as e:
        print(f"error: root read-only inventory failed (check Magisk shell authorization): {e}", file=sys.stderr); return 5
    values = {}
    for line in raw.replace("\r", "").splitlines():
        if "=" in line:
            key, value = line.split("=", 1); values[key] = value.strip()
    # Keep raw diagnostic data out of output; retain only selected scalar fields.
    model, codename, android = values.get("MODEL", ""), values.get("CODENAME", ""), values.get("ANDROID", "")
    fingerprint, arch, kernel, selinux = values.get("FINGERPRINT", ""), values.get("ARCH", ""), values.get("KERNEL", ""), values.get("SELINUX", "")
    cgroup = values.get("CGROUP2", "0").isdigit() and int(values.get("CGROUP2", "0")) > 0
    cgroup2_count = int(values["CGROUP2"]) if values.get("CGROUP2", "").isdigit() else None
    cgroup_check = classify_cgroup_layout(values.get("CGROUP_V1_MOUNT_OPTIONS"),
                                           values.get("CGROUP2_CONTROLLERS"), cgroup2_count)
    magisk = values.get("MAGISK") or None
    expected = PROFILE["reported_device"]
    checks = [
        {"name":"root_access", "status":"supported" if values.get("ROOT_UID") == "0" else "unsupported" if values.get("ROOT_UID") else "unknown", "observed_uid":values.get("ROOT_UID", "unavailable")},
        {"name":"model_family", "status":"supported" if re.search(r"G\s*\(?9\)?\s*Play", model, re.I) else "unknown", "observed":model or "unknown"},
        {"name":"codename", "status":"supported" if codename == expected["codename"] else "unsupported" if codename else "unknown", "observed":codename},
        {"name":"android_release", "status":"supported" if android == expected["android_release"] else "unsupported" if android else "unknown", "observed":android},
        {"name":"architecture", "status":"supported" if arch in ("aarch64", "arm64") else "unsupported" if arch else "unknown", "observed":arch},
        {"name":"kernel_release", "status":"supported" if kernel == expected["kernel_release"] else "unsupported" if kernel else "unknown", "observed":kernel},
        {"name":"selinux", "status":"supported" if selinux == "Enforcing" else "unsupported" if selinux else "unknown", "observed":selinux},
        {"name":"cgroup2_source_visible", "status":"supported" if cgroup else "unknown", "observed":cgroup},
        {"name":"hybrid_cgroup_layout", **cgroup_check,
         "observed_cgroup2_subtree_control":values.get("CGROUP2_SUBTREE_CONTROL", "unavailable")},
        {"name":"firmware_build", "status":"supported" if expected["firmware_build_family"] in fingerprint else "unknown", "observed":fingerprint or "unavailable"},
        {"name":"boot_slot", "status":"unknown", "observed":values.get("SLOT_SUFFIX") or "unreported; blank does not prove single-slot"},
        {"name":"bootloader_state", "status":"unknown", "observed_locked":values.get("BOOTLOADER_LOCKED") or "unreported", "observed_verified_boot":values.get("VERIFIED_BOOT_STATE") or "unreported"},
        {"name":"magisk", "status":"supported" if magisk else "unknown", "observed_version":magisk or "unavailable"},
        {"name":"vendor_module_files", "status":"unknown", "observed_count":values.get("MODULE_COUNT", "unavailable")},
        {"name":"module_vermagic/signatures", "status":"unknown", "observed":"not inferred from file count; requires per-module metadata inspection"},
        {"name":"boot_image_metadata", "status":"unknown", "observed":"requires matching operator-supplied boot image inspection"},
    ]
    for config in ("CONFIG_ANDROID_PARANOID_NETWORK", "CONFIG_MODULE_SIG_FORCE", "CONFIG_MODULE_SIG_ALL", "CONFIG_SPECULATIVE_PAGE_FAULT"):
        observed = values.get("KCONFIG_" + config, "unavailable")
        status = "supported" if observed == config + "=y" else "unsupported" if observed.startswith(config + "=") or observed == "not_set" else "unknown"
        checks.append({"name": config, "status": status, "observed": observed})
    out["checks"] = checks
    out["device"] = {"model":model or "unknown", "codename":codename or "unknown", "android_release":android or "unknown", "firmware_fingerprint":fingerprint or "unknown", "architecture":arch or "unknown", "kernel_release":kernel or "unknown", "selinux":selinux or "unknown"}
    if a.include_serial: out["device"]["serial"] = serial
    if any(c["status"] == "unsupported" for c in checks): out["status"] = "unsupported"
    elif any(c["status"] == "unknown" for c in checks): out["status"] = "unknown"
    else: out["status"] = "supported_profile_match"
    print(json.dumps(out, indent=2, sort_keys=True) if a.json else "\n".join(f"{c['name']}: {c['status']} ({c.get('observed', c.get('observed_version',''))})" for c in checks))
    return 0
if __name__ == "__main__": sys.exit(main())
