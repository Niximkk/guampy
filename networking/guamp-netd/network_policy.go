package main

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
)

type ownedIPTablesRule struct {
	table string
	chain string
	args  []string
}

type NetworkPolicy struct {
	Executor            CommandExecutor
	mu                  sync.Mutex
	Config              *Config
	routeCreated        bool
	inboundRouteCreated bool

	// These collections describe only resources created by this instance.
	// Existing GUAMP-marked resources are reusable, but never claimed.
	ownedRules  []ownedIPTablesRule
	ownedChains []struct {
		table string
		name  string
	}
}

func NewNetworkPolicy(
	executor CommandExecutor,
	cfg *Config,
) *NetworkPolicy {
	return &NetworkPolicy{
		Executor: executor,
		Config:   cfg,
	}
}

func (p *NetworkPolicy) validate() error {
	if p == nil || p.Executor == nil {
		return fmt.Errorf("missing network policy executor")
	}
	if p.Config == nil {
		return fmt.Errorf("missing network policy configuration")
	}
	return p.Config.Validate()
}

func (p *NetworkPolicy) ip(
	ctx context.Context,
	args ...string,
) (string, error) {
	return p.Executor.Run(ctx, "ip", args...)
}

func (p *NetworkPolicy) iptables(
	ctx context.Context,
	table string,
	args ...string,
) (string, error) {
	timeout := strconv.Itoa(p.Config.Firewall.LockTimeout)

	full := []string{
		"-w", timeout,
		"-t", table,
	}
	full = append(full, args...)

	return p.Executor.Run(ctx, "iptables", full...)
}

func (p *NetworkPolicy) names() (string, string) {
	prefix := p.Config.Firewall.ChainPrefix
	return prefix + "_FWD", prefix + "_NAT"
}

func normalizeIPTablesRule(line string) string {
	fields := strings.Fields(line)

	for i, field := range fields {
		if strings.HasPrefix(field, `"`) {
			if value, err := strconv.Unquote(field); err == nil {
				fields[i] = value
			}
		}
	}

	return strings.Join(fields, " ")
}

// canonicalIPTablesRule ignores only argument ordering. Every option/value pair
// remains significant; conntrack state lists are normalized as sets.
func canonicalIPTablesRule(line string) (string, error) {
	fields := strings.Fields(normalizeIPTablesRule(line))
	pairs := make([]string, 0, len(fields)/2)
	for index := 0; index < len(fields); {
		option := fields[index]
		if !strings.HasPrefix(option, "-") || index+1 >= len(fields) {
			return "", fmt.Errorf("malformed iptables rule")
		}
		value := fields[index+1]
		if option == "--ctstate" {
			states := strings.Split(value, ",")
			for _, state := range states {
				if state == "" {
					return "", fmt.Errorf("empty conntrack state")
				}
			}
			sort.Strings(states)
			value = strings.Join(states, ",")
		}
		pairs = append(pairs, option+"\x00"+value)
		index += 2
	}
	sort.Strings(pairs)
	return strings.Join(pairs, "\x01"), nil
}

func declaredChain(output, name string) bool {
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 &&
			fields[0] == "-N" &&
			fields[1] == name {
			return true
		}
	}
	return false
}

func (p *NetworkPolicy) ensureChain(
	ctx context.Context,
	table, name string,
) error {
	output, err := p.iptables(ctx, table, "-S")
	if err != nil {
		return err
	}

	marker := "GUAMP:CHAIN:" + name

	if declaredChain(output, name) {
		rules, err := p.iptables(ctx, table, "-S", name)
		if err != nil {
			return err
		}

		expected := "-A " + name +
			" -m comment --comment " + marker + " -j RETURN"

		for _, line := range strings.Split(rules, "\n") {
			if normalizeIPTablesRule(line) == normalizeIPTablesRule(expected) {
				return nil
			}
		}

		return fmt.Errorf(
			"chain %s already exists without GUAMP ownership",
			name,
		)
	}

	if _, err := p.iptables(ctx, table, "-N", name); err != nil {
		return fmt.Errorf("create chain %s: %w", name, err)
	}

	// Record ownership immediately after successful creation. If adding the
	// marker fails, Apply's rollback can still remove this newly-created,
	// empty chain without touching a preexisting chain.
	p.ownedChains = append(p.ownedChains, struct {
		table string
		name  string
	}{table: table, name: name})

	markerArgs := []string{
		"-m", "comment", "--comment", marker, "-j", "RETURN",
	}
	if _, err := p.iptables(
		ctx, table, append([]string{"-A", name}, markerArgs...)...,
	); err != nil {
		return fmt.Errorf("mark chain %s: %w", name, err)
	}

	p.ownedRules = append(p.ownedRules, ownedIPTablesRule{
		table: table,
		chain: name,
		args:  markerArgs,
	})

	return nil
}

