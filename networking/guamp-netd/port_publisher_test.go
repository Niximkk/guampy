package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

func TestDockerPublishedTargetsUsesContainerInspectionForTCPAndUDP(t *testing.T) {
	client := &DockerClient{http: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		var body string
		switch request.URL.Path {
		case "/containers/json":
			body = `[{"Id":"abc123","Names":["/web"],"State":"running","Ports":[{"IP":"127.0.0.1","PrivatePort":8080,"PublicPort":18095,"Type":"tcp"},{"IP":"127.0.0.1","PrivatePort":5353,"PublicPort":15353,"Type":"udp"}]}]`
		case "/containers/abc123/json":
			body = `{"Id":"abc123","State":{"Running":true},"Config":{"Labels":{}},"NetworkSettings":{"Networks":{"bridge":{"IPAddress":"172.18.0.2"}}}}`
		default:
			return nil, fmt.Errorf("unexpected Docker API path: %s", request.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})}}
	targets, err := client.PublishedTargets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 2 || targets[0].HostIP != "127.0.0.1" || targets[0].HostPort != 15353 || targets[0].ContainerIPs[0] != "172.18.0.2" || targets[0].ContainerPort != 5353 || targets[0].Protocol != "udp" || targets[1].HostIP != "127.0.0.1" || targets[1].HostPort != 18095 || targets[1].ContainerIPs[0] != "172.18.0.2" || targets[1].ContainerPort != 8080 || targets[1].Protocol != "tcp" {
		t.Fatalf("unexpected Docker TCP target inventory: %+v", targets)
	}
}

func TestDockerPublishedTargetsPreservesExplicitAndroidPrivateHostIP(t *testing.T) {
	client := &DockerClient{http: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		var body string
		switch request.URL.Path {
		case "/containers/json":
			body = `[{"Id":"abc123","Names":["/lan-test"],"State":"running","Ports":[{"IP":"10.23.42.53","PrivatePort":8080,"PublicPort":18096,"Type":"tcp"}]}]`
		case "/containers/abc123/json":
			body = `{"Id":"abc123","State":{"Running":true},"Config":{"Labels":{}},"NetworkSettings":{"Networks":{"bridge":{"IPAddress":"172.18.0.2"}}}}`
		default:
			return nil, fmt.Errorf("unexpected Docker API path: %s", request.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})}}
	targets, err := client.PublishedTargets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 1 || targets[0].HostIP != "10.23.42.53" || targets[0].HostPort != 18096 || targets[0].ContainerIPs[0] != "172.18.0.2" {
		t.Fatalf("Docker target did not preserve the explicit LAN binding: %+v", targets)
	}
}

type fakePublishedListener struct {
	address string
	closed  bool
	mu      sync.Mutex
	stop    chan struct{}
	fail    chan error
}

func newFakePublishedListener(address string) *fakePublishedListener {
	return &fakePublishedListener{address: address, stop: make(chan struct{}), fail: make(chan error, 1)}
}

func (l *fakePublishedListener) Accept() (net.Conn, error) {
	select {
	case <-l.stop:
		return nil, net.ErrClosed
	case err := <-l.fail:
		return nil, err
	}
}
func (l *fakePublishedListener) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.closed {
		l.closed = true
		close(l.stop)
	}
	return nil
}
func (l *fakePublishedListener) Addr() net.Addr {
	addr, _ := net.ResolveTCPAddr("tcp", l.address)
	return addr
}
func (l *fakePublishedListener) failAccept(err error) { l.fail <- err }
func (l *fakePublishedListener) isClosed() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closed
}

type fakeNamespaceDialer struct {
	mu        sync.Mutex
	addresses []string
	respond   string
}

type fakeLoopbackNamespaceDialer struct {
	fakeNamespaceDialer
	protocol string
	pid      int
	ns       string
	target   string
}

func (d *fakeNamespaceDialer) DialContext(_ context.Context, address string) (net.Conn, error) {
	d.mu.Lock()
	d.addresses = append(d.addresses, address)
	response := d.respond
	d.mu.Unlock()
	client, server := net.Pipe()
	go func() {
		defer server.Close()
		if response != "" {
			_, _ = io.WriteString(server, response)
		}
		_, _ = io.Copy(io.Discard, server)
	}()
	return client, nil
}

func (d *fakeLoopbackNamespaceDialer) DialLoopbackInNamespace(_ context.Context, protocol string, pid int, ns, target string) (net.Conn, error) {
	d.protocol, d.pid, d.ns, d.target = protocol, pid, ns, target
	return d.fakeNamespaceDialer.DialContext(context.Background(), target)
}

