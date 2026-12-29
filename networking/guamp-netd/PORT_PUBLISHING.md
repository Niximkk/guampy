# Guampy port publication

`guamp-netd` publishes container ports through namespace-aware TCP and UDP proxies.
The Docker socket is never published. All tailnet publication is owned by
`guamp-netd`.

## Interfaces and Docker ports

The interface-label publisher resolves interface addresses on every
reconciliation. `wlan0` and `lo` work without Tailscale. `tailscale0` is
optional and becomes active when `guamp-netd` finds a configured Tailscale namespace
provider or a native Tailscale interface in Android's network namespace. If
Tailscale is absent, WLAN and loopback publication continue normally.

Set `net.guamp.network-namespace: "tailscale0"` on a containerized Tailscale
provider. `guamp-netd` opens tailnet listeners in that provider's current network
namespace and closes them when the provider namespace is replaced or removed.
Docker `ports` mappings with wildcard binds are published automatically on
available configured interfaces. Explicit Docker bind addresses retain their
scope: a localhost-only mapping is never widened to WLAN or tailnet. Interface
labels can additionally publish a port that is not present in Docker's port
map.

```yaml
services:
  app:
    image: example/app:arm64
    ports:
      - "9000:9000"
    labels:
      net.guamp.publish.tcp.interface: "wlan0:9000:9000,lo:9000:9000,tailscale0:9000:9000"
      net.guamp.publish.udp.interface: "wlan0:5353:5353,lo:5353:5353,tailscale0:5353:5353"
```

The label syntax is `INTERFACE:HOST_PORT:CONTAINER_PORT`, with comma-separated
entries and no spaces. `wlan0` follows its current private IPv4 address. `lo`
publishes on IPv4 and IPv6 loopback. `tailscale0` follows its current Tailscale
IPv4 and IPv6 addresses. Reconciliation updates destinations after container
recreation and removes listeners attached to replaced network namespaces.

## Native Android services

Host services are published only when explicitly listed in `host_services` in
the `guamp-netd` configuration. They support TCP or UDP and only accept
loopback targets, so publication does not depend on WLAN or container IPs.

```json
"host_services": [
  {
    "interface": "tailscale0",
    "protocol": "tcp",
    "host_port": 8022,
    "target_host": "127.0.0.1",
    "target_port": 8022
  }
]
```

This is how native Dropbear is published to the tailnet. Host services are not
discovered or exposed automatically.

## Tailscale route configuration

The optional `tailscale_routes` setting supports `automatic`, which tracks the
current IPv4 prefix on Android `wlan0`, and `manual`, which announces only the
configured prefixes. A manual installation must supply its own subnet values;
there is no project default. Route reconciliation preserves the configured
exit-node advertisement and withdraws obsolete automatically discovered WLAN
prefixes. New routes still need tailnet approval unless policy `autoApprovers`
explicitly approves them.

```json
"tailscale_routes": {
  "mode": "manual",
  "subnets": ["<installation-prefix>"]
}
```

The Tailscale integration is optional. Without the provider or native
interface, the daemon continues publishing other configured interfaces and
does not add a runtime dependency on Tailscale.

## Legacy IP labels

The original IP labels remain supported:

```yaml
labels:
  net.guamp.publish.tcp: "10.23.42.53:53:53,10.23.42.53:8081:80"
  net.guamp.publish.udp: "10.23.42.53:53:53"
```

If a legacy private address is no longer assigned, `guamp-netd` follows the current
private IPv4 address on `wlan0`; `preserve_loopback_bindings` can retain
`127.0.0.1` and `::1`. Wildcard Docker mappings are limited to configured
loopback and private WLAN addresses. WAN publication is disabled by default.

## Validation record

Internal tests on the installed implementation covered dynamic Portainer and
Pi-hole Web publication, DNS over TCP and UDP on both tailnet address families,
native Android SSH through loopback, wildcard Docker ports, explicit-bind
scope, provider absence and recovery, container recreation, Tailscale namespace
recreation, simulated WLAN-prefix changes, and listener cleanup. The existing
volumes, Tailscale authentication, exit-node advertisement, manual route
configuration, and SELinux Enforcing state were observed across a controlled
cold boot. The device had been manually unlocked to make ADB available, so
startup before the first unlock is not established.

External peer access, actual exit-node traffic, and subnet forwarding on the
installation's destination WLAN remain pending. Internal namespace checks do
not count as external tailnet validation. Manual subnet routing must be tested
on the network it names and after tailnet route approval.
