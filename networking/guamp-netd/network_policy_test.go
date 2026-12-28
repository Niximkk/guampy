package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type policyExecutor struct {
	calls      []string
	ruleOutput string
	failOn     string
}

func (f *policyExecutor) Run(
	_ context.Context,
	name string,
	args ...string,
) (string, error) {
	call := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, call)

	if f.failOn != "" && strings.Contains(call, f.failOn) {
		return "", errors.New("injected failure")
	}

	if name == "ip" && strings.Contains(call, "rule show") {
		return f.ruleOutput, nil
	}

	if name == "iptables" && strings.Contains(call, "-S") {
		if strings.Contains(call, "-t filter") {
			return strings.Join([]string{
				"-P FORWARD ACCEPT",
				"-A FORWARD -j nm_mdmprxy_iface_pkt_fwder",
				"-A FORWARD -j oem_fwd",
				"-A FORWARD -j fw_FORWARD",
				"-A FORWARD -j bw_FORWARD",
				"-A FORWARD -j tetherctrl_FORWARD",
			}, "\n"), nil
		}

		if strings.Contains(call, "-t nat") {
			return strings.Join([]string{
				"-P POSTROUTING ACCEPT",
				"-A POSTROUTING -j nm_mdmprxy_masquerade_skip",
				"-A POSTROUTING -j oem_nat_post",
				"-A POSTROUTING -j tetherctrl_nat_POSTROUTING",
			}, "\n"), nil
		}
	}

	return "", nil
}

func TestNetworkPolicyApplyInstallsInboundRoute(t *testing.T) {
	manager, _, _, _ := newTestManager(t)
	executor := &policyExecutor{}
	policy := NewNetworkPolicy(executor, manager.Config)

	if err := policy.Apply(context.Background()); err != nil {
		t.Fatal(err)
	}

	calls := strings.Join(executor.calls, "\\n")

	expected := "rule add priority 9001 to 10.254.77.0/30 table main"
	if !strings.Contains(calls, expected) {
		t.Fatalf("missing inbound route installation: %s", expected)
	}
}

func TestNetworkPolicyApply(t *testing.T) {
	manager, _, _, _ := newTestManager(t)

	executor := &policyExecutor{}
	policy := NewNetworkPolicy(executor, manager.Config)

	if err := policy.Apply(context.Background()); err != nil {
		t.Fatal(err)
	}

	calls := strings.Join(executor.calls, "\n")

	expected := []string{
		"-N GUAMP_FWD",
		"-N GUAMP_NAT",
		"-I GUAMP_FWD 1 -i guamp-host -o wlan0 -s 10.254.77.0/30 -m comment --comment GUAMP:RULE:GUAMP_FWD -j ACCEPT",
		"--ctstate ESTABLISHED,RELATED",
		"-I GUAMP_NAT 1 -s 10.254.77.0/30 -o wlan0 -m comment --comment GUAMP:RULE:GUAMP_NAT -j MASQUERADE",
		"GUAMP:JUMP:NAT -j GUAMP_NAT",
		"-I FORWARD 5 -m comment --comment GUAMP:JUMP:FWD -j GUAMP_FWD",
		"rule add priority 9000 from 10.254.77.0/30 table wlan0",
	}

	for _, item := range expected {
		if !strings.Contains(calls, item) {
			t.Errorf("missing command: %s", item)
		}
	}

	if strings.Index(calls, "-I FORWARD 5") <
		strings.Index(calls, "tetherctrl_FORWARD") {
		t.Fatal("GUAMP jump was not installed after inspecting Android rules")
	}
}

func TestNetworkPolicyValidateExistingMarkedResourcesWithoutMutation(t *testing.T) {
	manager, _, _, _ := newTestManager(t)
	executor := newOwnershipFirewallExecutor()
	executor.chains["filter"]["GUAMP_FWD"] = []string{
		"-m comment --comment GUAMP:CHAIN:GUAMP_FWD -j RETURN",
		"-i guamp-host -o wlan0 -s 10.254.77.0/30 -m comment --comment GUAMP:RULE:GUAMP_FWD -j ACCEPT",
	}
	executor.chains["nat"]["GUAMP_NAT"] = []string{
		"-m comment --comment GUAMP:CHAIN:GUAMP_NAT -j RETURN",
		"-s 10.254.77.0/30 -o wlan0 -m comment --comment GUAMP:RULE:GUAMP_NAT -j MASQUERADE",
	}
	executor.chains["filter"]["FORWARD"] = []string{"-m comment --comment GUAMP:JUMP:FWD -j GUAMP_FWD"}
	executor.chains["nat"]["POSTROUTING"] = []string{"-m comment --comment GUAMP:JUMP:NAT -j GUAMP_NAT"}
	policy := NewNetworkPolicy(executor, manager.Config)
	if err := policy.ValidateExisting(context.Background()); err != nil {
		t.Fatal(err)
	}
	if policy.routeCreated || policy.inboundRouteCreated || len(policy.ownedRules) != 0 || len(policy.ownedChains) != 0 {
		t.Fatal("read-only validation claimed existing resources")
	}
	for _, call := range executor.calls {
		if strings.Contains(call, "-N ") || strings.Contains(call, "-A ") || strings.Contains(call, "-I ") || strings.Contains(call, "rule add") {
			t.Fatalf("validation mutated network state: %s", call)
		}
	}
}

