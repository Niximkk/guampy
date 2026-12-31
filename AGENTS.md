# Guampy repository context for coding agents

Guampy is native Linux container infrastructure validated on one Motorola Moto G9 Play (`guamp`), Android 11, ARM64. It is not a universal Android runtime. The project runs on the host kernel and does not use Termux, PRoot, or a VM. Root, a compatible kernel, compatible vendor modules, and device-specific boot integration are prerequisites.

Follow [`CONTRIBUTING.md`](CONTRIBUTING.md) for the public contribution
workflow and validation expectations. This file records repository-specific
agent constraints and recovered build behavior.

## Repository map

- `networking/guamp-netd/`: original Go daemon; VETH, namespace, routing, TCP/UDP publication, Docker labels `net.guamp.*`.
- `kernel/configs/` and `kernel/patches/`: captured ARM64 config and kernel source patch.
- `runtime/{docker,containerd,runc}/patches/`: local patches; exact source commits are in `manifests/versions.tsv` and `docs/UPSTREAM.md`.
- `deploy/`: Magisk/SSH/deployment integration. Scripts are device-affecting only when explicitly run; never add an automatic device install to a build script.
- `examples/stacks/`: optional Compose examples, with user-supplied secrets.
- `scripts/`: host-side build and source verification helpers.

The complete host-side pipeline has been exercised from fresh pinned sources
and verified toolchains; see `docs/reproducibility/HOST-VALIDATION.json` and
the matrix. For a new operator, read `BUILDING.md`, copy
`config/build-all.example.json` to a private config outside the checkout, set
an external workspace and the firmware-matched private `base_boot` and
`vintf_matrix`, inspect
`scripts/guampy build all --config PATH --dry-run`, then run it without
`--dry-run`. The runner validates stage manifests and artifact checksums,
quarantines invalidated output, and resumes completed stages. Never use
ignored generated files from another checkout as undeclared inputs. Focused
component scripts remain available for debugging, but the unified command is
the canonical complete workflow.

## Source and build rules

Use clean source trees at the immutable commits in `manifests/versions.tsv`; do not build from an untracked original workspace or rely on its caches. Verify toolchain checksums before extraction. Keep build output outside source directories, preferably in a caller-selected build directory. Do not use local absolute host paths or temporary directories as persistent inputs, or `latest` tags in committed instructions. Do not commit compiled binaries, firmware, boot images, modules, private signing keys, device backups, container state, or secrets.

Before changing a patch, test it against its pinned clean upstream revision with `git apply --check`. Preserve upstream license and copyright notices; do not assume the repository root license covers vendored or vendor code. Check the source subdirectory license and redistribution terms before adding third-party code.

`docs/reproducibility/SOURCE-DIFF-AUDIT.md` records the original-worktree
comparison. The recovered Go 1.22.11 change is the resolver path in
`toolchains/go/patches/0001-guamp-resolver-path.patch`; runtime builds must use
the Go toolchain created by `scripts/build-runtime-go-toolchain.sh`. The
runtime script verifies the source patch and checks the resolver path in the
produced binaries. Stock Go 1.22.11 is not an equivalent build input.

The public runc patch contains the four functional Android compatibility
changes. Do not bring back the original `nsexec.c` `GUAMP_TRACE`/pagemap
instrumentation: it was an experiment and is absent from the installed runc.
The Magisk patch has three required changes and is checked against pinned
Magisk v30.6. Vendor `.cmd`, `.o`, `.ko`, `Module.symvers`, and `modules.order`
files found in source trees are generated artifacts; do not add them.

Kernel config and signing rules:

- Keep `CONFIG_SPECULATIVE_PAGE_FAULT=y`, which is present in the observed
  final kernel output.
- The kernel's `techpack/` directory is Git-ignored upstream but contains
  required Motorola camera/display/video source repositories. Their exact
  commits are in `manifests/versions.tsv`; `prepare-kernel-source.sh` verifies
  and clones them into the ignored source directory. Do not interpret missing techpack objects in an output
  tree as an irrelevant difference: the loaded `cci_intf` module consumes
  camera techpack exports. Bengal techpack Makefiles also set build-time
  CONFIG variables that are not present in `.config`.
- Keep generated kernel/module signing keys in the external build directory.
  Never copy them into the repository, a public package, or a support log.
  The signing workflow verifies SHA-512 metadata, vermagic, and detached PKCS#7
  signatures against the matching public build certificate. Preserve that
  verification and do not accept `modinfo` output alone as cryptographic proof.
- `CONFIG_MODULE_SIG_FORCE=y`; every external module must be signed with the
  matching kernel build key. The operator supplies any OEM certificate bundle
  needed to trust modules from compatible firmware. Never publish private
  firmware, certificate bundles, or device images.
- MagiskBoot's CPIO `rm -r` operation caused SIGILL on a ramdisk containing the
  current module overlay. The build script now lists that directory and removes
  individual `.ko` entries with the supported `rm <path>` operation before
  inserting the freshly signed set. Preserve per-file extraction checks.
- Kbuild `.cmd` files are useful evidence of compiler flags but include local
  paths; summarize them in docs rather than committing raw files.
- The SSH administrative alias is opt-in and maps to UID/GID 0. Never add a
  personal alias name to public source/default config. Keep the root recovery
  path and both existing authentication mechanisms. The alias patch must
  reject unknown usernames and require a root-owned mode-0600 config file.
