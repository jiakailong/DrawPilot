package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	authapp "drawpilot/internal/app/auth"
	domainauth "drawpilot/internal/domain/auth"
	"github.com/gin-gonic/gin"
)

func TestAuthRoutesRegisterLoginAndRefresh(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service, err := authapp.NewService(&httpAuthUsers{byName: map[string]domainauth.User{}}, &httpAuthSessions{byID: map[string]domainauth.Session{}}, httpAuthIssuer{}, httpAuthHasher{}, 15*time.Minute, 14*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	RegisterAuthRoutes(router, service, false)

	register := performJSONRequest(router, http.MethodPost, "/api/v1/auth/register", `{"username":"alice","password":"correct-password"}`)
	if register.Code != http.StatusCreated {
		t.Fatalf("register status = %d body=%s", register.Code, register.Body.String())
	}
	login := performJSONRequest(router, http.MethodPost, "/api/v1/auth/login", `{"username":"alice","password":"correct-password"}`)
	if login.Code != http.StatusOK || !strings.Contains(login.Body.String(), `"accessToken":"access-`) {
		t.Fatalf("login status = %d body=%s", login.Code, login.Body.String())
	}
	refreshCookie := login.Result().Cookies()
	if len(refreshCookie) != 1 || refreshCookie[0].Name != refreshCookieName || !refreshCookie[0].HttpOnly || refreshCookie[0].Path != "/api/v1/auth" {
		t.Fatalf("login refresh cookie = %#v", refreshCookie)
	}
	refreshRequest := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil)
	refreshRequest.AddCookie(refreshCookie[0])
	refresh := httptest.NewRecorder()
	router.ServeHTTP(refresh, refreshRequest)
	if refresh.Code != http.StatusOK || !strings.Contains(refresh.Body.String(), `"accessToken":"access-`) {
		t.Fatalf("refresh status = %d body=%s", refresh.Code, refresh.Body.String())
	}
}

func TestAuthRegisterCreatesAuthenticatedSessionForNewUser(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service, err := authapp.NewService(&httpAuthUsers{byName: map[string]domainauth.User{}}, &httpAuthSessions{byID: map[string]domainauth.Session{}}, httpAuthIssuer{}, httpAuthHasher{}, 15*time.Minute, 14*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	RegisterAuthRoutes(router, service, false)

	register := performJSONRequest(router, http.MethodPost, "/api/v1/auth/register", `{"username":"new-user","password":"correct-password"}`)
	if register.Code != http.StatusCreated || !strings.Contains(register.Body.String(), `"accessToken":"access-`) {
		t.Fatalf("register status = %d body=%s", register.Code, register.Body.String())
	}
	cookies := register.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != refreshCookieName || !cookies[0].HttpOnly {
		t.Fatalf("register refresh cookie = %#v", cookies)
	}
}

func TestAuthRoutesReturnJSONServiceUnavailableWhenAuthenticationIsDisabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	RegisterAuthRoutes(router, nil, false)

	response := performJSONRequest(router, http.MethodPost, "/api/v1/auth/login", `{"username":"alice","password":"correct-password"}`)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d body=%s", response.Code, response.Body.String())
	}
	if got := response.Header().Get("Content-Type"); !strings.Contains(got, "application/json") {
		t.Fatalf("content-type = %q, want JSON", got)
	}
	if !strings.Contains(response.Body.String(), `"info":"authentication service is disabled"`) {
		t.Fatalf("body = %s", response.Body.String())
	}
}

func performJSONRequest(router http.Handler, method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

type httpAuthUsers struct{ byName map[string]domainauth.User }

func (r *httpAuthUsers) CreateUser(_ context.Context, user domainauth.User) (domainauth.User, error) {
	key := strings.ToLower(user.Username)
	if _, exists := r.byName[key]; exists {
		return domainauth.User{}, domainauth.ErrUsernameTaken
	}
	user.ID = "user-" + key
	r.byName[key] = user
	return user, nil
}
func (r *httpAuthUsers) FindByUsername(_ context.Context, username string) (domainauth.User, error) {
	user, ok := r.byName[strings.ToLower(username)]
	if !ok {
		return domainauth.User{}, domainauth.ErrInvalidCredentials
	}
	return user, nil
}
func (r *httpAuthUsers) FindByID(_ context.Context, userID string) (domainauth.User, error) {
	for _, user := range r.byName {
		if user.ID == userID {
			return user, nil
		}
	}
	return domainauth.User{}, domainauth.ErrUnauthorized
}

type httpAuthSessions struct{ byID map[string]domainauth.Session }

func (r *httpAuthSessions) CreateSession(_ context.Context, session domainauth.Session) error {
	r.byID[session.ID] = session
	return nil
}
func (r *httpAuthSessions) ConsumeAndRotate(_ context.Context, id, hash string, next domainauth.Session) (domainauth.Session, error) {
	current, ok := r.byID[id]
	if !ok || current.RefreshHash != hash || current.RevokedAt != nil {
		return domainauth.Session{}, domainauth.ErrRefreshRejected
	}
	now := time.Now()
	current.RevokedAt = &now
	r.byID[id] = current
	next.UserID = current.UserID
	r.byID[next.ID] = next
	return next, nil
}
func (r *httpAuthSessions) Revoke(_ context.Context, id string, at time.Time) error {
	session := r.byID[id]
	session.RevokedAt = &at
	r.byID[id] = session
	return nil
}
func (r *httpAuthSessions) IsActive(_ context.Context, id, userID string, now time.Time) (bool, error) {
	session, ok := r.byID[id]
	return ok && session.UserID == userID && session.RevokedAt == nil && session.ExpiresAt.After(now), nil
}

type httpAuthIssuer struct{}

func (httpAuthIssuer) Issue(identity domainauth.Identity, _ time.Time) (string, time.Time, error) {
	return "access-" + identity.TokenID, time.Now().Add(15 * time.Minute), nil
}
func (httpAuthIssuer) Verify(context.Context, string, time.Time) (domainauth.Identity, error) {
	return domainauth.Identity{}, domainauth.ErrUnauthorized
}

type httpAuthHasher struct{}

func (httpAuthHasher) Hash(password string) (string, error) { return "hash:" + password, nil }
func (httpAuthHasher) Verify(hash, password string) bool    { return hash == "hash:"+password }
