// Command stats-service collects hits on the endpoints of other services and
// reports how often they were visited.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/EvgenEng/ewm-go/internal/httpx"
	"github.com/EvgenEng/ewm-go/internal/pgdb"
	"github.com/EvgenEng/ewm-go/internal/stats"
	"github.com/EvgenEng/ewm-go/internal/stats/api"
	"github.com/EvgenEng/ewm-go/internal/stats/postgres"
)

func main() {
	os.Exit(realMain())
}

func realMain() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Getenv); err != nil {
		fmt.Fprintln(os.Stderr, "stats-service:", err)
		return 1
	}
	return 0
}

func run(ctx context.Context, getenv func(string) string) error {
	cfg, err := loadConfig(getenv)
	if err != nil {
		return err
	}
	log := cfg.logger()
	slog.SetDefault(log)

	pool, err := pgdb.Connect(ctx, cfg.databaseURL, 30*time.Second)
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := postgres.Migrate(ctx, pool); err != nil {
		return err
	}

	svc := stats.NewService(postgres.New(pool))
	srv := &http.Server{
		Handler:           api.New(svc, pool, log),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ln, err := net.Listen("tcp", cfg.addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	log.Info("stats-service started", "addr", ln.Addr().String())

	return httpx.Serve(ctx, srv, ln, cfg.shutdownTimeout)
}
