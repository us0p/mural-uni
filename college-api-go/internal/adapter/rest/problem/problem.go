// Package problem renders errors in the RFC 7807 shape the Java API produced via
// Spring's ProblemDetail, so the frontend (which reads `detail`) keeps working.
package problem

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"github.com/danielgtaylor/huma/v2"
)

// ContentType is the media type Spring used for ProblemDetail responses.
const ContentType = "application/problem+json"

// Messages kept verbatim from the Java GlobalExceptionHandler.
const (
	InternalErrorDetail = "An unexpected error occurred. Please contact support."
	// IntegrityViolationDetail is returned for every unique/foreign-key violation,
	// whatever the table: a legacy quirk preserved for parity (see PLAN.md §5).
	IntegrityViolationDetail = "Já existe um documento com esse nome. Escolha um nome diferente."
)

// Error is the error body. Field order and names match Spring's ProblemDetail.
type Error struct {
	Type     string `json:"type"`
	Title    string `json:"title"`
	Status   int    `json:"status"`
	Detail   string `json:"detail,omitempty"`
	Instance string `json:"instance,omitempty"`
}

func (p *Error) Error() string { return p.Detail }

// GetStatus implements huma.StatusError.
func (p *Error) GetStatus() int { return p.Status }

// ContentType implements huma.ContentTypeFilter.
func (p *Error) ContentType(string) string { return ContentType }

// New builds an Error for the given status and detail.
func New(status int, detail, instance string) *Error {
	return &Error{
		Type:     "about:blank",
		Title:    http.StatusText(status),
		Status:   status,
		Detail:   detail,
		Instance: instance,
	}
}

// fromHuma converts Huma's (status, message, errors) triple into an Error,
// applying the Spring-compatible mappings:
//   - 422 (Huma's validation status) becomes 400, as Spring returned for @Valid.
//   - Validation details are rendered as "field: message, field: message".
//   - 5xx details are replaced by the generic support message; the cause is logged.
func fromHuma(status int, msg, instance string, errs []error) *Error {
	if status == http.StatusUnprocessableEntity {
		status = http.StatusBadRequest
	}
	if status >= http.StatusInternalServerError {
		for _, err := range errs {
			if err != nil {
				slog.Error("unhandled error", "instance", instance, "err", err)
			}
		}
		return New(status, InternalErrorDetail, instance)
	}
	if detail := joinDetails(errs); detail != "" {
		msg = detail
	}
	return New(status, msg, instance)
}

func joinDetails(errs []error) string {
	parts := make([]string, 0, len(errs))
	for _, err := range errs {
		if err == nil {
			continue
		}
		var d huma.ErrorDetailer
		if !errors.As(err, &d) {
			parts = append(parts, err.Error())
			continue
		}
		detail := d.ErrorDetail()
		if field := fieldName(detail.Location); field != "" {
			parts = append(parts, field+": "+detail.Message)
		} else {
			parts = append(parts, detail.Message)
		}
	}
	return strings.Join(parts, ", ")
}

// fieldName turns Huma locations ("body.title", "query.size") into the bare
// field name Spring reported ("title", "size").
func fieldName(location string) string {
	if _, rest, ok := strings.Cut(location, "."); ok {
		return rest
	}
	return ""
}

var installOnce sync.Once

// Install replaces Huma's global error constructors. It is safe to call more
// than once.
func Install() {
	installOnce.Do(func() {
		huma.NewError = func(status int, msg string, errs ...error) huma.StatusError {
			return fromHuma(status, msg, "", errs)
		}
		huma.NewErrorWithContext = func(ctx huma.Context, status int, msg string, errs ...error) huma.StatusError {
			instance := ""
			if ctx != nil {
				u := ctx.URL()
				instance = u.Path
			}
			return fromHuma(status, msg, instance, errs)
		}
	})
}

// InstanceTransformer fills `instance` on errors created without a request
// context (e.g. huma.Error404NotFound inside a handler).
func InstanceTransformer(ctx huma.Context, _ string, v any) (any, error) {
	if p, ok := v.(*Error); ok && p.Instance == "" {
		u := ctx.URL()
		p.Instance = u.Path
	}
	return v, nil
}

// Write renders an Error from plain net/http middleware.
func Write(w http.ResponseWriter, r *http.Request, status int, detail string) {
	w.Header().Set("Content-Type", ContentType)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(New(status, detail, r.URL.Path))
}
