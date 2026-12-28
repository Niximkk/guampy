package main

import "fmt"

// NamespacePinner provides a pinned Docker network namespace.
type NamespacePinner interface {
	Pin(cfg *Config) (*PinnedNamespace, error)
}

// SystemNamespacePinner uses the real Linux process namespace.
type SystemNamespacePinner struct{}

func (SystemNamespacePinner) Pin(
	cfg *Config,
) (*PinnedNamespace, error) {
	return PinDockerNamespace(cfg)
}

// IdentityVerifier validates that Docker is still the same process.
type IdentityVerifier interface {
	Verify(identity ProcessIdentity) error
}

// SystemIdentityVerifier uses /proc to verify process identity.
type SystemIdentityVerifier struct{}

func (SystemIdentityVerifier) Verify(
	identity ProcessIdentity,
) error {
	return identity.Verify()
}

// PrivilegeChecker verifies whether the process has root privileges.
type PrivilegeChecker interface {
	Check() error
}

type SystemPrivilegeChecker struct{}

func (SystemPrivilegeChecker) Check() error {
	if err := requireRoot(); err != nil {
		return err
	}
	return nil
}

func requireRoot() error {
	if !isRoot() {
		return fmt.Errorf("uplink setup requires root")
	}
	return nil
}
