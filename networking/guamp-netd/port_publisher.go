package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type NamespaceTCPDialer interface {
	DialContext(context.Context, string) (net.Conn, error)
}

// LoopbackNamespaceDialer connects only to an explicit loopback address inside
// a pinned network namespace. It is used for opt-in native Android services.
type LoopbackNamespaceDialer interface {
	DialLoopbackInNamespace(context.Context, string, int, string, string) (net.Conn, error)
}

type PublishedTarget struct {
	HostIP        string
	HostInterface string
	NetworkPID    int
	NetworkNS     string
	AutoTailscale bool
	HostPort      uint16
	ContainerIPs  []string
	ContainerPort uint16
	Protocol      string
	TargetAddress string
	TargetNetPID  int
	TargetNetNS   string
}

type managedListener struct {
	key        string
	listener   net.Listener
	mu         sync.RWMutex
	target     PublishedTarget
	generation uint64
	closed     chan struct{}
	closeOnce  sync.Once
	closeErr   error
	connMu     sync.Mutex
	conns      map[net.Conn]uint64
	ctx        context.Context
	cancel     context.CancelFunc
}

type TCPPortPublisher struct {
	Dialer             NamespaceTCPDialer
	Listen             func(context.Context, string) (net.Listener, error)
	HostAddresses      func() ([]netip.Addr, error)
	InterfaceAddresses func(string) ([]netip.Addr, error)
	NamespaceAddresses func(int, string, string) ([]netip.Addr, error)
	ListenInNamespace  func(context.Context, int, string, string) (net.Listener, error)
	AllowLAN           bool
	PreserveLoopback   bool
	mu                 sync.Mutex
	listeners          map[string]*managedListener
	closed             bool
}

func NewTCPPortPublisher(dialer NamespaceTCPDialer, allowLAN bool) *TCPPortPublisher {
	return &TCPPortPublisher{
		Dialer:   dialer,
		AllowLAN: allowLAN,
		Listen: func(ctx context.Context, address string) (net.Listener, error) {
			network := "tcp4"
			if strings.HasPrefix(address, "[") {
				network = "tcp6"
			}
			return (&net.ListenConfig{}).Listen(ctx, network, address)
		},
		HostAddresses:      localIPv4Addresses,
		InterfaceAddresses: localInterfaceAddresses,
		NamespaceAddresses: interfaceAddressesInNamespace,
		ListenInNamespace:  listenTCPInNamespace,
		listeners:          make(map[string]*managedListener),
	}
}

func localIPv4Addresses() ([]netip.Addr, error) {
	seen := make(map[netip.Addr]bool)
	var result []netip.Addr
	for _, name := range []string{"lo", "wlan0"} {
		addresses, err := localInterfaceAddresses(name)
		if err != nil {
			return nil, err
		}
		for _, addr := range addresses {
			if addr.Is4() && !seen[addr] {
				seen[addr] = true
				result = append(result, addr)
			}
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Less(result[j]) })
	return result, nil
}

func localInterfaceAddresses(name string) ([]netip.Addr, error) {
	if !isSupportedPublicationInterface(name) {
		return nil, fmt.Errorf("publication interface %q is not permitted", name)
	}
	iface, err := net.InterfaceByName(name)
	if err != nil {
		if (name == "wlan0" || name == "tailscale0") && strings.Contains(err.Error(), "no such network interface") {
			return nil, nil
		}
		return nil, err
	}
	items, err := iface.Addrs()
	if err != nil {
		return nil, err
	}
	seen := make(map[netip.Addr]bool)
	var result []netip.Addr
	for _, item := range items {
		var addr netip.Addr
		switch value := item.(type) {
		case *net.IPNet:
			var ok bool
			addr, ok = netip.AddrFromSlice(value.IP)
			if !ok {
				continue
			}
		case *net.IPAddr:
			var ok bool
			addr, ok = netip.AddrFromSlice(value.IP)
			if !ok {
				continue
			}
		default:
			prefix, parseErr := netip.ParsePrefix(item.String())
			if parseErr != nil {
				continue
			}
			addr = prefix.Addr()
		}
		addr = addr.Unmap()
		if !isPublicationInterfaceAddress(name, addr) {
			continue
		}
		if !seen[addr] {
			seen[addr] = true
			result = append(result, addr)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Less(result[j]) })
	return result, nil
}

