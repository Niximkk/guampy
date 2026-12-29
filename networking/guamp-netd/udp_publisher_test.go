package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type fakeNamespaceUDPDialer struct {
	mu        sync.Mutex
	addresses []string
}

type blockingNamespaceUDPDialer struct {
	connected chan struct{}
	server    net.Conn
}

type recordingPacketConn struct {
	addr net.Addr
	done chan struct{}
	once sync.Once
}

func newRecordingPacketConn(address string) (*recordingPacketConn, error) {
	addr, err := net.ResolveUDPAddr("udp", address)
	if err != nil {
		return nil, err
	}
	return &recordingPacketConn{addr: addr, done: make(chan struct{})}, nil
}
func (c *recordingPacketConn) ReadFrom([]byte) (int, net.Addr, error) {
	<-c.done
	return 0, nil, net.ErrClosed
}
func (c *recordingPacketConn) WriteTo(data []byte, _ net.Addr) (int, error) { return len(data), nil }
func (c *recordingPacketConn) Close() error                                 { c.once.Do(func() { close(c.done) }); return nil }
func (c *recordingPacketConn) LocalAddr() net.Addr                          { return c.addr }
func (c *recordingPacketConn) SetDeadline(time.Time) error                  { return nil }
func (c *recordingPacketConn) SetReadDeadline(time.Time) error              { return nil }
func (c *recordingPacketConn) SetWriteDeadline(time.Time) error             { return nil }

func TestUDPInterfacePublicationFollowsWifiAddressAndPreservesLoopback(t *testing.T) {
	p, _ := newTestUDPPortPublisher(&fakeNamespaceUDPDialer{})
	current := netip.MustParseAddr("192.168.44.7")
	p.InterfaceAddresses = func(name string) ([]netip.Addr, error) {
		if name == "wlan0" {
			return []netip.Addr{current}, nil
		}
		if name == "lo" {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("::1")}, nil
		}
		return nil, fmt.Errorf("unexpected interface %q", name)
	}
	p.ListenPacket = func(_ context.Context, address string) (net.PacketConn, error) {
		return newRecordingPacketConn(address)
	}
	targets := []PublishedTarget{{HostInterface: "wlan0", HostPort: 19003, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 5353, Protocol: "udp"}, {HostInterface: "lo", HostPort: 19003, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 5353, Protocol: "udp"}}
	if err := p.Sync(context.Background(), targets); err != nil {
		t.Fatal(err)
	}
	if len(p.listeners) != 3 {
		t.Fatalf("expected WLAN plus IPv4/IPv6 loopback UDP listeners: %v", p.listeners)
	}
	current = netip.MustParseAddr("10.42.8.4")
	if err := p.Sync(context.Background(), targets); err != nil {
		t.Fatal(err)
	}
	if len(p.listeners) != 3 {
		t.Fatalf("DHCP reconciliation left wrong UDP listeners: %v", p.listeners)
	}
	for key := range p.listeners {
		if strings.Contains(key, "192.168.44.7") {
			t.Fatalf("stale UDP listener remains: %v", p.listeners)
		}
	}
	if err := p.Sync(context.Background(), targets[1:]); err != nil {
		t.Fatal(err)
	}
	if len(p.listeners) != 2 {
		t.Fatalf("Wi-Fi loss did not preserve only UDP loopback listeners: %v", p.listeners)
	}
	_ = p.Close()
}

func TestUDPOptionalTailscaleInterfacePublishesIPv4AndIPv6(t *testing.T) {
	p, _ := newTestUDPPortPublisher(&fakeNamespaceUDPDialer{})
	p.InterfaceAddresses = func(name string) ([]netip.Addr, error) {
		if name != "tailscale0" {
			return nil, fmt.Errorf("unexpected interface %q", name)
		}
		return []netip.Addr{
			netip.MustParseAddr("100.64.0.9"),
			netip.MustParseAddr("fd7a:115c:a1e0::9"),
		}, nil
	}
	p.ListenPacket = func(_ context.Context, address string) (net.PacketConn, error) {
		return newRecordingPacketConn(address)
	}
	target := PublishedTarget{HostInterface: "tailscale0", HostPort: 19004, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 53, Protocol: "udp"}
	if err := p.Sync(context.Background(), []PublishedTarget{target}); err != nil {
		t.Fatal(err)
	}
	if len(p.listeners) != 2 {
		t.Fatalf("expected Tailscale IPv4 and IPv6 UDP listeners, got %v", p.listeners)
	}
	_ = p.Close()
}

