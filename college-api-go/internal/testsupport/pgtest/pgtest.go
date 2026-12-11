// Package pgtest provides real PostgreSQL + pgvector databases for
// integration tests (build tag "integration"). One container is started per
// test binary and migrated once into a template database; every test gets its
// own database cloned from that template, so tests are isolated and fast.
//
// Usage (file starting with `//go:build integration`):
//
//	pool := pgtest.Pool(t)
//	repo := noticerepo.New(pool)
package pgtest

import (
	"context"
	"fmt"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"mural-uni.local/college-api-go/internal/infrastructure/migrate"
)

// Image matches docker/Dockerfile.db (Postgres 16 + pgvector).
const Image = "pgvector/pgvector:pg16"

const template = "migrated_template"

var (
	once     sync.Once
	adminDSN string
	errSetup error
	counter  atomic.Int64
)

// Pool returns a pool connected to a fresh, fully migrated database that is
// dropped when the test ends.
func Pool(t testing.TB) *pgxpool.Pool {
	t.Helper()
	once.Do(setup)
	if errSetup != nil {
		t.Fatalf("pgtest: %v", errSetup)
	}

	ctx := context.Background()
	name := fmt.Sprintf("test_%d_%d", time.Now().UnixNano(), counter.Add(1))
	admin, err := pgxpool.New(ctx, adminDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	if _, err := admin.Exec(ctx, `CREATE DATABASE "`+name+`" TEMPLATE `+template); err != nil {
		t.Fatalf("pgtest: create database: %v", err)
	}

	pool, err := pgxpool.New(ctx, withDatabase(adminDSN, name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		if a, err := pgxpool.New(context.Background(), adminDSN); err == nil {
			_, _ = a.Exec(context.Background(), `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
			a.Close()
		}
	})
	return pool
}

// EmptyPool returns a pool to a fresh database with no migrations applied
// (for testing the migration runner itself).
func EmptyPool(t testing.TB) *pgxpool.Pool {
	t.Helper()
	once.Do(setup)
	if errSetup != nil {
		t.Fatalf("pgtest: %v", errSetup)
	}
	ctx := context.Background()
	name := fmt.Sprintf("empty_%d_%d", time.Now().UnixNano(), counter.Add(1))
	admin, err := pgxpool.New(ctx, adminDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	if _, err := admin.Exec(ctx, `CREATE DATABASE "`+name+`"`); err != nil {
		t.Fatalf("pgtest: create database: %v", err)
	}
	pool, err := pgxpool.New(ctx, withDatabase(adminDSN, name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// PoolFor opens a pool on an existing database of the test server (one
// created by Pool or EmptyPool).
func PoolFor(t testing.TB, database string) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), withDatabase(adminDSN, database))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func setup() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	container, err := tcpostgres.Run(ctx, Image,
		tcpostgres.WithDatabase("postgres"),
		tcpostgres.WithUsername("test"),
		tcpostgres.WithPassword("test"),
		tcpostgres.BasicWaitStrategies(),
	)
	if err != nil {
		errSetup = fmt.Errorf("start %s (is Docker running?): %w", Image, err)
		return
	}
	// The container is removed by the testcontainers reaper when the test
	// binary exits.
	adminDSN, err = container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		errSetup = err
		return
	}

	admin, err := pgxpool.New(ctx, adminDSN)
	if err != nil {
		errSetup = err
		return
	}
	defer admin.Close()
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+template); err != nil {
		errSetup = err
		return
	}

	pool, err := pgxpool.New(ctx, withDatabase(adminDSN, template))
	if err != nil {
		errSetup = err
		return
	}
	defer pool.Close()
	if err := migrate.Up(ctx, pool); err != nil {
		errSetup = fmt.Errorf("migrate template: %w", err)
	}
}

func withDatabase(dsn, db string) string {
	u, err := url.Parse(dsn)
	if err != nil {
		return dsn
	}
	u.Path = "/" + db
	return u.String()
}
