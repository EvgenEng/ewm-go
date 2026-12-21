package metrics_test

import (
	"context"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/EvgenEng/ewm-go/internal/metrics"
	"github.com/EvgenEng/ewm-go/internal/pgdb/pgtest"
	"github.com/EvgenEng/ewm-go/internal/stats/postgres"
)

func TestPoolCollector(t *testing.T) {
	pool := pgtest.New(t, postgres.Migrate)
	reg := prometheus.NewRegistry()
	reg.MustRegister(metrics.NewPoolCollector(pool))
	ctx := context.Background()

	value := func(name string, labels map[string]string) float64 {
		t.Helper()
		m := find(t, reg, name, labels)
		if m == nil {
			t.Fatalf("no metric %s %v", name, labels)
		}
		if m.GetGauge() != nil {
			return m.GetGauge().GetValue()
		}
		return m.GetCounter().GetValue()
	}

	before := value("ewm_db_pool_acquires_total", nil)
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := value("ewm_db_pool_connections", map[string]string{"state": "acquired"}); got != 1 {
		t.Errorf("acquired while holding one = %v", got)
	}
	if got := value("ewm_db_pool_acquires_total", nil); got != before+1 {
		t.Errorf("acquires = %v, want %v", got, before+1)
	}
	conn.Release()
	if got := value("ewm_db_pool_connections", map[string]string{"state": "acquired"}); got != 0 {
		t.Errorf("acquired after release = %v", got)
	}
	if got := value("ewm_db_pool_max_connections", nil); got < 1 {
		t.Errorf("max connections = %v", got)
	}
	for _, name := range []string{"ewm_db_pool_acquires_waited_total", "ewm_db_pool_acquire_wait_seconds_total", "ewm_db_pool_acquires_canceled_total"} {
		if got := value(name, nil); got < 0 {
			t.Errorf("%s = %v", name, got)
		}
	}
	if find(t, reg, "ewm_db_pool_connections", map[string]string{"state": "idle"}) == nil ||
		find(t, reg, "ewm_db_pool_connections", map[string]string{"state": "constructing"}) == nil {
		t.Error("idle or constructing connections are missing")
	}
}