func TestUDPOptionalTailscaleInterfaceCanBeAbsent(t *testing.T) {
	p, _ := newTestUDPPortPublisher(&fakeNamespaceUDPDialer{})
	p.InterfaceAddresses = func(name string) ([]netip.Addr, error) {
		if name != "tailscale0" {
			return nil, fmt.Errorf("unexpected interface %q", name)
		}
		return nil, nil
	}
	p.ListenPacket = func(_ context.Context, address string) (net.PacketConn, error) {
		return newRecordingPacketConn(address)
	}
	target := PublishedTarget{HostInterface: "tailscale0", HostPort: 19005, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 53, Protocol: "udp"}
	if err := p.Sync(context.Background(), []PublishedTarget{target}); err != nil {
		t.Fatal(err)
	}
	if len(p.listeners) != 0 {
		t.Fatalf("absent Tailscale interface created listeners: %v", p.listeners)
	}
	_ = p.Close()
}

func TestUDPTailscalePublicationUsesProviderNamespace(t *testing.T) {
	p, _ := newTestUDPPortPublisher(&fakeNamespaceUDPDialer{})
	called := false
	p.NamespaceAddresses = func(pid int, ns, name string) ([]netip.Addr, error) {
		if pid != 123 || ns != "net:[456]" || name != "tailscale0" {
			t.Fatalf("unexpected namespace address request: %d %s %s", pid, ns, name)
		}
		return []netip.Addr{netip.MustParseAddr("100.64.0.9")}, nil
	}
	p.ListenInNamespace = func(_ context.Context, pid int, ns, address string) (net.PacketConn, error) {
		called = true
		if pid != 123 || ns != "net:[456]" || address != "100.64.0.9:19007" {
			t.Fatalf("unexpected namespaced UDP bind: %d %s %s", pid, ns, address)
		}
		return newRecordingPacketConn(address)
	}
	target := PublishedTarget{HostInterface: "tailscale0", NetworkPID: 123, NetworkNS: "net:[456]", HostPort: 19007, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 53, Protocol: "udp"}
	if err := p.Sync(context.Background(), []PublishedTarget{target}); err != nil {
		t.Fatal(err)
	}
	if !called || len(p.listeners) != 1 {
		t.Fatalf("provider namespace UDP listener was not installed: %v", p.listeners)
	}
	_ = p.Close()
}

func TestNativeHostUDPServiceBindsInTailscaleNamespace(t *testing.T) {
	dialer := &fakeLoopbackNamespaceDialer{}
	p, port := newTestUDPPortPublisher(dialer)
	p.InterfaceAddresses = func(name string) ([]netip.Addr, error) {
		if name != "tailscale0" {
			t.Fatalf("unexpected interface lookup %q", name)
		}
		return []netip.Addr{netip.MustParseAddr("100.64.0.9")}, nil
	}
	p.NamespaceAddresses = func(pid int, ns, name string) ([]netip.Addr, error) {
		if pid != 123 || ns != "net:[456]" || name != "tailscale0" {
			t.Fatalf("unexpected Tailscale namespace lookup: %d %s %s", pid, ns, name)
		}
		return []netip.Addr{netip.MustParseAddr("100.64.0.9")}, nil
	}
	var bind string
	p.ListenInNamespace = func(_ context.Context, pid int, ns, address string) (net.PacketConn, error) {
		if pid != 123 || ns != "net:[456]" {
			t.Fatalf("unexpected Tailscale namespace listener: %d %s", pid, ns)
		}
		bind = address
		return newRecordingPacketConn(address)
	}
	target := PublishedTarget{
		HostInterface: "tailscale0", NetworkPID: 123, NetworkNS: "net:[456]",
		HostPort: port, Protocol: "udp", TargetAddress: "127.0.0.1:5353",
		TargetNetPID: 42, TargetNetNS: "net:[1]",
	}
	if err := p.Sync(context.Background(), []PublishedTarget{target}); err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if bind != net.JoinHostPort("100.64.0.9", fmt.Sprint(port)) || len(p.listeners) != 1 {
		t.Fatalf("native UDP service did not bind inside Tailscale namespace: bind=%q listeners=%v", bind, p.listeners)
	}
}

