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
				Clients     []client      `json:"clients"`
				Rules       []config.Rule `json:"rules"`
				Connections int           `json:"connections"`
			}{clients, s.cfg.Rules, len(s.active)})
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
			if ss := s.sessions[id]; ss != nil {
				ss.conn.Close()
			}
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
