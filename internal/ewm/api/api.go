// Package api exposes the main service over HTTP.
package api

import (
	"context"
	_ "embed"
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

// openAPI is the OpenAPI document of the service, served at /openapi.yaml.
//
//go:embed openapi.yaml
var openAPI []byte

// OpenAPI returns the OpenAPI document of the main service.
func OpenAPI() []byte { return openAPI }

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
	auth         Auth // nil while authentication is off
}

// New returns the http.Handler of the service. db backs the health check.
func New(users Users, categories Categories, events Events, requests Requests, compilations Compilations, comments Comments, db Pinger, log *slog.Logger, opts ...Option) http.Handler {
	h := &Handler{
		users: users, categories: categories, events: events, requests: requests, compilations: compilations, comments: comments,
		db: db, log: log,
	}
	for _, opt := range opts {
		opt(h)
	}

	mux := http.NewServeMux()
	for _, r := range h.routes() {
		mux.HandleFunc(r.pattern, h.guard(accessOf(r.pattern), r.handler))
	}

	return httpx.Chain(mux, httpx.Recover(log), httpx.AccessLog(log))
}

// route is a pattern of the standard router, "METHOD /path/{param}", and its handler.
type route struct {
	pattern string
	handler http.HandlerFunc
}

// routes lists every endpoint of the service.
func (h *Handler) routes() []route {
	return []route{
		{"POST /auth/register", h.register},
		{"POST /auth/login", h.login},
		{"POST /admin/users", h.createUser},
		{"GET /admin/users", h.listUsers},
		{"DELETE /admin/users/{userId}", h.deleteUser},

		{"POST /admin/categories", h.createCategory},
		{"PATCH /admin/categories/{catId}", h.renameCategory},
		{"DELETE /admin/categories/{catId}", h.deleteCategory},
		{"GET /categories", h.listCategories},
		{"GET /categories/{catId}", h.getCategory},

		{"POST /users/{userId}/events", h.createEvent},
		{"GET /users/{userId}/events", h.listUserEvents},
		{"GET /users/{userId}/events/{eventId}", h.getUserEvent},
		{"PATCH /users/{userId}/events/{eventId}", h.updateUserEvent},

		{"GET /users/{userId}/events/{eventId}/requests", h.listEventRequests},
		{"PATCH /users/{userId}/events/{eventId}/requests", h.moderateRequests},
		{"POST /users/{userId}/requests", h.createRequest},
		{"GET /users/{userId}/requests", h.listUserRequests},
		{"PATCH /users/{userId}/requests/{requestId}/cancel", h.cancelRequest},

		{"GET /admin/events", h.searchEvents},
		{"PATCH /admin/events/{eventId}", h.updateAdminEvent},

		{"GET /events", h.searchPublicEvents},
		{"GET /events/{id}", h.getPublicEvent},

		{"POST /admin/compilations", h.createCompilation},
		{"PATCH /admin/compilations/{compId}", h.updateCompilation},
		{"DELETE /admin/compilations/{compId}", h.deleteCompilation},
		{"GET /compilations", h.listCompilations},
		{"GET /compilations/{compId}", h.getCompilation},

		{"POST /users/{userId}/events/{eventId}/comments", h.createComment},
		{"GET /users/{userId}/comments", h.listUserComments},
		{"PATCH /users/{userId}/comments/{commentId}", h.editComment},
		{"DELETE /users/{userId}/comments/{commentId}", h.deleteOwnComment},
		{"GET /events/{id}/comments", h.listEventComments},
		{"GET /admin/comments", h.searchComments},
		{"DELETE /admin/comments/{commentId}", h.deleteComment},

		{"GET /healthz", h.health},
		{"GET /openapi.yaml", httpx.Spec(openAPI)},
	}
}

// Patterns returns the route patterns of the main service, such as
// "GET /events/{id}". The OpenAPI document is checked against this list.
func Patterns() []string {
	routes := (&Handler{}).routes()
	patterns := make([]string, len(routes))
	for i, r := range routes {
		patterns[i] = r.pattern
	}
	return patterns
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
