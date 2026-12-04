package config

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type Client struct {
	ID    string `json:"id"`
	Token string `json:"token"`
}
type Rule struct {
	Name    string `json:"name"`
	Client  string `json:"client"`
	Listen  string `json:"listen"`
	Service string `json:"service,omitempty"`
	Target  string `json:"target,omitempty"`
}
type Server struct {
	PublicAddress string      `json:"public_address,omitempty"`
	BridgeListen  string      `json:"bridge_listen,omitempty"`
	Transports    []Transport `json:"transports,omitempty"`
	XrayBinary    string      `json:"xray_binary,omitempty"`
	XrayConfig    string      `json:"xray_config,omitempty"`
	Listen        string      `json:"listen"`
	Web           string      `json:"web"`
	AdminToken    string      `json:"admin_token"`
	UUID          string      `json:"uuid"`
	Cert          string      `json:"cert"`
	Key           string      `json:"key"`
	Plain         bool        `json:"plain_loopback,omitempty"`
	Clients       []Client    `json:"clients"`
	Rules         []Rule      `json:"rules"`
}
type Agent struct {
	Protocol   string            `json:"protocol,omitempty"`
	Remote     bool              `json:"remote_managed,omitempty"`
	CAPEM      string            `json:"ca_pem,omitempty"`
	Transport  *Transport        `json:"transport,omitempty"`
	XrayBinary string            `json:"xray_binary,omitempty"`
	XrayConfig string            `json:"xray_config,omitempty"`
	Server     string            `json:"server"`
	ID         string            `json:"id"`
	Token      string            `json:"token"`
	UUID       string            `json:"uuid"`
	ServerName string            `json:"server_name"`
	CA         string            `json:"ca,omitempty"`
	SOCKS      string            `json:"socks,omitempty"`
	Services   map[string]string `json:"services"`
}

func Load(path string, v interface{}) error {
	b, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	if e = json.Unmarshal(b, v); e != nil {
		return e
	}
	return nil
}
func Save(path string, v interface{}) error {
	b, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		return e
	}
	b = append(b, '\n')
	f, e := os.CreateTemp(filepath.Dir(path), ".xfrpc-*")
	if e != nil {
		return e
	}
	n := f.Name()
	defer os.Remove(n)
	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(b)
	}
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	return os.Rename(n, path)
}
func Loopback(addr string) bool {
	h, _, e := net.SplitHostPort(addr)
	return e == nil && net.ParseIP(h) != nil && net.ParseIP(h).IsLoopback()
}
func Validate(s Server) error {
	for _, addr := range []string{s.Listen, s.Web} {
		if _, _, e := net.SplitHostPort(addr); e != nil {
			return fmt.Errorf("invalid listen address %q: %w", addr, e)
		}
	}
	if len(s.AdminToken) < 32 {
		return fmt.Errorf("admin token must be at least 32 characters")
	}
	if s.Plain && !Loopback(s.Listen) {
		return fmt.Errorf("plaintext tunnel must listen on a loopback IP")
	}
	if s.Cert == "" || s.Key == "" {
		return fmt.Errorf("TLS certificate and key are required for the web panel")
	}
	seen := map[string]bool{}
	for _, c := range s.Clients {
		if c.ID == "" || len(c.ID) > 128 || len(c.Token) < 32 || len(c.Token) > 256 || seen[c.ID] {
			return fmt.Errorf("invalid or duplicate client")
		}
		seen[c.ID] = true
	}
	names := map[string]bool{}
	addrs := map[string]bool{}
	for _, r := range s.Rules {
		if r.Name == "" || len(r.Name) > 128 || len(r.Service) > 128 || strings.ContainsAny(r.Name, "\r\n") || names[r.Name] || addrs[r.Listen] || !seen[r.Client] || (r.Service == "" && r.Target == "") || (r.Service != "" && r.Target != "") {
			return fmt.Errorf("invalid or duplicate mapping %q", r.Name)
		}
		if _, _, e := net.SplitHostPort(r.Listen); e != nil {
			return e
		}
		if r.Target != "" {
			if e := Target(r.Target); e != nil {
				return e
			}
		}
		names[r.Name] = true
		addrs[r.Listen] = true
	}
	if s.BridgeListen != "" && !Loopback(s.BridgeListen) {
		return fmt.Errorf("bridge_listen must be a loopback IP")
	}
	if len(s.Transports) > 0 {
		if s.BridgeListen == "" {
			return fmt.Errorf("bridge_listen required for managed transports")
		}
		if e := ValidateTransports(s.Transports); e != nil {
			return e
		}
	}
	return nil
}

func Target(addr string) error {
	h, p, e := net.SplitHostPort(addr)
	n, ne := strconv.Atoi(p)
	if e != nil || h == "" || ne != nil || n < 1 || n > 65535 || len(addr) > 512 {
		return fmt.Errorf("invalid target address %q", addr)
	}
	return nil
}
