package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type DockerClient struct {
	http              *http.Client
	routeMu           sync.Mutex
	lastRouteIdentity string
	wlanPrefixes      func() ([]netip.Prefix, error)
	tailscaleRoutes   TailscaleRoutesConfig
	hostServices      []HostServicePublication
}

type DockerVersion struct {
	Version       string `json:"Version"`
	APIVersion    string `json:"ApiVersion"`
	MinAPIVersion string `json:"MinAPIVersion"`
	Arch          string `json:"Arch"`
	KernelVersion string `json:"KernelVersion"`
}

type DockerNetworkResource struct {
	Name string `json:"Name"`
	IPAM struct {
		Config []struct {
			Subnet string `json:"Subnet"`
		} `json:"Config"`
	} `json:"IPAM"`
}

type DockerPort struct {
	IP          string `json:"IP"`
	PrivatePort uint16 `json:"PrivatePort"`
	PublicPort  uint16 `json:"PublicPort"`
	Type        string `json:"Type"`
}

type dockerContainerInspection struct {
	ID    string `json:"Id"`
	State struct {
		Running bool `json:"Running"`
		PID     int  `json:"Pid"`
	} `json:"State"`
	Config struct {
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
	NetworkSettings struct {
		Networks map[string]struct {
			IPAddress string `json:"IPAddress"`
		} `json:"Networks"`
	} `json:"NetworkSettings"`
}

type DockerContainer struct {
	ID     string            `json:"Id"`
	Names  []string          `json:"Names"`
	Image  string            `json:"Image"`
	State  string            `json:"State"`
	Status string            `json:"Status"`
	Ports  []DockerPort      `json:"Ports"`
	Labels map[string]string `json:"Labels"`
}

type PortBinding struct {
	ContainerID   string `json:"container_id"`
	ContainerName string `json:"container_name"`
	HostIP        string `json:"host_ip"`
	HostPort      uint16 `json:"host_port"`
	ContainerPort uint16 `json:"container_port"`
	Protocol      string `json:"protocol"`
	Scope         string `json:"scope"`
}

func NewDockerClient(socket string, timeout time.Duration) *DockerClient {
	dialer := &net.Dialer{Timeout: timeout}

	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socket)
		},
		DisableCompression: true,
		MaxIdleConns:       4,
		IdleConnTimeout:    30 * time.Second,
	}

	return &DockerClient{
		http: &http.Client{
			Transport: transport,
			Timeout:   timeout,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		wlanPrefixes: func() ([]netip.Prefix, error) { return localInterfacePrefixes("wlan0") },
	}
}

func (d *DockerClient) Close() {
	d.http.CloseIdleConnections()
}

func (d *DockerClient) get(
	ctx context.Context,
	path string,
) (*http.Response, error) {
	req, err := http.NewRequestWithContext(
		ctx, http.MethodGet, "http://docker"+path, nil,
	)
	if err != nil {
		return nil, err
	}

	resp, err := d.http.Do(req)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()

		body, _ := io.ReadAll(
			io.LimitReader(resp.Body, 4096),
		)

		return nil, fmt.Errorf(
			"Docker API %s: HTTP %d: %s",
			path, resp.StatusCode, body,
		)
	}

	return resp, nil
}

func (d *DockerClient) Ping(ctx context.Context) error {
	resp, err := d.get(ctx, "/_ping")
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1024))
	if err != nil {
		return err
	}

	if string(body) != "OK" {
		return fmt.Errorf("unexpected Docker ping: %q", body)
	}

	return nil
}

func (d *DockerClient) decode(
	ctx context.Context,
	path string,
	dest any,
) error {
	resp, err := d.get(ctx, path)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	return json.NewDecoder(
		io.LimitReader(resp.Body, 16<<20),
	).Decode(dest)
}

func (d *DockerClient) Version(
	ctx context.Context,
) (*DockerVersion, error) {
	var result DockerVersion

	if err := d.decode(ctx, "/version", &result); err != nil {
		return nil, err
	}

	return &result, nil
}

func (d *DockerClient) Containers(
	ctx context.Context,
) ([]DockerContainer, error) {
	var result []DockerContainer

	if err := d.decode(
		ctx, "/containers/json?all=0", &result,
	); err != nil {
		return nil, err
	}

	return result, nil
}

