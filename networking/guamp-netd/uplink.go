package main

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"strings"
	"time"
)

func CheckAddressOverlap(
	output string,
	subnet netip.Prefix,
) error {
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)

		for i, field := range fields {
			if field != "inet" || i+1 >= len(fields) {
				continue
			}

			prefix, err := netip.ParsePrefix(fields[i+1])
			if err != nil {
				return err
			}

			if prefix.Overlaps(subnet) {
				return fmt.Errorf(
					"address overlap: %s and %s",
					prefix, subnet,
				)
			}
		}
	}

	return nil
}

func CheckRouteOverlap(
	output string,
	subnet netip.Prefix,
) error {
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)

		if len(fields) == 0 {
			continue
		}

		for _, field := range fields {
			prefix, err := netip.ParsePrefix(field)

			if err != nil || !prefix.Addr().Is4() {
				continue
			}

			if prefix.Bits() == 0 {
				continue
			}

			if prefix.Overlaps(subnet) {
				return fmt.Errorf(
					"route overlap: %s", line,
				)
			}
		}
	}

	return nil
}

func CheckPriority(
	output string,
	priority int,
) error {
	target := fmt.Sprintf("%d:", priority)

	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)

		if len(fields) > 0 && fields[0] == target {
			return fmt.Errorf(
				"routing priority occupied: %s", line,
			)
		}
	}

	return nil
}

type preflightIdentityExecutor struct {
	runner   CommandExecutor
	identity ProcessIdentity
}

func (e preflightIdentityExecutor) Run(ctx context.Context, name string, args ...string) (string, error) {
	if err := e.identity.Verify(); err != nil {
		return "", err
	}
	output, err := e.runner.Run(ctx, name, args...)
	if verifyErr := e.identity.Verify(); verifyErr != nil {
		return "", errors.Join(err, verifyErr)
	}
	return output, err
}

func checkAddressOverlapExcept(output string, subnet netip.Prefix, allowed map[string]map[string]bool) error {
	current := ""
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 1 && strings.HasSuffix(fields[0], ":") && strings.Contains(line, "<") {
			current = strings.TrimSuffix(fields[1], ":")
			current = strings.SplitN(current, "@", 2)[0]
		}
		for i, field := range fields {
			if field != "inet" || i+1 >= len(fields) {
				continue
			}
			prefix, err := netip.ParsePrefix(fields[i+1])
			if err != nil {
				return err
			}
			if prefix.Overlaps(subnet) && !allowed[current][prefix.String()] {
				return fmt.Errorf("address overlap: %s and %s", prefix, subnet)
			}
		}
	}
	return nil
}

func checkRouteOverlapExcept(output string, subnet netip.Prefix, interfaceName string) error {
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		allowed := false
		for i, field := range fields {
			if field == "dev" && i+1 < len(fields) && fields[i+1] == interfaceName {
				allowed = true
			}
		}
		for _, field := range fields {
			prefix, err := netip.ParsePrefix(field)
			if err != nil || !prefix.Addr().Is4() || prefix.Bits() == 0 || !prefix.Overlaps(subnet) {
				continue
			}
			if allowed && prefix == subnet {
				continue
			}
			return fmt.Errorf("route overlap: %s", line)
		}
	}
	return nil
}

func hasExpectedDefaultRoute(output, gateway, guest string) bool {
	lines := 0
	matched := false
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		lines++
		if fields[0] != "default" {
			continue
		}
		via, dev := "", ""
		for i, field := range fields {
			if field == "via" && i+1 < len(fields) {
				via = fields[i+1]
			}
			if field == "dev" && i+1 < len(fields) {
				dev = fields[i+1]
			}
		}
		matched = via == gateway && dev == guest
	}
	return lines == 1 && matched
}

