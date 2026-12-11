// Package migrate applies the embedded schema migrations with goose. It takes
// over from Flyway: databases created by the Java service are baselined at the
// last Flyway version so frozen history is never re-run.
package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"mural-uni.local/college-api-go/migrations"
)

const gooseTable = "goose_db_version"

// Up brings the schema to the latest version.
func Up(ctx context.Context, pool *pgxpool.Pool) error {
	db := stdlib.OpenDBFromPool(pool)
	defer db.Close()

	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS,
		goose.WithLogger(goose.NopLogger()))
	if err != nil {
		return fmt.Errorf("init migrations: %w", err)
	}
	if err := baselineFromFlyway(ctx, db); err != nil {
		return err
	}
	results, err := provider.Up(ctx)
	for _, r := range results {
		slog.Info("migration applied", "version", r.Source.Version, "file", r.Source.Path, "duration", r.Duration)
	}
	if err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	return nil
}

// baselineFromFlyway marks versions 1..FlywayBaseline as applied when the
// database was migrated by Flyway and goose has never run.
func baselineFromFlyway(ctx context.Context, db *sql.DB) error {
	gooseExists, err := tableExists(ctx, db, gooseTable)
	if err != nil || gooseExists {
		return err
	}
	flywayExists, err := tableExists(ctx, db, "flyway_schema_history")
	if err != nil || !flywayExists {
		return err // fresh database: goose runs everything from 00001
	}

	var flywayVersion sql.NullInt64
	err = db.QueryRowContext(ctx, `
		SELECT MAX(version::int) FROM flyway_schema_history
		WHERE success AND version ~ '^[0-9]+$'`).Scan(&flywayVersion)
	if err != nil {
		return fmt.Errorf("read flyway history: %w", err)
	}
	if !flywayVersion.Valid || flywayVersion.Int64 != migrations.FlywayBaseline {
		return fmt.Errorf("flyway history is at version %d, expected %d: run the last Java release before upgrading",
			flywayVersion.Int64, migrations.FlywayBaseline)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `CREATE TABLE `+gooseTable+` (
		id serial PRIMARY KEY,
		version_id bigint NOT NULL,
		is_applied boolean NOT NULL,
		tstamp timestamp NOT NULL DEFAULT now())`); err != nil {
		return fmt.Errorf("create goose table: %w", err)
	}
	for v := 0; v <= migrations.FlywayBaseline; v++ {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO `+gooseTable+` (version_id, is_applied) VALUES ($1, true)`, v); err != nil {
			return fmt.Errorf("baseline version %d: %w", v, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	slog.Info("baselined Flyway schema for goose", "version", migrations.FlywayBaseline)
	return nil
}

func tableExists(ctx context.Context, db *sql.DB, name string) (bool, error) {
	var regclass sql.NullString
	err := db.QueryRowContext(ctx, `SELECT to_regclass($1)::text`, "public."+name).Scan(&regclass)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	return regclass.Valid, nil
}