var (
	tailscaleIPv4Prefix = netip.MustParsePrefix("100.64.0.0/10")
	tailscaleIPv6Prefix = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

func isPublicationInterfaceAddress(name string, addr netip.Addr) bool {
	switch name {
	case "lo":
		return addr.IsLoopback()
	case "wlan0":
		return addr.Is4() && addr.IsPrivate()
	case "tailscale0":
		return tailscaleIPv4Prefix.Contains(addr) || tailscaleIPv6Prefix.Contains(addr)
	default:
		return false
	}
}

func (p *TCPPortPublisher) bindAddresses(hostIP string) ([]netip.Addr, error) {
	return resolveLegacyHostAddresses(hostIP, p.AllowLAN, p.PreserveLoopback, p.HostAddresses)
}

func resolveLegacyHostAddresses(hostIP string, allowLAN, preserveLoopback bool, hostAddresses func() ([]netip.Addr, error)) ([]netip.Addr, error) {
	binds, err := bindPublishedHostAddresses(hostIP, allowLAN, hostAddresses)
	if err != nil {
		requested, parseErr := netip.ParseAddr(hostIP)
		if parseErr == nil && requested.Is4() && requested.IsPrivate() && allowLAN && hostAddresses != nil {
			local, inspectErr := hostAddresses()
			if inspectErr != nil {
				return nil, inspectErr
			}
			for _, addr := range local {
				if addr.Is4() && addr.IsPrivate() && !addr.IsLoopback() {
					binds = append(binds, addr)
				}
			}
			if len(binds) == 0 && !preserveLoopback {
				return nil, err
			}
		} else {
			return nil, err
		}
	}
	if preserveLoopback {
		binds = appendUniqueAddrs(binds, netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("::1"))
	}
	return binds, nil
}

func bindPublishedHostAddresses(hostIP string, allowLAN bool, hostAddresses func() ([]netip.Addr, error)) ([]netip.Addr, error) {
	requested, err := netip.ParseAddr(hostIP)
	if err != nil || !requested.Is4() {
		return nil, fmt.Errorf("invalid IPv4 published host address %q", hostIP)
	}
	if hostAddresses == nil {
		return nil, fmt.Errorf("host address inspector unavailable")
	}
	local, err := hostAddresses()
	if err != nil {
		return nil, fmt.Errorf("inspect host addresses: %w", err)
	}
	if requested.IsUnspecified() {
		result := make([]netip.Addr, 0, len(local))
		for _, addr := range local {
			if addr.IsLoopback() || allowLAN && addr.Is4() && addr.IsPrivate() {
				result = append(result, addr)
			}
		}
		if len(result) == 0 {
			return nil, fmt.Errorf("wildcard publication has no permitted host addresses")
		}
		return result, nil
	}
	if requested.IsLoopback() {
		return []netip.Addr{requested}, nil
	}
	if !requested.IsLoopback() && (!requested.IsPrivate() || !allowLAN) {
		return nil, fmt.Errorf("non-loopback publication is not allowed for %s", requested)
	}
	for _, addr := range local {
		if addr.Unmap() == requested {
			return []netip.Addr{requested}, nil
		}
	}
	return nil, fmt.Errorf("published host address %s is not assigned in the Android namespace", requested)
}

func appendUniqueAddrs(existing []netip.Addr, add ...netip.Addr) []netip.Addr {
	seen := make(map[netip.Addr]bool, len(existing)+len(add))
	for _, addr := range existing {
		seen[addr] = true
	}
	for _, addr := range add {
		if !seen[addr] {
			seen[addr] = true
			existing = append(existing, addr)
		}
	}
	return existing
}

func (p *TCPPortPublisher) targetAddresses(target PublishedTarget) ([]netip.Addr, error) {
	if target.HostInterface == "" {
		return p.bindAddresses(target.HostIP)
	}
	if p.InterfaceAddresses == nil {
		return nil, fmt.Errorf("interface address inspector unavailable")
	}
	if !isSupportedPublicationInterface(target.HostInterface) {
		return nil, fmt.Errorf("publication interface %q is not permitted", target.HostInterface)
	}
	if target.HostInterface == "tailscale0" && target.NetworkPID > 0 && target.NetworkNS != "" {
		if p.NamespaceAddresses == nil {
			return nil, fmt.Errorf("network namespace address inspector unavailable")
		}
		return p.NamespaceAddresses(target.NetworkPID, target.NetworkNS, target.HostInterface)
	}
	return p.InterfaceAddresses(target.HostInterface)
}

func listenerKey(host netip.Addr, port uint16) string {
	return net.JoinHostPort(host.String(), strconv.Itoa(int(port))) + "/tcp"
}

func listenerKeyForTarget(host netip.Addr, port uint16, target PublishedTarget) string {
	key := listenerKey(host, port)
	if target.HostInterface == "tailscale0" && target.NetworkNS != "" {
		return key + "@" + target.NetworkNS
	}
	return key
}

func (p *TCPPortPublisher) Sync(ctx context.Context, desired []PublishedTarget) error {
	if p == nil || p.Dialer == nil || p.Listen == nil {
		return fmt.Errorf("TCP port publisher is unavailable")
	}
	prepared := make(map[string]struct {
		host   netip.Addr
		target PublishedTarget
	})
	for _, target := range desired {
		if strings.ToLower(target.Protocol) != "tcp" {
			return fmt.Errorf("published %s forwarding is not supported", target.Protocol)
		}
		if target.HostPort == 0 || (target.HostIP == "" && target.HostInterface == "") {
			return fmt.Errorf("incomplete TCP published port binding")
		}
		if target.TargetAddress != "" {
			if target.HostInterface != "tailscale0" || target.TargetNetPID <= 1 || target.TargetNetNS == "" || len(target.ContainerIPs) != 0 {
				return fmt.Errorf("invalid native host TCP target")
			}
			if _, ok := p.Dialer.(LoopbackNamespaceDialer); !ok {
				return fmt.Errorf("native host TCP namespace dialer is unavailable")
			}
			if err := validateLoopbackTargetAddress(target.TargetAddress); err != nil {
				return err
			}
		} else {
			if target.ContainerPort == 0 || len(target.ContainerIPs) == 0 {
				return fmt.Errorf("incomplete TCP container target")
			}
			for _, raw := range target.ContainerIPs {
				addr, err := netip.ParseAddr(raw)
				if err != nil || !addr.Is4() || addr.IsUnspecified() || addr.IsMulticast() || !addr.IsPrivate() {
					return fmt.Errorf("invalid container IPv4 address %q", raw)
				}
			}
		}
		binds, err := p.targetAddresses(target)
		if err != nil {
			return err
		}
		for _, host := range binds {
			key := listenerKeyForTarget(host, target.HostPort, target)
			if _, exists := prepared[key]; exists {
				return fmt.Errorf("duplicate published TCP port allocation at %s", key)
			}
			target.HostIP = host.String()
			prepared[key] = struct {
				host   netip.Addr
				target PublishedTarget
			}{host, target}
		}
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return fmt.Errorf("TCP port publisher is closed")
	}
	for key, current := range p.listeners {
		if current.target.HostInterface != "tailscale0" || current.target.NetworkNS == "" {
			continue
		}
		if _, keep := prepared[key]; keep {
			continue
		}
		_ = current.close()
		delete(p.listeners, key)
	}
	created := make(map[string]*managedListener)
	for key, item := range prepared {
		if _, exists := p.listeners[key]; exists {
			continue
		}
		address := net.JoinHostPort(item.host.String(), strconv.Itoa(int(item.target.HostPort)))
		var listener net.Listener
		var err error
		if item.target.HostInterface == "tailscale0" && item.target.NetworkPID > 0 && item.target.NetworkNS != "" {
			if p.ListenInNamespace == nil {
				err = fmt.Errorf("network namespace listener unavailable")
			} else {
				listener, err = p.ListenInNamespace(ctx, item.target.NetworkPID, item.target.NetworkNS, address)
			}
		} else {
			listener, err = p.Listen(ctx, address)
		}
		if err != nil {
			if item.target.HostInterface == "tailscale0" && errors.Is(err, syscall.EADDRINUSE) {
				fmt.Printf("DOCKER_HOST_PORT_TAILSCALE_PORT_CONFLICT address=%s automatic=%t error=%v\n", key, item.target.AutoTailscale, err)
				delete(prepared, key)
				continue
			}
			var rollbackErr error
			for _, current := range created {
				rollbackErr = errors.Join(rollbackErr, current.close())
			}
			return errors.Join(fmt.Errorf("bind published TCP port %s: %w", key, err), rollbackErr)
		}
		managed := &managedListener{key: key, listener: listener, target: item.target, closed: make(chan struct{}), conns: make(map[net.Conn]uint64)}
		created[key] = managed
	}
	for key, item := range prepared {
		if current, exists := p.listeners[key]; exists {
			current.setTarget(item.target)
			continue
		}
		current := created[key]
		current.ctx, current.cancel = context.WithCancel(context.Background())
		p.listeners[key] = current
		go p.serve(current)
	}
	var closeErr error
	for key, current := range p.listeners {
		if _, keep := prepared[key]; !keep {
			if err := current.close(); err != nil {
				closeErr = errors.Join(closeErr, fmt.Errorf("close published TCP listener %s: %w", key, err))
			}
			delete(p.listeners, key)
		}
	}
	return closeErr
}

func (m *managedListener) setTarget(target PublishedTarget) {
	m.mu.Lock()
	if samePublishedTarget(m.target, target) {
		m.mu.Unlock()
		return
	}
	m.target = target
	m.generation++
	generation := m.generation
	m.mu.Unlock()
	m.closeConnectionsBefore(generation)
}

func samePublishedTarget(a, b PublishedTarget) bool {
	if a.HostIP != b.HostIP || a.HostInterface != b.HostInterface || a.NetworkPID != b.NetworkPID || a.NetworkNS != b.NetworkNS || a.AutoTailscale != b.AutoTailscale || a.HostPort != b.HostPort || a.ContainerPort != b.ContainerPort || a.Protocol != b.Protocol || a.TargetAddress != b.TargetAddress || a.TargetNetPID != b.TargetNetPID || a.TargetNetNS != b.TargetNetNS || len(a.ContainerIPs) != len(b.ContainerIPs) {
		return false
	}
	for i := range a.ContainerIPs {
		if a.ContainerIPs[i] != b.ContainerIPs[i] {
			return false
		}
	}
	return true
}

func validateLoopbackTargetAddress(address string) error {
	target, err := netip.ParseAddrPort(address)
	if err != nil || !target.Addr().IsLoopback() || target.Port() == 0 {
		return fmt.Errorf("native host target must be an explicit loopback IP and nonzero port")
	}
	return nil
}

func publishedTargetDescription(target PublishedTarget) string {
	if target.TargetAddress != "" {
		return target.TargetAddress
	}
	return fmt.Sprintf("%v:%d", target.ContainerIPs, target.ContainerPort)
}

func (m *managedListener) getTarget() (PublishedTarget, uint64) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.target, m.generation
}

