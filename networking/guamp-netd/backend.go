package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// identityCheckedExecutor binds every namespace command to the Docker process
// identity that was pinned by this setup attempt.
type identityCheckedExecutor struct {
	runner   CommandExecutor
	verifier IdentityVerifier
	expected ProcessIdentity
}

func (e identityCheckedExecutor) Run(ctx context.Context, name string, args ...string) (string, error) {
	if e.runner == nil || e.verifier == nil {
		return "", fmt.Errorf("namespace command identity guard is unavailable")
	}
	if err := e.verifier.Verify(e.expected); err != nil {
		return "", err
	}
	output, commandErr := e.runner.Run(ctx, name, args...)
	if verifyErr := e.verifier.Verify(e.expected); verifyErr != nil {
		return "", errors.Join(commandErr, verifyErr)
	}
	return output, commandErr
}

// CommandExecutor abstracts command execution.
type CommandExecutor interface {
	Run(
		ctx context.Context,
		name string,
		args ...string,
	) (string, error)
}

// Runner implements CommandExecutor.
var _ CommandExecutor = Runner{}

// NetworkBackend executes network operations in a namespace.
type NetworkBackend struct {
	Executor CommandExecutor
	Prefix   []string
}

// NewHostNetworkBackend creates a backend for the current namespace.
func NewHostNetworkBackend(executor CommandExecutor) *NetworkBackend {
	return &NetworkBackend{
		Executor: executor,
	}
}

// NewNamespaceNetworkBackend creates a backend using a namespace prefix.
func NewNamespaceNetworkBackend(
	executor CommandExecutor,
	namespacePath string,
	busybox string,
) (*NetworkBackend, error) {
	if executor == nil {
		return nil, fmt.Errorf("missing command executor")
	}

	if !strings.HasPrefix(namespacePath, "/proc/") ||
		!strings.Contains(namespacePath, "/fd/") {
		return nil, fmt.Errorf("invalid pinned namespace path")
	}

	if !strings.HasPrefix(busybox, "/") {
		return nil, fmt.Errorf("invalid busybox path")
	}

	return &NetworkBackend{
		Executor: executor,
		Prefix: []string{
			busybox,
			"nsenter",
			"-n" + namespacePath,
		},
	}, nil
}

// Run executes a command through the configured backend.
func (b *NetworkBackend) Run(
	ctx context.Context,
	name string,
	args ...string,
) (string, error) {
	if b == nil || b.Executor == nil {
		return "", fmt.Errorf("network backend unavailable")
	}

	if strings.ContainsAny(name, "/") {
		return "", fmt.Errorf("invalid command name")
	}

	command := append([]string(nil), b.Prefix...)
	command = append(command, name)
	command = append(command, args...)

	return b.Executor.Run(ctx, command[0], command[1:]...)
}
