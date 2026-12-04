package transport

import (
	"fmt"
	"github.com/gitpetyr/xfrpc/internal/config"
	"net"
	"path/filepath"
	"strconv"
	"strings"
)

type obj = map[string]interface{}

func stream(t config.Transport, server bool, cert, key, ca string) obj {
	network, security := "tcp", "tls"
	switch t.Protocol {
	case "vless-ws-tls":
		network = "ws"
	case "vless-grpc-tls":
		network = "grpc"
	case "vless-xhttp-tls", "vless-xhttp-reality":
		network = "xhttp"
	}
	if strings.Contains(t.Protocol, "reality") {
		security = "reality"
	}
	s := obj{"network": network, "security": security}
	switch network {
	case "ws":
		s["wsSettings"] = obj{"path": t.Path}
	case "grpc":
		s["grpcSettings"] = obj{"serviceName": t.ServiceName}
	case "xhttp":
		mode := "auto"
		if security == "reality" {
			mode = "stream-one"
		}
		s["xhttpSettings"] = obj{"path": t.Path, "mode": mode}
	}
	if security == "reality" {
		if server {
			s["realitySettings"] = obj{"target": t.RealityTarget, "serverNames": []string{t.ServerName}, "privateKey": t.PrivateKey, "shortIds": []string{t.ShortID}}
		} else {
			s["realitySettings"] = obj{"fingerprint": "chrome", "serverName": t.ServerName, "password": t.PublicKey, "shortId": t.ShortID}
		}
	} else {
		alpn := []string{"h2", "http/1.1"}
		if network == "ws" {
			alpn = []string{"http/1.1"}
		}
		tls := obj{"serverName": t.ServerName, "alpn": alpn, "minVersion": "1.2"}
		if server {
			tls["certificates"] = []obj{{"certificateFile": cert, "keyFile": key}}
		} else {
			tls["fingerprint"] = "chrome"
			if ca != "" {
				tls["disableSystemRoot"] = true
				tls["certificates"] = []obj{{"certificate": strings.Split(strings.TrimSpace(ca), "\n"), "usage": "verify"}}
			}
		}
		s["tlsSettings"] = tls
	}
	return s
}
func inbound(t config.Transport, cert, key string) (obj, error) {
	host, p, e := net.SplitHostPort(t.Listen)
	if e != nil {
		return nil, e
	}
	port, e := strconv.Atoi(p)
	if e != nil {
		return nil, e
	}
	protocol := "vless"
	user := obj{"id": t.UUID}
	settings := obj{"clients": []obj{user}, "decryption": "none"}
	if t.Protocol == "vless-reality" {
		user["flow"] = "xtls-rprx-vision"
	}
	if t.Protocol == "trojan-tls" {
		protocol = "trojan"
		settings = obj{"clients": []obj{{"password": t.Password}}}
	}
	return obj{"tag": t.ID, "listen": host, "port": port, "protocol": protocol, "settings": settings, "streamSettings": stream(t, true, cert, key, "")}, nil
}
func Server(ts []config.Transport, bridge, cert, key string) (obj, error) {
	var e error
	cert, e = filepath.Abs(cert)
	if e != nil {
		return nil, e
	}
	key, e = filepath.Abs(key)
	if e != nil {
		return nil, e
	}
	if e := config.ValidateTransports(ts); e != nil {
		return nil, e
	}
	host, port, e := net.SplitHostPort(bridge)
	if e != nil || !config.Loopback(bridge) {
		return nil, fmt.Errorf("loopback bridge required")
	}
	cidr := host + "/32"
	if strings.Contains(host, ":") {
		cidr = host + "/128"
	}
	ins := []obj{}
	for _, t := range ts {
		in, e := inbound(t, cert, key)
		if e != nil {
			return nil, e
		}
		ins = append(ins, in)
	}
	return obj{"log": obj{"loglevel": "warning", "access": "none"}, "inbounds": ins, "outbounds": []obj{{"protocol": "freedom", "settings": obj{"redirect": bridge, "finalRules": []obj{{"action": "allow", "network": "tcp", "ip": []string{cidr}, "port": port}, {"action": "block"}}}}}}, nil
}
func Client(t config.Transport, address, socks, ca string) (obj, error) {
	if !config.Supported(t.Protocol) || t.Protocol == "vless-tls" {
		return nil, fmt.Errorf("unsupported Xray protocol")
	}
	host, p, e := net.SplitHostPort(address)
	if e != nil {
		return nil, e
	}
	port, e := strconv.Atoi(p)
	if e != nil {
		return nil, e
	}
	sh, sp, e := net.SplitHostPort(socks)
	if e != nil || !config.Loopback(socks) {
		return nil, fmt.Errorf("loopback SOCKS required")
	}
	sn, _ := strconv.Atoi(sp)
	protocol := "vless"
	user := obj{"id": t.UUID, "encryption": "none"}
	if t.Protocol == "vless-reality" {
		user["flow"] = "xtls-rprx-vision"
	}
	settings := obj{"vnext": []obj{{"address": host, "port": port, "users": []obj{user}}}}
	if t.Protocol == "trojan-tls" {
		protocol = "trojan"
		settings = obj{"servers": []obj{{"address": host, "port": port, "password": t.Password}}}
	}
	return obj{"log": obj{"loglevel": "warning", "access": "none"}, "inbounds": []obj{{"listen": sh, "port": sn, "protocol": "socks", "settings": obj{"auth": "noauth", "udp": false}}}, "outbounds": []obj{{"protocol": protocol, "settings": settings, "streamSettings": stream(t, false, "", "", ca)}}}, nil
}
