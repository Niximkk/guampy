package main

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
)

type acquisitionExecutor struct {
	hostLink, guestLink string
	guestPrefix         string
	wrongHostGuest      bool
	wrongGuestHost      bool
}

func (e acquisitionExecutor) Run(_ context.Context, name string, args ...string) (string, error) {
	cmd := name + " " + strings.Join(args, " ")
	guestNamespace := strings.Contains(name, "busybox")
	if e.guestPrefix != "" && strings.Contains(name, "busybox") {
		if !strings.Contains(cmd, e.guestPrefix) {
			return "", errors.New("Docker namespace identity mismatch")
		}
	}
	if strings.Contains(cmd, "link show dev guamp-host") {
		if guestNamespace && !e.wrongGuestHost {
			return "", errors.New("device does not exist")
		}
		if guestNamespace {
			return e.hostLink, nil
		}
		if e.hostLink == "missing" {
			return "", errors.New("device does not exist")
		}
		return e.hostLink, nil
	}
	if strings.Contains(cmd, "link show dev guamp-wan") {
		if !guestNamespace && !e.wrongHostGuest {
			return "", errors.New("device does not exist")
		}
		if !guestNamespace {
			return e.guestLink, nil
		}
		if e.guestLink == "missing" {
			return "", errors.New("device does not exist")
		}
		return e.guestLink, nil
	}
	if strings.Contains(cmd, "addr show dev") {
		index := 41
		if strings.Contains(cmd, "guamp-wan") {
			index = 40
		}
		iface := "guamp-host"
		if index == 40 {
			iface = "guamp-wan"
		}
		return `[{"ifindex":` + strconv.Itoa(index) + `,"ifname":"` + iface + `","addr_info":[]}]`, nil
	}
	return "", errors.New("unexpected command: " + cmd)
}

func acquisitionLinks() (string, string) {
	return `[{"ifindex":41,"iflink":40,"ifname":"guamp-host","mtu":1500,"linkinfo":{"info_kind":"veth"}}]`,
		`[{"ifindex":40,"iflink":41,"ifname":"guamp-wan","mtu":1500,"linkinfo":{"info_kind":"veth"}}]`
}

func runAcquire(t *testing.T, executor CommandExecutor, create func(string, string) error) (VethAcquisitionResult, error, int) {
	t.Helper()
	host := NewHostNetworkBackend(executor)
	guest, err := NewNamespaceNetworkBackend(executor, "/proc/42/fd/7", "/bin/busybox")
	if err != nil {
		t.Fatal(err)
	}
	created := 0
	ops := SystemLinkOperations{Create: func(h, g string, _ *os.File) (VethAcquisitionResult, error) {
		created++
		if create != nil {
			if err := create(h, g); err != nil {
				return VethAcquisitionResult{State: VethCreated}, err
			}
		}
		return VethAcquisitionResult{State: VethCreated, HostIndex: 41, PeerIndex: 40, MTU: 1500}, nil
	}}
	result, err := ops.AcquireVethPair(context.Background(), host, guest, nil, "guamp-host", "guamp-wan")
	return result, err, created
}

func TestAcquireVethPairCreatedWhenBothMissing(t *testing.T) {
	result, err, created := runAcquire(t, acquisitionExecutor{hostLink: "missing", guestLink: "missing"}, nil)
	if err != nil || result.State != VethCreated || created != 1 {
		t.Fatalf("result=%+v err=%v created=%d", result, err, created)
	}
}

func TestAcquireVethPairAdoptsValidPair(t *testing.T) {
	host, guest := acquisitionLinks()
	result, err, created := runAcquire(t, acquisitionExecutor{hostLink: host, guestLink: guest}, nil)
	if err != nil || result.State != VethAdopted || created != 0 {
		t.Fatalf("result=%+v err=%v created=%d", result, err, created)
	}
}

func TestAcquireVethPairRejectsAmbiguousStates(t *testing.T) {
	host, guest := acquisitionLinks()
	tests := []struct{ name, host, guest string }{
		{"host only", host, "missing"}, {"guest only", "missing", guest},
		{"incorrect peer indexes", strings.Replace(host, `"iflink":40`, `"iflink":99`, 1), guest},
		{"incorrect MTU", strings.Replace(host, `"mtu":1500`, `"mtu":1400`, 1), guest},
		{"wrong link kind", strings.Replace(host, `"info_kind":"veth"`, `"info_kind":"dummy"`, 1), guest},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err, created := runAcquire(t, acquisitionExecutor{hostLink: test.host, guestLink: test.guest}, nil)
			if err == nil || created != 0 {
				t.Fatalf("err=%v created=%d", err, created)
			}
		})
	}
}

func TestAcquireVethPairRejectsDockerNamespaceIdentityMismatch(t *testing.T) {
	host, guest := acquisitionLinks()
	_, err, created := runAcquire(t, acquisitionExecutor{hostLink: host, guestLink: guest, guestPrefix: "/proc/other/fd/7"}, nil)
	if err == nil || created != 0 {
		t.Fatalf("err=%v created=%d", err, created)
	}
}

