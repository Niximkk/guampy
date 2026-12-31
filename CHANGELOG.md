# Changelog

All notable changes to Guampy are documented here. This project follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and
[Semantic Versioning](https://semver.org/spec/v2.0.0.html). Alpha releases are
experimental and do not imply compatibility beyond the hardware profile
explicitly listed in the release notes.

## [Unreleased]

### Added

- Contribution, conduct, security, and support guidance with GitHub issue and
  pull request templates.
- Reproducible Android ARM64 Bash 5.3 patch-level 20 build with bundled GNU
  Readline 8.3, persistent interactive shell defaults, pinned bash-completion
  2.16.0 core and compatibility layer, and the Docker CLI completion asset.
  The shell framework initializes for interactive sessions and loads Docker
  completion on demand.
- A configurable, explicitly enabled Dropbear administrative login alias that
  maps to UID 0 while preserving the existing `root` recovery login and
  authentication configuration.
- A native Android login launcher that starts Bash for the alias, preserves
  the Android shell for `root`, and provides a shell fallback if Bash is
  unavailable. The alias is resolved through Android's synthetic account path
  for both authentication and PTY login recording.
- An SSH-only configurable prompt and MOTD hostname with validated input,
  persistent root-owned configuration, and a safe system-hostname fallback.

### Changed

- Kept Readline bracketed paste enabled and added an Android-only minimal
  `TERMCAP` cursor-up capability for xterm, screen, and tmux sessions. This
  uses Readline's upstream termcap support so multiline pastes render as
  editable screen lines without auto-execution or a source patch. The
  behavior was compared with Ubuntu Bash using the same Windows OpenSSH client
  and validated on the Moto G9 Play.
- Integrated bash-completion 2.16.0 with its upstream compatibility layer,
  pinned archive and extracted-file checksums, upstream license notice, and
  lazy Docker completion loading. Hardware tests completed Docker subcommands,
  container and image names, Compose plugin commands, and the `docker-compose`
  wrapper without helper errors.
- Added a persistent, SSH-only prompt/MOTD hostname override. Hardware checks
  confirmed validated input, alias/root public-key login, non-interactive
  commands, SCP, persistent history, Compose access, service availability,
  and SELinux Enforcing. The configured hostname and private network values
  are intentionally omitted from public documentation.
- Corrected the interactive MOTD to label the dynamically detected Android
  release. Windows OpenSSH showed the expected output after correcting a
  malformed version value in device metadata. The operator also separately
  confirmed password authentication with public-key authentication disabled;
  no credential was recorded.

The Windows OpenSSH test used an interactive PTY with bracketed-paste markers;
clipboard delivery through the PowerShell UI was not automated. The completion
framework added about 1.4–2.1 ms per shell in the same 30-launch no-PTY timing
loop. Terminal resizing was not re-tested in this update. External tailnet
access, exit-node forwarding, and subnet routing remain unvalidated.

Hardware validation on the reference Moto G9 Play confirmed alias and root
public-key login, UID 0, unknown-user rejection, incorrect-password rejection,
interactive Bash, Readline Tab/Ctrl+R, persistent history, terminal resizing,
Docker/Compose command access, quiet remote commands, and SCP upload/download.
Generic filename and Docker-specific completion were hardware validated after
integrating bash-completion 2.16.0. The operator separately validated password
login with Windows OpenSSH while public-key authentication was disabled.
The Dropbear host key, authorized key, and password-verifier files matched the
protected pre-change backup.

Pi-hole DNS A/AAAA queries passed over UDP and TCP via WLAN; Pi-hole Web and
Portainer returned their expected HTTP responses. Docker, containerd,
guamp-netd, Dropbear, Pi-hole, Portainer, Snowflake and Tailscale were
operational, Tailscale reported its self node online, and SELinux remained
Enforcing. External tailnet peer access, exit-node forwarding, and subnet
routing remain unvalidated.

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

[Unreleased]: https://github.com/Niximkk/GUAMPY/compare/v0.1.0-alpha.1...HEAD
[0.1.0-alpha.1]: https://github.com/Niximkk/GUAMPY/releases/tag/v0.1.0-alpha.1
