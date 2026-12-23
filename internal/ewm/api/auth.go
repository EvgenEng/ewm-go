package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/auth"
	"github.com/EvgenEng/ewm-go/internal/ewm/user"
	"github.com/EvgenEng/ewm-go/internal/httpx"
)

// Auth is what the handlers need from the authentication service.
type Auth interface {
	Register(ctx context.Context, name, email, password string) (user.User, error)
	Login(ctx context.Context, email, password string) (auth.Token, error)
	Verify(token string) (auth.Claims, error)
}

// Option changes how New builds the handler.
type Option func(*Handler)

// WithAuth turns authentication on: the administrator's and the private routes
// then need a token, and /auth/register and /auth/login work.
func WithAuth(a Auth) Option { return func(h *Handler) { h.auth = a } }

// access says who may call a route.
type access int

const (
	// public routes are open to everyone.
	public access = iota
	// owner routes act on behalf of the user named in the path: only that
	// user and administrators may call them.
	owner
	// admin routes are for administrators.
	admin
)

// accessOf derives the access of a route from its pattern, so a new route is
// protected by where it lives and cannot be forgotten.
func accessOf(pattern string) access {
	_, path, _ := strings.Cut(pattern, " ")
	switch {
	case strings.HasPrefix(path, "/admin/"):
		return admin
	case strings.HasPrefix(path, "/users/{userId}"):
		return owner
	default:
		return public
	}
}

// guard lets a request through to next only if its token allows it.
func (h *Handler) guard(a access, next http.HandlerFunc) http.HandlerFunc {
	if h.auth == nil || a == public {
		return next
	}
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := bearerToken(r)
		if !ok {
			httpx.Fail(h.log, w, r, apperr.New(apperr.Unauthorized, "a bearer token is required"))
			return
		}
		claims, err := h.auth.Verify(token)
		if err != nil {
			httpx.Fail(h.log, w, r, err)
			return
		}
		switch {
		case claims.Role == auth.RoleAdmin:
		case a == admin:
			httpx.Fail(h.log, w, r, apperr.New(apperr.Forbidden, "administrator rights are required"))
			return
		case r.PathValue("userId") != strconv.FormatInt(claims.UserID, 10):
			httpx.Fail(h.log, w, r, apperr.New(apperr.Forbidden, "this is not your resource"))
			return
		}
		next(w, r)
	}
}

// bearerToken reads the token of "Authorization: Bearer <token>".
func bearerToken(r *http.Request) (string, bool) {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	token = strings.TrimSpace(token)
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
		return "", false
	}
	return token, true
}

type registerRequest struct {
	Name     string `json:"name"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type tokenResponse struct {
	Token     string       `json:"token"`
	TokenType string       `json:"tokenType"`
	ExpiresAt string       `json:"expiresAt"`
	Role      auth.Role    `json:"role"`
	User      userResponse `json:"user"`
}

var errAuthDisabled = apperr.New(apperr.NotFound, "authentication is not enabled")

func (h *Handler) register(w http.ResponseWriter, r *http.Request) {
	if h.auth == nil {
		httpx.Fail(h.log, w, r, errAuthDisabled)
		return
	}
	var req registerRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	u, err := h.auth.Register(r.Context(), req.Name, req.Email, req.Password)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusCreated, toUserResponse(u))
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	if h.auth == nil {
		httpx.Fail(h.log, w, r, errAuthDisabled)
		return
	}
	var req loginRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	t, err := h.auth.Login(r.Context(), req.Email, req.Password)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, tokenResponse{
		Token: t.Value, TokenType: "Bearer", ExpiresAt: httpx.FormatTime(t.Expires),
		Role: t.Role, User: toUserResponse(t.User),
	})
}
