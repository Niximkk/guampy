# Installation status and evidence

## Current status

There is no supported automated installation command in alpha.4. The CLI can
collect read-only inventory, validate host artifacts, create deterministic
plans, plan protected backups, and simulate file transactions against host
fixtures. Real device apply and recovery remain hard-disabled. See
[`DEPLOYMENT.md`](DEPLOYMENT.md) for exact commands and capability status.

The public support scope is the Motorola Moto G9 Play (`guamp`) profile only.
The profile's firmware-family value has unresolved provenance and did not
match read-only properties captured from the reference device. Do not treat
the device codename, a matching kernel release, or a historical image filename
as proof of firmware compatibility. New real deployment plans fail closed.

## Evidence classes

| Procedure or behavior | Evidence status |
|---|---|
| Previously installed runtime, services, SSH environment, dynamic WLAN reconciliation, and normal post-reboot recovery on the reference device | Hardware validated on that installation; startup before first unlock is unproven. |
| Operator-reported SSH access through Tailscale from a mobile phone outside the local network | Operator-reported observation; not independent validation of remote DNS, exit-node forwarding, subnet routing, or pre-unlock startup. |
| Alpha.3 clean-source host compilation, module signing, overlay assembly, local boot repack, and artifact extraction checks | Recorded host validation; fresh kernel, modules, and boot image were not installed or loaded on hardware. |
| Alpha.4 sanitized inventory, artifact verification, planning, and simulated backup/transaction tests | Local implementation and fixture tests; real deployment remains disabled. |
| First-time installation, partition writes, and generic rollback | Not validated end to end. |

## Historical installation evidence

An earlier containerd-only rollout script used a Magisk-rooted Android shell,
refused to proceed while Docker or containerd was running, copied the existing
containerd, shim, and `ctr` into a persistent backup directory if absent,
extracted a transferred archive into a temporary directory, checked a supplied
SHA-256 list, set root ownership and executable mode, and moved the three
staged files into the persistent runtime directory. This evidence applies
only to those files and those prerequisites. It does not establish a safe
full-system sequence, transaction recovery, or complete rollback.

The public build pipeline compiles and stages host artifacts and repacks a
local boot image. It does not transfer files to a device, install a Magisk
module, write a partition, change slots, or reboot. The private base boot
image and VINTF inputs used in the clean-room build are firmware-specific and
must be supplied by an operator; they are not published.

## Required human review before any future installation

No command sequence below is currently approved for execution. Before
implementation can be enabled, evidence must establish all of the following
for the exact device and firmware:

1. Resolve the profile-versus-live firmware mismatch using an OEM firmware
   package digest or equivalent authoritative provenance, plus provenance for
   the private base boot and VINTF inputs.
2. Bind verified artifacts to the exact kernel configuration, signer
   certificate trust relationship, module set, boot image format, target
   partition, slot state, and capacity.
3. Define an independently available recovery path that does not depend on
   Guampy SSH or the new runtime. Verify a firmware-matched original image and
   a physical/bootloader recovery procedure.
4. Define and test protected backups for runtime binaries, configuration,
   Magisk startup hooks, SSH host keys and auth state, Docker metadata, and
   application data. A live file copy of Docker volumes is not assumed
   application-consistent.
5. Validate service quiescence, component replacement order, Android ownership,
   SELinux labels, service restart and failure behavior, post-install checks,
   and deterministic rollback.
6. Obtain explicit operator approval bound to the reviewed deployment plan
   digest. Approval cannot override compatibility or recovery blockers.

Until those requirements are met, do not use `adb push`, SSH, Magisk, or
Fastboot to install alpha.3 build outputs. Do not follow example historical
paths as a generic recipe. Review [recovery requirements](RECOVERY.md) and
the alpha.4 [deployment capability matrix](DEPLOYMENT.md) first.

## SSH environment

The native Bash, configurable UID 0 administrative alias, hostname helper,
completion, and Dropbear configuration were validated on the existing
reference installation. This does not validate an alpha.4 deployment or
upgrade. An administrative alias is not a separate or isolated Linux user.
Preserve root recovery, SSH keys/authentication, and persistent home state in
any future plan. Do not include those files in public artifacts or support
logs. See the [SSH administration guide](../networking/guamp-netd/deploy/ssh/README.md).
