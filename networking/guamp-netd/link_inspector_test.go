package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
)

type inspectorExecutor struct {
	calls     []string
	hostLink  string
	guestLink string
	hostAddr  string
	guestAddr string
	route     string
}

func newInspectorExecutor() *inspectorExecutor {
	return &inspectorExecutor{
		hostLink: `[
			{"ifindex":41,"iflink":40,"ifname":"guamp-host",
			"mtu":1500,"flags":["BROADCAST","MULTICAST","UP","LOWER_UP"],
			"operstate":"UP","linkinfo":{"info_kind":"veth"}}
		]`,
		guestLink: `[
			{"ifindex":40,"iflink":41,"ifname":"guamp-wan",
			"mtu":1500,"flags":["BROADCAST","MULTICAST","UP","LOWER_UP"],
			"operstate":"UP","linkinfo":{"info_kind":"veth"}}
		]`,
		hostAddr: `[{"ifindex":41,"ifname":"guamp-host","addr_info":[
			{"local":"10.254.77.1","prefixlen":30}
		]}]`,
		guestAddr: `[{"ifindex":40,"ifname":"guamp-wan","addr_info":[
			{"local":"10.254.77.2","prefixlen":30}
		]}]`,
		route: `[{"dst":"default","gateway":"10.254.77.1","dev":"guamp-wan"}]`,
	}
}

func (f *inspectorExecutor) Run(
	_ context.Context,
	name string,
	args ...string,
) (string, error) {
	call := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, call)

	command := strings.Join(args, " ")

	if name == "busybox" {
		index := strings.Index(command, " ip ")
		if index >= 0 {
			command = command[index+1:]
		}
	} else {
		command = name + " " + command
	}

	switch {
	case strings.Contains(command, "link show dev guamp-host"):
		return f.hostLink, nil

	case strings.Contains(command, "link show dev guamp-wan"):
		return f.guestLink, nil

	case strings.Contains(command, "addr show dev guamp-host"):
		return f.hostAddr, nil

	case strings.Contains(command, "addr show dev guamp-wan"):
		return f.guestAddr, nil

	case strings.Contains(command, "route show default"):
		return f.route, nil

	default:
		return "", fmt.Errorf("unexpected inspection command: %s", call)
	}
}

func newTestLinkInspector(
	t *testing.T,
	executor *inspectorExecutor,
	identity *testIdentity,
) *SystemLinkInspector {
	t.Helper()

	manager, _, _, _ := newTestManager(t)

	file, err := os.Open("/proc/self/ns/net")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = file.Close()
	})

	pin := &PinnedNamespace{
		File: file,
		Identity: ProcessIdentity{
			PID:       os.Getpid(),
			StartTime: 1,
			Exe:       manager.Config.DockerBinary,
		},
	}

	pin.Identity.NetworkNS, err = os.Readlink(pin.Path())
	if err != nil {
		t.Fatal(err)
	}

	host := NewHostNetworkBackend(executor)

	inspector, err := NewSystemLinkInspector(
		host,
		pin,
		identity,
		manager.Config,
	)
	if err != nil {
		t.Fatal(err)
	}

	return inspector
}

