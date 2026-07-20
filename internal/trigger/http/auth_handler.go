package http

import (
	"errors"
	"net/http"
	"time"

	"drawpilot/internal/api/dto"
	"drawpilot/internal/api/response"
	authapp "drawpilot/internal/app/auth"
	domainauth "drawpilot/internal/domain/auth"
	"drawpilot/pkg/types"
	"github.com/gin-gonic/gin"
)

const refreshCookieName = "drawpilot_refresh"

func RegisterAuthRoutes(router gin.IRouter, service *authapp.Service, cookieSecure bool) {
	if router == nil {
		return
	}
	group := router.Group("/api/v1/auth")
	if service == nil {
		disabled := authenticationDisabled()
		group.POST("/register", disabled)
		group.POST("/login", disabled)
		group.POST("/refresh", disabled)
		group.POST("/logout", disabled)
		return
	}
	group.POST("/register", registerAuth(service, cookieSecure))
	group.POST("/login", loginAuth(service, cookieSecure))
	group.POST("/refresh", refreshAuth(service, cookieSecure))
	group.POST("/logout", logoutAuth(service, cookieSecure))
}

func authenticationDisabled() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, response.Failure(types.CodeUnknownError, "authentication service is disabled"))
	}
}

func registerAuth(service *authapp.Service, cookieSecure bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		var request dto.RegisterRequest
		if err := c.ShouldBindJSON(&request); err != nil {
			writeAuthError(c, http.StatusBadRequest, types.CodeIllegalParameter, err.Error())
			return
		}
		_, err := service.Register(c.Request.Context(), request.Username, request.Password)
		if err != nil {
			if errors.Is(err, domainauth.ErrUsernameTaken) {
				writeAuthError(c, http.StatusConflict, types.CodeConflict, types.InfoConflict)
				return
			}
			writeAuthError(c, http.StatusBadRequest, types.CodeIllegalParameter, err.Error())
			return
		}
		pair, identity, err := service.Login(c.Request.Context(), request.Username, request.Password)
		if err != nil {
			writeAuthError(c, http.StatusInternalServerError, types.CodeUnknownError, types.InfoUnknownError)
			return
		}
		setRefreshCookie(c, pair.RefreshToken, pair.RefreshExpiresAt, cookieSecure)
		c.JSON(http.StatusCreated, response.Success(tokenResponse(pair, identity)))
	}
}

func loginAuth(service *authapp.Service, cookieSecure bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		var request dto.LoginRequest
		if err := c.ShouldBindJSON(&request); err != nil {
			writeAuthError(c, http.StatusBadRequest, types.CodeIllegalParameter, err.Error())
			return
		}
		pair, identity, err := service.Login(c.Request.Context(), request.Username, request.Password)
		if err != nil {
			writeAuthError(c, http.StatusUnauthorized, types.CodeUnauthorized, types.InfoUnauthorized)
			return
		}
		setRefreshCookie(c, pair.RefreshToken, pair.RefreshExpiresAt, cookieSecure)
		c.JSON(http.StatusOK, response.Success(tokenResponse(pair, identity)))
	}
}

func refreshAuth(service *authapp.Service, cookieSecure bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		rawRefresh, err := c.Cookie(refreshCookieName)
		if err != nil {
			writeAuthError(c, http.StatusUnauthorized, types.CodeUnauthorized, types.InfoUnauthorized)
			return
		}
		pair, identity, err := service.Refresh(c.Request.Context(), rawRefresh)
		if err != nil {
			writeAuthError(c, http.StatusUnauthorized, types.CodeUnauthorized, types.InfoUnauthorized)
			return
		}
		setRefreshCookie(c, pair.RefreshToken, pair.RefreshExpiresAt, cookieSecure)
		c.JSON(http.StatusOK, response.Success(tokenResponse(pair, identity)))
	}
}

func logoutAuth(service *authapp.Service, cookieSecure bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		identity, ok := IdentityFromContext(c)
		if !ok {
			abortUnauthorized(c)
			return
		}
		if err := service.Logout(c.Request.Context(), identity); err != nil {
			writeAuthError(c, http.StatusUnauthorized, types.CodeUnauthorized, types.InfoUnauthorized)
			return
		}
		clearRefreshCookie(c, cookieSecure)
		c.JSON(http.StatusOK, response.Success(gin.H{}))
	}
}

func tokenResponse(pair domainauth.TokenPair, identity domainauth.Identity) dto.AuthTokenResponse {
	return dto.AuthTokenResponse{AccessToken: pair.AccessToken, AccessExpiresAt: pair.AccessExpiresAt.UTC().Format(time.RFC3339), User: dto.AuthUserResponse{ID: identity.UserID, Username: identity.Username, Role: identity.Role}}
}

func setRefreshCookie(c *gin.Context, rawToken string, expiresAt time.Time, secure bool) {
	http.SetCookie(c.Writer, &http.Cookie{Name: refreshCookieName, Value: rawToken, Path: "/api/v1/auth", Expires: expiresAt.UTC(), MaxAge: int(time.Until(expiresAt).Seconds()), HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode})
}

func clearRefreshCookie(c *gin.Context, secure bool) {
	http.SetCookie(c.Writer, &http.Cookie{Name: refreshCookieName, Value: "", Path: "/api/v1/auth", MaxAge: -1, HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode})
}

func writeAuthError(c *gin.Context, status int, code, info string) {
	c.AbortWithStatusJSON(status, response.Failure(code, info))
}
