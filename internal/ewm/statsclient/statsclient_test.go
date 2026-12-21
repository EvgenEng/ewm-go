package statsclient_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/EvgenEng/ewm-go/internal/ewm/statsclient"
	"github.com/EvgenEng/ewm-go/internal/httpx"
)

var fixedNow = time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

func newClient(t *testing.T, h http.HandlerFunc) *statsclient.Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := statsclient.New(srv.URL+"/", statsclient.WithClock(func() time.Time { return fixedNow }))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestNewRejectsBadURL(t *testing.T) {
	for _, u := range []string{"", "stats:9090", "ftp://stats", "http://"} {
		if _, err := statsclient.New(u); err == nil {
			t.Errorf("New(%q) succeeded", u)
		}
	}
}

func TestRecordHit(t *testing.T) {
	var got map[string]string
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/hit" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusCreated)
	})
	if err := c.RecordHit(context.Background(), "/events/5", "10.0.0.1"); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"app": "ewm-main-service", "uri": "/events/5", "ip": "10.0.0.1", "timestamp": "2026-12-19 10:00:00",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("hit = %v, want %v", got, want)
	}
}

func TestRecordHitFailures(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	err := c.RecordHit(context.Background(), "/events", "10.0.0.1")
	if err == nil || !strings.Contains(err.Error(), "500") || !strings.Contains(err.Error(), "boom") {
		t.Errorf("err = %v", err)
	}

	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	dead, _ := statsclient.New(url)
	if err := dead.RecordHit(context.Background(), "/events", "10.0.0.1"); err == nil {
		t.Error("a dead server gave no error")
	}
	if _, err := dead.Views(context.Background(), []int64{1}); err == nil {
		t.Error("a dead server gave no error for views")
	}
}

func TestViews(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/stats" || q.Get("unique") != "true" ||
			q.Get("start") != "2000-01-01 00:00:00" || q.Get("end") != "2026-12-19 10:01:00" ||
			!reflect.DeepEqual(q["uris"], []string{"/events/1", "/events/2", "/events/3"}) {
			t.Errorf("query = %v", q)
		}
		_, _ = w.Write([]byte(`[{"app":"ewm-main-service","uri":"/events/2","hits":7},
			{"app":"other","uri":"/events/2","hits":1},{"app":"x","uri":"/events/1","hits":3},
			{"app":"x","uri":"/events/abc","hits":9},{"app":"x","uri":"/other","hits":9}]`))
	})
	got, err := c.Views(context.Background(), []int64{1, 2, 3})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[int64]int64{1: 3, 2: 8}; !reflect.DeepEqual(got, want) {
		t.Errorf("views = %v, want %v", got, want)
	}
}

func TestViewsEdgeCases(t *testing.T) {
	called := false
	c := newClient(t, func(w http.ResponseWriter, _ *http.Request) {
		called = true
		_, _ = w.Write([]byte(`not json`))
	})
	if got, err := c.Views(context.Background(), nil); err != nil || len(got) != 0 || called {
		t.Errorf("no ids: %v, %v, called=%v", got, err, called)
	}
	if _, err := c.Views(context.Background(), []int64{1}); err == nil {
		t.Error("broken JSON accepted")
	}
	bad := newClient(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadRequest) })
	if _, err := bad.Views(context.Background(), []int64{1}); err == nil {
		t.Error("status 400 accepted")
	}
}

func TestRequestIDIsPassedOn(t *testing.T) {
	var seen []string
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get(httpx.RequestIDHeader))
		if r.URL.Path == "/hit" {
			w.WriteHeader(http.StatusCreated)
			return
		}
		_, _ = w.Write([]byte("[]"))
	})

	ctx := httpx.WithRequestID(context.Background(), "trace-7")
	if err := c.RecordHit(ctx, "/events/1", "10.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Views(ctx, []int64{1}); err != nil {
		t.Fatal(err)
	}
	// Work that belongs to no request, such as the background sync, sends none.
	if _, err := c.Views(context.Background(), []int64{1}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"trace-7", "trace-7", ""}; !reflect.DeepEqual(seen, want) {
		t.Errorf("ids seen by stats-service = %q, want %q", seen, want)
	}
}
