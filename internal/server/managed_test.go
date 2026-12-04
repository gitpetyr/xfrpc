package server

import (
	"encoding/json"
	"fmt"
	"github.com/gitpetyr/xfrpc/internal/config"
	"io"
	"net"
	"testing"
	"time"
)

func marker(t *testing.T, value string) string {
	t.Helper()
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			go func() {
				defer c.Close()
				c.SetDeadline(time.Now().Add(2 * time.Second))
				var b [1]byte
				if _, e := io.ReadFull(c, b[:]); e == nil {
					io.WriteString(c, value)
				}
			}()
		}
	}()
	return ln.Addr().String()
}
func TestManagedEnrollmentLiveTargetAndRevocation(t *testing.T) {
	s, legacy, ctx := setup(t)
	eventually(t, func() bool { s.mu.Lock(); defer s.mu.Unlock(); return len(s.bindings) > 0 })
	w := request(s, "POST", "/api/enroll", `{"id":"home","profile":"native"}`, true)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var minimal config.Agent
	if e := json.Unmarshal(w.Body.Bytes(), &minimal); e != nil {
		t.Fatal(e)
	}
	minimal.Server = legacy.Server
	a, b := marker(t, "A"), marker(t, "B")
	rule := config.Rule{Name: "remote", Client: "home", Listen: "127.0.0.1:0", Target: a}
	update := func() {
		body, _ := json.Marshal([]config.Rule{rule})
		if w := request(s, "PUT", "/api/rules", string(body), true); w.Code != 200 {
			t.Fatal(w.Body.String())
		}
	}
	update()
	startAgent(t, minimal, ctx)
	eventually(t, func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.sessions["home"] != nil })
	s.mu.Lock()
	ss := s.sessions["home"]
	addr := s.bindings["127.0.0.1:0"].ln.Addr().String()
	s.mu.Unlock()
	check := func(want string) {
		c, e := net.DialTimeout("tcp", addr, time.Second)
		if e != nil {
			t.Fatal(e)
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(2 * time.Second))
		fmt.Fprint(c, "x")
		var got [1]byte
		if _, e = io.ReadFull(c, got[:]); e != nil || string(got[:]) != want {
			t.Fatalf("target %s: %s %v", want, got, e)
		}
	}
	check("A")
	rule.Target = b
	update()
	check("B")
	s.mu.Lock()
	same := s.sessions["home"] == ss
	s.mu.Unlock()
	if !same {
		t.Fatal("live update restarted the client")
	}
	if w := request(s, "POST", "/api/clients/rotate", `{"id":"home"}`, true); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	s.mu.Lock()
	online := s.sessions["home"] != nil
	token := s.cfg.Clients[0].Token
	s.mu.Unlock()
	if online || token == legacy.Token {
		t.Fatal("token rotation did not revoke session")
	}
}