func (p *NetworkPolicy) addRule(
	ctx context.Context,
	table, chain string,
	args ...string,
) error {
	owned := "GUAMP:RULE:" + chain

	insert := append([]string(nil), args...)
	jump := -1
	for i, arg := range insert {
		if arg == "-j" {
			jump = i
			break
		}
	}
	if jump < 0 {
		return fmt.Errorf("rule has no target")
	}

	insert = append(insert[:jump],
		append([]string{"-m", "comment", "--comment", owned},
			insert[jump:]...)...)

	output, err := p.iptables(ctx, table, "-S", chain)
	if err != nil {
		return err
	}

	expected := append([]string{"-A", chain}, insert...)
	expectedLine := normalizeIPTablesRule(strings.Join(expected, " "))
	expectedCanonical, _ := canonicalIPTablesRule(strings.Join(expected, " "))

	for _, line := range strings.Split(output, "\n") {
		canonical, canonicalErr := canonicalIPTablesRule(line)
		if normalizeIPTablesRule(line) == expectedLine || canonicalErr == nil && canonical == expectedCanonical {
			return nil
		}
	}

	command := append([]string{"-I", chain, "1"}, insert...)
	if _, err := p.iptables(ctx, table, command...); err != nil {
		return fmt.Errorf("add owned rule to %s: %w", chain, err)
	}

	p.ownedRules = append(p.ownedRules, ownedIPTablesRule{
		table: table,
		chain: chain,
		args:  append([]string(nil), insert...),
	})

	return nil
}

func (p *NetworkPolicy) removeJumps(
	ctx context.Context,
	table, parent, target, marker string,
) error {
	output, err := p.iptables(ctx, table, "-S", parent)
	if err != nil {
		return err
	}

	for _, line := range strings.Split(output, "\n") {
		normalized := normalizeIPTablesRule(line)

		if strings.Contains(normalized, "--comment "+marker) &&
			strings.Contains(normalized, "-j "+target) {
			if _, err := p.iptables(
				ctx, table, "-D", parent,
				"-m", "comment", "--comment", marker,
				"-j", target,
			); err != nil {
				return fmt.Errorf("remove owned jump %s: %w", target, err)
			}
		}
	}

	return nil
}

func (p *NetworkPolicy) installForwardJump(
	ctx context.Context,
	chain string,
) error {
	const marker = "GUAMP:JUMP:FWD"

	output, err := p.iptables(ctx, "filter", "-S", "FORWARD")
	if err != nil {
		return err
	}

	expected := "-A FORWARD -m comment --comment " +
		marker + " -j " + chain

	for _, line := range strings.Split(output, "\n") {
		if normalizeIPTablesRule(line) == expected {
			return nil
		}
	}

	position := 0
	ruleNumber := 0

	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[0] != "-A" ||
			fields[1] != "FORWARD" {
			continue
		}

		ruleNumber++
		if len(fields) >= 4 &&
			fields[2] == "-j" &&
			fields[3] == "tetherctrl_FORWARD" {
			position = ruleNumber
			break
		}
	}

	command := []string{"-A", "FORWARD"}
	if position > 0 {
		command = []string{
			"-I", "FORWARD", strconv.Itoa(position),
		}
	}

	command = append(command,
		"-m", "comment", "--comment", marker,
		"-j", chain,
	)

	if _, err := p.iptables(ctx, "filter", command...); err != nil {
		return fmt.Errorf("install GUAMP FORWARD jump: %w", err)
	}

	p.ownedRules = append(p.ownedRules, ownedIPTablesRule{
		table: "filter",
		chain: "FORWARD",
		args: []string{
			"-m", "comment", "--comment", marker, "-j", chain,
		},
	})

	return nil
}

