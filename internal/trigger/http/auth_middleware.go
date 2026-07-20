package http

import (
	"net/http"
	"strings"
	"time"

	"drawpilot/internal/api/response"
	domainauth "drawpilot/internal/domain/auth"
	"drawpilot/pkg/types"
	"github.com/gin-gonic/gin"
)

const identityContextKey = "drawpilot.auth.identity"

// RequireIdentity protects every versioned API route except the explicit auth
// exchange endpoints. Callers never supply a user ID in request JSON; their
// verified access-token identity is attached to the request context instead.
func RequireIdentity(tokens domainauth.AccessIssuer, sessions domainauth.SessionRepository) gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.Request.URL.Path
		if !strings.HasPrefix(path, "/api/v1/") || path == "/api/v1/auth/register" || path == "/api/v1/auth/login" || path == "/api/v1/auth/refresh" {
			c.Next()
			return
		}
		if tokens == nil || sessions == nil {
			abortUnauthorized(c)
			return
		}
		authorization := strings.TrimSpace(c.GetHeader("Authorization"))
		parts := strings.Fields(authorization)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || strings.TrimSpace(parts[1]) == "" {
			abortUnauthorized(c)
			return
		}
		identity, err := tokens.Verify(c.Request.Context(), parts[1], time.Now().UTC())
		if err != nil {
			abortUnauthorized(c)
			return
		}
		active, err := sessions.IsActive(c.Request.Context(), identity.SessionID, identity.UserID, time.Now().UTC())
		if err != nil || !active {
			abortUnauthorized(c)
			return
		}
		SetIdentity(c, identity)
		c.Next()
	}
}

func SetIdentity(c *gin.Context, identity domainauth.Identity) {
	if c != nil {
		c.Set(identityContextKey, identity)
	}
}

func IdentityFromContext(c *gin.Context) (domainauth.Identity, bool) {
	if c == nil {
		return domainauth.Identity{}, false
	}
	value, exists := c.Get(identityContextKey)
	identity, ok := value.(domainauth.Identity)
	if !exists || !ok {
		return domainauth.Identity{}, false
	}
	verified, err := domainauth.NewIdentity(identity.UserID, identity.Username, identity.Role, identity.SessionID, identity.TokenID)
	return verified, err == nil
}

func abortUnauthorized(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusUnauthorized, response.Failure(types.CodeUnauthorized, types.InfoUnauthorized))
}
