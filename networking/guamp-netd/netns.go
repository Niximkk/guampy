package main

import (
	"fmt"
	"os"
)

type PinnedNamespace struct {
	File     *os.File
	Identity ProcessIdentity
}

func PinDockerNamespace(
	cfg *Config,
) (*PinnedNamespace, error) {
	id, err := CaptureDockerIdentity(cfg)
	if err != nil {
		return nil, err
	}

	path := fmt.Sprintf(
		"/proc/%d/ns/net", id.PID,
	)

	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}

	pin := &PinnedNamespace{
		File:     f,
		Identity: id,
	}

	actual, err := os.Readlink(pin.Path())
	if err != nil {
		f.Close()
		return nil, err
	}

	if actual != id.NetworkNS {
		f.Close()
		return nil, fmt.Errorf("pinned namespace mismatch")
	}

	if err := id.Verify(); err != nil {
		f.Close()
		return nil, err
	}

	return pin, nil
}

func (p *PinnedNamespace) Path() string {
	return fmt.Sprintf(
		"/proc/%d/fd/%d",
		os.Getpid(),
		p.File.Fd(),
	)
}

func (p *PinnedNamespace) Close() error {
	return p.File.Close()
}
