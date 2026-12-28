package main

import (
	"context"
	"reflect"
	"testing"
)

type fakeExecutor struct {
	name string
	args []string
}

func (f *fakeExecutor) Run(
	_ context.Context,
	name string,
	args ...string,
) (string, error) {
	f.name = name
	f.args = append([]string(nil), args...)
	return "OK", nil
}

func TestHostBackend(t *testing.T) {
	fake := &fakeExecutor{}
	backend := NewHostNetworkBackend(fake)

	out, err := backend.Run(
		context.Background(),
		"ip",
		"link",
		"show",
	)

	if err != nil || out != "OK" {
		t.Fatalf("unexpected result: %q %v", out, err)
	}

	if fake.name != "ip" {
		t.Fatalf("unexpected command: %s", fake.name)
	}

	if !reflect.DeepEqual(fake.args, []string{"link", "show"}) {
		t.Fatalf("unexpected arguments: %v", fake.args)
	}
}

func TestNamespaceBackend(t *testing.T) {
	fake := &fakeExecutor{}

	backend, err := NewNamespaceNetworkBackend(
		fake,
		"/proc/123/fd/9",
		"/system/bin/busybox",
	)
	if err != nil {
		t.Fatal(err)
	}

	_, err = backend.Run(
		context.Background(),
		"ip",
		"link",
		"show",
	)
	if err != nil {
		t.Fatal(err)
	}

	expected := []string{
		"nsenter",
		"-n/proc/123/fd/9",
		"ip",
		"link",
		"show",
	}

	if fake.name != "/system/bin/busybox" {
		t.Fatalf("unexpected executable: %s", fake.name)
	}

	if !reflect.DeepEqual(fake.args, expected) {
		t.Fatalf("unexpected arguments:\n%v\nexpected:\n%v", fake.args, expected)
	}
}

func TestNamespaceBackendRejectsInvalidPaths(t *testing.T) {
	fake := &fakeExecutor{}

	tests := []struct {
		path    string
		busybox string
	}{
		{"/tmp/netns", "/system/bin/busybox"},
		{"/proc/123/ns/net", "/system/bin/busybox"},
		{"/proc/123/fd/9", "busybox"},
	}

	for _, test := range tests {
		_, err := NewNamespaceNetworkBackend(
			fake,
			test.path,
			test.busybox,
		)

		if err == nil {
			t.Errorf("expected rejection: %+v", test)
		}
	}
}

func TestIdentityCheckedExecutorValidatesBeforeAndAfterCommand(t *testing.T) {
	fake := &fakeExecutor{}
	identity := &testIdentity{failAt: 2}
	guard := identityCheckedExecutor{runner: fake, verifier: identity, expected: ProcessIdentity{PID: 7}}
	_, err := guard.Run(context.Background(), "ip", "link", "show")
	if err == nil {
		t.Fatal("expected post-command identity failure")
	}
	if fake.name != "ip" {
		t.Fatal("command did not run between identity checks")
	}
	if identity.calls != 2 {
		t.Fatalf("expected two identity checks, got %d", identity.calls)
	}
}

func TestIdentityCheckedExecutorBlocksCommandForStaleIdentity(t *testing.T) {
	fake := &fakeExecutor{}
	identity := &testIdentity{failAt: 1}
	guard := identityCheckedExecutor{runner: fake, verifier: identity, expected: ProcessIdentity{PID: 7}}
	if _, err := guard.Run(context.Background(), "ip", "link", "show"); err == nil {
		t.Fatal("expected stale identity rejection")
	}
	if fake.name != "" {
		t.Fatal("command ran after identity check failed")
	}
}
