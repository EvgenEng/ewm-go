// Package api exposes the main service over HTTP.
package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/EvgenEng/ewm-go/internal/ewm/category"
	"github.com/EvgenEng/ewm-go/internal/ewm/comment"
	"github.com/EvgenEng/ewm-go/internal/ewm/compilation"
	"github.com/EvgenEng/ewm-go/internal/ewm/event"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
	"github.com/EvgenEng/ewm-go/internal/ewm/request"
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

// Events is what the handlers need from the event service.
type Events interface {
	Create(ctx context.Context, userID int64, in event.NewInput) (event.Event, error)
	ListByUser(ctx context.Context, userID int64, page paging.Page) ([]event.Event, error)
	GetByUser(ctx context.Context, userID, eventID int64) (event.Event, error)
	UpdateByUser(ctx context.Context, userID, eventID int64, p event.Patch, a event.UserAction) (event.Event, error)
	Search(ctx context.Context, f event.AdminFilter, page paging.Page) ([]event.Event, error)
	UpdateByAdmin(ctx context.Context, eventID int64, p event.Patch, a event.AdminAction) (event.Event, error)
	SearchPublic(ctx context.Context, f event.PublicFilter, sort event.Sort, page paging.Page, v event.Visit) ([]event.Event, error)
	GetPublic(ctx context.Context, id int64, v event.Visit) (event.Event, error)
}

// Requests is what the handlers need from the request service.
type Requests interface {
	Create(ctx context.Context, userID, eventID int64) (request.Request, error)
	ListByUser(ctx context.Context, userID int64) ([]request.Request, error)
	ListByEvent(ctx context.Context, userID, eventID int64) ([]request.Request, error)
	Cancel(ctx context.Context, userID, requestID int64) (request.Request, error)
	Moderate(ctx context.Context, userID, eventID int64, ids []int64, decision request.Status) (request.Result, error)
}

// Compilations is what the handlers need from the compilation service.
type Compilations interface {
	Create(ctx context.Context, in compilation.NewInput) (compilation.Compilation, error)
	Update(ctx context.Context, id int64, p compilation.Patch) (compilation.Compilation, error)
	Delete(ctx context.Context, id int64) error
	Get(ctx context.Context, id int64) (compilation.Compilation, error)
	List(ctx context.Context, pinned *bool, page paging.Page) ([]compilation.Compilation, error)
}

// Comments is what the handlers need from the comment service.
type Comments interface {
	Create(ctx context.Context, userID, eventID int64, message string) (comment.Comment, error)
	Edit(ctx context.Context, userID, id int64, message string) (comment.Comment, error)
	DeleteOwn(ctx context.Context, userID, id int64) error
	Delete(ctx context.Context, id int64) error
	ListByEvent(ctx context.Context, eventID int64, f comment.Filter, page paging.Page) ([]comment.Comment, error)
	ListByUser(ctx context.Context, userID int64, f comment.Filter, page paging.Page) ([]comment.Comment, error)
	Search(ctx context.Context, f comment.Filter, page paging.Page) ([]comment.Comment, error)
}

// Pinger reports whether a dependency is reachable.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Handler routes the HTTP API of the main service.
type Handler struct {
	users        Users
	categories   Categories
	events       Events
	requests     Requests
	compilations Compilations
	comments     Comments
	db           Pinger
	log          *slog.Logger
}

// New returns the http.Handler of the service. db backs the health check.
func New(users Users, categories Categories, events Events, requests Requests, compilations Compilations, comments Comments, db Pinger, log *slog.Logger) http.Handler {
	h := &Handler{
		users: users, categories: categories, events: events, requests: requests, compilations: compilations, comments: comments,
		db: db, log: log,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /admin/users", h.createUser)
	mux.HandleFunc("GET /admin/users", h.listUsers)
	mux.HandleFunc("DELETE /admin/users/{userId}", h.deleteUser)

	mux.HandleFunc("POST /admin/categories", h.createCategory)
	mux.HandleFunc("PATCH /admin/categories/{catId}", h.renameCategory)
	mux.HandleFunc("DELETE /admin/categories/{catId}", h.deleteCategory)
	mux.HandleFunc("GET /categories", h.listCategories)
	mux.HandleFunc("GET /categories/{catId}", h.getCategory)

	mux.HandleFunc("POST /users/{userId}/events", h.createEvent)
	mux.HandleFunc("GET /users/{userId}/events", h.listUserEvents)
	mux.HandleFunc("GET /users/{userId}/events/{eventId}", h.getUserEvent)
	mux.HandleFunc("PATCH /users/{userId}/events/{eventId}", h.updateUserEvent)

	mux.HandleFunc("GET /users/{userId}/events/{eventId}/requests", h.listEventRequests)
	mux.HandleFunc("PATCH /users/{userId}/events/{eventId}/requests", h.moderateRequests)
	mux.HandleFunc("POST /users/{userId}/requests", h.createRequest)
	mux.HandleFunc("GET /users/{userId}/requests", h.listUserRequests)
	mux.HandleFunc("PATCH /users/{userId}/requests/{requestId}/cancel", h.cancelRequest)

	mux.HandleFunc("GET /admin/events", h.searchEvents)
	mux.HandleFunc("PATCH /admin/events/{eventId}", h.updateAdminEvent)

	mux.HandleFunc("GET /events", h.searchPublicEvents)
	mux.HandleFunc("GET /events/{id}", h.getPublicEvent)

	mux.HandleFunc("POST /admin/compilations", h.createCompilation)
	mux.HandleFunc("PATCH /admin/compilations/{compId}", h.updateCompilation)
	mux.HandleFunc("DELETE /admin/compilations/{compId}", h.deleteCompilation)
	mux.HandleFunc("GET /compilations", h.listCompilations)
	mux.HandleFunc("GET /compilations/{compId}", h.getCompilation)

	mux.HandleFunc("POST /users/{userId}/events/{eventId}/comments", h.createComment)
	mux.HandleFunc("GET /users/{userId}/comments", h.listUserComments)
	mux.HandleFunc("PATCH /users/{userId}/comments/{commentId}", h.editComment)
	mux.HandleFunc("DELETE /users/{userId}/comments/{commentId}", h.deleteOwnComment)
	mux.HandleFunc("GET /events/{id}/comments", h.listEventComments)
	mux.HandleFunc("GET /admin/comments", h.searchComments)
	mux.HandleFunc("DELETE /admin/comments/{commentId}", h.deleteComment)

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