func (p *NetworkPolicy) installNatJump(
	ctx context.Context,
	chain string,
) error {
	const marker = "GUAMP:JUMP:NAT"

	output, err := p.iptables(ctx, "nat", "-S", "POSTROUTING")
	if err != nil {
		return err
	}

	expected := "-A POSTROUTING -m comment --comment " +
		marker + " -j " + chain

	for _, line := range strings.Split(output, "\n") {
		if normalizeIPTablesRule(line) == expected {
			return nil
		}
	}

	jumpArgs := []string{
		"-m", "comment", "--comment", marker, "-j", chain,
	}
	if _, err := p.iptables(
		ctx, "nat", append([]string{"-A", "POSTROUTING"}, jumpArgs...)...,
	); err != nil {
		return fmt.Errorf("install GUAMP NAT jump: %w", err)
	}

	p.ownedRules = append(p.ownedRules, ownedIPTablesRule{
		table: "nat",
		chain: "POSTROUTING",
		args:  jumpArgs,
	})

	return nil
}

func (p *NetworkPolicy) ensureRoute(
	ctx context.Context,
	subnet string,
) error {
	priority := p.Config.Uplink.OutboundPriority
	uplink := p.Config.Uplink.Interface

	output, err := p.ip(ctx, "-4", "rule", "show")
	if err != nil {
		return err
	}

	expectedPriority := fmt.Sprintf("%d:", priority)

	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)

		if len(fields) == 0 || fields[0] != expectedPriority {
			continue
		}

		if len(fields) == 5 &&
			fields[1] == "from" &&
			fields[2] == subnet &&
			fields[3] == "lookup" &&
			fields[4] == uplink {
			return nil
		}

		return fmt.Errorf(
			"routing priority %d is occupied: %s",
			priority, line,
		)
	}

	_, err = p.ip(
		ctx,
		"-4", "rule", "add",
		"priority", strconv.Itoa(priority),
		"from", subnet,
		"table", uplink,
	)
	if err != nil {
		return fmt.Errorf("install GUAMP policy route: %w", err)
	}

	p.routeCreated = true
	return nil
}

func (p *NetworkPolicy) removeRoute(
	ctx context.Context,
	subnet string,
) error {
	if !p.routeCreated {
		return nil
	}

	priority := p.Config.Uplink.OutboundPriority
	uplink := p.Config.Uplink.Interface

	output, err := p.ip(ctx, "-4", "rule", "show")
	if err != nil {
		return err
	}

	expectedPriority := fmt.Sprintf("%d:", priority)

	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)

		if len(fields) == 5 &&
			fields[0] == expectedPriority &&
			fields[1] == "from" &&
			fields[2] == subnet &&
			fields[3] == "lookup" &&
			fields[4] == uplink {

			_, err := p.ip(
				ctx,
				"-4", "rule", "del",
				"priority", strconv.Itoa(priority),
				"from", subnet,
				"table", uplink,
			)
			if err != nil {
				return fmt.Errorf("remove GUAMP policy route: %w", err)
			}

			p.routeCreated = false
			return nil
		}
	}

	// The rule was removed externally.
	p.routeCreated = false
	return nil
}

func (p *NetworkPolicy) ensureInboundRoute(
	ctx context.Context,
	subnet string,
) error {
	priority := p.Config.Uplink.InboundPriority

	output, err := p.ip(ctx, "-4", "rule", "show")
	if err != nil {
		return err
	}

	expectedPriority := fmt.Sprintf("%d:", priority)

	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)

		if len(fields) == 0 || fields[0] != expectedPriority {
			continue
		}

		if len(fields) == 7 &&
			fields[1] == "from" &&
			fields[2] == "all" &&
			fields[3] == "to" &&
			fields[4] == subnet &&
			fields[5] == "lookup" &&
			fields[6] == "main" {
			return nil
		}

		return fmt.Errorf(
			"inbound routing priority %d is occupied: %s",
			priority, line,
		)
	}

	_, err = p.ip(
		ctx,
		"-4", "rule", "add",
		"priority", strconv.Itoa(priority),
		"to", subnet,
		"table", "main",
	)
	if err != nil {
		return fmt.Errorf("install GUAMP inbound policy route: %w", err)
	}

	p.inboundRouteCreated = true
	return nil
}