func (m *managedListener) close() error {
	m.closeOnce.Do(func() {
		close(m.closed)
		if m.cancel != nil {
			m.cancel()
		}
		m.closeErr = m.listener.Close()
		m.closeConnectionsBefore(^uint64(0))
	})
	if errors.Is(m.closeErr, net.ErrClosed) {
		return nil
	}
	return m.closeErr
}

func (m *managedListener) addConn(conn net.Conn) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	m.connMu.Lock()
	defer m.connMu.Unlock()
	select {
	case <-m.closed:
		return false
	default:
	}
	m.conns[conn] = m.generation
	return true
}

func (m *managedListener) addConnForGeneration(conn net.Conn, generation uint64) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.generation != generation {
		return false
	}
	m.connMu.Lock()
	defer m.connMu.Unlock()
	select {
	case <-m.closed:
		return false
	default:
	}
	m.conns[conn] = generation
	return true
}

func (m *managedListener) closeConnectionsBefore(generation uint64) {
	m.connMu.Lock()
	defer m.connMu.Unlock()
	for conn, connGeneration := range m.conns {
		if connGeneration < generation {
			_ = conn.Close()
			delete(m.conns, conn)
		}
	}
}

func (m *managedListener) removeConn(conn net.Conn) {
	m.connMu.Lock()
	delete(m.conns, conn)
	m.connMu.Unlock()
}

