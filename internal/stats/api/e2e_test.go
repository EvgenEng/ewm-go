package api_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/EvgenEng/ewm-go/internal/openapitest"
	"github.com/EvgenEng/ewm-go/internal/pgdb/pgtest"
	"github.com/EvgenEng/ewm-go/internal/stats"
	"github.com/EvgenEng/ewm-go/internal/stats/api"
	"github.com/EvgenEng/ewm-go/internal/stats/postgres"
)

// TestEndToEnd drives the service through HTTP with a real database, the way
// the main service does: it records hits and then reads the statistics back.
func TestEndToEnd(t *testing.T) {
	pool := pgtest.New(t, postgres.Migrate)
	svc := stats.NewService(postgres.New(pool))
	contract := openapitest.Load(t, api.OpenAPI())
	handler := api.New(svc, pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	srv := httptest.NewServer(contract.Wrap(t, handler))
	t.Cleanup(srv.Close)

	hits := []string{
		`{"app":"ewm-main-service","uri":"/events/1","ip":"192.163.0.1","timestamp":"2022-09-06 11:00:23"}`,
		`{"app":"ewm-main-service","uri":"/events/1","ip":"192.163.0.1","timestamp":"2022-09-06 11:05:00"}`,
		`{"app":"ewm-main-service","uri":"/events/1","ip":"192.163.0.2","timestamp":"2022-09-06 12:00:00"}`,
		`{"app":"ewm-main-service","uri":"/events/2","ip":"192.163.0.1","timestamp":"2022-09-07 09:00:00"}`,
	}
	for _, body := range hits {
		if resp := post(t, srv, body); resp.StatusCode != http.StatusCreated {
			t.Fatalf("POST /hit = %d", resp.StatusCode)
		}
	}

	stat := func(extra url.Values) []map[string]any {
		q := url.Values{"start": {"2022-09-06 00:00:00"}, "end": {"2022-09-08 00:00:00"}}
		for k, v := range extra {
			q[k] = v
		}
		resp := get(t, srv, "/stats?"+q.Encode())
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /stats = %d", resp.StatusCode)
		}
		return decode[[]map[string]any](t, resp)
	}

	got := stat(nil)
	if len(got) != 2 || got[0]["uri"] != "/events/1" || got[0]["hits"] != float64(3) || got[1]["hits"] != float64(1) {
		t.Errorf("all hits: %v", got)
	}

	got = stat(url.Values{"unique": {"true"}})
	if got[0]["hits"] != float64(2) {
		t.Errorf("unique hits on /events/1 = %v, want 2", got[0]["hits"])
	}

	got = stat(url.Values{"uris": {"/events/2"}})
	if len(got) != 1 || got[0]["uri"] != "/events/2" {
		t.Errorf("filtered: %v", got)
	}

	if resp := get(t, srv, "/healthz"); resp.StatusCode != http.StatusOK {
		t.Errorf("GET /healthz = %d", resp.StatusCode)
	}
}
