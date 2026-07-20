package auth

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	domainauth "drawpilot/internal/domain/auth"
	"github.com/golang-jwt/jwt/v5"
)

func TestIssuerIssuesAndVerifiesAccessIdentity(t *testing.T) {
	issuer, privateKey := newTestIssuer(t, "drawpilot-api")
	now := time.Date(2026, 7, 18, 12, 0, 0, 0, time.UTC)
	identity, err := domainauth.NewIdentity("user-1", "alice", "user", "session-1", "token-1")
	if err != nil {
		t.Fatal(err)
	}

	token, expiresAt, err := issuer.Issue(identity, now)
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	if !expiresAt.Equal(now.Add(15 * time.Minute)) {
		t.Fatalf("expiresAt = %s", expiresAt)
	}
	verified, err := issuer.Verify(context.Background(), token, now.Add(time.Second))
	if err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if verified != identity {
		t.Fatalf("Verify() = %#v, want %#v", verified, identity)
	}

	_ = privateKey
}

func TestIssuerRejectsWrongAlgorithmAudienceAndTokenType(t *testing.T) {
	issuer, privateKey := newTestIssuer(t, "drawpilot-api")
	now := time.Date(2026, 7, 18, 12, 0, 0, 0, time.UTC)
	for _, token := range []string{
		hs256Token(t, now),
		signedAccessToken(t, privateKey, "other-audience", "access", now, now.Add(time.Minute)),
		signedAccessToken(t, privateKey, "drawpilot-api", "refresh", now, now.Add(time.Minute)),
		signedAccessToken(t, privateKey, "drawpilot-api", "access", now.Add(-2*time.Hour), now.Add(-time.Hour)),
	} {
		if _, err := issuer.Verify(context.Background(), token, now); !errors.Is(err, domainauth.ErrUnauthorized) {
			t.Fatalf("Verify() error = %v, want ErrUnauthorized", err)
		}
	}
}

func newTestIssuer(t *testing.T, audience string) (*Issuer, ed25519.PrivateKey) {
	t.Helper()
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	issuer, err := NewIssuer(privateKey, publicKey, "drawpilot", audience, 15*time.Minute)
	if err != nil {
		t.Fatalf("NewIssuer() error = %v", err)
	}
	return issuer, privateKey
}

func hs256Token(t *testing.T, now time.Time) string {
	t.Helper()
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"iss": "drawpilot", "aud": "drawpilot-api", "sub": "user-1", "sid": "session-1", "jti": "token-1", "typ": "access", "iat": now.Unix(), "exp": now.Add(time.Minute).Unix(),
	})
	encoded, err := token.SignedString([]byte("not-an-ed25519-key"))
	if err != nil {
		t.Fatalf("sign HS256 token: %v", err)
	}
	return encoded
}

func signedAccessToken(t *testing.T, privateKey ed25519.PrivateKey, audience, tokenType string, issuedAt, expiresAt time.Time) string {
	t.Helper()
	token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, jwt.MapClaims{
		"iss": "drawpilot", "aud": audience, "sub": "user-1", "username": "alice", "role": "user", "sid": "session-1", "jti": "token-1", "typ": tokenType, "iat": issuedAt.Unix(), "exp": expiresAt.Unix(),
	})
	encoded, err := token.SignedString(privateKey)
	if err != nil {
		t.Fatalf("sign EdDSA token: %v", err)
	}
	return encoded
}