- Android has no passwd entry for the configured alias. Dropbear's PTY login
  recorder must use the same synthetic account lookup as authentication and
  channel setup; otherwise public-key remote commands can work while PTY
  sessions terminate with `login_init_entry: Cannot find user`.
- Native Bash is optional at staging/runtime and falls back to
  `/system/bin/sh`. Its persistent shell templates run with root privileges;
  never overwrite existing home state, host keys, authorized keys, password
  verifier, or Docker config during setup.
- NDK r21e Clang 9 crashes in Readline `histexpand.c` with
  `_FORTIFY_SOURCE=2` at `-O2`; the same translation unit compiles at `-O1`
  with FORTIFY enabled. Keep the builder at `-O1` with stack protection and
  linker hardening unless the pinned compiler failure is independently fixed.
  Do not silently replace the pinned NDK or present this as a device limitation.
- Boot images and firmware are user-supplied private inputs. Build scripts
  must not flash, reboot, unlock, or install them.
- External Motorola module builds expect `android-tree/kernel/msm-4.19` and
  need the matching kernel `drivers/base` include path. A recovered vendor
  Kbuild uses GNU `find` on that path, which does not traverse symlinks in the
  clean source layout. Preserve the explicit `KCFLAGS` include in
  `kernel-build-env.sh`; do not rely on that vendor `find` branch.
- Qualcomm audio's pinned tree contains three tracked relative symlinks in
  `soc/` and `include/soc/` to kernel-internal headers. They resolve only when
  the source repository is nested at the original Android-tree path. Clean
  staging must temporarily rebase them to the pinned kernel checkout and
  restore their original link text after the build. The source `Makefile.am`
  documents those exact targets (`drivers/pinctrl/core.h`,
  `drivers/base/regmap/internal.h`, and `drivers/pinctrl/pinctrl-utils.h`).
- Qualcomm WLAN Kbuild runs `python` for Android-tree path resolution, even
  on hosts that otherwise use Python 3. `build-wlan-module.sh` supplies and
  cleans up a private `python` to `python3` shim when one is absent; preserve
  this behavior because without it the Kbuild resolves vendor source paths
  from `/` and cannot find the pinned config. The composite `wlan.o` link
  command also exceeded the shell argument string limit with the long source
  checkout used during validation, so the script passes Kbuild a temporary
  short `/tmp` alias for the Android source top and removes it on exit.

The recovered active containerd template is
`networking/guamp-netd/deploy/lab/containerd.toml.example`. Active installation
subnet values remain private. Replace the documentation subnet in
`config.manual.example.json` with the operator's explicit CIDR before use.

## Validation

For a new zero-context session, read `README.md`, then this file,
`docs/ARCHITECTURE.md`, `docs/COMPATIBILITY.md`,
`docs/reproducibility/README.md`, and root `BUILDING.md`. Run
`scripts/guampy help`, then `scripts/guampy preflight --full-build` before
build work. Run the
unified host build with `scripts/guampy build all --config PATH [--dry-run]`;
the configuration template and its private-input rules are in `BUILDING.md`.
`doctor --json` is host diagnostics. Device inventory is a separate opt-in
operation documented in `docs/DEPLOYMENT.md`; it supports strict SSH or
explicit ADB with Magisk `su -c`, is read-only, and does not collect serials or
addresses. The build orchestrator never invokes ADB or accesses the phone.
Staging writes host files only.

Run Go unit/race/vet commands from `networking/guamp-netd`, shell syntax checks for changed scripts, patch checks against pinned sources, YAML parsing for Compose files, and `git diff --check`. Report which checks actually ran. A host build or test does not prove Android/device behavior. Never claim complete or bit-for-bit reproducibility without an independent clean-room result.

The machine-readable device profile is a compatibility reference, not a
codename-only allowlist. Mark unavailable fields unknown; never infer
bootloader, slot, module signature, firmware compatibility, or SELinux support
from codename. Do not export serials, Android IDs, network addresses, auth
state, or raw diagnostic logs by default. Operator-reported external tailnet
access is not independent verification of DNS, exit-node, subnet-route, or
pre-unlock startup behavior.

## Device safety

Build scripts must never flash, install, reboot, restart services, change SELinux, or replace binaries. Keep installation/rollback manual and explicit. Preserve legacy internal identifiers (`guamp-netd`, `runc-guamp`, `net.guamp.*`) for compatibility. Do not publish user device data or ask for credentials in chat.

## Alpha.4 deployment work

Read `docs/DEPLOYMENT.md`, `docs/INSTALLATION.md`, `docs/RECOVERY.md`, and
`devices/motorola/guamp/profile.json` before changing deployment code. The
reference-device firmware-family comparison is unresolved; do not alter the
expected string to turn a blocker into a pass. Unknown firmware, partition,
signer, backup, SELinux, or recovery evidence must remain blocking.

`scripts/guampy deploy inspect-device` is read-only. SSH must retain strict
host-key checking and noninteractive operation; ADB must use Magisk `su -c`
and must never call `adb root`. Do not collect target connection config,
serials, raw fingerprints, keys, verifier data, or authentication state into
public reports. Protected inventory and backup outputs belong outside the
checkout.

Real `deploy apply` and `deploy recover` have no device-mutation path. Keep
them fail-closed; do not add a force switch or use SSH as the only recovery
route. Transaction, backup, and rollback code may run only against explicit
local fixtures until exact firmware, independent recovery, service
quiescence, ownership, and SELinux label handling are validated. Boot,
kernel, module, DTBO, vbmeta, slot, partition, and reboot operations remain
blocked. Host fixture results are not hardware validation.
