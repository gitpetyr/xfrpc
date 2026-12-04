package main

import (
	"crypto/ecdh"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/gitpetyr/xfrpc/internal/config"
	"github.com/gitpetyr/xfrpc/internal/wire"
)

func initialize(dir, host, realityTarget string) error {
	if _, _, e := net.SplitHostPort(realityTarget); e != nil {
		return fmt.Errorf("invalid reality-target: %w", e)
	}
	if host == "" {
		return fmt.Errorf("host required")
	}
	if _, e := os.Stat(dir); !os.IsNotExist(e) {
		return fmt.Errorf("output directory already exists or cannot be accessed")
	}
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	key, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		return e
	}
	serial, e := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if e != nil {
		return e
	}
	cert := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: host}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(1, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true, IsCA: true}
	if ip := net.ParseIP(host); ip != nil {
		cert.IPAddresses = []net.IP{ip}
	} else {
		cert.DNSNames = []string{host}
	}
	der, e := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if e != nil {
		return e
	}
	if e = os.WriteFile(filepath.Join(dir, "server.crt"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); e != nil {
		return e
	}
	if e = os.WriteFile(filepath.Join(dir, "server.key"), pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0600); e != nil {
		return e
	}
	raw := wire.Random()[:32]
	uuid := raw[:8] + "-" + raw[8:12] + "-" + raw[12:16] + "-" + raw[16:20] + "-" + raw[20:]
	token := wire.Random()
	s := config.Server{Listen: "0.0.0.0:8443", Web: "127.0.0.1:7500", AdminToken: wire.Random(), UUID: uuid, Cert: "server.crt", Key: "server.key", Clients: []config.Client{{ID: "home", Token: token}}, Rules: []config.Rule{{Name: "ssh", Client: "home", Listen: "127.0.0.1:2222", Service: "ssh"}}}
	s.PublicAddress = net.JoinHostPort(host, "8443")
	s.BridgeListen = "127.0.0.1:7001"
	s.Rules[0].Service = ""
	s.Rules[0].Target = "127.0.0.1:22"
	c := config.Agent{Server: net.JoinHostPort(host, "8443"), ID: "home", Token: token, UUID: uuid, ServerName: host, CA: "server.crt", Services: map[string]string{"ssh": "127.0.0.1:22"}}
	if e = config.Save(filepath.Join(dir, "server.json"), s); e != nil {
		return e
	}
	ca, e := os.ReadFile(filepath.Join(dir, "server.crt"))
	if e != nil {
		return e
	}
	enrollment, e := config.EncodeEnrollment(config.Enrollment{ID: "home", Secret: token, UUID: uuid, CA: string(ca), ServerName: host, Protocol: "vless-tls"})
	if e != nil {
		return e
	}
	if e = config.Save(filepath.Join(dir, "client.json"), map[string]string{"server": c.Server, "protocol": "vless-tls", "token": enrollment}); e != nil {
		return e
	}
	if e = realityConfigs(dir, host, realityTarget, s, c); e != nil {
		return e
	}
	fmt.Printf("Created %s\nPanel: https://127.0.0.1:7500 (certificate hostname: %s)\nAdmin token is in server.json. Copy only client.json to the client; manage targets in Web.\n", dir, host)
	return nil
}

func realityConfigs(dir, host, realityTarget string, s config.Server, c config.Agent) error {
	targetHost, _, e := net.SplitHostPort(realityTarget)
	if e != nil {
		return e
	}
	key, e := ecdh.X25519().GenerateKey(rand.Reader)
	if e != nil {
		return e
	}
	private := base64.RawURLEncoding.EncodeToString(key.Bytes())
	public := base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes())
	short := wire.Random()[:16]
	// Xray always redirects VLESS requests to the loopback tunnel: it cannot be used as a general proxy.
	inbound := map[string]interface{}{"listen": "0.0.0.0", "port": 443, "protocol": "vless", "settings": map[string]interface{}{"clients": []interface{}{map[string]interface{}{"id": s.UUID, "flow": "xtls-rprx-vision"}}, "decryption": "none"}, "streamSettings": map[string]interface{}{"network": "tcp", "security": "reality", "realitySettings": map[string]interface{}{"show": false, "target": realityTarget, "serverNames": []string{targetHost}, "privateKey": private, "shortIds": []string{short}}}}
	xs := map[string]interface{}{"log": map[string]string{"loglevel": "warning"}, "inbounds": []interface{}{inbound}, "outbounds": []interface{}{map[string]interface{}{"protocol": "freedom", "settings": map[string]interface{}{"redirect": "127.0.0.1:7000", "finalRules": []interface{}{map[string]interface{}{"action": "allow", "network": "tcp", "ip": []string{"127.0.0.1/32"}, "port": "7000"}, map[string]interface{}{"action": "block"}}}}}}
	xc := map[string]interface{}{"log": map[string]string{"loglevel": "warning"}, "inbounds": []interface{}{map[string]interface{}{"listen": "127.0.0.1", "port": 10808, "protocol": "socks", "settings": map[string]interface{}{"auth": "noauth", "udp": false}}}, "outbounds": []interface{}{map[string]interface{}{"protocol": "vless", "settings": map[string]interface{}{"vnext": []interface{}{map[string]interface{}{"address": host, "port": 443, "users": []interface{}{map[string]interface{}{"id": s.UUID, "encryption": "none", "flow": "xtls-rprx-vision"}}}}}, "streamSettings": map[string]interface{}{"network": "tcp", "security": "reality", "realitySettings": map[string]interface{}{"show": false, "fingerprint": "chrome", "serverName": targetHost, "password": public, "shortId": short}}}}}
	s.Listen = "127.0.0.1:7000"
	s.Rules = append([]config.Rule{}, s.Rules...)
	for i := range s.Rules {
		s.Rules[i].Target = ""
		s.Rules[i].Service = "ssh"
	}
	s.BridgeListen = ""
	s.Plain = true
	s.XrayBinary = "./xray"
	s.XrayConfig = "xray-server.json"
	c.Server = "127.0.0.1:7000"
	c.SOCKS = "127.0.0.1:10808"
	c.XrayBinary = "./xray"
	c.XrayConfig = "xray-client.json"
	c.CA = ""
	for name, v := range map[string]interface{}{"server-reality.json": s, "client-reality.json": c, "xray-server.json": xs, "xray-client.json": xc} {
		if e = config.Save(filepath.Join(dir, name), v); e != nil {
			return e
		}
	}
	return nil
}
