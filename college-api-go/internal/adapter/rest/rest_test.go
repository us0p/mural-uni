package rest_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/danielgtaylor/huma/v2"

	"mural-uni.local/college-api-go/internal/adapter/rest"
	"mural-uni.local/college-api-go/internal/adapter/rest/problem"
	"mural-uni.local/college-api-go/internal/domain"
)

func TestMapError(t *testing.T) {
	rest.Config(false) // installs the problem constructors

	unknown := errors.New("boom")
	cases := []struct {
		name   string
		in     error
		status int
		detail string
	}{
		{"validation", &domain.ValidationError{Field: "name", Message: "must not be blank"}, 400, "name: must not be blank"},
		{"not found", &domain.NotFoundError{Resource: "Notice", ID: 9}, 404, "Notice not found with id: 9"},
		{"wrapped not found", fmt.Errorf("x: %w", &domain.NotFoundError{Resource: "User", ID: 1}), 404, "User not found with id: 1"},
		{"bare not found", domain.ErrNotFound, 404, "Resource not found"},
		{"conflict", errors.Join(domain.ErrConflict, errors.New("23505")), 409, problem.IntegrityViolationDetail},
		{"forbidden", &domain.ForbiddenError{Message: "Document can only be assigned to an aluno"}, 403, "Document can only be assigned to an aluno"},
		{"bare forbidden", domain.ErrForbidden, 403, "Access Denied"},
		{"unauthenticated", domain.ErrUnauthenticated, 403, "Access Denied"},
	}
	for _, c := range cases {
		var se huma.StatusError
		if !errors.As(rest.MapError(c.in), &se) {
			t.Errorf("%s: not a status error", c.name)
			continue
		}
		p, ok := se.(*problem.Error)
		if !ok || p.Status != c.status || p.Detail != c.detail {
			t.Errorf("%s: got %+v", c.name, se)
		}
	}
	if rest.MapError(nil) != nil {
		t.Error("nil must stay nil")
	}
	if !errors.Is(rest.MapError(unknown), unknown) {
		t.Error("unknown errors must pass through (Huma turns them into 500)")
	}
}
