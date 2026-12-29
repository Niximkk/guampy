package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	defaultUDPSessionIdleTimeout = 2 * time.Minute
	udpSessionQueueSize          = 4
	defaultUDPMaxClientSessions  = 256
)

type NamespaceUDPDialer interface {
	DialUDPContext(context.Context, string) (net.Conn, error)
}

type UDPPortPublisher struct {
	Dialer             NamespaceUDPDialer
	ListenPacket       func(context.Context, string) (net.PacketConn, error)
	HostAddresses      func() ([]netip.Addr, error)
	InterfaceAddresses func(string) ([]netip.Addr, error)
	NamespaceAddresses func(int, string, string) ([]netip.Addr, error)
	ListenInNamespace  func(context.Context, int, string, string) (net.PacketConn, error)
	AllowLAN           bool
	PreserveLoopback   bool
	IdleTimeout        time.Duration
	MaxSessions        int
	mu                 sync.Mutex
	listeners          map[string]*managedUDPListener
	closed             bool
}

func NewUDPPortPublisher(dialer NamespaceUDPDialer, allowLAN bool) *UDPPortPublisher {
	return &UDPPortPublisher{
		Dialer:   dialer,
		AllowLAN: allowLAN,
		ListenPacket: func(ctx context.Context, address string) (net.PacketConn, error) {
			network := "udp4"
			if strings.HasPrefix(address, "[") {
				network = "udp6"
			}
			return (&net.ListenConfig{}).ListenPacket(ctx, network, address)
		},
		HostAddresses:      localIPv4Addresses,
		InterfaceAddresses: localInterfaceAddresses,
		NamespaceAddresses: interfaceAddressesInNamespace,
		ListenInNamespace:  listenUDPInNamespace,
		IdleTimeout:        defaultUDPSessionIdleTimeout,
		MaxSessions:        defaultUDPMaxClientSessions,
		listeners:          make(map[string]*managedUDPListener),
	}
}

type managedUDPListener struct {
	key        string
	packet     net.PacketConn
	targetMu   sync.RWMutex
	target     PublishedTarget
	generation uint64
	ctx        context.Context
	cancel     context.CancelFunc
	closed     chan struct{}
	closeOnce  sync.Once
	closeErr   error
	sessionsMu sync.Mutex
	sessions   map[string]*udpClientSession
}

type udpClientSession struct {
	key        string
	remote     *net.UDPAddr
	generation uint64
	owner      *managedUDPListener
	dialer     NamespaceUDPDialer
	target     PublishedTarget
	idle       time.Duration
	ctx        context.Context
	cancel     context.CancelFunc
	queue      chan []byte
	activity   chan struct{}
	connMu     sync.Mutex
	conn       net.Conn
	closeOnce  sync.Once
}

