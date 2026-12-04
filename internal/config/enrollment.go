package config

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
)

const TokenPrefix = "xfrp1."

type Enrollment struct {
	ID         string     `json:"id"`
	Secret     string     `json:"secret"`
	UUID       string     `json:"uuid,omitempty"`
	CA         string     `json:"ca,omitempty"`
	ServerName string     `json:"server_name"`
	Protocol   string     `json:"protocol"`
	Transport  *Transport `json:"transport,omitempty"`
}

func EncodeEnrollment(e Enrollment) (string, error) {
	b, err := json.Marshal(e)
	if err != nil {
		return "", err
	}
	return TokenPrefix + base64.RawURLEncoding.EncodeToString(b), nil
}
func Resolve(c Agent) (Agent, error) {
	if !strings.HasPrefix(c.Token, TokenPrefix) {
		return c, nil
	}
	if len(c.Token) > 65536 {
		return c, fmt.Errorf("enrollment token too large")
	}
	b, e := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(c.Token, TokenPrefix))
	if e != nil {
		return c, fmt.Errorf("invalid enrollment token")
	}
	var claim Enrollment
	if e = json.Unmarshal(b, &claim); e != nil {
		return c, fmt.Errorf("invalid enrollment token")
	}
	if c.Protocol == "" {
		c.Protocol = claim.Protocol
	}
	if c.Protocol != claim.Protocol || !Supported(c.Protocol) {
		return c, fmt.Errorf("token protocol does not match selected protocol")
	}
	if c.Protocol == "vless-tls" && claim.Transport != nil {
		return c, fmt.Errorf("native TLS token must not contain an Xray transport")
	}
	if c.Protocol != "vless-tls" && (claim.Transport == nil || claim.Transport.Protocol != c.Protocol || claim.Transport.PrivateKey != "") {
		return c, fmt.Errorf("invalid transport in enrollment token")
	}
	c.ID = claim.ID
	c.Token = claim.Secret
	c.UUID = claim.UUID
	c.ServerName = claim.ServerName
	c.CAPEM = claim.CA
	c.Transport = claim.Transport
	c.Remote = true
	return c, nil
}
