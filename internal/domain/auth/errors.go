package auth

import "errors"

var (
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrUnauthorized       = errors.New("authentication required")
	ErrForbidden          = errors.New("permission denied")
	ErrRefreshRejected    = errors.New("refresh token rejected")
	ErrUsernameTaken      = errors.New("username is already taken")
)