func TestNetworkPolicyValidateExistingRejectsUnownedChainRule(t *testing.T) {
	manager, _, _, _ := newTestManager(t)
	executor := newOwnershipFirewallExecutor()
	executor.chains["filter"]["GUAMP_FWD"] = []string{"-j ACCEPT"}
	policy := NewNetworkPolicy(executor, manager.Config)
	if err := policy.ValidateExisting(context.Background()); err == nil {
		t.Fatal("expected unowned rule rejection")
	}
}

func setupAndroidExistingPolicy(executor *ownershipFirewallExecutor) {
	executor.chains["filter"]["GUAMP_FWD"] = []string{
		`-d 10.254.77.0/30 -i wlan0 -o guamp-host -m conntrack --ctstate RELATED,ESTABLISHED -m comment --comment "GUAMP:RULE:GUAMP_FWD" -j ACCEPT`,
		`-s 10.254.77.0/30 -i guamp-host -o wlan0 -m comment --comment "GUAMP:RULE:GUAMP_FWD" -j ACCEPT`,
		`-m comment --comment "GUAMP:CHAIN:GUAMP_FWD" -j RETURN`,
	}
	executor.chains["nat"]["GUAMP_NAT"] = []string{
		`-s 10.254.77.0/30 -o wlan0 -m comment --comment "GUAMP:RULE:GUAMP_NAT" -j MASQUERADE`,
		`-m comment --comment "GUAMP:CHAIN:GUAMP_NAT" -j RETURN`,
	}
	executor.chains["filter"]["FORWARD"] = []string{`-m comment --comment "GUAMP:JUMP:FWD" -j GUAMP_FWD`}
	executor.chains["nat"]["POSTROUTING"] = []string{`-m comment --comment "GUAMP:JUMP:NAT" -j GUAMP_NAT`}
}