func (p *TCPPortPublisher) serve(managed *managedListener) {
	for {
		client, err := managed.listener.Accept()
		if err != nil {
			if managed.ctx.Err() == nil {
				p.listenerExited(managed, err)
			}
			return
		}
		if !managed.addConn(client) {
			_ = client.Close()
			return
		}
		go p.proxy(managed, client)
	}
}

// listenerExited removes only the exact listener generation that stopped.
// Sync and Close use the same mutex, so a failed generation cannot remove a
// replacement or race a new bind for the same key.
func (p *TCPPortPublisher) listenerExited(managed *managedListener, acceptErr error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	current, exists := p.listeners[managed.key]
	if !exists || current != managed {
		_ = managed.close()
		return
	}
	delete(p.listeners, managed.key)
	_ = managed.close()
	fmt.Printf("DOCKER_HOST_PORT_LISTENER_FAILED address=%s error=%v\n", managed.key, acceptErr)
}

func (p *TCPPortPublisher) proxy(managed *managedListener, client net.Conn) {
	defer func() { _ = client.Close(); managed.removeConn(client) }()
	target, generation := managed.getTarget()
	ctx, cancel := context.WithTimeout(managed.ctx, 10*time.Second)
	defer cancel()
	var upstream net.Conn
	var err error
	if target.TargetAddress != "" {
		dialer, ok := p.Dialer.(LoopbackNamespaceDialer)
		if !ok {
			return
		}
		upstream, err = dialer.DialLoopbackInNamespace(ctx, "tcp", target.TargetNetPID, target.TargetNetNS, target.TargetAddress)
	} else {
		for _, ip := range target.ContainerIPs {
			upstream, err = p.Dialer.DialContext(ctx, net.JoinHostPort(ip, strconv.Itoa(int(target.ContainerPort))))
			if err == nil {
				break
			}
		}
	}
	if err != nil {
		return
	}
	if !managed.addConnForGeneration(upstream, generation) {
		_ = upstream.Close()
		return
	}
	defer managed.removeConn(upstream)
	defer upstream.Close()
	finished := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(upstream, client); finished <- struct{}{} }()
	go func() { _, _ = io.Copy(client, upstream); finished <- struct{}{} }()
	<-finished
	_ = client.Close()
	_ = upstream.Close()
	<-finished
}

func (p *TCPPortPublisher) Close() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	var result error
	for key, current := range p.listeners {
		if err := current.close(); err != nil {
			result = errors.Join(result, fmt.Errorf("close %s: %w", key, err))
		}
		delete(p.listeners, key)
	}
	return result
}
