// Command api runs college-api. This file is the composition root: the only
// place that knows every concrete type and wires the layers
// (infrastructure → adapters → use cases → domain).
//
// Usage:
//
//	api              serve HTTP (applies migrations first)
//	api healthcheck  exit 0 when GET /healthz on the local server answers 200
//	                 (for container healthchecks; the image has no shell/curl)
//	api reindex      re-embed knowledge-base documents for the active
//	                 EMBEDDING_MODEL and drop vectors of other models
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgxpool"

	"mural-uni.local/college-api-go/internal/adapter/postgres"
	"mural-uni.local/college-api-go/internal/adapter/postgres/identitydb"
	"mural-uni.local/college-api-go/internal/adapter/rest/middleware"
	"mural-uni.local/college-api-go/internal/adapter/rest/router"
	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/infrastructure/config"
	"mural-uni.local/college-api-go/internal/infrastructure/database"
	"mural-uni.local/college-api-go/internal/infrastructure/email"
	"mural-uni.local/college-api-go/internal/infrastructure/jwt"
	"mural-uni.local/college-api-go/internal/infrastructure/migrate"
	"mural-uni.local/college-api-go/internal/usecase/access"
	"mural-uni.local/college-api-go/internal/usecase/authn"
	"mural-uni.local/college-api-go/internal/usecase/document"
)

// app is what the module wiring files (wire_*.go) share. Each module's wire
// function builds its repositories, use cases and handlers from these and
// appends its route registrations.
type app struct {
	cfg    config.Config
	pool   *pgxpool.Pool
	tx     *postgres.TxManager
	tokens *jwt.Service
	mailer *email.Client

	// Set by wireKnowledge, consumed by wireDocuments.
	indexer  document.Indexer
	detector document.FileTypeDetector

	// Set by wireKnowledge: re-embeds documents for the active model.
	reindex func(context.Context) error

	routes []func(huma.API)

	// Run in reverse order after the HTTP server has shut down (drain
	// background workers).
	closers []func()
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "serve":
		err = run(false)
	case "reindex":
		err = run(true)
	case "healthcheck":
		err = healthcheck()
	default:
		err = errors.New("unknown command " + cmd + " (want serve, reindex or healthcheck)")
	}
	if err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func healthcheck() error {
	port, err := strconv.Atoi(os.Getenv("PORT"))
	if err != nil || port <= 0 || port > 65535 {
		port = 8080
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	//nolint:gosec // G704: loopback-only URL, port validated as an integer
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+strconv.Itoa(port)+"/healthz", http.NoBody)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req) //nolint:gosec // G704: see above
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New("healthz returned " + resp.Status)
	}
	return nil
}

func run(reindexOnly bool) error {
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Infrastructure
	pool, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := migrate.Up(ctx, pool); err != nil {
		return err
	}

	tokens, err := jwt.New(cfg.JWTSecret, cfg.JWTExpiration)
	if err != nil {
		return err
	}

	a := &app{
		cfg:    cfg,
		pool:   pool,
		tx:     postgres.NewTxManager(pool),
		tokens: tokens,
		mailer: email.New(cfg.ResendAPIKey, cfg.ResendFromEmail),
	}
	// Order matters only where a module consumes another's port.
	for _, wire := range []func(context.Context, *app) error{
		wireIdentity,
		wireNotices,
		wireKnowledge, // before wireDocuments: provides indexer + detector
		wireDocuments,
	} {
		if err := wire(ctx, a); err != nil {
			return err
		}
	}

	if reindexOnly {
		if a.reindex == nil {
			return errors.New("reindex is not available: the knowledge module is not wired")
		}
		return a.reindex(ctx)
	}

	rules, err := identitydb.NewAccessRuleRepository(pool).ListAccessRules(ctx)
	if err != nil {
		slog.Error("could not load route_access_rules, falling back to admin-only", "err", err)
		rules = domain.FallbackAccessRules()
	}

	authenticator := authn.NewAuthenticator(tokens, identitydb.NewUserRepository(pool))
	authorizer := access.NewAuthorizer(rules)

	// Driving adapter (HTTP)
	srv := &http.Server{
		Addr: ":" + cfg.Port,
		Handler: router.New(router.Options{
			DocsEnabled:    cfg.DocsEnabled,
			AllowedOrigins: cfg.CORSAllowedOrigins,
			Authenticator:  authenticator,
			Policy:         authorizer,
			RateLimiter:    middleware.NewRateLimiter(middleware.DefaultPolicies, nil),
			Register: func(api huma.API) {
				for _, register := range a.routes {
					register(api)
				}
			},
		}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       2 * time.Minute, // 50 MB uploads
		WriteTimeout:      2 * time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    1 << 20,
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("listening", "addr", srv.Addr, "docs", cfg.DocsEnabled)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	err = srv.Shutdown(shutdownCtx) //nolint:contextcheck // the request context is already canceled
	for i := len(a.closers) - 1; i >= 0; i-- {
		a.closers[i]()
	}
	return err
}
