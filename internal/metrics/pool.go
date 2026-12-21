package metrics

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
)

// PoolCollector reports the state of a connection pool at the moment of each
// scrape. The numbers are read from the pool, so nothing is counted twice.
type PoolCollector struct {
	pool *pgxpool.Pool

	connections *prometheus.Desc
	maxConns    *prometheus.Desc
	acquires    *prometheus.Desc
	waited      *prometheus.Desc
	waitSeconds *prometheus.Desc
	canceled    *prometheus.Desc
}

// NewPoolCollector returns a collector for pool.
func NewPoolCollector(pool *pgxpool.Pool) *PoolCollector {
	return &PoolCollector{
		pool: pool,
		connections: prometheus.NewDesc("ewm_db_pool_connections",
			"Connections of the pool by state: acquired (in use), idle, constructing.", []string{"state"}, nil),
		maxConns: prometheus.NewDesc("ewm_db_pool_max_connections",
			"Largest number of connections the pool may hold.", nil, nil),
		acquires: prometheus.NewDesc("ewm_db_pool_acquires_total",
			"Connections taken from the pool.", nil, nil),
		waited: prometheus.NewDesc("ewm_db_pool_acquires_waited_total",
			"Acquisitions that found no idle connection and had to wait for one.", nil, nil),
		waitSeconds: prometheus.NewDesc("ewm_db_pool_acquire_wait_seconds_total",
			"Time spent waiting for a connection, summed over all acquisitions.", nil, nil),
		canceled: prometheus.NewDesc("ewm_db_pool_acquires_canceled_total",
			"Acquisitions given up because the request was canceled while waiting.", nil, nil),
	}
}

// Describe implements prometheus.Collector.
func (c *PoolCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.connections
	ch <- c.maxConns
	ch <- c.acquires
	ch <- c.waited
	ch <- c.waitSeconds
	ch <- c.canceled
}

// Collect implements prometheus.Collector.
func (c *PoolCollector) Collect(ch chan<- prometheus.Metric) {
	s := c.pool.Stat()
	gauge := func(d *prometheus.Desc, v float64, labels ...string) {
		ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, v, labels...)
	}
	counter := func(d *prometheus.Desc, v float64) {
		ch <- prometheus.MustNewConstMetric(d, prometheus.CounterValue, v)
	}
	gauge(c.connections, float64(s.AcquiredConns()), "acquired")
	gauge(c.connections, float64(s.IdleConns()), "idle")
	gauge(c.connections, float64(s.ConstructingConns()), "constructing")
	gauge(c.maxConns, float64(s.MaxConns()))
	counter(c.acquires, float64(s.AcquireCount()))
	counter(c.waited, float64(s.EmptyAcquireCount()))
	counter(c.waitSeconds, s.AcquireDuration().Seconds())
	counter(c.canceled, float64(s.CanceledAcquireCount()))
}
