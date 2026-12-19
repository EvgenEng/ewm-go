// Package api exposes the statistics service over HTTP.
package api

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/EvgenEng/ewm-go/internal/httpx"
	"github.com/EvgenEng/ewm-go/internal/stats"
)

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
	mux.HandleFunc("POST /hit", h.hit)
	mux.HandleFunc("GET /stats", h.stats)
	mux.HandleFunc("GET /healthz", h.health)

	return httpx.Chain(mux, httpx.Recover(log), httpx.AccessLog(log))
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
		badRequest(w, r, err.Error())
		return
	}
	at, err := parseTime("timestamp", req.Timestamp)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	hit, err := stats.NewHit(req.App, req.URI, req.IP, at)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	saved, err := h.svc.Record(r.Context(), hit)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusCreated, hitResponse{
		ID:        saved.ID,
		App:       saved.App,
		URI:       saved.URI,
		IP:        saved.IP.String(),
		Timestamp: saved.At.Format(httpx.TimeLayout),
	})
}

func (h *Handler) stats(w http.ResponseWriter, r *http.Request) {
	q, err := parseQuery(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	res, err := h.svc.Stats(r.Context(), q)
	if err != nil {
		h.fail(w, r, err)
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

	start, err := parseTime("start", values.Get("start"))
	if err != nil {
		return stats.Query{}, err
	}
	end, err := parseTime("end", values.Get("end"))
	if err != nil {
		return stats.Query{}, err
	}

	var unique bool
	if raw := values.Get("unique"); raw != "" {
		if unique, err = strconv.ParseBool(raw); err != nil {
			return stats.Query{}, &stats.ValidationError{Field: "unique", Reason: "must be true or false"}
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

func parseTime(field, raw string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, &stats.ValidationError{Field: field, Reason: "is required"}
	}
	t, err := time.ParseInLocation(httpx.TimeLayout, raw, time.UTC)
	if err != nil {
		return time.Time{}, &stats.ValidationError{Field: field, Reason: `must have the format "yyyy-MM-dd HH:mm:ss"`}
	}
	return t, nil
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	if stats.IsValidation(err) {
		badRequest(w, r, err.Error())
		return
	}
	h.log.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	httpx.WriteError(w, r, http.StatusInternalServerError, "Unexpected error.", "internal server error")
}

func badRequest(w http.ResponseWriter, r *http.Request, message string) {
	httpx.WriteError(w, r, http.StatusBadRequest, "Incorrectly made request.", message)
}
