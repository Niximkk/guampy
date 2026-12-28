# Building

## Network daemon

Install Go 1.22 or newer on Linux, then run the root README commands. `guamp-netd` is pure Go, and the ARM64 release build uses `CGO_ENABLED=0`, `GOOS=linux`, and `GOARCH=arm64`. Unit tests run on the host; runtime network namespace behavior still needs device validation.

## Runtime patches

Fetch each upstream source at the exact commit in [UPSTREAM.md](UPSTREAM.md). Apply only the matching patch, and stop if `git apply --check` fails:

```sh
./scripts/apply-runtime-patches.sh /path/to/moby /path/to/containerd /path/to/runc
```

The script applies the patches in sequence after checking each. Build each component using its upstream instructions and pinned Go dependencies. This repository does not include built Docker/containerd/runc binaries or full upstream source trees.

## Kernel

1. Obtain the Motorola kernel source at the recorded commit and required device/vendor source permitted for your use.
2. Apply `kernel/patches/0001-nfs-readpage-callback-type.patch` and verify it with `git apply --check`.
3. Start from `kernel/configs/guamp-arm64.config`, then configure signing inputs locally. The checked-in config intentionally leaves `CONFIG_SYSTEM_TRUSTED_KEYS` empty so it does not reference a developer-machine certificate path. Module signatures and vendor compatibility need device-specific handling.
4. Build with the Motorola kernel build instructions and the matching Android Clang/NDK tools. Preserve the toolchain checksum records in [UPSTREAM.md](UPSTREAM.md).
5. Inspect the resulting kernel/modules and verify ABI compatibility before any device installation.

No flash or installation procedure is automated by this repository. The build configuration is a captured working configuration, not proof that another device or toolchain will reproduce the same image byte-for-byte. Vendor modules and some vendor source are not included.

## Dropbear

Set `GUAMP_ANDROID_NDK` to an installed NDK r21e path. Download the official Dropbear 2026.95 release archive and signature files into `networking/guamp-netd/deploy/ssh/source/`, verify the signed upstream checksums, then run the documented builder. Build artifacts go under that component's own `build/` and `bin/` directories, which are ignored. These directories are created only when building.

## Reproducibility limits

The kernel toolchain, Android vendor tree, proprietary/vendor firmware, exact signing environment, and deployed container images are not reproduced here. The commits and checksums document the inputs identified during the original work. Offline builds are possible after obtaining and verifying all upstream source and toolchains.