func (p *UDPPortPublisher) Sync(ctx context.Context, desired []PublishedTarget) error {
	if p == nil || p.Dialer == nil || p.ListenPacket == nil {
		return fmt.Errorf("UDP port publisher is unavailable")
	}
	prepared := make(map[string]struct {
		host   netip.Addr
		target PublishedTarget
	})
	for _, target := range desired {
		if strings.ToLower(target.Protocol) != "udp" {
			return fmt.Errorf("published %s forwarding passed to UDP publisher", target.Protocol)
		}
		if target.HostPort == 0 || (target.HostIP == "" && target.HostInterface == "") {
			return fmt.Errorf("incomplete UDP published port binding")
		}
		if target.TargetAddress != "" {
			if target.HostInterface != "tailscale0" || target.TargetNetPID <= 1 || target.TargetNetNS == "" || len(target.ContainerIPs) != 0 {
				return fmt.Errorf("invalid native host UDP target")
			}
			if _, ok := p.Dialer.(LoopbackNamespaceDialer); !ok {
				return fmt.Errorf("native host UDP namespace dialer is unavailable")
			}
			if err := validateLoopbackTargetAddress(target.TargetAddress); err != nil {
				return err
			}
		} else {
			if target.ContainerPort == 0 || len(target.ContainerIPs) == 0 {
				return fmt.Errorf("incomplete UDP container target")
			}
			for _, raw := range target.ContainerIPs {
				addr, err := netip.ParseAddr(raw)
				if err != nil || !addr.Is4() || addr.IsUnspecified() || addr.IsMulticast() || !addr.IsPrivate() {
					return fmt.Errorf("invalid container IPv4 address %q", raw)
				}
			}
		}
		var binds []netip.Addr
		var err error
		if target.HostInterface != "" {
			if !isSupportedPublicationInterface(target.HostInterface) {
				return fmt.Errorf("publication interface %q is not permitted", target.HostInterface)
			}
			if p.InterfaceAddresses == nil {
				return fmt.Errorf("interface address inspector unavailable")
			}
			if target.HostInterface == "tailscale0" && target.NetworkPID > 0 && target.NetworkNS != "" {
				if p.NamespaceAddresses == nil {
					return fmt.Errorf("network namespace address inspector unavailable")
				}
				binds, err = p.NamespaceAddresses(target.NetworkPID, target.NetworkNS, target.HostInterface)
			} else {
				binds, err = p.InterfaceAddresses(target.HostInterface)
			}
		} else {
			binds, err = resolveLegacyHostAddresses(target.HostIP, p.AllowLAN, p.PreserveLoopback, p.HostAddresses)
		}
		if err != nil {
			return err
		}
		for _, host := range binds {
			key := udpListenerKeyForTarget(host, target.HostPort, target)
			if _, exists := prepared[key]; exists {
				return fmt.Errorf("duplicate published UDP port allocation at %s", key)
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
		return fmt.Errorf("UDP port publisher is closed")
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
	created := make(map[string]*managedUDPListener)
	for key, item := range prepared {
		if _, exists := p.listeners[key]; exists {
			continue
		}
		address := net.JoinHostPort(item.host.String(), strconv.Itoa(int(item.target.HostPort)))
		var packet net.PacketConn
		var err error
		if item.target.HostInterface == "tailscale0" && item.target.NetworkPID > 0 && item.target.NetworkNS != "" {
			if p.ListenInNamespace == nil {
				err = fmt.Errorf("network namespace listener unavailable")
			} else {
				packet, err = p.ListenInNamespace(ctx, item.target.NetworkPID, item.target.NetworkNS, address)
			}
		} else {
			packet, err = p.ListenPacket(ctx, address)
		}
		if err != nil {
			if item.target.HostInterface == "tailscale0" && errors.Is(err, syscall.EADDRINUSE) {
				fmt.Printf("DOCKER_HOST_PORT_UDP_TAILSCALE_PORT_CONFLICT address=%s automatic=%t error=%v\n", key, item.target.AutoTailscale, err)
				delete(prepared, key)
				continue
			}
			var rollbackErr error
			for _, current := range created {
				rollbackErr = errors.Join(rollbackErr, current.close())
			}
			return errors.Join(fmt.Errorf("bind published UDP port %s: %w", key, err), rollbackErr)
		}
		created[key] = &managedUDPListener{key: key, packet: packet, target: item.target, closed: make(chan struct{}), sessions: make(map[string]*udpClientSession)}
	}
	for key, item := range prepared {
		if current, exists := p.listeners[key]; exists {
			current.setTarget(item.target)
			continue
		}
		current := created[key]
		current.ctx, current.cancel = context.WithCancel(context.Background())
		p.listeners[key] = current
		go current.serve(p)
	}
	var closeErr error
	for key, current := range p.listeners {
		if _, keep := prepared[key]; !keep {
			if err := current.close(); err != nil {
				closeErr = errors.Join(closeErr, fmt.Errorf("close published UDP listener %s: %w", key, err))
			}
			delete(p.listeners, key)
		}
	}
	return closeErr
}

func udpListenerKey(host netip.Addr, port uint16) string {
	return net.JoinHostPort(host.String(), strconv.Itoa(int(port))) + "/udp"
}

func udpListenerKeyForTarget(host netip.Addr, port uint16, target PublishedTarget) string {
	key := udpListenerKey(host, port)
	if target.HostInterface == "tailscale0" && target.NetworkNS != "" {
		return key + "@" + target.NetworkNS
	}
	return key
}

func (m *managedUDPListener) getTarget() (PublishedTarget, uint64) {
	m.targetMu.RLock()
	defer m.targetMu.RUnlock()
	return m.target, m.generation
}

func (m *managedUDPListener) setTarget(target PublishedTarget) {
	m.targetMu.Lock()
	if samePublishedTarget(m.target, target) {
		m.targetMu.Unlock()
		return
	}
	m.target = target
	m.generation++
	m.sessionsMu.Lock()
	sessions := make([]*udpClientSession, 0, len(m.sessions))
	for key, session := range m.sessions {
		sessions = append(sessions, session)
		delete(m.sessions, key)
	}
	m.sessionsMu.Unlock()
	m.targetMu.Unlock()
	for _, session := range sessions {
		session.close()
	}
}

func (m *managedUDPListener) close() error {
	m.closeOnce.Do(func() {
		close(m.closed)
		if m.cancel != nil {
			m.cancel()
		}
		m.closeErr = m.packet.Close()
		m.sessionsMu.Lock()
		sessions := make([]*udpClientSession, 0, len(m.sessions))
		for key, session := range m.sessions {
			sessions = append(sessions, session)
			delete(m.sessions, key)
		}
		m.sessionsMu.Unlock()
		for _, session := range sessions {
			session.close()
		}
	})
	if errors.Is(m.closeErr, net.ErrClosed) {
		return nil
	}
	return m.closeErr
}

func (m *managedUDPListener) sessionFor(remote *net.UDPAddr, target PublishedTarget, generation uint64, dialer NamespaceUDPDialer, idle time.Duration, maxSessions int) (*udpClientSession, bool) {
	key := remote.String()
	m.targetMu.RLock()
	defer m.targetMu.RUnlock()
	if m.generation != generation {
		return nil, false
	}
	select {
	case <-m.closed:
		return nil, false
	default:
	}
	m.sessionsMu.Lock()
	defer m.sessionsMu.Unlock()
	if current := m.sessions[key]; current != nil {
		if current.generation == generation {
			return current, false
		}
		delete(m.sessions, key)
		current.close()
	}
	if maxSessions > 0 && len(m.sessions) >= maxSessions {
		return nil, false
	}
	ctx, cancel := context.WithCancel(m.ctx)
	copyRemote := &net.UDPAddr{IP: append(net.IP(nil), remote.IP...), Port: remote.Port, Zone: remote.Zone}
	session := &udpClientSession{
		key: key, remote: copyRemote, generation: generation, owner: m,
		dialer: dialer, target: target, idle: idle, ctx: ctx, cancel: cancel,
		queue: make(chan []byte, udpSessionQueueSize), activity: make(chan struct{}, 1),
	}
	m.sessions[key] = session
	return session, true
}

func (m *managedUDPListener) removeSession(session *udpClientSession) {
	m.sessionsMu.Lock()
	if current := m.sessions[session.key]; current == session {
		delete(m.sessions, session.key)
	}
	m.sessionsMu.Unlock()
}

func (m *managedUDPListener) serve(p *UDPPortPublisher) {
	buffer := make([]byte, 65535)
	for {
		n, address, err := m.packet.ReadFrom(buffer)
		if err != nil {
			if m.ctx.Err() == nil {
				p.listenerExited(m, err)
			}
			return
		}
		remote, ok := address.(*net.UDPAddr)
		if !ok {
			continue
		}
		target, generation := m.getTarget()
		session, created := m.sessionFor(remote, target, generation, p.Dialer, p.idleTimeout(), p.maxSessions())
		if session == nil {
			continue
		}
		if created {
			go session.run()
		}
		packet := append([]byte(nil), buffer[:n]...)
		select {
		case session.queue <- packet:
		default:
			// A slow container must not block unrelated UDP clients.
		}
	}
}

func (p *UDPPortPublisher) idleTimeout() time.Duration {
	if p.IdleTimeout <= 0 {
		return defaultUDPSessionIdleTimeout
	}
	return p.IdleTimeout
}

func (p *UDPPortPublisher) maxSessions() int {
	if p.MaxSessions <= 0 {
		return defaultUDPMaxClientSessions
	}
	return p.MaxSessions
}

func (p *UDPPortPublisher) listenerExited(managed *managedUDPListener, readErr error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	current, exists := p.listeners[managed.key]
	if !exists || current != managed {
		_ = managed.close()
		return
	}
	delete(p.listeners, managed.key)
	_ = managed.close()
	fmt.Printf("DOCKER_HOST_PORT_UDP_LISTENER_FAILED address=%s error=%v\n", managed.key, readErr)
}

func (s *udpClientSession) run() {
	defer s.owner.removeSession(s)
	defer s.close()
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	var conn net.Conn
	var err error
	if s.target.TargetAddress != "" {
		dialer, ok := s.dialer.(LoopbackNamespaceDialer)
		if !ok {
			return
		}
		conn, err = dialer.DialLoopbackInNamespace(ctx, "udp", s.target.TargetNetPID, s.target.TargetNetNS, s.target.TargetAddress)
	} else {
		for _, ip := range s.target.ContainerIPs {
			conn, err = s.dialer.DialUDPContext(ctx, net.JoinHostPort(ip, strconv.Itoa(int(s.target.ContainerPort))))
			if err == nil {
				break
			}
		}
	}
	if err != nil {
		fmt.Printf("DOCKER_HOST_PORT_UDP_SESSION_DIAL_FAILED target=%s error=%v\n", publishedTargetDescription(s.target), err)
		return
	}
	if !s.setConn(conn) {
		return
	}
	readDone := make(chan struct{}, 1)
	go func() {
		buffer := make([]byte, 65535)
		for {
			n, readErr := conn.Read(buffer)
			if n > 0 || readErr == nil {
				written, writeErr := s.owner.packet.WriteTo(buffer[:n], s.remote)
				if writeErr != nil || written != n {
					fmt.Printf("DOCKER_HOST_PORT_UDP_REPLY_FAILED remote=%s bytes=%d written=%d error=%v\n", s.remote, n, written, writeErr)
				}
				s.notifyActivity()
			}
			if readErr != nil {
				readDone <- struct{}{}
				return
			}
		}
	}()
	idle := time.NewTimer(s.idle)
	defer idle.Stop()
	for {
		select {
		case packet := <-s.queue:
			if _, err := conn.Write(packet); err != nil {
				fmt.Printf("DOCKER_HOST_PORT_UDP_FORWARD_FAILED remote=%s error=%v\n", s.remote, err)
				return
			}
			resetTimer(idle, s.idle)
		case <-s.activity:
			resetTimer(idle, s.idle)
		case <-idle.C:
			return
		case <-readDone:
			return
		case <-s.ctx.Done():
			return
		}
	}
}

func resetTimer(timer *time.Timer, duration time.Duration) {
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	timer.Reset(duration)
}

func (s *udpClientSession) notifyActivity() {
	select {
	case s.activity <- struct{}{}:
	default:
	}
}

func (s *udpClientSession) setConn(conn net.Conn) bool {
	s.connMu.Lock()
	defer s.connMu.Unlock()
	select {
	case <-s.ctx.Done():
		_ = conn.Close()
		return false
	default:
	}
	s.conn = conn
	return true
}

func (s *udpClientSession) close() {
	s.closeOnce.Do(func() {
		s.cancel()
		s.connMu.Lock()
		if s.conn != nil {
			_ = s.conn.Close()
		}
		s.connMu.Unlock()
	})
}

func (p *UDPPortPublisher) Close() error {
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

// MultiProtocolPortPublisher serializes reconciliation and clears both
// protocol tables if either protocol cannot be applied.
type MultiProtocolPortPublisher struct {
	TCP    *TCPPortPublisher
	UDP    *UDPPortPublisher
	mu     sync.Mutex
	closed bool
}

func NewMultiProtocolPortPublisher(tcp *TCPPortPublisher, udp *UDPPortPublisher) *MultiProtocolPortPublisher {
	return &MultiProtocolPortPublisher{TCP: tcp, UDP: udp}
}

func (p *MultiProtocolPortPublisher) Sync(ctx context.Context, desired []PublishedTarget) error {
	if p == nil || p.TCP == nil || p.UDP == nil {
		return fmt.Errorf("multi-protocol port publisher is unavailable")
	}
	var tcpTargets, udpTargets []PublishedTarget
	for _, target := range desired {
		switch strings.ToLower(target.Protocol) {
		case "tcp":
			target.Protocol = "tcp"
			tcpTargets = append(tcpTargets, target)
		case "udp":
			target.Protocol = "udp"
			udpTargets = append(udpTargets, target)
		default:
			return fmt.Errorf("published %s forwarding is not supported", target.Protocol)
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return fmt.Errorf("multi-protocol port publisher is closed")
	}
	applyErr := p.apply(ctx, tcpTargets, udpTargets)
	if applyErr == nil {
		return nil
	}
	// A protocol may already have applied removals before the other protocol
	// fails. Clear both sides on error so stale forwarding targets are never
	// restored after a container stop, label change, or namespace failure.
	cleanupErr := errors.Join(
		p.UDP.Sync(context.Background(), nil),
		p.TCP.Sync(context.Background(), nil),
	)
	return errors.Join(fmt.Errorf("apply TCP/UDP publication state: %w", applyErr), cleanupErr)
}

func (p *MultiProtocolPortPublisher) apply(ctx context.Context, tcp, udp []PublishedTarget) error {
	// UDP first lets a failed UDP bind leave TCP untouched. Any later failure
	// clears both protocol tables in Sync.
	if err := p.UDP.Sync(ctx, udp); err != nil {
		return err
	}
	return p.TCP.Sync(ctx, tcp)
}

func (p *MultiProtocolPortPublisher) Close() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	p.closed = true
	return errors.Join(p.UDP.Close(), p.TCP.Close())
}
