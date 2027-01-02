// Package service runs an EWM service: it reads the configuration, connects to
// the database, applies migrations and serves HTTP until asked to stop.
package service

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/EvgenEng/ewm-go/internal/config"
	"github.com/EvgenEng/ewm-go/internal/httpx"
	"github.com/EvgenEng/ewm-go/internal/metrics"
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
	// Workers builds background jobs that run next to the HTTP server. Each
	// job must return soon after its context is canceled. It may be nil.
	// reg is where a job registers its metrics.
	Workers func(pool *pgxpool.Pool, log *slog.Logger, reg prometheus.Registerer) ([]Worker, error)
}

// Worker is a background job: it runs until ctx is canceled.
type Worker func(ctx context.Context)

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
	ready := NewReadiness(pool)
	reg := prometheus.NewRegistry()
	httpMetrics := metrics.NewHTTP(reg)
	reg.MustRegister(
		metrics.NewPoolCollector(pool),
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	root := http.NewServeMux()
	root.Handle("GET /readyz", ready)
	root.Handle("GET /metrics", promhttp.HandlerFor(reg, promhttp.HandlerOpts{Registry: reg}))
	root.Handle("/", handler)
	// The request id is outermost, so that everything inside, access log
	// included, sees it. The metrics wrap the router, which names the route.
	handler = httpx.Chain(root, httpx.RequestID(), httpMetrics.Middleware())
	var workers []Worker
	if spec.Workers != nil {
		if workers, err = spec.Workers(pool, log, reg); err != nil {
			return err
		}
	}
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	if cfg.PprofAddr != "" {
		if err := servePprof(ctx, cfg.PprofAddr, log); err != nil {
			return err
		}
	}

	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	log.Info(spec.Name+" started", "addr", ln.Addr().String(), "version", version.Version)

	// The workers stop when the server does, and are awaited before the
	// database pool is closed under them.
	workCtx, stopWorkers := context.WithCancel(ctx)
	var wg sync.WaitGroup
	for _, w := range workers {
		wg.Go(func() { w(workCtx) })
	}
	serveCtx, release := ready.stopAfter(ctx, cfg.ShutdownDelay)
	defer release()
	err = httpx.Serve(serveCtx, srv, ln, cfg.ShutdownTimeout)
	stopWorkers()
	wg.Wait()
	return err
}