func (d *fakeLoopbackNamespaceDialer) DialUDPContext(ctx context.Context, address string) (net.Conn, error) {
	return d.fakeNamespaceDialer.DialContext(ctx, address)
}

func TestNativeHostTCPServiceUsesLoopbackNamespaceDialer(t *testing.T) {
	dialer := &fakeLoopbackNamespaceDialer{
		fakeNamespaceDialer: fakeNamespaceDialer{respond: "GUAMP_NATIVE_HOST_OK"},
	}
	target := PublishedTarget{
		HostInterface: "tailscale0", NetworkPID: 123, NetworkNS: "net:[456]",
		HostPort: 18022, Protocol: "tcp", TargetAddress: "127.0.0.1:8022",
		TargetNetPID: 42, TargetNetNS: "net:[1]",
	}
	managed := &managedListener{
		target: target, closed: make(chan struct{}), conns: make(map[net.Conn]uint64),
		ctx: context.Background(),
	}
	client, peer := net.Pipe()
	defer peer.Close()
	go NewTCPPortPublisher(dialer, true).proxy(managed, client)
	response := make([]byte, len("GUAMP_NATIVE_HOST_OK"))
	if _, err := io.ReadFull(peer, response); err != nil {
		t.Fatal(err)
	}
	if string(response) != "GUAMP_NATIVE_HOST_OK" || dialer.protocol != "tcp" || dialer.pid != 42 || dialer.ns != "net:[1]" || dialer.target != "127.0.0.1:8022" {
		t.Fatalf("native host loopback dial was incorrect: response=%q dialer=%+v", response, dialer)
	}
}

func TestNativeHostTCPServiceBindsInTailscaleNamespace(t *testing.T) {
	dialer := &fakeLoopbackNamespaceDialer{}
	p := NewTCPPortPublisher(dialer, true)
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
	p.ListenInNamespace = func(_ context.Context, pid int, ns, address string) (net.Listener, error) {
		if pid != 123 || ns != "net:[456]" {
			t.Fatalf("unexpected Tailscale namespace listener: %d %s", pid, ns)
		}
		bind = address
		return newFakePublishedListener(address), nil
	}
	target := PublishedTarget{
		HostInterface: "tailscale0", NetworkPID: 123, NetworkNS: "net:[456]",
		HostPort: 18022, Protocol: "tcp", TargetAddress: "127.0.0.1:8022",
		TargetNetPID: 42, TargetNetNS: "net:[1]",
	}
	if err := p.Sync(context.Background(), []PublishedTarget{target}); err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if bind != "100.64.0.9:18022" || len(p.listeners) != 1 {
		t.Fatalf("native service did not bind inside Tailscale namespace: bind=%q listeners=%v", bind, p.listeners)
	}
}

func TestNativeHostTCPListenerRecoversAfterTailscaleNamespaceReplacement(t *testing.T) {
	p, _, _ := testPublisher()
	p.Dialer = &fakeLoopbackNamespaceDialer{}
	p.InterfaceAddresses = func(string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("100.64.0.9")}, nil
	}
	p.NamespaceAddresses = func(int, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("100.64.0.9")}, nil
	}
	p.ListenInNamespace = func(_ context.Context, _ int, _, _ string) (net.Listener, error) {
		return newFakePublishedListener("100.64.0.9:18022"), nil
	}
	first := PublishedTarget{
		HostInterface: "tailscale0", NetworkPID: 123, NetworkNS: "net:[456]",
		HostPort: 18022, Protocol: "tcp", TargetAddress: "127.0.0.1:8022",
		TargetNetPID: 42, TargetNetNS: "net:[1]",
	}
	if err := p.Sync(context.Background(), []PublishedTarget{first}); err != nil {
		t.Fatal(err)
	}
	old := p.listeners[listenerKeyForTarget(netip.MustParseAddr("100.64.0.9"), 18022, first)]
	second := first
	second.NetworkPID = 234
	second.NetworkNS = "net:[789]"
	if err := p.Sync(context.Background(), []PublishedTarget{second}); err != nil {
		t.Fatal(err)
	}
	oldClosed := false
	if old != nil {
		select {
		case <-old.closed:
			oldClosed = true
		default:
		}
	}
	if old == nil || !oldClosed || len(p.listeners) != 1 {
		t.Fatalf("old namespace listener survived provider replacement: listeners=%v", p.listeners)
	}
	if current := p.listeners[listenerKeyForTarget(netip.MustParseAddr("100.64.0.9"), 18022, second)]; current == nil {
		t.Fatal("replacement namespace listener was not recovered")
	}
	_ = p.Close()
}

