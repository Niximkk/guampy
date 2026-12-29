# Reproducibility matrix

This matrix separates recovered inputs and build checks from live-device
validation. “Functional validation” refers only to the installed reference
implementation and the previously authorized observation; this stage did not
write to the device, reboot, or flash it.

| Component | Recovered | Automated | Clean build | Functional validation | Remaining blocker |
|---|---|---|---|---|---|
| `guamp-netd` | Active configuration and persistent scripts recovered read-only; source and namespace/publication behavior are represented in the repository. | Build, staging, config templates, and Magisk service integration are scripted. | Previously compiled in stage one; no rebuild was needed in this stage. | On 2026-12-29, changing the WLAN IPv4 address through Android Settings without manually restarting services was validated on hardware: ICMP 4/4, TCP ports 53/8022/8080/9000 reachable, Portainer HTTP 200, Pi-hole Web HTTP 302 then 200, and Pi-hole DNS resolved A and AAAA records. This validates WLAN address reconciliation for these tested services only. | SSH authentication, removal of old listeners, DNS transport over IPv6, external tailnet peer access, exit-node traffic, and subnet routing remain unvalidated. |
| Moby / Docker Engine | Pinned trees, all functional Moby deltas, Go resolver patch, build tags and device metadata recorded. | Patch, toolchain, component build and staging scripts. | Two clean builds repeat; `dockerd` hash exactly matches the installed binary. | The installed runtime was exercised in prior device validation. | Containerd, shim and runc output hashes differ from device hashes; metadata and sources match, with no additional functional source delta found. Exact build/link provenance remains unknown. |
| Docker CLI / Compose | Exact release/source revisions and official ARM64 assets recovered. | Fetch scripts verify official asset SHA-256 and refuse overwrites. | Release artifacts fetched and hash-matched to device and, for Compose, backup. | Installed CLIs were inspected read-only. | Source builds are not claimed. |
| Kernel source/config/toolchain | Motorola kernel commit, NFS patch, final config, Clang r383902b, NDK r21e, three required techpack commits and observed flags recovered. | Pinned acquisition, techpack preparation, config sanitization, `Image`/DTB/module build. | Complete clean build passed. `Module.symvers` hash matches v5 exactly; `System.map` symbol names and `.text` length match. | Fresh kernel was not installed. The functional device’s existing kernel and loaded `cci_intf` were observed previously. | `Image` hash differs. Build timestamp, signer certificate, source paths and one-byte `kernel_config_data` delta differ; `.rodata` is 256 bytes shorter. Exact `.rodata` accounting is pending, with no functional source delta evidenced. Host GCC/binutils package versions are unknown. |
| Motorola / Qualcomm modules | Exact source commits and recovered build order/dependencies recorded. Vendor symlink/include setup and WLAN Python/path requirements recovered from Kbuild sources and `.cmd` evidence. | 21 Motorola, 29 audio and one WLAN build; signing with the fresh matching key; SHA-512/vermagic verification. | All 51 compiled; all 51 signed. Fresh Magisk overlay extraction verified each module byte-for-byte. | The pre-existing installed `cci_intf` was observed. Fresh modules were not loaded. | Loading requires installing/booting the fresh kernel; matching firmware/OEM trust inputs remain operator-supplied. |
| Magisk | v30.6 source, three functional changes and installed overlay layout recovered. | Recursive source fetch, patch application, native build, overlay and local repack scripts. | Native targets compiled; clean-built `magiskboot` built the 51-module overlay and verified extraction. | Existing Magisk recovery was observed after the prior authorized reboot. Device was unlocked for ADB; pre-unlock startup is unproven. | ONDK archive checksum was not retained. Device boot-installation validation was intentionally not repeated. |
| Boot image | Repack process, base image and DTB handling recovered from private local evidence. | Local repack checks extracted kernel, ramdisk and DTB against inputs. | Fresh kernel plus signed-module overlay repacked locally and passed extraction checks. | No fresh boot image was flashed or booted. | Firmware, VINTF, DTBO/vbmeta compatibility and install/rollback require private operator inputs and a separately authorized device operation. |
| Runtime configuration / startup | Containerd config, dockerd arguments, namespace/cgroup setup, Dropbear and persistent supervisors were extracted read-only and sanitized. | Public generic templates and install/stage/recovery instructions cover the observed paths. | Configs and scripts were compared to device copies after line-ending normalization. | Container, service and volume recovery after reboot and SELinux Enforcing were observed earlier. | Startup before first unlock was not established. Private credentials, tailnet state and firmware remain excluded. |
| Tailnet external behavior | Dynamic route configuration and optional integration are represented. | Reconciliation and publication are scripted; tailnet-specific secrets are operator inputs. | Not an artifact-build gate. | Peer access, real exit-node forwarding and subnet routing on the intended destination WLAN were not validated. | Requires external peer tests and the target WLAN; do not claim these functions validated. |

## Toolchain and provenance gaps

- ONDK r29.3 archive checksum was not preserved.
- Zig 0.13.0 archive checksum for the runc wrapper was not preserved.
- Exact host GCC/binutils package versions and the aggregate Android vendor
  manifest were not preserved.
- Proprietary-compatible firmware, private signing inputs and operator-specific
  trust certificates cannot be included in the public repository.
- The remaining kernel output deltas above are recorded, not treated as proof
  of a functional mismatch.

See `IMPLEMENTATION-INVENTORY.md`, `SOURCE-DIFF-AUDIT.md`,
`RUNTIME-BINARY-AUDIT.md`, and `BLOCKERS.md` for evidence and detail.
