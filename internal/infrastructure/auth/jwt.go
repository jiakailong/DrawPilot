package auth

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"strings"
	"time"

	domainauth "drawpilot/internal/domain/auth"
	"github.com/golang-jwt/jwt/v5"
)

const accessTokenType = "access"

// Issuer only signs and accepts Ed25519 access tokens. The verifier pins the
// algorithm before key lookup, so an attacker cannot switch it to a symmetric
// method or make the public key act as an HMAC secret.
type Issuer struct {
	privateKey ed25519.PrivateKey
	publicKey  ed25519.PublicKey
	issuer     string
	audience   string
	accessTTL  time.Duration
}

type accessClaims struct {
	Username string `json:"username"`
	Role     string `json:"role"`
	Session  string `json:"sid"`
	TokenTyp string `json:"typ"`
	jwt.RegisteredClaims
}

func NewIssuer(privateKey ed25519.PrivateKey, publicKey ed25519.PublicKey, issuer, audience string, accessTTL time.Duration) (*Issuer, error) {
	issuer = strings.TrimSpace(issuer)
	audience = strings.TrimSpace(audience)
	if len(privateKey) != ed25519.PrivateKeySize || len(publicKey) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("valid Ed25519 private and public keys are required")
	}
	if issuer == "" || audience == "" || accessTTL <= 0 {
		return nil, fmt.Errorf("issuer, audience and positive access ttl are required")
	}
	return &Issuer{privateKey: append(ed25519.PrivateKey(nil), privateKey...), publicKey: append(ed25519.PublicKey(nil), publicKey...), issuer: issuer, audience: audience, accessTTL: accessTTL}, nil
}

func (i *Issuer) Issue(identity domainauth.Identity, now time.Time) (string, time.Time, error) {
	if i == nil {
		return "", time.Time{}, fmt.Errorf("access issuer is required")
	}
	if _, err := domainauth.NewIdentity(identity.UserID, identity.Username, identity.Role, identity.SessionID, identity.TokenID); err != nil {
		return "", time.Time{}, err
	}
	now = now.UTC()
	expiresAt := now.Add(i.accessTTL)
	claims := accessClaims{
		Username: identity.Username,
		Role:     identity.Role,
		Session:  identity.SessionID,
		TokenTyp: accessTokenType,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    i.issuer,
			Subject:   identity.UserID,
			Audience:  jwt.ClaimStrings{i.audience},
			ID:        identity.TokenID,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
		},
	}
	encoded, err := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims).SignedString(i.privateKey)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("sign access token: %w", err)
	}
	return encoded, expiresAt, nil
}

func (i *Issuer) Verify(ctx context.Context, encoded string, now time.Time) (domainauth.Identity, error) {
	if i == nil || strings.TrimSpace(encoded) == "" {
		return domainauth.Identity{}, domainauth.ErrUnauthorized
	}
	if err := ctx.Err(); err != nil {
		return domainauth.Identity{}, err
	}
	claims := &accessClaims{}
	_, err := jwt.ParseWithClaims(encoded, claims, func(token *jwt.Token) (any, error) {
		if token.Method.Alg() != jwt.SigningMethodEdDSA.Alg() {
			return nil, domainauth.ErrUnauthorized
		}
		return i.publicKey, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}), jwt.WithIssuer(i.issuer), jwt.WithAudience(i.audience), jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithTimeFunc(func() time.Time { return now.UTC() }))
	if err != nil || claims.TokenTyp != accessTokenType {
		return domainauth.Identity{}, domainauth.ErrUnauthorized
	}
	identity, err := domainauth.NewIdentity(claims.Subject, claims.Username, claims.Role, claims.Session, claims.ID)
	if err != nil {
		return domainauth.Identity{}, domainauth.ErrUnauthorized
	}
	return identity, nil
}