func TestNetworkPolicyAcceptsAndroidExistingRuleOrderAndIsIdempotent(t *testing.T) {
	manager, _, _, _ := newTestManager(t)
	executor := newOwnershipFirewallExecutor()
	setupAndroidExistingPolicy(executor)
	policy := NewNetworkPolicy(executor, manager.Config)
	if err := policy.ValidateExisting(context.Background()); err != nil {
		t.Fatalf("Android rules rejected: %v", err)
	}
	beforeApply := len(executor.calls)
	if err := policy.Apply(context.Background()); err != nil {
		t.Fatalf("Apply rejected Android rules: %v", err)
	}
	for _, call := range executor.calls[beforeApply:] {
		if strings.Contains(call, " -N ") || strings.Contains(call, " -A ") || strings.Contains(call, " -I ") || strings.Contains(call, "rule add") {
			t.Fatalf("Apply duplicated existing Android rule: %s", call)
		}
	}
	if err := policy.Remove(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(executor.chains["filter"]["GUAMP_FWD"]) != 3 || len(executor.chains["nat"]["GUAMP_NAT"]) != 2 ||
		len(executor.chains["filter"]["FORWARD"]) != 1 || len(executor.chains["nat"]["POSTROUTING"]) != 1 {
		t.Fatal("Remove changed preexisting Android policy resources")
	}
}

func TestNetworkPolicyRejectsAlteredIncompleteDuplicateAndUnknownExistingRules(t *testing.T) {
	manager, _, _, _ := newTestManager(t)
	for _, test := range []struct {
		name   string
		mutate func(*ownershipFirewallExecutor)
	}{
		{"altered interface", func(e *ownershipFirewallExecutor) {
			e.chains["filter"]["GUAMP_FWD"][0] = strings.Replace(e.chains["filter"]["GUAMP_FWD"][0], "-o guamp-host", "-o rmnet_data0", 1)
		}},
		{"incomplete conntrack", func(e *ownershipFirewallExecutor) {
			e.chains["filter"]["GUAMP_FWD"][0] = strings.Replace(e.chains["filter"]["GUAMP_FWD"][0], "-m conntrack --ctstate RELATED,ESTABLISHED ", "", 1)
		}},
		{"duplicate rule", func(e *ownershipFirewallExecutor) {
			e.chains["filter"]["GUAMP_FWD"] = append(e.chains["filter"]["GUAMP_FWD"], e.chains["filter"]["GUAMP_FWD"][0])
		}},
		{"unknown rule", func(e *ownershipFirewallExecutor) {
			e.chains["filter"]["GUAMP_FWD"] = append(e.chains["filter"]["GUAMP_FWD"], `-i wlan0 -o guamp-host -j ACCEPT`)
		}},
		{"altered NAT target", func(e *ownershipFirewallExecutor) {
			e.chains["nat"]["GUAMP_NAT"][0] = strings.Replace(e.chains["nat"]["GUAMP_NAT"][0], "MASQUERADE", "ACCEPT", 1)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			executor := newOwnershipFirewallExecutor()
			setupAndroidExistingPolicy(executor)
			test.mutate(executor)
			policy := NewNetworkPolicy(executor, manager.Config)
			if err := policy.ValidateExisting(context.Background()); err == nil {
				t.Fatal("expected existing policy rejection")
			}
		})
	}
}

func androidFirewallSnapshot() string {
	return `*filter
:INPUT ACCEPT [0:0]
:FORWARD ACCEPT [0:0]
:OUTPUT ACCEPT [0:0]
:GUAMP_FWD - [0:0]
-A GUAMP_FWD -d 10.254.77.0/30 -i wlan0 -o guamp-host -m conntrack --ctstate RELATED,ESTABLISHED -m comment --comment "GUAMP:RULE:GUAMP_FWD" -j ACCEPT
-A GUAMP_FWD -s 10.254.77.0/30 -i guamp-host -o wlan0 -m comment --comment "GUAMP:RULE:GUAMP_FWD" -j ACCEPT
-A GUAMP_FWD -m comment --comment "GUAMP:CHAIN:GUAMP_FWD" -j RETURN
-A FORWARD -m comment --comment "GUAMP:JUMP:FWD" -j GUAMP_FWD
COMMIT
*nat
:PREROUTING ACCEPT [0:0]
:POSTROUTING ACCEPT [0:0]
:GUAMP_NAT - [0:0]
-A GUAMP_NAT -s 10.254.77.0/30 -o wlan0 -m comment --comment "GUAMP:RULE:GUAMP_NAT" -j MASQUERADE
-A GUAMP_NAT -m comment --comment "GUAMP:CHAIN:GUAMP_NAT" -j RETURN
-A POSTROUTING -m comment --comment "GUAMP:JUMP:NAT" -j GUAMP_NAT
COMMIT
`
}

func TestNetworkPolicyFirewallSnapshotAcceptsValidatedAndroidPolicy(t *testing.T) {
	manager, _, _, _ := newTestManager(t)
	executor := newOwnershipFirewallExecutor()
	setupAndroidExistingPolicy(executor)
	policy := NewNetworkPolicy(executor, manager.Config)
	if err := policy.ValidateExisting(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := policy.ValidateFirewallSnapshot(androidFirewallSnapshot()); err != nil {
		t.Fatalf("valid Android firewall rejected: %v", err)
	}
}

func TestNetworkPolicyFirewallSnapshotRejectsResidualAndConflictingReferences(t *testing.T) {
	manager, _, _, _ := newTestManager(t)
	base := androidFirewallSnapshot()
	for _, test := range []struct{ name, table, insertion string }{
		{"unknown chain", "filter", ":GUAMP_OLD - [0:0]"},
		{"unknown GUAMP comment", "filter", `-A INPUT -m comment --comment "GUAMP:UNRELATED" -j ACCEPT`},
		{"INPUT conflict", "filter", `-A INPUT -d 10.254.77.0/30 -j ACCEPT`},
		{"OUTPUT conflict", "filter", `-A OUTPUT -o guamp-host -j ACCEPT`},
		{"FORWARD conflict", "filter", `-A FORWARD -i guamp-host -j ACCEPT`},
		{"POSTROUTING conflict", "nat", `-A POSTROUTING -s 10.254.77.0/30 -j ACCEPT`},
	} {
		t.Run(test.name, func(t *testing.T) {
			start := strings.Index(base, "*"+test.table+"\n")
			commit := strings.Index(base[start:], "COMMIT") + start
			snapshot := base[:commit] + test.insertion + "\n" + base[commit:]
			policy := NewNetworkPolicy(newOwnershipFirewallExecutor(), manager.Config)
			if err := policy.ValidateFirewallSnapshot(snapshot); err == nil {
				t.Fatal("expected residual or conflict rejection")
			}
		})
	}
}

func TestNetworkPolicyFirewallSnapshotRejectsDuplicateAndDanglingJumps(t *testing.T) {
	manager, _, _, _ := newTestManager(t)
	base := androidFirewallSnapshot()
	duplicate := strings.Replace(base, "COMMIT", `-A FORWARD -m comment --comment "GUAMP:JUMP:FWD" -j GUAMP_FWD`+"\nCOMMIT", 1)
	dangling := strings.Replace(base, ":GUAMP_FWD - [0:0]\n", "", 1)
	for _, test := range []struct{ name, snapshot string }{{"duplicate jump", duplicate}, {"jump without chain", dangling}} {
		t.Run(test.name, func(t *testing.T) {
			policy := NewNetworkPolicy(newOwnershipFirewallExecutor(), manager.Config)
			if err := policy.ValidateFirewallSnapshot(test.snapshot); err == nil {
				t.Fatal("expected invalid jump graph rejection")
			}
		})
	}
}

func TestNetworkPolicyFirewallSnapshotRejectsIncompleteExistingPolicy(t *testing.T) {
	manager, _, _, _ := newTestManager(t)
	base := androidFirewallSnapshot()
	withoutNat := strings.Replace(base, ":GUAMP_NAT - [0:0]\n", "", 1)
	withoutForwardRule := strings.Replace(base, `-A GUAMP_FWD -s 10.254.77.0/30 -i guamp-host -o wlan0 -m comment --comment "GUAMP:RULE:GUAMP_FWD" -j ACCEPT`+"\n", "", 1)
	withoutJump := strings.Replace(base, `-A POSTROUTING -m comment --comment "GUAMP:JUMP:NAT" -j GUAMP_NAT`+"\n", "", 1)
	for _, test := range []struct{ name, snapshot string }{
		{"missing managed chain", withoutNat},
		{"missing managed rule", withoutForwardRule},
		{"missing chain jump", withoutJump},
	} {
		t.Run(test.name, func(t *testing.T) {
			policy := NewNetworkPolicy(newOwnershipFirewallExecutor(), manager.Config)
			if err := policy.ValidateFirewallSnapshot(test.snapshot); err == nil {
				t.Fatal("expected incomplete policy rejection")
			}
		})
	}
}

func TestNetworkPolicyApplyRejectsResidualBeforeMutation(t *testing.T) {
	manager, _, _, _ := newTestManager(t)
	executor := newOwnershipFirewallExecutor()
	setupAndroidExistingPolicy(executor)
	executor.snapshot = strings.Replace(androidFirewallSnapshot(), "COMMIT", `-A INPUT -d 10.254.77.0/30 -j ACCEPT`+"\nCOMMIT", 1)
	policy := NewNetworkPolicy(executor, manager.Config)
	if err := policy.Apply(context.Background()); err == nil {
		t.Fatal("expected firewall residual rejection")
	}
	for _, call := range executor.calls {
		if strings.Contains(call, " -N ") || strings.Contains(call, " -I ") || strings.Contains(call, " -A ") || strings.Contains(call, "rule add") {
			t.Fatalf("Apply mutated policy before residual validation: %s", call)
		}
	}
}

func TestNetworkPolicyRepeatedApplyIsIdempotent(t *testing.T) {
	manager, _, _, _ := newTestManager(t)
	executor := newOwnershipFirewallExecutor()
	first := NewNetworkPolicy(executor, manager.Config)
	if err := first.Apply(context.Background()); err != nil {
		t.Fatal(err)
	}
	before := len(executor.calls)
	second := NewNetworkPolicy(executor, manager.Config)
	if err := second.Apply(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, call := range executor.calls[before:] {
		if strings.Contains(call, " -N ") || strings.Contains(call, " -A ") || strings.Contains(call, " -I ") || strings.Contains(call, "rule add") {
			t.Fatalf("repeated Apply mutated existing resources: %s", call)
		}
	}
}

func TestNetworkPolicyRejectsOccupiedPriority(t *testing.T) {
	manager, _, _, _ := newTestManager(t)

	executor := &policyExecutor{
		ruleOutput: "9000: from all lookup main",
	}

	policy := NewNetworkPolicy(executor, manager.Config)

	err := policy.ensureRoute(
		context.Background(),
		"10.254.77.0/30",
	)

	if err == nil {
		t.Fatal("expected occupied priority rejection")
	}
}

func TestNetworkPolicyReusesExistingRoute(t *testing.T) {
	manager, _, _, _ := newTestManager(t)

	executor := &policyExecutor{
		ruleOutput: "9000: from 10.254.77.0/30 lookup wlan0",
	}

	policy := NewNetworkPolicy(executor, manager.Config)

	if err := policy.ensureRoute(
		context.Background(),
		"10.254.77.0/30",
	); err != nil {
		t.Fatal(err)
	}

	for _, call := range executor.calls {
		if strings.Contains(call, "rule add") {
			t.Fatal("duplicate routing rule created")
		}
	}
}

type routeOwnershipExecutor struct {
	ruleOutput string
	calls      []string
}

func (f *routeOwnershipExecutor) Run(
	_ context.Context,
	name string,
	args ...string,
) (string, error) {
	call := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, call)

	if name != "ip" {
		return "", nil
	}

	joined := strings.Join(args, " ")

	if joined == "-4 rule show" {
		return f.ruleOutput, nil
	}

	if strings.Contains(joined, "rule add") {
		f.ruleOutput = "9000: from 10.254.77.0/30 lookup wlan0"
	}

	if strings.Contains(joined, "rule del") {
		f.ruleOutput = ""
	}

	return "", nil
}

func TestNetworkPolicyPreservesPreexistingRoute(t *testing.T) {
	manager, _, _, _ := newTestManager(t)

	executor := &routeOwnershipExecutor{
		ruleOutput: "9000: from 10.254.77.0/30 lookup wlan0",
	}

	policy := NewNetworkPolicy(executor, manager.Config)

	if err := policy.ensureRoute(
		context.Background(), "10.254.77.0/30",
	); err != nil {
		t.Fatal(err)
	}

	if err := policy.removeRoute(
		context.Background(), "10.254.77.0/30",
	); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(executor.ruleOutput, "9000:") {
		t.Fatal("preexisting route was removed")
	}

	for _, call := range executor.calls {
		if strings.Contains(call, "rule del") {
			t.Fatalf("attempted to delete preexisting route: %s", call)
		}
	}
}

func TestNetworkPolicyRemovesOwnedRoute(t *testing.T) {
	manager, _, _, _ := newTestManager(t)

	executor := &routeOwnershipExecutor{}
	policy := NewNetworkPolicy(executor, manager.Config)

	if err := policy.ensureRoute(
		context.Background(), "10.254.77.0/30",
	); err != nil {
		t.Fatal(err)
	}

	if !policy.routeCreated {
		t.Fatal("route ownership was not recorded")
	}

	if err := policy.removeRoute(
		context.Background(), "10.254.77.0/30",
	); err != nil {
		t.Fatal(err)
	}

	if policy.routeCreated {
		t.Fatal("route ownership was not cleared")
	}

	if executor.ruleOutput != "" {
		t.Fatalf("owned route still exists: %s", executor.ruleOutput)
	}

	found := false
	for _, call := range executor.calls {
		if strings.Contains(call, "rule del") {
			found = true
		}
	}

	if !found {
		t.Fatal("owned route deletion was not executed")
	}
}

type inboundRouteExecutor struct {
	ruleOutput string
	calls      []string
}

func (f *inboundRouteExecutor) Run(
	_ context.Context,
	name string,
	args ...string,
) (string, error) {
	call := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, call)

	if name == "ip" && strings.Join(args, " ") == "-4 rule show" {
		return f.ruleOutput, nil
	}

	if name == "ip" && strings.Contains(call, "rule add") {
		f.ruleOutput = "9001: from all to 10.254.77.0/30 lookup main"
	}

	if name == "ip" && strings.Contains(call, "rule del") {
		f.ruleOutput = ""
	}

	return "", nil
}

func TestInboundRouteCreationAndRemoval(t *testing.T) {
	manager, _, _, _ := newTestManager(t)
	executor := &inboundRouteExecutor{}
	policy := NewNetworkPolicy(executor, manager.Config)

	ctx := context.Background()
	subnet := "10.254.77.0/30"

	if err := policy.ensureInboundRoute(ctx, subnet); err != nil {
		t.Fatal(err)
	}

	if !policy.inboundRouteCreated {
		t.Fatal("inbound route ownership was not recorded")
	}

	if err := policy.removeInboundRoute(ctx, subnet); err != nil {
		t.Fatal(err)
	}

	if policy.inboundRouteCreated {
		t.Fatal("inbound route ownership was not cleared")
	}

	if executor.ruleOutput != "" {
		t.Fatalf("inbound route still exists: %s", executor.ruleOutput)
	}
}

func TestInboundRouteIsIdempotent(t *testing.T) {
	manager, _, _, _ := newTestManager(t)
	executor := &inboundRouteExecutor{}
	policy := NewNetworkPolicy(executor, manager.Config)

	ctx := context.Background()
	subnet := "10.254.77.0/30"

	if err := policy.ensureInboundRoute(ctx, subnet); err != nil {
		t.Fatal(err)
	}

	if err := policy.ensureInboundRoute(ctx, subnet); err != nil {
		t.Fatal(err)
	}

	adds := 0
	for _, call := range executor.calls {
		if strings.Contains(call, "rule add") {
			adds++
		}
	}

	if adds != 1 {
		t.Fatalf("expected one rule installation, got %d", adds)
	}
}

func TestInboundRoutePreservesPreexistingRule(t *testing.T) {
	manager, _, _, _ := newTestManager(t)
	executor := &inboundRouteExecutor{
		ruleOutput: "9001: from all to 10.254.77.0/30 lookup main",
	}
	policy := NewNetworkPolicy(executor, manager.Config)

	ctx := context.Background()
	subnet := "10.254.77.0/30"

	if err := policy.ensureInboundRoute(ctx, subnet); err != nil {
		t.Fatal(err)
	}

	if policy.inboundRouteCreated {
		t.Fatal("preexisting rule incorrectly claimed as owned")
	}

	if err := policy.removeInboundRoute(ctx, subnet); err != nil {
		t.Fatal(err)
	}

	if executor.ruleOutput == "" {
		t.Fatal("preexisting rule was removed")
	}
}

func TestInboundRouteRejectsOccupiedPriority(t *testing.T) {
	manager, _, _, _ := newTestManager(t)
	executor := &inboundRouteExecutor{
		ruleOutput: "9001: from all lookup main",
	}
	policy := NewNetworkPolicy(executor, manager.Config)

	err := policy.ensureInboundRoute(
		context.Background(),
		"10.254.77.0/30",
	)

	if err == nil {
		t.Fatal("expected occupied priority rejection")
	}
}

type ownershipFirewallExecutor struct {
	calls    []string
	chains   map[string]map[string][]string
	rules    string
	snapshot string
	failOnce string
}

func newOwnershipFirewallExecutor() *ownershipFirewallExecutor {
	return &ownershipFirewallExecutor{
		chains: map[string]map[string][]string{
			"filter": {"FORWARD": {}},
			"nat":    {"POSTROUTING": {}},
		},
		rules: "9000: from 10.254.77.0/30 lookup wlan0\n" +
			"9001: from all to 10.254.77.0/30 lookup main",
	}
}

func (f *ownershipFirewallExecutor) Run(
	_ context.Context,
	name string,
	args ...string,
) (string, error) {
	if name == "iptables-save" {
		return f.snapshot, nil
	}
	call := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, call)

	if f.failOnce != "" && strings.Contains(call, f.failOnce) {
		f.failOnce = ""
		return "", errors.New("injected ownership firewall failure")
	}

	if name == "ip" {
		joined := strings.Join(args, " ")
		if joined == "-4 rule show" {
			return f.rules, nil
		}
		return "", nil
	}

	if name != "iptables" {
		return "", nil
	}

	table := ""
	i := 0
	for i < len(args) {
		if args[i] == "-t" && i+1 < len(args) {
			table = args[i+1]
			i += 2
			continue
		}
		if args[i] == "-w" && i+1 < len(args) {
			i += 2
			continue
		}
		break
	}
	if table == "" {
		return "", errors.New("missing table")
	}
	if f.chains[table] == nil {
		f.chains[table] = map[string][]string{}
	}

	op := args[i:]
	if len(op) == 0 {
		return "", errors.New("missing iptables operation")
	}

	switch op[0] {
	case "-S":
		if len(op) == 1 {
			var lines []string
			for chain := range f.chains[table] {
				lines = append(lines, "-N "+chain)
			}
			for chain, rules := range f.chains[table] {
				for _, rule := range rules {
					lines = append(lines, "-A "+chain+" "+rule)
				}
			}
			return strings.Join(lines, "\n"), nil
		}
		chain := op[1]
		rules, ok := f.chains[table][chain]
		if !ok {
			return "", fmt.Errorf("chain %s does not exist", chain)
		}
		var lines []string
		for _, rule := range rules {
			lines = append(lines, "-A "+chain+" "+rule)
		}
		return strings.Join(lines, "\n"), nil

	case "-N":
		if len(op) != 2 {
			return "", errors.New("invalid -N")
		}
		if _, exists := f.chains[table][op[1]]; exists {
			return "", errors.New("chain already exists")
		}
		f.chains[table][op[1]] = nil
		return "", nil

	case "-A", "-I":
		if len(op) < 3 {
			return "", errors.New("invalid rule insertion")
		}
		chain := op[1]
		rules, ok := f.chains[table][chain]
		if !ok {
			return "", fmt.Errorf("chain %s does not exist", chain)
		}
		ruleArgs := op[2:]
		if op[0] == "-I" {
			if len(ruleArgs) > 0 && ruleArgs[0] == "1" {
				ruleArgs = ruleArgs[1:]
			}
			rules = append([]string{strings.Join(ruleArgs, " ")}, rules...)
		} else {
			rules = append(rules, strings.Join(ruleArgs, " "))
		}
		f.chains[table][chain] = rules
		return "", nil

	case "-D":
		if len(op) < 3 {
			return "", errors.New("invalid rule deletion")
		}
		chain := op[1]
		rules, ok := f.chains[table][chain]
		if !ok {
			return "", fmt.Errorf("chain %s does not exist", chain)
		}
		expected := strings.Join(op[2:], " ")
		for index, rule := range rules {
			if normalizeIPTablesRule(rule) == normalizeIPTablesRule(expected) {
				f.chains[table][chain] = append(rules[:index], rules[index+1:]...)
				return "", nil
			}
		}
		return "", errors.New("rule does not exist")

	case "-X":
		if len(op) != 2 {
			return "", errors.New("invalid -X")
		}
		chain := op[1]
		rules, ok := f.chains[table][chain]
		if !ok {
			return "", fmt.Errorf("chain %s does not exist", chain)
		}
		if len(rules) != 0 {
			return "", errors.New("chain is not empty")
		}
		delete(f.chains[table], chain)
		return "", nil
	}

	return "", fmt.Errorf("unsupported iptables operation: %s", strings.Join(op, " "))
}

