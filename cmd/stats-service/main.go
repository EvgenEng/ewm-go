// Command stats-service collects hits on the endpoints of other services and
// reports how often they were visited.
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

	"github.com/EvgenEng/ewm-go/internal/service"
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

	if err := service.Run(ctx, os.Getenv, spec); err != nil {
		fmt.Fprintln(os.Stderr, "stats-service:", err)
		return 1
	}
	return 0
}

var spec = service.Spec{
	Name:        "stats-service",
	DefaultAddr: ":9090",
	Migrate:     postgres.Migrate,
	Handler: func(pool *pgxpool.Pool, log *slog.Logger) (http.Handler, error) {
		return api.New(stats.NewService(postgres.New(pool)), pool, log), nil
	},
}
