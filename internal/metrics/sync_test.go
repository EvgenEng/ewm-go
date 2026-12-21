package metrics_test

import (
	"errors"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/EvgenEng/ewm-go/internal/metrics"
)

func TestViewSyncMetrics(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := metrics.NewViewSync(reg)

	value := func(name string, labels map[string]string) float64 {
		t.Helper()
		got := find(t, reg, name, labels)
		if got == nil {
			t.Fatalf("no metric %s %v", name, labels)
		}
		if got.GetGauge() != nil {
			return got.GetGauge().GetValue()
		}
		return got.GetCounter().GetValue()
	}

	// Before the first sync every series is there, at zero.
	if value("ewm_views_sync_runs_total", map[string]string{"result": "ok"}) != 0 ||
		value("ewm_views_sync_runs_total", map[string]string{"result": "error"}) != 0 ||
		value("ewm_views_sync_last_success_timestamp_seconds", nil) != 0 {
		t.Error("series do not start at zero")
	}

	m.Synced(200*time.Millisecond, 3, nil)
	m.Synced(time.Second, 0, errors.New("stats down"))
	m.Synced(50*time.Millisecond, 2, nil)

	if got := value("ewm_views_sync_runs_total", map[string]string{"result": "ok"}); got != 2 {
		t.Errorf("ok runs = %v", got)
	}
	if got := value("ewm_views_sync_runs_total", map[string]string{"result": "error"}); got != 1 {
		t.Errorf("failed runs = %v", got)
	}
	if got := value("ewm_views_sync_changed_events_total", nil); got != 5 {
		t.Errorf("changed = %v", got)
	}
	last := value("ewm_views_sync_last_success_timestamp_seconds", nil)
	if now := float64(time.Now().Unix()); last < now-5 || last > now+5 {
		t.Errorf("last success = %v, now = %v", last, now)
	}
	if h := find(t, reg, "ewm_views_sync_duration_seconds", map[string]string{}); h == nil || h.GetHistogram().GetSampleCount() != 3 {
		t.Errorf("duration histogram = %v", h)
	}
}
