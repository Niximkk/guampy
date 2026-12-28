package main

import (
	"context"
	"fmt"
	"os"
	"strings"
)

// LinkOperations abstracts privileged network link operations.
type LinkOperations interface {
	CreateVethPair(host, guest string) error
	MoveLinkToNamespace(name string, namespace *os.File) error
}

// SystemLinkOperations implements LinkOperations using RTNETLINK.
type SystemLinkOperations struct {
	Create          func(host, guest string, namespace *os.File) (VethAcquisitionResult, error)
	ValidateCreated func(ctx context.Context, hostBackend, guestBackend *NetworkBackend, host, guest string) error
}

func (SystemLinkOperations) CreateVethPair(
	host, guest string,
) error {
	return CreateVethPair(host, guest)
}

func (SystemLinkOperations) MoveLinkToNamespace(
	name string,
	namespace *os.File,
) error {
	return MoveLinkToNamespace(name, namespace)
}

var _ LinkOperations = SystemLinkOperations{}

// ExistingVethPairDetector detects an already configured VETH pair.
// It never changes network state.
type ExistingVethPairDetector interface {
	DetectVethPair(
		ctx context.Context,
		hostBackend *NetworkBackend,
		guestBackend *NetworkBackend,
		host string,
		guest string,
	) (bool, error)
}

// VethAcquisition records whether Setup created or adopted the configured pair.
type VethAcquisition uint8

const (
	VethCreated VethAcquisition = iota + 1
	VethAdopted
)

// VethAcquisitionResult is the explicit ownership result for a pair.
type VethAcquisitionResult struct {
	State            VethAcquisition
	GuestInNamespace bool
	HostIndex        int
	PeerIndex        int
	MTU              int
}

func (result VethAcquisitionResult) OwnsHostEndpoint(endpoint *LinkEndpoint) bool {
	return result.State == VethCreated && result.HostIndex > 0 && endpoint != nil &&
		endpoint.Kind == "veth" && endpoint.Index == result.HostIndex &&
		endpoint.PeerIndex == result.PeerIndex && endpoint.MTU == result.MTU
}

func verifyCreatedVethOwnership(ctx context.Context, hostBackend *NetworkBackend, hostName string, result VethAcquisitionResult) error {
	host, err := inspectEndpoint(ctx, hostBackend, hostName)
	if err != nil {
		return fmt.Errorf("inspect created host VETH: %w", err)
	}
	if !result.OwnsHostEndpoint(host) {
		return fmt.Errorf("created host VETH identity changed")
	}
	return nil
}

func cleanupCreatedVeth(ctx context.Context, hostBackend *NetworkBackend, hostName string, result VethAcquisitionResult) error {
	if result.State != VethCreated {
		return fmt.Errorf("refusing VETH cleanup without created ownership")
	}
	if result.HostIndex <= 0 || result.PeerIndex <= 0 || result.MTU <= 0 {
		return fmt.Errorf("created VETH %s is a recoverable orphan: ownership identity unavailable; left untouched", hostName)
	}
	if err := verifyCreatedVethOwnership(ctx, hostBackend, hostName, result); err != nil {
		return fmt.Errorf("created VETH %s is a recoverable orphan: %w", hostName, err)
	}
	if _, err := hostBackend.Run(ctx, "ip", "link", "del", "dev", hostName); err != nil {
		return fmt.Errorf("created VETH %s is a recoverable orphan: delete failed: %w", hostName, err)
	}
	return nil
}

// VethAcquirer validates the pair in the supplied namespaces, adopting a
// valid existing pair or creating one only when both endpoints are absent.
type VethAcquirer interface {
	AcquireVethPair(
		ctx context.Context,
		hostBackend *NetworkBackend,
		guestBackend *NetworkBackend,
		guestNamespace *os.File,
		host, guest string,
	) (VethAcquisitionResult, error)
}

func (ops SystemLinkOperations) AcquireVethPair(
	ctx context.Context,
	hostBackend *NetworkBackend,
	guestBackend *NetworkBackend,
	guestNamespace *os.File,
	host, guest string,
) (VethAcquisitionResult, error) {
	adopted, err := ops.DetectVethPair(
		ctx, hostBackend, guestBackend, host, guest,
	)
	if err != nil {
		return VethAcquisitionResult{}, err
	}
	if adopted {
		return VethAcquisitionResult{State: VethAdopted}, nil
	}
	var result VethAcquisitionResult
	if ops.Create != nil {
		result, err = ops.Create(host, guest, guestNamespace)
	} else {
		result, err = CreateVethPairInNamespace(host, guest, guestNamespace)
	}
	if err != nil {
		return result, err
	}
	if result.State != VethCreated {
		return VethAcquisitionResult{}, fmt.Errorf("VETH creator returned invalid state %d", result.State)
	}
	if ops.ValidateCreated != nil {
		if err := ops.ValidateCreated(ctx, hostBackend, guestBackend, host, guest); err != nil {
			return result, fmt.Errorf("new VETH pair validation failed; pair remains recoverable: %w", err)
		}
	} else if ops.Create == nil {
		_, present, err := InspectVethPair(ctx, hostBackend, guestBackend, host, guest)
		if err != nil {
			return result, fmt.Errorf("new VETH pair validation failed; pair remains recoverable: %w", err)
		}
		if !present {
			return result, fmt.Errorf("new VETH pair is a recoverable orphan: endpoints disappeared after creation")
		}
	}
	return result, nil
}

func (SystemLinkOperations) DetectVethPair(
	ctx context.Context,
	hostBackend *NetworkBackend,
	guestBackend *NetworkBackend,
	hostName string,
	guestName string,
) (bool, error) {
	_, present, err := InspectVethPair(ctx, hostBackend, guestBackend, hostName, guestName)
	return present, err
}

func IsMissingLinkError(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "does not exist") ||
		strings.Contains(message, "cannot find device")
}

// InspectVethPair returns present=false only when both expected endpoints are
// absent. Partial and unrelated states always return an error.
func InspectVethPair(ctx context.Context, hostBackend, guestBackend *NetworkBackend, hostName, guestName string) (*LinkEndpoint, bool, error) {
	for _, misplaced := range []struct {
		backend         *NetworkBackend
		name, namespace string
	}{{hostBackend, guestName, "host"}, {guestBackend, hostName, "Docker"}} {
		if _, err := inspectEndpoint(ctx, misplaced.backend, misplaced.name); err == nil {
			return nil, false, fmt.Errorf("interface %s exists in the wrong %s namespace", misplaced.name, misplaced.namespace)
		} else if !IsMissingLinkError(err) {
			return nil, false, fmt.Errorf("inspect misplaced interface %s: %w", misplaced.name, err)
		}
	}
	host, hostErr := inspectEndpoint(ctx, hostBackend, hostName)
	guest, guestErr := inspectEndpoint(ctx, guestBackend, guestName)
	if IsMissingLinkError(hostErr) && IsMissingLinkError(guestErr) {
		return nil, false, nil
	}
	if hostErr != nil {
		return nil, false, fmt.Errorf("inspect existing host VETH: %w", hostErr)
	}
	if guestErr != nil {
		return nil, false, fmt.Errorf("inspect existing guest VETH: %w", guestErr)
	}
	if err := ValidateVethPair(host, guest, hostName, guestName); err != nil {
		return nil, false, fmt.Errorf("existing VETH pair is invalid: %w", err)
	}
	return host, true, nil
}