func TestNativeHostUDPSessionDialsLoopbackNamespace(t *testing.T) {
	dialer := &fakeLoopbackNamespaceDialer{}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	owner := &managedUDPListener{sessions: make(map[string]*udpClientSession)}
	target := PublishedTarget{
		HostInterface: "tailscale0", NetworkPID: 123, NetworkNS: "net:[456]",
		HostPort: 15353, Protocol: "udp", TargetAddress: "127.0.0.1:5353",
		TargetNetPID: 42, TargetNetNS: "net:[1]",
	}
	session := &udpClientSession{
		key: "peer", remote: &net.UDPAddr{IP: net.ParseIP("100.64.0.8"), Port: 40000},
		owner: owner, dialer: dialer, target: target, idle: time.Second,
		ctx: ctx, cancel: cancel, queue: make(chan []byte, 1), activity: make(chan struct{}, 1),
	}
	owner.sessions[session.key] = session
	session.queue <- []byte("dns-query")
	done := make(chan struct{})
	go func() { session.run(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("native host UDP session did not stop")
	}
	if dialer.protocol != "udp" || dialer.pid != 42 || dialer.ns != "net:[1]" || dialer.target != "127.0.0.1:5353" {
		t.Fatalf("native host UDP dial was incorrect: %+v", dialer)
	}
}

func TestUDPAutomaticTailscalePortConflictIsSkipped(t *testing.T) {
	p, _ := newTestUDPPortPublisher(&fakeNamespaceUDPDialer{})
	p.InterfaceAddresses = func(string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("100.64.0.9")}, nil
	}
	p.ListenPacket = func(context.Context, string) (net.PacketConn, error) {
		return nil, syscall.EADDRINUSE
	}
	target := PublishedTarget{HostInterface: "tailscale0", AutoTailscale: true, HostPort: 19009, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 53, Protocol: "udp"}
	if err := p.Sync(context.Background(), []PublishedTarget{target}); err != nil {
		t.Fatalf("automatic Tailscale port collision disrupted the UDP publisher: %v", err)
	}
	if len(p.listeners) != 0 {
		t.Fatalf("conflicted automatic Tailscale UDP listener was retained: %v", p.listeners)
	}
	_ = p.Close()
}

func TestUDPTailscaleContainerReplacementClosesOldNamespaceListenerOnRebindFailure(t *testing.T) {
	p, _ := newTestUDPPortPublisher(&fakeNamespaceUDPDialer{})
	p.NamespaceAddresses = func(int, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("100.64.0.9")}, nil
	}
	var old *recordingPacketConn
	p.ListenInNamespace = func(_ context.Context, _ int, ns, address string) (net.PacketConn, error) {
		if ns == "net:[1]" {
			old, _ = newRecordingPacketConn(address)
			return old, nil
		}
		return nil, fmt.Errorf("injected replacement bind failure")
	}
	target := PublishedTarget{HostInterface: "tailscale0", NetworkPID: 123, NetworkNS: "net:[1]", HostPort: 19011, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 53, Protocol: "udp"}
	if err := p.Sync(context.Background(), []PublishedTarget{target}); err != nil {
		t.Fatal(err)
	}
	target.NetworkPID, target.NetworkNS = 456, "net:[2]"
	if err := p.Sync(context.Background(), []PublishedTarget{target}); err == nil {
		t.Fatal("expected replacement namespace bind failure")
	}
	if old == nil || len(p.listeners) != 0 {
		t.Fatalf("old Tailscale namespace listener was left orphaned: old=%v listeners=%v", old, p.listeners)
	}
	select {
	case <-old.done:
	default:
		t.Fatal("old Tailscale UDP listener remains open")
	}
	_ = p.Close()
}

func (d *blockingNamespaceUDPDialer) DialUDPContext(context.Context, string) (net.Conn, error) {
	client, server := net.Pipe()
	d.server = server
	go func() { _, _ = io.Copy(io.Discard, server) }()
	close(d.connected)
	return client, nil
}

func (d *fakeNamespaceUDPDialer) DialUDPContext(ctx context.Context, address string) (net.Conn, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}
	client, server := net.Pipe()
	d.mu.Lock()
	d.addresses = append(d.addresses, address)
	d.mu.Unlock()
	go func() {
		defer server.Close()
		buffer := make([]byte, 65535)
		for {
			n, err := server.Read(buffer)
			if n > 0 {
				if _, writeErr := server.Write(buffer[:n]); writeErr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	return client, nil
}

func (d *fakeNamespaceUDPDialer) snapshot() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.addresses...)
}

