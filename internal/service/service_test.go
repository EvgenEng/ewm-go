package service_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/EvgenEng/ewm-go/internal/pgdb/pgtest"
	"github.com/EvgenEng/ewm-go/internal/service"
)

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

func environment(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func newSpec(migrate func(context.Context, *pgxpool.Pool) error) service.Spec {
	return service.Spec{
		Name:        "test-service",
		DefaultAddr: ":0",
		Migrate:     migrate,
		Handler: func(pool *pgxpool.Pool, _ *slog.Logger) (http.Handler, error) {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := pool.Ping(r.Context()); err != nil {
					http.Error(w, err.Error(), http.StatusServiceUnavailable)
					return
				}
				_, _ = io.WriteString(w, "pong")
			}), nil
		},
	}
}

func TestRunServesUntilCanceled(t *testing.T) {
	addr := freeAddr(t)
	var migrated bool
	spec := newSpec(func(context.Context, *pgxpool.Pool) error { migrated = true; return nil })

	// Schema skips the test without a database; that must happen on the test's own goroutine.
	dbURL := pgtest.Schema(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- service.Run(ctx, environment(map[string]string{
			"DATABASE_URL": dbURL,
			"HTTP_ADDR":    addr,
			"LOG_LEVEL":    "error",
		}), spec)
	}()

	var body, requestID string
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err := http.Get("http://" + addr)
		if err == nil {
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			body = string(b)
			requestID = resp.Header.Get("X-Request-Id")
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("service did not come up: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if body != "pong" {
		t.Errorf("body = %q", body)
	}
	if requestID == "" {
		t.Error("the response has no X-Request-Id")
	}
	if !migrated {
		t.Error("migrations were not applied before serving")
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run = %v, want nil after a requested shutdown", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after cancellation")
	}
}

func TestRunStartupFailures(t *testing.T) {
	ok := func(context.Context, *pgxpool.Pool) error { return nil }

	t.Run("invalid configuration", func(t *testing.T) {
		err := service.Run(context.Background(), environment(nil), newSpec(ok))
		if err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("migration failure", func(t *testing.T) {
		boom := errors.New("bad migration")
		err := service.Run(context.Background(), environment(map[string]string{
			"DATABASE_URL": pgtest.Schema(t),
			"HTTP_ADDR":    freeAddr(t),
			"LOG_LEVEL":    "error",
		}), newSpec(func(context.Context, *pgxpool.Pool) error { return boom }))
		if !errors.Is(err, boom) {
			t.Errorf("err = %v, want the migration error", err)
		}
	})

	t.Run("address in use", func(t *testing.T) {
		busy, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer busy.Close()

		err = service.Run(context.Background(), environment(map[string]string{
			"DATABASE_URL": pgtest.Schema(t),
			"HTTP_ADDR":    busy.Addr().String(),
			"LOG_LEVEL":    "error",
		}), newSpec(ok))
		if err == nil || !strings.Contains(err.Error(), "listen") {
			t.Errorf("err = %v, want a listen error", err)
		}
	})

	t.Run("handler failure", func(t *testing.T) {
		boom := errors.New("bad setting")
		spec := newSpec(ok)
		spec.Handler = func(*pgxpool.Pool, *slog.Logger) (http.Handler, error) { return nil, boom }
		err := service.Run(context.Background(), environment(map[string]string{
			"DATABASE_URL": pgtest.Schema(t),
			"HTTP_ADDR":    freeAddr(t),
			"LOG_LEVEL":    "error",
		}), spec)
		if !errors.Is(err, boom) {
			t.Errorf("err = %v, want the handler error", err)
		}
	})
}

func TestWorkersRunNextToTheServerAndAreAwaited(t *testing.T) {
	addr := freeAddr(t)
	spec := newSpec(func(context.Context, *pgxpool.Pool) error { return nil })
	started, stopped := make(chan struct{}), make(chan struct{})
	spec.Workers = func(pool *pgxpool.Pool, _ *slog.Logger, _ prometheus.Registerer) ([]service.Worker, error) {
		return []service.Worker{func(ctx context.Context) {
			// The pool is still usable while the worker runs.
			if err := pool.Ping(ctx); err != nil {
				t.Errorf("worker ping: %v", err)
			}
			close(started)
			<-ctx.Done()
			time.Sleep(50 * time.Millisecond) // a slow shutdown must still be awaited
			close(stopped)
		}}, nil
	}

	dbURL := pgtest.Schema(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- service.Run(ctx, environment(map[string]string{"DATABASE_URL": dbURL, "HTTP_ADDR": addr, "LOG_LEVEL": "error"}), spec)
	}()

	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the worker did not start")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return")
	}
	select {
	case <-stopped:
	default:
		t.Error("Run returned before the worker finished")
	}
}

func TestWorkersFailureStopsTheStart(t *testing.T) {
	boom := errors.New("bad worker")
	spec := newSpec(func(context.Context, *pgxpool.Pool) error { return nil })
	spec.Workers = func(*pgxpool.Pool, *slog.Logger, prometheus.Registerer) ([]service.Worker, error) { return nil, boom }
	err := service.Run(context.Background(), environment(map[string]string{
		"DATABASE_URL": pgtest.Schema(t), "HTTP_ADDR": freeAddr(t), "LOG_LEVEL": "error",
	}), spec)
	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want the worker error", err)
	}
}
