//go:build linux

package main

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"os"
	"runtime"
	"strings"
)

func withNetworkNamespace(pid int, expected string, fn func() error) (err error) {
	identity, err := ReadProcessIdentity(pid)
	if err != nil {
		return err
	}
	if identity.NetworkNS != expected {
		return fmt.Errorf("network namespace identity changed")
	}
	target, err := os.Open(fmt.Sprintf("/proc/%d/ns/net", pid))
	if err != nil {
		return err
	}
	defer target.Close()
	host, err := os.Open("/proc/self/ns/net")
	if err != nil {
		return err
	}
	defer host.Close()
	runtime.LockOSThread()
	entered := false
	defer func() {
		if entered {
			if restoreErr := setNetworkNamespace(int(host.Fd())); restoreErr != nil {
				runtime.Goexit()
			}
		}
		runtime.UnlockOSThread()
	}()
	if err := identity.Verify(); err != nil {
		return err
	}
	if err := setNetworkNamespace(int(target.Fd())); err != nil {
		return fmt.Errorf("enter publication network namespace: %w", err)
	}
	entered = true
	err = fn()
	if restoreErr := setNetworkNamespace(int(host.Fd())); restoreErr != nil {
		return fmt.Errorf("restore Android network namespace: %w", restoreErr)
	}
	entered = false
	if verifyErr := identity.Verify(); verifyErr != nil {
		return verifyErr
	}
	return err
}

func interfaceAddressesInNamespace(pid int, ns, name string) ([]netip.Addr, error) {
	var addresses []netip.Addr
	err := withNetworkNamespace(pid, ns, func() error {
		var err error
		addresses, err = localInterfaceAddresses(name)
		return err
	})
	return addresses, err
}

func listenTCPInNamespace(ctx context.Context, pid int, ns, address string) (net.Listener, error) {
	var listener net.Listener
	err := withNetworkNamespace(pid, ns, func() error {
		network := "tcp4"
		if strings.HasPrefix(address, "[") {
			network = "tcp6"
		}
		var err error
		listener, err = (&net.ListenConfig{}).Listen(ctx, network, address)
		return err
	})
	if err != nil && listener != nil {
		_ = listener.Close()
		listener = nil
	}
	return listener, err
}

func listenUDPInNamespace(ctx context.Context, pid int, ns, address string) (net.PacketConn, error) {
	var packet net.PacketConn
	err := withNetworkNamespace(pid, ns, func() error {
		network := "udp4"
		if strings.HasPrefix(address, "[") {
			network = "udp6"
		}
		var err error
		packet, err = (&net.ListenConfig{}).ListenPacket(ctx, network, address)
		return err
	})
	if err != nil && packet != nil {
		_ = packet.Close()
		packet = nil
	}
	return packet, err
}

func dialLoopbackInNamespace(ctx context.Context, protocol string, pid int, ns, address string) (net.Conn, error) {
	target, err := netip.ParseAddrPort(address)
	if err != nil || !target.Addr().IsLoopback() || target.Port() == 0 {
		return nil, fmt.Errorf("namespace target must be an explicit loopback IP and nonzero port")
	}
	if protocol != "tcp" && protocol != "udp" {
		return nil, fmt.Errorf("unsupported namespace target protocol %q", protocol)
	}
	network := protocol + "4"
	if target.Addr().Is6() {
		network = protocol + "6"
	}
	var conn net.Conn
	err = withNetworkNamespace(pid, ns, func() error {
		var dialErr error
		conn, dialErr = (&net.Dialer{}).DialContext(ctx, network, target.String())
		return dialErr
	})
	if err != nil {
		if conn != nil {
			_ = conn.Close()
		}
		return nil, err
	}
	return conn, nil
}

func (DockerNamespaceTCPDialer) DialLoopbackInNamespace(ctx context.Context, protocol string, pid int, ns, address string) (net.Conn, error) {
	return dialLoopbackInNamespace(ctx, protocol, pid, ns, address)
}
