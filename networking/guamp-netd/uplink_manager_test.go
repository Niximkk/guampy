package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type testExecutor struct {
	calls        []string
	failOn       string
	failRollback bool
}

func (f *testExecutor) Run(
	_ context.Context,
	name string,
	args ...string,
) (string, error) {
	call := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, call)
	if strings.Contains(call, "-j -d link show dev guamp-host") {
		return `[{"ifindex":41,"iflink":40,"ifname":"guamp-host","mtu":1500,"linkinfo":{"info_kind":"veth"}}]`, nil
	}
	if strings.Contains(call, "-j addr show dev guamp-host") {
		return `[{"ifindex":41,"ifname":"guamp-host","addr_info":[]}]`, nil
	}

	if f.failOn != "" && strings.Contains(call, f.failOn) {
		return "", errors.New("injected command failure")
	}

	if f.failRollback && strings.Contains(call, "link del dev guamp-host") {
		return "", errors.New("injected rollback failure")
	}

	return "OK", nil
}

type testLinks struct {
	created   bool
	moved     bool
	adopted   bool
	createErr error
	moveErr   error
}

func (f *testLinks) DetectVethPair(context.Context, *NetworkBackend, *NetworkBackend, string, string) (bool, error) {
	return f.adopted, nil
}

func (f *testLinks) AcquireVethPair(_ context.Context, _ *NetworkBackend, _ *NetworkBackend, _ *os.File, _, _ string) (VethAcquisitionResult, error) {
	if f.adopted {
		return VethAcquisitionResult{State: VethAdopted}, nil
	}
	if f.createErr != nil {
		return VethAcquisitionResult{}, f.createErr
	}
	f.created = true
	return VethAcquisitionResult{State: VethCreated, HostIndex: 41, PeerIndex: 40, MTU: 1500}, nil
}

func (f *testLinks) CreateVethPair(host, guest string) error {
	if f.createErr != nil {
		return f.createErr
	}
	f.created = true
	return nil
}

func (f *testLinks) MoveLinkToNamespace(
	name string,
	namespace *os.File,
) error {
	if f.moveErr != nil {
		return f.moveErr
	}
	f.moved = true
	return nil
}

type testPinner struct {
	pin *PinnedNamespace
}

func (f *testPinner) Pin(_ *Config) (*PinnedNamespace, error) {
	return f.pin, nil
}

type testIdentity struct {
	calls  int
	failAt int
}

func (f *testIdentity) Verify(_ ProcessIdentity) error {
	f.calls++
	if f.failAt > 0 && f.calls == f.failAt {
		return errors.New("injected identity failure")
	}
	return nil
}

type testPrivilege struct {
	err error
}

func (f testPrivilege) Check() error {
	return f.err
}

type testUplinkPolicy struct {
	applyErr    error
	removeErr   error
	applyCalls  int
	removeCalls int
}

func (f *testUplinkPolicy) Apply(_ context.Context) error {
	f.applyCalls++
	return f.applyErr
}

func (f *testUplinkPolicy) Remove(_ context.Context) error {
	f.removeCalls++
	return f.removeErr
}

type testLinkInspector struct {
	report *LinkReport
	err    error
	calls  int
}

func (f *testLinkInspector) Inspect(
	_ context.Context,
) (*LinkReport, error) {
	f.calls++
	return f.report, f.err
}

func newTestManager(t *testing.T) (
	*UplinkManager,
	*testExecutor,
	*testLinks,
	*testIdentity,
) {
	t.Helper()

	baseDir := t.TempDir()
	cfg := &Config{
		Version:       1,
		BaseDir:       baseDir,
		DockerSocket:  filepath.Join(baseDir, "run", "docker.sock"),
		DockerPIDFile: filepath.Join(baseDir, "run", "dockerd.pid"),
		DockerBinary:  filepath.Join(baseDir, "bin", "dockerd"),
		BusyBox:       "/system/bin/busybox",
	}

	cfg.Uplink.Interface = "wlan0"
	cfg.Uplink.HostInterface = "guamp-host"
	cfg.Uplink.GuestInterface = "guamp-wan"
	cfg.Uplink.HostAddress = "10.254.77.1/30"
	cfg.Uplink.GuestAddress = "10.254.77.2/30"
	cfg.Uplink.OutboundPriority = 9000
	cfg.Uplink.InboundPriority = 9001
	cfg.Uplink.DisableIPv6 = true

	cfg.Firewall.ChainPrefix = "GUAMP"
	cfg.Firewall.LockTimeout = 5
	cfg.Firewall.AllowLAN = true
	cfg.Firewall.PreserveLoopback = true
	cfg.Firewall.ProtectHostPorts = true

	cfg.Reconcile.Interval = 5
	cfg.Reconcile.CommandTimeout = 15

	if err := cfg.Validate(); err != nil {
		t.Fatalf("invalid test configuration: %v", err)
	}

	file, err := os.CreateTemp(t.TempDir(), "netns-*")
	if err != nil {
		t.Fatal(err)
	}

	executor := &testExecutor{}
	links := &testLinks{}
	identity := &testIdentity{}

	pin := &PinnedNamespace{
		File: file,
		Identity: ProcessIdentity{
			PID:       123,
			StartTime: 456,
			Exe:       cfg.DockerBinary,
			MountNS:   "mnt:[123]",
			NetworkNS: "net:[456]",
		},
	}

	manager := &UplinkManager{
		Config:    cfg,
		Runner:    executor,
		Links:     links,
		Pinner:    &testPinner{pin: pin},
		Identity:  identity,
		Privilege: testPrivilege{},
		Policy:    &testUplinkPolicy{},
		Inspector: &testLinkInspector{report: &LinkReport{Valid: true}},
	}

	return manager, executor, links, identity
}

