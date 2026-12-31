# Reproducing Guampy

## Start here

Use the host-side entry point from a Linux checkout (native Linux or WSL2):

```sh
./scripts/guampy help
./scripts/guampy preflight
./scripts/guampy bootstrap --dir "$HOME/.cache/guampy/toolchains" --download
./scripts/guampy doctor --json
```

`bootstrap` downloads and verifies checksum-pinned Go, Android NDK, and Zig
archives only when `--download` is supplied. It extracts only the verified Zig
archive; Go and NDK archives are left intact for explicit build inputs. It
does not compile code, access ADB, or change the device. `doctor` does not invoke ADB unless an
explicit `--adb PATH` is supplied. The unified commands delegate to existing
scripts. The canonical host dependency list is
[`manifests/host-dependencies.tsv`](manifests/host-dependencies.tsv), and the
machine-readable Moto G9 Play profile is
[`devices/motorola/guamp/profile.json`](devices/motorola/guamp/profile.json).
`preflight --json` reports commands and known blockers. Host package versions
not captured by the original build evidence remain distro prerequisites, not
claimed historical pins.

This guide separates recovered build steps from the historical details that
remain unproven. Every build and staging script writes on the host only. None
uses ADB, installs services, changes SELinux, reboots, or flashes a device.

## Host tools

The observed host was Linux; native Linux and WSL2 are the supported host
classes. The build needs Git, Bash, GNU make, GCC/G++,
Python 3, OpenSSL, `pkg-config`, `modinfo`, `depmod`, `file`, `readelf`, and
standard archive/hash tools. The original host distribution and exact GCC and
binutils package versions were not recorded. That host package set remains a
reproducibility variable.

`manifests/host-dependencies.tsv` is the concise dependency manifest. The
`scripts/guampy preflight [--json]` command checks the host and available
commands. `scripts/guampy bootstrap --dir PATH --download` fetches and verifies
Go 1.22.11, Go 1.26.4, Android NDK r21e, and Zig 0.13.0; without `--download`, it
checks a cache without network access. Extract the verified Go and NDK archives
into a fresh local toolchain directory before using their binaries:

```sh
CACHE="$HOME/.cache/guampy/toolchains"
TOOLS="$PWD/build/toolchains"
mkdir -p "$TOOLS/go1.22.11" "$TOOLS/go1.26.4" "$TOOLS/ndk"
tar -xzf "$CACHE/go1.22.11.linux-amd64.tar.gz" --strip-components=1 -C "$TOOLS/go1.22.11"
tar -xzf "$CACHE/go1.26.4.linux-amd64.tar.gz" --strip-components=1 -C "$TOOLS/go1.26.4"
unzip -q "$CACHE/android-ndk-r21e-linux-x86_64.zip" -d "$TOOLS/ndk"
"$CACHE/zig-0.13.0/zig" version
```

The Go and NDK archive hashes are checked by bootstrap before the files are
placed in the cache. Do not reuse an existing extraction directory.

