package domain_test

import (
	"errors"
	"strings"
	"testing"

	"mural-uni.local/college-api-go/internal/domain"
)

func TestNotFoundError(t *testing.T) {
	err := error(&domain.NotFoundError{Resource: "NoticeCategory", ID: 5})
	if err.Error() != "NoticeCategory not found with id: 5" {
		t.Fatalf("message %q", err)
	}
	if !errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrConflict) {
		t.Fatal("NotFoundError must match ErrNotFound only")
	}
}

func TestValidationError(t *testing.T) {
	err := error(&domain.ValidationError{Field: "name", Message: "must not be blank"})
	if err.Error() != "name: must not be blank" || !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("got %v", err)
	}
}

func TestForbiddenError(t *testing.T) {
	err := error(&domain.ForbiddenError{Message: "Access denied"})
	if err.Error() != "Access denied" || !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("got %v", err)
	}
}

func TestValidateCategoryName(t *testing.T) {
	cases := []struct{ name, want string }{
		{"evento", ""},
		{"estágio", ""},
		{strings.Repeat("a", 20), ""},
		{"", "must not be blank"},
		{" \t ", "must not be blank"},
		{strings.Repeat("a", 21), "size must be between 0 and 20"},
		{strings.Repeat("😀", 10), ""}, // 20 UTF-16 units
		{strings.Repeat("😀", 11), "size must be between 0 and 20"},
	}
	for _, c := range cases {
		name, want := c.name, c.want
		err := domain.ValidateCategoryName(name)
		var verr *domain.ValidationError
		switch {
		case want == "" && err != nil:
			t.Errorf("%q: unexpected %v", name, err)
		case want != "" && (!errors.As(err, &verr) || verr.Message != want || verr.Field != "name"):
			t.Errorf("%q: got %v, want %q", name, err, want)
		}
	}
}

func TestFallbackAccessRulesAreFresh(t *testing.T) {
	a := domain.FallbackAccessRules()
	a[0].AllowedRoles = "PUBLIC"
	if domain.FallbackAccessRules()[0].AllowedRoles != domain.RoleAdmin {
		t.Fatal("callers must not be able to mutate the fallback")
	}
}
