package main

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

const (
	GUAMPTCPPublishLabel          = "net.guamp.publish.tcp"
	GUAMPUDPPublishLabel          = "net.guamp.publish.udp"
	GUAMPTCPInterfacePublishLabel = "net.guamp.publish.tcp.interface"
	GUAMPUDPInterfacePublishLabel = "net.guamp.publish.udp.interface"
	GUAMPNetworkNamespaceLabel    = "net.guamp.network-namespace"
)

type GUAMPTCPDeclaration struct {
	HostIP        string
	HostInterface string
	HostPort      uint16
	ContainerPort uint16
}

// ParseGUAMPInterfaceDeclarations parses interface:host-port:container-port
// entries. Only loopback, wlan0, and the optional tailscale0 interface are
// allowed. wlan0 and tailscale0 addresses are resolved on every reconciliation.
func ParseGUAMPInterfaceDeclarations(value, protocol string) ([]GUAMPTCPDeclaration, error) {
	if value == "" || strings.TrimSpace(value) != value {
		return nil, fmt.Errorf("expected interface:HOST_PORT:CONTAINER_PORT")
	}
	protocol = strings.ToLower(protocol)
	if protocol != "tcp" && protocol != "udp" {
		return nil, fmt.Errorf("unsupported publication protocol %q", protocol)
	}
	parsePort := func(raw string) (uint16, error) {
		port, err := strconv.ParseUint(raw, 10, 16)
		if err != nil || port == 0 || strconv.FormatUint(port, 10) != raw {
			return 0, fmt.Errorf("invalid %s port %q", strings.ToUpper(protocol), raw)
		}
		return uint16(port), nil
	}
	parts := strings.Split(value, ",")
	result := make([]GUAMPTCPDeclaration, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for index, part := range parts {
		fields := strings.Split(part, ":")
		if len(fields) != 3 || strings.TrimSpace(part) != part || !isSupportedPublicationInterface(fields[0]) {
			return nil, fmt.Errorf("publication %d: interface must be wlan0, lo, or tailscale0", index+1)
		}
		hostPort, err := parsePort(fields[1])
		if err != nil {
			return nil, err
		}
		containerPort, err := parsePort(fields[2])
		if err != nil {
			return nil, err
		}
		key := fields[0] + ":" + strconv.Itoa(int(hostPort))
		if _, ok := seen[key]; ok {
			return nil, fmt.Errorf("duplicate interface host binding %s", key)
		}
		seen[key] = struct{}{}
		result = append(result, GUAMPTCPDeclaration{HostInterface: fields[0], HostPort: hostPort, ContainerPort: containerPort})
	}
	return result, nil
}

func isSupportedPublicationInterface(name string) bool {
	return name == "wlan0" || name == "lo" || name == "tailscale0"
}

// ParseGUAMPDeclaration parses one complete TCP or UDP publication.
// Wildcards, IPv6, whitespace, lists and non-canonical ports are rejected.
func ParseGUAMPDeclaration(value, protocol string) (GUAMPTCPDeclaration, error) {
	var declaration GUAMPTCPDeclaration
	protocol = strings.ToLower(protocol)
	if protocol != "tcp" && protocol != "udp" {
		return declaration, fmt.Errorf("unsupported publication protocol %q", protocol)
	}
	if value == "" || strings.TrimSpace(value) != value || strings.Count(value, ":") != 2 {
		return declaration, fmt.Errorf("expected HOST_IP:HOST_PORT:CONTAINER_PORT")
	}
	parts := strings.Split(value, ":")
	host, err := netip.ParseAddr(parts[0])
	if err != nil || !host.Is4() || host.IsUnspecified() || host.IsMulticast() || (!host.IsLoopback() && !host.IsPrivate()) || host.String() != parts[0] {
		return declaration, fmt.Errorf("invalid or unsupported IPv4 host address %q", parts[0])
	}
	parsePort := func(raw string) (uint16, error) {
		value, err := strconv.ParseUint(raw, 10, 16)
		if err != nil || value == 0 || strconv.FormatUint(value, 10) != raw {
			return 0, fmt.Errorf("invalid %s port %q", strings.ToUpper(protocol), raw)
		}
		return uint16(value), nil
	}
	hostPort, err := parsePort(parts[1])
	if err != nil {
		return declaration, fmt.Errorf("invalid host port: %w", err)
	}
	containerPort, err := parsePort(parts[2])
	if err != nil {
		return declaration, fmt.Errorf("invalid container port: %w", err)
	}
	return GUAMPTCPDeclaration{HostIP: host.String(), HostPort: hostPort, ContainerPort: containerPort}, nil
}

// ParseGUAMPDeclarations parses one or more comma-separated publications.
// The single-publication syntax remains valid and unchanged.
func ParseGUAMPDeclarations(value, protocol string) ([]GUAMPTCPDeclaration, error) {
	if value == "" {
		return nil, fmt.Errorf("expected at least one HOST_IP:HOST_PORT:CONTAINER_PORT")
	}

	parts := strings.Split(value, ",")
	declarations := make([]GUAMPTCPDeclaration, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for index, part := range parts {
		declaration, err := ParseGUAMPDeclaration(part, protocol)
		if err != nil {
			return nil, fmt.Errorf("publication %d: %w", index+1, err)
		}
		key := declaration.HostIP + ":" + strconv.Itoa(int(declaration.HostPort))
		if _, duplicate := seen[key]; duplicate {
			return nil, fmt.Errorf("duplicate %s host binding %s", strings.ToUpper(protocol), key)
		}
		seen[key] = struct{}{}
		declarations = append(declarations, declaration)
	}
	return declarations, nil
}

func ParseGUAMPTCPDeclaration(value string) (GUAMPTCPDeclaration, error) {
	return ParseGUAMPDeclaration(value, "tcp")
}

func ParseGUAMPUDPDeclaration(value string) (GUAMPTCPDeclaration, error) {
	return ParseGUAMPDeclaration(value, "udp")
}
