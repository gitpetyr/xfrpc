package server

import (
	"context"
	"crypto/tls"
	_ "embed"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/gitpetyr/xfrpc/internal/config"
	"github.com/gitpetyr/xfrpc/internal/wire"
)

//go:embed panel.html
var panel string

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(panel))
	})
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		s.mu.Lock()
		defer s.mu.Unlock()
		if !wire.Equal(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), s.cfg.AdminToken) {
			http.Error(w, "unauthorized", 401)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		fail := func(e error) { http.Error(w, e.Error(), 400) }
		switch {
		case r.URL.Path == "/api/address" && r.Method == "PUT":
			var a struct {
				Address string `json:"address"`
			}
			if e := json.NewDecoder(r.Body).Decode(&a); e != nil {
				fail(e)
				return
			}
			if e := config.Target(a.Address); e != nil {
				fail(e)
				return
			}
			next := s.cfg
			next.PublicAddress = a.Address
			if e := config.Save(s.path, next); e != nil {
				fail(e)
				return
			}
			s.cfg = next
			w.Write([]byte("{}"))
		case r.URL.Path == "/api/state" && r.Method == "GET":
			type client struct {
				ID     string `json:"id"`
				Online bool   `json:"online"`
			}
			clients := []client{}
			for _, c := range s.cfg.Clients {
				clients = append(clients, client{c.ID, s.sessions[c.ID] != nil})
			}
			json.NewEncoder(w).Encode(struct {
				Clients     []client           `json:"clients"`
				Rules       []config.Rule      `json:"rules"`
				Connections int                `json:"connections"`
				Transports  []config.Transport `json:"transports"`
				Protocols   []string           `json:"protocols"`
				XrayBinary  string             `json:"xray_binary"`
				Address     string             `json:"address"`
			}{clients, s.cfg.Rules, len(s.active), publicTransports(s.cfg.Transports), config.Protocols, s.cfg.XrayBinary, s.cfg.PublicAddress})
		case r.URL.Path == "/api/enroll" && r.Method == "POST":
			var a struct {
				ID      string `json:"id"`
				Profile string `json:"profile"`
			}
			if e := json.NewDecoder(r.Body).Decode(&a); e != nil {
				fail(e)
				return
			}
			if a.Profile == "" {
				a.Profile = "native"
			}
			result, e := s.enrollment(a.ID, a.Profile)
			if e != nil {
				fail(e)
				return
			}
			json.NewEncoder(w).Encode(result)
		case r.URL.Path == "/api/transports" && r.Method == "PUT":
			var a struct {
				Profiles []config.Transport `json:"profiles"`
				Binary   string             `json:"xray_binary"`
			}
			if e := json.NewDecoder(r.Body).Decode(&a); e != nil {
				fail(e)
				return
			}
			if e := s.applyTransports(a.Profiles, a.Binary); e != nil {
				fail(e)
				return
			}
			w.Write([]byte("{}"))
		case r.URL.Path == "/api/clients/rotate" && r.Method == "POST":
			var a struct {
				ID string `json:"id"`
			}
			if e := json.NewDecoder(r.Body).Decode(&a); e != nil {
				fail(e)
				return
			}
			next := s.cfg
			next.Clients = append([]config.Client{}, s.cfg.Clients...)
			found := false
			for i := range next.Clients {
				if next.Clients[i].ID == a.ID {
					next.Clients[i].Token = wire.Random()
					found = true
				}
			}
			if !found {
				http.Error(w, "unknown client", 404)
				return
			}
			if e := config.Save(s.path, next); e != nil {
				fail(e)
				return
			}
			s.cfg = next
			s.disconnect(a.ID)
			w.Write([]byte("{}"))
		case r.URL.Path == "/api/clients" && r.Method == "POST":
			var a struct {
				ID string `json:"id"`
			}
			if e := json.NewDecoder(r.Body).Decode(&a); e != nil {
				fail(e)
				return
			}
			c := config.Client{ID: a.ID, Token: wire.Random()}
			next := s.cfg
			next.Clients = append(append([]config.Client{}, s.cfg.Clients...), c)
			if e := config.Validate(next); e != nil {
				fail(e)
				return
			}
			if e := config.Save(s.path, next); e != nil {
				fail(e)
				return
			}
			s.cfg = next
			w.WriteHeader(201)
			json.NewEncoder(w).Encode(c)
		case r.URL.Path == "/api/clients" && r.Method == "DELETE":
			id := r.URL.Query().Get("id")
			for _, v := range s.cfg.Rules {
				if v.Client == id {
					http.Error(w, "remove client mappings first", 409)
					return
				}
			}
			next := s.cfg
			next.Clients = []config.Client{}
			for _, v := range s.cfg.Clients {
				if v.ID != id {
					next.Clients = append(next.Clients, v)
				}
			}
			if e := config.Save(s.path, next); e != nil {
				fail(e)
				return
			}
			s.cfg = next
			s.disconnect(id)
			w.Write([]byte("{}"))
		case r.URL.Path == "/api/rules" && r.Method == "PUT":
			var rules []config.Rule
			if e := json.NewDecoder(r.Body).Decode(&rules); e != nil {
				fail(e)
				return
			}
			if e := s.applyRules(rules, true); e != nil {
				fail(e)
				return
			}
			w.Write([]byte("{}"))
		default:
			http.Error(w, "not found or method not allowed", 404)
		}
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'")
		mux.ServeHTTP(w, r)
	})
}

func publicTransports(ts []config.Transport) []config.Transport {
	out := make([]config.Transport, 0, len(ts))
	for _, t := range ts {
		out = append(out, t.Public())
	}
	return out
}
func (s *Server) disconnect(id string) {
	for c, owner := range s.owners {
		if owner == id {
			c.Close()
		}
	}
	delete(s.sessions, id)
}
func (s *Server) web(ctx context.Context) error {
	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()
	h := &http.Server{Addr: cfg.Web, Handler: s.Handler(), TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12}, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second}
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			h.Shutdown(c)
		case <-done:
		}
	}()
	return h.ListenAndServeTLS(cfg.Cert, cfg.Key)
}