func TestNativeHostPublicationRejectsNonLoopbackTarget(t *testing.T) {
	p, _, _ := testPublisher()
	err := p.Sync(context.Background(), []PublishedTarget{{
		HostInterface: "tailscale0", HostPort: 18022, Protocol: "tcp",
		TargetAddress: "10.23.42.53:8022", TargetNetPID: 42, TargetNetNS: "net:[1]",
	}})
	if err == nil {
		t.Fatal("non-loopback native host target was accepted")
	}
}

func testPublisher() (*TCPPortPublisher, *[]string, *[]*fakePublishedListener) {
	addresses := []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("192.168.44.7")}
	var binds []string
	var listeners []*fakePublishedListener
	p := NewTCPPortPublisher(&fakeNamespaceDialer{}, true)
	p.HostAddresses = func() ([]netip.Addr, error) { return addresses, nil }
	p.Listen = func(_ context.Context, address string) (net.Listener, error) {
		binds = append(binds, address)
		listener := newFakePublishedListener(address)
		listeners = append(listeners, listener)
		return listener, nil
	}
	return p, &binds, &listeners
}

func TestTCPPortPublisherLoopbackOnlyAndNamespaceTarget(t *testing.T) {
	port := uint16(18095)
	dialer := &fakeNamespaceDialer{respond: "GUAMP_PROXY_OK"}
	p := NewTCPPortPublisher(dialer, true)
	p.HostAddresses = func() ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("192.168.44.7")}, nil
	}
	var bind string
	p.Listen = func(_ context.Context, address string) (net.Listener, error) {
		bind = address
		return newFakePublishedListener(address), nil
	}
	if err := p.Sync(context.Background(), []PublishedTarget{{HostIP: "127.0.0.1", HostPort: port, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 8080, Protocol: "tcp"}}); err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if bind != "127.0.0.1:18095" {
		t.Fatalf("loopback publication bound unexpectedly: %s", bind)
	}
	client, peer := net.Pipe()
	defer peer.Close()
	managed := p.listeners[listenerKey(netip.MustParseAddr("127.0.0.1"), port)]
	done := make(chan struct{})
	go func() { p.proxy(managed, client); close(done) }()
	if _, err := io.WriteString(peer, "request"); err != nil {
		t.Fatal(err)
	}
	response := make([]byte, len("GUAMP_PROXY_OK"))
	if _, err := io.ReadFull(peer, response); err != nil {
		t.Fatal(err)
	}
	if string(response) != "GUAMP_PROXY_OK" {
		t.Fatalf("unexpected proxy response %q", response)
	}
	_ = peer.Close()
	<-done
	dialer.mu.Lock()
	defer dialer.mu.Unlock()
	if len(dialer.addresses) != 1 || dialer.addresses[0] != "172.18.0.2:8080" {
		t.Fatalf("forwarder did not dial the Docker-side target: %v", dialer.addresses)
	}
}

func TestTCPPortPublisherExplicitHostInterfaceAndMultiplePorts(t *testing.T) {
	p, binds, listeners := testPublisher()
	if err := p.Sync(context.Background(), []PublishedTarget{
		{HostIP: "192.168.44.7", HostPort: 18095, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 8080, Protocol: "tcp"},
		{HostIP: "127.0.0.1", HostPort: 18096, ContainerIPs: []string{"172.18.0.3"}, ContainerPort: 8081, Protocol: "tcp"},
	}); err != nil {
		t.Fatal(err)
	}
	if len(*binds) != 2 || (*binds)[0] != "192.168.44.7:18095" && (*binds)[1] != "192.168.44.7:18095" {
		t.Fatalf("explicit host-interface address was not used: %v", *binds)
	}
	if len(*listeners) != 2 {
		t.Fatalf("expected two host listeners, got %d", len(*listeners))
	}
	_ = p.Close()
}

func TestTCPInterfacePublicationFollowsAddressAndRetiresOldListener(t *testing.T) {
	p, _, _ := testPublisher()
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
	targets := []PublishedTarget{{HostInterface: "wlan0", HostPort: 19000, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 9000, Protocol: "tcp"}, {HostInterface: "lo", HostPort: 19000, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 9000, Protocol: "tcp"}}
	if err := p.Sync(context.Background(), targets); err != nil {
		t.Fatal(err)
	}
	if len(p.listeners) != 3 {
		t.Fatalf("expected wlan0 plus both loopback families, got %v", p.listeners)
	}
	current = netip.MustParseAddr("10.23.5.9")
	if err := p.Sync(context.Background(), targets); err != nil {
		t.Fatal(err)
	}
	if len(p.listeners) != 3 {
		t.Fatalf("address change left stale or duplicate listeners: %v", p.listeners)
	}
	for key := range p.listeners {
		if strings.Contains(key, "192.168.44.7") {
			t.Fatalf("old DHCP address listener remained: %v", p.listeners)
		}
	}
	if err := p.Sync(context.Background(), targets[1:]); err != nil {
		t.Fatal(err)
	}
	if len(p.listeners) != 2 {
		t.Fatalf("Wi-Fi removal did not leave only local listeners: %v", p.listeners)
	}
	_ = p.Close()
}