func TestNetworkPolicyRemovePreservesPreexistingMarkedFirewall(t *testing.T) {
	manager, _, _, _ := newTestManager(t)
	executor := newOwnershipFirewallExecutor()

	forwardMarker := "-m comment --comment GUAMP:CHAIN:GUAMP_FWD -j RETURN"
	forwardRule := "-i guamp-host -o wlan0 -s 10.254.77.0/30 " +
		"-m comment --comment GUAMP:RULE:GUAMP_FWD -j ACCEPT"
	natMarker := "-m comment --comment GUAMP:CHAIN:GUAMP_NAT -j RETURN"
	natRule := "-s 10.254.77.0/30 -o wlan0 " +
		"-m comment --comment GUAMP:RULE:GUAMP_NAT -j MASQUERADE"

	executor.chains["filter"]["GUAMP_FWD"] = []string{
		forwardMarker, forwardRule,
	}
	executor.chains["nat"]["GUAMP_NAT"] = []string{
		natMarker, natRule,
	}
	executor.chains["filter"]["FORWARD"] = []string{
		"-m comment --comment GUAMP:JUMP:FWD -j GUAMP_FWD",
	}
	executor.chains["nat"]["POSTROUTING"] = []string{
		"-m comment --comment GUAMP:JUMP:NAT -j GUAMP_NAT",
	}

	policy := NewNetworkPolicy(executor, manager.Config)
	if err := policy.Remove(context.Background()); err != nil {
		t.Fatal(err)
	}

	if len(executor.chains["filter"]["GUAMP_FWD"]) != 2 {
		t.Fatal("preexisting GUAMP_FWD rules were removed")
	}
	if len(executor.chains["nat"]["GUAMP_NAT"]) != 2 {
		t.Fatal("preexisting GUAMP_NAT rules were removed")
	}
	if len(executor.chains["filter"]["FORWARD"]) != 1 ||
		len(executor.chains["nat"]["POSTROUTING"]) != 1 {
		t.Fatal("preexisting jumps were removed")
	}

	for _, call := range executor.calls {
		if strings.Contains(call, " -D ") ||
			strings.Contains(call, " -X ") ||
			strings.Contains(call, " -F ") {
			t.Fatalf("Remove attempted to delete unowned firewall resource: %s", call)
		}
	}
}

