package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/gitpetyr/xfrpc/internal/client"
	"github.com/gitpetyr/xfrpc/internal/config"
	"github.com/gitpetyr/xfrpc/internal/server"
)

var version = "dev"

func runClient(ctx context.Context, path string) error {
	var c config.Agent
	if e := config.Load(path, &c); e != nil {
		return e
	}
	a, e := client.New(c)
	if e != nil {
		return e
	}
	return a.Run(ctx)
}
func main() {
	if e := run(); e != nil {
		log.Print(e)
		os.Exit(1)
	}
}
func run() error {
	if len(os.Args) < 2 {
		return fmt.Errorf("usage: xfrpc init|server|client|service|version [options]")
	}
	cmd := os.Args[1]
	if cmd == "version" {
		fmt.Println(version)
		return nil
	}
	f := flag.NewFlagSet(cmd, flag.ContinueOnError)
	path := f.String("config", "", "configuration JSON path")
	dir := f.String("dir", "xfrpc-config", "init output directory")
	host := f.String("host", "localhost", "init certificate hostname and client endpoint")
	realityTarget := f.String("reality-target", "www.apple.com:443", "REALITY handshake target (TLS 1.3 host:port)")
	if e := f.Parse(os.Args[2:]); e != nil {
		return e
	}
	if cmd == "init" {
		return initialize(*dir, *host, *realityTarget)
	}
	if *path == "" {
		if cmd == "server" {
			*path = "server.json"
		} else {
			*path = "client.json"
		}
	}
	abs, e := filepath.Abs(*path)
	if e != nil {
		return e
	}
	*path = abs
	// Resolve certificate paths relative to the config, including Windows services.
	if e = os.Chdir(filepath.Dir(abs)); e != nil {
		return e
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	switch cmd {
	case "server":
		var c config.Server
		if e = config.Load(*path, &c); e != nil {
			return e
		}
		s, e := server.New(c, *path)
		if e != nil {
			return e
		}
		return s.Run(ctx)
	case "client":
		return platformClient(ctx, *path)
	case "service":
		return serviceCommand(f.Args(), *path)
	default:
		return fmt.Errorf("unknown command %q", cmd)
	}
}
