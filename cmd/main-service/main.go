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

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/EvgenEng/ewm-go/internal/ewm/api"
	"github.com/EvgenEng/ewm-go/internal/ewm/category"
	"github.com/EvgenEng/ewm-go/internal/ewm/comment"
	"github.com/EvgenEng/ewm-go/internal/ewm/compilation"
	"github.com/EvgenEng/ewm-go/internal/ewm/event"
	"github.com/EvgenEng/ewm-go/internal/ewm/postgres"
	"github.com/EvgenEng/ewm-go/internal/ewm/request"
	"github.com/EvgenEng/ewm-go/internal/ewm/statsclient"
	"github.com/EvgenEng/ewm-go/internal/ewm/user"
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

func newSpec(getenv func(string) string) service.Spec {
	return service.Spec{
		Name:        "main-service",
		DefaultAddr: ":8080",
		Migrate:     postgres.Migrate,
		Handler: func(pool *pgxpool.Pool, log *slog.Logger) (http.Handler, error) {
			opts := []event.Option{event.WithLogger(log)}
			if url := getenv("STATS_SERVICE_URL"); url != "" {
				stats, err := statsclient.New(url)
				if err != nil {
					return nil, fmt.Errorf("STATS_SERVICE_URL: %w", err)
				}
				opts = append(opts, event.WithStats(stats))
			} else {
				log.Warn("STATS_SERVICE_URL is not set: visits are not counted and views are always 0")
			}
			events := event.NewService(postgres.NewEventStore(pool), opts...)
			return api.New(
				user.NewService(postgres.NewUserStore(pool)),
				category.NewService(postgres.NewCategoryStore(pool)),
				events,
				request.NewService(postgres.NewRequestStore(pool)),
				compilation.NewService(postgres.NewCompilationStore(pool), events),
				comment.NewService(postgres.NewCommentStore(pool)),
				pool, log,
			), nil
		},
	}
}
