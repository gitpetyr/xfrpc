package client

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"log"
	"net"
	"os"
	"sync"
	"time"

	"github.com/gitpetyr/xfrpc/internal/config"
	"github.com/gitpetyr/xfrpc/internal/core"
	"github.com/gitpetyr/xfrpc/internal/transport"
	"github.com/gitpetyr/xfrpc/internal/wire"
)

type Client struct {
	cfg   config.Agent
	tls   *tls.Config
	mu    sync.Mutex
	conns map[net.Conn]bool
	ctx   context.Context
}

func New(c config.Agent) (*Client, error) {
	var e error
	c, e = config.Resolve(c)
	if e != nil {
		return nil, e
	}
	if c.ID == "" || len(c.ID) > 128 || len(c.Token) < 32 || len(c.Token) > 256 {
		return nil, fmt.Errorf("client ID and a token of at least 32 characters required")
	}
	if _, _, e := net.SplitHostPort(c.Server); e != nil {
		return nil, e
	}
	t := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: c.ServerName}
	if c.SOCKS == "" && c.Transport == nil {
		if _, e := wire.UUID(c.UUID); e != nil {
			return nil, e
		}
		if c.ServerName == "" {
			return nil, fmt.Errorf("server_name required")
		}
		if c.CA != "" {
			b, e := os.ReadFile(c.CA)
			if e != nil {
				return nil, e
			}
			p := x509.NewCertPool()
			if !p.AppendCertsFromPEM(b) {
				return nil, fmt.Errorf("invalid CA PEM")
			}
			t.RootCAs = p
		}
		if c.CAPEM != "" {
			p := x509.NewCertPool()
			if !p.AppendCertsFromPEM([]byte(c.CAPEM)) {
				return nil, fmt.Errorf("invalid enrollment CA")
			}
			t.RootCAs = p
		}
	}
	if c.SOCKS != "" && !config.Loopback(c.SOCKS) {
		return nil, fmt.Errorf("SOCKS must bind a loopback IP")
	}
	for k, v := range c.Services {
		if k == "" {
			return nil, fmt.Errorf("empty service name")
		}
		if _, _, e := net.SplitHostPort(v); e != nil {
			return nil, e
		}
	}
	return &Client{cfg: c, tls: t, conns: map[net.Conn]bool{}}, nil
}
func (c *Client) track(conn net.Conn) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ctx.Err() != nil {
		conn.Close()
		return c.ctx.Err()
	}
	c.conns[conn] = true
	return nil
}
func (c *Client) drop(conn net.Conn) { conn.Close(); c.mu.Lock(); delete(c.conns, conn); c.mu.Unlock() }
func (c *Client) dial(ctx context.Context) (net.Conn, error) {
	d := net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	addr := c.cfg.Server
	if c.cfg.SOCKS != "" {
		addr = c.cfg.SOCKS
	}
	conn, e := d.DialContext(ctx, "tcp", addr)
	if e != nil {
		return nil, e
	}
	if c.cfg.SOCKS == "" {
		conn = tls.Client(conn, c.tls)
	}
	if e = c.track(conn); e != nil {
		return nil, e
	}
	conn.SetDeadline(time.Now().Add(15 * time.Second))
	if c.cfg.SOCKS != "" {
		e = wire.SOCKS(conn, c.cfg.Server)
	} else {
		e = wire.VLESSClient(conn, c.cfg.UUID)
	}
	if e != nil {
		c.drop(conn)
		return nil, e
	}
	return conn, nil
}
func (c *Client) Run(ctx context.Context) error {
	if c.cfg.Transport != nil {
		ln, e := net.Listen("tcp", "127.0.0.1:0")
		if e != nil {
			return e
		}
		socks := ln.Addr().String()
		ln.Close()
		x, e := transport.Client(*c.cfg.Transport, c.cfg.Server, socks, c.cfg.CAPEM)
		if e != nil {
			return e
		}
		f, e := os.CreateTemp("", "xfrpc-client-*.json")
		if e != nil {
			return e
		}
		path := f.Name()
		f.Close()
		defer os.Remove(path)
		if e = config.Save(path, x); e != nil {
			return e
		}
		c.cfg.XrayConfig = path
		c.cfg.SOCKS = socks
		c.cfg.Server = "127.0.0.1:1"
		if c.cfg.XrayBinary == "" {
			c.cfg.XrayBinary = "./xray"
		}
		if e = core.Check(ctx, c.cfg.XrayBinary, path); e != nil {
			return e
		}
	}
	stop, e := core.Start(ctx, c.cfg.XrayBinary, c.cfg.XrayConfig)
	if e != nil {
		return e
	}
	defer stop()
	c.ctx = ctx
	done := make(chan struct{})
	defer close(done)
	defer c.closeAll()
	go func() {
		select {
		case <-ctx.Done():
			c.mu.Lock()
			for conn := range c.conns {
				conn.Close()
			}
			c.mu.Unlock()
		case <-done:
		}
	}()
	delay := time.Second
	for ctx.Err() == nil {
		start := time.Now()
		e := c.session(ctx)
		if ctx.Err() != nil {
			break
		}
		log.Printf("connection lost: %v; retry in %s", e, delay)
		if time.Since(start) > time.Minute {
			delay = time.Second
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
		if delay < 30*time.Second {
			delay *= 2
			if delay > 30*time.Second {
				delay = 30 * time.Second
			}
		}
	}
	return nil
}

func (c *Client) closeAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for conn := range c.conns {
		conn.Close()
	}
}
func (c *Client) session(ctx context.Context) error {
	conn, e := c.dial(ctx)
	if e != nil {
		return e
	}
	defer c.drop(conn)
	if e = wire.Write(conn, wire.Message{Type: "control", ID: c.cfg.ID, Token: c.cfg.Token}); e != nil {
		return e
	}
	m, e := wire.Read(conn)
	if e != nil {
		return e
	}
	if m.Type != "ok" {
		return fmt.Errorf("registration rejected")
	}
	conn.SetWriteDeadline(time.Time{})
	log.Printf("client %s connected", c.cfg.ID)
	slots := make(chan struct{}, 256)
	sessionCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	for {
		conn.SetReadDeadline(time.Now().Add(45 * time.Second))
		m, e = wire.Read(conn)
		if e != nil {
			return e
		}
		switch m.Type {
		case "ping":
			conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if e = wire.Write(conn, wire.Message{Type: "pong"}); e != nil {
				return e
			}
		case "open":
			select {
			case slots <- struct{}{}:
				go func(job wire.Message) {
					defer func() { <-slots }()
					if e := c.forward(sessionCtx, job); e != nil {
						log.Printf("service %s: %v", job.Service, e)
					}
				}(m)
			default:
				log.Print("connection limit reached")
			}
		default:
			return fmt.Errorf("unexpected control message")
		}
	}
}
func (c *Client) forward(ctx context.Context, m wire.Message) error {
	target, ok := c.cfg.Services[m.Service]
	if c.cfg.Remote {
		target = m.Target
		ok = config.Target(target) == nil
	}
	if !ok {
		return fmt.Errorf("service not allowed")
	}
	local, e := (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, "tcp", target)
	if e != nil {
		return e
	}
	if e = c.track(local); e != nil {
		return e
	}
	defer c.drop(local)
	data, e := c.dial(ctx)
	if e != nil {
		return e
	}
	defer c.drop(data)
	if e = wire.Write(data, wire.Message{Type: "data", ID: c.cfg.ID, Token: c.cfg.Token, Ticket: m.Ticket}); e != nil {
		return e
	}
	ack, e := wire.Read(data)
	if e != nil {
		return e
	}
	if ack.Type != "ok" {
		return fmt.Errorf("data connection rejected")
	}
	data.SetDeadline(time.Time{})
	wire.Bridge(local, data)
	return nil
}
