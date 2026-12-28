package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type NamespaceInfo struct {
	DockerPID     int
	Executable    string
	HostMount     string
	HostNetwork   string
	SelfNetwork   string
	DockerMount   string
	DockerNetwork string
}

func InspectNamespace(c *Config) (*NamespaceInfo, error) {
	raw, err := os.ReadFile(c.DockerPIDFile)
	if err != nil {
		return nil, err
	}

	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 1 {
		return nil, fmt.Errorf("invalid Docker PID")
	}

	proc := filepath.Join("/proc", strconv.Itoa(pid))

	exe, err := os.Readlink(filepath.Join(proc, "exe"))
	if err != nil {
		return nil, err
	}

	if exe != c.DockerBinary {
		return nil, fmt.Errorf(
			"unexpected Docker executable: %s", exe,
		)
	}

	info := &NamespaceInfo{
		DockerPID:  pid,
		Executable: exe,
	}

	for _, item := range []struct {
		path string
		dest *string
	}{
		{"/proc/1/ns/mnt", &info.HostMount},
		{"/proc/1/ns/net", &info.HostNetwork},
		{"/proc/self/ns/net", &info.SelfNetwork},
		{proc + "/ns/mnt", &info.DockerMount},
		{proc + "/ns/net", &info.DockerNetwork},
	} {
		value, err := os.Readlink(item.path)
		if err != nil {
			return nil, err
		}
		*item.dest = value
	}

	if info.SelfNetwork != info.HostNetwork {
		return nil, fmt.Errorf("netd must run in the Android network namespace")
	}

	if info.DockerNetwork == info.HostNetwork {
		return nil, fmt.Errorf("Docker network namespace is not isolated")
	}

	if info.DockerMount == info.HostMount {
		return nil, fmt.Errorf("Docker mount namespace is not isolated")
	}

	return info, nil
}
