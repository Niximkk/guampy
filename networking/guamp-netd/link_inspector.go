package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"sort"
	"strings"
)

type LinkInspector interface {
	Inspect(ctx context.Context) (*LinkReport, error)
}

type LinkEndpoint struct {
	Name      string   `json:"name"`
	Kind      string   `json:"kind"`
	Index     int      `json:"ifindex"`
	PeerIndex int      `json:"iflink"`
	MTU       int      `json:"mtu"`
	Flags     []string `json:"flags"`
	OperState string   `json:"operstate"`
	Addresses []string `json:"addresses,omitempty"`
}

type DefaultRoute struct {
	Gateway string `json:"gateway"`
	Device  string `json:"dev"`
}

type LinkReport struct {
	Host         *LinkEndpoint `json:"host"`
	Guest        *LinkEndpoint `json:"guest"`
	DefaultRoute *DefaultRoute `json:"default_route,omitempty"`
	Valid        bool          `json:"valid"`
	Issues       []string      `json:"issues,omitempty"`
}

type linkJSON struct {
	IfIndex   int      `json:"ifindex"`
	IfLink    int      `json:"iflink"`
	IfName    string   `json:"ifname"`
	MTU       int      `json:"mtu"`
	Flags     []string `json:"flags"`
	OperState string   `json:"operstate"`
	LinkInfo  *struct {
		InfoKind string `json:"info_kind"`
	} `json:"linkinfo"`
	LinkIndex int `json:"link_index"`
}

type addressJSON struct {
	IfName   string `json:"ifname"`
	IfIndex  int    `json:"ifindex"`
	AddrInfo []struct {
		Local     string `json:"local"`
		PrefixLen int    `json:"prefixlen"`
	} `json:"addr_info"`
}

type routeJSON struct {
	Dst     string `json:"dst"`
	Gateway string `json:"gateway"`
	Dev     string `json:"dev"`
}

type SystemLinkInspector struct {
	Host     *NetworkBackend
	Pinned   *PinnedNamespace
	Identity IdentityVerifier
	Config   *Config
}

func NewSystemLinkInspector(
	host *NetworkBackend,
	pinned *PinnedNamespace,
	identity IdentityVerifier,
	cfg *Config,
) (*SystemLinkInspector, error) {
	if host == nil || host.Executor == nil {
		return nil, fmt.Errorf("missing host backend")
	}

	if pinned == nil || pinned.File == nil {
		return nil, fmt.Errorf("missing pinned Docker namespace")
	}

	if identity == nil {
		return nil, fmt.Errorf("missing identity verifier")
	}

	if cfg == nil {
		return nil, fmt.Errorf("missing configuration")
	}

	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid configuration: %w", err)
	}

	return &SystemLinkInspector{
		Host:     host,
		Pinned:   pinned,
		Identity: identity,
		Config:   cfg,
	}, nil
}

func (i *SystemLinkInspector) verify() error {
	if i.Pinned == nil || i.Pinned.File == nil {
		return fmt.Errorf("pinned namespace unavailable")
	}

	if err := i.Identity.Verify(i.Pinned.Identity); err != nil {
		return fmt.Errorf("Docker identity verification: %w", err)
	}

	actual, err := os.Readlink(i.Pinned.Path())
	if err != nil {
		return fmt.Errorf("read pinned namespace identity: %w", err)
	}

	if actual != i.Pinned.Identity.NetworkNS {
		return fmt.Errorf(
			"pinned namespace mismatch: expected %s, got %s",
			i.Pinned.Identity.NetworkNS,
			actual,
		)
	}

	return nil
}

