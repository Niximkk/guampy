<p align="center">
  <img src="assets/branding/banner.svg" alt="Guampy" width="720" />
</p>

<p align="center"><strong>Native Docker infrastructure for Android devices.</strong></p>

<p align="center">
  <img src="https://img.shields.io/badge/platform-Android%2011-3DDC84?style=flat-square&logo=android&logoColor=white" alt="Platform: Android 11" />
  <img src="https://img.shields.io/badge/architecture-ARM64-30363d?style=flat-square" alt="Architecture: ARM64" />
  <img src="https://img.shields.io/badge/kernel-4.19.157--perf%2B-30363d?style=flat-square&logo=linux&logoColor=white" alt="Kernel: 4.19.157-perf+" />
  <img src="https://img.shields.io/badge/status-device--validated-1f883d?style=flat-square" alt="Status: validated on one device profile" />
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-30363d?style=flat-square" alt="License: Apache-2.0" /></a>
</p>

<p align="center">
  <a href="#overview">Overview</a> ·
  <a href="#key-features">Features</a> ·
  <a href="#architecture">Architecture</a> ·
  <a href="#technology-stack">Technology</a> ·
  <a href="#compatibility-and-requirements">Compatibility</a> ·
  <a href="#getting-started">Getting started</a> ·
  <a href="#build-from-source">Build</a> ·
  <a href="#validation-status">Validation</a> ·
  <a href="#documentation">Docs</a> ·
  <a href="#contributing">Contributing</a> ·
  <a href="#license-and-acknowledgments">License</a>
</p>

<p align="center">
  <a href="BUILDING.md">Build guide</a> ·
  <a href="docs/ARCHITECTURE.md">Architecture</a> ·
  <a href="docs/COMPATIBILITY.md">Compatibility</a> ·
  <a href="docs/reproducibility/MATRIX.md">Reproducibility matrix</a> ·
  <a href="docs/LIMITATIONS.md">Known limitations</a>
</p>

## Overview

Guampy runs a native Linux container stack on rooted Android hardware. It uses the Android device's Linux kernel and integrates Docker Engine (Moby), containerd, the `runc-guamp` OCI runtime, and `guamp-netd` for namespace-aware networking and port publication.

