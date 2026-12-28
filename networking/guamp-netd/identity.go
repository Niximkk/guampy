package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

type ProcessIdentity struct {
	PID       int
	StartTime uint64
	Exe       string
	MountNS   string
	NetworkNS string
}

func ParseStartTime(stat string) (uint64, error) {
	end := strings.LastIndex(stat, ")")

	if end < 0 {
		return 0, fmt.Errorf("invalid process stat")
	}

	fields := strings.Fields(stat[end+1:])

	if len(fields) < 20 {
		return 0, fmt.Errorf("incomplete process stat")
	}

	return strconv.ParseUint(fields[19], 10, 64)
}

func ReadStartTime(pid int) (uint64, error) {
	raw, err := os.ReadFile(
		fmt.Sprintf("/proc/%d/stat", pid),
	)
	if err != nil {
		return 0, err
	}

	return ParseStartTime(string(raw))
}

func ReadProcessIdentity(pid int) (ProcessIdentity, error) {
	var id ProcessIdentity

	if pid <= 1 {
		return id, fmt.Errorf("invalid process PID")
	}

	before, err := ReadStartTime(pid)
	if err != nil {
		return id, err
	}

	id.PID = pid
	id.StartTime = before

	base := fmt.Sprintf("/proc/%d", pid)

	for _, item := range []struct {
		path string
		dest *string
	}{
		{base + "/exe", &id.Exe},
		{base + "/ns/mnt", &id.MountNS},
		{base + "/ns/net", &id.NetworkNS},
	} {
		value, err := os.Readlink(item.path)
		if err != nil {
			return id, err
		}
		*item.dest = value
	}

	after, err := ReadStartTime(pid)
	if err != nil {
		return id, err
	}

	if before != after {
		return id, fmt.Errorf("process identity changed")
	}

	return id, nil
}

func CaptureDockerIdentity(c *Config) (ProcessIdentity, error) {
	ns, err := InspectNamespace(c)
	if err != nil {
		return ProcessIdentity{}, err
	}

	id, err := ReadProcessIdentity(ns.DockerPID)
	if err != nil {
		return id, err
	}

	if id.Exe != c.DockerBinary ||
		id.NetworkNS != ns.DockerNetwork ||
		id.MountNS != ns.DockerMount {
		return id, fmt.Errorf("Docker identity mismatch")
	}

	return id, nil
}

func (id ProcessIdentity) Verify() error {
	current, err := ReadProcessIdentity(id.PID)
	if err != nil {
		return err
	}

	if current != id {
		return fmt.Errorf("process identity no longer matches")
	}

	return nil
}
