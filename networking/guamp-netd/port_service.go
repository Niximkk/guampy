package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

type PublishedTargetSource interface {
	PublishedTargets(context.Context) ([]PublishedTarget, error)
}

type PublishedTargetPublisher interface {
	Sync(context.Context, []PublishedTarget) error
	Close() error
}

type PortPublicationService struct {
	Source             PublishedTargetSource
	Publisher          PublishedTargetPublisher
	LANSubnetInspector interface {
		LANSubnetConflicts(context.Context) ([]string, error)
	}
	lastLANConflictReport   string
	lastTailscaleRouteError string
}

func runPublisherCommand(
	ctx context.Context,
	cfg *Config,
	preflight func(context.Context, *Config) error,
	publish func(context.Context, *Config) error,
) error {
	if preflight == nil || publish == nil {
		return fmt.Errorf("publisher command dependencies are unavailable")
	}
	fmt.Println("===== PORT PUBLISHER PREREQUISITES =====")
	if err := preflight(ctx, cfg); err != nil {
		return fmt.Errorf("uplink preflight failed: %w", err)
	}
	fmt.Println("===== STARTING TCP/UDP PORT PUBLISHER =====")
	return publish(ctx, cfg)
}

func validatePublisherVeth(ctx context.Context, hostBackend, guestBackend *NetworkBackend, host, guest string) error {
	_, present, err := InspectVethPair(ctx, hostBackend, guestBackend, host, guest)
	if err != nil {
		return fmt.Errorf("inspect existing GUAMP VETH: %w", err)
	}
	if !present {
		return fmt.Errorf("TCP publisher requires an existing valid GUAMP VETH pair")
	}
	return nil
}

func validatePublisherPrerequisites(ctx context.Context, cfg *Config) (string, error) {
	if cfg == nil {
		return "", fmt.Errorf("missing configuration")
	}
	if err := cfg.Validate(); err != nil {
		return "", err
	}
	namespace, err := InspectNamespace(cfg)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(cfg.DockerSocket)
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSocket == 0 {
		return "", fmt.Errorf("Docker endpoint is not a Unix socket")
	}
	pinned, err := PinDockerNamespace(cfg)
	if err != nil {
		return "", fmt.Errorf("pin Docker namespace: %w", err)
	}
	defer pinned.Close()
	if pinned.Identity.NetworkNS != namespace.DockerNetwork {
		return "", fmt.Errorf("Docker namespace changed during publisher startup")
	}
	if err := pinned.Identity.Verify(); err != nil {
		return "", err
	}
	runner := Runner{Timeout: time.Duration(cfg.Reconcile.CommandTimeout) * time.Second}
	hostBackend := NewHostNetworkBackend(runner)
	guestBackend := &NetworkBackend{
		Executor: identityCheckedExecutor{runner: runner, verifier: SystemIdentityVerifier{}, expected: pinned.Identity},
		Prefix:   []string{cfg.BusyBox, "nsenter", "-n" + pinned.Path()},
	}
	if err := validatePublisherVeth(ctx, hostBackend, guestBackend, cfg.Uplink.HostInterface, cfg.Uplink.GuestInterface); err != nil {
		return "", err
	}
	if err := pinned.Identity.Verify(); err != nil {
		return "", err
	}
	return namespace.SelfNetwork, nil
}

