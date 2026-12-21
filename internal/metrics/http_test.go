package metrics_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"github.com/EvgenEng/ewm-go/internal/httpx"
	"github.com/EvgenEng/ewm-go/internal/metrics"
)

// find returns the metric of the named family whose labels are exactly want.
func find(t *testing.T, reg *prometheus.Registry, name string, want map[string]string) *dto.Metric {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range families {
		if f.GetName() != name {
			continue
		}
	metrics:
		for _, m := range f.GetMetric() {
			if len(m.GetLabel()) != len(want) {
				continue
			}
			for _, l := range m.GetLabel() {
				if want[l.GetName()] != l.GetValue() {
					continue metrics
				}
			}
			return m
		}
	}
	return nil
}

func newRouter(t *testing.T) (http.Handler, *prometheus.Registry) {
	t.Helper()
	reg := prometheus.NewRegistry()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /items/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") == "0" {
			http.Error(w, "no such item", http.StatusNotFound)
		}
	})
	mux.HandleFunc("POST /items", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusCreated) })
	return httpx.Chain(mux, metrics.NewHTTP(reg).Middleware()), reg
}

func do(h http.Handler, method, path string) {
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(method, path, nil))
}

func TestRequestsAreCountedByRoutePatternNotByPath(t *testing.T) {
	h, reg := newRouter(t)
	for _, id := range []string{"1", "2", "3"} {
		do(h, http.MethodGet, "/items/"+id)
	}
	do(h, http.MethodGet, "/items/0")
	do(h, http.MethodPost, "/items")

	ok := find(t, reg, "ewm_http_requests_total", map[string]string{"route": "GET /items/{id}", "method": "GET", "code": "200"})
	if ok == nil || ok.GetCounter().GetValue() != 3 {
		t.Errorf("200 on /items/{id}: %v", ok)
	}
	notFound := find(t, reg, "ewm_http_requests_total", map[string]string{"route": "GET /items/{id}", "method": "GET", "code": "404"})
	if notFound == nil || notFound.GetCounter().GetValue() != 1 {
		t.Errorf("404 on /items/{id}: %v", notFound)
	}
	created := find(t, reg, "ewm_http_requests_total", map[string]string{"route": "POST /items", "method": "POST", "code": "201"})
	if created == nil || created.GetCounter().GetValue() != 1 {
		t.Errorf("201 on POST /items: %v", created)
	}
}

func TestUnknownRoutesAndMethodsKeepLabelsBounded(t *testing.T) {
	h, reg := newRouter(t)
	do(h, http.MethodGet, "/wp-admin/setup.php")
	do(h, http.MethodGet, "/another/scanner/path")
	do(h, "BREW", "/coffee")
	do(h, http.MethodDelete, "/items/5") // known path, wrong method

	if m := find(t, reg, "ewm_http_requests_total", map[string]string{"route": "unmatched", "method": "GET", "code": "404"}); m == nil || m.GetCounter().GetValue() != 2 {
		t.Errorf("unmatched GET: %v", m)
	}
	if m := find(t, reg, "ewm_http_requests_total", map[string]string{"route": "unmatched", "method": "OTHER", "code": "404"}); m == nil {
		t.Error("an unusual method was not folded into OTHER")
	}
	if m := find(t, reg, "ewm_http_requests_total", map[string]string{"route": "unmatched", "method": "DELETE", "code": "405"}); m == nil {
		t.Error("a wrong method on a known path is not counted as 405")
	}
}

func TestDurationAndInFlight(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := metrics.NewHTTP(reg)
	var duringRequest float64
	h := httpx.Chain(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		if g := find(t, reg, "ewm_http_requests_in_flight", map[string]string{}); g != nil {
			duringRequest = g.GetGauge().GetValue()
		}
	}), m.Middleware())

	do(h, http.MethodGet, "/")
	if duringRequest != 1 {
		t.Errorf("in flight during a request = %v, want 1", duringRequest)
	}
	if g := find(t, reg, "ewm_http_requests_in_flight", map[string]string{}); g == nil || g.GetGauge().GetValue() != 0 {
		t.Errorf("in flight after the request = %v", g)
	}
	d := find(t, reg, "ewm_http_request_duration_seconds", map[string]string{"route": "unmatched", "method": "GET"})
	if d == nil || d.GetHistogram().GetSampleCount() != 1 {
		t.Errorf("duration histogram = %v", d)
	}
}
