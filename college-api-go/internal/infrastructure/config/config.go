// Package config loads settings from environment variables. Names are the
// ones the retired Java service used, so existing .env files keep working.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is the runtime configuration.
type Config struct {
	Port               string
	DatabaseURL        string
	JWTSecret          string
	JWTExpiration      time.Duration
	CORSAllowedOrigins []string
	FrontendURL        string
	DocsEnabled        bool

	// Identity
	PasswordResetTokenExpiry time.Duration // PASSWORD_RESET_TOKEN_EXPIRY_HOURS, default 24
	AdminUsername            string        // APP_ADMIN_USERNAME (bootstrap; optional)
	AdminEmail               string        // APP_ADMIN_EMAIL
	AdminPassword            string        // APP_ADMIN_PASSWORD

	// Email (Resend). Empty key → emails are logged and dropped.
	ResendAPIKey    string // RESEND_API_KEY
	ResendFromEmail string // RESEND_FROM_EMAIL, default noreply@example.com

	// Documents
	StoragePath string // DOCUMENTS_STORAGE_PATH, default /app/documents

	// Embeddings (cloud). EMBEDDING_PROVIDER=gemini|none; empty key → none.
	EmbeddingProvider   string // EMBEDDING_PROVIDER, default gemini
	EmbeddingModel      string // EMBEDDING_MODEL, default gemini-embedding-001
	EmbeddingDimensions int    // fixed by the vector(768) column
	GeminiAPIKey        string // GEMINI_API_KEY
	GeminiBaseURL       string // GEMINI_BASE_URL, default https://generativelanguage.googleapis.com

	// Chat retrieval: maximum cosine distance (<=>) of a matching chunk.
	ChatSimilarityThreshold float64 // CHAT_SIMILARITY_THRESHOLD, default 0.7
}

// EmbeddingDimensions is the width of document_embedding.embedding.
const EmbeddingDimensions = 768

// Load reads the configuration using getenv (os.Getenv in production).
func Load(getenv func(string) string) (Config, error) {
	var errs []error
	get := func(key, def string) string {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return v
		}
		return def
	}
	required := func(key string) string {
		v := get(key, "")
		if v == "" {
			errs = append(errs, fmt.Errorf("%s is required", key))
		}
		return v
	}

	cfg := Config{
		Port:        get("PORT", "8080"),
		JWTSecret:   required("JWT_SECRET"),
		FrontendURL: get("FRONTEND_URL", "http://localhost:3000"),
	}

	cfg.AdminUsername = get("APP_ADMIN_USERNAME", "")
	cfg.AdminEmail = get("APP_ADMIN_EMAIL", "")
	cfg.AdminPassword = get("APP_ADMIN_PASSWORD", "")
	cfg.ResendAPIKey = get("RESEND_API_KEY", "")
	cfg.ResendFromEmail = get("RESEND_FROM_EMAIL", "noreply@example.com")
	cfg.StoragePath = get("DOCUMENTS_STORAGE_PATH", "/app/documents")
	cfg.EmbeddingProvider = strings.ToLower(get("EMBEDDING_PROVIDER", "gemini"))
	cfg.EmbeddingModel = get("EMBEDDING_MODEL", "gemini-embedding-001")
	cfg.EmbeddingDimensions = EmbeddingDimensions
	cfg.GeminiAPIKey = get("GEMINI_API_KEY", "")
	cfg.GeminiBaseURL = strings.TrimRight(get("GEMINI_BASE_URL", "https://generativelanguage.googleapis.com"), "/")
	if cfg.EmbeddingProvider != "gemini" && cfg.EmbeddingProvider != "none" {
		errs = append(errs, errors.New("EMBEDDING_PROVIDER must be gemini or none"))
	}
	if cfg.EmbeddingProvider == "gemini" && cfg.GeminiAPIKey == "" {
		cfg.EmbeddingProvider = "none" // knowledge base disabled, like OLLAMA_ENABLED=false
	}

	hours, err := strconv.Atoi(get("PASSWORD_RESET_TOKEN_EXPIRY_HOURS", "24"))
	if err != nil || hours <= 0 {
		errs = append(errs, errors.New("PASSWORD_RESET_TOKEN_EXPIRY_HOURS must be a positive integer"))
	}
	cfg.PasswordResetTokenExpiry = time.Duration(hours) * time.Hour

	cfg.ChatSimilarityThreshold, err = strconv.ParseFloat(get("CHAT_SIMILARITY_THRESHOLD", "0.7"), 64)
	if err != nil || cfg.ChatSimilarityThreshold <= 0 || cfg.ChatSimilarityThreshold > 2 {
		errs = append(errs, errors.New("CHAT_SIMILARITY_THRESHOLD must be a number in (0, 2]"))
	}

	expMs, err := strconv.ParseInt(get("JWT_EXPIRATION_MS", "86400000"), 10, 64)
	if err != nil || expMs <= 0 {
		errs = append(errs, errors.New("JWT_EXPIRATION_MS must be a positive integer"))
	}
	cfg.JWTExpiration = time.Duration(expMs) * time.Millisecond

	for _, o := range strings.Split(required("CORS_ALLOWED_ORIGINS"), ",") {
		if o = strings.TrimSpace(o); o != "" {
			cfg.CORSAllowedOrigins = append(cfg.CORSAllowedOrigins, o)
		}
	}

	cfg.DocsEnabled, err = strconv.ParseBool(get("API_DOCS_ENABLED", "false"))
	if err != nil {
		errs = append(errs, errors.New("API_DOCS_ENABLED must be a boolean"))
	}

	if dsn := get("DATABASE_URL", ""); dsn != "" {
		cfg.DatabaseURL = dsn
	} else {
		dsn, err := FromJDBC(
			get("SPRING_DATASOURCE_URL", "jdbc:postgresql://localhost:5432/postgres"),
			required("POSTGRES_USER"),
			required("POSTGRES_PASSWORD"),
		)
		if err != nil {
			errs = append(errs, err)
		}
		cfg.DatabaseURL = dsn
	}

	if cfg.JWTSecret != "" && len(cfg.JWTSecret) < 32 {
		errs = append(errs, errors.New("JWT_SECRET must be at least 32 bytes"))
	}
	return cfg, errors.Join(errs...)
}

// FromEnv loads the configuration from the process environment.
func FromEnv() (Config, error) { return Load(os.Getenv) }

// FromJDBC converts a Spring JDBC URL plus credentials into a pgx DSN.
func FromJDBC(jdbcURL, user, password string) (string, error) {
	raw, ok := strings.CutPrefix(jdbcURL, "jdbc:")
	if !ok {
		return "", errors.New("SPRING_DATASOURCE_URL must start with jdbc")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "postgresql" || u.Host == "" {
		return "", errors.New("SPRING_DATASOURCE_URL must look like jdbc:postgresql://host:port/db")
	}
	u.Scheme = "postgres"
	if user != "" {
		u.User = url.UserPassword(user, password)
	}
	return u.String(), nil
}
