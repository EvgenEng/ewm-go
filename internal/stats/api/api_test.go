package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/openapitest"
	"github.com/EvgenEng/ewm-go/internal/stats"
	"github.com/EvgenEng/ewm-go/internal/stats/api"
)

type fakeService struct {
	recorded stats.Hit
	query    stats.Query
	result   []stats.ViewStats
	err      error
}

func (f *fakeService) Record(_ context.Context, h stats.Hit) (stats.Hit, error) {
	f.recorded = h
	h.ID = 42
	return h, f.err
}

func (f *fakeService) Stats(_ context.Context, q stats.Query) ([]stats.ViewStats, error) {
	f.query = q
	return f.result, f.err
}

type fakePinger struct{ err error }

func (p fakePinger) Ping(context.Context) error { return p.err }

func newServer(t *testing.T, svc *fakeService, db api.Pinger) *httptest.Server {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := httptest.NewServer(api.New(svc, db, log))
	t.Cleanup(srv.Close)
	return srv
}

func post(t *testing.T, srv *httptest.Server, body string) *http.Response {
	t.Helper()
	resp, err := http.Post(srv.URL+"/hit", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func get(t *testing.T, srv *httptest.Server, path string) *http.Response {
	t.Helper()
	resp, err := http.Get(srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func decode[T any](t *testing.T, resp *http.Response) T {
	t.Helper()
	var v T
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	return v
}

const validHit = `{"app":"ewm-main-service","uri":"/events/1","ip":"192.163.0.1","timestamp":"2022-09-06 11:00:23"}`

func TestHit(t *testing.T) {
	svc := &fakeService{}
	srv := newServer(t, svc, fakePinger{})

	resp := post(t, srv, validHit)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want 201", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q", ct)
	}

	got := decode[map[string]any](t, resp)
	want := map[string]any{
		"id": float64(42), "app": "ewm-main-service", "uri": "/events/1",
		"ip": "192.163.0.1", "timestamp": "2022-09-06 11:00:23",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("body = %v, want %v", got, want)
	}
	if !svc.recorded.At.Equal(time.Date(2022, 9, 6, 11, 0, 23, 0, time.UTC)) {
		t.Errorf("recorded time = %v", svc.recorded.At)
	}
}

func TestHitRejectsBadInput(t *testing.T) {
	tests := []struct {
		name, body, message string
	}{
		{"empty body", ``, "empty"},
		{"malformed json", `{"app":`, "malformed JSON"},
		{"wrong type", `{"app": 5}`, `"app"`},
		{"unknown field", `{"app":"a","bogus":1}`, "bogus"},
		{"trailing data", validHit + ` {}`, "single JSON object"},
		{"missing timestamp", `{"app":"a","uri":"/","ip":"10.0.0.1"}`, "timestamp: is required"},
		{"bad timestamp", `{"app":"a","uri":"/","ip":"10.0.0.1","timestamp":"yesterday"}`, "yyyy-MM-dd HH:mm:ss"},
		{"iso timestamp", `{"app":"a","uri":"/","ip":"10.0.0.1","timestamp":"2022-09-06T11:00:23Z"}`, "yyyy-MM-dd HH:mm:ss"},
		{"blank app", `{"app":" ","uri":"/","ip":"10.0.0.1","timestamp":"2022-09-06 11:00:23"}`, "app: must not be blank"},
		{"bad ip", `{"app":"a","uri":"/","ip":"999.1.1.1","timestamp":"2022-09-06 11:00:23"}`, "ip:"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &fakeService{}
			resp := post(t, newServer(t, svc, fakePinger{}), tt.body)
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", resp.StatusCode)
			}
			apiErr := decode[map[string]any](t, resp)
			if apiErr["status"] != "BAD_REQUEST" {
				t.Errorf("status field = %v", apiErr["status"])
			}
			if msg, _ := apiErr["message"].(string); !strings.Contains(msg, tt.message) {
				t.Errorf("message = %q, want it to contain %q", msg, tt.message)
			}
			if _, err := time.Parse("2006-01-02 15:04:05", apiErr["timestamp"].(string)); err != nil {
				t.Errorf("error timestamp: %v", err)
			}
			if !svc.recorded.At.IsZero() {
				t.Error("service was called for invalid input")
			}
		})
	}
}

func TestStats(t *testing.T) {
	svc := &fakeService{result: []stats.ViewStats{
		{App: "ewm-main-service", URI: "/events/1", Hits: 6},
		{App: "ewm-main-service", URI: "/events/2", Hits: 2},
	}}
	srv := newServer(t, svc, fakePinger{})

	query := url.Values{
		"start":  {"2022-09-01 00:00:00"},
		"end":    {"2022-09-30 23:59:59"},
		"unique": {"true"},
	}
	resp := get(t, srv, "/stats?"+query.Encode())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	got := decode[[]map[string]any](t, resp)
	if len(got) != 2 || got[0]["hits"] != float64(6) || got[0]["uri"] != "/events/1" {
		t.Errorf("body = %v", got)
	}
	if !svc.query.Unique || svc.query.URIs != nil {
		t.Errorf("query = %+v", svc.query)
	}
	if !svc.query.End.Equal(time.Date(2022, 9, 30, 23, 59, 59, 0, time.UTC)) {
		t.Errorf("end = %v", svc.query.End)
	}
}

