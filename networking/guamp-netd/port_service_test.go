package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestPublisherCommandPreflightsThenStartsWithoutSetup(t *testing.T) {
	var calls []string
	preflight := func(context.Context, *Config) error {
		calls = append(calls, "preflight")
		return nil
	}
	publisher := func(context.Context, *Config) error {
		calls = append(calls, "publisher")
		return nil
	}
	if err := runPublisherCommand(context.Background(), &Config{}, preflight, publisher); err != nil {
		t.Fatal(err)
	}
	if strings.Join(calls, ",") != "preflight,publisher" {
		t.Fatalf("unexpected publisher command order: %v", calls)
	}
}

type publisherVethExecutor struct {
	calls   []string
	present bool
	ns      string
}

func (e *publisherVethExecutor) Run(_ context.Context, name string, args ...string) (string, error) {
	call := name + " " + strings.Join(args, " ")
	e.calls = append(e.calls, call)
	if name != "ip" {
		return "", fmt.Errorf("unexpected command %q", call)
	}
	joined := strings.Join(args, " ")
	for _, iface := range []string{"guamp-host", "guamp-wan"} {
		if !strings.Contains(joined, "show dev "+iface) {
			continue
		}
		if !e.present || e.ns == "host" && iface == "guamp-wan" || e.ns == "guest" && iface == "guamp-host" {
			return "", fmt.Errorf("Cannot find device %q", iface)
		}
		if strings.Contains(joined, "-d link") {
			if iface == "guamp-host" {
				return `[{"ifindex":41,"iflink":40,"ifname":"guamp-host","mtu":1500,"flags":["UP"],"linkinfo":{"info_kind":"veth"}}]`, nil
			}
			return `[{"ifindex":40,"iflink":41,"ifname":"guamp-wan","mtu":1500,"flags":["UP"],"linkinfo":{"info_kind":"veth"}}]`, nil
		}
		if strings.Contains(joined, "addr show") {
			if iface == "guamp-host" {
				return `[{"ifindex":41,"ifname":"guamp-host","addr_info":[]}]`, nil
			}
			return `[{"ifindex":40,"ifname":"guamp-wan","addr_info":[]}]`, nil
		}
	}
	return "", fmt.Errorf("unexpected command %q", call)
}

func TestPublisherPrerequisiteVethValidationIsReadOnly(t *testing.T) {
	for _, present := range []bool{true, false} {
		hostExecutor := &publisherVethExecutor{present: present, ns: "host"}
		guestExecutor := &publisherVethExecutor{present: present, ns: "guest"}
		backend := NewHostNetworkBackend(hostExecutor)
		guest := &NetworkBackend{Executor: guestExecutor}
		err := validatePublisherVeth(context.Background(), backend, guest, "guamp-host", "guamp-wan")
		if present && err != nil {
			t.Fatalf("valid VETH rejected: %v", err)
		}
		if !present && err == nil {
			t.Fatal("missing VETH accepted by publisher startup")
		}
		for _, executor := range []*publisherVethExecutor{hostExecutor, guestExecutor} {
			for _, call := range executor.calls {
				if strings.Contains(call, " link set ") || strings.Contains(call, " link add ") || strings.Contains(call, " link del ") || strings.Contains(call, " addr add ") || strings.Contains(call, " addr replace ") || strings.Contains(call, " route add ") || strings.Contains(call, " route replace ") || strings.Contains(call, "iptables ") {
					t.Fatalf("publisher prerequisite validation mutated networking: %s", call)
				}
			}
		}
	}
}
