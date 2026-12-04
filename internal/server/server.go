package server

import (
	"context"
	"crypto/tls"
	"fmt"
	"log"
	"net"
	"os"
	"sync"
	"time"

	"github.com/gitpetyr/xfrpc/internal/config"
	"github.com/gitpetyr/xfrpc/internal/core"
	"github.com/gitpetyr/xfrpc/internal/wire"
)

type session struct {
	conn  net.Conn
	mu    sync.Mutex
	slots chan struct{}
}

func (s *session) send(m wire.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return wire.Write(s.conn, m)
}

type pending struct {
	client  string
	session *session
	conn    chan net.Conn
	done    chan struct{}
}
type binding struct {
	rule config.Rule
	ln   net.Listener
}
type Server struct {
	mu         sync.Mutex
	cfg        config.Server
	path       string
	sessions   map[string]*session
	pending    map[string]*pending
	bindings   map[string]*binding
	handshakes chan struct{}
	active     map[net.Conn]bool
	owners     map[net.Conn]string
	closed     bool
	done       chan struct{}
	ctx        context.Context
	coreStop   func()
}

func New(c config.Server, path string) (*Server, error) {
	if e := config.Validate(c); e != nil {
		return nil, e
	}
	if !c.Plain {
		if _, e := wire.UUID(c.UUID); e != nil {
			return nil, e
		}
	}
	return &Server{cfg: c, path: path, sessions: map[string]*session{}, pending: map[string]*pending{}, bindings: map[string]*binding{}, handshakes: make(chan struct{}, 128), active: map[net.Conn]bool{}, owners: map[net.Conn]string{}, done: make(chan struct{})}, nil
}
func (s *Server) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer s.Close()
	s.mu.Lock()
	cfg := s.cfg
	s.ctx = ctx
	s.mu.Unlock()
	if len(cfg.Transports) > 0 {
		path, e := s.xrayFile(ctx, cfg)
		if e != nil {
			return e
		}
		cfg.XrayConfig = path
		s.mu.Lock()
		s.cfg.XrayConfig = path
		s.mu.Unlock()
		defer os.Remove(path)
	}
	stop, e := core.Start(ctx, cfg.XrayBinary, cfg.XrayConfig)
	if e != nil {
		return e
	}
	s.mu.Lock()
	s.coreStop = stop
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.coreStop != nil {
			s.coreStop()
		}
	}()
	cert, e := tls.LoadX509KeyPair(cfg.Cert, cfg.Key)
	if e != nil {
		return e
	}
	ln, e := net.Listen("tcp", cfg.Listen)
	if e != nil {
		return e
	}
	defer ln.Close()
	if cfg.BridgeListen != "" && cfg.BridgeListen != cfg.Listen {
		bridge, e := net.Listen("tcp", cfg.BridgeListen)
		if e != nil {
			return e
		}
		defer bridge.Close()
		go func() {
			for {
				c, e := bridge.Accept()
				if e != nil {
					return
				}
				select {
				case s.handshakes <- struct{}{}:
					go s.accept(c, true)
				default:
					c.Close()
				}
			}
		}()
	}
	if !cfg.Plain {
		ln = tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	}
	s.mu.Lock()
	e = s.applyRules(s.cfg.Rules, false)
	s.mu.Unlock()
	if e != nil {
		return e
	}
	webErr := make(chan error, 1)
	go func() { webErr <- s.web(ctx) }()
	go func() {
		select {
		case <-ctx.Done():
		case e := <-webErr:
			log.Printf("web stopped: %v", e)
		}
		s.Close()
		ln.Close()
	}()
	log.Printf("tunnel listening on %s; HTTPS panel on %s", cfg.Listen, cfg.Web)
	for {
		c, e := ln.Accept()
		if e != nil {
			if ctx.Err() != nil {
				return nil
			}
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed {
				return fmt.Errorf("server stopped")
			}
			return e
		}
		select {
		case s.handshakes <- struct{}{}:
			go s.accept(c)
		default:
			c.Close()
		}
	}
}
func (s *Server) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	close(s.done)
	for _, b := range s.bindings {
		b.ln.Close()
	}
	for c := range s.active {
		c.Close()
	}
}
func (s *Server) accept(c net.Conn, raw ...bool) {
	limited := true
	defer func() {
		if limited {
			<-s.handshakes
		}
	}()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		c.Close()
		return
	}
	s.active[c] = true
	plain, uuid := s.cfg.Plain, s.cfg.UUID
	if len(raw) > 0 && raw[0] {
		plain = true
	}
	s.mu.Unlock()
	defer func() { c.Close(); s.mu.Lock(); delete(s.active, c); delete(s.owners, c); s.mu.Unlock() }()
	c.SetDeadline(time.Now().Add(15 * time.Second))
	if !plain {
		if e := wire.VLESSServer(c, uuid); e != nil {
			return
		}
	}
	m, e := wire.Read(c)
	if e != nil {
		return
	}
	s.mu.Lock()
	valid := false
	for _, a := range s.cfg.Clients {
		if a.ID == m.ID && wire.Equal(a.Token, m.Token) {
			valid = true
		}
	}
	if valid {
		s.owners[c] = m.ID
	}
	s.mu.Unlock()
	if !valid {
		return
	}
	<-s.handshakes
	limited = false
	switch m.Type {
	case "control":
		ss := &session{conn: c, slots: make(chan struct{}, 256)}
		s.mu.Lock()
		if !s.authorized(m) || s.closed {
			s.mu.Unlock()
			return
		}
		old := s.sessions[m.ID]
		s.sessions[m.ID] = ss
		s.mu.Unlock()
		if old != nil {
			old.conn.Close()
		}
		defer func() {
			s.mu.Lock()
			if s.sessions[m.ID] == ss {
				delete(s.sessions, m.ID)
			}
			s.mu.Unlock()
		}()
		if ss.send(wire.Message{Type: "ok"}) != nil {
			return
		}
		c.SetReadDeadline(time.Now().Add(45 * time.Second))
		stop := make(chan struct{})
		defer close(stop)
		go func() {
			t := time.NewTicker(15 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-stop:
					return
				case <-t.C:
					if ss.send(wire.Message{Type: "ping"}) != nil {
						c.Close()
						return
					}
				}
			}
		}()
		for {
			m, e = wire.Read(c)
			if e != nil || m.Type != "pong" {
				return
			}
			c.SetReadDeadline(time.Now().Add(45 * time.Second))
		}
	case "data":
		s.mu.Lock()
		p := s.pending[m.Ticket]
		if p != nil && p.client == m.ID && s.sessions[m.ID] == p.session && s.authorized(m) && !s.closed {
			delete(s.pending, m.Ticket)
		} else {
			p = nil
		}
		s.mu.Unlock()
		if p == nil {
			return
		}
		c.SetDeadline(time.Now().Add(10 * time.Second))
		if wire.Write(c, wire.Message{Type: "ok"}) != nil {
			return
		}
		c.SetDeadline(time.Time{})
		// Ownership transfers to the mapping handler until its relay completes.
		p.conn <- c
		<-p.done
	}
}

