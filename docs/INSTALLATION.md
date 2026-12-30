# Installation workflow

The project now automates source pinning, kernel/runtime/Magisk builds, module
signing, runtime staging, Magisk ramdisk overlay assembly, and boot image
repacking. These scripts create host-side artifacts only. No ADB push, Magisk
module installation, bootloader command, flash, or reboot is automated.

For a new compatible Moto G9 Play installation:

1. Identify the exact device variant and firmware. Obtain the matching private
   boot image, DTB/DTBO/vbmeta details, VINTF compatibility matrix, and any OEM
   module trust certificates. Do not reuse another firmware's files.
2. Fetch pinned sources and toolchains; compile the kernel and all required
   Motorola/QCOM modules. Sign modules with the same key that the new kernel
   embeds. Build and audit runtime, Dropbear, and optional native Bash
   artifacts. Bash/Readline and the login alias remain optional SSH features.
3. Stage runtime files using `scripts/stage-android-runtime.sh`. Review its
   sanitized configs and hashes. Build `overlay.d` with
   `scripts/build-magisk-ramdisk-overlay.sh`, then use
   `scripts/repack-guamp-boot.sh` with the matching kernel and DTB.
4. Review the boot image header, embedded overlay entries, module signatures,
   runtime checksums, SELinux labels, cgroups, partitions, slot behavior, and
   recovery procedure. Installation and first boot require a human operator
   following the device-specific verified workflow.
5. After installation, verify service startup, loaded modules, Docker
   containers, DNS/publication, volumes, Tailscale persistence, and SELinux
   Enforcing. External peer, exit-node, and subnet-route tests remain separate
   network validations.

The active reference device is not modified by these host-side workflows.
Bootloader state, partition mapping, firmware bundle, and a tested restore
path remain device-specific; see `docs/RECOVERY.md` and
`docs/reproducibility/BLOCKERS.md`.

## SSH shell rollout

Use the [native SSH administration guide](../networking/guamp-netd/deploy/ssh/README.md)
for exact pins and commands. Before deployment, create and verify a protected
off-device backup of the active Dropbear binaries, supervisor, SSH directory,
host keys, authorized keys, and password verifier. Preserve an ADB root
recovery session while staging and validating the replacement. These files
and the existing root account authentication configuration are operator state
and must not be copied into the public repository.

The configured login alias is explicitly administrative and maps to UID/GID
0; it does not create a separate user or isolate files. The public templates
contain no username and leave the alias disabled. The existing `root` login
continues to use Android's shell for recovery. After deployment, run the
root-only shell setup helper and configure an operator-selected alias, then
validate both login paths and non-interactive SSH/SCP before considering any
cleanup. No reboot is necessary for this shell rollout, and no installer in
this repository changes SELinux or restarts Dropbear automatically.
