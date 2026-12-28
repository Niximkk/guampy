package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
)

type Config struct {
	Version       int    `json:"version"`
	BaseDir       string `json:"base_dir"`
	DockerSocket  string `json:"docker_socket"`
	DockerPIDFile string `json:"docker_pidfile"`
	DockerBinary  string `json:"docker_binary"`
	BusyBox       string `json:"busybox"`

	Uplink struct {
		Interface        string `json:"interface"`
		HostInterface    string `json:"host_interface"`
		GuestInterface   string `json:"guest_interface"`
		HostAddress      string `json:"host_address"`
		GuestAddress     string `json:"guest_address"`
		OutboundPriority int    `json:"routing_priority_outbound"`
		InboundPriority  int    `json:"routing_priority_inbound"`
		DisableIPv6      bool   `json:"disable_ipv6"`
	} `json:"uplink"`

	Firewall struct {
		ChainPrefix      string `json:"chain_prefix"`
		LockTimeout      int    `json:"lock_timeout_seconds"`
		AllowLAN         bool   `json:"allow_lan_publication"`
		AllowWAN         bool   `json:"allow_wan_publication"`
		PreserveLoopback bool   `json:"preserve_loopback_bindings"`
		ProtectHostPorts bool   `json:"protect_host_ports"`
	} `json:"firewall"`

	Reconcile struct {
		Interval       int `json:"interval_seconds"`
		CommandTimeout int `json:"command_timeout_seconds"`
	} `json:"reconcile"`
}

func LoadConfig(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var cfg Config

	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()

	if err := dec.Decode(&cfg); err != nil {
		return nil, err
	}

	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("unexpected trailing JSON data")
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	return &cfg, nil
}

func (c *Config) Validate() error {
	if c.Version != 1 {
		return fmt.Errorf("unsupported config version: %d", c.Version)
	}

	for _, path := range []string{
		c.BaseDir,
		c.DockerSocket,
		c.DockerPIDFile,
		c.DockerBinary,
		c.BusyBox,
	} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return fmt.Errorf("invalid absolute path: %q", path)
		}
	}

	if c.BaseDir == "/" {
		return fmt.Errorf("base_dir cannot be root")
	}

	for _, path := range []string{
		c.DockerSocket,
		c.DockerPIDFile,
		c.DockerBinary,
	} {
		rel, err := filepath.Rel(c.BaseDir, path)
		if err != nil || rel == "." || rel == ".." ||
			len(rel) >= 3 && rel[:3] == "../" {
			return fmt.Errorf("path outside base_dir: %s", path)
		}
	}

	ifacePattern := regexp.MustCompile(`^[a-zA-Z0-9_-]{1,15}$`)
	seen := make(map[string]bool)

	for _, iface := range []string{
		c.Uplink.Interface,
		c.Uplink.HostInterface,
		c.Uplink.GuestInterface,
	} {
		if !ifacePattern.MatchString(iface) ||
			iface == "lo" || seen[iface] {
			return fmt.Errorf("invalid or duplicate interface: %q", iface)
		}
		seen[iface] = true
	}

	host, err := netip.ParsePrefix(c.Uplink.HostAddress)
	if err != nil {
		return fmt.Errorf("invalid host address: %w", err)
	}

	guest, err := netip.ParsePrefix(c.Uplink.GuestAddress)
	if err != nil {
		return fmt.Errorf("invalid guest address: %w", err)
	}

	if !host.Addr().Is4() || !guest.Addr().Is4() ||
		host.Bits() != 30 || guest.Bits() != 30 ||
		host.Masked() != guest.Masked() ||
		host.Addr() == guest.Addr() {
		return fmt.Errorf("uplink requires two distinct IPv4 addresses in the same /30")
	}

	network := host.Masked().Addr()
	first := network.Next()
	second := first.Next()

	for _, addr := range []netip.Addr{host.Addr(), guest.Addr()} {
		if addr != first && addr != second {
			return fmt.Errorf("invalid usable uplink address: %s", addr)
		}
	}

	if c.Uplink.OutboundPriority <= 0 ||
		c.Uplink.OutboundPriority >= 10000 ||
		c.Uplink.InboundPriority <= 0 ||
		c.Uplink.InboundPriority >= 10000 ||
		c.Uplink.OutboundPriority == c.Uplink.InboundPriority {
		return fmt.Errorf("invalid routing priorities")
	}

	if !regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,11}$`).
		MatchString(c.Firewall.ChainPrefix) {
		return fmt.Errorf("invalid firewall chain prefix")
	}

	if c.Firewall.LockTimeout < 1 || c.Firewall.LockTimeout > 60 {
		return fmt.Errorf("invalid firewall lock timeout")
	}

	if c.Reconcile.Interval < 1 || c.Reconcile.Interval > 300 ||
		c.Reconcile.CommandTimeout < 1 ||
		c.Reconcile.CommandTimeout > 120 {
		return fmt.Errorf("invalid reconcile timing")
	}

	if c.Firewall.AllowWAN ||
		!c.Firewall.PreserveLoopback ||
		!c.Firewall.ProtectHostPorts ||
		!c.Uplink.DisableIPv6 {
		return fmt.Errorf("unsafe or unsupported network policy")
	}

	return nil
}