func (i *SystemLinkInspector) Inspect(
	ctx context.Context,
) (*LinkReport, error) {
	if i == nil || i.Host == nil ||
		i.Pinned == nil || i.Config == nil ||
		i.Identity == nil {
		return nil, fmt.Errorf("incomplete link inspector")
	}

	if err := i.verify(); err != nil {
		return nil, err
	}

	guestBackend, err := NewNamespaceNetworkBackend(
		i.Host.Executor,
		i.Pinned.Path(),
		i.Config.BusyBox,
	)
	if err != nil {
		return nil, fmt.Errorf("create guest backend: %w", err)
	}

	host, err := inspectEndpoint(
		ctx,
		i.Host,
		i.Config.Uplink.HostInterface,
	)
	if err != nil {
		if verifyErr := i.verify(); verifyErr != nil {
			return nil, verifyErr
		}
		return nil, fmt.Errorf("inspect host interface: %w", err)
	}

	if err := i.verify(); err != nil {
		return nil, err
	}

	guest, err := inspectEndpoint(
		ctx,
		guestBackend,
		i.Config.Uplink.GuestInterface,
	)
	if err != nil {
		if verifyErr := i.verify(); verifyErr != nil {
			return nil, verifyErr
		}
		return nil, fmt.Errorf("inspect guest interface: %w", err)
	}

	if err := i.verify(); err != nil {
		return nil, err
	}

	report := &LinkReport{
		Host:  host,
		Guest: guest,
		Valid: true,
	}

	addIssue := func(format string, args ...any) {
		report.Valid = false
		report.Issues = append(
			report.Issues,
			fmt.Sprintf(format, args...),
		)
	}

	if host.PeerIndex != guest.Index {
		addIssue(
			"host iflink %d does not match guest ifindex %d",
			host.PeerIndex,
			guest.Index,
		)
	}
	if err := ValidateVethPair(host, guest, i.Config.Uplink.HostInterface, i.Config.Uplink.GuestInterface); err != nil {
		addIssue("VETH pair validation: %v", err)
	}

	if guest.PeerIndex != host.Index {
		addIssue(
			"guest iflink %d does not match host ifindex %d",
			guest.PeerIndex,
			host.Index,
		)
	}

	if host.MTU != guest.MTU {
		addIssue(
			"MTU mismatch: host=%d guest=%d",
			host.MTU,
			guest.MTU,
		)
	}

	for _, endpoint := range []*LinkEndpoint{host, guest} {
		if !containsFlag(endpoint.Flags, "UP") {
			addIssue("%s is not administratively UP", endpoint.Name)
		}

		if endpoint.OperState != "UP" {
			addIssue(
				"%s operational state is %s",
				endpoint.Name,
				endpoint.OperState,
			)
		}
	}

	expectedHost, _ := netip.ParsePrefix(i.Config.Uplink.HostAddress)
	expectedGuest, _ := netip.ParsePrefix(i.Config.Uplink.GuestAddress)

	if !containsAddress(host.Addresses, expectedHost) {
		addIssue(
			"host address mismatch: expected %s",
			expectedHost,
		)
	}

	if !containsAddress(guest.Addresses, expectedGuest) {
		addIssue(
			"guest address mismatch: expected %s",
			expectedGuest,
		)
	}

	if err := i.verify(); err != nil {
		return nil, err
	}

	route, err := inspectDefaultRoute(ctx, guestBackend, i.Config.Uplink.GuestInterface)
	if err != nil {
		if verifyErr := i.verify(); verifyErr != nil {
			return nil, verifyErr
		}
		addIssue("inspect guest default route: %v", err)
	} else {
		report.DefaultRoute = route

		if route.Gateway != expectedHost.Addr().String() {
			addIssue(
				"guest default gateway mismatch: expected %s, got %s",
				expectedHost.Addr(),
				route.Gateway,
			)
		}

		if route.Device != i.Config.Uplink.GuestInterface {
			addIssue(
				"guest default route device mismatch: expected %s, got %s",
				i.Config.Uplink.GuestInterface,
				route.Device,
			)
		}
	}

	if err := i.verify(); err != nil {
		return nil, err
	}

	sort.Strings(report.Issues)

	return report, nil
}

func inspectEndpoint(
	ctx context.Context,
	backend *NetworkBackend,
	name string,
) (*LinkEndpoint, error) {
	output, err := backend.Run(
		ctx,
		"ip",
		"-j", "-d", "link", "show", "dev", name,
	)
	if err != nil {
		return nil, err
	}

	var links []linkJSON

	if err := json.Unmarshal([]byte(output), &links); err != nil {
		return nil, fmt.Errorf("decode link JSON: %w", err)
	}

	if len(links) != 1 {
		return nil, fmt.Errorf(
			"expected one interface, got %d",
			len(links),
		)
	}

	link := links[0]

	if link.IfLink != 0 && link.LinkIndex != 0 &&
		link.IfLink != link.LinkIndex {
		return nil, fmt.Errorf("conflicting VETH peer indexes")
	}

	if link.IfLink == 0 {
		link.IfLink = link.LinkIndex
	}

	if link.IfName != name ||
		link.IfIndex <= 0 ||
		link.IfLink <= 0 ||
		link.MTU <= 0 {
		return nil, fmt.Errorf("invalid interface metadata")
	}

	if link.LinkInfo == nil || link.LinkInfo.InfoKind != "veth" {
		return nil, fmt.Errorf("%s is not a VETH interface", name)
	}

	output, err = backend.Run(
		ctx,
		"ip",
		"-j", "addr", "show", "dev", name,
	)
	if err != nil {
		return nil, err
	}

	var addresses []addressJSON

	if err := json.Unmarshal([]byte(output), &addresses); err != nil {
		return nil, fmt.Errorf("decode address JSON: %w", err)
	}

	var addressInterface *addressJSON
	for index := range addresses {
		candidate := &addresses[index]
		if candidate.IfIndex == link.IfIndex && candidate.IfName != name {
			return nil, fmt.Errorf("address/interface identity mismatch: ifindex %d belongs to %q, expected %q", candidate.IfIndex, candidate.IfName, name)
		}
		if candidate.IfName != name {
			continue
		}
		if addressInterface != nil {
			return nil, fmt.Errorf("duplicate address interface %q", name)
		}
		addressInterface = candidate
	}
	if addressInterface == nil {
		return nil, fmt.Errorf("address interface %q not found", name)
	}
	if addressInterface.IfIndex != link.IfIndex {
		return nil, fmt.Errorf("address/interface identity mismatch: %s ifindex=%d link ifindex=%d", name, addressInterface.IfIndex, link.IfIndex)
	}

	endpoint := &LinkEndpoint{
		Name:      name,
		Kind:      link.LinkInfo.InfoKind,
		Index:     link.IfIndex,
		PeerIndex: link.IfLink,
		MTU:       link.MTU,
		Flags:     link.Flags,
		OperState: link.OperState,
	}

	for _, addr := range addressInterface.AddrInfo {
		parsed, err := netip.ParseAddr(addr.Local)
		if err != nil {
			return nil, fmt.Errorf("invalid interface address")
		}

		maxBits := 128
		if parsed.Is4() {
			maxBits = 32
		}

		if addr.PrefixLen < 0 || addr.PrefixLen > maxBits {
			return nil, fmt.Errorf("invalid address prefix length")
		}

		endpoint.Addresses = append(
			endpoint.Addresses,
			fmt.Sprintf("%s/%d", parsed, addr.PrefixLen),
		)
	}

	sort.Strings(endpoint.Addresses)

	return endpoint, nil
}

