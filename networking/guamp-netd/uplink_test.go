package main

import (
	"fmt"
	"net/netip"
	"os"
	"strings"
	"testing"
)

func TestProcessStartTime(t *testing.T) {
	fields := make([]string, 20)

	for i := range fields {
		fields[i] = "0"
	}

	fields[0] = "S"
	fields[19] = "123456"

	raw := "123 (test process (name)) " +
		strings.Join(fields, " ")

	got, err := ParseStartTime(raw)

	if err != nil || got != 123456 {
		t.Fatalf("starttime=%d error=%v", got, err)
	}
}

func TestPreflightReconcilesExistingGUAMPAddressAndRoute(t *testing.T) {
	subnet := netip.MustParsePrefix("10.254.77.0/30")
	addresses := map[string]map[string]bool{
		"guamp-host": {"10.254.77.1/30": true},
		"guamp-wan":  {"10.254.77.2/30": true},
	}
	valid := "2: guamp-host: <UP>\n    inet 10.254.77.1/30 scope global guamp-host\n"
	if err := checkAddressOverlapExcept(valid, subnet, addresses); err != nil {
		t.Fatalf("valid existing address rejected: %v", err)
	}
	wrong := "2: eth0: <UP>\n    inet 10.254.77.3/30 scope global eth0\n"
	if err := checkAddressOverlapExcept(wrong, subnet, addresses); err == nil {
		t.Fatal("unrelated overlapping address accepted")
	}
	if err := checkRouteOverlapExcept("10.254.77.0/30 dev guamp-host proto kernel scope link", subnet, "guamp-host"); err != nil {
		t.Fatalf("existing GUAMP route rejected: %v", err)
	}
	if err := checkRouteOverlapExcept("10.254.77.0/30 dev eth0", subnet, "guamp-host"); err == nil {
		t.Fatal("unrelated overlapping route accepted")
	}
	if !hasExpectedDefaultRoute("default via 10.254.77.1 dev guamp-wan proto static", "10.254.77.1", "guamp-wan") {
		t.Fatal("expected existing GUAMP default route was not recognized")
	}
}

func TestInvalidProcessStat(t *testing.T) {
	for _, raw := range []string{
		"",
		"123 invalid",
		"123 (test) S 1 2",
	} {
		if _, err := ParseStartTime(raw); err == nil {
			t.Fatalf("accepted invalid stat: %q", raw)
		}
	}
}

func TestProcessIdentity(t *testing.T) {
	id, err := ReadProcessIdentity(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}

	if err := id.Verify(); err != nil {
		t.Fatal(err)
	}

	id.StartTime++

	if err := id.Verify(); err == nil {
		t.Fatal("accepted changed process identity")
	}
}

func TestAddressOverlap(t *testing.T) {
	subnet := netip.MustParsePrefix("10.254.77.0/30")

	for _, tc := range []struct {
		address  string
		conflict bool
	}{
		{"10.23.42.53/24", false},
		{"172.18.0.1/16", false},
		{"10.254.77.1/30", true},
		{"10.254.77.2/32", true},
		{"10.254.0.1/16", true},
	} {
		output := fmt.Sprintf(
			"inet %s scope global test0",
			tc.address,
		)

		err := CheckAddressOverlap(output, subnet)

		if (err != nil) != tc.conflict {
			t.Errorf(
				"address=%s error=%v",
				tc.address, err,
			)
		}
	}
}

func TestRouteOverlap(t *testing.T) {
	subnet := netip.MustParsePrefix("10.254.77.0/30")

	for _, tc := range []struct {
		route    string
		conflict bool
	}{
		{"default via 192.168.0.1 dev wlan0", false},
		{"192.168.0.0/24 dev wlan0", false},
		{"172.18.0.0/16 dev docker0", false},
		{"10.254.77.0/30 dev test0", true},
		{"10.254.0.0/16 dev test0", true},
		{"10.254.77.2/32 dev test0", true},
	} {
		err := CheckRouteOverlap(tc.route, subnet)

		if (err != nil) != tc.conflict {
			t.Errorf("route=%s error=%v", tc.route, err)
		}
	}
}

func TestRoutingPriority(t *testing.T) {
	rules := `0: from all lookup local
9000: from all lookup main
10500: from all lookup wlan0
32000: from all unreachable`

	if err := CheckPriority(rules, 9000); err == nil {
		t.Fatal("occupied priority accepted")
	}

	if err := CheckPriority(rules, 9001); err != nil {
		t.Fatal(err)
	}
}
