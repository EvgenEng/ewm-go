// Package api exposes the statistics service over HTTP.
package api

import (
	"context"
	_ "embed"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/httpx"
	"github.com/EvgenEng/ewm-go/internal/stats"
)

// openAPI is the OpenAPI document of the service, served at /openapi.yaml.
//
//go:embed openapi.yaml
var openAPI []byte

// OpenAPI returns the OpenAPI document of the statistics service.
func OpenAPI() []byte { return openAPI }

// Service is what the handlers need from the domain.
type Service interface {
	Record(ctx context.Context, h stats.Hit) (stats.Hit, error)
	Stats(ctx context.Context, q stats.Query) ([]stats.ViewStats, error)
}

// Pinger reports whether a dependency is reachable.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Handler routes the HTTP API of the statistics service.
type Handler struct {
	svc Service
	db  Pinger
	log *slog.Logger
}

// New returns the http.Handler of the service. db backs the health check.
func New(svc Service, db Pinger, log *slog.Logger) http.Handler {
	h := &Handler{svc: svc, db: db, log: log}

	mux := http.NewServeMux()
	for _, r := range h.routes() {
		mux.HandleFunc(r.pattern, r.handler)
	}

	return httpx.Chain(mux, httpx.Recover(log), httpx.AccessLog(log))
}

// route is a pattern of the standard router, "METHOD /path", and its handler.
type route struct {
	pattern string
	handler http.HandlerFunc
}

func (h *Handler) routes() []route {
	return []route{
		{"POST /hit", h.hit},
		{"GET /stats", h.stats},
		{"GET /healthz", h.health},
		{"GET /openapi.yaml", httpx.Spec(openAPI)},
	}
}

// Patterns returns the route patterns of the statistics service, such as
// "GET /stats". The OpenAPI document is checked against this list.
func Patterns() []string {
	routes := (&Handler{}).routes()
	patterns := make([]string, len(routes))
	for i, r := range routes {
		patterns[i] = r.pattern
	}
	return patterns
}

type hitRequest struct {
	App       string `json:"app"`
	URI       string `json:"uri"`
	IP        string `json:"ip"`
	Timestamp string `json:"timestamp"`
}

type hitResponse struct {
	ID        int64  `json:"id"`
	App       string `json:"app"`
	URI       string `json:"uri"`
	IP        string `json:"ip"`
	Timestamp string `json:"timestamp"`
}

type viewStats struct {
	App  string `json:"app"`
	URI  string `json:"uri"`
	Hits int64  `json:"hits"`
}

func (h *Handler) hit(w http.ResponseWriter, r *http.Request) {
	var req hitRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	at, err := httpx.ParseTime("timestamp", req.Timestamp)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	hit, err := stats.NewHit(req.App, req.URI, req.IP, at)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	saved, err := h.svc.Record(r.Context(), hit)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusCreated, hitResponse{
		ID:        saved.ID,
		App:       saved.App,
		URI:       saved.URI,
		IP:        saved.IP.String(),
		Timestamp: httpx.FormatTime(saved.At),
	})
}

func (h *Handler) stats(w http.ResponseWriter, r *http.Request) {
	q, err := parseQuery(r)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	res, err := h.svc.Stats(r.Context(), q)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	out := make([]viewStats, len(res))
	for i, v := range res {
		out[i] = viewStats{App: v.App, URI: v.URI, Hits: v.Hits}
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := h.db.Ping(ctx); err != nil {
		h.log.WarnContext(r.Context(), "health check failed", "err", err)
		httpx.WriteError(w, r, http.StatusServiceUnavailable, "Database is unavailable.", "not ready")
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]string{"status": "ok"})
}

func parseQuery(r *http.Request) (stats.Query, error) {
	values := r.URL.Query()

	start, err := httpx.ParseTime("start", values.Get("start"))
	if err != nil {
		return stats.Query{}, err
	}
	end, err := httpx.ParseTime("end", values.Get("end"))
	if err != nil {
		return stats.Query{}, err
	}

	var unique bool
	if raw := values.Get("unique"); raw != "" {
		if unique, err = strconv.ParseBool(raw); err != nil {
			return stats.Query{}, apperr.New(apperr.Invalid, "unique: must be true or false")
		}
	}
	return stats.Query{Start: start, End: end, URIs: splitURIs(values["uris"]), Unique: unique}, nil
}

// splitURIs accepts both repeated parameters (uris=a&uris=b) and a
// comma-separated list (uris=a,b), which is how the original service read them.
func splitURIs(values []string) []string {
	var uris []string
	for _, v := range values {
		for part := range strings.SplitSeq(v, ",") {
			if part = strings.TrimSpace(part); part != "" {
				uris = append(uris, part)
			}
		}
	}
	return uris
}
