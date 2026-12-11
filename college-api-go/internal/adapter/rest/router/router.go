// Package router assembles the HTTP stack: middleware chain, Huma API with
// the registered handlers, health check and the legacy fallback.
package router

import (
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"mural-uni.local/college-api-go/internal/adapter/rest"
	"mural-uni.local/college-api-go/internal/adapter/rest/middleware"
	"mural-uni.local/college-api-go/internal/adapter/rest/problem"
)

// HealthPath is served without authentication for container health checks.
const HealthPath = "/healthz"

// Options are the router's dependencies.
type Options struct {
	DocsEnabled    bool
	AllowedOrigins []string
	Authenticator  middleware.Authenticator
	Policy         middleware.Policy
	RateLimiter    *middleware.RateLimiter
	// Register adds the handlers to the API (supplied by the composition root).
	Register func(api huma.API)
}

// New builds the root handler. Middleware order mirrors the Spring filter
// chain: headers → CORS → rate limit → JWT → access rules → handler.
func New(opts Options) http.Handler {
	mux := http.NewServeMux()
	api := humago.New(mux, rest.Config(opts.DocsEnabled))
	if opts.Register != nil {
		opts.Register(api)
	}
	mux.HandleFunc("GET "+HealthPath, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"UP"}`))
	})
	// Unknown routes: a ProblemDetail 404, like Spring's NoResourceFoundException.
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		problem.Write(w, r, http.StatusNotFound, "No static resource "+strings.TrimPrefix(r.URL.Path, "/")+".")
	})

	bypass := func(path string) bool {
		return path == HealthPath || (opts.DocsEnabled && isDocsPath(path))
	}

	var h http.Handler = mux
	h = middleware.Authorize(opts.Policy, bypass)(h)
	h = middleware.Authenticate(opts.Authenticator)(h)
	h = opts.RateLimiter.Middleware(h)
	h = middleware.CORS(opts.AllowedOrigins)(h)
	h = middleware.SecurityHeaders(h)
	return h
}

func isDocsPath(p string) bool {
	return p == "/docs" || strings.HasPrefix(p, "/openapi") || strings.HasPrefix(p, "/schemas/")
}
