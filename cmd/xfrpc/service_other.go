//go:build !windows

package main

import (
	"context"
	"fmt"
)

func platformClient(ctx context.Context, path string) error { return runClient(ctx, path) }
func serviceCommand(args []string, path string) error {
	return fmt.Errorf("service commands are available on Windows; use systemd on Linux")
}