func TestSystemLinkInspectorValid(t *testing.T) {
	executor := newInspectorExecutor()
	identity := &testIdentity{}

	inspector := newTestLinkInspector(t, executor, identity)

	report, err := inspector.Inspect(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	if !report.Valid {
		t.Fatalf("expected valid report, got issues: %v", report.Issues)
	}

	if report.Host.Index != 41 || report.Guest.Index != 40 {
		t.Fatalf("unexpected VETH indices: host=%d guest=%d",
			report.Host.Index, report.Guest.Index)
	}

	if report.DefaultRoute == nil {
		t.Fatal("missing default route")
	}

	if report.DefaultRoute.Gateway != "10.254.77.1" ||
		report.DefaultRoute.Device != "guamp-wan" {
		t.Fatalf("unexpected default route: %+v", report.DefaultRoute)
	}
}

func TestInspectEndpointFindsNamedInterfaceAmongMultipleAddressEntries(t *testing.T) {
	executor := newInspectorExecutor()
	executor.hostAddr = `[
		{"ifindex":7,"ifname":"lo","addr_info":[]},
		{"ifindex":40,"ifname":"other0","addr_info":[]},
		{"ifindex":41,"ifname":"guamp-host","addr_info":[{"local":"10.254.77.1","prefixlen":30}]
		}
	]`
	endpoint, err := inspectEndpoint(context.Background(), NewHostNetworkBackend(executor), "guamp-host")
	if err != nil {
		t.Fatal(err)
	}
	if endpoint.Index != 41 || len(endpoint.Addresses) != 1 || endpoint.Addresses[0] != "10.254.77.1/30" {
		t.Fatalf("wrong interface selected: %+v", endpoint)
	}
}

func TestInspectEndpointRejectsMissingDivergentAndDuplicateAddressInterfaces(t *testing.T) {
	tests := []struct {
		name, output, want string
	}{
		{"interface missing", `[{"ifindex":40,"ifname":"guamp-wan","addr_info":[]}]`, "not found"},
		{"ifindex diverges", `[{"ifindex":99,"ifname":"guamp-host","addr_info":[]}]`, "identity mismatch"},
		{"duplicate interface", `[{"ifindex":41,"ifname":"guamp-host","addr_info":[]},{"ifindex":42,"ifname":"guamp-host","addr_info":[]}]`, "duplicate"},
		{"same index has different name", `[{"ifindex":41,"ifname":"other0","addr_info":[]}]`, "identity mismatch"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			executor := newInspectorExecutor()
			executor.hostAddr = test.output
			if _, err := inspectEndpoint(context.Background(), NewHostNetworkBackend(executor), "guamp-host"); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected %q error, got %v", test.want, err)
			}
		})
	}
}

func TestInspectOptionalDefaultRouteSupportsStrictJSONAndText(t *testing.T) {
	tests := []struct {
		name, output string
		wantErr      string
	}{
		{"valid JSON", `[{"dst":"default","gateway":"10.254.77.1","dev":"guamp-wan"}]`, ""},
		{"valid text", "default via 10.254.77.1 dev guamp-wan", ""},
		{"missing gateway", "default dev guamp-wan", "malformed"},
		{"multiple defaults", "default via 10.254.77.1 dev guamp-wan\ndefault via 10.254.77.2 dev guamp-wan", "ambiguous"},
		{"incorrect interface", "default via 10.254.77.1 dev eth0", "device mismatch"},
		{"malformed gateway", "default via not-an-ip dev guamp-wan", "invalid IPv4"},
		{"unexpected route entry", "10.254.77.0/30 dev guamp-wan", "malformed"},
		{"unexpected JSON entry", `[{"dst":"10.0.0.0/8","gateway":"10.254.77.1","dev":"guamp-wan"}]`, "unexpected non-default"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			executor := newInspectorExecutor()
			executor.route = test.output
			route, err := inspectOptionalDefaultRoute(context.Background(), NewHostNetworkBackend(executor), "guamp-wan")
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("expected error containing %q, got route=%+v err=%v", test.wantErr, route, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if route == nil || route.Gateway != "10.254.77.1" || route.Device != "guamp-wan" {
				t.Fatalf("unexpected parsed route: %+v", route)
			}
		})
	}
}

