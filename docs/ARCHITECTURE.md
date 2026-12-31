# Architecture and verified behavior

```mermaid
flowchart TD
  A[Android ARM64 / SELinux Enforcing] --> B[Magisk service supervisors]
  B --> C[Private mount and network namespaces]
  C --> D[Docker Engine / Moby]
  D --> E[containerd]
  E --> F[runc-guamp OCI runtime]
  F --> G[Container namespaces and persistent storage]
  D --> H[guamp-netd]
  H --> I[Dynamic TCP/UDP publication]
  I --> J[wlan0 and loopback]
  I --> K[Optional Tailscale namespace]
  H --> L[Explicit Android host-service targets]
  B --> M[Native Dropbear]
  M --> N[Optional native Bash and Readline session]
  M --> L
```

The installed implementation is the functional reference for the current
reproducibility work. The original device's kernel and Android environment are
platform inputs; this repository does not claim that every device can run the
same deployment.

For build/bootstrap order and prerequisites, start at the root
[`BUILDING.md`](../BUILDING.md). The compatibility checker reads the profile
at [`devices/motorola/guamp/profile.json`](../devices/motorola/guamp/profile.json);
its unknown results require device-owner review rather than inferred support.

## Runtime and isolation

Magisk service scripts supervise Docker, containerd, `guamp-netd`, and native
Dropbear. Docker and containerd run in isolated mount and network namespaces;
`guamp-netd` reconciles links, routes, firewall state, and listeners against
current process and namespace identities. The supervisor recovers runtime and
container services after reboot. The controlled cold-boot test confirmed
recovery after the user manually unlocked the device to enable ADB. It did not
verify startup before the first unlock.

Persistent Docker data, named volumes, Tailscale state, and SSH credentials
remain on-device and are not part of public artifacts. The installed system
retained them through the observed reboot. SELinux was Enforcing during that
validation.

The SSH shell integration builds Dropbear with one optional, explicitly
configured username alias in addition to `root`. Both resolve to UID/GID 0
and share the existing password verifier and authorized-key configuration.
The alias is not a separate Linux account. Its native Android launcher starts
Bash/Readline with a persistent home; `root` retains the Android shell for
recovery. Shell defaults are copied only when missing. On the reference Moto
G9 Play, alias/root public-key login, unknown-user rejection, incorrect
password rejection, interactive Bash, history, Readline search/completion,
resize, Docker/Compose, remote commands, and SCP were exercised. The operator
also manually validated successful password authentication with Windows
OpenSSH while public-key authentication was disabled. This is operator-reported
hardware evidence, not an independently automated test. The protected backup
comparison confirmed that the host key, authorized key, and password verifier
were unchanged.

## Networking and publication

`guamp-netd` publishes TCP and UDP dynamically on WLAN, loopback, and an
optional Tailscale interface. It watches Docker metadata and events, handles
wildcard Docker port mappings, preserves explicit bind scope, and closes
listeners when containers or namespaces are replaced. Native Android services
are published only by explicit loopback-target configuration. The installed
Dropbear listener targets Android loopback, so it does not depend on WLAN or a
container address.

Tailscale runs in its own container network namespace when configured as a
provider. The integration is optional; without Tailscale the other configured
interfaces continue to work. `tailscale_routes` supports automatic WLAN-prefix
discovery and manual route lists. Route reconciliation retains exit-node
advertisement and removes stale automatic prefixes. Route approval is still a
tailnet policy/admin concern.

Android `CONFIG_ANDROID_PARANOID_NETWORK` can restrict socket access for
non-root users. The deployment accounts for Android `AID_INET` (GID 3003),
including supplementary group configuration where an image drops privileges.
SELinux remains Enforcing; the Magisk compatibility patch and runtime policy
adjustments are documented separately.

## Validation boundary

The existing runtime was left in place during SSH deployment. The reference
device kept its four expected containers running, Tailscale reported its self
node online, Portainer and Pi-hole Web responded over WLAN, and Pi-hole DNS A
and AAAA queries succeeded over UDP and TCP. SELinux remained Enforcing.
The operator reports SSH access through Tailscale from a mobile phone outside
the local network; this is not independent validation. Remote DNS, real
exit-node traffic, and subnet forwarding on the destination WLAN remain
pending and are not inferred from WLAN tests.
