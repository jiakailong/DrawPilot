package persistence

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"drawpilot/internal/domain/auth"
	"github.com/google/uuid"
	"golang.org/x/crypto/argon2"
	"gorm.io/gorm"
)

type userModel struct {
	ID           string `gorm:"primaryKey;size:36"`
	Username     string `gorm:"uniqueIndex;size:64;not null"`
	PasswordHash string `gorm:"size:255;not null"`
	Role         string `gorm:"size:32;not null"`
	Disabled     bool   `gorm:"not null"`
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

func (userModel) TableName() string { return "users" }

type authSessionModel struct {
	ID          string     `gorm:"primaryKey;size:36"`
	UserID      string     `gorm:"index;size:36;not null"`
	RefreshHash string     `gorm:"uniqueIndex;size:64;not null"`
	ExpiresAt   time.Time  `gorm:"index;not null"`
	RevokedAt   *time.Time `gorm:"index"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func (authSessionModel) TableName() string { return "auth_sessions" }

// AuthRepository persists users and refresh sessions. The database holds only
// the SHA-256 representation of a refresh token; the original token never
// crosses the repository boundary after it has been issued.
type AuthRepository struct{ db *gorm.DB }

func NewAuthRepository(db *gorm.DB) (*AuthRepository, error) {
	if db == nil {
		return nil, fmt.Errorf("mysql database is required for auth repository")
	}
	if err := db.AutoMigrate(&userModel{}, &authSessionModel{}); err != nil {
		return nil, fmt.Errorf("migrate authentication tables: %w", err)
	}
	return &AuthRepository{db: db}, nil
}

func (r *AuthRepository) CreateUser(ctx context.Context, user auth.User) (auth.User, error) {
	if r == nil || r.db == nil {
		return auth.User{}, fmt.Errorf("auth repository is required")
	}
	user.ID = strings.TrimSpace(user.ID)
	user.Username = normalizeUsername(user.Username)
	user.Role = strings.TrimSpace(user.Role)
	if user.ID == "" {
		user.ID = uuid.NewString()
	}
	if user.Username == "" || user.PasswordHash == "" || user.Role == "" {
		return auth.User{}, fmt.Errorf("user id, username, password hash and role are required")
	}
	row := userModel{ID: user.ID, Username: user.Username, PasswordHash: user.PasswordHash, Role: user.Role, Disabled: user.Disabled}
	if err := r.db.WithContext(ctx).Create(&row).Error; err != nil {
		if isUniqueConstraint(err) {
			return auth.User{}, auth.ErrUsernameTaken
		}
		return auth.User{}, fmt.Errorf("create user: %w", err)
	}
	return userFromModel(row), nil
}

func (r *AuthRepository) FindByUsername(ctx context.Context, username string) (auth.User, error) {
	if r == nil || r.db == nil {
		return auth.User{}, fmt.Errorf("auth repository is required")
	}
	var row userModel
	err := r.db.WithContext(ctx).Where("username = ?", normalizeUsername(username)).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return auth.User{}, auth.ErrInvalidCredentials
	}
	if err != nil {
		return auth.User{}, fmt.Errorf("find user by username: %w", err)
	}
	return userFromModel(row), nil
}

func (r *AuthRepository) FindByID(ctx context.Context, userID string) (auth.User, error) {
	if r == nil || r.db == nil {
		return auth.User{}, fmt.Errorf("auth repository is required")
	}
	var row userModel
	err := r.db.WithContext(ctx).Where("id = ?", strings.TrimSpace(userID)).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return auth.User{}, auth.ErrUnauthorized
	}
	if err != nil {
		return auth.User{}, fmt.Errorf("find user by id: %w", err)
	}
	return userFromModel(row), nil
}

func (r *AuthRepository) CreateSession(ctx context.Context, session auth.Session) error {
	if r == nil || r.db == nil {
		return fmt.Errorf("auth repository is required")
	}
	if strings.TrimSpace(session.ID) == "" || strings.TrimSpace(session.UserID) == "" || strings.TrimSpace(session.RefreshHash) == "" || session.ExpiresAt.IsZero() {
		return fmt.Errorf("session id, user id, refresh hash and expiry are required")
	}
	row := authSessionModel{ID: strings.TrimSpace(session.ID), UserID: strings.TrimSpace(session.UserID), RefreshHash: strings.TrimSpace(session.RefreshHash), ExpiresAt: session.ExpiresAt.UTC(), RevokedAt: session.RevokedAt}
	if err := r.db.WithContext(ctx).Create(&row).Error; err != nil {
		if isUniqueConstraint(err) {
			return auth.ErrRefreshRejected
		}
		return fmt.Errorf("create auth session: %w", err)
	}
	return nil
}

func (r *AuthRepository) ConsumeAndRotate(ctx context.Context, sessionID, refreshHash string, replacement auth.Session) (auth.Session, error) {
	if r == nil || r.db == nil {
		return auth.Session{}, fmt.Errorf("auth repository is required")
	}
	sessionID = strings.TrimSpace(sessionID)
	refreshHash = strings.TrimSpace(refreshHash)
	replacement.ID = strings.TrimSpace(replacement.ID)
	replacement.UserID = strings.TrimSpace(replacement.UserID)
	replacement.RefreshHash = strings.TrimSpace(replacement.RefreshHash)
	if sessionID == "" || refreshHash == "" || replacement.ID == "" || replacement.RefreshHash == "" || replacement.ExpiresAt.IsZero() {
		return auth.Session{}, auth.ErrRefreshRejected
	}
	now := time.Now().UTC()
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current authSessionModel
		if err := tx.Where("id = ? AND refresh_hash = ? AND revoked_at IS NULL AND expires_at > ?", sessionID, refreshHash, now).Take(&current).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return auth.ErrRefreshRejected
			}
			return fmt.Errorf("find refresh session: %w", err)
		}
		result := tx.Model(&authSessionModel{}).Where("id = ? AND refresh_hash = ? AND revoked_at IS NULL AND expires_at > ?", sessionID, refreshHash, now).Update("revoked_at", now)
		if result.Error != nil {
			return fmt.Errorf("revoke consumed refresh session: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			return auth.ErrRefreshRejected
		}
		if replacement.UserID != "" && replacement.UserID != current.UserID {
			return auth.ErrRefreshRejected
		}
		replacement.UserID = current.UserID
		replacement.ExpiresAt = replacement.ExpiresAt.UTC()
		row := authSessionModel{ID: replacement.ID, UserID: replacement.UserID, RefreshHash: replacement.RefreshHash, ExpiresAt: replacement.ExpiresAt}
		if err := tx.Create(&row).Error; err != nil {
			return fmt.Errorf("create rotated refresh session: %w", err)
		}
		return nil
	})
	if err != nil {
		return auth.Session{}, err
	}
	return replacement, nil
}

func (r *AuthRepository) Revoke(ctx context.Context, sessionID string, revokedAt time.Time) error {
	if r == nil || r.db == nil {
		return fmt.Errorf("auth repository is required")
	}
	result := r.db.WithContext(ctx).Model(&authSessionModel{}).Where("id = ? AND revoked_at IS NULL", strings.TrimSpace(sessionID)).Update("revoked_at", revokedAt.UTC())
	if result.Error != nil {
		return fmt.Errorf("revoke auth session: %w", result.Error)
	}
	return nil
}

func (r *AuthRepository) IsActive(ctx context.Context, sessionID, userID string, now time.Time) (bool, error) {
	if r == nil || r.db == nil {
		return false, fmt.Errorf("auth repository is required")
	}
	var count int64
	err := r.db.WithContext(ctx).Model(&authSessionModel{}).Where("id = ? AND user_id = ? AND revoked_at IS NULL AND expires_at > ?", strings.TrimSpace(sessionID), strings.TrimSpace(userID), now.UTC()).Count(&count).Error
	if err != nil {
		return false, fmt.Errorf("check auth session: %w", err)
	}
	return count == 1, nil
}

func userFromModel(row userModel) auth.User {
	return auth.User{ID: row.ID, Username: row.Username, PasswordHash: row.PasswordHash, Role: row.Role, Disabled: row.Disabled}
}

func normalizeUsername(username string) string {
	return strings.ToLower(strings.TrimSpace(username))
}

func isUniqueConstraint(err error) bool {
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "duplicate") || strings.Contains(message, "unique")
}

const (
	argonMemory      uint32 = 64 * 1024
	argonIterations  uint32 = 3
	argonParallelism uint8  = 2
	argonKeyLength   uint32 = 32
	argonSaltLength         = 16
)

func HashPassword(password string) (string, error) {
	if !utf8.ValidString(password) || utf8.RuneCountInString(password) < 8 || utf8.RuneCountInString(password) > 72 {
		return "", fmt.Errorf("password must be valid UTF-8 and contain 8 to 72 characters")
	}
	salt := make([]byte, argonSaltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate password salt: %w", err)
	}
	hash := argon2.IDKey([]byte(password), salt, argonIterations, argonMemory, argonParallelism, argonKeyLength)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s", argonMemory, argonIterations, argonParallelism, base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(hash)), nil
}

func VerifyPassword(encodedHash, password string) bool {
	if !utf8.ValidString(password) {
		return false
	}
	parts := strings.Split(encodedHash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != "v=19" {
		return false
	}
	var memory, iterations uint32
	var parallelism uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &iterations, &parallelism); err != nil || memory == 0 || iterations == 0 || parallelism == 0 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < argonSaltLength {
		return false
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(expected) != int(argonKeyLength) {
		return false
	}
	actual := argon2.IDKey([]byte(password), salt, iterations, memory, parallelism, uint32(len(expected)))
	return subtle.ConstantTimeCompare(actual, expected) == 1
}

func HashRefreshToken(raw string) string {
	return auth.HashRefreshToken(raw)
}

type Argon2PasswordHasher struct{}

func (Argon2PasswordHasher) Hash(password string) (string, error) { return HashPassword(password) }

func (Argon2PasswordHasher) Verify(encodedHash, password string) bool {
	return VerifyPassword(encodedHash, password)
}
