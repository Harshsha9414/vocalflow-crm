package auth

import (
	"testing"
	"time"
)

func TestTokenRoundTrip(t *testing.T) {
	issuer := NewTokenIssuer("test-secret", time.Hour)

	raw, err := issuer.Issue("65f000000000000000000001")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}

	claims, err := issuer.Parse(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if claims.UserID != "65f000000000000000000001" {
		t.Fatalf("unexpected subject: %q", claims.UserID)
	}
}

func TestTokenRejectsOtherSecret(t *testing.T) {
	a := NewTokenIssuer("secret-a", time.Hour)
	b := NewTokenIssuer("secret-b", time.Hour)

	raw, err := a.Issue("65f000000000000000000001")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if _, err := b.Parse(raw); err == nil {
		t.Fatal("token signed with another secret was accepted")
	}
}

func TestTokenRejectsExpired(t *testing.T) {
	issuer := NewTokenIssuer("test-secret", -time.Minute)
	raw, err := issuer.Issue("65f000000000000000000001")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if _, err := issuer.Parse(raw); err == nil {
		t.Fatal("expired token was accepted")
	}
}
