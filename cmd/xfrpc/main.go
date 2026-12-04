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
		return fmt.Errorf("usage: xfrpc init|enroll|server|client|service|version [options]")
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
	endpoint := f.String("server", "", "server address host:port")
	protocol := f.String("protocol", "", "transport protocol from Web enrollment")
	token := f.String("token", "", "enrollment token from Web")
	xray := f.String("xray", "", "Xray binary path (optional for native TLS)")
	if e := f.Parse(os.Args[2:]); e != nil {
		return e
	}
	if cmd == "init" {
		return initialize(*dir, *host, *realityTarget)
	}
	if cmd == "client" && *token != "" {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		a, e := client.New(config.Agent{Server: *endpoint, Protocol: *protocol, Token: *token, XrayBinary: *xray})
		if e != nil {
			return e
		}
		return a.Run(ctx)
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
	if cmd == "enroll" {
		if _, e = os.Stat(abs); !os.IsNotExist(e) {
			return fmt.Errorf("client config already exists or cannot be accessed")
		}
		c := config.Agent{Server: *endpoint, Protocol: *protocol, Token: *token, XrayBinary: *xray}
		if _, e = client.New(c); e != nil {
			return e
		}
		minimal := map[string]string{"server": c.Server, "protocol": c.Protocol, "token": c.Token}
		if c.XrayBinary != "" {
			minimal["xray_binary"] = c.XrayBinary
		}
		if e = config.Save(abs, minimal); e != nil {
			return e
		}
		fmt.Printf("Client enrolled: %s\n", abs)
		return nil
	}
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
