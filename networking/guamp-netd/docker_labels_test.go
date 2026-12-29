package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"testing"
)

func TestParseGUAMPTCPDeclaration(t *testing.T) {
	declaration, err := ParseGUAMPTCPDeclaration("10.23.42.53:18096:8080")
	if err != nil {
		t.Fatal(err)
	}
	if declaration.HostIP != "10.23.42.53" || declaration.HostPort != 18096 || declaration.ContainerPort != 8080 {
		t.Fatalf("unexpected parsed declaration: %+v", declaration)
	}

	invalid := []string{
		"", " 10.23.42.53:18096:8080", "10.23.42.53:18096:8080 ",
		"10.23.42.53:18096", "10.23.42.53:18096:8080:extra",
		"0.0.0.0:18096:8080", "::1:18096:8080", "10.23.42.53:018096:8080",
		"10.23.42.53:0:8080", "10.23.42.53:65536:8080",
		"10.23.42.53:18096:0", "10.23.42.53:18096:65536",
		"8.8.8.8:18096:8080", "10.23.42.53:18096:8080,10.23.42.54:18097:8080",
	}
	for _, raw := range invalid {
		t.Run(raw, func(t *testing.T) {
			if _, err := ParseGUAMPTCPDeclaration(raw); err == nil {
				t.Fatalf("accepted invalid declaration %q", raw)
			}
		})
	}
}

func TestLANSubnetConflicts(t *testing.T) {
	lan := []netip.Prefix{netip.MustParsePrefix("192.168.42.0/24")}
	docker := []netip.Prefix{netip.MustParsePrefix("172.18.0.0/16"), netip.MustParsePrefix("192.168.42.128/25")}
	conflicts := LANSubnetConflicts(lan, docker)
	if len(conflicts) != 1 || !strings.Contains(conflicts[0], "192.168.42.128/25") {
		t.Fatalf("unexpected subnet conflict report: %v", conflicts)
	}
}

func TestParseGUAMPUDPDeclaration(t *testing.T) {
	declaration, err := ParseGUAMPUDPDeclaration("10.23.42.53:18096:5353")
	if err != nil {
		t.Fatal(err)
	}
	if declaration.HostIP != "10.23.42.53" || declaration.HostPort != 18096 || declaration.ContainerPort != 5353 {
		t.Fatalf("unexpected UDP declaration: %+v", declaration)
	}
}

func TestParseGUAMPDeclarationsMultipleAndBackwardCompatible(t *testing.T) {
	for _, test := range []struct {
		name     string
		protocol string
		value    string
		want     []GUAMPTCPDeclaration
	}{
		{
			name: "single TCP remains valid", protocol: "tcp",
			value: "10.23.42.53:9000:9000",
			want:  []GUAMPTCPDeclaration{{HostIP: "10.23.42.53", HostPort: 9000, ContainerPort: 9000}},
		},
		{
			name: "multiple TCP", protocol: "tcp",
			value: "10.23.42.53:53:53,10.23.42.53:8081:80",
			want: []GUAMPTCPDeclaration{
				{HostIP: "10.23.42.53", HostPort: 53, ContainerPort: 53},
				{HostIP: "10.23.42.53", HostPort: 8081, ContainerPort: 80},
			},
		},
		{
			name: "multiple UDP", protocol: "udp",
			value: "10.23.42.53:53:53,10.23.42.53:5353:5353",
			want: []GUAMPTCPDeclaration{
				{HostIP: "10.23.42.53", HostPort: 53, ContainerPort: 53},
				{HostIP: "10.23.42.53", HostPort: 5353, ContainerPort: 5353},
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := ParseGUAMPDeclarations(test.value, test.protocol)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(test.want) {
				t.Fatalf("got %d declarations, want %d: %+v", len(got), len(test.want), got)
			}
			for index := range test.want {
				if got[index] != test.want[index] {
					t.Fatalf("declaration %d = %+v, want %+v", index, got[index], test.want[index])
				}
			}
		})
	}
}

