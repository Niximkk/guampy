package main

import (
	"context"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func TestClassifyBinding(t *testing.T) {
	tests := map[string]string{
		"127.0.0.1":        "loopback",
		"127.0.0.2":        "loopback",
		"0.0.0.0":          "wildcard",
		"10.254.77.2":      "specific",
		"10.23.42.53":      "specific",
		"::":               "ipv6",
		"::1":              "ipv6",
		"::ffff:127.0.0.1": "ipv6",
		"":                 "unknown",
		"invalid":          "invalid",
		"224.0.0.1":        "unsupported",
	}

	for ip, expected := range tests {
		if result := ClassifyBinding(ip); result != expected {
			t.Errorf(
				"ip=%q got=%q expected=%q",
				ip, result, expected,
			)
		}
	}
}

func TestPublishedPorts(t *testing.T) {
	containers := []DockerContainer{
		{
			ID:    "running",
			Names: []string{"/web"},
			State: "running",
			Ports: []DockerPort{
				{
					IP:          "0.0.0.0",
					PrivatePort: 53,
					PublicPort:  53,
					Type:        "udp",
				},
				{
					IP:          "127.0.0.1",
					PrivatePort: 8080,
					PublicPort:  18095,
					Type:        "tcp",
				},
				{
					PrivatePort: 443,
					Type:        "tcp",
				},
				{
					IP:          "0.0.0.0",
					PrivatePort: 9000,
					PublicPort:  9000,
					Type:        "sctp",
				},
			},
		},
		{
			ID:    "stopped",
			State: "exited",
			Ports: []DockerPort{
				{
					IP:          "0.0.0.0",
					PrivatePort: 80,
					PublicPort:  80,
					Type:        "tcp",
				},
			},
		},
	}

	ports := PublishedPorts(containers)

	if len(ports) != 2 {
		t.Fatalf("unexpected bindings: %+v", ports)
	}

	if ports[0].Protocol != "udp" ||
		ports[0].Scope != "wildcard" {
		t.Fatalf("unexpected UDP binding: %+v", ports[0])
	}

	if ports[1].Protocol != "tcp" ||
		ports[1].Scope != "loopback" {
		t.Fatalf("unexpected TCP binding: %+v", ports[1])
	}
}

func TestDockerUnixSocket(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "docker.sock")

	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	mux := http.NewServeMux()

	mux.HandleFunc("/_ping", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("OK"))
	})

	mux.HandleFunc("/version", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{
			"Version":"27.5.1-guamp.3",
			"ApiVersion":"1.47",
			"Arch":"arm64"
		}`))
	})

	mux.HandleFunc("/containers/json", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("all") != "0" {
			http.Error(w, "unexpected query", 400)
			return
		}

		w.Write([]byte(`[{
			"Id":"test-container",
			"Names":["/test"],
			"State":"running",
			"Ports":[{
				"IP":"127.0.0.1",
				"PrivatePort":8080,
				"PublicPort":18095,
				"Type":"tcp"
			}]
		}]`))
	})

	server := &http.Server{Handler: mux}
	go server.Serve(listener)
	defer server.Close()

	client := NewDockerClient(socket, 2*time.Second)
	defer client.Close()

	ctx := context.Background()

	if err := client.Ping(ctx); err != nil {
		t.Fatal(err)
	}

	version, err := client.Version(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if version.APIVersion != "1.47" {
		t.Fatalf("unexpected API version: %+v", version)
	}

	containers, err := client.Containers(ctx)
	if err != nil {
		t.Fatal(err)
	}

	ports := PublishedPorts(containers)

	if len(ports) != 1 || ports[0].Scope != "loopback" {
		t.Fatalf("unexpected inventory: %+v", ports)
	}

	var invalid any

	if err := client.decode(ctx, "/missing", &invalid); err == nil {
		t.Fatal("HTTP error was ignored")
	}
}