// ValidateVethPair is shared by preflight, acquisition, and post-setup
// inspection so all paths accept the same pair topology.
func ValidateVethPair(host, guest *LinkEndpoint, hostName, guestName string) error {
	if host == nil || guest == nil {
		return fmt.Errorf("both VETH endpoints are required")
	}
	if host.Name != hostName || guest.Name != guestName {
		return fmt.Errorf("interface names mismatch: host=%q guest=%q", host.Name, guest.Name)
	}
	if host.Kind != "veth" || guest.Kind != "veth" {
		return fmt.Errorf("both endpoints must be VETH links")
	}
	if host.Index <= 0 || guest.Index <= 0 || host.Index == guest.Index ||
		host.PeerIndex != guest.Index || guest.PeerIndex != host.Index {
		return fmt.Errorf("peer indexes are not reciprocal: host=%d/%d guest=%d/%d", host.Index, host.PeerIndex, guest.Index, guest.PeerIndex)
	}
	if host.MTU <= 0 || guest.MTU <= 0 || host.MTU != guest.MTU {
		return fmt.Errorf("MTU mismatch: host=%d guest=%d", host.MTU, guest.MTU)
	}
	return nil
}

func inspectDefaultRoute(
	ctx context.Context,
	backend *NetworkBackend,
	expectedDevice ...string,
) (*DefaultRoute, error) {
	route, err := inspectOptionalDefaultRoute(ctx, backend, expectedDevice...)
	if err != nil {
		return nil, err
	}
	if route == nil {
		return nil, fmt.Errorf("no default route found")
	}
	return route, nil
}

func inspectOptionalDefaultRoute(ctx context.Context, backend *NetworkBackend, expectedDevice ...string) (*DefaultRoute, error) {
	output, err := backend.Run(
		ctx,
		"ip",
		"-j", "-4", "route", "show", "default",
	)
	if err != nil {
		return nil, err
	}

	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return nil, nil
	}

	var route routeJSON
	if strings.HasPrefix(trimmed, "[") {
		var routes []routeJSON
		if err := json.Unmarshal([]byte(trimmed), &routes); err != nil {
			return nil, fmt.Errorf("decode route JSON: %w", err)
		}
		if len(routes) == 0 {
			return nil, nil
		}
		if len(routes) != 1 {
			return nil, fmt.Errorf("ambiguous default routes: found %d entries", len(routes))
		}
		route = routes[0]
		if route.Dst != "" && route.Dst != "default" {
			return nil, fmt.Errorf("unexpected non-default route entry: %q", route.Dst)
		}
	} else {
		lines := strings.Split(trimmed, "\n")
		if len(lines) != 1 {
			return nil, fmt.Errorf("ambiguous textual default routes: found %d entries", len(lines))
		}
		fields := strings.Fields(trimmed)
		if len(fields) != 5 || fields[0] != "default" || fields[1] != "via" || fields[3] != "dev" {
			return nil, fmt.Errorf("malformed or unexpected textual default route")
		}
		route = routeJSON{Dst: "default", Gateway: fields[2], Dev: fields[4]}
	}

	gateway, err := netip.ParseAddr(route.Gateway)
	if err != nil || !gateway.Is4() {
		return nil, fmt.Errorf("invalid IPv4 default gateway")
	}

	if route.Dev == "" {
		return nil, fmt.Errorf("default route has no device")
	}
	if len(expectedDevice) > 0 && expectedDevice[0] != "" && route.Dev != expectedDevice[0] {
		return nil, fmt.Errorf("default route device mismatch: expected %s, got %s", expectedDevice[0], route.Dev)
	}

	return &DefaultRoute{
		Gateway: gateway.String(),
		Device:  route.Dev,
	}, nil
}

func containsAddress(addresses []string, expected netip.Prefix) bool {
	for _, address := range addresses {
		actual, err := netip.ParsePrefix(address)
		if err == nil && actual == expected {
			return true
		}
	}

	return false
}

func containsFlag(flags []string, expected string) bool {
	for _, flag := range flags {
		if strings.EqualFold(flag, expected) {
			return true
		}
	}

	return false
}
