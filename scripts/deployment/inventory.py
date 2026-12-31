"""Sanitized, versioned, read-only Android inventory collection."""
from __future__ import annotations

import re
from datetime import datetime, timezone
from typing import Any

from .core import INVENTORY_SCHEMA, digest_bytes, profile_compatibility
from .transport import Transport

REMOTE_INVENTORY = r'''set +e
emit() { printf '%s=%s\n' "$1" "$2"; }
emit ROOT_UID "$(id -u 2>/dev/null)"
emit MODEL "$(getprop ro.product.model)"
emit CODENAME "$(getprop ro.product.device)"
emit ANDROID_RELEASE "$(getprop ro.build.version.release)"
emit ABI "$(getprop ro.product.cpu.abi)"
emit KERNEL "$(uname -r 2>/dev/null)"
emit SECURITY_PATCH "$(getprop ro.build.version.security_patch)"
emit FINGERPRINT "$(getprop ro.build.fingerprint)"
emit VENDOR_FINGERPRINT "$(getprop ro.vendor.build.fingerprint)"
emit PRODUCT_FINGERPRINT "$(getprop ro.product.build.fingerprint)"
emit ODM_FINGERPRINT "$(getprop ro.odm.build.fingerprint)"
emit SYSTEM_FINGERPRINT "$(getprop ro.system.build.fingerprint)"
emit DISPLAY_ID "$(getprop ro.build.display.id)"
emit BUILD_INCREMENTAL "$(getprop ro.build.version.incremental)"
emit SLOT "$(getprop ro.boot.slot_suffix)"
emit BOOT_LOCKED "$(getprop ro.boot.flash.locked)"
emit VERIFIED_BOOT "$(getprop ro.boot.verifiedbootstate)"
emit VBMETA_STATE "$(getprop ro.boot.vbmeta.device_state)"
emit DYNAMIC_PARTITIONS "$(getprop ro.boot.dynamic_partitions)"
emit SELINUX "$(getenforce 2>/dev/null)"
emit MODULE_SIG_ENFORCE "$(cat /sys/module/module/parameters/sig_enforce 2>/dev/null)"
for k in CONFIG_ANDROID_PARANOID_NETWORK CONFIG_MODULE_SIG_FORCE CONFIG_MODULE_SIG_ALL CONFIG_SPECULATIVE_PAGE_FAULT CONFIG_CGROUPS CONFIG_NAMESPACES CONFIG_OVERLAY_FS CONFIG_VETH CONFIG_BRIDGE CONFIG_BRIDGE_NETFILTER CONFIG_TUN CONFIG_SECCOMP; do
  if [ -r /proc/config.gz ]; then v=$(zcat /proc/config.gz 2>/dev/null | grep -m1 "^$k=" | cut -d= -f2-); [ -n "$v" ] || v=not_set; else v=unavailable; fi
  emit "KCONFIG_$k" "$v"
done
mv=$(grep -m1 '^MAGISK_VER=' /data/adb/magisk/util_functions.sh 2>/dev/null | cut -d"'" -f2)
[ -n "$mv" ] || mv=unavailable
emit MAGISK_VERSION "$mv"
[ -d /data/adb/post-fs-data.d ] && emit MAGISK_POST_FS_DATA present || emit MAGISK_POST_FS_DATA unavailable
[ -d /data/adb/service.d ] && emit MAGISK_SERVICE_D present || emit MAGISK_SERVICE_D unavailable
prop_override=no
for f in /data/adb/modules/*/system.prop; do [ -r "$f" ] || continue; while IFS='=' read -r k v; do case "$k" in ro.build.fingerprint|ro.vendor.build.fingerprint|ro.product.build.fingerprint|ro.odm.build.fingerprint|ro.system.build.fingerprint|ro.build.id|ro.build.display.id|ro.build.version.incremental|ro.vendor.build.version.incremental) prop_override=yes;; esac; done < "$f"; done
emit MAGISK_BUILD_IDENTITY_PROP_OVERRIDE "$prop_override"
emit MODULE_FILES "$(find /vendor/lib/modules /data/adb/modules -type f -name '*.ko' 2>/dev/null | wc -l | tr -d ' ')"
emit MODULES_LOADED "$(wc -l < /proc/modules 2>/dev/null | tr -d ' ')"
if command -v modinfo >/dev/null 2>&1; then
  mt=0; mv=0; ms=0; mh=0; mk=0
  for f in $(find /vendor/lib/modules /data/adb/modules -type f -name '*.ko' 2>/dev/null); do
    mt=$((mt+1)); v=$(modinfo -F vermagic "$f" 2>/dev/null); s=$(modinfo -F signer "$f" 2>/dev/null); h=$(modinfo -F sig_hashalgo "$f" 2>/dev/null); k=$(modinfo -F sig_key "$f" 2>/dev/null)
    case "$v" in "$(uname -r)"*) mv=$((mv+1));; esac
    [ -n "$s" ] && ms=$((ms+1)); [ -n "$h" ] && mh=$((mh+1)); [ -n "$k" ] && mk=$((mk+1))
  done
  emit MODINFO_AVAILABLE yes; emit MODULE_METADATA_TOTAL "$mt"; emit MODULE_VERMAGIC_MATCH "$mv"; emit MODULE_SIGNER_PRESENT "$ms"; emit MODULE_SIG_HASH_PRESENT "$mh"; emit MODULE_SIG_KEY_PRESENT "$mk"
else emit MODINFO_AVAILABLE no; fi
while read c h n e; do [ "$c" = '#subsys_name' ] && continue; emit "CGROUP_ENABLED_$c" "$e"; done < /proc/cgroups
if [ -r /sys/fs/cgroup/cgroup.controllers ]; then emit CGROUP2_CONTROLLERS "$(cat /sys/fs/cgroup/cgroup.controllers)"; else emit CGROUP2_CONTROLLERS unavailable; fi
p=$(pidof dockerd 2>/dev/null); p=${p%% *}
if [ -n "$p" ]; then
  mounts=$(grep ' - cgroup ' "/proc/$p/mountinfo" 2>/dev/null | sed -E 's/^.* - cgroup [^ ]+ [^ ]+ //g' | tr '\n' ','); emit CGROUP_V1_MOUNTS "$mounts"
  cgroup_mount=$(awk '$0 ~ / - cgroup2 / {print $5; exit}' "/proc/$p/mountinfo" 2>/dev/null)
  cgroup_rel=$(awk -F: '$1 == "0" {print $3; exit}' "/proc/$p/cgroup" 2>/dev/null)
  case "$cgroup_rel" in /*) ;; *) cgroup_rel=unavailable;; esac
  case "$cgroup_rel" in *..*) cgroup_rel=unavailable;; esac
  if [ -n "$cgroup_mount" ] && [ "$cgroup_rel" != unavailable ] && [ -r "$cgroup_mount$cgroup_rel/cgroup.controllers" ]; then
    emit DOCKER_CGROUP2_EFFECTIVE "$(cat "$cgroup_mount$cgroup_rel/cgroup.controllers" 2>/dev/null)"
    emit DOCKER_CGROUP2_DELEGATED "$(cat "$cgroup_mount$cgroup_rel/cgroup.subtree_control" 2>/dev/null)"
  else emit DOCKER_CGROUP2_EFFECTIVE unavailable; emit DOCKER_CGROUP2_DELEGATED unavailable; fi
  emit DOCKER_CGROUP2_MOUNT "$(grep -c ' - cgroup2 ' "/proc/$p/mountinfo" 2>/dev/null)"
else emit CGROUP_V1_MOUNTS unavailable; emit DOCKER_CGROUP2_MOUNT unavailable; emit DOCKER_CGROUP2_EFFECTIVE unavailable; emit DOCKER_CGROUP2_DELEGATED unavailable; fi
emit DOCKER_CLI_VERSION "$(/data/adb/homeserver/bin/docker --version 2>/dev/null | head -1)"
emit DOCKER_SERVER_VERSION "$(/data/adb/homeserver/bin/docker version --format '{{.Server.Version}}' 2>/dev/null)"
emit DOCKER_COMPOSE_VERSION "$(/data/adb/homeserver/bin/docker compose version 2>/dev/null | head -1)"
emit CONTAINERD_VERSION "$(/data/adb/homeserver/lab/bin/containerd --version 2>/dev/null | head -1)"
emit RUNC_VERSION "$(/data/adb/homeserver/lab/bin/runc-guamp --version 2>/dev/null | head -1)"
emit BASH_VERSION "$(/data/adb/homeserver/ssh/bin/bash --version 2>/dev/null | head -1)"
emit DROPBEAR_VERSION "$(/data/adb/homeserver/ssh/bin/dropbear -V 2>&1 | head -1)"
for spec in docker:/data/adb/homeserver/bin/docker dockerd:/data/adb/homeserver/lab/bin/dockerd containerd:/data/adb/homeserver/lab/bin/containerd shim:/data/adb/homeserver/lab/bin/containerd-shim-runc-v2 runc:/data/adb/homeserver/lab/bin/runc-guamp netd:/data/adb/homeserver/lab/bin/guamp-netd bash:/data/adb/homeserver/ssh/bin/bash dropbear:/data/adb/homeserver/ssh/bin/dropbear; do
  key=${spec%%:*}; f=${spec#*:}; if [ -f "$f" ]; then h=$(sha256sum "$f" 2>/dev/null | cut -d' ' -f1); m=$(stat -c %a "$f" 2>/dev/null); emit "BIN_${key}_SHA256" "$h"; emit "BIN_${key}_MODE" "$m"; else emit "BIN_${key}_SHA256" unavailable; fi
done
for svc in dockerd containerd guamp-netd dropbear tailscaled; do if pidof "$svc" >/dev/null 2>&1; then emit "SERVICE_$svc" running; else emit "SERVICE_$svc" unavailable; fi; done
emit CONTAINERS_RUNNING "$(/data/adb/homeserver/bin/docker ps -q 2>/dev/null | wc -l | tr -d ' ')"
emit CONTAINERS_TOTAL "$(/data/adb/homeserver/bin/docker ps -aq 2>/dev/null | wc -l | tr -d ' ')"
emit VOLUMES_COUNT "$(/data/adb/homeserver/bin/docker volume ls -q 2>/dev/null | wc -l | tr -d ' ')"
dr=$(/data/adb/homeserver/bin/docker info --format '{{.DockerRootDir}}' 2>/dev/null); case "$dr" in /data/adb/homeserver/*) emit DOCKER_ROOT_PERSISTENT yes;; /data/*) emit DOCKER_ROOT_PERSISTENT data-partition;; *) emit DOCKER_ROOT_PERSISTENT unknown;; esac
ports=$(ss -H -lntu 2>/dev/null | sed -E 's/.*:([0-9]+)[[:space:]].*/\1/' | sort -nu | tr '\n' ','); emit LISTENER_PORTS "$ports"
for pair in dockerd:containerd dockerd:guamp-netd dockerd:dropbear dockerd:tailscaled guamp-netd:dropbear; do a=${pair%%:*}; b=${pair#*:}; pa=$(pidof "$a" 2>/dev/null); pa=${pa%% *}; pb=$(pidof "$b" 2>/dev/null); pb=${pb%% *}; if [ -n "$pa" ] && [ -n "$pb" ]; then na=$(readlink "/proc/$pa/ns/net" 2>/dev/null); nb=$(readlink "/proc/$pb/ns/net" 2>/dev/null); [ -n "$na" ] && [ "$na" = "$nb" ] && same=same || same=different; emit "NETNS_${a}_${b}" "$same"; else emit "NETNS_${a}_${b}" unknown; fi; done
for f in /dev/block/by-name/*; do [ -e "$f" ] || continue; name=${f##*/}; node=$(readlink -f "$f" 2>/dev/null); size=$(blockdev --getsize64 "$node" 2>/dev/null); if [ -z "$size" ] && [ -n "$node" ]; then sectors=$(cat "/sys/class/block/${node##*/}/size" 2>/dev/null); [ -n "$sectors" ] && size=$((sectors*512)); fi; [ -n "$node" ] || node=unavailable; [ -n "$size" ] || size=unavailable; printf 'PARTITION|%s|%s|%s\n' "$name" "${node##*/}" "$size"; done
slot=$(getprop ro.boot.slot_suffix); for part in "boot$slot" "dtbo$slot" "vbmeta$slot" "vbmeta_system$slot"; do f="/dev/block/by-name/$part"; if [ -e "$f" ]; then h=$(sha256sum "$f" 2>/dev/null | cut -d' ' -f1); printf 'PARTITION_HASH|%s|%s\n' "$part" "$h"; fi; done
emit INVENTORY_COMPLETE yes
'''


