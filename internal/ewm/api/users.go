package api

import (
	"net/http"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
	"github.com/EvgenEng/ewm-go/internal/ewm/user"
	"github.com/EvgenEng/ewm-go/internal/httpx"
)

type newUserRequest struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	// Password is optional: a user that has none cannot log in.
	Password string `json:"password"`
}

type userResponse struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

func toUserResponse(u user.User) userResponse {
	return userResponse{ID: u.ID, Name: u.Name, Email: u.Email}
}

func (h *Handler) createUser(w http.ResponseWriter, r *http.Request) {
	var req newUserRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	var (
		u   user.User
		err error
	)
	switch {
	case req.Password == "":
		u, err = h.users.Create(r.Context(), req.Name, req.Email)
	case h.auth == nil:
		err = apperr.New(apperr.Invalid, "password: authentication is not enabled")
	default:
		u, err = h.auth.Register(r.Context(), req.Name, req.Email, req.Password)
	}
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusCreated, toUserResponse(u))
}

func (h *Handler) listUsers(w http.ResponseWriter, r *http.Request) {
	ids, err := queryIDs(r, "ids")
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	page, err := queryPage(r, paging.ByID)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	users, err := h.users.List(r.Context(), ids, page)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	out := make([]userResponse, len(users))
	for i, u := range users {
		out[i] = toUserResponse(u)
	}
	setNextCursor(w, page, users, func(u user.User) paging.Cursor { return idCursor(u.ID) })
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) deleteUser(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "userId")
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	if err := h.users.Delete(r.Context(), id); err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
