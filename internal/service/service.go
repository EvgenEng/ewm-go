// Package service runs an EWM service: it reads the configuration, connects to
// the database, applies migrations and serves HTTP until asked to stop.
package service

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/EvgenEng/ewm-go/internal/config"
	"github.com/EvgenEng/ewm-go/internal/httpx"
	"github.com/EvgenEng/ewm-go/internal/pgdb"
	"github.com/EvgenEng/ewm-go/internal/version"
)

// Spec describes one service.
type Spec struct {
	// Name is used in log messages.
	Name string
	// DefaultAddr is the listen address when HTTP_ADDR is not set.
	DefaultAddr string
	// Migrate brings the database schema up to date.
	Migrate func(ctx context.Context, pool *pgxpool.Pool) error
	// Handler builds the HTTP handler on top of the database pool. An error
	// stops the start, so a wrong setting is noticed at once.
	Handler func(pool *pgxpool.Pool, log *slog.Logger) (http.Handler, error)
}

// dbWait is how long a starting service waits for its database.
const dbWait = 30 * time.Second

// Run starts the service described by spec and blocks until ctx is canceled
// and in-flight requests are finished, or until startup or serving fails.
func Run(ctx context.Context, getenv func(string) string, spec Spec) error {
	cfg, err := config.Load(getenv, spec.DefaultAddr)
	if err != nil {
		return err
	}
	log := cfg.Logger()
	slog.SetDefault(log)

	pool, err := pgdb.Connect(ctx, cfg.DatabaseURL, dbWait)
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := spec.Migrate(ctx, pool); err != nil {
		return err
	}

	handler, err := spec.Handler(pool, log)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	log.Info(spec.Name+" started", "addr", ln.Addr().String(), "version", version.Version)

	return httpx.Serve(ctx, srv, ln, cfg.ShutdownTimeout)
}
