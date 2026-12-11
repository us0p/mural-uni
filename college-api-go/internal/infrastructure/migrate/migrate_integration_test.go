//go:build integration

package migrate_test

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"mural-uni.local/college-api-go/internal/infrastructure/migrate"
	"mural-uni.local/college-api-go/internal/testsupport/pgtest"
	"mural-uni.local/college-api-go/migrations"
)

var ctx = context.Background()

func TestFreshDatabaseMigratesToLatest(t *testing.T) {
	pool := pgtest.Pool(t) // template was built with migrate.Up

	var model string
	err := pool.QueryRow(ctx, `
		SELECT data_type FROM information_schema.columns
		WHERE table_name = 'document_embedding' AND column_name = 'embedding_model'`).Scan(&model)
	if err != nil || model != "character varying" {
		t.Fatalf("embedding_model column: %q %v", model, err)
	}
	var rules int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM route_access_rules`).Scan(&rules); err != nil || rules < 30 {
		t.Fatalf("seeded access rules: %d %v", rules, err)
	}
	// Running again is a no-op.
	if err := migrate.Up(ctx, pool); err != nil {
		t.Fatal(err)
	}
}

// simulateFlywayDatabase builds what the Java service left behind: schema at
// V28, a flyway_schema_history table, and no goose table.
func simulateFlywayDatabase(t *testing.T, flywayVersion int) *sql.DB {
	t.Helper()
	pool := pgtest.EmptyPool(t)
	db := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { _ = db.Close() })

	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS, goose.WithLogger(goose.NopLogger()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, int64(flywayVersion)); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `DROP TABLE goose_db_version`)
	mustExec(t, db, `CREATE TABLE flyway_schema_history (
		installed_rank int PRIMARY KEY, version varchar(50), description varchar(200),
		type varchar(20), script varchar(1000), checksum int, installed_by varchar(100),
		installed_on timestamp DEFAULT now(), execution_time int, success boolean)`)
	mustExec(t, db, `INSERT INTO flyway_schema_history VALUES (1, NULL, '<< Flyway Baseline >>', 'BASELINE', '', NULL, 'x', now(), 0, true)`)
	for v := 1; v <= flywayVersion; v++ {
		mustExec(t, db, `INSERT INTO flyway_schema_history VALUES ($1, $2, 'm', 'SQL', 'V.sql', 0, 'x', now(), 1, true)`,
			v+1, strconv.Itoa(v))
	}
	// A legacy embedding row that must be tagged with the old model.
	mustExec(t, db, `INSERT INTO roles (name) VALUES ('tester') ON CONFLICT DO NOTHING`)
	mustExec(t, db, `INSERT INTO users (username, role_id, email) SELECT 'u', id, 'u@x' FROM roles WHERE name = 'tester'`)
	mustExec(t, db, `INSERT INTO documents (user_id, file_name, file_size, bucket_url) SELECT id, 'a.txt', 1, 'k_a.txt' FROM users WHERE username = 'u'`)
	mustExec(t, db, `INSERT INTO document_embedding (document_id, embedding, chunk_text, chunk_index)
		SELECT id, array_fill(0.1, ARRAY[768])::vector, 'x', 0 FROM documents`)
	return db
}

func mustExec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(ctx, q, args...); err != nil {
		t.Fatalf("%s: %v", strings.Fields(q)[0], err)
	}
}

func TestBaselinesFlywayDatabaseAndAppliesNewMigrations(t *testing.T) {
	db := simulateFlywayDatabase(t, migrations.FlywayBaseline)
	var dbName string
	if err := db.QueryRowContext(ctx, `SELECT current_database()`).Scan(&dbName); err != nil {
		t.Fatal(err)
	}

	target := pgtest.PoolFor(t, dbName)
	if err := migrate.Up(ctx, target); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var applied int
	if err := target.QueryRow(ctx, `SELECT MAX(version_id) FROM goose_db_version WHERE is_applied`).Scan(&applied); err != nil || applied != 29 {
		t.Fatalf("goose version %d %v", applied, err)
	}
	var model string
	if err := target.QueryRow(ctx, `SELECT embedding_model FROM document_embedding`).Scan(&model); err != nil || model != "nomic-embed-text" {
		t.Fatalf("legacy rows must be tagged with the old model, got %q %v", model, err)
	}
}

func TestRefusesPartiallyMigratedFlywayDatabase(t *testing.T) {
	db := simulateFlywayDatabase(t, 27)
	var dbName string
	if err := db.QueryRowContext(ctx, `SELECT current_database()`).Scan(&dbName); err != nil {
		t.Fatal(err)
	}
	err := migrate.Up(ctx, pgtest.PoolFor(t, dbName))
	if err == nil || !strings.Contains(err.Error(), "expected 28") {
		t.Fatalf("want refusal, got %v", err)
	}
}