func TestTCPOptionalTailscaleInterfacePublishesIPv4AndIPv6(t *testing.T) {
	p, _, listeners := testPublisher()
	p.InterfaceAddresses = func(name string) ([]netip.Addr, error) {
		if name != "tailscale0" {
			return nil, fmt.Errorf("unexpected interface %q", name)
		}
		return []netip.Addr{
			netip.MustParseAddr("100.64.0.9"),
			netip.MustParseAddr("fd7a:115c:a1e0::9"),
		}, nil
	}
	target := PublishedTarget{HostInterface: "tailscale0", HostPort: 19002, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 9000, Protocol: "tcp"}
	if err := p.Sync(context.Background(), []PublishedTarget{target}); err != nil {
		t.Fatal(err)
	}
	if len(*listeners) != 2 {
		t.Fatalf("expected Tailscale IPv4 and IPv6 listeners, got %v", *listeners)
	}
	_ = p.Close()
}

func TestTCPOptionalTailscaleInterfaceCanBeAbsent(t *testing.T) {
	p, _, listeners := testPublisher()
	p.InterfaceAddresses = func(name string) ([]netip.Addr, error) {
		if name != "tailscale0" {
			return nil, fmt.Errorf("unexpected interface %q", name)
		}
		return nil, nil
	}
	target := PublishedTarget{HostInterface: "tailscale0", HostPort: 19003, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 9000, Protocol: "tcp"}
	if err := p.Sync(context.Background(), []PublishedTarget{target}); err != nil {
		t.Fatal(err)
	}
	if len(*listeners) != 0 {
		t.Fatalf("absent Tailscale interface created listeners: %v", *listeners)
	}
	_ = p.Close()
}

func TestTCPTailscalePublicationUsesProviderNamespace(t *testing.T) {
	p, _, _ := testPublisher()
	called := false
	p.NamespaceAddresses = func(pid int, ns, name string) ([]netip.Addr, error) {
		if pid != 123 || ns != "net:[456]" || name != "tailscale0" {
			t.Fatalf("unexpected namespace address request: %d %s %s", pid, ns, name)
		}
		return []netip.Addr{netip.MustParseAddr("100.64.0.9")}, nil
	}
	p.ListenInNamespace = func(_ context.Context, pid int, ns, address string) (net.Listener, error) {
		called = true
		if pid != 123 || ns != "net:[456]" || address != "100.64.0.9:19006" {
			t.Fatalf("unexpected namespaced TCP bind: %d %s %s", pid, ns, address)
		}
		return newFakePublishedListener(address), nil
	}
	target := PublishedTarget{HostInterface: "tailscale0", NetworkPID: 123, NetworkNS: "net:[456]", HostPort: 19006, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 9000, Protocol: "tcp"}
	if err := p.Sync(context.Background(), []PublishedTarget{target}); err != nil {
		t.Fatal(err)
	}
	if !called || len(p.listeners) != 1 {
		t.Fatalf("provider namespace listener was not installed: %v", p.listeners)
	}
	_ = p.Close()
}

func TestTCPAutomaticTailscalePortConflictIsSkipped(t *testing.T) {
	p, _, listeners := testPublisher()
	p.InterfaceAddresses = func(string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("100.64.0.9")}, nil
	}
	p.Listen = func(context.Context, string) (net.Listener, error) {
		return nil, syscall.EADDRINUSE
	}
	target := PublishedTarget{HostInterface: "tailscale0", AutoTailscale: true, HostPort: 19008, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 9000, Protocol: "tcp"}
	if err := p.Sync(context.Background(), []PublishedTarget{target}); err != nil {
		t.Fatalf("automatic Tailscale port collision disrupted the TCP publisher: %v", err)
	}
	if len(p.listeners) != 0 || len(*listeners) != 0 {
		t.Fatalf("conflicted automatic Tailscale listener was retained: %v", p.listeners)
	}
	_ = p.Close()
}

