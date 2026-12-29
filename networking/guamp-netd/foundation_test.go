package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestValidConfig(t *testing.T) {
	if _, err := LoadConfig("config.example.json"); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidConfig(t *testing.T) {
	tests := []struct {
		name string
		edit func(*Config)
	}{
		{"version", func(c *Config) {
			c.Version = 99
		}},
		{"relative-path", func(c *Config) {
			c.DockerSocket = "docker.sock"
		}},
		{"outside-base", func(c *Config) {
			c.DockerSocket = "/tmp/docker.sock"
		}},
		{"duplicate-interface", func(c *Config) {
			c.Uplink.GuestInterface = c.Uplink.HostInterface
		}},
		{"invalid-interface", func(c *Config) {
			c.Uplink.Interface = "wlan0;echo"
		}},
		{"different-subnet", func(c *Config) {
			c.Uplink.GuestAddress = "10.254.78.2/30"
		}},
		{"broadcast-address", func(c *Config) {
			c.Uplink.GuestAddress = "10.254.77.3/30"
		}},
		{"duplicate-priority", func(c *Config) {
			c.Uplink.InboundPriority = c.Uplink.OutboundPriority
		}},
		{"invalid-chain", func(c *Config) {
			c.Firewall.ChainPrefix = "GUAMP BAD"
		}},
		{"wan-publication", func(c *Config) {
			c.Firewall.AllowWAN = true
		}},
		{"unsafe-loopback", func(c *Config) {
			c.Firewall.PreserveLoopback = false
		}},
		{"invalid-timeout", func(c *Config) {
			c.Reconcile.CommandTimeout = 0
		}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := LoadConfig("config.example.json")
			if err != nil {
				t.Fatal(err)
			}

			tc.edit(cfg)

			if err := cfg.Validate(); err == nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
}

func TestHostServicePublicationConfigIsExplicitAndLoopbackOnly(t *testing.T) {
	cfg, err := LoadConfig("config.example.json")
	if err != nil {
		t.Fatal(err)
	}
	cfg.HostServices = []HostServicePublication{{
		Interface: "tailscale0", Protocol: "tcp", HostPort: 8022,
		TargetHost: "127.0.0.1", TargetPort: 8022,
	}}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid explicit loopback publication rejected: %v", err)
	}
	for _, invalid := range []HostServicePublication{
		{Interface: "wlan0", Protocol: "tcp", HostPort: 8022, TargetHost: "127.0.0.1", TargetPort: 8022},
		{Interface: "tailscale0", Protocol: "tcp", HostPort: 8022, TargetHost: "10.23.42.53", TargetPort: 8022},
		{Interface: "tailscale0", Protocol: "tcp", HostPort: 0, TargetHost: "127.0.0.1", TargetPort: 8022},
		{Interface: "tailscale0", Protocol: "icmp", HostPort: 8022, TargetHost: "127.0.0.1", TargetPort: 8022},
	} {
		cfg.HostServices = []HostServicePublication{invalid}
		if err := cfg.Validate(); err == nil {
			t.Fatalf("unsafe host service publication accepted: %+v", invalid)
		}
	}
	cfg.HostServices = []HostServicePublication{
		{Interface: "tailscale0", Protocol: "tcp", HostPort: 8022, TargetHost: "127.0.0.1", TargetPort: 8022},
		{Interface: "tailscale0", Protocol: "tcp", HostPort: 8022, TargetHost: "127.0.0.1", TargetPort: 22},
	}
	if err := cfg.Validate(); err == nil {
		t.Fatal("duplicate native host listener was accepted")
	}
}

func TestInstanceLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "netd.lock")

	first, err := AcquireLock(path)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()

	second, err := AcquireLock(path)
	if err == nil {
		second.Close()
		t.Fatal("duplicate instance lock accepted")
	}

	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	third, err := AcquireLock(path)
	if err != nil {
		t.Fatal(err)
	}
	defer third.Close()
}

func TestCommandExecution(t *testing.T) {
	r := Runner{Timeout: time.Second}

	out, err := r.Run(
		context.Background(), "printf", "%s", "GUAMP_OK",
	)

	if err != nil || out != "GUAMP_OK" {
		t.Fatalf("output=%q error=%v", out, err)
	}
}

func TestCommandFailure(t *testing.T) {
	r := Runner{Timeout: time.Second}

	if _, err := r.Run(
		context.Background(), "false",
	); err == nil {
		t.Fatal("command failure ignored")
	}
}

func TestCommandTimeout(t *testing.T) {
	r := Runner{Timeout: 100 * time.Millisecond}

	_, err := r.Run(
		context.Background(), "sleep", "5",
	)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unexpected timeout result: %v", err)
	}
}
