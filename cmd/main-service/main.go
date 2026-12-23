// Command main-service is the public API of Explore With Me: users,
// categories, events and everything around them.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/EvgenEng/ewm-go/internal/ewm/api"
	"github.com/EvgenEng/ewm-go/internal/ewm/category"
	"github.com/EvgenEng/ewm-go/internal/ewm/comment"
	"github.com/EvgenEng/ewm-go/internal/ewm/compilation"
	"github.com/EvgenEng/ewm-go/internal/ewm/event"
	"github.com/EvgenEng/ewm-go/internal/ewm/postgres"
	"github.com/EvgenEng/ewm-go/internal/ewm/request"
	"github.com/EvgenEng/ewm-go/internal/ewm/statsclient"
	"github.com/EvgenEng/ewm-go/internal/ewm/user"
	"github.com/EvgenEng/ewm-go/internal/metrics"
	"github.com/EvgenEng/ewm-go/internal/service"
)

func main() {
	os.Exit(realMain())
}

func realMain() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := service.Run(ctx, os.Getenv, newSpec(os.Getenv)); err != nil {
		fmt.Fprintln(os.Stderr, "main-service:", err)
		return 1
	}
	return 0
}

// defaultSyncInterval is how often views are copied from the statistics.
const defaultSyncInterval = time.Minute

func newSpec(getenv func(string) string) service.Spec {
	return service.Spec{
		Name:        "main-service",
		DefaultAddr: ":8080",
		Migrate:     postgres.Migrate,
		Handler: func(pool *pgxpool.Pool, log *slog.Logger) (http.Handler, error) {
			stats, err := newStats(getenv)
			if err != nil {
				return nil, err
			}
			opts := []event.Option{event.WithLogger(log)}
			if stats != nil {
				opts = append(opts, event.WithStats(stats))
			} else {
				log.Warn("STATS_SERVICE_URL is not set: visits are not counted and views are always 0")
			}
			setup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			authSvc, err := newAuth(setup, getenv, postgres.NewAuthStore(pool), log)
			if err != nil {
				return nil, err
			}
			var apiOpts []api.Option
			if authSvc != nil {
				apiOpts = append(apiOpts, api.WithAuth(authSvc))
				log.Info("authentication is on")
			} else {
				log.Warn("AUTH_ENABLED is not true: every endpoint is open to everyone")
			}
			return api.New(
				user.NewService(postgres.NewUserStore(pool)),
				category.NewService(postgres.NewCategoryStore(pool)),
				event.NewService(postgres.NewEventStore(pool), opts...),
				request.NewService(postgres.NewRequestStore(pool)),
				compilation.NewService(postgres.NewCompilationStore(pool)),
				comment.NewService(postgres.NewCommentStore(pool)),
				pool, log, apiOpts...,
			), nil
		},
		// Views are copied from stats-service into the events' table, so that
		// lists can be ordered by them without asking it.
		Workers: func(pool *pgxpool.Pool, log *slog.Logger, reg prometheus.Registerer) ([]service.Worker, error) {
			stats, err := newStats(getenv)
			if err != nil {
				return nil, err
			}
			every, err := syncInterval(getenv)
			if err != nil {
				return nil, err
			}
			if stats == nil {
				return nil, nil
			}
			viewSync := event.NewViewSync(postgres.NewEventStore(pool), stats, log,
				event.WithSyncObserver(metrics.NewViewSync(reg)))
			return []service.Worker{func(ctx context.Context) { viewSync.Run(ctx, every) }}, nil
		},
	}
}

// newStats returns the client of stats-service, or nil if STATS_SERVICE_URL is not set.
func newStats(getenv func(string) string) (*statsclient.Client, error) {
	url := getenv("STATS_SERVICE_URL")
	if url == "" {
		return nil, nil
	}
	stats, err := statsclient.New(url)
	if err != nil {
		return nil, fmt.Errorf("STATS_SERVICE_URL: %w", err)
	}
	return stats, nil
}

// syncInterval reads VIEWS_SYNC_INTERVAL, such as "30s" or "5m".
func syncInterval(getenv func(string) string) (time.Duration, error) {
	raw := getenv("VIEWS_SYNC_INTERVAL")
	if raw == "" {
		return defaultSyncInterval, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < time.Second {
		return 0, fmt.Errorf("VIEWS_SYNC_INTERVAL: %q must be a duration of at least 1s, such as 30s or 5m", raw)
	}
	return d, nil
}