func TestTCPTailscaleContainerReplacementClosesOldNamespaceListenerOnRebindFailure(t *testing.T) {
	p, _, _ := testPublisher()
	p.NamespaceAddresses = func(int, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("100.64.0.9")}, nil
	}
	var old *fakePublishedListener
	p.ListenInNamespace = func(_ context.Context, _ int, ns, address string) (net.Listener, error) {
		if ns == "net:[1]" {
			old = newFakePublishedListener(address)
			return old, nil
		}
		return nil, fmt.Errorf("injected replacement bind failure")
	}
	target := PublishedTarget{HostInterface: "tailscale0", NetworkPID: 123, NetworkNS: "net:[1]", HostPort: 19010, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 9000, Protocol: "tcp"}
	if err := p.Sync(context.Background(), []PublishedTarget{target}); err != nil {
		t.Fatal(err)
	}
	target.NetworkPID, target.NetworkNS = 456, "net:[2]"
	if err := p.Sync(context.Background(), []PublishedTarget{target}); err == nil {
		t.Fatal("expected replacement namespace bind failure")
	}
	if old == nil || !old.isClosed() || len(p.listeners) != 0 {
		t.Fatalf("old Tailscale namespace listener was left orphaned: old=%v listeners=%v", old, p.listeners)
	}
	_ = p.Close()
}

func TestTailscalePublicationAcceptsOnlyTailscaleAddressRanges(t *testing.T) {
	for _, address := range []string{
		"100.64.0.9",
		"fd7a:115c:a1e0::9",
	} {
		if !isPublicationInterfaceAddress("tailscale0", netip.MustParseAddr(address)) {
			t.Errorf("rejected Tailscale address %s", address)
		}
	}
	for _, address := range []string{
		"10.23.42.53",
		"198.51.100.4",
		"fd00::1",
		"fe80::1",
	} {
		if isPublicationInterfaceAddress("tailscale0", netip.MustParseAddr(address)) {
			t.Errorf("accepted non-Tailscale address %s", address)
		}
	}
}

func TestTCPPortPublisherRealIPv4AndIPv6LoopbackSockets(t *testing.T) {
	reservation, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := uint16(reservation.Addr().(*net.TCPAddr).Port)
	_ = reservation.Close()
	p := NewTCPPortPublisher(&fakeNamespaceDialer{respond: "GUAMP_LOOPBACK_OK"}, true)
	p.InterfaceAddresses = func(name string) ([]netip.Addr, error) {
		if name != "lo" {
			return nil, fmt.Errorf("unexpected interface %s", name)
		}
		return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("::1")}, nil
	}
	target := PublishedTarget{HostInterface: "lo", HostPort: port, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 9000, Protocol: "tcp"}
	if err := p.Sync(context.Background(), []PublishedTarget{target}); err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, address := range []string{net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port))), net.JoinHostPort("::1", strconv.Itoa(int(port)))} {
		conn, err := net.DialTimeout("tcp", address, time.Second)
		if err != nil {
			t.Fatalf("connect %s: %v", address, err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(time.Second))
		response := make([]byte, len("GUAMP_LOOPBACK_OK"))
		_, readErr := io.ReadFull(conn, response)
		_ = conn.Close()
		if readErr != nil || string(response) != "GUAMP_LOOPBACK_OK" {
			t.Fatalf("loopback proxy %s failed: response=%q err=%v", address, response, readErr)
		}
	}
}

func TestLegacyPublicationPreservesLoopbackAndFollowsDHCP(t *testing.T) {
	p, _, _ := testPublisher()
	p.PreserveLoopback = true
	addresses := []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("10.55.8.4")}
	p.HostAddresses = func() ([]netip.Addr, error) { return addresses, nil }
	target := PublishedTarget{HostIP: "10.23.42.53", HostPort: 19001, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 9000, Protocol: "tcp"}
	if err := p.Sync(context.Background(), []PublishedTarget{target}); err != nil {
		t.Fatal(err)
	}
	if len(p.listeners) != 3 {
		t.Fatalf("legacy label did not bind wlan and loopback families: %v", p.listeners)
	}
	addresses = []netip.Addr{netip.MustParseAddr("127.0.0.1")}
	if err := p.Sync(context.Background(), []PublishedTarget{target}); err != nil {
		t.Fatal(err)
	}
	if len(p.listeners) != 2 {
		t.Fatalf("Wi-Fi loss left non-loopback listener or removed localhost: %v", p.listeners)
	}
	for key := range p.listeners {
		if strings.Contains(key, "10.55.8.4") {
			t.Fatalf("old WLAN listener remained after disconnect: %v", p.listeners)
		}
	}
	_ = p.Close()
}

