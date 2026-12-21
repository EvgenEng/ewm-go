package service_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/EvgenEng/ewm-go/internal/pgdb/pgtest"
	"github.com/EvgenEng/ewm-go/internal/service"
)

type fakeDB struct{ err error }

func (f fakeDB) Ping(context.Context) error { return f.err }

func probe(h http.Handler) int {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	return rec.Code
}

func TestReadiness(t *testing.T) {
	if got := probe(service.NewReadiness(fakeDB{})); got != http.StatusOK {
		t.Errorf("healthy: %d", got)
	}
	if got := probe(service.NewReadiness(fakeDB{err: errors.New("down")})); got != http.StatusServiceUnavailable {
		t.Errorf("database down: %d", got)
	}
	r := service.NewReadiness(fakeDB{})
	r.Drain()
	if got := probe(r); got != http.StatusServiceUnavailable {
		t.Errorf("draining: %d", got)
	}
}

func TestReadyzGoesUnreadyBeforeTheServerStops(t *testing.T) {
	addr := freeAddr(t)
	spec := newSpec(func(context.Context, *pgxpool.Pool) error { return nil })
	spec.Handler = func(*pgxpool.Pool, *slog.Logger) (http.Handler, error) {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "pong") }), nil
	}
	dbURL := pgtest.Schema(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- service.Run(ctx, environment(map[string]string{
			"DATABASE_URL": dbURL, "HTTP_ADDR": addr, "LOG_LEVEL": "error", "SHUTDOWN_DELAY": "1s",
		}), spec)
	}()

	status := func(path string) int {
		resp, err := http.Get("http://" + addr + path)
		if err != nil {
			return -1
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	waitFor := func(path string, want int) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for status(path) != want {
			if time.Now().After(deadline) {
				t.Fatalf("%s never answered %d", path, want)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	waitFor("/readyz", http.StatusOK)
	if got := status("/"); got != http.StatusOK {
		t.Errorf("service routes: %d", got)
	}

	cancel()
	// During the delay the probe fails while the service still serves.
	waitFor("/readyz", http.StatusServiceUnavailable)
	if got := status("/"); got != http.StatusOK {
		t.Errorf("a draining service must keep serving, got %d", got)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after the delay")
	}
}

func TestMetricsEndpointExposesHTTPMetrics(t *testing.T) {
	addr := freeAddr(t)
	spec := newSpec(func(context.Context, *pgxpool.Pool) error { return nil })
	// A router of its own, as the real services have: it names the route of each request.
	spec.Handler = func(*pgxpool.Pool, *slog.Logger) (http.Handler, error) {
		mux := http.NewServeMux()
		mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "pong") })
		return mux, nil
	}
	dbURL := pgtest.Schema(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- service.Run(ctx, environment(map[string]string{"DATABASE_URL": dbURL, "HTTP_ADDR": addr, "LOG_LEVEL": "error"}), spec)
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run = %v", err)
		}
	}()

	get := func(path string) (int, string) {
		resp, err := http.Get("http://" + addr + path)
		if err != nil {
			return -1, ""
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if code, _ := get("/readyz"); code == http.StatusOK {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the service did not come up")
		}
		time.Sleep(20 * time.Millisecond)
	}
	get("/")
	get("/no/such/page")

	code, body := get("/metrics")
	if code != http.StatusOK {
		t.Fatalf("/metrics: %d", code)
	}
	for _, want := range []string{
		`ewm_http_requests_total{code="200",method="GET",route="GET /{$}"} 1`,
		`ewm_http_requests_total{code="404",method="GET",route="unmatched"} 1`,
		`ewm_http_requests_total{code="200",method="GET",route="GET /readyz"}`,
		"ewm_http_request_duration_seconds_bucket",
		"ewm_http_requests_in_flight 1", // the scrape itself
		`ewm_db_pool_connections{state="idle"}`,
		"ewm_db_pool_max_connections",
		"go_goroutines",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/metrics lacks %q", want)
		}
	}
}