func TestAcquireVethPairRejectsEndpointsInWrongNamespaces(t *testing.T) {
	host, guest := acquisitionLinks()
	for _, test := range []struct {
		name     string
		executor acquisitionExecutor
	}{
		{"guest endpoint is in host", acquisitionExecutor{hostLink: host, guestLink: guest, wrongHostGuest: true}},
		{"host endpoint is in Docker", acquisitionExecutor{hostLink: host, guestLink: guest, wrongGuestHost: true}},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err, created := runAcquire(t, test.executor, nil)
			if err == nil || created != 0 {
				t.Fatalf("err=%v created=%d", err, created)
			}
		})
	}
}

type orphanRecoveryExecutor struct {
	hostLink, guestLink string
	failHostInspection  bool
}

func (e *orphanRecoveryExecutor) Run(_ context.Context, name string, args ...string) (string, error) {
	command := strings.Join(args, " ")
	guestNamespace := strings.Contains(name, "busybox")
	if strings.Contains(command, "link show dev guamp-host") {
		if !guestNamespace && e.failHostInspection {
			e.failHostInspection = false
			return "", errors.New("injected immediate endpoint inspection failure")
		}
		if guestNamespace || e.hostLink == "missing" {
			return "", errors.New("device does not exist")
		}
		return e.hostLink, nil
	}
	if strings.Contains(command, "link show dev guamp-wan") {
		if !guestNamespace || e.guestLink == "missing" {
			return "", errors.New("device does not exist")
		}
		return e.guestLink, nil
	}
	if strings.Contains(command, "addr show dev") {
		index := 41
		if strings.Contains(command, "guamp-wan") {
			index = 40
		}
		iface := "guamp-host"
		if index == 40 {
			iface = "guamp-wan"
		}
		return `[{"ifindex":` + strconv.Itoa(index) + `,"ifname":"` + iface + `","addr_info":[]}]`, nil
	}
	return "", errors.New("unexpected command: " + name + " " + command)
}

func TestCreatedVethInspectionFailureCanBeAdoptedOnRetry(t *testing.T) {
	executor := &orphanRecoveryExecutor{hostLink: "missing", guestLink: "missing"}
	hostBackend := NewHostNetworkBackend(executor)
	guestBackend, err := NewNamespaceNetworkBackend(executor, "/proc/42/fd/7", "/bin/busybox")
	if err != nil {
		t.Fatal(err)
	}
	host, guest := acquisitionLinks()
	ops := SystemLinkOperations{
		Create: func(_, _ string, _ *os.File) (VethAcquisitionResult, error) {
			executor.hostLink, executor.guestLink = host, guest
			executor.failHostInspection = true
			return VethAcquisitionResult{State: VethCreated, GuestInNamespace: true, HostIndex: 41, PeerIndex: 40, MTU: 1500}, nil
		},
		ValidateCreated: func(ctx context.Context, hostBackend, guestBackend *NetworkBackend, host, guest string) error {
			_, present, err := InspectVethPair(ctx, hostBackend, guestBackend, host, guest)
			if err != nil {
				return err
			}
			if !present {
				return errors.New("created pair disappeared")
			}
			return nil
		},
	}
	result, err := ops.AcquireVethPair(context.Background(), hostBackend, guestBackend, nil, "guamp-host", "guamp-wan")
	if err == nil || result.State != VethCreated || result.HostIndex != 41 {
		t.Fatalf("expected owned recoverable orphan, result=%+v err=%v", result, err)
	}
	result, err = (SystemLinkOperations{}).AcquireVethPair(context.Background(), hostBackend, guestBackend, nil, "guamp-host", "guamp-wan")
	if err != nil || result.State != VethAdopted {
		t.Fatalf("valid orphan was not adopted on retry: result=%+v err=%v", result, err)
	}
}

func TestCreatedVethOwnershipRequiresMatchingEndpointIdentity(t *testing.T) {
	result := VethAcquisitionResult{State: VethCreated, HostIndex: 41, PeerIndex: 40, MTU: 1500}
	endpoint := &LinkEndpoint{Name: "guamp-host", Kind: "veth", Index: 41, PeerIndex: 40, MTU: 1500}
	if !result.OwnsHostEndpoint(endpoint) {
		t.Fatal("matching created endpoint was not recognized")
	}
	for _, mutate := range []func(*LinkEndpoint){
		func(e *LinkEndpoint) { e.Index++ },
		func(e *LinkEndpoint) { e.PeerIndex++ },
		func(e *LinkEndpoint) { e.MTU++ },
		func(e *LinkEndpoint) { e.Kind = "dummy" },
	} {
		changed := *endpoint
		mutate(&changed)
		if result.OwnsHostEndpoint(&changed) {
			t.Fatal("changed endpoint was treated as owned")
		}
	}
}

func TestCreatedVethWithoutIdentityReportsOrphanWithoutDeletion(t *testing.T) {
	executor := &testExecutor{}
	err := cleanupCreatedVeth(context.Background(), NewHostNetworkBackend(executor), "guamp-host", VethAcquisitionResult{State: VethCreated, GuestInNamespace: true})
	if err == nil || !strings.Contains(err.Error(), "recoverable orphan") {
		t.Fatalf("expected recoverable orphan error, got %v", err)
	}
	if len(executor.calls) != 0 {
		t.Fatalf("unidentified interface was touched: %v", executor.calls)
	}
}