func TestTCPPortPublisherBindsExactAndroidPrivateAddress(t *testing.T) {
	p, binds, listeners := testPublisher()
	p.HostAddresses = func() ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("10.23.42.53")}, nil
	}
	target := PublishedTarget{HostIP: "10.23.42.53", HostPort: 18096, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 8080, Protocol: "tcp"}
	if err := p.Sync(context.Background(), []PublishedTarget{target}); err != nil {
		t.Fatal(err)
	}
	if len(*binds) != 1 || (*binds)[0] != "10.23.42.53:18096" {
		t.Fatalf("publisher did not bind only the requested Android address: %v", *binds)
	}
	if len(*listeners) != 1 {
		t.Fatalf("expected one exact-address listener, got %d", len(*listeners))
	}
	_ = p.Close()
}

func TestTCPPortPublisherRejectsExplicitLANAddressWhenDisabledOrUnassigned(t *testing.T) {
	target := PublishedTarget{HostIP: "10.23.42.53", HostPort: 18096, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 8080, Protocol: "tcp"}

	p, binds, _ := testPublisher()
	p.AllowLAN = false
	if err := p.Sync(context.Background(), []PublishedTarget{target}); err == nil {
		t.Fatal("publisher accepted an explicit LAN binding while allow_lan_publication is false")
	}
	if len(*binds) != 0 {
		t.Fatalf("publisher created a listener for a rejected LAN binding: %v", *binds)
	}

	p, binds, _ = testPublisher()
	p.HostAddresses = func() ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("10.23.42.54")}, nil
	}
	if err := p.Sync(context.Background(), []PublishedTarget{target}); err != nil {
		t.Fatalf("publisher should follow DHCP to the current private wlan address: %v", err)
	}
	if len(*binds) != 1 || (*binds)[0] != "10.23.42.54:18096" {
		t.Fatalf("publisher did not replace the stale DHCP address: %v", *binds)
	}
}

func TestTCPPortPublisherRejectsDuplicateAndWildcardDoesNotExposeLoopback(t *testing.T) {
	p, binds, _ := testPublisher()
	err := p.Sync(context.Background(), []PublishedTarget{
		{HostIP: "127.0.0.1", HostPort: 18095, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 8080, Protocol: "tcp"},
		{HostIP: "127.0.0.1", HostPort: 18095, ContainerIPs: []string{"172.18.0.3"}, ContainerPort: 8080, Protocol: "tcp"},
	})
	if err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("expected duplicate allocation failure, got %v", err)
	}
	p.HostAddresses = func() ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil }
	if err := p.Sync(context.Background(), []PublishedTarget{{HostIP: "0.0.0.0", HostPort: 18095, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 8080, Protocol: "tcp"}}); err != nil {
		t.Fatal(err)
	}
	if len(*binds) != 1 || (*binds)[0] != "127.0.0.1:18095" {
		t.Fatalf("loopback was exposed using a wildcard listener: %v", *binds)
	}
	_ = p.Close()
}

func TestTCPPortPublisherRestartRemovalAndPartialFailure(t *testing.T) {
	p, _, created := testPublisher()
	ctx := context.Background()
	first := PublishedTarget{HostIP: "127.0.0.1", HostPort: 18095, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 8080, Protocol: "tcp"}
	if err := p.Sync(ctx, []PublishedTarget{first}); err != nil {
		t.Fatal(err)
	}
	original := p.listeners[listenerKey(netip.MustParseAddr("127.0.0.1"), 18095)]
	restarted := first
	restarted.ContainerIPs = []string{"172.18.0.9"}
	if err := p.Sync(ctx, []PublishedTarget{restarted}); err != nil {
		t.Fatal(err)
	}
	updatedTarget, _ := original.getTarget()
	if len(*created) != 1 || updatedTarget.ContainerIPs[0] != "172.18.0.9" {
		t.Fatal("container restart did not update the existing host listener")
	}
	if err := p.Sync(ctx, nil); err != nil {
		t.Fatal(err)
	}
	(*created)[0].mu.Lock()
	closed := (*created)[0].closed
	(*created)[0].mu.Unlock()
	if !closed || len(p.listeners) != 0 {
		t.Fatal("container removal left a host listener behind")
	}

	partial, _, partialListeners := testPublisher()
	calls := 0
	partial.Listen = func(_ context.Context, address string) (net.Listener, error) {
		calls++
		if calls == 2 {
			return nil, fmt.Errorf("injected bind failure")
		}
		listener := newFakePublishedListener(address)
		*partialListeners = append(*partialListeners, listener)
		return listener, nil
	}
	err := partial.Sync(ctx, []PublishedTarget{
		{HostIP: "127.0.0.1", HostPort: 18095, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 8080, Protocol: "tcp"},
		{HostIP: "192.168.44.7", HostPort: 18096, ContainerIPs: []string{"172.18.0.3"}, ContainerPort: 8081, Protocol: "tcp"},
	})
	if err == nil || len(partial.listeners) != 0 || len(*partialListeners) != 1 || !(*partialListeners)[0].closed {
		t.Fatalf("partial initialization was not rolled back: err=%v active=%d", err, len(partial.listeners))
	}
}