func (d *DockerClient) LANSubnetConflicts(ctx context.Context) ([]string, error) {
	lan, err := localInterfacePrefixes("wlan0")
	if err != nil {
		return nil, err
	}
	if len(lan) == 0 {
		return nil, nil
	}
	var networks []DockerNetworkResource
	if err := d.decode(ctx, "/networks", &networks); err != nil {
		return nil, err
	}
	var conflicts []string
	for _, network := range networks {
		for _, config := range network.IPAM.Config {
			subnet, err := netip.ParsePrefix(config.Subnet)
			if err != nil || !subnet.Addr().Is4() {
				continue
			}
			for _, lanPrefix := range lan {
				if subnet.Masked().Overlaps(lanPrefix.Masked()) {
					conflicts = append(conflicts, fmt.Sprintf("LAN %s overlaps Docker network %q %s", lanPrefix, network.Name, subnet))
				}
			}
		}
	}
	sort.Strings(conflicts)
	return conflicts, nil
}

func localInterfacePrefixes(name string) ([]netip.Prefix, error) {
	if name != "wlan0" {
		return nil, fmt.Errorf("LAN conflict inspection is restricted to wlan0")
	}
	iface, err := net.InterfaceByName(name)
	if err != nil {
		if strings.Contains(err.Error(), "no such network interface") {
			return nil, nil
		}
		return nil, err
	}
	items, err := iface.Addrs()
	if err != nil {
		return nil, err
	}
	var prefixes []netip.Prefix
	for _, item := range items {
		prefix, err := netip.ParsePrefix(item.String())
		if err != nil || !prefix.Addr().Is4() || !prefix.Addr().IsPrivate() {
			continue
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes, nil
}

func LANSubnetConflicts(lan, docker []netip.Prefix) []string {
	var conflicts []string
	for _, lanPrefix := range lan {
		for _, subnet := range docker {
			if lanPrefix.Addr().Is4() && subnet.Addr().Is4() && lanPrefix.Masked().Overlaps(subnet.Masked()) {
				conflicts = append(conflicts, lanPrefix.String()+" overlaps "+subnet.String())
			}
		}
	}
	sort.Strings(conflicts)
	return conflicts
}

func (d *DockerClient) PublishedTargets(ctx context.Context) ([]PublishedTarget, error) {
	containers, err := d.Containers(ctx)
	if err != nil {
		return nil, err
	}
	var tailscalePID int
	var tailscaleNS string
	providerCount := 0
	for _, container := range containers {
		if container.State != "running" {
			continue
		}
		if container.Labels[GUAMPNetworkNamespaceLabel] != "tailscale0" {
			continue
		}
		providerCount++
		if providerCount > 1 {
			continue
		}
		identity, inspectErr := d.inspectContainer(ctx, container.ID)
		if inspectErr != nil {
			return nil, inspectErr
		}
		if identity.State.Running && identity.State.PID > 1 {
			process, processErr := ReadProcessIdentity(identity.State.PID)
			if processErr == nil {
				tailscalePID, tailscaleNS = process.PID, process.NetworkNS
			}
		}
	}
	if providerCount != 1 {
		tailscalePID, tailscaleNS = 0, ""
	}
	var targets []PublishedTarget
	allocations := make(map[string]string)
	for _, container := range containers {
		if container.State != "running" {
			continue
		}
		ports := PublishedPorts([]DockerContainer{container})
		_, hasNativeTCPLabel := container.Labels[GUAMPTCPPublishLabel]
		_, hasNativeUDPLabel := container.Labels[GUAMPUDPPublishLabel]
		_, hasInterfaceTCPLabel := container.Labels[GUAMPTCPInterfacePublishLabel]
		_, hasInterfaceUDPLabel := container.Labels[GUAMPUDPInterfacePublishLabel]
		if len(ports) == 0 && !hasNativeTCPLabel && !hasNativeUDPLabel && !hasInterfaceTCPLabel && !hasInterfaceUDPLabel {
			continue
		}
		inspection, err := d.inspectContainer(ctx, container.ID)
		if err != nil {
			return nil, err
		}
		if !inspection.State.Running {
			continue
		}
		addresses := make([]string, 0, len(inspection.NetworkSettings.Networks))
		seen := make(map[string]bool)
		for _, network := range inspection.NetworkSettings.Networks {
			addr, err := netip.ParseAddr(network.IPAddress)
			if err != nil || !addr.Is4() || addr.IsUnspecified() || addr.IsMulticast() {
				continue
			}
			value := addr.String()
			if !seen[value] {
				seen[value] = true
				addresses = append(addresses, value)
			}
		}
		if len(addresses) == 0 {
			return nil, fmt.Errorf("running container %s has no usable IPv4 address", container.ID)
		}
		sort.Strings(addresses)
		for _, port := range ports {
			targets = append(targets, PublishedTarget{
				HostIP: port.HostIP, HostPort: port.HostPort,
				ContainerIPs: addresses, ContainerPort: port.ContainerPort,
				Protocol: port.Protocol,
			})
			if tailscalePID > 1 && tailscaleNS != "" && isWildcardDockerBind(port.HostIP) {
				key := "interface:tailscale0:" + strconv.Itoa(int(port.HostPort)) + "/" + strings.ToLower(port.Protocol)
				if previous, duplicate := allocations[key]; duplicate {
					return nil, fmt.Errorf("duplicate published %s allocation %s declared by containers %s and %s", port.Protocol, key, previous, container.ID)
				}
				allocations[key] = container.ID
				targets = append(targets, PublishedTarget{
					HostInterface: "tailscale0", NetworkPID: tailscalePID, NetworkNS: tailscaleNS,
					AutoTailscale: true,
					HostPort:      port.HostPort, ContainerIPs: addresses,
					ContainerPort: port.ContainerPort, Protocol: port.Protocol,
				})
			}
		}
		for label, protocol := range map[string]string{
			GUAMPTCPPublishLabel: "tcp",
			GUAMPUDPPublishLabel: "udp",
		} {
			value, exists := inspection.Config.Labels[label]
			if !exists {
				continue
			}
			declarations, err := ParseGUAMPDeclarations(value, protocol)
			if err != nil {
				return nil, fmt.Errorf("container %s label %s: %w", container.ID, label, err)
			}
			for _, declaration := range declarations {
				target := PublishedTarget{
					HostIP: declaration.HostIP, HostPort: declaration.HostPort,
					ContainerIPs: addresses, ContainerPort: declaration.ContainerPort,
					Protocol: protocol,
				}
				key := target.HostIP + ":" + strconv.Itoa(int(target.HostPort)) + "/" + protocol
				if previous, duplicate := allocations[key]; duplicate {
					return nil, fmt.Errorf("duplicate published %s allocation %s declared by containers %s and %s", protocol, key, previous, container.ID)
				}
				allocations[key] = container.ID
				targets = append(targets, target)
			}
		}
		for label, protocol := range map[string]string{
			GUAMPTCPInterfacePublishLabel: "tcp",
			GUAMPUDPInterfacePublishLabel: "udp",
		} {
			value, exists := inspection.Config.Labels[label]
			if !exists {
				continue
			}
			declarations, err := ParseGUAMPInterfaceDeclarations(value, protocol)
			if err != nil {
				return nil, fmt.Errorf("container %s label %s: %w", container.ID, label, err)
			}
			for _, declaration := range declarations {
				target := PublishedTarget{
					HostInterface: declaration.HostInterface,
					NetworkPID:    tailscalePIDIf(declaration.HostInterface, tailscalePID),
					NetworkNS:     tailscaleNSIf(declaration.HostInterface, tailscaleNS),
					HostPort:      declaration.HostPort,
					ContainerIPs:  addresses,
					ContainerPort: declaration.ContainerPort,
					Protocol:      protocol,
				}
				key := "interface:" + declaration.HostInterface + ":" + strconv.Itoa(int(target.HostPort)) + "/" + protocol
				if previous, duplicate := allocations[key]; duplicate {
					return nil, fmt.Errorf("duplicate published %s allocation %s declared by containers %s and %s", protocol, key, previous, container.ID)
				}
				allocations[key] = container.ID
				targets = append(targets, target)
			}
		}
	}
	if len(d.hostServices) > 0 {
		listenerPID, listenerNS := 0, ""
		publish := providerCount == 1 && tailscalePID > 1 && tailscaleNS != ""
		if publish {
			listenerPID, listenerNS = tailscalePID, tailscaleNS
		} else if providerCount == 0 {
			addresses, addressErr := localInterfaceAddresses("tailscale0")
			publish = addressErr == nil && len(addresses) > 0
		}
		if publish {
			host, hostErr := ReadProcessIdentity(os.Getpid())
			if hostErr == nil && host.NetworkNS != "" {
				for _, service := range d.hostServices {
					key := "interface:" + service.Interface + ":" + strconv.Itoa(int(service.HostPort)) + "/" + service.Protocol
					if previous, duplicate := allocations[key]; duplicate {
						return nil, fmt.Errorf("duplicate published %s allocation %s declared by host service and %s", service.Protocol, key, previous)
					}
					allocations[key] = "host service"
					targets = append(targets, PublishedTarget{
						HostInterface: service.Interface,
						NetworkPID:    listenerPID,
						NetworkNS:     listenerNS,
						HostPort:      service.HostPort,
						Protocol:      service.Protocol,
						TargetAddress: net.JoinHostPort(service.TargetHost, strconv.Itoa(int(service.TargetPort))),
						TargetNetPID:  host.PID,
						TargetNetNS:   host.NetworkNS,
					})
				}
			}
		}
	}
	// Docker's port list and native labels are independent sources. Reject
	// same-protocol collisions here; TCP and UDP may intentionally share a tuple.
	seen := make(map[string]string)
	for _, target := range targets {
		protocol := strings.ToLower(target.Protocol)
		if protocol != "tcp" && protocol != "udp" {
			continue
		}
		if target.HostInterface != "" {
			continue
		}
		addr, err := netip.ParseAddr(target.HostIP)
		if err != nil || !addr.Is4() || addr.IsUnspecified() {
			continue
		}
		key := addr.String() + ":" + strconv.Itoa(int(target.HostPort)) + "/" + protocol
		if previous, exists := seen[key]; exists {
			return nil, fmt.Errorf("duplicate published %s allocation %s declared by container %s and Docker port mapping", protocol, key, previous)
		}
		seen[key] = "container/Docker binding"
	}
	return targets, nil
}

func (d *DockerClient) ReconcileTailscaleRoutes(ctx context.Context) error {
	containers, err := d.Containers(ctx)
	if err != nil {
		return err
	}
	var provider *DockerContainer
	for index := range containers {
		container := &containers[index]
		if container.State != "running" || container.Labels[GUAMPNetworkNamespaceLabel] != "tailscale0" {
			continue
		}
		if provider != nil {
			return fmt.Errorf("multiple Tailscale network namespace providers are running")
		}
		provider = container
	}
	d.routeMu.Lock()
	defer d.routeMu.Unlock()
	if provider == nil {
		d.lastRouteIdentity = ""
		return nil
	}
	var prefixes []netip.Prefix
	if d.tailscaleRoutes.Mode != "manual" {
		prefixesFn := d.wlanPrefixes
		if prefixesFn == nil {
			prefixesFn = func() ([]netip.Prefix, error) { return localInterfacePrefixes("wlan0") }
		}
		prefixes, err = prefixesFn()
		if err != nil {
			return fmt.Errorf("inspect wlan0 prefixes for Tailscale routes: %w", err)
		}
	}
	routes, err := desiredTailscaleRoutes(d.tailscaleRoutes, prefixes)
	if err != nil {
		return err
	}
	identity := provider.ID + "|" + strings.Join(routes, ",")
	if identity != d.lastRouteIdentity {
		if err := d.exec(ctx, provider.ID, "tailscale", "set", "--advertise-exit-node", "--advertise-routes="+strings.Join(routes, ",")); err != nil {
			return fmt.Errorf("update Tailscale WLAN routes to %q: %w", routes, err)
		}
		d.lastRouteIdentity = identity
		fmt.Printf("TAILSCALE_WLAN_ROUTES_RECONCILED container=%s routes=%s\n", provider.ID, strings.Join(routes, ","))
	}
	return nil
}

func desiredTailscaleRoutes(config TailscaleRoutesConfig, wlanPrefixes []netip.Prefix) ([]string, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	mode := config.Mode
	if mode == "" {
		mode = "automatic"
	}
	routes := make([]string, 0, len(wlanPrefixes))
	if mode == "manual" {
		routes = append(routes, config.Subnets...)
	} else {
		for _, prefix := range wlanPrefixes {
			if prefix.Addr().Is4() && prefix.Addr().IsPrivate() {
				routes = append(routes, prefix.Masked().String())
			}
		}
	}
	sort.Strings(routes)
	return uniqueStrings(routes), nil
}

func uniqueStrings(values []string) []string {
	if len(values) < 2 {
		return values
	}
	result := values[:1]
	for _, value := range values[1:] {
		if value != result[len(result)-1] {
			result = append(result, value)
		}
	}
	return result
}

func (d *DockerClient) exec(ctx context.Context, containerID string, command ...string) error {
	requestBody, err := json.Marshal(struct {
		Cmd          []string `json:"Cmd"`
		AttachStdout bool     `json:"AttachStdout"`
		AttachStderr bool     `json:"AttachStderr"`
		Tty          bool     `json:"Tty"`
	}{Cmd: command, AttachStdout: true, AttachStderr: true})
	if err != nil {
		return err
	}
	path := "/containers/" + url.PathEscape(containerID) + "/exec"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://docker"+path, bytes.NewReader(requestBody))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := d.http.Do(request)
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		_ = response.Body.Close()
		return fmt.Errorf("Docker API %s: HTTP %d: %s", path, response.StatusCode, body)
	}
	var created struct {
		ID string `json:"Id"`
	}
	err = json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&created)
	_ = response.Body.Close()
	if err != nil {
		return err
	}
	if created.ID == "" || strings.ContainsAny(created.ID, "/?#") {
		return fmt.Errorf("Docker returned invalid exec ID")
	}
	startPath := "/exec/" + url.PathEscape(created.ID) + "/start"
	startRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://docker"+startPath, bytes.NewReader([]byte(`{"Detach":false,"Tty":false}`)))
	if err != nil {
		return err
	}
	startRequest.Header.Set("Content-Type", "application/json")
	startResponse, err := d.http.Do(startRequest)
	if err != nil {
		return err
	}
	if startResponse.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(startResponse.Body, 4096))
		_ = startResponse.Body.Close()
		return fmt.Errorf("Docker API %s: HTTP %d: %s", startPath, startResponse.StatusCode, body)
	}
	output, readErr := io.ReadAll(io.LimitReader(startResponse.Body, 1<<20))
	_ = startResponse.Body.Close()
	if readErr != nil {
		return readErr
	}
	var state struct {
		ExitCode *int `json:"ExitCode"`
	}
	if err := d.decode(ctx, "/exec/"+url.PathEscape(created.ID)+"/json", &state); err != nil {
		return err
	}
	if state.ExitCode == nil || *state.ExitCode != 0 {
		return fmt.Errorf("Tailscale command exited with status %v: %s", state.ExitCode, decodeDockerExecOutput(output))
	}
	return nil
}