The Clang archive checksum is known but
its original acquisition URL was not captured. Zig 0.13.0 is fetched from
`ziglang.org` and checked against the official
[Zig release index](https://ziglang.org/download/index.json) SHA-256 recorded
in `manifests/versions.tsv`. This verifies the official release archive, but
does not prove it matches the original workspace archive byte-for-byte. The
ONDK r29.3 historical archive checksum remains unavailable.

## Build order

For a complete host-side build, use this dependency order:

1. Fetch pinned sources and run `scripts/verify-pins.sh` to check revisions and
   apply the kernel/runtime patches.
2. Build the patched Go 1.22.11 runtime toolchain. Build `guamp-netd` with Go
   1.26.4. Fetch the Docker CLI and Compose release artifacts.
3. Build the kernel, then the Motorola, Qualcomm audio, and Qualcomm WLAN
   modules against that output, in that order. Sign the 51 modules afterward.
4. Build Moby/containerd/runc with their required toolchains. Build Dropbear
   from its signed release inputs and optionally build the native Bash SSH
   shell with its signed GNU patches.
5. Build the pinned Magisk native tools if a clean `magiskboot` is needed;
   assemble the overlay from the signed modules and firmware-matched VINTF
   matrix, then repack a local boot image.
6. Stage the runtime binaries, reviewed config files, Dropbear tools, and
   service scripts into a new host-side directory.

The sections below give each step's inputs, environment variables, and
outputs. Installation, bootloader operations, and recovery remain manual and
device-specific.

## Pinned source acquisition

`scripts/fetch-pinned-sources.sh` creates a new source directory and checks
out exact commits for the Motorola kernel, Moby, containerd, runc, Magisk,
libseccomp, Motorola modules, and four Qualcomm source roots. It also creates
the Android directory layout the vendor module scripts expect. The original
worktree had independent Git roots, not an aggregate Android repo manifest.

```sh
GUAMP_SOURCE_DIR="$PWD/build/pinned-sources" ./scripts/fetch-pinned-sources.sh
GUAMP_KERNEL_SRC="$PWD/build/pinned-sources/sources/kernel" \
GUAMP_MOBY_SRC="$PWD/build/pinned-sources/sources/moby" \
GUAMP_CONTAINERD_SRC="$PWD/build/pinned-sources/sources/containerd" \
GUAMP_RUNC_SRC="$PWD/build/pinned-sources/sources/runc" \
./scripts/verify-pins.sh
```

Use a new disposable destination for each build. `verify-pins.sh` applies the
kernel and runtime patches to those source trees. Source archives and build
outputs are not checked into Guampy.

`scripts/guampy build COMPONENT` delegates to existing component scripts and
does not fill in missing `GUAMP_*` inputs. Follow the order below and use the
explicit environment variables shown for each build.

## Go runtime toolchains

The original runtime used Go 1.22.11. A local toolchain comparison recovered
one functional Go source change: `net` reads the Android resolver at
`/data/adb/homeserver/config/resolv.conf`. Apply it through the included
patch and build helper:

```sh
GUAMP_GO_ARCHIVE=/downloads/go1.22.11.linux-amd64.tar.gz \
GUAMP_GO_WORK="$PWD/build/go-runtime" \
GOROOT_BOOTSTRAP="$(go env GOROOT)" \
./scripts/build-runtime-go-toolchain.sh
```

The helper checks the official archive SHA-256 from `manifests/versions.tsv`,
applies the patch, and builds a separate local toolchain. The Moby,
containerd, and shim artifacts from the device contain this resolver path.
Runc does not contain it because its linked code does not use that resolver;
its recovered build used stock Go 1.22.11.

For `guamp-netd`, install Go 1.26.4 and verify its archive checksum from the
manifest, then build the ARM64 binary:

```sh
GUAMP_NETD_GO=/opt/go1.26.4/bin/go ./scripts/build-guamp-netd.sh
```

The installed netd binary records `vcs.modified=true`; the complete historical
source diff and build command have not yet been recovered. A clean build is a
source validation, not proof of byte equality with that installed binary.

## Kernel build

The kernel source is Motorola `kernel-msm` commit
`e033be89f350fffc8e3d8fe1f18030c97cbf46a0` (Linux 4.19.157). The device's
read-only `/proc/config.gz` confirms `CONFIG_SPECULATIVE_PAGE_FAULT=y`,
`CONFIG_ANDROID_PARANOID_NETWORK=y`, `CONFIG_MODULE_SIG_FORCE=y`,
`CONFIG_MODULE_SIG_ALL=y`, and SHA-512 signatures. The full config is
`kernel/configs/guamp-arm64.config`; the NFS callback fix is applied by
`scripts/prepare-kernel-source.sh`. Camera, display, and video techpacks are
separate required Motorola repositories pinned in `manifests/versions.tsv`.
The preparation script clones their pinned revisions under the upstream kernel's ignored
`techpack/{camera,display,video}` paths. Do not omit them: their Bengal
Makefiles provide exports consumed by the loaded `cci_intf` vendor module and
some build-time CONFIG variables are not present in `.config`.

The observed cross toolchain is Android Clang 11.0.2 (`clang-r383902b`, LLVM
revision `b397f81060ce6d701042b782172ed13bee898b79`) and Android NDK r21e
21.4.7075529. Their archive SHA-256 values are in `manifests/versions.tsv`.
Kbuild used `ARCH=arm64 LLVM=1 CC=clang`, host GCC/G++, ARM64 and compat cross
prefixes, the NDK `aarch64-linux-android-ld`, Python 3, and `LOCALVERSION=+`.
Exact host GCC/binutils versions remain unknown.

```sh
GUAMP_KERNEL_SRC=/src/kernel \
GUAMP_TECHPACK_CAMERA=/src/techpack-camera \
GUAMP_TECHPACK_DISPLAY=/src/techpack-display \
GUAMP_TECHPACK_VIDEO=/src/techpack-video \
GUAMP_CLANG_BIN=/opt/clang-r383902b/bin \
GUAMP_NDK_BIN=/opt/android-ndk-r21e/toolchains/llvm/prebuilt/linux-x86_64/bin \
GUAMP_SYSTEM_TRUSTED_KEYS=/private/path/to/compatible-oem-module-signers.pem \
GUAMP_BUILD_DIR="$PWD/build/kernel" \
./scripts/build-kernel.sh
```

When using `fetch-pinned-sources.sh`, the techpack paths are discovered as
sibling directories, cloned into the kernel tree, and those three overrides can be omitted. The OEM
certificate bundle is a public trust input, not a signing key. It must
come from the matching firmware/vendor source and is not included here. It is
needed if the new kernel must load OEM-signed modules. The build script refuses
to reuse an output directory, preserving any existing private signing key.
Kbuild generates a new module signing key in the output tree. The kernel and
its modules must use that matching key.

## Vendor modules and signatures

The recovered module scripts build 21 Motorola, 29 Qualcomm audio, and one
Qualcomm WLAN module. The Motorola build passes each module's `Module.symvers`
to the later module builds in the observed sequence. Audio and WLAN use their
separate pinned source roots, with WLAN fw-api/common include roots. Run them
against the same kernel output, in this order:

```sh
export GUAMP_KERNEL_SRC=/src/kernel
export GUAMP_KERNEL_BUILD_DIR=/build/kernel
export GUAMP_ANDROID_TOP=/build/pinned-sources/android-tree
export GUAMP_CLANG_BIN=/opt/clang-r383902b/bin
export GUAMP_NDK_BIN=/opt/android-ndk-r21e/toolchains/llvm/prebuilt/linux-x86_64/bin
./scripts/build-motorola-modules.sh
./scripts/build-audio-modules.sh
./scripts/build-wlan-module.sh
```

The clean checkout creates `android-tree/kernel/msm-4.19` for the vendor
Makefiles' expected layout. A recovered legacy Motorola Kbuild also includes
`drivers/base/base.h`; the shared build environment supplies the pinned kernel
tree's `drivers/base` include directory explicitly so this works even when the
kernel source is a symlink that GNU `find` does not traverse.

Qualcomm audio's upstream tree has three relative links to kernel-internal
headers. They are valid only in the original monolithic Android checkout. The
audio build script temporarily points them at the pinned kernel checkout and
restores the exact original link text on exit. This is recovered from that
tree's `Makefile.am`; the build does not keep those path changes in the source.
The Qualcomm WLAN Kbuild invokes `python` for Android-tree path resolution.
On hosts that only provide `python3`, its build script creates a temporary
`python` shim and removes it on exit. qcacld's `wlan.o` link command can exceed
the shell's per-argument limit with long checkout paths; the script builds
through a temporary short `/tmp` alias for the Android source top and removes
the alias on exit.

Use disposable source checkouts: Kbuild leaves generated files in vendor
directories, and the audio script temporarily writes an untracked `Kbuild`
file. Sign the final `.ko` files after any copy or strip operation:

```sh
GUAMP_KERNEL_SRC=/src/kernel \
GUAMP_KERNEL_BUILD_DIR=/build/kernel \
GUAMP_UNSIGNED_MODULE_DIR=/build/kernel/vendor-modules-unsigned \
GUAMP_SIGNED_MODULE_DIR=/build/kernel/vendor-modules-signed \
./scripts/sign-kernel-modules.sh
```

The signer checks `vermagic` and SHA-512 signature metadata. Keep the private
key under the protected build directory. If it is lost, generate a new kernel
and matching module set; never publish the key. Clean public-script builds
compiled and signed all 51 modules with release `4.19.157-perf+`. Loading this
fresh set on a device has not been tested; the device was not modified during
reproducibility work.

## Magisk ramdisk module overlay

The installed files are not a normal `/data/adb/modules` module. The recovered
v5 boot ramdisk contains Magisk `overlay.d/vendor/lib/modules/*.ko` plus the
firmware-matched `overlay.d/system/etc/vintf/compatibility_matrix.4.xml`.
Magisk mounts those files over `/vendor/lib/modules`; its Guamp patch preserves
their mounts and restores the required SELinux file contexts. Build the
ramdisk payload from signed modules and the operator-supplied matching matrix:

```sh
GUAMP_MAGISKBOOT=/path/to/magiskboot \
GUAMP_BASE_BOOT=/private/compatible-magisk-patched-boot.img \
GUAMP_SIGNED_MODULE_DIR=/build/kernel/vendor-modules-signed \
GUAMP_VINTF_MATRIX=/private/firmware/compatibility_matrix.4.xml \
GUAMP_RAMDISK_OUT="$PWD/build/ramdisk.cpio" \
./scripts/build-magisk-ramdisk-overlay.sh
```

Then pass that ramdisk to `scripts/repack-guamp-boot.sh` with the matching
kernel Image and DTB. Both scripts validate inputs and output locally. They do
not install, flash, or reboot a device. The VINTF matrix and base boot image
are firmware-specific private inputs.

## Runtime binaries

Apply runtime patches to new pinned trees using:

```sh
./scripts/apply-runtime-patches.sh /src/moby /src/containerd /src/runc
```

Build with the patched Go for Moby/containerd/shim and stock Go 1.22.11 for
runc:

```sh
GUAMP_MOBY_SRC=/src/moby \
GUAMP_CONTAINERD_SRC=/src/containerd \
GUAMP_RUNC_SRC=/src/runc \
GUAMP_LIBSECCOMP_PREFIX=/opt/libseccomp-arm64 \
GUAMP_ZIG="$HOME/.cache/guampy/toolchains/zig-0.13.0/zig" \
GUAMP_RUNC_CC="$PWD/scripts/zig-aarch64-linux-musl-cc" \
GUAMP_RUNTIME_GO=/build/go-runtime/bin/go \
GUAMP_RUNC_GO=/opt/go1.22.11/bin/go \
GUAMP_RUNTIME_OUT="$PWD/build/runtime" \
./scripts/build-runtime-components.sh
```

The clean build reproduced the installed `dockerd` hash exactly. Containerd
and shim match the recorded version, source revision, tags, architecture,
CGO mode, and resolver patch, but their hashes still differ from the device.
Runc's public source patch matches the functional installed code, but its clean
build hash also differs. These remaining binary differences have not been
isolated to exact build/link inputs; no missing functional source delta was
found in the audited trees.

The static ARM64 libseccomp workflow is
`scripts/build-libseccomp-arm64.sh`. It checks libseccomp v2.5.6 and Zig
0.13.0, builds for `aarch64-linux-musl`, and installs a static archive to a
new prefix. Zig can be provisioned by the checksum-verifying bootstrap helper;
the build script verifies the archive itself, extracts to a private temporary
directory, and applies file/debug prefix maps. Two builds with the same
verified inputs on the recorded WSL2 host produced an identical archive hash;
this does not establish cross-host byte identity. Record the version and
source revision in the build manifest:

```sh
GUAMP_LIBSECCOMP_SRC=/src/libseccomp \
GUAMP_LIBSECCOMP_OUT="$PWD/build/libseccomp-arm64" \
GUAMP_ZIG_ARCHIVE="$HOME/.cache/guampy/toolchains/zig-linux-x86_64-0.13.0.tar.xz" \
./scripts/build-libseccomp-arm64.sh
```

The device Docker CLI is Docker 27.5.1, source commit
`9f9e4058019a37304dc6572ffcbb409d529b59d8`; the official static ARM64 archive
and extracted binary hashes match the installed binary exactly. Docker Compose
v2.32.4 source commit is `ef1931c8de74c96a01f5b9541f893ba6ed0d7a19`; the
official ARM64 release asset hash matches both device and backup copies. The
release downloads are reproduced and verified with:

```sh
GUAMP_DOCKER_CLI_OUT="$PWD/build/docker" ./scripts/fetch-docker-cli.sh
GUAMP_DOCKER_COMPOSE_OUT="$PWD/build/docker-compose" ./scripts/fetch-docker-compose.sh
```

These are verified release artifacts; this records no source compilation
claim for either binary.

## Build provenance and artifact checks

Record source revisions, tool versions, explicit input hashes, and output
hashes as machine-readable JSON. Absolute paths are not serialized:

```sh
python3 scripts/write-build-manifest.py --output build/provenance.json \
  --source kernel=/src/kernel --source moby=/src/moby \
  --tool clang=/opt/clang/bin/clang --tool go=/opt/go/bin/go \
  --input kernel-config=kernel/configs/guamp-arm64.config \
  --artifact kernel-image=build/kernel/arch/arm64/boot/Image
python3 scripts/validate-artifacts.py build/provenance.json \
  --artifact-path kernel-image=build/kernel/arch/arm64/boot/Image
```

For ELF outputs add `--elf KEY`; for modules add `--module KEY` and
`--vermagic 4.19.157-perf+`. Artifact files are supplied explicitly to the
validator, so the JSON remains portable and contains no local filesystem
paths. A raw kernel `Image` is not ELF; the boot repacker separately compares
the extracted kernel, ramdisk, and DTB. Functional reproducibility means the
documented inputs produce compatible behavior; it does not promise byte-
identical artifacts.

## Dropbear and runtime staging

Dropbear is built separately from the Android NDK. Place these four inputs in
`networking/guamp-netd/deploy/ssh/source/`: `dropbear-2026.95.tar.bz2`, its
`.asc` signature, the upstream `SHA256SUM.asc`, and `dropbear-key-2015.asc`.
Obtain them from the official release site and verify the included upstream
signatures. Then run:

```sh
GUAMP_ANDROID_NDK=/opt/android-ndk-r21e \
./networking/guamp-netd/deploy/ssh/build-dropbear.sh
```

The builder outputs `dropbear`, `dropbearkey`, `scp`, and
`guamp-ssh-password` under `networking/guamp-netd/deploy/ssh/bin/`. It also
uses the Android compatibility, configurable administrative alias, and
password-auth patches in that directory. `root` remains the recovery login;
an alias is disabled until the operator explicitly configures it on-device.
Host keys and the PBKDF2 password verifier are generated separately on-device;
they are not build inputs and must not be staged from a developer machine.

GNU Bash 5.3 (patch level 20) with bundled GNU Readline 8.3 is an optional
Android API 30 / ARM64 build. The script verifies the archive checksum, the
archive signature, and all 20 signed patch files against the pinned Chet Ramey
key fingerprint. Use the NDK r21e convention already used for Dropbear:

```sh
GUAMP_ANDROID_NDK=/opt/android-ndk-r21e \
GUAMP_BUILD_DIR="$PWD/build/bash-5.3p20-aarch64" \
./networking/guamp-netd/deploy/ssh/build-bash.sh
```

The output is `networking/guamp-netd/deploy/ssh/bin/bash`. The builder refuses
an existing build directory and checks the AArch64 ELF and bundled Readline
linkage. It uses `-O1` with `_FORTIFY_SOURCE=2`, stack protection, and linker
hardening because NDK r21e Clang 9 crashes in Readline `histexpand.c` with
FORTIFY at `-O2`; the failure was isolated to the compiler optimization level.
It does not install on a device. The source cache is local under
`networking/guamp-netd/deploy/ssh/source/bash-5.3/` and is not a public source
dependency. `bash` remains optional in staging so the Android shell fallback
continues to work if the binary is absent.

Build the small Android login-shell launcher with the same NDK r21e toolchain:

```sh
GUAMP_ANDROID_NDK=/opt/android-ndk-r21e \
./networking/guamp-netd/deploy/ssh/build-shell-launcher.sh
```

It writes `networking/guamp-netd/deploy/ssh/bin/guampy-shell`, verifies the
AArch64 ELF and system library dependencies, and normalizes Dropbear's
login-shell argument form before starting Bash.

The Docker CLI Bash completion is fetched from the exact Docker CLI commit in
`manifests/versions.tsv` and verified by SHA-256:

```sh
GUAMP_COMPLETION_DIR="$PWD/build/ssh-completion" \
./scripts/fetch-ssh-docker-completion.sh
```

The completion script uses the bash-completion compatibility API. Fetch the
pinned bash-completion 2.16.0 core, its upstream compatibility layer, and its
license notice:

```sh
GUAMP_BASH_COMPLETION_DIR="$PWD/build/ssh-bash-completion" \
./scripts/fetch-ssh-bash-completion.sh
```

The fetcher checks the release archive against the upstream `sha256sums.txt`
and verifies the extracted core, compatibility layer, and `COPYING` hashes.
It extracts only those three files. Staging places them under the persistent
SSH template tree. Interactive Bash sources the framework at startup, while
bash-completion's native loader sources Docker's completion on demand from
its `completions` directory. Compose plugin completion uses the pinned Docker
completion's plugin support. No Android binary or system partition change is
involved.

After building runtime components, netd, and Dropbear, stage their files with
explicit paths. The output directory must not exist yet:

```sh
GUAMP_STAGE_DIR="$PWD/build/stage" \
GUAMP_DOCKER_CLI="$PWD/build/docker" \
GUAMP_DOCKER_COMPOSE="$PWD/build/docker-compose" \
GUAMP_DOCKERD="$PWD/build/runtime/moby/dockerd" \
GUAMP_CONTAINERD="$PWD/build/runtime/containerd/containerd" \
GUAMP_CONTAINERD_SHIM="$PWD/build/runtime/containerd/containerd-shim-runc-v2" \
GUAMP_RUNC="$PWD/build/runtime/runc/runc-guamp" \
GUAMP_NETD="$PWD/build/guamp-netd" \
GUAMP_DROPBEAR="$PWD/networking/guamp-netd/deploy/ssh/bin/dropbear" \
GUAMP_DROPBEARKEY="$PWD/networking/guamp-netd/deploy/ssh/bin/dropbearkey" \
GUAMP_DROPBEAR_PASSWORD_TOOL="$PWD/networking/guamp-netd/deploy/ssh/bin/guamp-ssh-password" \
GUAMP_SCP="$PWD/networking/guamp-netd/deploy/ssh/bin/scp" \
GUAMP_BASH="$PWD/networking/guamp-netd/deploy/ssh/bin/bash" \
GUAMP_SHELL_LAUNCHER="$PWD/networking/guamp-netd/deploy/ssh/bin/guampy-shell" \
GUAMP_BASH_COMPLETION_DIR="$PWD/build/ssh-bash-completion" \
GUAMP_DOCKER_COMPLETION="$PWD/build/ssh-completion/docker" \
./scripts/stage-android-runtime.sh
```

The stage validates the root `VERSION` file and includes it as SSH MOTD
version metadata. It copies the SSH password configuration script and password tool as
well as the runtime binaries, native Bash login launcher, persistent shell
templates, optional Bash binary, and the paired completion framework and
Docker completion assets with the upstream license notice. Supplying only one
completion input is rejected. When `GUAMP_BASH` is set,
`GUAMP_SHELL_LAUNCHER` is required. It defaults to the automatic netd template
and example containerd config. For a manual route configuration, pass
`GUAMP_NETD_CONFIG=/path/to/reviewed-netd.json`; replace the documentation
CIDR in `config.manual.example.json` with the operator's intended route first.
Staging creates files on the host only.

Before deployment, make and verify an off-device backup of the active SSH
directory, Dropbear supervisor, host keys, authorized keys, and password
verifier. Review hashes and stage the new files beside the active copy. After
manual deployment, run `configure-shell-environment.sh`; it creates missing
defaults but retains existing `.profile`, `.bashrc`, `.inputrc`, history,
`.ssh`, host keys, authorized keys, and password configuration. Run
`configure-admin-username.sh USERNAME` only after the backup. The chosen name
is an administrative alias for UID 0, not a separate or isolated account; it
is intentionally absent from source and default config. Keep ADB/root shell
recovery open while testing and preserve the existing Root SSH login.
Deployment remains a manual operation; these helpers do not restart Dropbear,
reboot, change SELinux, or install files on a device.

## Magisk, boot image, and overlay

Magisk v30.6 is pinned and its three source changes are represented by
`deploy/magisk/patches/0001-guamp-magisk-boot-compat.patch`. Build native
targets from the pinned recursive source using Magisk's `build.py` workflow.
`build.py ndk` obtains Magisk's ONDK package; its exact package identity was
not retained locally, so record and verify its checksum before claiming a
pinned environment. For a clean source checkout:

```sh
GUAMP_MAGISK_SRC=/src/magisk ./scripts/apply-magisk-patch.sh
cd /src/magisk
ANDROID_HOME=/opt/android-sdk /path/to/python3.12 build.py ndk
cd /path/to/guampy
GUAMP_MAGISK_SRC=/src/magisk \
GUAMP_ANDROID_SDK_ROOT=/opt/android-sdk \
GUAMP_PYTHON=/path/to/python3.12 \
./scripts/build-magisk-native.sh
```

No Magisk APK, private firmware, boot image, or private key is included here.

The v5 boot image was reproduced with Magisk v30.6 `magiskboot repack` using
the privately supplied base image and final kernel, ramdisk, and DTB.
`scripts/repack-guamp-boot.sh` automates that operation, refuses to overwrite
the output, unpacks it, and compares all three components byte-for-byte. On
the recovered local inputs it matched the existing v5 image hash exactly.
This verifies repacking for that image format and input set; it does not
identify or redistribute the firmware base, prove the DTBO/vbmeta deployment
relationship, or authorize flashing. The Magisk overlay still requires
review against the target firmware. Package generation can be automated;
firmware compatibility, bootloader state, installation, and recovery choices
require the device owner.

## Staging, installation, and rollback

`scripts/stage-android-runtime.sh` assembles a local installation tree and
hash list. It defaults to the recovered containerd template and automatic
netd config. For a specific installation, explicitly review a netd config;
`config.manual.example.json` uses documentation-only `192.0.2.0/24` and must
be changed by the operator. Staging excludes Tailscale state, host keys,
password verifiers, Docker data, volumes, firmware, and kernel signing keys.

`docs/INSTALLATION.md`, `docs/RECOVERY.md`, and component deployment notes
cover the existing install/rollback boundaries. The scripts in this repository
do not use ADB or install the staged files. External tailnet peer access,
exit-node traffic, and subnet routing on the target WLAN remain pending tests;
they do not block local source and build verification.
