# Reproducibility status and remaining boundaries

The 2026-12-31 clean-room host run completed the documented artifact pipeline.
See [`MATRIX.md`](MATRIX.md) for per-component results and
[`HOST-VALIDATION.json`](HOST-VALIDATION.json) for tool versions and hashes.
This section lists what remains unknown or requires device-specific human work;
it does not retract the host build results.

## Provenance still unknown

- The historical Clang archive URL was not captured. Its local archive hash is
  retained as evidence; the official AOSP Gitiles archive at an immutable
  source commit is now checksum-verified and was clean-built successfully.
  Its extracted tree differs from the historical tree only in remote-build
  metadata.
- The historical Magisk ONDK download event was not retained. The official
  r29.3 Linux release digest is now verified during bootstrap, and the clean
  native build passed with the extracted version marker.
- The historical Go `GOROOT_BOOTSTRAP` version was not recorded. The workflow
  now pins and verifies stock Go 1.22.11, then builds the patched runtime
  toolchain with it. Go 1.26.4 is separately pinned for `guamp-netd`.
- Original host GCC/binutils package versions and an aggregate Android vendor
  repo manifest were not found. The exact package versions used by the clean
  Ubuntu 22.04.5 WSL2 build are in `HOST-VALIDATION.json`; source repositories
  are independently pinned.

## Device-specific inputs and unverified operations

- The local boot repack used a private device-matched Magisk-patched base boot
  image and extracted its firmware-matched VINTF matrix. A third-party install
  must supply matching private inputs; they are intentionally absent from Git
  and the public manifest.
- No fresh kernel, module, overlay, runtime, or boot image was transferred,
  installed, or booted. Module loading on the target firmware is not tested by
  host-side signature verification. If compatible firmware contains modules
  signed by a key other than this build's key, the operator must provide the
  matching public OEM trust certificate through the supported build input;
  never disable forced module-signature verification.
- The historical installation/recovery notes describe evidence and known
  boundaries, not a generic verified flash or rollback procedure. Partition,
  slot, DTBO/vbmeta, bootloader, and recovery actions remain manual and
  firmware-specific. No build or validation script performs them.
- Startup before Android's first unlock is unproven. The reference-device
  reboot observation required a manual unlock for ADB.
- Independent tailnet peer DNS, actual exit-node forwarding, and subnet routing
  on the destination WLAN remain unvalidated; prior external SSH access was
  operator reported.

## Reproducibility claims

The clean-room run used fresh pinned source trees, newly acquired and verified
toolchains, fresh output directories, and a new local module-signing key. It
did not reuse prior compiled output, generated source trees, caches, or signing
keys from the original workspace. The one private boot image was used only as
an explicit firmware input for host-side repacking.

Functional host builds and artifact checks passed for the listed components.
No cross-host byte-identity claim is made. The kernel `Image` includes generated
timestamp/signer/DWARF differences; its `Module.symvers` hash matches the
recorded reference. The clean `dockerd` hash in this run includes a different
explicit build-time metadata value. These output hash differences do not by
themselves demonstrate a functional incompatibility.