func decodeDockerExecOutput(data []byte) string {
	var output bytes.Buffer
	for len(data) >= 8 && data[0] >= 1 && data[0] <= 2 {
		length := int(data[4])<<24 | int(data[5])<<16 | int(data[6])<<8 | int(data[7])
		if length < 0 || len(data) < 8+length {
			return string(data)
		}
		_, _ = output.Write(data[8 : 8+length])
		data = data[8+length:]
	}
	if output.Len() == 0 {
		return string(data)
	}
	return output.String()
}

func (d *DockerClient) inspectContainer(ctx context.Context, id string) (dockerContainerInspection, error) {
	var inspection dockerContainerInspection
	if id == "" || strings.ContainsAny(id, "/?#") {
		return inspection, fmt.Errorf("Docker returned invalid container ID")
	}
	if err := d.decode(ctx, "/containers/"+url.PathEscape(id)+"/json", &inspection); err != nil {
		return inspection, err
	}
	if inspection.ID != id {
		return inspection, fmt.Errorf("Docker inspection identity mismatch for container %s", id)
	}
	return inspection, nil
}

func tailscalePIDIf(iface string, pid int) int {
	if iface == "tailscale0" {
		return pid
	}
	return 0
}

func tailscaleNSIf(iface, ns string) string {
	if iface == "tailscale0" {
		return ns
	}
	return ""
}

