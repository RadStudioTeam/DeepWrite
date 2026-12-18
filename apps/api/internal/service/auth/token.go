package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Issuer is the JWT "iss" claim value for access tokens.
const Issuer = "deepwrite"

// Claims is the access-token payload. The registered claims carry sub (user
// id), jti (session id), iat, exp and iss; the custom claims carry the active
// space (sid), the role at issue time and the email. Middleware always
// re-checks membership and uses the current role from the store, never the
// role claim.
//
// jti doubles as the session id: it lets the auth middleware expose
// AuthInfo.SessionID so switch-space/logout can address the session without an
// extra cookie.
type Claims struct {
	SpaceID string `json:"sid"`
	Role    string `json:"role"`
	Email   string `json:"email"`
	jwt.RegisteredClaims
}

// refreshTokenBytes is the entropy of an opaque refresh token (32 bytes →
// 43 base64url characters).
const refreshTokenBytes = 32

func newRefreshToken() (raw, hash string, err error) {
	b := make([]byte, refreshTokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", "", fmt.Errorf("auth: generate refresh token: %w", err)
	}
	raw = base64.RawURLEncoding.EncodeToString(b)
	return raw, hashRefreshToken(raw), nil
}

// hashRefreshToken returns the SHA-256 hex digest of a raw refresh token. Only
// this digest is persisted; the raw token exists solely in the HttpOnly cookie.
func hashRefreshToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func (s *Service) signingKey() ([]byte, error) {
	if len(s.jwtSecret) == 0 {
		return nil, errors.New("auth: JWT secret is not configured")
	}
	return s.jwtSecret, nil
}

// issueAccessToken signs an HS256 access token for the given session. The
// session id becomes jti.
func (s *Service) issueAccessToken(userID, spaceID, role, email, sessionID string) (string, time.Time, error) {
	key, err := s.signingKey()
	if err != nil {
		return "", time.Time{}, err
	}
	now := s.now().UTC()
	expires := now.Add(s.accessTTL)
	claims := Claims{
		SpaceID: spaceID,
		Role:    role,
		Email:   email,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    Issuer,
			Subject:   userID,
			ExpiresAt: jwt.NewNumericDate(expires),
			IssuedAt:  jwt.NewNumericDate(now),
			ID:        sessionID,
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(key)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("auth: sign access token: %w", err)
	}
	return signed, expires, nil
}

func (s *Service) parseAccessToken(raw string) (*Claims, error) {
	key, err := s.signingKey()
	if err != nil {
		return nil, err
	}
	claims := &Claims{}
	_, err = jwt.ParseWithClaims(raw, claims, func(t *jwt.Token) (any, error) {
		if t.Method.Alg() != jwt.SigningMethodHS256.Alg() {
			return nil, fmt.Errorf("unexpected signing method %q", t.Method.Alg())
		}
		return key, nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(Issuer),
		jwt.WithExpirationRequired(),
	)
	if err != nil {
		return nil, fmt.Errorf("auth: invalid access token: %w", err)
	}
	if claims.Subject == "" || claims.SpaceID == "" || claims.ID == "" {
		return nil, errors.New("auth: access token is missing required claims")
	}
	return claims, nil
}

// SessionIDFromAccessToken returns the session id (jti) from an access token
// whose signature and issuer are valid, even if the token has expired. It is
// used only by logout to revoke the session behind a stale access cookie; it
// never authenticates a request. It returns "" for anything invalid.
func (s *Service) SessionIDFromAccessToken(raw string) string {
	if raw == "" {
		return ""
	}
	key, err := s.signingKey()
	if err != nil {
		return ""
	}
	claims := &Claims{}
	tok, err := jwt.ParseWithClaims(raw, claims, func(t *jwt.Token) (any, error) {
		if t.Method.Alg() != jwt.SigningMethodHS256.Alg() {
			return nil, fmt.Errorf("unexpected signing method %q", t.Method.Alg())
		}
		return key, nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithoutClaimsValidation(),
	)
	if err != nil || tok == nil || !tok.Valid {
		return ""
	}
	// Claims validation is disabled above, so check the issuer by hand.
	if claims.Issuer != Issuer || claims.Subject == "" || claims.ID == "" {
		return ""
	}
	return claims.ID
}