func TestUplinkManagerSetupSuccess(t *testing.T) {
	manager, executor, links, identity := newTestManager(t)

	if err := manager.Setup(context.Background()); err != nil {
		t.Fatalf("Setup failed: %v", err)
	}

	if !links.created || !links.moved {
		t.Fatal("VETH creation or movement missing")
	}

	if len(executor.calls) != 5 {
		t.Fatalf("expected 5 commands, got %d: %v",
			len(executor.calls), executor.calls)
	}

	if identity.calls < 5 {
		t.Fatalf("identity verification insufficient: %d", identity.calls)
	}

	for _, call := range executor.calls {
		if strings.Contains(call, "link del dev guamp-host") {
			t.Fatal("unexpected rollback after successful setup")
		}
	}
}

func TestUplinkManagerCreateFailure(t *testing.T) {
	manager, executor, links, _ := newTestManager(t)
	links.createErr = errors.New("create failure")

	err := manager.Setup(context.Background())
	if err == nil {
		t.Fatal("expected creation failure")
	}

	if len(executor.calls) != 0 {
		t.Fatalf("unexpected commands: %v", executor.calls)
	}
}

func TestUplinkManagerFailurePreservesAdoptedVeth(t *testing.T) {
	manager, executor, links, _ := newTestManager(t)
	links.adopted = true
	manager.Policy.(*testUplinkPolicy).applyErr = errors.New("policy failure")
	if err := manager.Setup(context.Background()); err == nil {
		t.Fatal("expected setup failure")
	}
	if links.created || links.moved {
		t.Fatal("adopted VETH was modified")
	}
	for _, call := range executor.calls {
		if strings.Contains(call, "link del dev guamp-host") {
			t.Fatalf("adopted VETH was deleted: %s", call)
		}
	}
}

func TestUplinkManagerMoveFailureRollsBack(t *testing.T) {
	manager, executor, links, _ := newTestManager(t)
	links.moveErr = errors.New("move failure")

	err := manager.Setup(context.Background())
	if err == nil {
		t.Fatal("expected movement failure")
	}

	if len(executor.calls) < 1 ||
		!strings.Contains(executor.calls[len(executor.calls)-1], "link del dev guamp-host") {
		t.Fatalf("rollback missing: %v", executor.calls)
	}
}

func TestUplinkManagerCommandFailuresRollback(t *testing.T) {
	tests := []struct {
		name string
		fail string
	}{
		{"host address", "addr replace 10.254.77.1/30"},
		{"host link", "link set dev guamp-host up"},
		{"guest address", "addr replace 10.254.77.2/30"},
		{"guest link", "link set dev guamp-wan up"},
		{"default route", "route replace default"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			manager, executor, _, _ := newTestManager(t)
			executor.failOn = test.fail

			err := manager.Setup(context.Background())
			if err == nil {
				t.Fatal("expected command failure")
			}

			last := executor.calls[len(executor.calls)-1]

			if !strings.Contains(last, "link del dev guamp-host") {
				t.Fatalf("rollback missing: %v", executor.calls)
			}
		})
	}
}

func TestUplinkManagerIdentityFailureRollsBack(t *testing.T) {
	manager, executor, _, identity := newTestManager(t)
	identity.failAt = 3

	err := manager.Setup(context.Background())
	if err == nil {
		t.Fatal("expected identity failure")
	}

	if len(executor.calls) < 1 ||
		!strings.Contains(executor.calls[len(executor.calls)-1], "link del dev guamp-host") {
		t.Fatalf("rollback missing: %v", executor.calls)
	}
}

func TestUplinkManagerRollbackFailure(t *testing.T) {
	manager, executor, _, _ := newTestManager(t)

	executor.failOn = "addr replace 10.254.77.1/30"
	executor.failRollback = true

	err := manager.Setup(context.Background())
	if err == nil {
		t.Fatal("expected combined failure")
	}

	if !strings.Contains(err.Error(), "rollback failed") {
		t.Fatalf("rollback error not reported: %v", err)
	}
	if !strings.Contains(err.Error(), "injected command failure") {
		t.Fatalf("original setup error was lost: %v", err)
	}
}

