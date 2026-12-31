# Changelog

All notable changes to Guampy are documented here. This project follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and
[Semantic Versioning](https://semver.org/spec/v2.0.0.html). Alpha releases are
experimental and do not imply compatibility beyond the hardware profile
explicitly listed in the release notes.

## [0.1.0-alpha.4] - 2026-12-31

### Added

- Alpha.4 development deployment commands for sanitized read-only device
  inventory, alpha.3 artifact verification, deterministic plans, backup
  planning, local validation, and fixture-only transaction/recovery simulation.
- Versioned inventory, artifact report, plan, approval, backup, and journal
  schemas. Device/firmware compatibility blockers remain explicit and
  non-overridable.
- Fixture transactions bind source and expected target metadata, validate
  journal transitions, preserve drifted data during recovery, and require an
  initialized private workspace plus plan-bound approval at the API boundary.

### Changed

- Artifact verification requires the complete ordered 16-stage alpha.3
  manifest, validates file modes and symlinks, checks ARM64 ELF metadata for
  staged native binaries/modules, and verifies kernel/module signer linkage
  where the build outputs provide the required evidence.
- The guamp firmware family remains unchanged but is marked provenance
  unresolved. Live properties previously collected from the reference device
  did not match it, so real plans fail closed rather than normalizing the
  expected value.
- Plan JSON rejects duplicate keys and non-finite numbers. Atomic host-file
  publication uses unique exclusive temporary files; fixture backups verify
  nested permissions, checksums, and an external digest anchor. These controls
  do not provide authenticity against a privileged or same-user attacker.
- Installation and recovery documentation now distinguishes historical
  component rollout evidence, host build evidence, fixture simulation, and
  unvalidated hardware procedures.
- Module verification now requires 51 distinct, single-link regular files
  recorded in the signed vendor module stage. Nested or non-canonical fixture
  replacement targets are rejected before transaction setup; recovery records
  filesystem errors as blocked and can resume after the obstruction is removed.
- Deployment copies of kernel modules now have DWARF/debug sections removed
  before they are signed. Debug-rich unsigned module outputs remain available
  in the private build workspace. The generated boot image is structurally
  checked as Android boot header v2 and compared with qualified partition
  capacity evidence.
- A read-only alpha.3 re-attestation command records the original manifest
  digest and hash results separately from currently observed file metadata.

### Limitations

- Real runtime replacement, device backup reads, boot/kernel/partition writes,
  slot changes, reboot, and real recovery are disabled. Fixture simulations
  do not validate Android SELinux labels, live Docker data consistency,
  service quiescence, or physical recovery.
- The sanitized inventory does not collect a unique hardware serial. Plan
  binding is to reviewed device state/profile evidence, not a unique hardware
  identity; a separate device-bound confirmation is required before any future
  apply capability.
- Firmware/package provenance, installed module signer trust, historical
  boot-image partition binding, and an independent tested recovery path remain
  unresolved. No fresh alpha.3 artifact has been installed on hardware.
- The historical alpha.3 boot image is 118,956,032 bytes and exceeds the
  previously observed 100,663,296-byte boot partition by 18,292,736 bytes. Do
  not flash it to that partition. Alpha.3 host build and repack validation did
  not establish deployment compatibility. No optimized replacement image was
  generated or hardware-tested during alpha.4 remediation.
- Legacy re-attestation reports current stage-path observations but does not
  reject every extra stage output record. Its schema-v1 manifest is unsigned;
  the report is not authenticated build provenance.
- Module signing's signed-input guard relies on the host `modinfo` executable
  accurately reporting signer metadata. The build-cache migration helper
  resolves OpenSSL through `PATH`; final deployment artifact verification uses
  its fixed trusted verifier. The host build environment is assumed trusted.
- Fixture crash tests cover selected process termination boundaries, not
  physical power loss or storage-controller cache loss.

## [0.1.0-alpha.3] - 2026-12-31

### Added

- A checksum-verified bootstrap for pinned Go, Android NDK, Android Clang,
  Zig, and Magisk ONDK toolchains, plus a documented Ubuntu 22.04/WSL2 host
  dependency set and full-build preflight.
- A unified 16-stage `scripts/guampy build all` workflow with centralized
  operator configuration, dependency ordering, dry-run planning, per-stage
  logs, build provenance, and artifact validation.
- Machine-readable Moto G9 Play compatibility diagnostics and a clear
  distinction between supported, unsupported, and unknown observations.
- Reproducibility and agent-start documentation for independent developers,
  including build evidence, source/toolchain provenance, private input
  boundaries, and installation limitations.

### Changed

- Stage manifests now record file and directory modes, content checksums, and
  symlink targets. Changed or missing outputs invalidate dependent stages.
- Version 1 stage manifests are upgraded only after output checksum and mode
  checks. Kernel/module cache migration also verifies the private signer key
  against its certificate and validates module signatures before reuse.
- Build interruption is forwarded to the active child process group. Completed
  stages remain resumable; incomplete outputs are quarantined before retry.

### Validation

- A clean-room Ubuntu 22.04.5 WSL2 host run completed all 16 stages, built and
  checked 51 signed vendor modules, validated 39 staged files, and recorded 130
  artifact SHA-256 values. The build used fresh pinned sources and
  checksum-verified toolchains. Per-component results are recorded in
  `docs/reproducibility/HOST-VALIDATION.json` and
  `docs/reproducibility/UNIFIED-BUILD-VALIDATION.json`.
- The post-audit repository suite passed 24 Python tests and the Go tests. Full
  preflight passed on the documented WSL2 host; regression tests cover missing
  mandatory dependencies, output integrity and modes, legacy migration, and
  real subprocess interruption/resumption.

### Limitations

- Newly built artifacts have not been installed or tested on hardware. The
  clean-room build required an operator-supplied, firmware-matched
  Magisk-patched base boot image and VINTF matrix; these private inputs are not
  included in the repository.
- Automated device installation and rollback are not validated. Device
  partition, bootloader, slot, DTBO/vbmeta, and recovery operations remain
  firmware-specific and require operator review.
- Hardware compatibility is validated only for the documented Moto G9 Play
  profile. Byte-identical output across hosts is not claimed.

### Added

- A host-side `scripts/guampy` entry point for preflight, checksum-verified
  bootstrap, read-only diagnostics, delegated component builds, validation,
  and host staging.
- A unified `scripts/guampy build all` workflow that orders the verified
  component scripts, checks full-build host commands and headers before work,
  supports a no-write dry run, validates versioned stage manifests including
  file/directory modes and symlink targets, and invalidates dependent stages
  after changed outputs. It preserves safe version-1 cache upgrades, forwards
  interrupts to child process groups, isolates Go build caches, and emits
  per-stage logs plus a private machine-readable manifest.
- Explicit operator-supplied base DTB and VINTF matrix inputs for firmware
  backups whose Magisk-patched boot image does not contain the Guampy overlay.
- A machine-readable Moto G9 Play device profile, host dependency manifest,
  build provenance format, artifact/staging validators, and WSL2 host
  validation record.
- Verified acquisition and extraction of Go 1.22.11/1.26.4, NDK r21e,
  Android Clang r383902b, Zig 0.13.0, and Magisk ONDK r29.3. The Magisk ONDK
  official release digest is pinned; the historical original-workspace URL
  and Go bootstrap version remain unknown.
- A clean-source static ARM64 libseccomp workflow and cryptographic PKCS#7
  verification for freshly signed kernel modules.
- A verified Dropbear source acquisition command and isolated output options
  for guamp-netd, Dropbear, Bash, and the shell launcher.
- Clean-room host results for the kernel, all 51 vendor modules, patched Go,
  runtime, native SSH, Magisk native tools, overlay, staging, and local boot
  repack. Fresh outputs were not installed on a device.
- Recovered historical containerd deployment evidence and explicit boundaries
  between hardware-validated operation, host build checks, and untested
  first-time installation/rollback procedures.

### Fixed

- The POSIX `build-guamp-netd.sh` helper now uses POSIX test syntax and refuses
  to overwrite a caller-selected existing output.
- The module signing stage now cryptographically verifies each detached PKCS#7
  signature against the freshly generated public signer certificate.

## [0.1.0-alpha.2] - 2026-12-30

### Added

- Native Android ARM64 GNU Bash 5.3.20 with GNU Readline 8.3, persistent
  administrative home, history, shell configuration, and Docker/Compose
  completion through pinned bash-completion 2.16.0.
- A configurable Dropbear administrative login alias that runs with UID 0,
  while preserving root recovery login and the existing password and public-key
  authentication configuration. The alias is not an isolated Linux account.
- A persistent, configurable SSH-only prompt hostname and dynamic interactive
  MOTD. Android's global hostname, WLAN settings, and Tailscale identity are
  independent.
- Public contribution, conduct, security, and support guidance with GitHub
  issue and pull request templates.

### Changed

- The runtime stage now reads the canonical project version from `VERSION`
  and includes it as SSH MOTD metadata.
- Added a minimal Android `TERMCAP` cursor-up capability for common ANSI
  terminals. Windows OpenSSH multiline bracketed pastes now render as editable
  lines without being executed on paste; bracketed paste remains enabled.
- Docker completion uses the pinned upstream bash-completion 2.16.0 framework,
  its compatibility layer, checksum verification, license notice, and lazy
  loading.
- The SSH-only hostname helper validates input and stores a root-owned,
  per-installation override. The administrative alias remains opt-in and
  retains the original root account for recovery.

### Validation

- The reference Moto G9 Play (Android 11, ARM64) passed interactive and
  non-interactive SSH checks, alias and root public-key login, unknown-user and
  incorrect-password rejection, operator-tested password authentication with
  public-key authentication disabled, Docker/Compose access and completion,
  multiline paste editing, persistent history, live terminal resize, and
  SELinux Enforcing. The login alias retains UID 0 and is not an isolated
  account.
- After reboot, Docker, containerd, guamp-netd, Dropbear, Pi-hole, Portainer,
  Tailscale, and Snowflake recovered. The four containers and both named
  volumes remained present. Portainer returned HTTP 200; Pi-hole Web returned
  HTTP 302 then 200; Pi-hole DNS resolved A and AAAA records.
- SSH host keys, authorized keys, and the password verifier match the
  protected pre-deployment backup. The persistent prompt hostname and shell
  home remained configured after reboot.

### Limitations

- Only the listed Moto G9 Play profile is hardware validated. Startup before
  first unlock is not established.
- No SFTP subsystem is included. Tailnet peer access, external tailnet DNS,
  exit-node forwarding, and subnet routing remain unvalidated.

## [0.1.0-alpha.1] - 2026-12-29

### Added

- Initial public release of Guampy, a native Docker infrastructure project for
  rooted Android hardware, with the Motorola Moto G9 Play (`guamp`) as its
  first validated device profile.
- Android-specific Docker Engine (Moby), containerd, `runc-guamp`, kernel,
  Magisk startup, namespace, and `guamp-netd` networking integration.
- Dynamic TCP/UDP publication for Docker services and explicitly configured
  native Android host services. Optional Tailscale integration supports
  automatic WLAN subnet discovery or operator-configured manual routes.
- Pinned source/build workflows, runtime configuration templates, recovery
  guidance, and Compose examples for Pi-hole, Tailscale, Snowflake, and
  Portainer.
- Hardware validation record for WLAN IPv4 address reconciliation on
  2026-12-29, including ICMP, TCP service reachability, Portainer HTTP,
  Pi-hole Web, and Pi-hole DNS A/AAAA record resolution.
- Local build evidence for the kernel, 51 signed modules, Magisk overlay, and
  boot image repack. Fresh kernel, modules, and boot image were not installed
  on the device.

[Unreleased]: https://github.com/Niximkk/GUAMPY/compare/v0.1.0-alpha.4...HEAD
[0.1.0-alpha.4]: https://github.com/Niximkk/GUAMPY/compare/v0.1.0-alpha.3...v0.1.0-alpha.4
[0.1.0-alpha.3]: https://github.com/Niximkk/GUAMPY/releases/tag/v0.1.0-alpha.3
[0.1.0-alpha.2]: https://github.com/Niximkk/GUAMPY/releases/tag/v0.1.0-alpha.2
[0.1.0-alpha.1]: https://github.com/Niximkk/GUAMPY/releases/tag/v0.1.0-alpha.1
