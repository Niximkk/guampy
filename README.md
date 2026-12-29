# Guampy

**Native Docker infrastructure for Android devices.**

Guampy assembles a native Linux container host on rooted Android hardware. The first validated target is the Motorola Moto G9 Play (`guamp`), Android 11, ARM64. The project name honors that original device codename; future device support is intended, but each device needs its own validation and may require kernel or vendor adaptations.

The runtime uses Docker Engine (Moby), containerd, and runc with Android-specific compatibility patches, a custom kernel configuration, Magisk boot integration, and `guamp-netd` for VETH, routing, NAT, and dynamic TCP/UDP listeners. The system runs Linux processes directly on Android. It does not use Termux, PRoot, or a virtual machine.

## Implemented and validated

- Native ARM64 Docker Engine execution and OCI containers.
- Custom Linux kernel integration for the Android device.
- Isolated network and mount namespaces, with cgroups and resource limits.
- Persistent OverlayFS-backed container storage.
- TCP and UDP publishing bound to changing network interface addresses.
- Hardware validation of WLAN IPv4 address reconciliation for tested services:
  ICMP, TCP reachability, Portainer HTTP, Pi-hole Web, and Pi-hole DNS A/AAAA
  record resolution (2026-12-29).
- Magisk boot integration and automatic service recovery.
- Native SSH access through Dropbear.
- Portainer compatibility (optional; Portainer HTTP has no transport encryption).
- Android `AID_INET` / supplementary GID 3003 compatibility for non-root socket users.
- SELinux remained Enforcing during validation.
- Services recovered automatically after a controlled cold boot. The device
  was manually unlocked to enable ADB, so startup before first unlock was not
  established.

These are device-specific results, not a compatibility promise for arbitrary Android phones. Root access and a compatible kernel are required. Portainer and application containers are optional. Switching between WLAN networks, prolonged stability, SSH authentication, DNS transport over IPv6, external tailnet peer access, exit-node forwarding, subnet routing, SFTP, mDNS, and power-on from charger mode are not claimed as complete.

## Architecture

```mermaid
flowchart TD
  A[Android 11 ARM64 host] --> B[Linux kernel with Guampy config]
  B --> C[Magisk boot supervisor]
  C --> D[containerd]
  C --> E[Docker Engine / Moby]
  E --> F[runc OCI runtime]
  F --> G[Containers with mount and network namespaces]
  G --> H[OverlayFS persistent data]
  E --> I[guamp-netd]
  I --> J[VETH, routing and NAT]
  I --> K[TCP / UDP interface listeners]
  C --> L[Dropbear SSH]
```

## Requirements

- Rooted Motorola Moto G9 Play (`guamp`) with Android 11 and ARM64 for the validated device profile.
- A kernel built for that device with the options in `kernel/configs/guamp-arm64.config`, plus device vendor modules and compatible boot integration.
- Magisk and a writable persistent data location.
- Linux build host, Git, Go, C toolchain, make, patch, and the pinned Android NDK for Dropbear.
- For other devices: identify the kernel source/revision, device tree, vendor modules, SELinux policy, cgroup layout, and boot integration independently.

No universal kernel image or one-click installer is provided here.

## Quick start: network daemon tests and build

From the repository root:

```sh
go -C networking/guamp-netd test -count=1 ./...
go -C networking/guamp-netd test -race -count=1 ./...
go -C networking/guamp-netd vet ./...
./scripts/build-guamp-netd.sh
```

The build writes an ARM64 Linux binary under `build/`; it does not install anything on a phone. Runtime and kernel patches require their exact upstream source revisions listed in `docs/UPSTREAM.md`. The kernel build helper applies its patch idempotently and checks the source commit.

## Build and deployment guides

- [Build prerequisites and verified kernel procedure](BUILDING.md)
- [Architecture and runtime details](docs/ARCHITECTURE.md)
- [Compatibility and vendor modules](docs/COMPATIBILITY.md)
- [Installation status](docs/INSTALLATION.md)
- [Recovery notes](docs/RECOVERY.md)
- [Reproducibility blockers](docs/reproducibility/BLOCKERS.md)
- [Component reproducibility matrix](docs/reproducibility/MATRIX.md)
- [Deployment notes](docs/DEPLOYMENT.md)
- [TCP/UDP publishing](networking/guamp-netd/PORT_PUBLISHING.md)
- [Known limits and troubleshooting](docs/LIMITATIONS.md)
- [Licenses and attribution](NOTICE)

The included Magisk and SSH scripts are reference integration from the first device. Review each script and paths before deployment. Do not run setup scripts against a working device without a maintenance plan and backups.

## Example applications

Optional Compose examples are in [`examples/stacks/`](examples/stacks/). Pi-hole and Tailscale require user-supplied configuration. No credentials or Tailscale state are included. Portainer is optional, and its HTTP endpoint must only be exposed on a trusted network or protected by a separate TLS reverse proxy.

## Compatibility names

`guamp` remains the Moto G9 Play codename. `guamp-netd`, `runc-guamp`, and Docker labels under `net.guamp.*` are retained for compatibility. The public project name is Guampy; those internal names are not aliases for a universal Android API.
