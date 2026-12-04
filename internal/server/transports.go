package server

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"github.com/gitpetyr/xfrpc/internal/config"
	"github.com/gitpetyr/xfrpc/internal/core"
	"github.com/gitpetyr/xfrpc/internal/transport"
	"net"
	"os"
	"path/filepath"
	"strings"
)

func (s *Server) xrayFile(ctx context.Context, c config.Server) (string, error) {
	x, e := transport.Server(c.Transports, c.BridgeListen, c.Cert, c.Key)
	if e != nil {
		return "", e
	}
	f, e := os.CreateTemp(filepath.Dir(s.path), ".xfrpc-xray-*.json")
	if e != nil {
		return "", e
	}
	path := f.Name()
	f.Close()
	if e = config.Save(path, x); e == nil {
		e = core.Check(ctx, c.XrayBinary, path)
	}
	if e != nil {
		os.Remove(path)
		return "", e
	}
	return path, nil
}

// applyTransports holds mu, validates before replacing the supervised core and rolls back failures.
func (s *Server) applyTransports(ts []config.Transport, binary string) error {
	if s.ctx == nil || s.closed {
		return fmt.Errorf("server is not running")
	}
	if s.cfg.BridgeListen == "" {
		return fmt.Errorf("set bridge_listen to a loopback IP and restart the server first")
	}
	old := s.cfg
	next := s.cfg
	next.Transports = make([]config.Transport, len(ts))
	next.XrayBinary = binary
	existing := map[string]config.Transport{}
	for _, t := range old.Transports {
		existing[t.ID] = t
	}
	for i, t := range ts {
		if prev, ok := existing[t.ID]; ok {
			if t.PrivateKey == "" {
				t.PrivateKey = prev.PrivateKey
			}
			if t.UUID == "" {
				t.UUID = prev.UUID
			}
			if t.Password == "" {
				t.Password = prev.Password
			}
		}
		var e error
		t, e = config.Prepare(t)
		if e != nil {
			return e
		}
		next.Transports[i] = t
	}
	if e := config.Validate(next); e != nil {
		return e
	}
	// Check newly requested bind ports before interrupting existing Xray connections.
	oldBinds := map[string]bool{}
	for _, t := range old.Transports {
		oldBinds[t.Listen] = true
	}
	probes := []net.Listener{}
	defer func() {
		for _, ln := range probes {
			ln.Close()
		}
	}()
	for _, t := range next.Transports {
		if oldBinds[t.Listen] {
			continue
		}
		ln, e := net.Listen("tcp", t.Listen)
		if e != nil {
			return fmt.Errorf("transport %s: %w", t.ID, e)
		}
		probes = append(probes, ln)
	}
	var path string
	var e error
	if len(ts) > 0 {
		if binary == "" {
			return fmt.Errorf("xray_binary required")
		}
		path, e = s.xrayFile(s.ctx, next)
		if e != nil {
			return e
		}
	}
	for _, ln := range probes {
		ln.Close()
	}
	if s.coreStop != nil {
		s.coreStop()
	}
	restore := func() {
		if path != "" {
			os.Remove(path)
		}
		stop, e := core.Start(s.ctx, old.XrayBinary, old.XrayConfig)
		if e != nil {
			s.coreStop = nil
		} else {
			s.coreStop = stop
		}
	}
	next.XrayConfig = path
	var stop func()
	if len(ts) > 0 {
		stop, e = core.Start(s.ctx, binary, path)
	} else {
		stop = func() {}
		next.XrayBinary = ""
		next.XrayConfig = ""
	}
	if e != nil {
		restore()
		return e
	}
	if e = config.Save(s.path, next); e != nil {
		stop()
		restore()
		return e
	}
	s.coreStop = stop
	s.cfg = next
	if strings.HasPrefix(filepath.Base(old.XrayConfig), ".xfrpc-xray-") {
		os.Remove(old.XrayConfig)
	}
	return nil
}
func (s *Server) enrollment(id, profile string) (map[string]string, error) {
	var client *config.Client
	for _, c := range s.cfg.Clients {
		if c.ID == id {
			cc := c
			client = &cc
			break
		}
	}
	if client == nil {
		return nil, fmt.Errorf("unknown client")
	}
	claim := config.Enrollment{ID: client.ID, Secret: client.Token, UUID: s.cfg.UUID, Protocol: "vless-tls"}
	ca, e := os.ReadFile(s.cfg.Cert)
	if e != nil {
		return nil, e
	}
	claim.CA = string(ca)
	block, _ := pem.Decode(ca)
	if block == nil {
		return nil, fmt.Errorf("invalid certificate")
	}
	cert, e := x509.ParseCertificate(block.Bytes)
	if e != nil {
		return nil, e
	}
	if len(cert.DNSNames) > 0 {
		claim.ServerName = cert.DNSNames[0]
	} else if len(cert.IPAddresses) > 0 {
		claim.ServerName = cert.IPAddresses[0].String()
	} else {
		return nil, fmt.Errorf("certificate SAN required")
	}
	address := s.cfg.PublicAddress
	if profile != "native" {
		found := false
		for _, t := range s.cfg.Transports {
			if t.ID == profile {
				t.PrivateKey = ""
				claim.Transport = &t
				claim.Protocol = t.Protocol
				claim.ServerName = t.ServerName
				address = t.Address
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("unknown transport")
		}
	} else if s.cfg.Plain {
		return nil, fmt.Errorf("native VLESS/TLS unavailable in plaintext-only configuration")
	}
	token, e := config.EncodeEnrollment(claim)
	if e != nil {
		return nil, e
	}
	return map[string]string{"server": address, "protocol": claim.Protocol, "token": token}, nil
}