func TestNetworkPolicyApplyFailurePreservesPreexistingChain(t *testing.T) {
	manager, _, _, _ := newTestManager(t)
	executor := newOwnershipFirewallExecutor()

	// Reuse a chain created by an earlier GUAMP instance.
	executor.chains["filter"]["GUAMP_FWD"] = []string{
		"-m comment --comment GUAMP:CHAIN:GUAMP_FWD -j RETURN",
		"-i guamp-host -o wlan0 -s 10.254.77.0/30 " +
			"-m comment --comment GUAMP:RULE:GUAMP_FWD -j ACCEPT",
	}

	// Fail after a new forward rule and the NAT policy have been installed.
	executor.failOnce = "--comment GUAMP:JUMP:FWD"

	policy := NewNetworkPolicy(executor, manager.Config)
	err := policy.Apply(context.Background())
	if err == nil {
		t.Fatal("expected injected policy failure")
	}

	if len(executor.chains["filter"]["GUAMP_FWD"]) != 2 {
		t.Fatal("preexisting forward chain or its rules were modified")
	}
	if _, exists := executor.chains["nat"]["GUAMP_NAT"]; exists {
		t.Fatal("new NAT chain was not rolled back")
	}
	if len(executor.chains["nat"]["POSTROUTING"]) != 0 {
		t.Fatal("new NAT jump was not rolled back")
	}

	for _, rule := range executor.chains["filter"]["GUAMP_FWD"] {
		if strings.Contains(rule, "ESTABLISHED,RELATED") {
			t.Fatal("newly-created forward rule survived rollback")
		}
	}
}

