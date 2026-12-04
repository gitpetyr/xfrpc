package config

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"strconv"
	"strings"
)

var Protocols = []string{"vless-tls", "vless-reality", "vless-ws-tls", "vless-grpc-tls", "vless-xhttp-tls", "vless-xhttp-reality", "trojan-tls"}

type Transport struct {
	ID            string `json:"id"`
	Protocol      string `json:"protocol"`
	Listen        string `json:"listen"`
	Address       string `json:"address"`
	ServerName    string `json:"server_name"`
	Path          string `json:"path,omitempty"`
	ServiceName   string `json:"service_name,omitempty"`
	UUID          string `json:"uuid,omitempty"`
	Password      string `json:"password,omitempty"`
	RealityTarget string `json:"reality_target,omitempty"`
	PrivateKey    string `json:"private_key,omitempty"`
	PublicKey     string `json:"public_key,omitempty"`
	ShortID       string `json:"short_id,omitempty"`
}

func Supported(p string) bool {
	for _, v := range Protocols {
		if v == p {
			return true
		}
	}
	return false
}
func randomString() string {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b)
}
func Prepare(t Transport) (Transport, error) {
	if t.ID == "" || len(t.ID) > 64 || !Supported(t.Protocol) || t.Protocol == "vless-tls" {
		return t, fmt.Errorf("invalid Xray transport ID or protocol")
	}
	if t.UUID == "" {
		s := randomString()[:32]
		t.UUID = s[:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:]
	}
	if t.Password == "" {
		t.Password = randomString()
	}
	if t.Path == "" {
		t.Path = "/xfrpc/" + randomString()[:16]
	}
	if t.ServiceName == "" {
		t.ServiceName = "xfrpc"
	}
	if strings.Contains(t.Protocol, "reality") {
		if t.PrivateKey == "" {
			k, e := ecdh.X25519().GenerateKey(rand.Reader)
			if e != nil {
				return t, e
			}
			t.PrivateKey = base64.RawURLEncoding.EncodeToString(k.Bytes())
			t.PublicKey = base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes())
		}
		if t.ShortID == "" {
			t.ShortID = randomString()[:16]
		}
	}
	return t, nil
}
func ValidateTransports(ts []Transport) error {
	ids, addrs := map[string]bool{}, map[string]bool{}
	for _, t := range ts {
		if t.ID == "native" || t.ID == "" || ids[t.ID] || addrs[t.Listen] || !Supported(t.Protocol) || t.Protocol == "vless-tls" {
			return fmt.Errorf("invalid or duplicate Xray transport")
		}
		for _, a := range []string{t.Listen, t.Address} {
			_, p, e := net.SplitHostPort(a)
			n, ne := strconv.Atoi(p)
			if e != nil || ne != nil || n < 1 || n > 65535 {
				return fmt.Errorf("invalid transport address %q", a)
			}
		}
		if t.ServerName == "" || len(t.Path) > 256 || !strings.HasPrefix(t.Path, "/") {
			return fmt.Errorf("server_name and a /-prefixed path required")
		}
		if strings.Contains(t.Protocol, "reality") {
			if _, _, e := net.SplitHostPort(t.RealityTarget); e != nil {
				return fmt.Errorf("REALITY target required")
			}
			k, e := base64.RawURLEncoding.DecodeString(t.PrivateKey)
			if e != nil || len(k) != 32 {
				return fmt.Errorf("invalid REALITY private key")
			}
			key, e := ecdh.X25519().NewPrivateKey(k)
			if e != nil || base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()) != t.PublicKey {
				return fmt.Errorf("REALITY key mismatch")
			}
			b, e := hex.DecodeString(t.ShortID)
			if e != nil || len(b) > 8 || len(b) == 0 {
				return fmt.Errorf("invalid REALITY short ID")
			}
		}
		ids[t.ID] = true
		addrs[t.Listen] = true
	}
	return nil
}
func (t Transport) Public() Transport { t.PrivateKey = ""; t.Password = ""; t.UUID = ""; return t }