func UplinkPreflight(ctx context.Context, cfg *Config) error {
	if cfg == nil {
		return fmt.Errorf("missing configuration")
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	id, err := CaptureDockerIdentity(cfg)
	if err != nil {
		return err
	}

	fmt.Printf("DOCKER_PID=%d\n", id.PID)
	fmt.Printf("DOCKER_STARTTIME=%d\n", id.StartTime)
	fmt.Printf("DOCKER_NETNS=%s\n", id.NetworkNS)

	r := Runner{
		Timeout: time.Duration(
			cfg.Reconcile.CommandTimeout,
		) * time.Second,
	}

	host := func(args ...string) (string, error) {
		return r.Run(ctx, args[0], args[1:]...)
	}

	hostBackend := NewHostNetworkBackend(r)
	guestBackend := &NetworkBackend{
		Executor: preflightIdentityExecutor{runner: r, identity: id},
		Prefix:   []string{cfg.BusyBox, "nsenter", "-t", fmt.Sprint(id.PID), "-n"},
	}

	guest := func(args ...string) (string, error) {
		if err := id.Verify(); err != nil {
			return "", err
		}

		command := []string{
			"nsenter", "-t",
			fmt.Sprint(id.PID), "-n",
		}

		command = append(command, args...)

		out, err := r.Run(ctx, cfg.BusyBox, command...)
		if err != nil {
			return out, err
		}

		if err := id.Verify(); err != nil {
			return "", err
		}

		return out, nil
	}

	prefix, err := netip.ParsePrefix(cfg.Uplink.HostAddress)
	if err != nil {
		return err
	}

	subnet := prefix.Masked()

	fmt.Printf("UPLINK_SUBNET=%s\n", subnet)

	_, pairPresent, err := InspectVethPair(ctx, hostBackend, guestBackend, cfg.Uplink.HostInterface, cfg.Uplink.GuestInterface)
	if err != nil {
		return fmt.Errorf("existing GUAMP VETH state: %w", err)
	}
	if pairPresent {
		fmt.Println("UPLINK_EXISTING_VETH_VALID")
	} else {
		fmt.Println("UPLINK_INTERFACE_NAMES_OK")
	}

	hostAddr, err := host("ip", "-4", "addr", "show")
	if err != nil {
		return err
	}

	guestAddr, err := guest("ip", "-4", "addr", "show")
	if err != nil {
		return err
	}

	allowedAddresses := map[string]map[string]bool{}
	if pairPresent {
		expectedHost, _ := netip.ParsePrefix(cfg.Uplink.HostAddress)
		expectedGuest, _ := netip.ParsePrefix(cfg.Uplink.GuestAddress)
		allowedAddresses[cfg.Uplink.HostInterface] = map[string]bool{expectedHost.String(): true}
		allowedAddresses[cfg.Uplink.GuestInterface] = map[string]bool{expectedGuest.String(): true}
	}
	for _, item := range []string{hostAddr, guestAddr} {
		var checkErr error
		if pairPresent {
			checkErr = checkAddressOverlapExcept(item, subnet, allowedAddresses)
		} else {
			checkErr = CheckAddressOverlap(item, subnet)
		}
		if checkErr != nil {
			return checkErr
		}
	}

	fmt.Println("UPLINK_ADDRESS_CONFLICT_CHECK_OK")

	hostRoutes, err := host(
		"ip", "-4", "route", "show", "table", "all",
	)
	if err != nil {
		return err
	}

	guestRoutes, err := guest(
		"ip", "-4", "route", "show", "table", "all",
	)
	if err != nil {
		return err
	}

	for _, item := range []struct{ output, interfaceName string }{{hostRoutes, cfg.Uplink.HostInterface}, {guestRoutes, cfg.Uplink.GuestInterface}} {
		var checkErr error
		if pairPresent {
			checkErr = checkRouteOverlapExcept(item.output, subnet, item.interfaceName)
		} else {
			checkErr = CheckRouteOverlap(item.output, subnet)
		}
		if checkErr != nil {
			return checkErr
		}
	}

	fmt.Println("UPLINK_ROUTE_CONFLICT_CHECK_OK")

	fmt.Println("UPLINK_ROUTING_PRIORITIES_OK")

	defaultRoute, err := guest(
		"ip", "-4", "route", "show", "default",
	)
	if err != nil {
		return err
	}

	expectedGateway, _ := netip.ParsePrefix(cfg.Uplink.HostAddress)
	expectedDefault := hasExpectedDefaultRoute(defaultRoute, expectedGateway.Addr().String(), cfg.Uplink.GuestInterface)
	if strings.TrimSpace(defaultRoute) != "" && !(pairPresent && expectedDefault) {
		return fmt.Errorf(
			"unexpected guest default route: %s",
			defaultRoute,
		)
	}

	fmt.Println("UPLINK_GUEST_DEFAULT_ROUTE_OK")

	wan, err := host(
		"ip", "-4", "addr", "show",
		"dev", cfg.Uplink.Interface,
	)
	if err != nil {
		return err
	}

	if !strings.Contains(wan, "scope global") {
		return fmt.Errorf("uplink has no global IPv4 address")
	}

	fmt.Println(wan)

	route, err := host(
		"ip", "-4", "route", "get", "1.1.1.1",
	)
	if err != nil {
		return err
	}

	fields := strings.Fields(route)
	matched := false

	for i, field := range fields {
		if field == "dev" && i+1 < len(fields) {
			matched = fields[i+1] == cfg.Uplink.Interface
			break
		}
	}

	if !matched {
		return fmt.Errorf("unexpected Android uplink: %s", route)
	}

	fmt.Println(route)
	fmt.Println("UPLINK_WAN_ROUTE_OK")

	forwarding, err := os.ReadFile(
		"/proc/sys/net/ipv4/ip_forward",
	)
	if err != nil {
		return err
	}

	if strings.TrimSpace(string(forwarding)) != "1" {
		return fmt.Errorf("IPv4 forwarding is disabled")
	}

	fmt.Println("UPLINK_FORWARDING_OK")

	policy := NewNetworkPolicy(r, cfg)
	if err := policy.ValidateExisting(ctx); err != nil {
		return fmt.Errorf("existing GUAMP policy state: %w", err)
	}
	firewall, err := host("iptables-save")
	if err != nil {
		return err
	}
	if err := policy.ValidateFirewallSnapshot(firewall); err != nil {
		return fmt.Errorf("existing GUAMP policy state: %w", err)
	}

	fmt.Println("UPLINK_FIREWALL_CLEAN_OK")

	if err := id.Verify(); err != nil {
		return err
	}

	fmt.Println("DOCKER_IDENTITY_REVALIDATED")
	fmt.Println("GUAMP_NETD_UPLINK_PREFLIGHT_OK")

	return nil
}
