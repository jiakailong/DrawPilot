package dto

type RegisterRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type AuthUserResponse struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
}

type AuthTokenResponse struct {
	AccessToken     string           `json:"accessToken"`
	AccessExpiresAt string           `json:"accessExpiresAt"`
	User            AuthUserResponse `json:"user"`
}