func TestParseGUAMPDeclarationsRejectMalformedLists(t *testing.T) {
	for _, value := range []string{
		"", ",", "10.23.42.53:53:53,", ",10.23.42.53:53:53",
		"10.23.42.53:53:53,,10.23.42.53:8081:80",
		"10.23.42.53:53:53, 10.23.42.53:8081:80",
		"10.23.42.53:53:53,10.23.42.53:53:80",
	} {
		if _, err := ParseGUAMPDeclarations(value, "tcp"); err == nil {
			t.Errorf("accepted invalid publication list %q", value)
		}
	}
}

func TestParseGUAMPInterfaceDeclarations(t *testing.T) {
	got, err := ParseGUAMPInterfaceDeclarations("wlan0:9000:9000,lo:9000:9000,tailscale0:9000:9000", "tcp")
	if err != nil {
		t.Fatal(err)
	}
	want := []GUAMPTCPDeclaration{
		{HostInterface: "wlan0", HostPort: 9000, ContainerPort: 9000},
		{HostInterface: "lo", HostPort: 9000, ContainerPort: 9000},
		{HostInterface: "tailscale0", HostPort: 9000, ContainerPort: 9000},
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for _, value := range []string{"wlan0:53:53,wlan0:53:53", "rmnet0:9000:9000", "guamp-host:9000:9000", "0.0.0.0:9000:9000", "wlan0:0:9000", "lo:09000:9000"} {
		if _, err := ParseGUAMPInterfaceDeclarations(value, "tcp"); err == nil {
			t.Errorf("accepted unsafe/malformed interface label %q", value)
		}
	}
}

func TestDockerPublishedTargetsReadsInterfaceLabels(t *testing.T) {
	labels := `{"net.guamp.publish.tcp.interface":"wlan0:9000:9000,lo:9001:9000,tailscale0:9002:9000","net.guamp.publish.udp.interface":"wlan0:5353:53,tailscale0:5354:53"}`
	client := newLabelDockerClient(`[{"Id":"iface-container","State":"running","Labels":`+labels+`}]`, map[string]string{
		"iface-container": `{"Id":"iface-container","State":{"Running":true},"Config":{"Labels":` + labels + `},"NetworkSettings":{"Networks":{"bridge":{"IPAddress":"172.18.0.9"}}}}`,
	})
	targets, err := client.PublishedTargets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []PublishedTarget{
		{HostInterface: "wlan0", HostPort: 9000, ContainerIPs: []string{"172.18.0.9"}, ContainerPort: 9000, Protocol: "tcp"},
		{HostInterface: "lo", HostPort: 9001, ContainerIPs: []string{"172.18.0.9"}, ContainerPort: 9000, Protocol: "tcp"},
		{HostInterface: "tailscale0", HostPort: 9002, ContainerIPs: []string{"172.18.0.9"}, ContainerPort: 9000, Protocol: "tcp"},
		{HostInterface: "wlan0", HostPort: 5353, ContainerIPs: []string{"172.18.0.9"}, ContainerPort: 53, Protocol: "udp"},
		{HostInterface: "tailscale0", HostPort: 5354, ContainerIPs: []string{"172.18.0.9"}, ContainerPort: 53, Protocol: "udp"},
	}
	if len(targets) != len(want) {
		t.Fatalf("got %+v, want %+v", targets, want)
	}
	for _, expected := range want {
		found := false
		for _, actual := range targets {
			if actual.HostInterface == expected.HostInterface && actual.HostPort == expected.HostPort && actual.ContainerPort == expected.ContainerPort && actual.Protocol == expected.Protocol && len(actual.ContainerIPs) == 1 && actual.ContainerIPs[0] == expected.ContainerIPs[0] {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("target %+v missing from %+v", expected, targets)
		}
	}
}

func TestDockerPublishedTargetsUsesMarkedTailscaleNamespace(t *testing.T) {
	process, err := ReadProcessIdentity(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	providerLabels := `{"` + GUAMPNetworkNamespaceLabel + `":"tailscale0"}`
	appLabels := `{"` + GUAMPTCPInterfacePublishLabel + `":"tailscale0:9000:9000"}`
	containers := `[{"Id":"provider","State":"running","Labels":` + providerLabels + `},{"Id":"app","State":"running","Labels":` + appLabels + `}]`
	inspections := map[string]string{
		"provider": `{"Id":"provider","State":{"Running":true,"Pid":` + fmt.Sprint(process.PID) + `},"Config":{"Labels":` + providerLabels + `}}`,
		"app":      `{"Id":"app","State":{"Running":true},"Config":{"Labels":` + appLabels + `},"NetworkSettings":{"Networks":{"bridge":{"IPAddress":"172.18.0.9"}}}}`,
	}
	targets, err := newLabelDockerClient(containers, inspections).PublishedTargets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 1 || targets[0].HostInterface != "tailscale0" || targets[0].NetworkPID != process.PID || targets[0].NetworkNS != process.NetworkNS {
		t.Fatalf("Tailscale publication did not inherit provider namespace identity: %+v", targets)
	}
}

func TestUnavailableTailscaleProviderDoesNotFailOtherDockerPublications(t *testing.T) {
	providerLabels := `{"` + GUAMPNetworkNamespaceLabel + `":"tailscale0"}`
	appLabels := `{"` + GUAMPTCPInterfacePublishLabel + `":"wlan0:9000:9000,tailscale0:9001:9000"}`
	containers := `[{"Id":"provider","State":"running","Labels":` + providerLabels + `},{"Id":"app","State":"running","Labels":` + appLabels + `}]`
	inspections := map[string]string{
		"provider": `{"Id":"provider","State":{"Running":true,"Pid":0},"Config":{"Labels":` + providerLabels + `}}`,
		"app":      `{"Id":"app","State":{"Running":true},"Config":{"Labels":` + appLabels + `},"NetworkSettings":{"Networks":{"bridge":{"IPAddress":"172.18.0.9"}}}}`,
	}
	targets, err := newLabelDockerClient(containers, inspections).PublishedTargets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 2 {
		t.Fatalf("unavailable Tailscale provider interrupted target discovery: %+v", targets)
	}
	for _, target := range targets {
		if target.HostInterface == "tailscale0" && target.NetworkPID != 0 {
			t.Fatalf("unavailable provider PID was not cleared: %+v", target)
		}
	}
}

func TestDockerPortsAutomaticallyPublishOnMarkedTailscaleProvider(t *testing.T) {
	process, err := ReadProcessIdentity(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	providerLabels := `{"` + GUAMPNetworkNamespaceLabel + `":"tailscale0"}`
	containers := `[{"Id":"provider","State":"running","Labels":` + providerLabels + `},{"Id":"app","State":"running","Ports":[{"IP":"0.0.0.0","PrivatePort":8080,"PublicPort":18080,"Type":"tcp"},{"IP":"0.0.0.0","PrivatePort":5353,"PublicPort":15353,"Type":"udp"},{"IP":"127.0.0.1","PrivatePort":3000,"PublicPort":13000,"Type":"tcp"},{"IP":"10.23.42.53","PrivatePort":4000,"PublicPort":14000,"Type":"tcp"}]}]`
	inspections := map[string]string{
		"provider": `{"Id":"provider","State":{"Running":true,"Pid":` + fmt.Sprint(process.PID) + `},"Config":{"Labels":` + providerLabels + `}}`,
		"app":      `{"Id":"app","State":{"Running":true},"Config":{"Labels":{}},"NetworkSettings":{"Networks":{"bridge":{"IPAddress":"172.18.0.9"}}}}`,
	}
	targets, err := newLabelDockerClient(containers, inspections).PublishedTargets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 6 {
		t.Fatalf("expected four Docker targets and two wildcard Tailscale targets, got %+v", targets)
	}
	tailscalePorts := make(map[uint16]bool)
	for _, target := range targets {
		if target.HostInterface == "tailscale0" {
			if target.NetworkPID != process.PID || target.NetworkNS != process.NetworkNS || !target.AutoTailscale {
				t.Fatalf("automatic Tailscale target has wrong provider namespace: %+v", target)
			}
			tailscalePorts[target.HostPort] = true
		}
	}
	if len(tailscalePorts) != 2 || !tailscalePorts[18080] || !tailscalePorts[15353] || tailscalePorts[13000] || tailscalePorts[14000] {
		t.Fatalf("automatic publication ignored Docker bind scope: %v", tailscalePorts)
	}
}

func TestAutomaticTailscalePublicationRequiresWildcardDockerBind(t *testing.T) {
	for _, raw := range []string{"", "0.0.0.0", "::"} {
		if !isWildcardDockerBind(raw) {
			t.Errorf("wildcard bind %q was rejected", raw)
		}
	}
	for _, raw := range []string{"127.0.0.1", "::1", "10.23.42.53", "not-an-ip"} {
		if isWildcardDockerBind(raw) {
			t.Errorf("scoped bind %q was accepted", raw)
		}
	}
}

func TestTailscaleAdvertisedRouteTracksWLANAndWithdrawsStaleRoute(t *testing.T) {
	providerLabels := `{"` + GUAMPNetworkNamespaceLabel + `":"tailscale0"}`
	containers := `[{"Id":"provider","State":"running","Labels":` + providerLabels + `}]`
	prefixes := []netip.Prefix{netip.MustParsePrefix("10.23.42.53/24")}
	var commands [][]string
	client := &DockerClient{
		wlanPrefixes: func() ([]netip.Prefix, error) { return prefixes, nil },
		http: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			var body string
			status := http.StatusOK
			switch {
			case request.Method == http.MethodGet && request.URL.Path == "/containers/json":
				body = containers
			case request.Method == http.MethodGet && request.URL.Path == "/containers/provider/json":
				body = `{"Id":"provider","State":{"Running":true},"Config":{"Labels":` + providerLabels + `}}`
			case request.Method == http.MethodPost && request.URL.Path == "/containers/provider/exec":
				var payload struct {
					Cmd []string `json:"Cmd"`
				}
				if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
					return nil, err
				}
				commands = append(commands, payload.Cmd)
				status, body = http.StatusCreated, `{"Id":"exec1"}`
			case request.Method == http.MethodPost && request.URL.Path == "/exec/exec1/start":
				body = ""
			case request.Method == http.MethodGet && request.URL.Path == "/exec/exec1/json":
				body = `{"ExitCode":0}`
			default:
				return nil, fmt.Errorf("unexpected Docker API request %s %s", request.Method, request.URL.Path)
			}
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
		})},
	}
	if err := client.ReconcileTailscaleRoutes(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := client.ReconcileTailscaleRoutes(context.Background()); err != nil {
		t.Fatal(err)
	}
	prefixes = []netip.Prefix{netip.MustParsePrefix("10.24.42.1/24")}
	if err := client.ReconcileTailscaleRoutes(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(commands) != 2 || commands[0][2] != "--advertise-exit-node" || commands[0][3] != "--advertise-routes=10.23.42.0/24" || commands[1][2] != "--advertise-exit-node" || commands[1][3] != "--advertise-routes=10.24.42.0/24" {
		t.Fatalf("WLAN route was not replaced without a stale prefix: %q", commands)
	}
	prefixes = nil
	if err := client.ReconcileTailscaleRoutes(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(commands) != 3 || commands[2][2] != "--advertise-exit-node" || commands[2][3] != "--advertise-routes=" {
		t.Fatalf("lost WLAN route was not withdrawn: %q", commands)
	}
}

func TestTailscaleManualRoutesIgnoreCurrentWLAN(t *testing.T) {
	manual := TailscaleRoutesConfig{Mode: "manual", Subnets: []string{"10.24.42.0/24"}}
	current := []netip.Prefix{netip.MustParsePrefix("10.23.42.53/24")}
	routes, err := desiredTailscaleRoutes(manual, current)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(routes, ",") != "10.24.42.0/24" {
		t.Fatalf("manual route followed current WLAN: %v", routes)
	}
	automatic, err := desiredTailscaleRoutes(TailscaleRoutesConfig{Mode: "automatic"}, current)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(automatic, ",") != "10.23.42.0/24" {
		t.Fatalf("automatic route did not follow current WLAN: %v", automatic)
	}
	changed, err := desiredTailscaleRoutes(TailscaleRoutesConfig{Mode: "automatic"}, []netip.Prefix{netip.MustParsePrefix("10.24.42.53/24")})
	if err != nil || strings.Join(changed, ",") != "10.24.42.0/24" {
		t.Fatalf("automatic route did not follow changed WLAN: %v, %v", changed, err)
	}
}

func TestNativeHostServiceUsesLoopbackIndependentOfWLAN(t *testing.T) {
	process, err := ReadProcessIdentity(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	providerLabels := `{"` + GUAMPNetworkNamespaceLabel + `":"tailscale0"}`
	client := newLabelDockerClient(
		`[{"Id":"provider","State":"running","Labels":`+providerLabels+`}]`,
		map[string]string{
			"provider": `{"Id":"provider","State":{"Running":true,"Pid":` + fmt.Sprint(process.PID) + `},"Config":{"Labels":` + providerLabels + `}}`,
		},
	)
	client.hostServices = []HostServicePublication{{
		Interface: "tailscale0", Protocol: "tcp", HostPort: 8022,
		TargetHost: "127.0.0.1", TargetPort: 8022,
	}}
	for _, wlan := range []string{"10.23.42.53/24", "10.24.42.71/24"} {
		client.wlanPrefixes = func() ([]netip.Prefix, error) {
			return []netip.Prefix{netip.MustParsePrefix(wlan)}, nil
		}
		targets, err := client.PublishedTargets(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(targets) != 1 || targets[0].TargetAddress != "127.0.0.1:8022" || targets[0].TargetNetPID != process.PID || targets[0].TargetNetNS != process.NetworkNS || targets[0].HostInterface != "tailscale0" {
			t.Fatalf("native host target changed with WLAN %s: %+v", wlan, targets)
		}
	}
}

func TestNativeHostServicesWaitForTailscaleProviderWithoutBreakingDockerTargets(t *testing.T) {
	client := newLabelDockerClient(
		`[{"Id":"app","State":"running","Ports":[{"IP":"127.0.0.1","PrivatePort":8080,"PublicPort":18080,"Type":"tcp"}]}]`,
		map[string]string{
			"app": `{"Id":"app","State":{"Running":true},"Config":{"Labels":{}},"NetworkSettings":{"Networks":{"bridge":{"IPAddress":"172.18.0.2"}}}}`,
		},
	)
	client.hostServices = []HostServicePublication{{
		Interface: "tailscale0", Protocol: "tcp", HostPort: 8022,
		TargetHost: "127.0.0.1", TargetPort: 8022,
	}}
	targets, err := client.PublishedTargets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 1 || targets[0].HostPort != 18080 || targets[0].HostIP != "127.0.0.1" {
		t.Fatalf("missing Tailscale provider affected normal Docker publication: %+v", targets)
	}
}

func TestNativeHostServicePublicationReappearsWhenProviderReturns(t *testing.T) {
	process, err := ReadProcessIdentity(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	providerLabels := `{"` + GUAMPNetworkNamespaceLabel + `":"tailscale0"}`
	client := newLabelDockerClient("[]", nil)
	client.hostServices = []HostServicePublication{{
		Interface: "tailscale0", Protocol: "tcp", HostPort: 8022,
		TargetHost: "127.0.0.1", TargetPort: 8022,
	}}
	targets, err := client.PublishedTargets(context.Background())
	if err != nil || len(targets) != 0 {
		t.Fatalf("host service was published without Tailscale: targets=%+v error=%v", targets, err)
	}
	client.http = &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		var body string
		switch request.URL.Path {
		case "/containers/json":
			body = `[{"Id":"provider","State":"running","Labels":` + providerLabels + `}]`
		case "/containers/provider/json":
			body = `{"Id":"provider","State":{"Running":true,"Pid":` + fmt.Sprint(process.PID) + `},"Config":{"Labels":` + providerLabels + `}}`
		default:
			return nil, fmt.Errorf("unexpected Docker API request %s", request.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})}
	targets, err = client.PublishedTargets(context.Background())
	if err != nil || len(targets) != 1 || targets[0].TargetAddress != "127.0.0.1:8022" {
		t.Fatalf("host service did not recover with the Tailscale provider: targets=%+v error=%v", targets, err)
	}
}

func newLabelDockerClient(containersJSON string, inspections map[string]string) *DockerClient {
	return &DockerClient{http: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		var body string
		switch request.URL.Path {
		case "/containers/json":
			body = containersJSON
		default:
			id := strings.TrimSuffix(strings.TrimPrefix(request.URL.Path, "/containers/"), "/json")
			var ok bool
			body, ok = inspections[id]
			if !ok || request.URL.Path != "/containers/"+id+"/json" {
				return nil, fmt.Errorf("unexpected Docker API path %s", request.URL.Path)
			}
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})}}
}

func inspectedLabelContainer(id, ip, label string, running bool) string {
	labels := "{}"
	if label != "" {
		labels = `{"net.guamp.publish.tcp":"` + label + `"}`
	}
	return fmt.Sprintf(`{"Id":%q,"State":{"Running":%t},"Config":{"Labels":%s},"NetworkSettings":{"Networks":{"bridge":{"IPAddress":%q}}}}`, id, running, labels, ip)
}

func TestDockerPublishedTargetsFromNativeLabelAndContainerIdentity(t *testing.T) {
	containers := `[{"Id":"abc123","Names":["/lan-probe"],"State":"running","Labels":{"net.guamp.publish.tcp":"10.23.42.53:18096:8080"}}]`
	client := newLabelDockerClient(containers, map[string]string{
		"abc123": inspectedLabelContainer("abc123", "172.18.0.2", "10.23.42.53:18096:8080", true),
	})
	targets, err := client.PublishedTargets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 1 || targets[0].HostIP != "10.23.42.53" || targets[0].HostPort != 18096 || targets[0].ContainerPort != 8080 || targets[0].Protocol != "tcp" || len(targets[0].ContainerIPs) != 1 || targets[0].ContainerIPs[0] != "172.18.0.2" {
		t.Fatalf("unexpected native publication target: %+v", targets)
	}

	client = newLabelDockerClient(containers, map[string]string{
		"abc123": inspectedLabelContainer("different-id", "172.18.0.2", "10.23.42.53:18096:8080", true),
	})
	if _, err := client.PublishedTargets(context.Background()); err == nil || !strings.Contains(err.Error(), "identity mismatch") {
		t.Fatalf("container identity mismatch was accepted: %v", err)
	}
}

func TestDockerPublishedTargetsFromMultipleTCPDeclarationsInOneLabel(t *testing.T) {
	label := "10.23.42.53:53:53,10.23.42.53:8081:80"
	containers := `[{"Id":"abc123","Names":["/pihole"],"State":"running","Labels":{"net.guamp.publish.tcp":"` + label + `"}}]`
	client := newLabelDockerClient(containers, map[string]string{
		"abc123": inspectedLabelContainer("abc123", "172.17.0.8", label, true),
	})
	targets, err := client.PublishedTargets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 2 {
		t.Fatalf("expected two TCP targets, got %+v", targets)
	}
	want := []PublishedTarget{
		{HostIP: "10.23.42.53", HostPort: 53, ContainerIPs: []string{"172.17.0.8"}, ContainerPort: 53, Protocol: "tcp"},
		{HostIP: "10.23.42.53", HostPort: 8081, ContainerIPs: []string{"172.17.0.8"}, ContainerPort: 80, Protocol: "tcp"},
	}
	for index := range want {
		if targets[index].HostIP != want[index].HostIP || targets[index].HostPort != want[index].HostPort || targets[index].ContainerPort != want[index].ContainerPort || targets[index].Protocol != want[index].Protocol {
			t.Fatalf("target %d = %+v, want %+v", index, targets[index], want[index])
		}
	}
}

func TestDockerPublishedTargetsPiHoleTCPListAndUDPLabel(t *testing.T) {
	tcpLabel := "10.23.42.53:53:53,10.23.42.53:8081:80"
	udpLabel := "10.23.42.53:53:53"
	containers := `[{"Id":"pihole","State":"running","Labels":{"net.guamp.publish.tcp":"` + tcpLabel + `","net.guamp.publish.udp":"` + udpLabel + `"}}]`
	inspection := `{"Id":"pihole","State":{"Running":true},"Config":{"Labels":{"net.guamp.publish.tcp":"` + tcpLabel + `","net.guamp.publish.udp":"` + udpLabel + `"}},"NetworkSettings":{"Networks":{"bridge":{"IPAddress":"172.17.0.8"}}}}`
	client := newLabelDockerClient(containers, map[string]string{"pihole": inspection})
	targets, err := client.PublishedTargets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string]uint16, len(targets))
	for _, target := range targets {
		got[fmt.Sprintf("%s/%d", target.Protocol, target.HostPort)] = target.ContainerPort
	}
	want := map[string]uint16{"tcp/53": 53, "tcp/8081": 80, "udp/53": 53}
	if len(got) != len(want) {
		t.Fatalf("got targets %+v, want TCP DNS, TCP HTTP, and UDP DNS", targets)
	}
	for key, port := range want {
		if got[key] != port {
			t.Errorf("target %s container port = %d, want %d (all=%+v)", key, got[key], port, targets)
		}
	}
}

func TestDockerPublishedTargetsTrackContainerIPLabelAndLifecycle(t *testing.T) {
	containers := `[{"Id":"abc123","State":"running","Labels":{"net.guamp.publish.tcp":"10.23.42.53:18096:8080"}}]`
	client := newLabelDockerClient(containers, map[string]string{
		"abc123": inspectedLabelContainer("abc123", "172.18.0.3", "10.23.42.53:18096:8080", true),
	})
	targets, err := client.PublishedTargets(context.Background())
	if err != nil || len(targets) != 1 || targets[0].ContainerIPs[0] != "172.18.0.3" {
		t.Fatalf("changed container IP was not reflected: targets=%+v err=%v", targets, err)
	}

	changedDeclaration := `[{"Id":"abc123","State":"running","Labels":{"net.guamp.publish.tcp":"10.23.42.53:18097:8081"}}]`
	client = newLabelDockerClient(changedDeclaration, map[string]string{
		"abc123": inspectedLabelContainer("abc123", "172.18.0.3", "10.23.42.53:18097:8081", true),
	})
	targets, err = client.PublishedTargets(context.Background())
	if err != nil || len(targets) != 1 || targets[0].HostPort != 18097 || targets[0].ContainerPort != 8081 {
		t.Fatalf("changed declaration was not reflected: targets=%+v err=%v", targets, err)
	}

	client = newLabelDockerClient(containers, map[string]string{
		"abc123": inspectedLabelContainer("abc123", "172.18.0.3", "", true),
	})
	targets, err = client.PublishedTargets(context.Background())
	if err != nil || len(targets) != 0 {
		t.Fatalf("removed label remained published: targets=%+v err=%v", targets, err)
	}

	client = newLabelDockerClient(`[{"Id":"abc123","State":"exited","Labels":{"net.guamp.publish.tcp":"10.23.42.53:18096:8080"}}]`, nil)
	targets, err = client.PublishedTargets(context.Background())
	if err != nil || len(targets) != 0 {
		t.Fatalf("stopped container remained published: targets=%+v err=%v", targets, err)
	}

	client = newLabelDockerClient(`[]`, nil)
	targets, err = client.PublishedTargets(context.Background())
	if err != nil || len(targets) != 0 {
		t.Fatalf("removed container remained published: targets=%+v err=%v", targets, err)
	}
}

func TestDockerPublishedTargetsRejectMalformedAndDuplicateNativeLabels(t *testing.T) {
	malformedContainers := `[{"Id":"abc123","State":"running","Labels":{"net.guamp.publish.tcp":"0.0.0.0:18096:8080"}}]`
	malformed := newLabelDockerClient(malformedContainers, map[string]string{
		"abc123": inspectedLabelContainer("abc123", "172.18.0.2", "0.0.0.0:18096:8080", true),
	})
	if _, err := malformed.PublishedTargets(context.Background()); err == nil {
		t.Fatal("malformed wildcard label was accepted")
	}

	containers := `[{"Id":"abc123","State":"running","Labels":{"net.guamp.publish.tcp":"10.23.42.53:18096:8080"}},{"Id":"def456","State":"running","Labels":{"net.guamp.publish.tcp":"10.23.42.53:18096:8081"}}]`
	duplicate := newLabelDockerClient(containers, map[string]string{
		"abc123": inspectedLabelContainer("abc123", "172.18.0.2", "10.23.42.53:18096:8080", true),
		"def456": inspectedLabelContainer("def456", "172.18.0.3", "10.23.42.53:18096:8081", true),
	})
	if _, err := duplicate.PublishedTargets(context.Background()); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate host allocation was accepted: %v", err)
	}
}