func TestNetworkPolicyMarkerFailureRemovesNewChain(t *testing.T) {
	manager, _, _, _ := newTestManager(t)
	executor := newOwnershipFirewallExecutor()
	executor.failOnce = "-A GUAMP_FWD -m comment --comment GUAMP:CHAIN:GUAMP_FWD"

	policy := NewNetworkPolicy(executor, manager.Config)
	err := policy.Apply(context.Background())
	if err == nil {
		t.Fatal("expected marker insertion failure")
	}

	if _, exists := executor.chains["filter"]["GUAMP_FWD"]; exists {
		t.Fatal("new chain remained after marker insertion failure")
	}

	if _, exists := executor.chains["nat"]["GUAMP_NAT"]; exists {
		t.Fatal("unexpected NAT chain remained after rollback")
	}
}

// concurrencyFirewallExecutor detects overlapping calls into the firewall.
type concurrencyFirewallExecutor struct {
	inner  *ownershipFirewallExecutor
	active atomic.Int32
	max    atomic.Int32
}

func (f *concurrencyFirewallExecutor) Run(
	ctx context.Context,
	name string,
	args ...string,
) (string, error) {
	active := f.active.Add(1)
	defer f.active.Add(-1)

	for {
		previous := f.max.Load()
		if active <= previous || f.max.CompareAndSwap(previous, active) {
			break
		}
	}

	time.Sleep(time.Millisecond)
	return f.inner.Run(ctx, name, args...)
}

