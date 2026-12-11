package postgres

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"mural-uni.local/college-api-go/internal/domain"
)

func TestClassify(t *testing.T) {
	other := errors.New("connection reset")
	cases := []struct {
		name string
		in   error
		want error
	}{
		{"nil", nil, nil},
		{"no rows", pgx.ErrNoRows, domain.ErrNotFound},
		{"unique violation", &pgconn.PgError{Code: "23505"}, domain.ErrConflict},
		{"foreign key violation", &pgconn.PgError{Code: "23503"}, domain.ErrConflict},
		{"syntax error", &pgconn.PgError{Code: "42601"}, nil},
		{"other", other, other},
	}
	for _, c := range cases {
		got := Classify(c.in)
		switch {
		case c.in == nil && got != nil:
			t.Errorf("%s: got %v", c.name, got)
		case c.want != nil && !errors.Is(got, c.want):
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		case c.name == "syntax error" && (errors.Is(got, domain.ErrConflict) || errors.Is(got, domain.ErrNotFound)):
			t.Errorf("%s: must not map to a domain error, got %v", c.name, got)
		}
	}
	// Conflicts keep the driver error for logging.
	var pgErr *pgconn.PgError
	if !errors.As(Classify(&pgconn.PgError{Code: "23505"}), &pgErr) {
		t.Error("conflict must wrap the original driver error")
	}
}