func TestTCPPortPublisherTargetGenerationClosesStaleSessions(t *testing.T) {
	p, _, _ := testPublisher()
	first := listenerTestTarget()
	if err := p.Sync(context.Background(), []PublishedTarget{first}); err != nil {
		t.Fatal(err)
	}
	managed := p.listeners[listenerKey(netip.MustParseAddr("127.0.0.1"), first.HostPort)]
	_, oldGeneration := managed.getTarget()
	client, peer := net.Pipe()
	defer peer.Close()
	if !managed.addConnForGeneration(client, oldGeneration) {
		t.Fatal("could not register test connection")
	}
	changed := first
	changed.ContainerIPs = []string{"172.18.0.7"}
	if err := p.Sync(context.Background(), []PublishedTarget{changed}); err != nil {
		t.Fatal(err)
	}
	_, newGeneration := managed.getTarget()
	if newGeneration <= oldGeneration {
		t.Fatal("target update did not advance listener generation")
	}
	if _, err := peer.Read(make([]byte, 1)); err == nil {
		t.Fatal("target update left an old client session open")
	}
	staleUpstream, stalePeer := net.Pipe()
	defer stalePeer.Close()
	if managed.addConnForGeneration(staleUpstream, oldGeneration) {
		_ = staleUpstream.Close()
		t.Fatal("stale dial registered after target generation changed")
	}
	_ = staleUpstream.Close()
	_ = p.Close()
}

func listenerTestTarget() PublishedTarget {
	return PublishedTarget{HostIP: "127.0.0.1", HostPort: 18095, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 8080, Protocol: "tcp"}
}

func waitPublisherListenerCount(t *testing.T, publisher *TCPPortPublisher, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		publisher.mu.Lock()
		count := len(publisher.listeners)
		publisher.mu.Unlock()
		if count == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	publisher.mu.Lock()
	got := len(publisher.listeners)
	publisher.mu.Unlock()
	t.Fatalf("listener map has %d entries, want %d", got, want)
}

func TestTCPPortPublisherUnexpectedAcceptFailureRecovers(t *testing.T) {
	p, _, listeners := testPublisher()
	if err := p.Sync(context.Background(), []PublishedTarget{listenerTestTarget()}); err != nil {
		t.Fatal(err)
	}
	old := (*listeners)[0]
	old.failAccept(fmt.Errorf("injected Accept failure"))
	waitPublisherListenerCount(t, p, 0)
	if !old.isClosed() {
		t.Fatal("failed listener was not closed")
	}
	if err := p.Sync(context.Background(), []PublishedTarget{listenerTestTarget()}); err != nil {
		t.Fatal(err)
	}
	if len(*listeners) != 2 || p.listeners[listenerKey(netip.MustParseAddr("127.0.0.1"), 18095)] == nil || p.listeners[listenerKey(netip.MustParseAddr("127.0.0.1"), 18095)].listener == old {
		t.Fatal("reconciliation did not create a replacement listener")
	}
	_ = p.Close()
}

func TestTCPPortPublisherConcurrentReconciliationDoesNotDuplicate(t *testing.T) {
	p, _, listeners := testPublisher()
	if err := p.Sync(context.Background(), []PublishedTarget{listenerTestTarget()}); err != nil {
		t.Fatal(err)
	}
	(*listeners)[0].failAccept(fmt.Errorf("injected Accept failure"))
	waitPublisherListenerCount(t, p, 0)
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := p.Sync(context.Background(), []PublishedTarget{listenerTestTarget()}); err != nil {
				t.Errorf("concurrent Sync failed: %v", err)
			}
		}()
	}
	wg.Wait()
	if len(*listeners) != 2 || len(p.listeners) != 1 {
		t.Fatalf("concurrent reconciliation created duplicate listeners: created=%d active=%d", len(*listeners), len(p.listeners))
	}
	_ = p.Close()
}

