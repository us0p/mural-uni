package config

import (
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func base() map[string]string {
	return map[string]string{
		"JWT_SECRET":           strings.Repeat("x", 32),
		"CORS_ALLOWED_ORIGINS": "http://localhost:3000, http://localhost:3001",
		"POSTGRES_USER":        "app",
		"POSTGRES_PASSWORD":    "p@ss/word",
	}
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(env(base()))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != "8080" || cfg.JWTExpiration != 24*time.Hour || cfg.FrontendURL != "http://localhost:3000" {
		t.Fatalf("defaults %+v", cfg)
	}
	if len(cfg.CORSAllowedOrigins) != 2 || cfg.CORSAllowedOrigins[1] != "http://localhost:3001" {
		t.Fatalf("origins %v", cfg.CORSAllowedOrigins)
	}
	if cfg.DatabaseURL != "postgres://app:p%40ss%2Fword@localhost:5432/postgres" {
		t.Fatalf("dsn %s", cfg.DatabaseURL)
	}
	if cfg.DocsEnabled {
		t.Fatalf("docs should default off: %+v", cfg)
	}
}

func TestLoadReusesSpringDatasourceURL(t *testing.T) {
	m := base()
	m["SPRING_DATASOURCE_URL"] = "jdbc:postgresql://db:5432/college?sslmode=disable"
	cfg, err := Load(env(m))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DatabaseURL != "postgres://app:p%40ss%2Fword@db:5432/college?sslmode=disable" {
		t.Fatalf("dsn %s", cfg.DatabaseURL)
	}
}

func TestDatabaseURLOverrides(t *testing.T) {
	m := base()
	delete(m, "POSTGRES_USER")
	delete(m, "POSTGRES_PASSWORD")
	m["DATABASE_URL"] = "postgres://u:p@h/db"
	cfg, err := Load(env(m))
	if err != nil || cfg.DatabaseURL != "postgres://u:p@h/db" {
		t.Fatalf("%v %s", err, cfg.DatabaseURL)
	}
}

func TestLoadErrors(t *testing.T) {
	cases := map[string]func(map[string]string){
		"missing secret":  func(m map[string]string) { delete(m, "JWT_SECRET") },
		"short secret":    func(m map[string]string) { m["JWT_SECRET"] = "short" },
		"missing cors":    func(m map[string]string) { delete(m, "CORS_ALLOWED_ORIGINS") },
		"missing db user": func(m map[string]string) { delete(m, "POSTGRES_USER") },
		"bad jdbc":        func(m map[string]string) { m["SPRING_DATASOURCE_URL"] = "postgres://x" },
		"bad expiration":  func(m map[string]string) { m["JWT_EXPIRATION_MS"] = "-1" },
		"bad docs flag":   func(m map[string]string) { m["API_DOCS_ENABLED"] = "maybe" },
	}
	for name, mutate := range cases {
		m := base()
		mutate(m)
		if _, err := Load(env(m)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}
