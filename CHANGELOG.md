# Changelog

All notable changes to Guampy are documented here. This project follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and
[Semantic Versioning](https://semver.org/spec/v2.0.0.html). Alpha releases are
experimental and do not imply compatibility beyond the hardware profile
explicitly listed in the release notes.

## [Unreleased]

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

[Unreleased]: https://github.com/Niximkk/GUAMPY/compare/v0.1.0-alpha.2...HEAD
[0.1.0-alpha.2]: https://github.com/Niximkk/GUAMPY/releases/tag/v0.1.0-alpha.2
[0.1.0-alpha.1]: https://github.com/Niximkk/GUAMPY/releases/tag/v0.1.0-alpha.1
