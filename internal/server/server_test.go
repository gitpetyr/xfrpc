package server

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gitpetyr/xfrpc/internal/client"
	"github.com/gitpetyr/xfrpc/internal/config"
	"github.com/gitpetyr/xfrpc/internal/wire"
)

func certificate(t *testing.T) (string, string) {
	t.Helper()
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"}, DNSNames: []string{"localhost"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IsCA: true, BasicConstraintsValid: true}
	der, e := x509.CreateCertificate(rand.Reader, c, c, &key.PublicKey, key)
	if e != nil {
		t.Fatal(e)
	}
	kb, e := x509.MarshalECPrivateKey(key)
	if e != nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	cp, kp := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if e = os.WriteFile(cp, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(kp, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0600); e != nil {
		t.Fatal(e)
	}
	return cp, kp
}
func freeAddr(t *testing.T) string {
	t.Helper()
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	a := ln.Addr().String()
	ln.Close()
	return a
}
func setup(t *testing.T) (*Server, config.Agent, context.Context) {
	t.Helper()
	cp, kp := certificate(t)
	sc := config.Server{Listen: freeAddr(t), Web: "127.0.0.1:0", AdminToken: wire.Random(), UUID: "a0123456-1234-1234-1234-123456789abc", Cert: cp, Key: kp, Clients: []config.Client{{ID: "home", Token: wire.Random()}}, Rules: []config.Rule{{Name: "echo", Client: "home", Listen: "127.0.0.1:0", Service: "echo"}}}
	path := filepath.Join(t.TempDir(), "server.json")
	if e := config.Save(path, sc); e != nil {
		t.Fatal(e)
	}
	s, e := New(sc, path)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case e := <-done:
			if e != nil {
				t.Error(e)
			}
		case <-time.After(5 * time.Second):
			t.Error("server shutdown timeout")
		}
	})
	return s, config.Agent{Server: sc.Listen, ID: "home", Token: sc.Clients[0].Token, UUID: sc.UUID, ServerName: "localhost", CA: cp, Services: map[string]string{}}, ctx
}
func eventually(t *testing.T, f func() bool) {
	t.Helper()
	until := time.Now().Add(8 * time.Second)
	for time.Now().Before(until) {
		if f() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition timed out")
}
func startAgent(t *testing.T, c config.Agent, ctx context.Context) {
	t.Helper()
	a, e := client.New(c)
	if e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(ctx)
	go func() { done <- a.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case e := <-done:
			if e != nil {
				t.Error(e)
			}
		case <-time.After(5 * time.Second):
			t.Error("client shutdown timeout")
		}
	})
}

func TestVLESSTLSTunnelConcurrentAndHalfClose(t *testing.T) {
	s, c, ctx := setup(t)
	echo, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer echo.Close()
	go func() {
		for {
			conn, e := echo.Accept()
			if e != nil {
				return
			}
			go func() { defer conn.Close(); io.Copy(conn, conn) }()
		}
	}()
	c.Services["echo"] = echo.Addr().String()
	startAgent(t, c, ctx)
	eventually(t, func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.sessions["home"] != nil })
	s.mu.Lock()
	addr := s.bindings["127.0.0.1:0"].ln.Addr().String()
	s.mu.Unlock()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			conn, e := net.DialTimeout("tcp", addr, time.Second)
			if e != nil {
				t.Error(e)
				return
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(5 * time.Second))
			payload := bytes.Repeat([]byte("tunnel\x00payload"), 4096)
			if _, e = conn.Write(payload); e != nil {
				t.Error(e)
				return
			}
			conn.(*net.TCPConn).CloseWrite()
			got, e := io.ReadAll(conn)
			if e != nil {
				t.Error(e)
				return
			}
			if !bytes.Equal(got, payload) {
				t.Errorf("payload mismatch: got %d want %d", len(got), len(payload))
			}
		}()
	}
	wg.Wait()
	s.mu.Lock()
	old := s.sessions["home"]
	s.mu.Unlock()
	old.conn.Close()
	eventually(t, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.sessions["home"] != nil && s.sessions["home"] != old
	})
	conn, e := net.DialTimeout("tcp", addr, time.Second)
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, e = conn.Write([]byte("after reconnect")); e != nil {
		t.Fatal(e)
	}
	b := make([]byte, 15)
	if _, e = io.ReadFull(conn, b); e != nil || string(b) != "after reconnect" {
		t.Fatal("reconnected tunnel failed", e)
	}
}
func request(s *Server, method, path, body string, auth bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if auth {
		r.Header.Set("Authorization", "Bearer "+s.cfg.AdminToken)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}
func TestAdminAuthPersistenceAndBindRollback(t *testing.T) {
	s, _, _ := setup(t)
	eventually(t, func() bool { s.mu.Lock(); defer s.mu.Unlock(); return len(s.bindings) > 0 })
	if w := request(s, "GET", "/api/state", "", false); w.Code != http.StatusUnauthorized {
		t.Fatal(w.Code)
	}
	if w := request(s, "GET", "/api/state", "", true); w.Code != 200 || strings.Contains(w.Body.String(), s.cfg.Clients[0].Token) {
		t.Fatal("state leaked credentials or failed")
	}
	w := request(s, "POST", "/api/clients", `{"id":"second"}`, true)
	if w.Code != 201 {
		t.Fatal(w.Body.String())
	}
	var disk config.Server
	if e := config.Load(s.path, &disk); e != nil || len(disk.Clients) != 2 {
		t.Fatal("client not persisted", e)
	}
	occupied, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer occupied.Close()
	body := `[{"name":"new","client":"home","listen":"` + occupied.Addr().String() + `","service":"echo"}]`
	if w = request(s, "PUT", "/api/rules", body, true); w.Code != 400 {
		t.Fatal(w.Code)
	}
	s.mu.Lock()
	_, ok := s.bindings["127.0.0.1:0"]
	s.mu.Unlock()
	if !ok {
		t.Fatal("failed bind removed original mapping")
	}
	if w = request(s, "DELETE", "/api/clients?id=home", "", true); w.Code != 409 {
		t.Fatal("removed client with mappings")
	}
	if w = request(s, "PUT", "/api/rules", `[]`, true); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if e = config.Load(s.path, &disk); e != nil || len(disk.Rules) != 0 {
		t.Fatal("rules not persisted", e)
	}
}
func TestRejectBadTokenAndUntrustedCertificate(t *testing.T) {
	s, c, _ := setup(t)
	eventually(t, func() bool {
		conn, e := net.DialTimeout("tcp", c.Server, 50*time.Millisecond)
		if e == nil {
			conn.Close()
		}
		return e == nil
	})
	pool := x509.NewCertPool()
	b, e := os.ReadFile(c.CA)
	if e != nil {
		t.Fatal(e)
	}
	pool.AppendCertsFromPEM(b)
	conn, e := tls.Dial("tcp", c.Server, &tls.Config{RootCAs: pool, ServerName: "localhost", MinVersion: tls.VersionTLS12})
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(time.Second))
	if e = wire.VLESSClient(conn, c.UUID); e != nil {
		t.Fatal(e)
	}
	wire.Write(conn, wire.Message{Type: "control", ID: c.ID, Token: wire.Random()})
	if _, e = wire.Read(conn); e == nil {
		t.Fatal("bad token accepted")
	}
	bad, e := tls.Dial("tcp", c.Server, &tls.Config{ServerName: "localhost", MinVersion: tls.VersionTLS12})
	if e == nil {
		bad.Close()
		t.Fatal("untrusted self-signed certificate accepted")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.sessions) != 0 {
		t.Fatal("unauthorized session registered")
	}
}