func TestStatsEmptyResultIsAnArray(t *testing.T) {
	srv := newServer(t, &fakeService{}, fakePinger{})
	resp := get(t, srv, "/stats?start=2022-09-01+00:00:00&end=2022-09-02+00:00:00")
	body, _ := io.ReadAll(resp.Body)
	if strings.TrimSpace(string(body)) != "[]" {
		t.Errorf("body = %q, want []", body)
	}
}

func TestStatsURIs(t *testing.T) {
	const times = "start=2022-09-01+00:00:00&end=2022-09-02+00:00:00"
	tests := []struct {
		name, query string
		want        []string
	}{
		{"none", times, nil},
		{"repeated", times + "&uris=/a&uris=/b", []string{"/a", "/b"}},
		{"comma separated", times + "&uris=/a,/b", []string{"/a", "/b"}},
		{"mixed with blanks", times + "&uris=/a,,%20&uris=/b", []string{"/a", "/b"}},
		{"encoded", times + "&uris=%2Fevents%2F1", []string{"/events/1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &fakeService{}
			get(t, newServer(t, svc, fakePinger{}), "/stats?"+tt.query)
			if !reflect.DeepEqual(svc.query.URIs, tt.want) {
				t.Errorf("URIs = %q, want %q", svc.query.URIs, tt.want)
			}
		})
	}
}

func TestStatsRejectsBadInput(t *testing.T) {
	tests := []struct {
		name, query, message string
	}{
		{"no parameters", "", "start: is required"},
		{"no end", "start=2022-09-01+00:00:00", "end: is required"},
		{"bad start", "start=2022-09-01&end=2022-09-02+00:00:00", "start:"},
		{"bad unique", "start=2022-09-01+00:00:00&end=2022-09-02+00:00:00&unique=maybe", "unique:"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := get(t, newServer(t, &fakeService{}, fakePinger{}), "/stats?"+tt.query)
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", resp.StatusCode)
			}
			if msg := decode[map[string]any](t, resp)["message"].(string); !strings.Contains(msg, tt.message) {
				t.Errorf("message = %q, want it to contain %q", msg, tt.message)
			}
		})
	}
}

func TestValidationErrorFromServiceIsBadRequest(t *testing.T) {
	svc := &fakeService{err: apperr.New(apperr.Invalid, "start: must not be after end")}
	resp := get(t, newServer(t, svc, fakePinger{}), "/stats?start=2022-09-02+00:00:00&end=2022-09-01+00:00:00")
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", resp.StatusCode)
	}
}

func TestInternalErrorsDoNotLeak(t *testing.T) {
	svc := &fakeService{err: errors.New("pq: password authentication failed for user postgres")}
	srv := newServer(t, svc, fakePinger{})

	for _, resp := range []*http.Response{
		post(t, srv, validHit),
		get(t, srv, "/stats?start=2022-09-01+00:00:00&end=2022-09-02+00:00:00"),
	} {
		if resp.StatusCode != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500", resp.StatusCode)
		}
		body, _ := io.ReadAll(resp.Body)
		if strings.Contains(string(body), "password") {
			t.Errorf("internal error leaked to the client: %s", body)
		}
	}
}

func TestRouting(t *testing.T) {
	srv := newServer(t, &fakeService{}, fakePinger{})

	resp := get(t, srv, "/hit")
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET /hit = %d, want 405", resp.StatusCode)
	}
	resp = get(t, srv, "/nope")
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET /nope = %d, want 404", resp.StatusCode)
	}
}

func TestHealth(t *testing.T) {
	t.Run("ok", func(t *testing.T) {
		resp := get(t, newServer(t, &fakeService{}, fakePinger{}), "/healthz")
		if resp.StatusCode != http.StatusOK {
			t.Errorf("status = %d, want 200", resp.StatusCode)
		}
	})
	t.Run("database down", func(t *testing.T) {
		resp := get(t, newServer(t, &fakeService{}, fakePinger{errors.New("down")}), "/healthz")
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Errorf("status = %d, want 503", resp.StatusCode)
		}
	})
}

func TestPatternsListEveryRoute(t *testing.T) {
	got := api.Patterns()
	slices.Sort(got)
	if want := []string{"GET /healthz", "GET /openapi.yaml", "GET /stats", "POST /hit"}; !slices.Equal(got, want) {
		t.Errorf("patterns = %v, want %v", got, want)
	}
}

func TestOpenAPIMatchesRoutes(t *testing.T) {
	contract := openapitest.Load(t, api.OpenAPI())
	contract.CheckRoutes(t, api.Patterns(), []string{"GET /readyz", "GET /metrics"})
}