func isWildcardDockerBind(raw string) bool {
	if raw == "" {
		return true
	}
	addr, err := netip.ParseAddr(raw)
	return err == nil && addr.IsUnspecified()
}

func ClassifyBinding(ip string) string {
	if ip == "" {
		return "unknown"
	}

	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return "invalid"
	}

	if !addr.Is4() {
		return "ipv6"
	}

	if addr.IsLoopback() {
		return "loopback"
	}

	if addr.IsUnspecified() {
		return "wildcard"
	}

	if addr.IsGlobalUnicast() {
		return "specific"
	}

	return "unsupported"
}

func PublishedPorts(containers []DockerContainer) []PortBinding {
	result := make([]PortBinding, 0)

	for _, container := range containers {
		if container.State != "running" {
			continue
		}

		name := container.ID

		if len(container.Names) > 0 {
			name = container.Names[0]
		}

		for _, port := range container.Ports {
			if port.PublicPort == 0 || port.PrivatePort == 0 {
				continue
			}

			if port.Type != "tcp" && port.Type != "udp" {
				continue
			}

			result = append(result, PortBinding{
				ContainerID:   container.ID,
				ContainerName: name,
				HostIP:        port.IP,
				HostPort:      port.PublicPort,
				ContainerPort: port.PrivatePort,
				Protocol:      port.Type,
				Scope:         ClassifyBinding(port.IP),
			})
		}
	}

	sort.Slice(result, func(i, j int) bool {
		a, b := result[i], result[j]

		if a.HostPort != b.HostPort {
			return a.HostPort < b.HostPort
		}

		if a.Protocol != b.Protocol {
			return a.Protocol < b.Protocol
		}

		if a.HostIP != b.HostIP {
			return a.HostIP < b.HostIP
		}

		return a.ContainerID < b.ContainerID
	})

	return result
}

