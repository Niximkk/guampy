# Reproducibility status and remaining gaps

The currently installed implementation is the functional reference. The
inventory in `IMPLEMENTATION-INVENTORY.md` records which facts were observed,
which examples are reconstructed, and what remains unknown. Work on build and
staging automation can proceed without pending external tailnet tests.

## Build gaps

1. The installed `guamp-netd` binary records Go 1.26.4, ARM64/Linux, CGO off,
   trimpath, and a modified source tree at the public HEAD. Its exact final
   source diff and command were not preserved; bit identity with a clean build
   is not claimed.
2. Moby, containerd, and runc now have a pinned build script and were built
   twice from the pinned patched trees. Each new build repeats the same hash;
   `dockerd` also matches the installed device hash exactly. Containerd and
   shim match recorded Go/source/tags/version/resolver metadata but not device
   hashes. Runc matches the recovered functional patch but not the device hash.
   Exact remaining link/environment differences are unknown. Docker CLI and
   Compose source commits are now pinned; their official aarch64 release
   archives/assets hash-match the installed binaries. Fetch scripts reproduce
   the device artifacts without a source-build claim.
3. The kernel source/config/patch and main compile command were recovered.
   The first clean build omitted three Git-ignored nested techpack repositories
   and is not a valid functional comparison: read-only `/proc/modules` shows
   `cci_intf` loaded, and its required camera symbols came from the camera
   techpack. Their exact source commits and fetch/symlink automation are now
   recorded. A complete clean build reproduces the v5 `Module.symvers` hash
   and exact `System.map` symbol-name set. Its `vmlinux`/`Image` hash differs.
   ELF evidence shows equal `.text` lengths, a 256-byte `.rodata` length
   delta, equal overall `size`, and a one-byte `kernel_config_data` size delta.
   The embedded build timestamp, generated module signer certificate, and
   local DWARF source paths differ. The exact byte contribution to `.rodata`
   is not fully attributed, but export CRCs and the symbol-name set match; no
   functional source delta is evidenced. Exact host GCC/binutils package
   versions and the aggregate Android vendor manifest were not retained. The
   Clang r383902b archive digest is recorded, but its original acquisition URL
   is unknown; a clean host must supply the trusted archive and verify it.
4. Motorola/audio/WLAN module source revisions and observed build order are
   pinned, and a matching-key signer successfully signed all 51 recovered
   unsigned module artifacts against the newly generated kernel key. Clean
   compilation and sha512 signing of all 51 modules now pass. A fresh
   Magisk overlay and local boot repack pass extraction checks. Testing the
   fresh modules on-device requires installing and booting the matching kernel;
   host-side build workflows do not do this. OEM trust certificates and
   compatible firmware must be privately supplied.
5. The official Zig 0.13.0 Linux x86_64 archive is now pinned by the SHA-256
   published in Zig's release index and fetched by `scripts/guampy bootstrap`.
   The original local archive digest was not preserved, so historical
   byte-identity remains unknown. Magisk ONDK r29.3 is downloaded by the
   pinned Magisk `build.py ndk` flow, but its historical checksum is not
   available; do not call that package checksum-verified.
6. The exact Magisk source revision and patch are recovered, and native ARM64
   targets compiled in a clean source clone using local ONDK r29.3. Its
   package checksum was not retained. The installed `overlay.d` layout and
   Magisk per-file mounts are now recovered; local overlay construction and
   extraction checks pass. The v5 boot repack matches byte-for-byte. Compatible
   firmware/DTBO/vbmeta relationships remain private operator inputs.
7. Portainer and Pi-hole/Tailscale examples are generic templates because the
   original Compose files were not recovered. Snowflake's example is derived
   from live container inspection, not an archived Compose file. The original
   Portainer image tag is unknown.
8. Redistribution terms still need component-by-component review before
   adding upstream source archives or binaries.

## Validation gaps

- Startup before first Android unlock was not established; the user unlocked
  the device to make ADB available during the cold-boot observation.
- Access from an independent tailnet peer, actual exit-node Internet traffic,
  and subnet forwarding on the destination WLAN remain pending.
- These pending network tests do not block clean build verification of the
  recorded source and tooling.

## Claims

No bit-for-bit reproducibility claim is made. Report source/pin verification,
build success, functional checks, and output hash comparisons separately.
Existing device backups and runtime state must remain private and outside the
public repository.