func TestSystemLinkInspectorRejectsInvalidNetwork(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*inspectorExecutor)
	}{
		{
			name: "host peer mismatch",
			mutate: func(f *inspectorExecutor) {
				f.hostLink = strings.Replace(
					f.hostLink,
					`"iflink":40`,
					`"iflink":99`,
					1,
				)
			},
		},
		{
			name: "guest peer mismatch",
			mutate: func(f *inspectorExecutor) {
				f.guestLink = strings.Replace(
					f.guestLink,
					`"iflink":41`,
					`"iflink":99`,
					1,
				)
			},
		},
		{
			name: "MTU mismatch",
			mutate: func(f *inspectorExecutor) {
				f.guestLink = strings.Replace(
					f.guestLink,
					`"mtu":1500`,
					`"mtu":1400`,
					1,
				)
			},
		},
		{
			name: "host address mismatch",
			mutate: func(f *inspectorExecutor) {
				f.hostAddr = strings.Replace(
					f.hostAddr,
					"10.254.77.1",
					"10.254.77.3",
					1,
				)
			},
		},
		{
			name: "guest prefix mismatch",
			mutate: func(f *inspectorExecutor) {
				f.guestAddr = strings.Replace(
					f.guestAddr,
					`"prefixlen":30`,
					`"prefixlen":24`,
					1,
				)
			},
		},
		{
			name: "host interface down",
			mutate: func(f *inspectorExecutor) {
				f.hostLink = strings.Replace(
					f.hostLink,
					`"flags":["BROADCAST","MULTICAST","UP","LOWER_UP"]`,
					`"flags":["BROADCAST","MULTICAST"]`,
					1,
				)
			},
		},
		{
			name: "wrong gateway",
			mutate: func(f *inspectorExecutor) {
				f.route = strings.Replace(
					f.route,
					"10.254.77.1",
					"10.254.77.3",
					1,
				)
			},
		},
		{
			name: "wrong route device",
			mutate: func(f *inspectorExecutor) {
				f.route = strings.Replace(
					f.route,
					"guamp-wan",
					"eth0",
					1,
				)
			},
		},
		{
			name: "missing default route",
			mutate: func(f *inspectorExecutor) {
				f.route = `[]`
			},
		},
		{
			name: "ambiguous default routes",
			mutate: func(f *inspectorExecutor) {
				f.route = `[
					{"dst":"default","gateway":"10.254.77.1","dev":"guamp-wan"},
					{"dst":"default","gateway":"10.254.77.1","dev":"eth0"}
				]`
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			executor := newInspectorExecutor()
			tc.mutate(executor)

			inspector := newTestLinkInspector(
				t,
				executor,
				&testIdentity{},
			)

			report, err := inspector.Inspect(context.Background())
			if err != nil {
				t.Fatal(err)
			}

			if report.Valid {
				t.Fatal("expected invalid network report")
			}

			if len(report.Issues) == 0 {
				t.Fatal("expected diagnostic issues")
			}
		})
	}
}

func TestSystemLinkInspectorDetectsDockerRestart(t *testing.T) {
	executor := newInspectorExecutor()
	identity := &testIdentity{
		failAt: 2,
	}

	inspector := newTestLinkInspector(t, executor, identity)

	_, err := inspector.Inspect(context.Background())
	if err == nil {
		t.Fatal("expected Docker identity failure")
	}

	if !strings.Contains(err.Error(), "identity") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSystemLinkInspectorRejectsNilDependencies(t *testing.T) {
	manager, _, _, _ := newTestManager(t)

	_, err := NewSystemLinkInspector(
		nil,
		nil,
		nil,
		manager.Config,
	)

	if err == nil {
		t.Fatal("expected constructor validation failure")
	}
}

func TestSystemLinkInspectorOnlyReadsNetworkState(t *testing.T) {
	executor := newInspectorExecutor()
	inspector := newTestLinkInspector(
		t,
		executor,
		&testIdentity{},
	)

	_, err := inspector.Inspect(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	for _, call := range executor.calls {
		for _, forbidden := range []string{
			" link add",
			" link del",
			" link set",
			" addr add",
			" addr del",
			" route add",
			" route del",
			" route replace",
			" route flush",
		} {
			if strings.Contains(call, forbidden) {
				t.Fatalf("mutating command detected: %s", call)
			}
		}
	}
}

func TestValidateVethPairSharedTopologyRules(t *testing.T) {
	host := &LinkEndpoint{Name: "guamp-host", Kind: "veth", Index: 41, PeerIndex: 40, MTU: 1500}
	guest := &LinkEndpoint{Name: "guamp-wan", Kind: "veth", Index: 40, PeerIndex: 41, MTU: 1500}
	if err := ValidateVethPair(host, guest, "guamp-host", "guamp-wan"); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		mutate func(*LinkEndpoint, *LinkEndpoint)
	}{
		{"wrong names", func(h, _ *LinkEndpoint) { h.Name = "other" }},
		{"wrong kind", func(h, _ *LinkEndpoint) { h.Kind = "dummy" }},
		{"incorrect peer indexes", func(h, _ *LinkEndpoint) { h.PeerIndex = 99 }},
		{"incorrect MTU", func(h, _ *LinkEndpoint) { h.MTU = 1400 }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h, g := *host, *guest
			test.mutate(&h, &g)
			if err := ValidateVethPair(&h, &g, "guamp-host", "guamp-wan"); err == nil {
				t.Fatal("expected pair validation failure")
			}
		})
	}
}