func newTestUDPPortPublisher(dialer NamespaceUDPDialer) (*UDPPortPublisher, uint16) {
	reservation, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	port := uint16(reservation.LocalAddr().(*net.UDPAddr).Port)
	_ = reservation.Close()
	publisher := NewUDPPortPublisher(dialer, true)
	publisher.HostAddresses = func() ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	return publisher, port
}

func udpTarget(hostPort uint16, containerIP string, containerPort uint16) PublishedTarget {
	return PublishedTarget{HostIP: "127.0.0.1", HostPort: hostPort, ContainerIPs: []string{containerIP}, ContainerPort: containerPort, Protocol: "udp"}
}

func udpRoundTrip(address string, payload string) error {
	remote, err := net.ResolveUDPAddr("udp4", address)
	if err != nil {
		return err
	}
	client, err := net.DialUDP("udp4", nil, remote)
	if err != nil {
		return err
	}
	defer client.Close()
	if err := client.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return err
	}
	if _, err := client.Write([]byte(payload)); err != nil {
		return err
	}
	buffer := make([]byte, 65535)
	n, err := client.Read(buffer)
	if err != nil {
		return err
	}
	if string(buffer[:n]) != payload {
		return fmt.Errorf("unexpected UDP response %q, want %q", buffer[:n], payload)
	}
	return nil
}

func sendAndReceiveUDP(t *testing.T, address string, payload string) {
	t.Helper()
	if err := udpRoundTrip(address, payload); err != nil {
		t.Fatal(err)
	}
}

func waitForUDPSessions(t *testing.T, listener *managedUDPListener, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		listener.sessionsMu.Lock()
		count := len(listener.sessions)
		listener.sessionsMu.Unlock()
		if count == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	listener.sessionsMu.Lock()
	count := len(listener.sessions)
	listener.sessionsMu.Unlock()
	t.Fatalf("UDP session count=%d, want %d", count, want)
}

func waitForAtLeastUDPSessions(t *testing.T, listener *managedUDPListener, minimum int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		listener.sessionsMu.Lock()
		count := len(listener.sessions)
		listener.sessionsMu.Unlock()
		if count >= minimum {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	listener.sessionsMu.Lock()
	count := len(listener.sessions)
	listener.sessionsMu.Unlock()
	t.Fatalf("UDP session count=%d, want at least %d", count, minimum)
}

func TestUDPPortPublisherRequestResponseAndMultipleClients(t *testing.T) {
	dialer := &fakeNamespaceUDPDialer{}
	publisher, port := newTestUDPPortPublisher(dialer)
	if err := publisher.Sync(context.Background(), []PublishedTarget{udpTarget(port, "172.18.0.2", 5353)}); err != nil {
		t.Fatal(err)
	}
	defer publisher.Close()
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port)))
	sendAndReceiveUDP(t, address, "one-client")

	var wg sync.WaitGroup
	errors := make(chan error, 2)
	for _, payload := range []string{"client-a", "client-b"} {
		payload := payload
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := udpRoundTrip(address, payload); err != nil {
				errors <- err
			}
		}()
	}
	wg.Wait()
	close(errors)
	for err := range errors {
		t.Fatal(err)
	}
	waitForAtLeastUDPSessions(t, publisher.listeners[udpListenerKey(netip.MustParseAddr("127.0.0.1"), port)], 2)
	if got := dialer.snapshot(); len(got) < 2 {
		t.Fatalf("expected distinct Docker UDP sessions for simultaneous clients, got %v", got)
	}
}

func TestUDPPortPublisherSessionExpiration(t *testing.T) {
	dialer := &fakeNamespaceUDPDialer{}
	publisher, port := newTestUDPPortPublisher(dialer)
	publisher.IdleTimeout = 80 * time.Millisecond
	if err := publisher.Sync(context.Background(), []PublishedTarget{udpTarget(port, "172.18.0.2", 5353)}); err != nil {
		t.Fatal(err)
	}
	defer publisher.Close()
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port)))
	sendAndReceiveUDP(t, address, "expires")
	listener := publisher.listeners[udpListenerKey(netip.MustParseAddr("127.0.0.1"), port)]
	waitForUDPSessions(t, listener, 0)
	sendAndReceiveUDP(t, address, "recreated")
	if got := dialer.snapshot(); len(got) != 2 {
		t.Fatalf("expired UDP session was not recreated: %v", got)
	}
}

