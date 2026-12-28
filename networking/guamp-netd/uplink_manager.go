package main

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"time"
)

type UplinkPolicy interface {
	Apply(context.Context) error
	Remove(context.Context) error
}

type UplinkManager struct {
	Config    *Config
	Runner    CommandExecutor
	Links     LinkOperations
	Pinner    NamespacePinner
	Identity  IdentityVerifier
	Privilege PrivilegeChecker
	Policy    UplinkPolicy
	Inspector LinkInspector
}

func (m *UplinkManager) Setup(ctx context.Context) (retErr error) {
	cfg := m.Config

	if cfg == nil {
		return fmt.Errorf("missing configuration")
	}

	if err := cfg.Validate(); err != nil {
		return err
	}

	privilege := m.Privilege
	if privilege == nil {
		privilege = SystemPrivilegeChecker{}
	}

	if err := privilege.Check(); err != nil {
		return err
	}

	pinner := m.Pinner
	if pinner == nil {
		pinner = SystemNamespacePinner{}
	}

	pin, err := pinner.Pin(cfg)
	if err != nil {
		return fmt.Errorf("pin Docker namespace: %w", err)
	}
	defer func() {
		if err := pin.Close(); err != nil {
			retErr = errors.Join(retErr, err)
		}
	}()

	identity := m.Identity
	if identity == nil {
		identity = SystemIdentityVerifier{}
	}

	if err := identity.Verify(pin.Identity); err != nil {
		return err
	}

	hostBackend := NewHostNetworkBackend(m.Runner)

	guestBackend, err := NewNamespaceNetworkBackend(
		identityCheckedExecutor{
			runner: m.Runner, verifier: identity, expected: pin.Identity,
		},
		pin.Path(),
		cfg.BusyBox,
	)
	if err != nil {
		return fmt.Errorf("create Docker network backend: %w", err)
	}

	host := cfg.Uplink.HostInterface
	guest := cfg.Uplink.GuestInterface

	policy := m.Policy
	if policy == nil {
		policy = NewNetworkPolicy(m.Runner, cfg)
	}

	links := m.Links
	if links == nil {
		links = SystemLinkOperations{}
	}
	_, stateAwareValue := links.(SystemLinkOperations)
	_, stateAwarePointer := links.(*SystemLinkOperations)
	stateAwareLinks := stateAwareValue || stateAwarePointer

	var acquisition VethAcquisitionResult
	if acquirer, ok := links.(VethAcquirer); ok {
		if err := identity.Verify(pin.Identity); err != nil {
			return err
		}
		acquisition, err = acquirer.AcquireVethPair(
			ctx, hostBackend, guestBackend, pin.File, host, guest,
		)
		if err != nil {
			acquireErr := fmt.Errorf("acquire VETH: %w", err)
			if acquisition.State == VethCreated {
				return errors.Join(acquireErr, cleanupCreatedVeth(context.Background(), hostBackend, host, acquisition))
			}
			return acquireErr
		}
	} else {
		adopted := false
		if detector, ok := links.(ExistingVethPairDetector); ok {
			adopted, err = detector.DetectVethPair(
				ctx, hostBackend, guestBackend, host, guest,
			)
			if err != nil {
				return fmt.Errorf("detect existing VETH: %w", err)
			}
		}
		if adopted {
			acquisition.State = VethAdopted
		} else {
			if err := links.CreateVethPair(host, guest); err != nil {
				return fmt.Errorf("create VETH: %w", err)
			}
			acquisition.State = VethCreated
		}
	}
	if acquisition.State != VethCreated && acquisition.State != VethAdopted {
		return fmt.Errorf("acquire VETH: invalid acquisition result %d", acquisition.State)
	}

	vethCreated := acquisition.State == VethCreated
	adopted := acquisition.State == VethAdopted

	if adopted {
		fmt.Println("UPLINK_VETH_ADOPTED")
	} else {
		fmt.Println("UPLINK_VETH_CREATED")
	}

	committed := false
	policyConfigured := false
	var hostEndpoint, guestEndpoint *LinkEndpoint
	hostAddressAdded, guestAddressAdded := false, false
	hostWasUp, guestWasUp := false, false
	hostLinkRaised, guestLinkRaised := false, false
	guestRouteAdded := false

	defer func() {
		if committed || (!vethCreated && !policyConfigured) {
			return
		}

		fmt.Println("UPLINK_ROLLBACK_STARTED")
		var rollbackErr error

		if policyConfigured {
			if err := policy.Remove(context.Background()); err != nil {
				rollbackErr = errors.Join(
					rollbackErr,
					fmt.Errorf("network policy rollback failed: %w", err),
				)
			}
		}

		if !vethCreated {
			if guestRouteAdded {
				if _, err := guestBackend.Run(context.Background(), "ip", "route", "del", "default", "via", netip.MustParsePrefix(cfg.Uplink.HostAddress).Addr().String(), "dev", guest); err != nil {
					rollbackErr = errors.Join(rollbackErr, fmt.Errorf("guest default route rollback failed: %w", err))
				}
			}
			if guestLinkRaised && guestEndpoint != nil && !guestWasUp {
				if _, err := guestBackend.Run(context.Background(), "ip", "link", "set", "dev", guest, "down"); err != nil {
					rollbackErr = errors.Join(rollbackErr, fmt.Errorf("guest link state rollback failed: %w", err))
				}
			}
			if guestAddressAdded {
				if _, err := guestBackend.Run(context.Background(), "ip", "addr", "del", netip.MustParsePrefix(cfg.Uplink.GuestAddress).String(), "dev", guest); err != nil {
					rollbackErr = errors.Join(rollbackErr, fmt.Errorf("guest address rollback failed: %w", err))
				}
			}
			if hostLinkRaised && hostEndpoint != nil && !hostWasUp {
				if _, err := hostBackend.Run(context.Background(), "ip", "link", "set", "dev", host, "down"); err != nil {
					rollbackErr = errors.Join(rollbackErr, fmt.Errorf("host link state rollback failed: %w", err))
				}
			}
			if hostAddressAdded {
				if _, err := hostBackend.Run(context.Background(), "ip", "addr", "del", netip.MustParsePrefix(cfg.Uplink.HostAddress).String(), "dev", host); err != nil {
					rollbackErr = errors.Join(rollbackErr, fmt.Errorf("host address rollback failed: %w", err))
				}
			}
		}

		if vethCreated {
			if err := cleanupCreatedVeth(context.Background(), hostBackend, host, acquisition); err != nil {
				rollbackErr = errors.Join(rollbackErr, fmt.Errorf("VETH rollback failed: %w", err))
			}
		}

		if rollbackErr != nil {
			retErr = errors.Join(retErr, rollbackErr)
		} else {
			fmt.Println("UPLINK_ROLLBACK_OK")
		}
	}()

	if err := identity.Verify(pin.Identity); err != nil {
		return err
	}

	if !adopted && !acquisition.GuestInNamespace {
		fmt.Println("===== MOVING GUEST INTERFACE =====")
		if err := links.MoveLinkToNamespace(guest, pin.File); err != nil {
			return fmt.Errorf("move guest interface: %w", err)
		}
	} else {
		fmt.Println("UPLINK_GUEST_INTERFACE_ALREADY_IN_NAMESPACE")
	}

	if stateAwareLinks {
		hostEndpoint, err = inspectEndpoint(ctx, hostBackend, host)
		if err != nil {
			return fmt.Errorf("inspect host interface before configuration: %w", err)
		}
		hostWasUp = containsFlag(hostEndpoint.Flags, "UP")
		guestEndpoint, err = inspectEndpoint(ctx, guestBackend, guest)
		if err != nil {
			return fmt.Errorf("inspect guest interface before configuration: %w", err)
		}
		guestWasUp = containsFlag(guestEndpoint.Flags, "UP")
	}

	if err := identity.Verify(pin.Identity); err != nil {
		return err
	}

	hostAddr, err := netip.ParsePrefix(cfg.Uplink.HostAddress)
	if err != nil {
		return err
	}

	guestAddr, err := netip.ParsePrefix(cfg.Uplink.GuestAddress)
	if err != nil {
		return err
	}

	fmt.Println("===== CONFIGURING HOST INTERFACE =====")

	if !stateAwareLinks || !containsAddress(hostEndpoint.Addresses, hostAddr) {
		operation := "replace"
		if stateAwareLinks {
			operation = "add"
		}
		if _, err := hostBackend.Run(ctx, "ip", "addr", operation, hostAddr.String(), "dev", host); err != nil {
			return err
		}
		hostAddressAdded = stateAwareLinks
	}

	if _, err := hostBackend.Run(
		ctx, "ip", "link", "set", "dev", host, "up",
	); err != nil {
		return err
	}
	if stateAwareLinks && !hostWasUp {
		hostLinkRaised = true
	}

	fmt.Println("===== CONFIGURING DOCKER INTERFACE =====")

	runGuest := func(args ...string) error {
		if err := identity.Verify(pin.Identity); err != nil {
			return err
		}

		_, err := guestBackend.Run(ctx, "ip", args...)
		return err
	}

	if !stateAwareLinks || !containsAddress(guestEndpoint.Addresses, guestAddr) {
		operation := "replace"
		if stateAwareLinks {
			operation = "add"
		}
		if err := runGuest("addr", operation, guestAddr.String(), "dev", guest); err != nil {
			return fmt.Errorf("configure guest address: %w", err)
		}
		guestAddressAdded = stateAwareLinks
	}

	if err := runGuest(
		"link", "set", "dev", guest, "up",
	); err != nil {
		return err
	}
	if stateAwareLinks && !guestWasUp {
		guestLinkRaised = true
	}

	fmt.Println("===== CONFIGURING DEFAULT ROUTE =====")

	var route *DefaultRoute
	var routeErr error
	if stateAwareLinks {
		route, routeErr = inspectOptionalDefaultRoute(ctx, guestBackend, guest)
	}
	if routeErr != nil {
		return fmt.Errorf("inspect existing guest default route: %w", routeErr)
	}
	if !stateAwareLinks {
		if err := runGuest("route", "replace", "default", "via", hostAddr.Addr().String(), "dev", guest); err != nil {
			return fmt.Errorf("configure guest default route: %w", err)
		}
	} else if route == nil {
		if err := runGuest("route", "add", "default", "via", hostAddr.Addr().String(), "dev", guest); err != nil {
			return fmt.Errorf("configure guest default route: %w", err)
		}
		guestRouteAdded = true
	} else if route.Gateway != hostAddr.Addr().String() || route.Device != guest {
		return fmt.Errorf("existing guest default route is unrelated: %s dev %s", route.Gateway, route.Device)
	}

	if err := identity.Verify(pin.Identity); err != nil {
		return err
	}

	policyConfigured = true

	if err := policy.Apply(ctx); err != nil {
		return fmt.Errorf("apply network policy: %w", err)
	}

	if err := identity.Verify(pin.Identity); err != nil {
		return err
	}

	fmt.Println("===== VERIFYING UPLINK =====")

	inspector := m.Inspector
	if inspector == nil {
		inspector, err = NewSystemLinkInspector(
			hostBackend,
			pin,
			identity,
			cfg,
		)
		if err != nil {
			return fmt.Errorf("create uplink inspector: %w", err)
		}
	}

	report, err := inspector.Inspect(ctx)
	if err != nil {
		return fmt.Errorf("uplink inspection failed: %w", err)
	}

	if report == nil {
		return fmt.Errorf("uplink inspection returned nil report")
	}

	if !report.Valid {
		return fmt.Errorf(
			"uplink inspection rejected configuration: %v",
			report.Issues,
		)
	}

	fmt.Println("UPLINK_INSPECTION_OK")

	fmt.Println("UPLINK_INTERFACES_CONFIGURED")

	committed = true

	return nil
}

func NewUplinkManager(cfg *Config) *UplinkManager {
	timeout := 15 * time.Second

	if cfg != nil && cfg.Reconcile.CommandTimeout > 0 {
		timeout = time.Duration(
			cfg.Reconcile.CommandTimeout,
		) * time.Second
	}

	return &UplinkManager{
		Config: cfg,
		Runner: Runner{Timeout: timeout},
	}
}
