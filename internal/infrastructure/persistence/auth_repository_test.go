package persistence

import (
	"context"
	"errors"
	"testing"
	"time"

	"drawpilot/internal/domain/auth"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestAuthRepositoryCreatesUserAndRejectsDuplicateUsername(t *testing.T) {
	repo := newSQLiteAuthRepository(t)
	ctx := context.Background()

	user, err := repo.CreateUser(ctx, auth.User{ID: "u1", Username: "alice", PasswordHash: "hash", Role: "user"})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if user.ID != "u1" || user.Username != "alice" {
		t.Fatalf("Create() = %#v", user)
	}

	_, err = repo.CreateUser(ctx, auth.User{ID: "u2", Username: "alice", PasswordHash: "hash", Role: "user"})
	if !errors.Is(err, auth.ErrUsernameTaken) {
		t.Fatalf("duplicate Create() error = %v, want ErrUsernameTaken", err)
	}
}

func TestHashPasswordRoundTrip(t *testing.T) {
	hash, err := HashPassword("correct-password")
	if err != nil {
		t.Fatalf("HashPassword() error = %v", err)
	}
	if hash == "correct-password" || !VerifyPassword(hash, "correct-password") {
		t.Fatalf("password hash did not verify securely: %q", hash)
	}
	if VerifyPassword(hash, "wrong-password") {
		t.Fatal("VerifyPassword() accepted an incorrect password")
	}
}

func TestConsumeAndRotateRejectsReusedOrExpiredRefreshToken(t *testing.T) {
	repo := newSQLiteAuthRepository(t)
	ctx := context.Background()
	now := time.Now().UTC()
	firstHash := HashRefreshToken("first")
	if err := repo.CreateSession(ctx, auth.Session{ID: "s1", UserID: "u1", RefreshHash: firstHash, ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatalf("Create(first session) error = %v", err)
	}
	if _, err := repo.ConsumeAndRotate(ctx, "s1", firstHash, auth.Session{ID: "s2", RefreshHash: HashRefreshToken("second"), ExpiresAt: now.Add(24 * time.Hour)}); err != nil {
		t.Fatalf("ConsumeAndRotate() error = %v", err)
	}
	if _, err := repo.ConsumeAndRotate(ctx, "s1", firstHash, auth.Session{ID: "s3", UserID: "u1", RefreshHash: HashRefreshToken("third"), ExpiresAt: now.Add(24 * time.Hour)}); !errors.Is(err, auth.ErrRefreshRejected) {
		t.Fatalf("reused ConsumeAndRotate() error = %v, want ErrRefreshRejected", err)
	}

	expiredHash := HashRefreshToken("expired")
	if err := repo.CreateSession(ctx, auth.Session{ID: "expired", UserID: "u1", RefreshHash: expiredHash, ExpiresAt: now.Add(-time.Second)}); err != nil {
		t.Fatalf("Create(expired session) error = %v", err)
	}
	if _, err := repo.ConsumeAndRotate(ctx, "expired", expiredHash, auth.Session{ID: "next", UserID: "u1", RefreshHash: HashRefreshToken("next"), ExpiresAt: now.Add(24 * time.Hour)}); !errors.Is(err, auth.ErrRefreshRejected) {
		t.Fatalf("expired ConsumeAndRotate() error = %v, want ErrRefreshRejected", err)
	}
}

func newSQLiteAuthRepository(t *testing.T) *AuthRepository {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	repo, err := NewAuthRepository(db)
	if err != nil {
		t.Fatalf("NewAuthRepository() error = %v", err)
	}
	return repo
}