Current pre-release: [v0.1.0-alpha.4](https://github.com/Niximkk/guampy/releases/tag/v0.1.0-alpha.4) — planning and host-fixture simulation only.

**Deployment notice:** read-only alpha.4 investigation found that the historical
alpha.3 boot image is 118,956,032 bytes, larger than the reference device's
observed 96 MiB boot partition. Do not flash that image to the observed
partition. Successful host build and repack checks did not establish deployment
compatibility. Alpha.4 remains an unpublished planning and fixture-simulation
release candidate; see [deployment limitations](docs/LIMITATIONS.md).

The validated reference profile is one Motorola Moto G9 Play (`guamp`) running Android 11 on ARM64. Guampy is a device-specific infrastructure project, not a general Android compatibility layer.

### How Guampy differs

Guampy runs Linux processes directly on Android's host kernel and integrates with Android boot, namespaces, cgroups, and networking. Termux provides an Android terminal and user-space environment; PRoot-based setups emulate parts of a Linux filesystem and process view in user space; virtual machines run a guest operating system behind a virtualization boundary. Guampy instead provides a native container host and requires root plus compatible device-specific kernel and vendor support. This describes the architecture, not a performance comparison.

## Key features

- Docker Engine, containerd, and `runc-guamp` integrated with Android-specific kernel and runtime adaptations.
- Magisk-managed startup and service recovery, with isolated runtime namespaces.
- Persistent OverlayFS-backed container storage.
- `guamp-netd` TCP/UDP publication on WLAN and loopback, with optional Tailscale interface integration.
- Automatic Docker port publication that respects explicitly configured bind addresses.
- Explicit configuration for publishing native Android host services.
- Optional native Bash and GNU Readline SSH administration, with persistent shell state and one explicitly configured UID 0 login alias.
- Optional Tailscale route reconciliation, including automatic WLAN subnet discovery or an explicit manual route list.
- Android `AID_INET` (GID 3003) support for affected non-root socket users, while SELinux remains Enforcing.

## Architecture

```mermaid
flowchart TB
  subgraph Android["Android 11 ARM64 host"]
    Kernel["Device kernel with Guampy configuration"]
    Magisk["Magisk service supervisors"]
    Netd["guamp-netd"]
    Dropbear["Native Dropbear SSH"]
    Bash["Optional Bash and GNU Readline session"]
    WLAN["WLAN and loopback interfaces"]
    Kernel --> Magisk
    Magisk --> Netd
    Magisk --> Dropbear
    Dropbear --> Bash
    Netd --> WLAN
  end

  subgraph Runtime["Isolated Docker runtime namespaces"]
    Engine["Docker Engine / Moby"]
    Containerd["containerd"]
    Runc["runc-guamp"]
    Containers["Containers and their namespaces"]
    Engine --> Containerd --> Runc --> Containers
  end

  Magisk --> Engine
  Engine <-->|"Docker API and events"| Netd
  Netd -->|"Explicit host-service publication"| Dropbear

  subgraph Tailnet["Optional Tailscale network namespace"]
    Tailscaled["Tailscale"]
    Tailscale0["tailscale0"]
    Tailscaled --> Tailscale0
  end
  Netd -.->|"Optional namespace-aware publication"| Tailscale0
```

Tailscale is optional. Without it, Docker and WLAN/loopback publication continue to operate. The Android host-service path is configured explicitly; native services are not published automatically.

## Technology stack

### Core

<p>
  <img src="https://img.shields.io/badge/Android-3DDC84?style=flat-square&logo=android&logoColor=white" alt="Android" />
  <img src="https://img.shields.io/badge/Linux-FCC624?style=flat-square&logo=linux&logoColor=111111" alt="Linux" />
  <img src="https://img.shields.io/badge/Docker-2496ED?style=flat-square&logo=docker&logoColor=white" alt="Docker" />
  <img src="https://img.shields.io/badge/Go-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go" />
  <img src="https://img.shields.io/badge/C-A8B9CC?style=flat-square&logo=c&logoColor=111111" alt="C" />
  <img src="https://img.shields.io/badge/LLVM%20%2F%20Clang-262D3A?style=flat-square&logo=llvm&logoColor=white" alt="LLVM and Clang" />
  <img src="https://img.shields.io/badge/Magisk-00AF9C?style=flat-square&logo=magisk&logoColor=white" alt="Magisk" />
  <img src="https://img.shields.io/badge/containerd-575757?style=flat-square&logo=containerd&logoColor=white" alt="containerd" />
  <img src="https://img.shields.io/badge/runc-30363d?style=flat-square" alt="runc" />
  <img src="https://img.shields.io/badge/Shell-30363d?style=flat-square&logo=gnubash&logoColor=white" alt="Shell" />
</p>

### Optional integrations

<p>
  <img src="https://img.shields.io/badge/Tailscale-242424?style=flat-square&logo=tailscale&logoColor=white" alt="Tailscale" />
  <img src="https://img.shields.io/badge/Pi--hole-96060C?style=flat-square&logo=pihole&logoColor=white" alt="Pi-hole" />
  <img src="https://img.shields.io/badge/Portainer-13BEF9?style=flat-square&logo=portainer&logoColor=white" alt="Portainer" />
</p>

These badges use the projects' Simple Icons through Shields.io. `runc` is shown as a text badge because a distinct official runc logo is not used here.

## Compatibility and requirements

- Validated device profile: Motorola Moto G9 Play (`guamp`), Android 11, ARM64, kernel release `4.19.157-perf+`.
- Root access, a compatible kernel configuration, matching vendor modules and firmware, device-appropriate SELinux policy, cgroup layout, and boot integration are required.
- Other Android devices are not currently validated and may require separate kernel, vendor, SELinux, and boot work.
- Portainer is optional. Its HTTP endpoint is unencrypted; restrict it to a trusted network or use a separately configured TLS proxy.

There is no universal kernel image or one-click installer. Firmware, boot images, private trust inputs, credentials, and Tailscale state are not included. Alpha.4 deployment tooling is under development; its real device apply and recovery paths are disabled.

## Getting started

Start with the [installation workflow](docs/INSTALLATION.md), [compatibility notes](docs/COMPATIBILITY.md), and alpha.4 [assisted deployment guide](docs/DEPLOYMENT.md). Confirm exact device and firmware provenance before preparing artifacts. Build and inventory operations are host-side or read-only; real device deployment and recovery are blocked pending firmware and recovery evidence.

For host setup, use `./scripts/guampy help` and `./scripts/guampy preflight --full-build`. Device inventory is opt-in: `./scripts/guampy doctor --json --adb /path/to/adb`.

Optional Compose examples are in [`examples/stacks/`](examples/stacks/). Pi-hole and Tailscale require user-supplied configuration. Do not commit credentials or device state.

## Build from source

The [build guide](BUILDING.md) documents prerequisites and the canonical workflow. After copying `config/build-all.example.json` outside the checkout and setting the private, firmware-matched `base_boot` and `vintf_matrix` inputs, inspect and run `./scripts/guampy build all --config /path/to/private-config.json [--dry-run]`. The orchestrator delegates to the existing component scripts, records stage checksums and logs in the configured external workspace, and never accesses a device. The scripts do not install, flash, or reboot a phone.

For a quick host-only `guamp-netd` check and build from the repository root:

```sh
go -C networking/guamp-netd test -count=1 ./...
./scripts/build-guamp-netd.sh
```

The full kernel and runtime procedures have additional toolchain and device-profile requirements; follow `BUILDING.md` rather than treating this short command as a complete installation.

## Validation status

The current evidence is specific to the reference device profile. After reboot, the installed implementation recovered services. Startup before first unlock is unproven because no pre-unlock validation was performed.

On 2026-12-29, a WLAN IPv4 address change made in Android Settings was validated without manually restarting services: ICMP had 4/4 replies; TCP ports 53, 8022, 8080, and 9000 were reachable; Portainer returned HTTP 200; Pi-hole Web returned HTTP 302 followed by HTTP 200; and Pi-hole DNS resolved A and AAAA records.

The WLAN address-change test alone does not establish SSH authentication, removal of listeners bound to the previous address, DNS transport over IPv6, exit-node forwarding, or subnet routing. Separate SSH checks are summarized below and in the [validation matrix](docs/reproducibility/MATRIX.md). Switching between different WLAN networks remains unvalidated. See [known limitations](docs/LIMITATIONS.md) for the complete boundary.

The optional Bash/Readline SSH shell and configurable administrative alias were installed and tested on the reference Moto G9 Play. Public-key logins for the configured alias and `root`, interactive editing/history, terminal resizing, Docker/Compose, remote commands, and SCP passed. An incorrect password and unknown username were rejected; the operator separately validated successful password authentication with Windows OpenSSH while disabling public-key authentication. Pi-hole DNS over UDP and TCP also passed via WLAN. The operator reports SSH access through Tailscale from a mobile phone outside the local network; this is not independent validation of remote DNS, exit-node forwarding, or subnet routing. See the [validation matrix](docs/reproducibility/MATRIX.md) for the scope and evidence.

## Documentation

- [Architecture](docs/ARCHITECTURE.md)
- [Build prerequisites and procedure](BUILDING.md)
- [Compatibility and vendor modules](docs/COMPATIBILITY.md)
- [Installation workflow](docs/INSTALLATION.md)
- [Deployment and operational notes](docs/DEPLOYMENT.md)
- [Native SSH administration](networking/guamp-netd/deploy/ssh/README.md)
- [TCP/UDP and Tailscale publication](networking/guamp-netd/PORT_PUBLISHING.md)
- [Reproducibility matrix](docs/reproducibility/MATRIX.md)
- [Recovery](docs/RECOVERY.md)
- [Known limitations and troubleshooting](docs/LIMITATIONS.md)
- [Upstream sources and attribution](docs/UPSTREAM.md)
- [Licensing and notices](NOTICE)

## Contributing

Read the [contribution guide](CONTRIBUTING.md) before proposing changes. Community standards, vulnerability reporting, and user support are covered by the [Code of Conduct](CODE_OF_CONDUCT.md), [security policy](SECURITY.md), and [support guide](SUPPORT.md). See [`AGENTS.md`](AGENTS.md) for repository-specific coding-agent instructions.

## License and acknowledgments

The repository's original Guampy code is licensed under [Apache-2.0](LICENSE). Upstream-derived patches and third-party components retain their applicable licenses and notices; review [`NOTICE`](NOTICE) and [`docs/UPSTREAM.md`](docs/UPSTREAM.md) before redistributing combined artifacts. Guampy builds on Android, Linux, Moby/Docker, containerd, runc, Magisk, Go, LLVM/Clang, and the Motorola and Qualcomm sources listed in the upstream documentation.
