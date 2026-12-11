// Package postgres holds helpers shared by the per-module repository packages
// (identitydb, noticedb, documentdb, ...), which implement the use-case ports
// with pgx.
package postgres

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"mural-uni.local/college-api-go/internal/domain"
)

// DB is the subset of *pgxpool.Pool (or pgx.Tx) the repositories use, so they
// can run inside a transaction or against a test double.
type DB interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Classify maps driver errors to domain errors: no rows → ErrNotFound and
// SQLSTATE class 23 (unique, foreign key, not null, check) → ErrConflict, the
// cases Spring mapped to DataIntegrityViolationException.
func Classify(err error) error {
	var pgErr *pgconn.PgError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, pgx.ErrNoRows):
		return domain.ErrNotFound
	case errors.As(err, &pgErr) && strings.HasPrefix(pgErr.Code, "23"):
		return errors.Join(domain.ErrConflict, err)
	default:
		return err
	}
}