func TestDockerPublishedTargetsRejectsNativeAndDockerPortCollision(t *testing.T) {
	containers := `[{"Id":"abc123","State":"running","Ports":[{"IP":"10.23.42.53","PrivatePort":8080,"PublicPort":18096,"Type":"tcp"}],"Labels":{"net.guamp.publish.tcp":"10.23.42.53:18096:8081"}}]`
	client := newLabelDockerClient(containers, map[string]string{
		"abc123": inspectedLabelContainer("abc123", "172.18.0.2", "10.23.42.53:18096:8081", true),
	})
	if _, err := client.PublishedTargets(context.Background()); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("Docker port/native label collision was accepted: %v", err)
	}
}

func TestDockerPublishedTargetsAllowsTCPAndUDPOnSameHostPort(t *testing.T) {
	containers := `[{"Id":"abc123","State":"running","Labels":{"net.guamp.publish.tcp":"10.23.42.53:18096:8080","net.guamp.publish.udp":"10.23.42.53:18096:5353"}}]`
	inspection := `{"Id":"abc123","State":{"Running":true},"Config":{"Labels":{"net.guamp.publish.tcp":"10.23.42.53:18096:8080","net.guamp.publish.udp":"10.23.42.53:18096:5353"}},"NetworkSettings":{"Networks":{"bridge":{"IPAddress":"172.18.0.2"}}}}`
	client := newLabelDockerClient(containers, map[string]string{"abc123": inspection})
	targets, err := client.PublishedTargets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 2 {
		t.Fatalf("expected both protocols, got %+v", targets)
	}
	protocols := map[string]bool{}
	for _, target := range targets {
		if target.HostIP != "10.23.42.53" || target.HostPort != 18096 {
			t.Fatalf("protocol lost shared host binding: %+v", target)
		}
		protocols[target.Protocol] = true
	}
	if !protocols["tcp"] || !protocols["udp"] {
		t.Fatalf("missing TCP or UDP target: %+v", targets)
	}
}

