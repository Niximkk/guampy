# Reproducibility records

Begin with the root `BUILDING.md` and `scripts/guampy preflight`. It is the
canonical command order; this directory records evidence and remaining
uncertainty rather than duplicating component instructions. The machine-
readable device profile is `devices/motorola/guamp/profile.json`.

- `IMPLEMENTATION-INVENTORY.md` maps installed binaries/configuration to
  repository sources and distinguishes direct evidence from reconstructed
  examples and unknown historical details.
- `MATRIX.md` separates recovery, automation, clean builds, prior device
  validation, and remaining blockers by component.
- `../UPSTREAM.md` and `../../manifests/versions.tsv`: immutable source revisions and observed toolchain versions.
- `CHECKSUMS.sha256`: checksums of toolchain/source archives observed in the original workspace. The archives themselves are not redistributed.
- `REPOSITORY-ARTIFACTS.sha256`: checksums of selected tracked config and patch files.
- `BLOCKERS.md`: dependencies and steps that prevent an end-to-end clean-room claim.

`../../scripts/build-guamp-netd.sh` builds the ARM64 daemon with the observed
Go 1.26.4 toolchain and embeds VCS metadata. Runtime binaries can be assembled
into a local tree with `../../scripts/stage-android-runtime.sh`; it requires
explicit reviewed configuration and binary paths. Staging does not transfer or
install anything on a device. The active containerd configuration is now
represented by `../../networking/guamp-netd/deploy/lab/containerd.toml.example`.

Checksums prove byte identity only when the same named archive is obtained. They do not prove the archive came from an official URL; verify signatures where the upstream provides them. The Dropbear script verifies upstream signatures for its archive and checksum file.
