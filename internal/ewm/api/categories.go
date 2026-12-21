package api

import (
	"net/http"

	"github.com/EvgenEng/ewm-go/internal/ewm/category"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
	"github.com/EvgenEng/ewm-go/internal/httpx"
)

// categoryRequest serves both NewCategoryDto and CategoryDto of the
// specification. The read-only id that CategoryDto carries is accepted and
// ignored: the category is identified by the URL.
type categoryRequest struct {
	ID   *int64 `json:"id"`
	Name string `json:"name"`
}

type categoryResponse struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func toCategoryResponse(c category.Category) categoryResponse {
	return categoryResponse{ID: c.ID, Name: c.Name}
}

func (h *Handler) createCategory(w http.ResponseWriter, r *http.Request) {
	var req categoryRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	c, err := h.categories.Create(r.Context(), req.Name)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusCreated, toCategoryResponse(c))
}

func (h *Handler) renameCategory(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "catId")
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	var req categoryRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	c, err := h.categories.Rename(r.Context(), id, req.Name)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, toCategoryResponse(c))
}

func (h *Handler) deleteCategory(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "catId")
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	if err := h.categories.Delete(r.Context(), id); err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) getCategory(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "catId")
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	c, err := h.categories.Get(r.Context(), id)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, toCategoryResponse(c))
}

func (h *Handler) listCategories(w http.ResponseWriter, r *http.Request) {
	page, err := queryPage(r, paging.ByID)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	cats, err := h.categories.List(r.Context(), page)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	out := make([]categoryResponse, len(cats))
	for i, c := range cats {
		out[i] = toCategoryResponse(c)
	}
	setNextCursor(w, page, cats, func(c category.Category) paging.Cursor { return idCursor(c.ID) })
	httpx.WriteJSON(w, r, http.StatusOK, out)
}
