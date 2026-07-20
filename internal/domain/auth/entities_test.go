package auth

import (
	"errors"
	"testing"
)

func TestNewIdentityRejectsBlankClaims(t *testing.T) {
	t.Parallel()

	_, err := NewIdentity("", "alice", "user", "session-1", "token-1")
	if !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("NewIdentity() error = %v, want ErrUnauthorized", err)
	}
}

func TestNewIdentityCopiesVerifiedClaims(t *testing.T) {
	t.Parallel()

	identity, err := NewIdentity("user-1", "alice", "user", "session-1", "token-1")
	if err != nil {
		t.Fatalf("NewIdentity() error = %v", err)
	}
	if identity.UserID != "user-1" || identity.Username != "alice" || identity.Role != "user" || identity.SessionID != "session-1" || identity.TokenID != "token-1" {
		t.Fatalf("NewIdentity() = %#v", identity)
	}
}