func TestDockerPublishedTargetsFromUDPLabelAndRemoval(t *testing.T) {
	containers := `[{"Id":"udp123","State":"running","Labels":{"net.guamp.publish.udp":"10.23.42.53:18096:5353"}}]`
	inspection := `{"Id":"udp123","State":{"Running":true},"Config":{"Labels":{"net.guamp.publish.udp":"10.23.42.53:18096:5353"}},"NetworkSettings":{"Networks":{"bridge":{"IPAddress":"172.18.0.8"}}}}`
	client := newLabelDockerClient(containers, map[string]string{"udp123": inspection})
	targets, err := client.PublishedTargets(context.Background())
	if err != nil || len(targets) != 1 || targets[0].Protocol != "udp" || targets[0].HostIP != "10.23.42.53" || targets[0].HostPort != 18096 || targets[0].ContainerPort != 5353 || targets[0].ContainerIPs[0] != "172.18.0.8" {
		t.Fatalf("UDP label was not discovered from its container: targets=%+v err=%v", targets, err)
	}

	removedInspection := `{"Id":"udp123","State":{"Running":true},"Config":{"Labels":{}},"NetworkSettings":{"Networks":{"bridge":{"IPAddress":"172.18.0.8"}}}}`
	client = newLabelDockerClient(containers, map[string]string{"udp123": removedInspection})
	targets, err = client.PublishedTargets(context.Background())
	if err != nil || len(targets) != 0 {
		t.Fatalf("removed UDP label remained published: targets=%+v err=%v", targets, err)
	}
}