func runConcurrentPolicyCalls(
	t *testing.T,
	count int,
	operation func() error,
) {
	t.Helper()

	start := make(chan struct{})
	results := make(chan error, count)

	var wg sync.WaitGroup

	for i := 0; i < count; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results <- operation()
		}()
	}

	close(start)
	wg.Wait()
	close(results)

	for err := range results {
		if err != nil {
			t.Errorf("concurrent operation failed: %v", err)
		}
	}
}

func newConcurrencyTestPolicy(
	t *testing.T,
) (*NetworkPolicy, *concurrencyFirewallExecutor) {
	t.Helper()

	manager, _, _, _ := newTestManager(t)

	executor := &concurrencyFirewallExecutor{
		inner: newOwnershipFirewallExecutor(),
	}

	return NewNetworkPolicy(executor, manager.Config), executor
}

func assertFirewallCallsSerialized(
	t *testing.T,
	executor *concurrencyFirewallExecutor,
) {
	t.Helper()

	if got := executor.max.Load(); got > 1 {
		t.Fatalf("firewall executor had %d concurrent calls; expected at most 1", got)
	}
}

func TestNetworkPolicyConcurrentApply(t *testing.T) {
	policy, executor := newConcurrencyTestPolicy(t)

	runConcurrentPolicyCalls(t, 8, func() error {
		return policy.Apply(context.Background())
	})

	assertFirewallCallsSerialized(t, executor)
}

func TestNetworkPolicyConcurrentRemove(t *testing.T) {
	policy, executor := newConcurrencyTestPolicy(t)

	if err := policy.Apply(context.Background()); err != nil {
		t.Fatalf("initial Apply failed: %v", err)
	}

	runConcurrentPolicyCalls(t, 8, func() error {
		return policy.Remove(context.Background())
	})

	assertFirewallCallsSerialized(t, executor)

	if err := policy.Remove(context.Background()); err != nil {
		t.Fatalf("repeated Remove failed: %v", err)
	}
}

func TestNetworkPolicyConcurrentApplyAndRemove(t *testing.T) {
	policy, executor := newConcurrencyTestPolicy(t)

	runConcurrentPolicyCalls(t, 16, func() error {
		return policy.Apply(context.Background())
	})

	runConcurrentPolicyCalls(t, 16, func() error {
		return policy.Remove(context.Background())
	})

	assertFirewallCallsSerialized(t, executor)
}
