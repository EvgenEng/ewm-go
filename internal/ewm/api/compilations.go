package api

import (
	"net/http"

	"github.com/EvgenEng/ewm-go/internal/ewm/compilation"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
	"github.com/EvgenEng/ewm-go/internal/httpx"
)

type newCompilationRequest struct {
	Title  string  `json:"title"`
	Pinned bool    `json:"pinned"`
	Events []int64 `json:"events"`
}

type updateCompilationRequest struct {
	Title  *string  `json:"title"`
	Pinned *bool    `json:"pinned"`
	Events *[]int64 `json:"events"`
}

type compilationJSON struct {
	ID     int64        `json:"id"`
	Title  string       `json:"title"`
	Pinned bool         `json:"pinned"`
	Events []eventShort `json:"events"`
}

func toCompilationJSON(c compilation.Compilation) compilationJSON {
	events := make([]eventShort, len(c.Events))
	for i, e := range c.Events {
		events[i] = toEventShort(e)
	}
	return compilationJSON{ID: c.ID, Title: c.Title, Pinned: c.Pinned, Events: events}
}

func (h *Handler) createCompilation(w http.ResponseWriter, r *http.Request) {
	var req newCompilationRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	c, err := h.compilations.Create(r.Context(), compilation.NewInput{
		Title: req.Title, Pinned: req.Pinned, EventIDs: req.Events,
	})
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusCreated, toCompilationJSON(c))
}

func (h *Handler) updateCompilation(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "compId")
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	var req updateCompilationRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	c, err := h.compilations.Update(r.Context(), id, compilation.Patch{
		Title: req.Title, Pinned: req.Pinned, EventIDs: req.Events,
	})
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, toCompilationJSON(c))
}

func (h *Handler) deleteCompilation(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "compId")
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	if err := h.compilations.Delete(r.Context(), id); err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) getCompilation(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "compId")
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	c, err := h.compilations.Get(r.Context(), id)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, toCompilationJSON(c))
}

func (h *Handler) listCompilations(w http.ResponseWriter, r *http.Request) {
	pinned, err := queryBool(r, "pinned")
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	page, err := queryPage(r, paging.ByID)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	list, err := h.compilations.List(r.Context(), pinned, page)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	out := make([]compilationJSON, len(list))
	for i, c := range list {
		out[i] = toCompilationJSON(c)
	}
	setNextCursor(w, page, list, func(c compilation.Compilation) paging.Cursor { return idCursor(c.ID) })
	httpx.WriteJSON(w, r, http.StatusOK, out)
}