func (p *NetworkPolicy) removeInboundRoute(
	ctx context.Context,
	subnet string,
) error {
	if !p.inboundRouteCreated {
		return nil
	}

	priority := p.Config.Uplink.InboundPriority

	output, err := p.ip(ctx, "-4", "rule", "show")
	if err != nil {
		return err
	}

	expectedPriority := fmt.Sprintf("%d:", priority)

	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)

		if len(fields) == 7 &&
			fields[0] == expectedPriority &&
			fields[1] == "from" &&
			fields[2] == "all" &&
			fields[3] == "to" &&
			fields[4] == subnet &&
			fields[5] == "lookup" &&
			fields[6] == "main" {

			_, err := p.ip(
				ctx,
				"-4", "rule", "del",
				"priority", strconv.Itoa(priority),
				"to", subnet,
				"table", "main",
			)
			if err != nil {
				return fmt.Errorf("remove GUAMP inbound policy route: %w", err)
			}

			p.inboundRouteCreated = false
			return nil
		}
	}

	p.inboundRouteCreated = false
	return nil
}

func (p *NetworkPolicy) Apply(ctx context.Context) error {
	if p == nil {
		return fmt.Errorf("missing network policy executor")
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	return p.applyUnlocked(ctx)
}

// ValidateExisting checks whether resources already occupying GUAMP's names
// and priorities are compatible with this configuration. It performs no writes.
func (p *NetworkPolicy) ValidateExisting(ctx context.Context) error {
	if err := p.validate(); err != nil {
		return err
	}
	hostPrefix, err := netip.ParsePrefix(p.Config.Uplink.HostAddress)
	if err != nil {
		return err
	}
	subnet := hostPrefix.Masked().String()
	forward, nat := p.names()
	for _, item := range []struct{ table, name string }{{"filter", forward}, {"nat", nat}} {
		output, err := p.iptables(ctx, item.table, "-S")
		if err != nil {
			return err
		}
		if !declaredChain(output, item.name) {
			continue
		}
		if err := p.ensureChain(ctx, item.table, item.name); err != nil {
			return err
		}
		rules, err := p.iptables(ctx, item.table, "-S", item.name)
		if err != nil {
			return err
		}
		seen := make(map[string]bool)
		for _, line := range strings.Split(rules, "\n") {
			if !strings.HasPrefix(line, "-A ") {
				continue
			}
			key, expected := p.expectedManagedChainRuleKey(item.table, item.name, line, subnet)
			if !expected {
				return fmt.Errorf("unrecognized rule in existing GUAMP chain %s: %s", item.name, line)
			}
			if seen[key] {
				return fmt.Errorf("duplicate rule in existing GUAMP chain %s: %s", item.name, line)
			}
			seen[key] = true
		}
	}
	for _, item := range []struct{ table, parent, marker, target string }{
		{"filter", "FORWARD", "GUAMP:JUMP:FWD", forward},
		{"nat", "POSTROUTING", "GUAMP:JUMP:NAT", nat},
	} {
		output, err := p.iptables(ctx, item.table, "-S", item.parent)
		if err != nil {
			return err
		}
		seen := false
		expectedJump, _ := canonicalIPTablesRule("-A " + item.parent + " -m comment --comment " + item.marker + " -j " + item.target)
		for _, line := range strings.Split(output, "\n") {
			normalized := normalizeIPTablesRule(line)
			if !strings.Contains(normalized, "--comment "+item.marker) {
				continue
			}
			actualJump, canonicalErr := canonicalIPTablesRule(line)
			if canonicalErr != nil || actualJump != expectedJump {
				return fmt.Errorf("incompatible existing GUAMP jump in %s: %s", item.parent, line)
			}
			if seen {
				return fmt.Errorf("duplicate existing GUAMP jump in %s", item.parent)
			}
			seen = true
		}
	}
	rules, err := p.ip(ctx, "-4", "rule", "show")
	if err != nil {
		return err
	}
	for _, item := range []struct {
		priority int
		expected []string
	}{
		{p.Config.Uplink.OutboundPriority, []string{"from", subnet, "lookup", p.Config.Uplink.Interface}},
		{p.Config.Uplink.InboundPriority, []string{"from", "all", "to", subnet, "lookup", "main"}},
	} {
		for _, line := range strings.Split(rules, "\n") {
			fields := strings.Fields(line)
			if len(fields) == 0 || fields[0] != fmt.Sprintf("%d:", item.priority) {
				continue
			}
			if !equalStrings(fields[1:], item.expected) {
				return fmt.Errorf("routing priority %d is occupied: %s", item.priority, line)
			}
		}
	}
	return nil
}

// ValidateFirewallSnapshot checks every iptables-save occurrence of GUAMP's
// names, comments, interfaces, and addresses against the policy grammar.
func (p *NetworkPolicy) ValidateFirewallSnapshot(snapshot string) error {
	if err := p.validate(); err != nil {
		return err
	}
	prefix, err := netip.ParsePrefix(p.Config.Uplink.HostAddress)
	if err != nil {
		return err
	}
	guest, err := netip.ParsePrefix(p.Config.Uplink.GuestAddress)
	if err != nil {
		return err
	}
	subnet := prefix.Masked().String()
	forward, nat := p.names()
	needles := []string{p.Config.Firewall.ChainPrefix + "_", "GUAMP", p.Config.Uplink.HostInterface, p.Config.Uplink.GuestInterface, subnet, prefix.Addr().String(), guest.Addr().String()}
	declared := map[string]bool{}
	type reference struct{ table, target string }
	var jumps []reference
	seenJumps := map[string]bool{}
	seenRules := map[string]bool{}
	table := ""
	for _, line := range strings.Split(snapshot, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "*") {
			table = strings.TrimPrefix(trimmed, "*")
			continue
		}
		if trimmed == "COMMIT" {
			table = ""
			continue
		}
		referencesGUAMP := false
		for _, needle := range needles {
			if needle != "" && strings.Contains(line, needle) {
				referencesGUAMP = true
				break
			}
		}
		if !referencesGUAMP {
			continue
		}
		if table == "" {
			return fmt.Errorf("GUAMP firewall reference outside a table: %s", line)
		}
		if chain, ok := parseGUAMPChainDeclaration(line, forward, nat); ok {
			if chain == forward && table != "filter" || chain == nat && table != "nat" {
				return fmt.Errorf("GUAMP chain %s declared in unexpected table %s", chain, table)
			}
			key := table + "/" + chain
			if declared[key] {
				return fmt.Errorf("duplicate GUAMP chain declaration %s", chain)
			}
			declared[key] = true
			continue
		}
		if strings.HasPrefix(line, "-A "+forward+" ") && table == "filter" {
			if !declared["filter/"+forward] {
				return fmt.Errorf("GUAMP_FWD rule exists without its chain declaration")
			}
			if key, ok := p.expectedManagedChainRuleKey(table, forward, line, subnet); ok {
				seenKey := table + "/" + forward + "/" + key
				if seenRules[seenKey] {
					return fmt.Errorf("duplicate rule in GUAMP firewall snapshot: %s", line)
				}
				seenRules[seenKey] = true
				continue
			}
		}
		if strings.HasPrefix(line, "-A "+nat+" ") && table == "nat" {
			if !declared["nat/"+nat] {
				return fmt.Errorf("GUAMP_NAT rule exists without its chain declaration")
			}
			if key, ok := p.expectedManagedChainRuleKey(table, nat, line, subnet); ok {
				seenKey := table + "/" + nat + "/" + key
				if seenRules[seenKey] {
					return fmt.Errorf("duplicate rule in GUAMP firewall snapshot: %s", line)
				}
				seenRules[seenKey] = true
				continue
			}
		}
		if strings.HasPrefix(line, "-A ") {
			canonical, canonicalErr := canonicalIPTablesRule(line)
			if table == "filter" && canonicalErr == nil && canonical == expectedPolicyJumpKey("FORWARD", forward, "GUAMP:JUMP:FWD") {
				if seenJumps[table+"/"+forward] {
					return fmt.Errorf("duplicate GUAMP jump to %s", forward)
				}
				seenJumps[table+"/"+forward] = true
				jumps = append(jumps, reference{table: table, target: forward})
				continue
			}
			if table == "nat" && canonicalErr == nil && canonical == expectedPolicyJumpKey("POSTROUTING", nat, "GUAMP:JUMP:NAT") {
				if seenJumps[table+"/"+nat] {
					return fmt.Errorf("duplicate GUAMP jump to %s", nat)
				}
				seenJumps[table+"/"+nat] = true
				jumps = append(jumps, reference{table: table, target: nat})
				continue
			}
		}
		return fmt.Errorf("possible residual firewall rule: %s", strings.TrimSpace(line))
	}
	for _, jump := range jumps {
		if !declared[jump.table+"/"+jump.target] {
			return fmt.Errorf("GUAMP jump references undeclared chain %s in table %s", jump.target, jump.table)
		}
	}
	for _, item := range []struct{ table, chain string }{{"filter", forward}, {"nat", nat}} {
		if !declared[item.table+"/"+item.chain] {
			continue
		}
		markerLine := "-A " + item.chain + " -m comment --comment GUAMP:CHAIN:" + item.chain + " -j RETURN"
		markerKey, _ := p.expectedManagedChainRuleKey(item.table, item.chain, markerLine, subnet)
		if !seenRules[item.table+"/"+item.chain+"/"+markerKey] {
			return fmt.Errorf("GUAMP chain %s is missing its ownership marker", item.chain)
		}
	}
	if declared["filter/"+forward] || declared["nat/"+nat] {
		if !declared["filter/"+forward] || !declared["nat/"+nat] {
			return fmt.Errorf("incomplete GUAMP firewall policy: both managed chains must exist")
		}
		for _, item := range []struct{ table, chain, rule string }{
			{"filter", forward, "-i " + p.Config.Uplink.HostInterface + " -o " + p.Config.Uplink.Interface + " -s " + subnet + " -m comment --comment GUAMP:RULE:" + forward + " -j ACCEPT"},
			{"filter", forward, "-i " + p.Config.Uplink.Interface + " -o " + p.Config.Uplink.HostInterface + " -d " + subnet + " -m conntrack --ctstate ESTABLISHED,RELATED -m comment --comment GUAMP:RULE:" + forward + " -j ACCEPT"},
			{"nat", nat, "-s " + subnet + " -o " + p.Config.Uplink.Interface + " -m comment --comment GUAMP:RULE:" + nat + " -j MASQUERADE"},
		} {
			key, ok := p.expectedManagedChainRuleKey(item.table, item.chain, "-A "+item.chain+" "+item.rule, subnet)
			if !ok || !seenRules[item.table+"/"+item.chain+"/"+key] {
				return fmt.Errorf("incomplete GUAMP firewall policy: expected rule missing from %s (%s)", item.chain, item.rule)
			}
		}
		if !seenJumps["filter/"+forward] || !seenJumps["nat/"+nat] {
			return fmt.Errorf("incomplete GUAMP firewall policy: expected chain jump is missing")
		}
	}
	return nil
}

