package main

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

type Runner struct {
	Timeout time.Duration
}

func (r Runner) Run(
	ctx context.Context,
	name string,
	args ...string,
) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 2 * time.Second

	output, err := cmd.CombinedOutput()
	result := strings.TrimSpace(string(output))

	if ctx.Err() != nil {
		return result, fmt.Errorf(
			"%s: %w", name, ctx.Err(),
		)
	}

	if err != nil {
		return result, fmt.Errorf(
			"%s %q: %w: %s",
			name, args, err, result,
		)
	}

	return result, nil
}
