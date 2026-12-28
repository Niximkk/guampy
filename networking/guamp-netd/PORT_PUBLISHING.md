# GUAMP port publication

GUAMP publishes a container port through a namespace-aware TCP or UDP proxy.
Do not add Docker `ports` for the same binding. The Docker socket is never
published.

## Interface labels

Use interface labels for new stacks. The publisher resolves the address on
every reconciliation (five seconds by default), so DHCP changes do not require
container recreation. Only `wlan0` and `lo` are allowed; cellular, hotspot,
VETH, and wildcard publication are not.

```yaml
services:
  app:
    image: example/app:arm64
    labels:
      net.guamp.publish.tcp.interface: "wlan0:9000:9000,lo:9000:9000"
      net.guamp.publish.udp.interface: "wlan0:5353:5353,lo:5353:5353"
```

The syntax is `INTERFACE:HOST_PORT:CONTAINER_PORT`, with comma-separated
entries and no spaces. `wlan0` resolves to its current private IPv4 address.
`lo` publishes both `127.0.0.1` and `::1`. When Wi-Fi loses its address,
`wlan0` listeners are closed while loopback remains available. Old listeners
are removed after DHCP address changes; the container is not recreated.

## Legacy labels

The original IP labels remain supported, including lists:

```yaml
labels:
  net.guamp.publish.tcp: "10.23.42.53:53:53,10.23.42.53:8081:80"
  net.guamp.publish.udp: "10.23.42.53:53:53"
```

The legacy syntax is `HOST_IP:HOST_PORT:CONTAINER_PORT`. If its private host
address is no longer assigned, GUAMP follows the current private IPv4 on
`wlan0`; the configured `preserve_loopback_bindings` option also keeps
`127.0.0.1` and `::1` available. This behavior allows existing containers,
including Portainer, to survive network changes without changing immutable
Docker labels. IPv4 wildcard mappings from Docker are limited to loopback and
private `wlan0`; they never bind every host interface.

TCP and UDP may share the same address and port, while duplicate allocations
inside one protocol are rejected. Container destinations always come from a
live Docker inspection and use the existing pinned namespace dialer. The
publisher polls Docker state and events, updates destination IPs and closes
stale listeners/sessions when labels, containers, addresses, or networks
change.

Portainer's existing `10.23.42.53:9000:9000` label is preserved. Its current
instance therefore gets IPv4 LAN, `127.0.0.1`, and `::1` listeners from the
legacy compatibility path without container recreation.