func parseGUAMPChainDeclaration(line, forward, nat string) (string, bool) {
	fields := strings.Fields(line)
	if len(fields) != 3 || fields[1] != "-" {
		return "", false
	}
	chain := strings.TrimPrefix(fields[0], ":")
	if fields[0] != ":"+chain || chain != forward && chain != nat {
		return "", false
	}
	counters := strings.TrimSuffix(strings.TrimPrefix(fields[2], "["), "]")
	parts := strings.Split(counters, ":")
	if len(parts) != 2 {
		return "", false
	}
	if _, err := strconv.ParseUint(parts[0], 10, 64); err != nil {
		return "", false
	}
	if _, err := strconv.ParseUint(parts[1], 10, 64); err != nil {
		return "", false
	}
	return chain, true
}

func expectedPolicyJumpKey(parent, target, marker string) string {
	expected, err := canonicalIPTablesRule("-A " + parent + " -m comment --comment " + marker + " -j " + target)
	if err != nil {
		return ""
	}
	return expected
}

func (p *NetworkPolicy) isExpectedManagedChainRule(table, chain, line, subnet string) bool {
	_, expected := p.expectedManagedChainRuleKey(table, chain, line, subnet)
	return expected
}

func (p *NetworkPolicy) expectedManagedChainRuleKey(table, chain, line, subnet string) (string, bool) {
	marker := []string{"-m", "comment", "--comment", "GUAMP:CHAIN:" + chain, "-j", "RETURN"}
	expected := map[string]bool{normalizeIPTablesRule(strings.Join(append([]string{"-A", chain}, marker...), " ")): true}
	add := func(args ...string) {
		jump := -1
		hasRuleMarker := false
		for i, arg := range args {
			if arg == "-j" {
				jump = i
			}
			if arg == "--comment" && i+1 < len(args) && args[i+1] == "GUAMP:RULE:"+chain {
				hasRuleMarker = true
			}
		}
		if jump < 0 {
			return
		}
		if !hasRuleMarker {
			args = append(args[:jump], append([]string{"-m", "comment", "--comment", "GUAMP:RULE:" + chain}, args[jump:]...)...)
		}
		expected[normalizeIPTablesRule(strings.Join(append([]string{"-A", chain}, args...), " "))] = true
	}
	if table == "filter" && chain == p.namesForward() {
		add("-i", p.Config.Uplink.HostInterface, "-o", p.Config.Uplink.Interface, "-s", subnet, "-j", "ACCEPT")
		add("-i", p.Config.Uplink.Interface, "-o", p.Config.Uplink.HostInterface, "-d", subnet, "-m", "conntrack", "--ctstate", "ESTABLISHED,RELATED", "-j", "ACCEPT")
	} else if table == "nat" && chain == p.namesNat() {
		add("-s", subnet, "-o", p.Config.Uplink.Interface, "-j", "MASQUERADE")
	}
	actual, err := canonicalIPTablesRule(line)
	if err != nil {
		return "", false
	}
	for rule := range expected {
		canonical, canonicalErr := canonicalIPTablesRule(rule)
		if canonicalErr == nil && actual == canonical {
			return canonical, true
		}
	}
	return "", false
}