func (s *PortPublicationService) Reconcile(ctx context.Context) error {
	if s == nil || s.Source == nil || s.Publisher == nil {
		return fmt.Errorf("port publication service is unavailable")
	}
	if s.LANSubnetInspector != nil {
		conflicts, err := s.LANSubnetInspector.LANSubnetConflicts(ctx)
		if err != nil {
			if s.lastLANConflictReport != "inspection-error" {
				fmt.Printf("DOCKER_LAN_SUBNET_CHECK_ERROR error=%v\n", err)
			}
			s.lastLANConflictReport = "inspection-error"
		} else {
			report := strings.Join(conflicts, "; ")
			if report != s.lastLANConflictReport {
				if report == "" {
					fmt.Println("DOCKER_LAN_SUBNET_CONFLICT_CHECK_OK")
				} else {
					fmt.Printf("DOCKER_LAN_SUBNET_CONFLICT %s\n", report)
				}
				s.lastLANConflictReport = report
			}
		}
	}
	desired, err := s.Source.PublishedTargets(ctx)
	if err != nil {
		cleanupErr := s.Publisher.Sync(context.Background(), nil)
		return fmt.Errorf("inspect Docker published ports: %w", errors.Join(err, cleanupErr))
	}
	if err := s.Publisher.Sync(ctx, desired); err != nil {
		return fmt.Errorf("reconcile host published ports: %w", err)
	}
	if routes, ok := s.Source.(interface{ ReconcileTailscaleRoutes(context.Context) error }); ok {
		err := routes.ReconcileTailscaleRoutes(ctx)
		if err != nil {
			report := err.Error()
			if report != s.lastTailscaleRouteError {
				fmt.Printf("TAILSCALE_WLAN_ROUTE_RECONCILE_FAILED error=%v\n", err)
			}
			s.lastTailscaleRouteError = report
		} else {
			if s.lastTailscaleRouteError != "" {
				fmt.Println("TAILSCALE_WLAN_ROUTE_RECONCILE_RECOVERED")
			}
			s.lastTailscaleRouteError = ""
		}
	}
	return nil
}

func DockerPublishPorts(ctx context.Context, cfg *Config) error {
	hostNamespace, err := validatePublisherPrerequisites(ctx, cfg)
	if err != nil {
		return fmt.Errorf("publisher prerequisites failed: %w", err)
	}
	fmt.Printf("DOCKER_HOST_PORT_LISTENER_NETNS=%s\n", hostNamespace)
	client := NewDockerClient(cfg.DockerSocket, time.Duration(cfg.Reconcile.CommandTimeout)*time.Second)
	client.tailscaleRoutes = cfg.TailscaleRoutes
	client.hostServices = cfg.HostServices
	defer client.Close()
	if err := client.Ping(ctx); err != nil {
		return fmt.Errorf("Docker socket ping failed: %w", err)
	}
	namespaceDialer := DockerNamespaceTCPDialer{Config: cfg}
	tcpPublisher := NewTCPPortPublisher(namespaceDialer, cfg.Firewall.AllowLAN)
	udpPublisher := NewUDPPortPublisher(namespaceDialer, cfg.Firewall.AllowLAN)
	tcpPublisher.PreserveLoopback = cfg.Firewall.PreserveLoopback
	udpPublisher.PreserveLoopback = cfg.Firewall.PreserveLoopback
	publisher := NewMultiProtocolPortPublisher(tcpPublisher, udpPublisher)
	defer publisher.Close()
	service := &PortPublicationService{Source: client, Publisher: publisher, LANSubnetInspector: client}
	if err := service.Reconcile(ctx); err != nil {
		return err
	}
	fmt.Println("DOCKER_HOST_PORTS_RECONCILED")
	fmt.Println("GUAMP_SERVICE_RUNNING")
	events := make(chan struct{}, 1)
	eventErrors := make(chan error, 1)
	go func() {
		eventErrors <- client.WatchEvents(ctx, func(DockerEvent) error {
			select {
			case events <- struct{}{}:
			default:
			}
			return nil
		})
	}()
	ticker := time.NewTicker(time.Duration(cfg.Reconcile.Interval) * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-eventErrors:
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("Docker port event stream stopped: %w", err)
		case <-events:
			if err := service.Reconcile(ctx); err != nil {
				fmt.Printf("DOCKER_HOST_PORT_RECONCILE_ERROR error=%v\n", err)
			}
		case <-ticker.C:
			if err := service.Reconcile(ctx); err != nil {
				fmt.Printf("DOCKER_HOST_PORT_RECONCILE_ERROR error=%v\n", err)
			}
		}
	}
}