def _integer(value: str | None) -> int | None:
    return int(value) if value is not None and value.isdigit() else None


def parse_remote_output(raw: str, profile: dict[str, Any], transport_info: dict[str, Any]) -> dict[str, Any]:
    values: dict[str, str] = {}
    partitions: list[dict[str, Any]] = []
    partition_hashes: dict[str, str] = {}
    for line in raw.replace("\r", "").splitlines():
        if line.startswith("PARTITION|"):
            parts = line.split("|", 3)
            if len(parts) == 4 and re.fullmatch(r"[A-Za-z0-9_.-]+", parts[1]):
                partitions.append({"name": parts[1], "block_device": parts[2] if re.fullmatch(r"[A-Za-z0-9_.-]+", parts[2]) else "unavailable",
                                   "size_bytes": _integer(parts[3]),
                                   "status": "verified" if _integer(parts[3]) is not None else "unknown"})
            continue
        if line.startswith("PARTITION_HASH|"):
            parts = line.split("|", 2)
            if len(parts) == 3 and re.fullmatch(r"[A-Za-z0-9_.-]+", parts[1]) and re.fullmatch(r"[0-9a-f]{64}", parts[2]):
                partition_hashes[parts[1]] = parts[2]
            continue
        if "=" in line:
            key, value = line.split("=", 1)
            if re.fullmatch(r"[A-Za-z0-9_-]+", key):
                values[key] = value.strip()

    expected_family = profile["reported_device"]["firmware_build_family"]
    property_values = [values.get(k, "") for k in ("FINGERPRINT", "VENDOR_FINGERPRINT", "PRODUCT_FINGERPRINT", "ODM_FINGERPRINT", "SYSTEM_FINGERPRINT", "DISPLAY_ID", "BUILD_INCREMENTAL")]
    family_match = any(expected_family in value for value in property_values if value)
    fw_digest = digest_bytes("\n".join(property_values).encode()) if any(property_values) else None
    config: dict[str, bool | None] = {}
    required_configs = ("CONFIG_ANDROID_PARANOID_NETWORK", "CONFIG_MODULE_SIG_FORCE", "CONFIG_MODULE_SIG_ALL",
                        "CONFIG_SPECULATIVE_PAGE_FAULT", "CONFIG_CGROUPS", "CONFIG_NAMESPACES", "CONFIG_OVERLAY_FS",
                        "CONFIG_VETH", "CONFIG_BRIDGE", "CONFIG_BRIDGE_NETFILTER", "CONFIG_TUN", "CONFIG_SECCOMP")
    for key in required_configs:
        value = values.get("KCONFIG_" + key)
        config[key] = True if value in ("y", "m") else False if value == "not_set" or (value and value.startswith("n")) else None
    v1_options = values.get("CGROUP_V1_MOUNTS", "")
    v1 = {c for c in ("cpu", "cpuacct", "cpuset", "memory", "devices", "freezer", "blkio")
          if re.search(rf"(?:^|[,;\s]){re.escape(c)}(?:$|[,;\s])", v1_options)}
    v1_required = {"cpu", "cpuacct", "cpuset", "memory", "devices", "freezer", "blkio"}
    v1_enabled_values = {c: values.get("CGROUP_ENABLED_" + c) for c in sorted(v1_required)}
    v1_enabled = {c for c, state in v1_enabled_values.items() if state == "1"}
    v2 = set(values.get("CGROUP2_CONTROLLERS", "").split())
    docker_v2_effective = set(values.get("DOCKER_CGROUP2_EFFECTIVE", "").split())
    docker_v2_delegated = set(item.removeprefix("+") for item in values.get("DOCKER_CGROUP2_DELEGATED", "").split())
    need_v1 = {"cpu", "cpuacct", "cpuset", "memory", "devices", "freezer", "blkio"}
    cgroup2_mount = _integer(values.get("DOCKER_CGROUP2_MOUNT"))
    if (v1_options in ("", "unavailable") or any(state not in ("0", "1") for state in v1_enabled_values.values()) or
            values.get("CGROUP2_CONTROLLERS") in (None, "unavailable") or
            values.get("DOCKER_CGROUP2_EFFECTIVE") in (None, "", "unavailable") or
            values.get("DOCKER_CGROUP2_DELEGATED") in (None, "", "unavailable") or cgroup2_mount is None):
        cgroup_status = "unknown"
    elif need_v1 <= v1 and need_v1 <= v1_enabled and "pids" in v2 and "pids" in docker_v2_effective and "pids" in docker_v2_delegated and cgroup2_mount > 0:
        cgroup_status = "verified"
    else:
        cgroup_status = "incompatible"
    cgroup_summary = {
        "verified": "observed enabled required cgroup v1 controllers and cgroup v2 pids available and delegated at dockerd's effective cgroup path",
        "incompatible": "observed cgroup hierarchy or enabled controllers are missing one or more requirements",
        "unknown": "required controller, dockerd process path, or delegation evidence is unavailable or incomplete",
    }[cgroup_status]
    binaries: dict[str, dict[str, Any]] = {}
    for name in ("docker", "dockerd", "containerd", "shim", "runc", "netd", "bash", "dropbear"):
        digest, mode = values.get(f"BIN_{name}_SHA256"), values.get(f"BIN_{name}_MODE")
        binaries[name] = {"sha256": digest if re.fullmatch(r"[0-9a-f]{64}", digest or "") else None,
                          "mode": int(mode, 8) if mode and re.fullmatch(r"[0-7]{3,4}", mode) else None,
                          "status": "verified" if digest and re.fullmatch(r"[0-9a-f]{64}", digest) else "unavailable"}
    services = {name: values.get("SERVICE_" + name, "unavailable") for name in ("dockerd", "containerd", "guamp-netd", "dropbear", "tailscaled")}
    inventory = {
        "schema_version": INVENTORY_SCHEMA, "kind": "guampy-device-inventory",
        "collected_utc": datetime.now(timezone.utc).isoformat(), "read_only": True,
        "transport": transport_info,
        "device": {"model": values.get("MODEL") or "unknown", "codename": values.get("CODENAME") or "unknown",
                   "android_release": values.get("ANDROID_RELEASE") or "unknown", "architecture": values.get("ABI") or "unknown",
                   "kernel_release": values.get("KERNEL") or "unknown"},
        "firmware": {"fingerprint_sha256": fw_digest, "raw_fingerprint_redacted": True,
                     "profile_family_match_status": "unknown" if values.get("MAGISK_BUILD_IDENTITY_PROP_OVERRIDE") == "yes" else "verified" if family_match else "incompatible" if property_values and any(property_values) else "unknown",
                     "magisk_identity_override_present": values.get("MAGISK_BUILD_IDENTITY_PROP_OVERRIDE") or "unknown",
                     "property_values_collected": sum(bool(x) for x in property_values)},
        "boot": {"active_slot": values.get("SLOT") or "unknown", "bootloader_locked": values.get("BOOT_LOCKED") if values.get("BOOT_LOCKED") in ("0", "1") else "unknown",
                 "verified_boot_state": values.get("VERIFIED_BOOT") or "unknown", "vbmeta_device_state": values.get("VBMETA_STATE") or "unknown",
                 "dynamic_partitions": values.get("DYNAMIC_PARTITIONS") or "unknown", "partitions": sorted(partitions, key=lambda p:p["name"]),
                 "partition_hashes": partition_hashes,
                 "partition_map_status": "verified" if partitions else "unknown"},
        "security": {"selinux": values.get("SELINUX") or "unknown",
                     "module_signature_enforcement": "verified" if values.get("MODULE_SIG_ENFORCE") == "Y" else "incompatible" if values.get("MODULE_SIG_ENFORCE") == "N" else "unknown"},
        "kernel": {"config": config, "module_signature_enforcement": "verified" if values.get("MODULE_SIG_ENFORCE") == "Y" else "incompatible" if values.get("MODULE_SIG_ENFORCE") == "N" else "unknown",
                   "module_signer_relationship": "unknown", "modules": {"installed_count": _integer(values.get("MODULE_FILES")),
                   "loaded_count": _integer(values.get("MODULES_LOADED")), "modinfo_available": values.get("MODINFO_AVAILABLE") == "yes",
                   "vermagic_match_count": _integer(values.get("MODULE_VERMAGIC_MATCH")), "signer_metadata_count": _integer(values.get("MODULE_SIGNER_PRESENT")),
                   "signature_hash_count": _integer(values.get("MODULE_SIG_HASH_PRESENT")), "signature_key_id_count": _integer(values.get("MODULE_SIG_KEY_PRESENT"))}},
        "magisk": {"version": values.get("MAGISK_VERSION") or "unknown", "post_fs_data_hook": values.get("MAGISK_POST_FS_DATA") or "unknown",
                   "service_hook": values.get("MAGISK_SERVICE_D") or "unknown",
                   "build_identity_system_prop_override": values.get("MAGISK_BUILD_IDENTITY_PROP_OVERRIDE") or "unknown"},
        "cgroups": {"status": cgroup_status, "v1_controllers": sorted(v1), "v1_enabled_controllers": sorted(v1_enabled), "v2_controllers": sorted(v2),
                    "dockerd_effective_v2_controllers": sorted(docker_v2_effective),
                    "dockerd_delegated_v2_controllers": sorted(docker_v2_delegated),
                    "docker_cgroup2_mount_count": cgroup2_mount, "summary": cgroup_summary},
        "runtime": {"versions": {"docker_cli": values.get("DOCKER_CLI_VERSION") or "unknown", "docker_server": values.get("DOCKER_SERVER_VERSION") or "unknown",
                    "docker_compose": values.get("DOCKER_COMPOSE_VERSION") or "unknown", "containerd": values.get("CONTAINERD_VERSION") or "unknown",
                    "runc": values.get("RUNC_VERSION") or "unknown", "bash": values.get("BASH_VERSION") or "unknown", "dropbear": values.get("DROPBEAR_VERSION") or "unknown"},
                    "binaries": binaries, "services": services, "containers_running": _integer(values.get("CONTAINERS_RUNNING")),
                    "containers_total": _integer(values.get("CONTAINERS_TOTAL")), "volume_count": _integer(values.get("VOLUMES_COUNT")),
                    "docker_root_persistent": values.get("DOCKER_ROOT_PERSISTENT") == "yes",
                    "listener_ports": sorted({int(x) for x in values.get("LISTENER_PORTS", "").split(",") if x.isdigit()}),
                    "namespace_relations": {key.removeprefix("NETNS_").lower(): value for key,value in values.items() if key.startswith("NETNS_")}},
        "privacy": {"serial_collected": False, "addresses_collected": False, "credential_or_key_contents_collected": False,
                    "fingerprint_raw_value_in_output": False},
    }
    inventory["device"]["target_confirmation"] = "verified" if inventory["device"]["codename"] == profile["reported_device"]["codename"] and inventory["device"]["model"] != "unknown" else "incompatible"
    inventory["compatibility"] = profile_compatibility(inventory, profile)
    return inventory


def collect_inventory(transport: Transport, profile: dict[str, Any]) -> dict[str, Any]:
    raw = transport.read(REMOTE_INVENTORY)
    if "INVENTORY_COMPLETE=yes" not in raw.splitlines():
        raise ValueError("device inventory response is partial; completion marker missing")
    return parse_remote_output(raw, profile,
                               {"kind": transport.kind, "host_key_verification": "strict" if transport.kind == "ssh" else "not_applicable"})