func (p *NetworkPolicy) namesForward() string { forward, _ := p.names(); return forward }
func (p *NetworkPolicy) namesNat() string     { _, nat := p.names(); return nat }

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (p *NetworkPolicy) applyUnlocked(ctx context.Context) error {
	if err := p.validate(); err != nil {
		return err
	}
	if err := p.ValidateExisting(ctx); err != nil {
		return fmt.Errorf("validate existing GUAMP policy: %w", err)
	}
	snapshot, err := p.Executor.Run(ctx, "iptables-save")
	if err != nil {
		return fmt.Errorf("inspect firewall before Apply: %w", err)
	}
	if err := p.ValidateFirewallSnapshot(snapshot); err != nil {
		return fmt.Errorf("validate firewall before Apply: %w", err)
	}

	hostPrefix, err := netip.ParsePrefix(
		p.Config.Uplink.HostAddress,
	)
	if err != nil {
		return err
	}

	guestPrefix, err := netip.ParsePrefix(
		p.Config.Uplink.GuestAddress,
	)
	if err != nil {
		return err
	}

	subnet := hostPrefix.Masked().String()
	host := p.Config.Uplink.HostInterface
	uplink := p.Config.Uplink.Interface

	forwardChain, natChain := p.names()

	apply := func() error {
		if err := p.ensureChain(ctx, "filter", forwardChain); err != nil {
			return err
		}

		if err := p.ensureChain(ctx, "nat", natChain); err != nil {
			return err
		}

		// Docker -> Android WLAN.
		if err := p.addRule(
			ctx, "filter", forwardChain,
			"-i", host,
			"-o", uplink,
			"-s", subnet,
			"-j", "ACCEPT",
		); err != nil {
			return err
		}

		// Only established or related return traffic.
		if err := p.addRule(
			ctx, "filter", forwardChain,
			"-i", uplink,
			"-o", host,
			"-d", subnet,
			"-m", "conntrack",
			"--ctstate", "ESTABLISHED,RELATED",
			"-j", "ACCEPT",
		); err != nil {
			return err
		}

		// NAT only for GUAMP traffic leaving through WLAN.
		if err := p.addRule(
			ctx, "nat", natChain,
			"-s", subnet,
			"-o", uplink,
			"-j", "MASQUERADE",
		); err != nil {
			return err
		}

		if err := p.installNatJump(ctx, natChain); err != nil {
			return err
		}

		if err := p.installForwardJump(ctx, forwardChain); err != nil {
			return err
		}

		if err := p.ensureRoute(ctx, subnet); err != nil {
			return err
		}

		if err := p.ensureInboundRoute(ctx, subnet); err != nil {
			return err
		}

		return nil
	}

	if err := apply(); err != nil {
		cleanupErr := p.removeUnlocked(context.Background())
		return errors.Join(err, cleanupErr)
	}

	_ = guestPrefix // Validated; the complete subnet is used for routing.

	fmt.Println("GUAMP_NETWORK_POLICY_APPLIED")
	return nil
}

