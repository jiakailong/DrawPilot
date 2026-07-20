package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	domainauth "drawpilot/internal/domain/auth"
)

func TestServiceRefreshRotatesSessionAndRejectsReuse(t *testing.T) {
	service := newAuthService(t)
	ctx := context.Background()
	if _, err := service.Register(ctx, "alice", "correct-password"); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	first, identity, err := service.Login(ctx, "alice", "correct-password")
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	if first.AccessToken == "" || first.RefreshToken == "" || identity.UserID == "" {
		t.Fatalf("Login() pair=%#v identity=%#v", first, identity)
	}
	second, _, err := service.Refresh(ctx, first.RefreshToken)
	if err != nil || second.AccessToken == "" || second.RefreshToken == first.RefreshToken {
		t.Fatalf("Refresh() pair=%#v err=%v", second, err)
	}
	if _, _, err := service.Refresh(ctx, first.RefreshToken); !errors.Is(err, domainauth.ErrRefreshRejected) {
		t.Fatalf("reused Refresh() error = %v, want ErrRefreshRejected", err)
	}
}

type fakeUsers struct{ byName map[string]domainauth.User }

func (r *fakeUsers) CreateUser(_ context.Context, user domainauth.User) (domainauth.User, error) {
	key := strings.ToLower(user.Username)
	if _, exists := r.byName[key]; exists {
		return domainauth.User{}, domainauth.ErrUsernameTaken
	}
	user.ID = "user-" + key
	r.byName[key] = user
	return user, nil
}
func (r *fakeUsers) FindByUsername(_ context.Context, username string) (domainauth.User, error) {
	user, ok := r.byName[strings.ToLower(username)]
	if !ok {
		return domainauth.User{}, domainauth.ErrInvalidCredentials
	}
	return user, nil
}
func (r *fakeUsers) FindByID(_ context.Context, userID string) (domainauth.User, error) {
	for _, user := range r.byName {
		if user.ID == userID {
			return user, nil
		}
	}
	return domainauth.User{}, domainauth.ErrUnauthorized
}

type fakeSessions struct{ sessions map[string]domainauth.Session }

func (r *fakeSessions) CreateSession(_ context.Context, session domainauth.Session) error {
	r.sessions[session.ID] = session
	return nil
}
func (r *fakeSessions) ConsumeAndRotate(_ context.Context, sessionID, refreshHash string, replacement domainauth.Session) (domainauth.Session, error) {
	current, ok := r.sessions[sessionID]
	if !ok || current.RefreshHash != refreshHash || current.RevokedAt != nil || !current.ExpiresAt.After(time.Now()) {
		return domainauth.Session{}, domainauth.ErrRefreshRejected
	}
	now := time.Now()
	current.RevokedAt = &now
	r.sessions[sessionID] = current
	replacement.UserID = current.UserID
	r.sessions[replacement.ID] = replacement
	return replacement, nil
}
func (r *fakeSessions) Revoke(_ context.Context, sessionID string, revokedAt time.Time) error {
	session := r.sessions[sessionID]
	session.RevokedAt = &revokedAt
	r.sessions[sessionID] = session
	return nil
}
func (r *fakeSessions) IsActive(_ context.Context, sessionID, userID string, now time.Time) (bool, error) {
	session, ok := r.sessions[sessionID]
	return ok && session.UserID == userID && session.RevokedAt == nil && session.ExpiresAt.After(now), nil
}

type fakeIssuer struct{}

func (fakeIssuer) Issue(identity domainauth.Identity, now time.Time) (string, time.Time, error) {
	return "access-" + identity.TokenID, now.Add(15 * time.Minute), nil
}
func (fakeIssuer) Verify(context.Context, string, time.Time) (domainauth.Identity, error) {
	return domainauth.Identity{}, domainauth.ErrUnauthorized
}

type fakeHasher struct{}

func (fakeHasher) Hash(password string) (string, error) { return "hash:" + password, nil }
func (fakeHasher) Verify(encodedHash, password string) bool {
	return encodedHash == "hash:"+password
}

func newAuthService(t *testing.T) *Service {
	t.Helper()
	service, err := NewService(&fakeUsers{byName: map[string]domainauth.User{}}, &fakeSessions{sessions: map[string]domainauth.Session{}}, fakeIssuer{}, fakeHasher{}, 15*time.Minute, 14*24*time.Hour)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	return service
}
