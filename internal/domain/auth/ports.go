package auth

import (
	"context"
	"time"
)

type UserRepository interface {
	CreateUser(ctx context.Context, user User) (User, error)
	FindByUsername(ctx context.Context, username string) (User, error)
	FindByID(ctx context.Context, userID string) (User, error)
}

type SessionRepository interface {
	CreateSession(ctx context.Context, session Session) error
	ConsumeAndRotate(ctx context.Context, sessionID, refreshHash string, replacement Session) (Session, error)
	Revoke(ctx context.Context, sessionID string, revokedAt time.Time) error
	IsActive(ctx context.Context, sessionID, userID string, now time.Time) (bool, error)
}

type AccessIssuer interface {
	Issue(identity Identity, now time.Time) (token string, expiresAt time.Time, err error)
	Verify(ctx context.Context, token string, now time.Time) (Identity, error)
}

type PasswordHasher interface {
	Hash(password string) (string, error)
	Verify(encodedHash, password string) bool
}
