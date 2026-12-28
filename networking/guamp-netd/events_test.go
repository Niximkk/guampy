package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func TestRelevantEvent(t *testing.T) {
	tests := []struct {
		kind   string
		action string
		want   bool
	}{
		{"container", "start", true},
		{"container", "die", true},
		{"container", "destroy", true},
		{"container", "restart", true},
		{"container", "update", true},
		{"network", "connect", true},
		{"network", "disconnect", true},
		{"network", "destroy", true},
		{"container", "exec_start", false},
		{"container", "health_status: healthy", false},
		{"image", "pull", false},
		{"volume", "create", false},
	}

	for _, tc := range tests {
		event := DockerEvent{
			Type:   tc.kind,
			Action: tc.action,
		}

		if RelevantEvent(event) != tc.want {
			t.Errorf(
				"unexpected classification: %s/%s",
				tc.kind, tc.action,
			)
		}
	}
}

func TestDockerEventStreaming(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "events.sock")

	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	mux := http.NewServeMux()

	mux.HandleFunc("/events", func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		var filters map[string][]string

		err := json.Unmarshal(
			[]byte(r.URL.Query().Get("filters")),
			&filters,
		)

		if err != nil || len(filters["type"]) != 2 {
			http.Error(w, "invalid filters", 400)
			return
		}

		w.Header().Set(
			"Content-Type",
			"application/json",
		)

		flusher := w.(http.Flusher)
		encoder := json.NewEncoder(w)

		flusher.Flush()

		// Longer than the ordinary client timeout.
		time.Sleep(300 * time.Millisecond)

		for _, event := range []DockerEvent{
			{Type: "image", Action: "pull"},
			{Type: "container", Action: "start"},
			{Type: "network", Action: "connect"},
		} {
			if err := encoder.Encode(event); err != nil {
				return
			}
			flusher.Flush()
		}

		<-r.Context().Done()
	})

	server := &http.Server{Handler: mux}

	go server.Serve(listener)
	defer server.Close()

	client := NewDockerClient(
		socket,
		100*time.Millisecond,
	)
	defer client.Close()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		3*time.Second,
	)
	defer cancel()

	var received []DockerEvent

	err = client.StreamEvents(
		ctx,
		func(event DockerEvent) error {
			received = append(received, event)

			if len(received) == 2 {
				cancel()
			}

			return nil
		},
	)

	if err == nil {
		t.Fatal("expected stream cancellation")
	}

	if len(received) != 2 {
		t.Fatalf(
			"expected 2 events, received %d",
			len(received),
		)
	}

	if received[0].Action != "start" ||
		received[1].Action != "connect" {
		t.Fatalf("unexpected events: %+v", received)
	}
}

func TestDockerEventReconnect(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "retry.sock")

	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	mux := http.NewServeMux()

	mux.HandleFunc("/events", func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		json.NewEncoder(w).Encode(DockerEvent{
			Type:   "container",
			Action: "start",
		})
	})

	server := &http.Server{Handler: mux}
	go server.Serve(listener)
	defer server.Close()

	client := NewDockerClient(socket, time.Second)
	defer client.Close()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	count := 0

	client.WatchEvents(ctx, func(event DockerEvent) error {
		count++

		if count == 2 {
			cancel()
		}

		return nil
	})

	if count != 2 {
		t.Fatalf("reconnect failed: count=%d", count)
	}
}
