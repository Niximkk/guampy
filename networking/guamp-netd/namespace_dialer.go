package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"runtime"
	"syscall"
)

type DockerNamespaceTCPDialer struct {
	Config *Config
}

func (d DockerNamespaceTCPDialer) DialContext(ctx context.Context, address string) (net.Conn, error) {
	return d.dialContext(ctx, "tcp4", address)
}

func (d DockerNamespaceTCPDialer) DialUDPContext(ctx context.Context, address string) (net.Conn, error) {
	return d.dialContext(ctx, "udp4", address)
}

func (d DockerNamespaceTCPDialer) dialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if d.Config == nil {
		return nil, fmt.Errorf("Docker namespace dialer has no configuration")
	}
	if network == "tcp4" {
		if _, err := net.ResolveTCPAddr(network, address); err != nil {
			return nil, fmt.Errorf("invalid container TCP address: %w", err)
		}
	} else if _, err := net.ResolveUDPAddr(network, address); err != nil {
		return nil, fmt.Errorf("invalid container UDP address: %w", err)
	}
	pinned, err := PinDockerNamespace(d.Config)
	if err != nil {
		return nil, fmt.Errorf("pin Docker namespace for port forwarding: %w", err)
	}
	defer pinned.Close()
	host, err := os.Open("/proc/self/ns/net")
	if err != nil {
		return nil, err
	}
	defer host.Close()
	runtime.LockOSThread()
	entered := false
	defer func() {
		if entered {
			if err := setNetworkNamespace(int(host.Fd())); err != nil {
				// Keep the thread locked so the runtime retires it instead of
				// returning a Docker-netns thread to the Android process pool.
				runtime.Goexit()
			}
		}
		runtime.UnlockOSThread()
	}()
	if err := pinned.Identity.Verify(); err != nil {
		return nil, err
	}
	if err := setNetworkNamespace(int(pinned.File.Fd())); err != nil {
		return nil, fmt.Errorf("enter Docker network namespace: %w", err)
	}
	entered = true
	conn, dialErr := (&net.Dialer{}).DialContext(ctx, network, address)
	restoreErr := setNetworkNamespace(int(host.Fd()))
	if restoreErr != nil {
		if conn != nil {
			_ = conn.Close()
		}
		return nil, fmt.Errorf("restore Android network namespace: %w", restoreErr)
	}
	entered = false
	if verifyErr := pinned.Identity.Verify(); verifyErr != nil {
		if conn != nil {
			_ = conn.Close()
		}
		return nil, verifyErr
	}
	if dialErr != nil {
		return nil, dialErr
	}
	return conn, nil
}

func setNetworkNamespace(fd int) error {
	_, _, errno := syscall.RawSyscall(setnsSyscallNumber, uintptr(fd), uintptr(syscall.CLONE_NEWNET), 0)
	if errno != 0 {
		return errno
	}
	return nil
}
