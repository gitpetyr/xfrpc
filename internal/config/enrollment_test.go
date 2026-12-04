package config

import (
	"strings"
	"testing"
)

func TestEnrollmentValidation(t *testing.T) {
	encoded, e := EncodeEnrollment(Enrollment{ID: "home", Secret: strings.Repeat("a", 64), Protocol: "vless-tls", UUID: "a0123456-1234-1234-1234-123456789abc", ServerName: "localhost"})
	if e != nil {
		t.Fatal(e)
	}
	c, e := Resolve(Agent{Server: "localhost:8443", Protocol: "vless-tls", Token: encoded})
	if e != nil || !c.Remote || c.ID != "home" || len(c.Token) != 64 {
		t.Fatal("minimal enrollment failed", e)
	}
	if _, e = Resolve(Agent{Protocol: "trojan-tls", Token: encoded}); e == nil {
		t.Fatal("protocol downgrade/mismatch accepted")
	}
	for _, v := range []string{TokenPrefix + "!", TokenPrefix + strings.Repeat("A", 65536)} {
		if _, e = Resolve(Agent{Token: v}); e == nil {
			t.Fatal("malformed enrollment accepted")
		}
	}
	encoded, e = EncodeEnrollment(Enrollment{Protocol: "vless-reality", Transport: &Transport{Protocol: "vless-reality", PrivateKey: "server-key"}})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Resolve(Agent{Token: encoded}); e == nil {
		t.Fatal("token containing server private key accepted")
	}
}
