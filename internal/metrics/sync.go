package metrics

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// ViewSync measures the background job that copies views from stats-service.
// The timestamp of the last success is what an alert should watch: it stops
// moving when stats-service is down or the job is stuck.
type ViewSync struct {
	runs     *prometheus.CounterVec
	duration prometheus.Histogram
	changed  prometheus.Counter
	lastOK   prometheus.Gauge
	now      func() time.Time
}

// NewViewSync creates the metrics of the views sync and registers them with reg.
func NewViewSync(reg prometheus.Registerer) *ViewSync {
	m := &ViewSync{
		runs: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "ewm_views_sync_runs_total",
			Help: "Finished syncs of event views from stats-service, by result.",
		}, []string{"result"}),
		duration: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "ewm_views_sync_duration_seconds",
			Help:    "How long a sync of all published events takes.",
			Buckets: []float64{0.01, 0.05, 0.1, 0.5, 1, 5, 15, 60},
		}),
		changed: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "ewm_views_sync_changed_events_total",
			Help: "Events whose number of views a sync has changed.",
		}),
		lastOK: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "ewm_views_sync_last_success_timestamp_seconds",
			Help: "Unix time of the last successful sync; 0 until there has been one.",
		}),
		now: time.Now,
	}
	// Both results exist from the start, so that rate() has a series to compare to.
	m.runs.WithLabelValues("ok")
	m.runs.WithLabelValues("error")
	reg.MustRegister(m.runs, m.duration, m.changed, m.lastOK)
	return m
}

// Synced implements event.SyncObserver.
func (m *ViewSync) Synced(took time.Duration, changed int64, err error) {
	m.duration.Observe(took.Seconds())
	m.changed.Add(float64(changed))
	if err != nil {
		m.runs.WithLabelValues("error").Inc()
		return
	}
	m.runs.WithLabelValues("ok").Inc()
	m.lastOK.Set(float64(m.now().Unix()))
}
