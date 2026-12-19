// Package api exposes the main service over HTTP.
package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/EvgenEng/ewm-go/internal/ewm/category"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
	"github.com/EvgenEng/ewm-go/internal/ewm/user"
	"github.com/EvgenEng/ewm-go/internal/httpx"
)

// Users is what the handlers need from the user registry.
type Users interface {
	Create(ctx context.Context, name, email string) (user.User, error)
	List(ctx context.Context, ids []int64, page paging.Page) ([]user.User, error)
	Delete(ctx context.Context, id int64) error
}

// Categories is what the handlers need from the category catalog.
type Categories interface {
	Create(ctx context.Context, name string) (category.Category, error)
	Rename(ctx context.Context, id int64, name string) (category.Category, error)
	Delete(ctx context.Context, id int64) error
	Get(ctx context.Context, id int64) (category.Category, error)
	List(ctx context.Context, page paging.Page) ([]category.Category, error)
}

// Pinger reports whether a dependency is reachable.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Handler routes the HTTP API of the main service.
type Handler struct {
	users      Users
	categories Categories
	db         Pinger
	log        *slog.Logger
}

// New returns the http.Handler of the service. db backs the health check.
func New(users Users, categories Categories, db Pinger, log *slog.Logger) http.Handler {
	h := &Handler{users: users, categories: categories, db: db, log: log}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /admin/users", h.createUser)
	mux.HandleFunc("GET /admin/users", h.listUsers)
	mux.HandleFunc("DELETE /admin/users/{userId}", h.deleteUser)

	mux.HandleFunc("POST /admin/categories", h.createCategory)
	mux.HandleFunc("PATCH /admin/categories/{catId}", h.renameCategory)
	mux.HandleFunc("DELETE /admin/categories/{catId}", h.deleteCategory)
	mux.HandleFunc("GET /categories", h.listCategories)
	mux.HandleFunc("GET /categories/{catId}", h.getCategory)

	mux.HandleFunc("GET /healthz", h.health)

	return httpx.Chain(mux, httpx.Recover(log), httpx.AccessLog(log))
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
