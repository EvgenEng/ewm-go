package service

import (
	"context"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/EvgenEng/ewm-go/internal/httpx"
)

// pingTimeout bounds the database check of a readiness probe.
const pingTimeout = 2 * time.Second

// Pinger reports whether the database is reachable.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Readiness answers GET /readyz: is this instance fit to receive traffic?
// It is when the database answers and the service is not shutting down.
// Unlike /healthz it fails on purpose during shutdown, so that a load balancer
// stops sending requests before the server stops accepting them.
type Readiness struct {
	db       Pinger
	draining atomic.Bool
}

// NewReadiness returns a Readiness that checks db.
func NewReadiness(db Pinger) *Readiness {
	return &Readiness{db: db}
}

// Drain makes the probe fail from now on.
func (r *Readiness) Drain() { r.draining.Store(true) }

// ServeHTTP implements http.Handler.
func (r *Readiness) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if r.draining.Load() {
		httpx.WriteError(w, req, http.StatusServiceUnavailable, "Service is shutting down.", "not ready")
		return
	}
	ctx, cancel := context.WithTimeout(req.Context(), pingTimeout)
	defer cancel()
	if err := r.db.Ping(ctx); err != nil {
		httpx.WriteError(w, req, http.StatusServiceUnavailable, "Database is unavailable.", "not ready")
		return
	}
	httpx.WriteJSON(w, req, http.StatusOK, map[string]string{"status": "ready"})
}

// stopAfter returns a context that ends delay after ctx does. The probe starts
// failing at once, which gives a load balancer the delay to notice before the
// server stops. The CancelFunc must be called to release resources.
func (r *Readiness) stopAfter(ctx context.Context, delay time.Duration) (context.Context, context.CancelFunc) {
	stop, cancel := context.WithCancel(context.WithoutCancel(ctx))
	unregister := context.AfterFunc(ctx, func() {
		r.Drain()
		if delay <= 0 {
			cancel()
			return
		}
		time.AfterFunc(delay, cancel)
	})
	return stop, func() {
		unregister()
		cancel()
	}
}
