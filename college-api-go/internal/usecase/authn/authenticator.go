// Package authn authenticates callers from a bearer token.
package authn

import (
	"context"
	"errors"
	"fmt"

	"mural-uni.local/college-api-go/internal/domain"
)

// TokenVerifier checks a token's signature and expiry and returns what it asserts.
type TokenVerifier interface {
	Verify(token string) (domain.Credentials, error)
}

// TokenVersionReader returns users.token_version, or domain.ErrNotFound when
// the user no longer exists.
type TokenVersionReader interface {
	TokenVersion(ctx context.Context, userID int) (int, error)
}

// Authenticator resolves a token to a principal.
type Authenticator struct {
	tokens TokenVerifier
	users  TokenVersionReader
}

// NewAuthenticator returns an Authenticator.
func NewAuthenticator(tokens TokenVerifier, users TokenVersionReader) *Authenticator {
	return &Authenticator{tokens: tokens, users: users}
}

// Authenticate returns the principal for a valid, non-revoked token.
// It returns domain.ErrUnauthenticated for any token that should be ignored
// (bad signature, expired, revoked, user deleted) and wraps other failures
// (e.g. the database being unreachable) so callers can log them.
func (a *Authenticator) Authenticate(ctx context.Context, token string) (domain.Principal, error) {
	if token == "" {
		return domain.Principal{}, domain.ErrUnauthenticated
	}
	creds, err := a.tokens.Verify(token)
	if err != nil {
		return domain.Principal{}, fmt.Errorf("%w: %w", domain.ErrUnauthenticated, err)
	}
	version, err := a.users.TokenVersion(ctx, creds.Principal.UserID)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return domain.Principal{}, domain.ErrUnauthenticated
	case err != nil:
		return domain.Principal{}, fmt.Errorf("read token version: %w", err)
	case version != creds.TokenVersion:
		return domain.Principal{}, domain.ErrUnauthenticated
	}
	return creds.Principal, nil
}