func TestUDPPortPublisherCapsClientSessions(t *testing.T) {
	dialer := &fakeNamespaceUDPDialer{}
	publisher, port := newTestUDPPortPublisher(dialer)
	publisher.MaxSessions = 1
	target := udpTarget(port, "172.18.0.2", 5353)
	if err := publisher.Sync(context.Background(), []PublishedTarget{target}); err != nil {
		t.Fatal(err)
	}
	listener := publisher.listeners[udpListenerKey(netip.MustParseAddr("127.0.0.1"), port)]
	_, generation := listener.getTarget()
	first, created := listener.sessionFor(&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 10001}, target, generation, dialer, publisher.idleTimeout(), publisher.maxSessions())
	if first == nil || !created {
		t.Fatal("first client session was not admitted")
	}
	second, created := listener.sessionFor(&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 10002}, target, generation, dialer, publisher.idleTimeout(), publisher.maxSessions())
	if second != nil || created {
		t.Fatal("session limit did not reject an additional client")
	}
	if err := publisher.Close(); err != nil {
		t.Fatal(err)
	}
	waitForUDPSessions(t, listener, 0)
}

func TestUDPPortPublisherContainerIPChangeAndRemoval(t *testing.T) {
	dialer := &fakeNamespaceUDPDialer{}
	publisher, port := newTestUDPPortPublisher(dialer)
	target := udpTarget(port, "172.18.0.2", 5353)
	if err := publisher.Sync(context.Background(), []PublishedTarget{target}); err != nil {
		t.Fatal(err)
	}
	defer publisher.Close()
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port)))
	sendAndReceiveUDP(t, address, "before-update")

	updated := udpTarget(port, "172.18.0.3", 5354)
	if err := publisher.Sync(context.Background(), []PublishedTarget{updated}); err != nil {
		t.Fatal(err)
	}
	listener := publisher.listeners[udpListenerKey(netip.MustParseAddr("127.0.0.1"), port)]
	waitForUDPSessions(t, listener, 0)
	sendAndReceiveUDP(t, address, "after-update")
	got := dialer.snapshot()
	if len(got) != 2 || got[0] != "172.18.0.2:5353" || got[1] != "172.18.0.3:5354" {
		t.Fatalf("UDP sessions did not follow the inspected container target: %v", got)
	}

	if err := publisher.Sync(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if len(publisher.listeners) != 0 {
		t.Fatal("UDP listener remained after container removal")
	}
}

func TestUDPPortPublisherEnforcesLANAndContainerAddressRestrictions(t *testing.T) {
	dialer := &fakeNamespaceUDPDialer{}
	publisher, port := newTestUDPPortPublisher(dialer)
	publisher.AllowLAN = false
	if err := publisher.Sync(context.Background(), []PublishedTarget{udpTargetWithHost(port, "10.23.42.53", "172.18.0.2", 5353)}); err == nil {
		t.Fatal("UDP publisher accepted LAN binding while allow_lan_publication is false")
	}
	publisher.AllowLAN = true
	if err := publisher.Sync(context.Background(), []PublishedTarget{udpTargetWithHost(port, "10.23.42.54", "172.18.0.2", 5353)}); err == nil {
		t.Fatal("UDP publisher accepted an unassigned Android address")
	}
	if err := publisher.Sync(context.Background(), []PublishedTarget{udpTargetWithHost(port, "127.0.0.1", "8.8.8.8", 5353)}); err == nil {
		t.Fatal("UDP publisher accepted a non-container or non-private target address")
	}
	if len(publisher.listeners) != 0 {
		t.Fatal("rejected UDP security targets created listeners")
	}
	if err := publisher.Sync(context.Background(), []PublishedTarget{udpTargetWithHost(port, "0.0.0.0", "172.18.0.2", 5353)}); err != nil {
		t.Fatal(err)
	}
	listener := publisher.listeners[udpListenerKey(netip.MustParseAddr("127.0.0.1"), port)]
	if listener == nil || listener.packet.LocalAddr().String() != net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port))) {
		t.Fatal("wildcard input created a wildcard socket instead of exact permitted host sockets")
	}
	if err := publisher.Close(); err != nil {
		t.Fatal(err)
	}
}