func (p *NetworkPolicy) removeOwnedRule(
	ctx context.Context,
	rule ownedIPTablesRule,
) error {
	output, err := p.iptables(ctx, rule.table, "-S", rule.chain)
	if err != nil {
		return err
	}

	expected := append([]string{"-A", rule.chain}, rule.args...)
	expectedLine := normalizeIPTablesRule(strings.Join(expected, " "))
	found := false

	for _, line := range strings.Split(output, "\n") {
		if normalizeIPTablesRule(line) == expectedLine {
			found = true
			break
		}
	}

	// The rule may have been removed externally. In that case it is already
	// clean and must not cause a destructive or broad cleanup operation.
	if !found {
		return nil
	}

	if _, err := p.iptables(
		ctx, rule.table,
		append([]string{"-D", rule.chain}, rule.args...)...,
	); err != nil {
		return fmt.Errorf(
			"remove owned iptables rule in %s/%s: %w",
			rule.table, rule.chain, err,
		)
	}

	return nil
}

func (p *NetworkPolicy) removeOwnedChain(
	ctx context.Context,
	chain struct {
		table string
		name  string
	},
) error {
	output, err := p.iptables(ctx, chain.table, "-S")
	if err != nil {
		return err
	}

	if !declaredChain(output, chain.name) {
		return nil
	}

	// Deliberately use -X without flushing. If an unowned rule appeared
	// while the service was running, deletion fails safely and preserves it.
	if _, err := p.iptables(ctx, chain.table, "-X", chain.name); err != nil {
		return fmt.Errorf(
			"remove owned chain %s: %w",
			chain.name, err,
		)
	}

	return nil
}

