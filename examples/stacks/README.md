# Optional application stacks

These Compose files are project templates, not part of Guampy's managed
runtime. Set every image variable to an operator-verified version and digest.
Provide secrets through a private deployment environment and do not commit a
populated `.env` file.

The Pi-hole example requests Android `AID_INET` (GID 3003) for accounts that
need network socket access under `CONFIG_ANDROID_PARANOID_NETWORK`. It keeps
persistent volumes and shows explicit WLAN, loopback, and optional tailnet
publication for its web and DNS ports.

The Tailscale example is an optional provider in its own network namespace. It
requires `/dev/net/tun`, network capabilities, persistent state, and GID 3003.
`guamp-netd` can reconcile automatically discovered WLAN subnet routes or use a
manual list from the private `guamp-netd` configuration. Exit-node advertisement
is preserved by route reconciliation. New route approval remains a tailnet
policy/admin action unless `autoApprovers` permits it.

Wildcard Docker port mappings are published dynamically by `guamp-netd` when
the Tailscale provider is configured. Explicit Docker bind addresses retain
their scope; for example, a localhost-only mapping is not widened to the
tailnet. Services that do not use Docker `ports` can use the interface labels
documented in `networking/guamp-netd/PORT_PUBLISHING.md`.

The Snowflake template reflects settings observed on the installed container,
but its original Compose source was not recovered. The Portainer template uses
the Docker socket and a persistent data volume. Its original image tag is
unknown, so it requires an operator-supplied verified image reference. Its
wildcard port mapping demonstrates automatic Docker-port publication; set
`PORTAINER_BIND` to a specific address when a narrower Docker bind is wanted.
