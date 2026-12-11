// Package rest is the HTTP delivery adapter: Huma configuration shared by the
// router and handler tests, and the mapping from domain errors to HTTP.
package rest

import (
	"errors"
	"log/slog"

	"github.com/danielgtaylor/huma/v2"

	"mural-uni.local/college-api-go/internal/adapter/rest/problem"
	"mural-uni.local/college-api-go/internal/domain"
)

// Title and Version describe the generated OpenAPI document.
const (
	Title   = "Mural Uni College API"
	Version = "2.0.0"
)

// Config returns the Huma configuration. When docsEnabled is false the
// /docs, /openapi.{json,yaml} and /schemas routes are not registered.
func Config(docsEnabled bool) huma.Config {
	problem.Install()

	cfg := huma.DefaultConfig(Title, Version)
	// The default create hook adds a `$schema` field to every response body and
	// a Link header. The Java API never sent those; drop them for parity.
	cfg.CreateHooks = nil
	cfg.Transformers = append(cfg.Transformers, problem.InstanceTransformer)
	cfg.Info.Description = "Go port of college-api. Routes not yet migrated are proxied to the legacy Java service."
	cfg.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"cookieAuth": {Type: "apiKey", In: "cookie", Name: "token"},
		"bearerAuth": {Type: "http", Scheme: "bearer", BearerFormat: "JWT"},
	}
	if !docsEnabled {
		cfg.DocsPath = ""
		cfg.OpenAPIPath = ""
		cfg.SchemasPath = ""
	}
	return cfg
}

// Secured documents that an operation requires the JWT cookie (or a bearer
// token). Enforcement happens in the authorization middleware.
func Secured() []map[string][]string {
	return []map[string][]string{{"cookieAuth": {}}, {"bearerAuth": {}}}
}

// MapError translates use-case errors into HTTP problems. Unknown errors are
// returned unchanged and become a generic 500.
func MapError(err error) error {
	if err == nil {
		return nil
	}
	var (
		notFound   *domain.NotFoundError
		validation *domain.ValidationError
		forbidden  *domain.ForbiddenError
	)
	switch {
	case errors.As(err, &validation):
		return huma.Error400BadRequest(validation.Error())
	case errors.As(err, &notFound):
		return huma.Error404NotFound(notFound.Error())
	case errors.Is(err, domain.ErrNotFound):
		return huma.Error404NotFound("Resource not found")
	case errors.Is(err, domain.ErrConflict):
		slog.Info("integrity violation", "err", err)
		return huma.Error409Conflict(problem.IntegrityViolationDetail)
	case errors.As(err, &forbidden):
		return huma.Error403Forbidden(forbidden.Message)
	case errors.Is(err, domain.ErrForbidden):
		return huma.Error403Forbidden("Access Denied")
	case errors.Is(err, domain.ErrUnauthenticated):
		return huma.Error403Forbidden("Access Denied")
	default:
		return err
	}
}
