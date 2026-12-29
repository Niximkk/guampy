# Changelog

## Unreleased

- Prepared the GUAMP Android container infrastructure under the Guampy project identity.
- Exported device and runtime modifications as patches against recorded upstream revisions.
- Added host-only source, kernel, vendor-module, runtime, Magisk overlay, and staging workflows from recovered build evidence.
- Added optional tailnet-aware TCP/UDP and explicitly configured Android host-service publication to `guamp-netd`.
- Documented the validated device profile, clean-build results, and external network/startup limitations.
- Recorded hardware validation of WLAN IPv4 address reconciliation for ICMP, TCP service reachability, Portainer HTTP, and Pi-hole Web/DNS.
- Preserved `guamp-netd`, `runc-guamp` worktree provenance, and `net.guamp.*` labels for compatibility.