func TestUplinkManagerPrivilegeFailure(t *testing.T) {
	manager, executor, _, _ := newTestManager(t)
	manager.Privilege = testPrivilege{
		err: fmt.Errorf("permission denied"),
	}

	err := manager.Setup(context.Background())
	if err == nil {
		t.Fatal("expected privilege failure")
	}

	if len(executor.calls) != 0 {
		t.Fatalf("commands executed without privilege: %v", executor.calls)
	}
}

func TestUplinkManagerClosesNamespaceOnSuccess(t *testing.T) {
	manager, _, _, _ := newTestManager(t)
	pinner := manager.Pinner.(*testPinner)
	file := pinner.pin.File

	if err := manager.Setup(context.Background()); err != nil {
		t.Fatal(err)
	}

	if _, err := file.Stat(); err == nil {
		t.Fatal("namespace descriptor is still open")
	}
}

func TestUplinkManagerClosesNamespaceOnFailure(t *testing.T) {
	manager, executor, _, _ := newTestManager(t)
	pinner := manager.Pinner.(*testPinner)
	file := pinner.pin.File

	executor.failOn = "addr replace 10.254.77.1/30"

	if err := manager.Setup(context.Background()); err == nil {
		t.Fatal("expected setup failure")
	}

	if _, err := file.Stat(); err == nil {
		t.Fatal("namespace descriptor is still open")
	}
}

func TestUplinkManagerAppliesPolicy(t *testing.T) {
	manager, _, _, _ := newTestManager(t)
	policy := manager.Policy.(*testUplinkPolicy)

	if err := manager.Setup(context.Background()); err != nil {
		t.Fatal(err)
	}

	if policy.applyCalls != 1 {
		t.Fatalf("expected one policy application, got %d", policy.applyCalls)
	}

	if policy.removeCalls != 0 {
		t.Fatalf("unexpected policy removal: %d", policy.removeCalls)
	}
}

func TestUplinkManagerRemovesPolicyOnFailure(t *testing.T) {
	manager, executor, _, _ := newTestManager(t)
	policy := manager.Policy.(*testUplinkPolicy)

	policy.applyErr = fmt.Errorf("injected policy failure")

	if err := manager.Setup(context.Background()); err == nil {
		t.Fatal("expected policy application failure")
	}

	if policy.removeCalls != 1 {
		t.Fatalf("expected one policy rollback, got %d", policy.removeCalls)
	}

	last := executor.calls[len(executor.calls)-1]
	if !strings.Contains(last, "link del dev guamp-host") {
		t.Fatalf("VETH rollback missing: %v", executor.calls)
	}
}

func TestUplinkManagerRejectsInvalidInspection(t *testing.T) {
	manager, executor, _, _ := newTestManager(t)

	inspector := &testLinkInspector{
		report: &LinkReport{
			Valid:  false,
			Issues: []string{"guest gateway mismatch"},
		},
	}
	manager.Inspector = inspector

	err := manager.Setup(context.Background())
	if err == nil {
		t.Fatal("expected inspection failure")
	}

	if inspector.calls != 1 {
		t.Fatalf("expected one inspection, got %d", inspector.calls)
	}

	if !strings.Contains(err.Error(), "guest gateway mismatch") {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(strings.Join(executor.calls, "\\n"), "link del dev guamp-host") {
		t.Fatal("expected VETH rollback")
	}
}

func TestUplinkManagerInspectionErrorRollsBack(t *testing.T) {
	manager, executor, _, _ := newTestManager(t)

	manager.Inspector = &testLinkInspector{
		err: errors.New("injected inspection failure"),
	}

	err := manager.Setup(context.Background())
	if err == nil {
		t.Fatal("expected inspection error")
	}

	if !strings.Contains(err.Error(), "injected inspection failure") {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(strings.Join(executor.calls, "\\n"), "link del dev guamp-host") {
		t.Fatal("expected VETH rollback")
	}
}

func TestUplinkManagerInspectsBeforeCommit(t *testing.T) {
	manager, executor, _, _ := newTestManager(t)

	inspector := &testLinkInspector{
		report: &LinkReport{Valid: true},
	}
	manager.Inspector = inspector

	if err := manager.Setup(context.Background()); err != nil {
		t.Fatal(err)
	}

	if inspector.calls != 1 {
		t.Fatalf("expected one inspection, got %d", inspector.calls)
	}

	for _, call := range executor.calls {
		if strings.Contains(call, "link del dev guamp-host") {
			t.Fatal("unexpected rollback after successful inspection")
		}
	}
}