func (p *NetworkPolicy) Remove(ctx context.Context) error {
	if p == nil {
		return fmt.Errorf("missing network policy executor")
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	return p.removeUnlocked(ctx)
}

func (p *NetworkPolicy) removeUnlocked(ctx context.Context) error {
	if err := p.validate(); err != nil {
		return err
	}

	prefix, err := netip.ParsePrefix(
		p.Config.Uplink.HostAddress,
	)
	if err != nil {
		return err
	}

	subnet := prefix.Masked().String()
	var result error

	if err := p.removeInboundRoute(ctx, subnet); err != nil {
		result = errors.Join(result, err)
	}

	if err := p.removeRoute(ctx, subnet); err != nil {
		result = errors.Join(result, err)
	}

	// Remove rules in reverse creation order (jumps before chain contents).
	remainingRules := make([]ownedIPTablesRule, 0, len(p.ownedRules))
	for i := len(p.ownedRules) - 1; i >= 0; i-- {
		rule := p.ownedRules[i]
		if err := p.removeOwnedRule(ctx, rule); err != nil {
			result = errors.Join(result, err)
			remainingRules = append(remainingRules, rule)
		}
	}
	// Restore original order for deterministic subsequent retries.
	for i, j := 0, len(remainingRules)-1; i < j; i, j = i+1, j-1 {
		remainingRules[i], remainingRules[j] = remainingRules[j], remainingRules[i]
	}
	p.ownedRules = remainingRules

	remainingChains := make([]struct {
		table string
		name  string
	}, 0, len(p.ownedChains))
	for i := len(p.ownedChains) - 1; i >= 0; i-- {
		chain := p.ownedChains[i]
		if err := p.removeOwnedChain(ctx, chain); err != nil {
			result = errors.Join(result, err)
			remainingChains = append(remainingChains, chain)
		}
	}
	for i, j := 0, len(remainingChains)-1; i < j; i, j = i+1, j-1 {
		remainingChains[i], remainingChains[j] = remainingChains[j], remainingChains[i]
	}
	p.ownedChains = remainingChains

	if result == nil {
		fmt.Println("GUAMP_NETWORK_POLICY_REMOVED")
	}

	return result
}
