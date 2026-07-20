package auth

import (
	"strings"
	"time"
)

// Identity contains claims that have already been verified by the access-token
// issuer. It is the only permitted source of an API caller's user identity.
type Identity struct {
	UserID    string
	Username  string
	Role      string
	SessionID string
	TokenID   string
}

func NewIdentity(userID, username, role, sessionID, tokenID string) (Identity, error) {
	identity := Identity{
		UserID:    strings.TrimSpace(userID),
		Username:  strings.TrimSpace(username),
		Role:      strings.TrimSpace(role),
		SessionID: strings.TrimSpace(sessionID),
		TokenID:   strings.TrimSpace(tokenID),
	}
	if identity.UserID == "" || identity.Username == "" || identity.Role == "" || identity.SessionID == "" || identity.TokenID == "" {
		return Identity{}, ErrUnauthorized
	}
	return identity, nil
}

type User struct {
	ID           string
	Username     string
	PasswordHash string
	Role         string
	Disabled     bool
}

type Session struct {
	ID          string
	UserID      string
	RefreshHash string
	ExpiresAt   time.Time
	RevokedAt   *time.Time
}

type TokenPair struct {
	AccessToken      string
	AccessExpiresAt  time.Time
	RefreshToken     string
	RefreshExpiresAt time.Time
}