func TestTCPPortPublisherShutdownDuringRecoveryClosesReplacement(t *testing.T) {
	p, _, listeners := testPublisher()
	target := listenerTestTarget()
	if err := p.Sync(context.Background(), []PublishedTarget{target}); err != nil {
		t.Fatal(err)
	}
	(*listeners)[0].failAccept(fmt.Errorf("injected Accept failure"))
	waitPublisherListenerCount(t, p, 0)
	started, release := make(chan struct{}), make(chan struct{})
	p.Listen = func(_ context.Context, address string) (net.Listener, error) {
		listener := newFakePublishedListener(address)
		*listeners = append(*listeners, listener)
		close(started)
		<-release
		return listener, nil
	}
	recovered := make(chan error, 1)
	go func() { recovered <- p.Sync(context.Background(), []PublishedTarget{target}) }()
	<-started
	closed := make(chan error, 1)
	go func() { closed <- p.Close() }()
	close(release)
	if err := <-recovered; err != nil {
		t.Fatal(err)
	}
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	if len(p.listeners) != 0 || len(*listeners) != 2 || !(*listeners)[1].isClosed() {
		t.Fatal("shutdown left a replacement listener active")
	}
}

func TestTCPPortPublisherRemovalDuringRecoveryDoesNotResurrectListener(t *testing.T) {
	p, _, listeners := testPublisher()
	target := listenerTestTarget()
	if err := p.Sync(context.Background(), []PublishedTarget{target}); err != nil {
		t.Fatal(err)
	}
	(*listeners)[0].failAccept(fmt.Errorf("injected Accept failure"))
	waitPublisherListenerCount(t, p, 0)
	started, release := make(chan struct{}), make(chan struct{})
	p.Listen = func(_ context.Context, address string) (net.Listener, error) {
		listener := newFakePublishedListener(address)
		*listeners = append(*listeners, listener)
		close(started)
		<-release
		return listener, nil
	}
	recovering := make(chan error, 1)
	go func() { recovering <- p.Sync(context.Background(), []PublishedTarget{target}) }()
	<-started
	removed := make(chan error, 1)
	go func() { removed <- p.Sync(context.Background(), nil) }()
	close(release)
	if err := <-recovering; err != nil {
		t.Fatal(err)
	}
	if err := <-removed; err != nil {
		t.Fatal(err)
	}
	if len(p.listeners) != 0 || len(*listeners) != 2 || !(*listeners)[1].isClosed() {
		t.Fatal("container removal during recovery left a listener active")
	}
}

func TestTCPPortPublisherHealthyListenerIsNotDuplicated(t *testing.T) {
	p, _, listeners := testPublisher()
	target := listenerTestTarget()
	for range 4 {
		if err := p.Sync(context.Background(), []PublishedTarget{target}); err != nil {
			t.Fatal(err)
		}
	}
	if len(*listeners) != 1 || len(p.listeners) != 1 {
		t.Fatalf("healthy listener was duplicated: created=%d active=%d", len(*listeners), len(p.listeners))
	}
	_ = p.Close()
}

func TestTCPPortPublisherShutdownPreventsLateRecovery(t *testing.T) {
	p, _, listeners := testPublisher()
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.Sync(context.Background(), []PublishedTarget{listenerTestTarget()}); err == nil {
		t.Fatal("publisher recreated a listener after shutdown")
	}
	if len(*listeners) != 0 || len(p.listeners) != 0 {
		t.Fatal("late reconciliation created a listener after shutdown")
	}
}

type fakeTargetSource struct{ targets []PublishedTarget }

func (s *fakeTargetSource) PublishedTargets(context.Context) ([]PublishedTarget, error) {
	return s.targets, nil
}

func TestPortPublicationServiceDaemonRestartRecovery(t *testing.T) {
	p, _, listeners := testPublisher()
	source := &fakeTargetSource{targets: []PublishedTarget{{HostIP: "127.0.0.1", HostPort: 18095, ContainerIPs: []string{"172.18.0.2"}, ContainerPort: 8080, Protocol: "tcp"}}}
	service := &PortPublicationService{Source: source, Publisher: p}
	if err := service.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	source.targets[0].ContainerIPs = []string{"172.18.0.12"}
	if err := service.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	updatedTarget, _ := p.listeners[listenerKey(netip.MustParseAddr("127.0.0.1"), 18095)].getTarget()
	if len(*listeners) != 1 || updatedTarget.ContainerIPs[0] != "172.18.0.12" {
		t.Fatal("daemon restart reconciliation did not recover the container target")
	}
	_ = p.Close()
}
