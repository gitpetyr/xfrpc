// Package core manages an optional Xray child process for REALITY deployments.
package core

import (
	"context"
	"fmt"
	"log"
	"os/exec"
	"time"
)

func Check(parent context.Context, binary, path string) error {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "run", "-test", "-config", path)
	hide(cmd)
	b, e := cmd.CombinedOutput()
	if e != nil {
		return fmt.Errorf("Xray configuration check failed: %w: %s", e, b)
	}
	return nil
}

// Start supervises Xray, restarting it after failures until stop or parent cancellation.
func Start(parent context.Context, binary, config string) (func(), error) {
	if binary == "" && config == "" {
		return func() {}, nil
	}
	if binary == "" || config == "" {
		return nil, fmt.Errorf("xray_binary and xray_config must be set together")
	}
	path, e := exec.LookPath(binary)
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithCancel(parent)
	launch := func() (*exec.Cmd, func(), error) {
		cmd := exec.CommandContext(ctx, path, "run", "-config", config)
		hide(cmd)
		cmd.Stdout = log.Writer()
		cmd.Stderr = log.Writer()
		if e := cmd.Start(); e != nil {
			return nil, nil, e
		}
		release, e := contain(cmd)
		if e != nil {
			cmd.Process.Kill()
			cmd.Wait()
			return nil, nil, e
		}
		log.Printf("Xray started pid=%d", cmd.Process.Pid)
		return cmd, release, nil
	}
	cmd, release, e := launch()
	if e != nil {
		cancel()
		return nil, e
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		delay := time.Second
		for {
			started := time.Now()
			e := cmd.Wait()
			release()
			if ctx.Err() != nil {
				return
			}
			log.Printf("Xray exited: %v; restarting in %s", e, delay)
			if time.Since(started) > time.Minute {
				delay = time.Second
			}
			for {
				select {
				case <-ctx.Done():
					return
				case <-time.After(delay):
				}
				cmd, release, e = launch()
				if e == nil {
					break
				}
				log.Printf("Xray restart: %v", e)
				if delay < 30*time.Second {
					delay *= 2
				}
			}
			if delay < 30*time.Second {
				delay *= 2
			}
		}
	}()
	return func() { cancel(); <-done }, nil
}