// Called under mu. Bind all new sockets before committing config or replacing listeners.
func (s *Server) applyRules(rules []config.Rule, persist bool) error {
	next := s.cfg
	next.Rules = rules
	if e := config.Validate(next); e != nil {
		return e
	}
	created := map[string]*binding{}
	for _, r := range rules {
		if _, ok := s.bindings[r.Listen]; ok {
			continue
		}
		ln, e := net.Listen("tcp", r.Listen)
		if e != nil {
			for _, b := range created {
				b.ln.Close()
			}
			return fmt.Errorf("bind %s: %w", r.Name, e)
		}
		created[r.Listen] = &binding{rule: r, ln: ln}
	}
	if persist {
		if e := config.Save(s.path, next); e != nil {
			for _, b := range created {
				b.ln.Close()
			}
			return e
		}
	}
	keep := map[string]*binding{}
	for _, r := range rules {
		b := s.bindings[r.Listen]
		if b == nil {
			b = created[r.Listen]
		}
		b.rule = r
		keep[r.Listen] = b
	}
	for addr, b := range s.bindings {
		if keep[addr] == nil {
			b.ln.Close()
		}
	}
	s.bindings = keep
	s.cfg = next
	for _, b := range created {
		go s.listen(b)
	}
	return nil
}
func (s *Server) listen(b *binding) {
	for {
		c, e := b.ln.Accept()
		if e != nil {
			return
		}
		s.mu.Lock()
		r := b.rule
		ss := s.sessions[r.Client]
		if ss == nil || s.closed {
			s.mu.Unlock()
			c.Close()
			continue
		}
		select {
		case ss.slots <- struct{}{}:
			s.active[c] = true
			s.owners[c] = r.Client
			s.mu.Unlock()
			go s.forward(c, r, ss)
		default:
			s.mu.Unlock()
			c.Close()
		}
	}
}
func (s *Server) forward(c net.Conn, r config.Rule, ss *session) {
	defer func() {
		<-ss.slots
		c.Close()
		s.mu.Lock()
		delete(s.active, c)
		delete(s.owners, c)
		s.mu.Unlock()
	}()
	ticket := wire.Random()
	p := &pending{client: r.Client, session: ss, conn: make(chan net.Conn, 1), done: make(chan struct{})}
	defer close(p.done)
	s.mu.Lock()
	s.pending[ticket] = p
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.pending, ticket); s.mu.Unlock() }()
	if ss.send(wire.Message{Type: "open", Ticket: ticket, Service: r.Service, Target: r.Target}) != nil {
		return
	}
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	select {
	case d := <-p.conn:
		defer func() { s.mu.Lock(); delete(s.active, d); s.mu.Unlock() }()
		wire.Bridge(c, d)
	case <-timer.C:
		// Closing done also releases a data connection racing this timeout.
	case <-s.done:
	}
}

// authorized is called while mu is held, including at session/ticket commit time.
func (s *Server) authorized(m wire.Message) bool {
	for _, c := range s.cfg.Clients {
		if c.ID == m.ID && wire.Equal(c.Token, m.Token) {
			return true
		}
	}
	return false
}
