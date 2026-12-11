// Package jwt issues and verifies tokens byte-compatible with the Java
// JwtService (jjwt 0.12), so both services accept each other's tokens while
// they run side by side. It implements authn.TokenVerifier.
package jwt

import (
	"errors"
	"time"

	gojwt "github.com/golang-jwt/jwt/v5"

	"mural-uni.local/college-api-go/internal/domain"
)

// claims mirrors the Java payload: sub=username, userId, role, tokenVersion,
// iat, exp. userId and tokenVersion must stay JSON integers (the Java filter
// rejects other numeric encodings); the Next.js middleware reads role and exp.
type claims struct {
	UserID       int    `json:"userId"`
	Role         string `json:"role"`
	TokenVersion int    `json:"tokenVersion"`
	gojwt.RegisteredClaims
}

// ErrWeakKey is returned for secrets shorter than 256 bits (jjwt rejects them too).
var ErrWeakKey = errors.New("jwt secret must be at least 32 bytes")

// Service signs and verifies tokens.
type Service struct {
	key    []byte
	method gojwt.SigningMethod
	ttl    time.Duration
	now    func() time.Time
}

// New builds a Service. Like jjwt's signWith(SecretKey), the HMAC algorithm is
// the strongest one the key length supports.
func New(secret string, ttl time.Duration) (*Service, error) {
	return newWithClock(secret, ttl, time.Now)
}

func newWithClock(secret string, ttl time.Duration, now func() time.Time) (*Service, error) {
	key := []byte(secret)
	var method gojwt.SigningMethod
	switch n := len(key); {
	case n >= 64:
		method = gojwt.SigningMethodHS512
	case n >= 48:
		method = gojwt.SigningMethodHS384
	case n >= 32:
		method = gojwt.SigningMethodHS256
	default:
		return nil, ErrWeakKey
	}
	return &Service{key: key, method: method, ttl: ttl, now: now}, nil
}

// TTL is the token lifetime (also the cookie Max-Age).
func (s *Service) TTL() time.Duration { return s.ttl }

// Issue signs a token for the given credentials.
func (s *Service) Issue(c domain.Credentials) (string, error) {
	now := s.now()
	return gojwt.NewWithClaims(s.method, claims{
		UserID:       c.Principal.UserID,
		Role:         c.Principal.Role,
		TokenVersion: c.TokenVersion,
		RegisteredClaims: gojwt.RegisteredClaims{
			Subject:   c.Principal.Username,
			IssuedAt:  gojwt.NewNumericDate(now),
			ExpiresAt: gojwt.NewNumericDate(now.Add(s.ttl)),
		},
	}).SignedString(s.key)
}

// Verify checks signature and expiry. Any HS* algorithm is accepted, as jjwt
// does, so tokens from either service validate during the migration.
func (s *Service) Verify(token string) (domain.Credentials, error) {
	var c claims
	_, err := gojwt.ParseWithClaims(token, &c,
		func(*gojwt.Token) (any, error) { return s.key, nil },
		gojwt.WithValidMethods([]string{"HS256", "HS384", "HS512"}),
		gojwt.WithExpirationRequired(),
		gojwt.WithTimeFunc(s.now),
	)
	if err != nil {
		return domain.Credentials{}, err
	}
	return domain.Credentials{
		Principal:    domain.Principal{Username: c.Subject, UserID: c.UserID, Role: c.Role},
		TokenVersion: c.TokenVersion,
	}, nil
}