func udpTargetWithHost(hostPort uint16, hostIP, containerIP string, containerPort uint16) PublishedTarget {
	return PublishedTarget{HostIP: hostIP, HostPort: hostPort, ContainerIPs: []string{containerIP}, ContainerPort: containerPort, Protocol: "udp"}
}

func TestUDPPortPublisherConcurrentReconciliationDoesNotDuplicate(t *testing.T) {
	dialer := &fakeNamespaceUDPDialer{}
	publisher, port := newTestUDPPortPublisher(dialer)
	var listenCalls int
	var listenMu sync.Mutex
	defaultListen := publisher.ListenPacket
	publisher.ListenPacket = func(ctx context.Context, address string) (net.PacketConn, error) {
		listenMu.Lock()
		listenCalls++
		listenMu.Unlock()
		return defaultListen(ctx, address)
	}
	target := udpTarget(port, "172.18.0.2", 5353)
	var wg sync.WaitGroup
	errors := make(chan error, 16)
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := publisher.Sync(context.Background(), []PublishedTarget{target}); err != nil {
				errors <- err
			}
		}()
	}
	wg.Wait()
	close(errors)
	for err := range errors {
		t.Fatal(err)
	}
	if listenCalls != 1 || len(publisher.listeners) != 1 {
		t.Fatalf("concurrent Sync duplicated UDP listeners: listenCalls=%d listeners=%d", listenCalls, len(publisher.listeners))
	}
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port)))
	sendAndReceiveUDP(t, address, "active-before-shutdown")
	listener := publisher.listeners[udpListenerKey(netip.MustParseAddr("127.0.0.1"), port)]
	if err := publisher.Close(); err != nil {
		t.Fatal(err)
	}
	waitForUDPSessions(t, listener, 0)
	if len(publisher.listeners) != 0 {
		t.Fatal("UDP listener remained after shutdown")
	}
}

func TestUDPPortPublisherShutdownWhileClientSessionIsActive(t *testing.T) {
	dialer := &blockingNamespaceUDPDialer{connected: make(chan struct{})}
	publisher, port := newTestUDPPortPublisher(dialer)
	if err := publisher.Sync(context.Background(), []PublishedTarget{udpTarget(port, "172.18.0.2", 5353)}); err != nil {
		t.Fatal(err)
	}
	client, err := net.Dial("udp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port))))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, err := client.Write([]byte("in-flight")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-dialer.connected:
	case <-time.After(time.Second):
		t.Fatal("UDP session did not connect to the Docker namespace target")
	}
	listener := publisher.listeners[udpListenerKey(netip.MustParseAddr("127.0.0.1"), port)]
	if err := publisher.Close(); err != nil {
		t.Fatal(err)
	}
	waitForUDPSessions(t, listener, 0)
	if err := client.SetReadDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, 32)
	if _, err := client.Read(buffer); err == nil {
		t.Fatal("shutdown unexpectedly returned a response from an active UDP session")
	}
	_ = dialer.server.Close()
}

type failingPacketConn struct{ net.PacketConn }

func (f failingPacketConn) ReadFrom([]byte) (int, net.Addr, error) {
	return 0, nil, fmt.Errorf("injected UDP socket failure")
}

func (f failingPacketConn) Close() error { return nil }

func (f failingPacketConn) LocalAddr() net.Addr {
	return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1}
}

func TestUDPPortPublisherRecoversAfterSocketReadFailure(t *testing.T) {
	dialer := &fakeNamespaceUDPDialer{}
	publisher, port := newTestUDPPortPublisher(dialer)
	defaultListen := publisher.ListenPacket
	var mu sync.Mutex
	listenCalls := 0
	publisher.ListenPacket = func(ctx context.Context, address string) (net.PacketConn, error) {
		mu.Lock()
		listenCalls++
		call := listenCalls
		mu.Unlock()
		if call == 1 {
			return failingPacketConn{}, nil
		}
		return defaultListen(ctx, address)
	}
	target := udpTarget(port, "172.18.0.2", 5353)
	if err := publisher.Sync(context.Background(), []PublishedTarget{target}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		publisher.mu.Lock()
		active := len(publisher.listeners)
		publisher.mu.Unlock()
		if active == 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if err := publisher.Sync(context.Background(), []PublishedTarget{target}); err != nil {
		t.Fatal(err)
	}
	if listenCalls != 2 || len(publisher.listeners) != 1 {
		t.Fatalf("UDP socket failure was not recovered: listenCalls=%d active=%d", listenCalls, len(publisher.listeners))
	}
	defer publisher.Close()
	sendAndReceiveUDP(t, net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port))), "recovered")
}

