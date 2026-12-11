package middleware

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"mural-uni.local/college-api-go/internal/adapter/rest/problem"
	"mural-uni.local/college-api-go/internal/domain"
)

// CookieName is the HttpOnly cookie carrying the JWT.
const CookieName = "token"

// Authenticator resolves a token to a principal (implemented by authn.Authenticator).
type Authenticator interface {
	Authenticate(ctx context.Context, token string) (domain.Principal, error)
}

// Policy decides access (implemented by access.Authorizer).
type Policy interface {
	Allowed(method, path string, principal *domain.Principal) bool
}

type principalKey struct{}

// WithPrincipal stores the authenticated principal in the context.
func WithPrincipal(ctx context.Context, p domain.Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// PrincipalFrom returns the authenticated principal, if any. Handlers pass it
// to use cases explicitly; use cases never read the context for identity.
func PrincipalFrom(ctx context.Context) (domain.Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(domain.Principal)
	return p, ok
}

// Authenticate attaches a principal when the request carries a valid token.
// Invalid tokens are ignored (the request continues anonymously), exactly
// like the Java JwtAuthFilter.
func Authenticate(auth Authenticator) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token := extractToken(r)
			if token != "" {
				p, err := auth.Authenticate(r.Context(), token)
				switch {
				case err == nil:
					r = r.WithContext(WithPrincipal(r.Context(), p))
				case !errors.Is(err, domain.ErrUnauthenticated):
					slog.Error("authentication failed", "path", r.URL.Path, "err", err)
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// extractToken prefers "Authorization: Bearer"; only when that header is absent
// is the cookie consulted (an invalid bearer token does not fall back).
func extractToken(r *http.Request) string {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return h[len("Bearer "):]
	}
	if c, err := r.Cookie(CookieName); err == nil {
		return c.Value
	}
	return ""
}

// Authorize rejects requests the policy denies with 403 (Spring without an
// AuthenticationEntryPoint answers 403 to anonymous callers too). Paths for
// which bypass returns true skip the policy (health checks, opt-in docs).
func Authorize(policy Policy, bypass func(path string) bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if bypass != nil && bypass(r.URL.Path) {
				next.ServeHTTP(w, r)
				return
			}
			var principal *domain.Principal
			if p, ok := PrincipalFrom(r.Context()); ok {
				principal = &p
			}
			if !policy.Allowed(r.Method, r.URL.Path, principal) {
				problem.Write(w, r, http.StatusForbidden, "Access Denied")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
