package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	domainauth "drawpilot/internal/domain/auth"
	"github.com/gin-gonic/gin"
)

func TestRequireIdentityRejectsMissingBearerToken(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(RequireIdentity(fakeAccessIssuer{}, fakeActiveSessions{}))
	router.GET("/api/v1/protected", func(c *gin.Context) { c.Status(http.StatusNoContent) })

	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/protected", nil))
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusUnauthorized)
	}
}

type fakeAccessIssuer struct{}

func (fakeAccessIssuer) Issue(domainauth.Identity, time.Time) (string, time.Time, error) {
	return "", time.Time{}, nil
}
func (fakeAccessIssuer) Verify(_ context.Context, _ string, _ time.Time) (domainauth.Identity, error) {
	return domainauth.Identity{}, domainauth.ErrUnauthorized
}

type fakeActiveSessions struct{}

func (fakeActiveSessions) CreateSession(context.Context, domainauth.Session) error { return nil }
func (fakeActiveSessions) ConsumeAndRotate(context.Context, string, string, domainauth.Session) (domainauth.Session, error) {
	return domainauth.Session{}, domainauth.ErrRefreshRejected
}
func (fakeActiveSessions) Revoke(context.Context, string, time.Time) error { return nil }
func (fakeActiveSessions) IsActive(context.Context, string, string, time.Time) (bool, error) {
	return false, nil
}