func DockerInventory(ctx context.Context, cfg *Config) error {
	client := NewDockerClient(
		cfg.DockerSocket,
		time.Duration(cfg.Reconcile.CommandTimeout)*time.Second,
	)
	defer client.Close()

	if err := client.Ping(ctx); err != nil {
		return err
	}

	fmt.Println("DOCKER_API_PING_OK")

	version, err := client.Version(ctx)
	if err != nil {
		return err
	}

	fmt.Printf("DOCKER_VERSION=%s\n", version.Version)
	fmt.Printf("DOCKER_API_VERSION=%s\n", version.APIVersion)
	fmt.Printf("DOCKER_MIN_API=%s\n", version.MinAPIVersion)
	fmt.Printf("DOCKER_ARCH=%s\n", version.Arch)
	fmt.Printf("DOCKER_KERNEL=%s\n", version.KernelVersion)

	containers, err := client.Containers(ctx)
	if err != nil {
		return err
	}

	fmt.Printf("RUNNING_CONTAINERS=%d\n", len(containers))

	for _, c := range containers {
		fmt.Printf(
			"CONTAINER id=%s names=%v image=%s state=%s\n",
			c.ID, c.Names, c.Image, c.State,
		)
	}

	bindings := PublishedPorts(containers)

	fmt.Printf("PUBLISHED_BINDINGS=%d\n", len(bindings))

	for _, binding := range bindings {
		fmt.Printf(
			"BINDING container=%s address=%s protocol=%s target=%d scope=%s\n",
			binding.ContainerName,
			net.JoinHostPort(
				binding.HostIP,
				strconv.Itoa(int(binding.HostPort)),
			),
			binding.Protocol,
			binding.ContainerPort,
			binding.Scope,
		)
	}

	fmt.Println("DOCKER_API_INVENTORY_OK")

	return nil
}
