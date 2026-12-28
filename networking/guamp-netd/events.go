package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

type DockerEvent struct {
	Type   string `json:"Type"`
	Action string `json:"Action"`

	Actor struct {
		ID         string            `json:"ID"`
		Attributes map[string]string `json:"Attributes"`
	} `json:"Actor"`

	Time     int64 `json:"time"`
	TimeNano int64 `json:"timeNano"`
}

func RelevantEvent(event DockerEvent) bool {
	switch event.Type {
	case "container":
		switch event.Action {
		case "create", "start", "stop", "die",
			"destroy", "restart", "update",
			"pause", "unpause", "rename", "kill":
			return true
		}

	case "network":
		switch event.Action {
		case "create", "destroy", "connect",
			"disconnect", "remove", "update":
			return true
		}
	}

	return false
}

func (d *DockerClient) StreamEvents(
	ctx context.Context,
	handler func(DockerEvent) error,
) error {
	filters, err := json.Marshal(map[string][]string{
		"type": {"container", "network"},
	})
	if err != nil {
		return err
	}

	query := url.Values{}
	query.Set("filters", string(filters))

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		"http://docker/events?"+query.Encode(),
		nil,
	)
	if err != nil {
		return err
	}

	// Streaming must not inherit the regular HTTP timeout.
	client := &http.Client{
		Transport:     d.http.Transport,
		CheckRedirect: d.http.CheckRedirect,
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf(
			"Docker events: HTTP %d",
			resp.StatusCode,
		)
	}

	fmt.Println("DOCKER_EVENT_STREAM_CONNECTED")

	decoder := json.NewDecoder(resp.Body)

	for {
		var event DockerEvent

		if err := decoder.Decode(&event); err != nil {
			return err
		}

		if RelevantEvent(event) {
			if err := handler(event); err != nil {
				return err
			}
		}
	}
}

func (d *DockerClient) WatchEvents(
	ctx context.Context,
	handler func(DockerEvent) error,
) error {
	delay := time.Second

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		started := time.Now()

		err := d.StreamEvents(ctx, handler)

		if ctx.Err() != nil {
			return ctx.Err()
		}

		if time.Since(started) >= 30*time.Second {
			delay = time.Second
		}

		fmt.Printf(
			"DOCKER_EVENT_STREAM_DISCONNECTED error=%v retry=%s\n",
			err, delay,
		)

		timer := time.NewTimer(delay)

		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()

		case <-timer.C:
		}

		delay *= 2

		if delay > 30*time.Second {
			delay = 30 * time.Second
		}
	}
}

func DockerWatch(ctx context.Context, cfg *Config) error {
	client := NewDockerClient(
		cfg.DockerSocket,
		time.Duration(cfg.Reconcile.CommandTimeout)*time.Second,
	)
	defer client.Close()

	if err := client.Ping(ctx); err != nil {
		return err
	}

	fmt.Println("DOCKER_EVENT_WATCH_READY")

	return client.WatchEvents(
		ctx,
		func(event DockerEvent) error {
			fmt.Printf(
				"EVENT type=%s action=%s id=%s name=%q time=%d\n",
				event.Type,
				event.Action,
				event.Actor.ID,
				event.Actor.Attributes["name"],
				event.TimeNano,
			)

			return nil
		},
	)
}
