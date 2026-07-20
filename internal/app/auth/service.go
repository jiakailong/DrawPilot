package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	domainauth "drawpilot/internal/domain/auth"
	"github.com/google/uuid"
)

const (
	defaultRole          = "user"
	refreshSecretByteLen = 32
)

type Service struct {
	users      domainauth.UserRepository
	sessions   domainauth.SessionRepository
	tokens     domainauth.AccessIssuer
	passwords  domainauth.PasswordHasher
	accessTTL  time.Duration
	refreshTTL time.Duration
	now        func() time.Time
}

func NewService(users domainauth.UserRepository, sessions domainauth.SessionRepository, tokens domainauth.AccessIssuer, passwords domainauth.PasswordHasher, accessTTL, refreshTTL time.Duration) (*Service, error) {
	if users == nil || sessions == nil || tokens == nil || passwords == nil {
		return nil, fmt.Errorf("users, sessions, tokens and passwords are required")
	}
	if accessTTL <= 0 || refreshTTL <= 0 {
		return nil, fmt.Errorf("access and refresh token ttl must be positive")
	}
	return &Service{users: users, sessions: sessions, tokens: tokens, passwords: passwords, accessTTL: accessTTL, refreshTTL: refreshTTL, now: time.Now}, nil
}

func (s *Service) Register(ctx context.Context, username, password string) (domainauth.User, error) {
	if s == nil {
		return domainauth.User{}, fmt.Errorf("auth service is required")
	}
	username = strings.ToLower(strings.TrimSpace(username))
	if !utf8.ValidString(username) || utf8.RuneCountInString(username) < 3 || utf8.RuneCountInString(username) > 64 {
		return domainauth.User{}, fmt.Errorf("username must contain 3 to 64 UTF-8 characters")
	}
	passwordHash, err := s.passwords.Hash(password)
	if err != nil {
		return domainauth.User{}, err
	}
	return s.users.CreateUser(ctx, domainauth.User{Username: username, PasswordHash: passwordHash, Role: defaultRole})
}

func (s *Service) Login(ctx context.Context, username, password string) (domainauth.TokenPair, domainauth.Identity, error) {
	if s == nil {
		return domainauth.TokenPair{}, domainauth.Identity{}, fmt.Errorf("auth service is required")
	}
	user, err := s.users.FindByUsername(ctx, strings.ToLower(strings.TrimSpace(username)))
	if err != nil || user.Disabled || !s.passwords.Verify(user.PasswordHash, password) {
		return domainauth.TokenPair{}, domainauth.Identity{}, domainauth.ErrInvalidCredentials
	}
	return s.createLoginPair(ctx, user)
}

func (s *Service) Refresh(ctx context.Context, rawRefresh string) (domainauth.TokenPair, domainauth.Identity, error) {
	if s == nil {
		return domainauth.TokenPair{}, domainauth.Identity{}, fmt.Errorf("auth service is required")
	}
	sessionID, err := refreshSessionID(rawRefresh)
	if err != nil {
		return domainauth.TokenPair{}, domainauth.Identity{}, domainauth.ErrRefreshRejected
	}
	now := s.clock()
	replacementID := uuid.NewString()
	replacementRaw, err := newRefreshToken(replacementID)
	if err != nil {
		return domainauth.TokenPair{}, domainauth.Identity{}, fmt.Errorf("generate refresh token: %w", err)
	}
	replacement, err := s.sessions.ConsumeAndRotate(ctx, sessionID, domainauth.HashRefreshToken(rawRefresh), domainauth.Session{
		ID:          replacementID,
		RefreshHash: domainauth.HashRefreshToken(replacementRaw),
		ExpiresAt:   now.Add(s.refreshTTL),
	})
	if err != nil {
		if errors.Is(err, domainauth.ErrRefreshRejected) {
			return domainauth.TokenPair{}, domainauth.Identity{}, domainauth.ErrRefreshRejected
		}
		return domainauth.TokenPair{}, domainauth.Identity{}, err
	}
	user, err := s.users.FindByID(ctx, replacement.UserID)
	if err != nil || user.Disabled {
		return domainauth.TokenPair{}, domainauth.Identity{}, domainauth.ErrRefreshRejected
	}
	return s.issuePair(user, replacement.ID, replacementRaw, replacement.ExpiresAt)
}

func (s *Service) Logout(ctx context.Context, identity domainauth.Identity) error {
	if s == nil {
		return fmt.Errorf("auth service is required")
	}
	if _, err := domainauth.NewIdentity(identity.UserID, identity.Username, identity.Role, identity.SessionID, identity.TokenID); err != nil {
		return domainauth.ErrUnauthorized
	}
	return s.sessions.Revoke(ctx, identity.SessionID, s.clock())
}

func (s *Service) createLoginPair(ctx context.Context, user domainauth.User) (domainauth.TokenPair, domainauth.Identity, error) {
	sessionID := uuid.NewString()
	rawRefresh, err := newRefreshToken(sessionID)
	if err != nil {
		return domainauth.TokenPair{}, domainauth.Identity{}, fmt.Errorf("generate refresh token: %w", err)
	}
	now := s.clock()
	session := domainauth.Session{ID: sessionID, UserID: user.ID, RefreshHash: domainauth.HashRefreshToken(rawRefresh), ExpiresAt: now.Add(s.refreshTTL)}
	if err := s.sessions.CreateSession(ctx, session); err != nil {
		return domainauth.TokenPair{}, domainauth.Identity{}, err
	}
	return s.issuePair(user, session.ID, rawRefresh, session.ExpiresAt)
}

func (s *Service) issuePair(user domainauth.User, sessionID, rawRefresh string, refreshExpiresAt time.Time) (domainauth.TokenPair, domainauth.Identity, error) {
	identity, err := domainauth.NewIdentity(user.ID, user.Username, user.Role, sessionID, uuid.NewString())
	if err != nil {
		return domainauth.TokenPair{}, domainauth.Identity{}, err
	}
	accessToken, accessExpiresAt, err := s.tokens.Issue(identity, s.clock())
	if err != nil {
		return domainauth.TokenPair{}, domainauth.Identity{}, err
	}
	return domainauth.TokenPair{AccessToken: accessToken, AccessExpiresAt: accessExpiresAt, RefreshToken: rawRefresh, RefreshExpiresAt: refreshExpiresAt}, identity, nil
}

func (s *Service) clock() time.Time {
	if s.now == nil {
		return time.Now().UTC()
	}
	return s.now().UTC()
}

func newRefreshToken(sessionID string) (string, error) {
	if _, err := uuid.Parse(sessionID); err != nil {
		return "", fmt.Errorf("invalid session id: %w", err)
	}
	secret := make([]byte, refreshSecretByteLen)
	if _, err := rand.Read(secret); err != nil {
		return "", err
	}
	return sessionID + "." + base64.RawURLEncoding.EncodeToString(secret), nil
}

func refreshSessionID(rawRefresh string) (string, error) {
	parts := strings.Split(rawRefresh, ".")
	if len(parts) != 2 {
		return "", fmt.Errorf("invalid refresh token")
	}
	if _, err := uuid.Parse(parts[0]); err != nil {
		return "", fmt.Errorf("invalid refresh token: %w", err)
	}
	secret, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(secret) != refreshSecretByteLen {
		return "", fmt.Errorf("invalid refresh token")
	}
	return parts[0], nil
}