func TestMultiProtocolPublisherAllowsTCPAndUDPToSharePort(t *testing.T) {
	reservation, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := uint16(reservation.Addr().(*net.TCPAddr).Port)
	_ = reservation.Close()
	addresses := func() ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil }
	tcp := NewTCPPortPublisher(&fakeNamespaceDialer{}, true)
	tcp.HostAddresses = addresses
	udp := NewUDPPortPublisher(&fakeNamespaceUDPDialer{}, true)
	udp.HostAddresses = addresses
	publisher := NewMultiProtocolPortPublisher(tcp, udp)
	defer publisher.Close()
	if err := publisher.Sync(context.Background(), []PublishedTarget{
		{HostIP: "127.0.0.1", HostPort: port, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 8080, Protocol: "tcp"},
		udpTarget(port, "172.18.0.2", 5353),
	}); err != nil {
		t.Fatal(err)
	}
	if len(tcp.listeners) != 1 || len(udp.listeners) != 1 {
		t.Fatalf("TCP and UDP did not both bind the shared port: tcp=%d udp=%d", len(tcp.listeners), len(udp.listeners))
	}
}

func TestMultiProtocolPublisherClearsPartialApplyOnFailure(t *testing.T) {
	addresses := func() ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil }
	tcp := NewTCPPortPublisher(&fakeNamespaceDialer{}, true)
	tcp.HostAddresses = addresses
	tcp.Listen = func(context.Context, string) (net.Listener, error) {
		return nil, fmt.Errorf("injected TCP bind failure")
	}
	udp, port := newTestUDPPortPublisher(&fakeNamespaceUDPDialer{})
	udp.HostAddresses = addresses
	publisher := NewMultiProtocolPortPublisher(tcp, udp)
	err := publisher.Sync(context.Background(), []PublishedTarget{
		{HostIP: "127.0.0.1", HostPort: port, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 8080, Protocol: "tcp"},
		udpTarget(port, "172.18.0.2", 5353),
	})
	if err == nil {
		t.Fatal("injected TCP failure was accepted")
	}
	if len(tcp.listeners) != 0 || len(udp.listeners) != 0 {
		t.Fatalf("partial protocol application remained active: tcp=%d udp=%d", len(tcp.listeners), len(udp.listeners))
	}
	_ = publisher.Close()
}

func TestUDPReconciliationRemovesStoppedOrUnlabeledContainer(t *testing.T) {
	dialer := &fakeNamespaceUDPDialer{}
	udp, port := newTestUDPPortPublisher(dialer)
	tcp := NewTCPPortPublisher(&fakeNamespaceDialer{}, true)
	tcp.HostAddresses = func() ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil }
	source := &fakeTargetSource{targets: []PublishedTarget{udpTarget(port, "172.18.0.2", 5353)}}
	service := &PortPublicationService{Source: source, Publisher: NewMultiProtocolPortPublisher(tcp, udp)}
	if err := service.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(udp.listeners) != 1 {
		t.Fatal("UDP label target was not reconciled")
	}
	source.targets = nil
	if err := service.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(udp.listeners) != 0 {
		t.Fatal("UDP listener remained after label removal or container stop")
	}
	if err := service.Publisher.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestUDPProxyUsesContainerIPAndPortThroughNamespaceDialer(t *testing.T) {
	dialer := &fakeNamespaceUDPDialer{}
	publisher, port := newTestUDPPortPublisher(dialer)
	if err := publisher.Sync(context.Background(), []PublishedTarget{udpTarget(port, "172.18.0.5", 9000)}); err != nil {
		t.Fatal(err)
	}
	defer publisher.Close()
	sendAndReceiveUDP(t, net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port))), "namespace-target")
	got := dialer.snapshot()
	if len(got) != 1 || got[0] != "172.18.0.5:9000" {
		t.Fatalf("unexpected Docker namespace UDP target: %v", got)
	}
}
