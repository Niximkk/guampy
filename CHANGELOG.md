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
