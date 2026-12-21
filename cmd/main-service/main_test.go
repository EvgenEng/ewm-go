package main

import (
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestSyncInterval(t *testing.T) {
	for in, want := range map[string]time.Duration{"": time.Minute, "30s": 30 * time.Second, "5m": 5 * time.Minute, "1s": time.Second} {
		got, err := syncInterval(env(map[string]string{"VIEWS_SYNC_INTERVAL": in}))
		if err != nil || got != want {
			t.Errorf("%q: %v, %v, want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"soon", "10", "0s", "-5m", "500ms"} {
		_, err := syncInterval(env(map[string]string{"VIEWS_SYNC_INTERVAL": in}))
		if err == nil || !strings.Contains(err.Error(), "VIEWS_SYNC_INTERVAL") {
			t.Errorf("%q: err = %v, want a complaint about the setting", in, err)
		}
	}
}

func TestNewStats(t *testing.T) {
	if s, err := newStats(env(nil)); s != nil || err != nil {
		t.Errorf("unset: %v, %v", s, err)
	}
	if s, err := newStats(env(map[string]string{"STATS_SERVICE_URL": "http://stats:9090"})); s == nil || err != nil {
		t.Errorf("valid: %v, %v", s, err)
	}
	_, err := newStats(env(map[string]string{"STATS_SERVICE_URL": "stats:9090"}))
	if err == nil || !strings.Contains(err.Error(), "STATS_SERVICE_URL") {
		t.Errorf("invalid: err = %v", err)
	}
}

func TestWorkersOnlyWithStats(t *testing.T) {
	spec := newSpec(env(nil))
	workers, err := spec.Workers(nil, nil, prometheus.NewRegistry())
	if err != nil || len(workers) != 0 {
		t.Errorf("without stats: %d workers, %v", len(workers), err)
	}
	spec = newSpec(env(map[string]string{"STATS_SERVICE_URL": "http://stats:9090"}))
	workers, err = spec.Workers(nil, nil, prometheus.NewRegistry())
	if err != nil || len(workers) != 1 {
		t.Errorf("with stats: %d workers, %v", len(workers), err)
	}
	// The job reports its metrics to the registry it was given.
	reg := prometheus.NewRegistry()
	if _, err := spec.Workers(nil, nil, reg); err != nil {
		t.Fatal(err)
	}
	families, err := reg.Gather()
	if err != nil || len(families) == 0 {
		t.Errorf("no metrics registered: %v, %v", families, err)
	}
	spec = newSpec(env(map[string]string{"STATS_SERVICE_URL": "http://stats:9090", "VIEWS_SYNC_INTERVAL": "never"}))
	if _, err = spec.Workers(nil, nil, prometheus.NewRegistry()); err == nil {
		t.Error("a bad interval was accepted")
	}
}
