package api

import (
	"net/http"

	"github.com/EvgenEng/ewm-go/internal/ewm/comment"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
	"github.com/EvgenEng/ewm-go/internal/httpx"
)

type commentRequest struct {
	Message string `json:"message"`
}

type commentJSON struct {
	ID      int64     `json:"id"`
	Event   int64     `json:"event"`
	Author  userShort `json:"author"`
	Message string    `json:"message"`
	Created string    `json:"created"`
}

func toCommentJSON(c comment.Comment) commentJSON {
	return commentJSON{
		ID: c.ID, Event: c.Event, Author: userShort{ID: c.Author.ID, Name: c.Author.Name},
		Message: c.Message, Created: httpx.FormatTime(c.Created),
	}
}

func writeComments(w http.ResponseWriter, r *http.Request, page paging.Page, comments []comment.Comment) {
	out := make([]commentJSON, len(comments))
	for i, c := range comments {
		out[i] = toCommentJSON(c)
	}
	setNextCursor(w, page, comments, func(c comment.Comment) paging.Cursor {
		return paging.Cursor{Kind: paging.ByCreated, ID: c.ID, At: c.Created}
	})
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

// commentFilter reads the time range of a comment search.
func commentFilter(r *http.Request) (comment.Filter, error) {
	var (
		f   comment.Filter
		err error
	)
	if f.RangeStart, err = queryTime(r, "rangeStart"); err != nil {
		return f, err
	}
	f.RangeEnd, err = queryTime(r, "rangeEnd")
	return f, err
}

func (h *Handler) createComment(w http.ResponseWriter, r *http.Request) {
	userID, eventID, err := userAndEventIDs(r)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	var req commentRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	c, err := h.comments.Create(r.Context(), userID, eventID, req.Message)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusCreated, toCommentJSON(c))
}

func (h *Handler) editComment(w http.ResponseWriter, r *http.Request) {
	userID, commentID, err := userAndCommentIDs(r)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	var req commentRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	c, err := h.comments.Edit(r.Context(), userID, commentID, req.Message)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, toCommentJSON(c))
}

func (h *Handler) deleteOwnComment(w http.ResponseWriter, r *http.Request) {
	userID, commentID, err := userAndCommentIDs(r)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	if err := h.comments.DeleteOwn(r.Context(), userID, commentID); err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) deleteComment(w http.ResponseWriter, r *http.Request) {
	commentID, err := pathID(r, "commentId")
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	if err := h.comments.Delete(r.Context(), commentID); err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) listUserComments(w http.ResponseWriter, r *http.Request) {
	userID, err := pathID(r, "userId")
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	f, err := commentFilter(r)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	page, err := queryPage(r, paging.ByCreated)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	comments, err := h.comments.ListByUser(r.Context(), userID, f, page)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	writeComments(w, r, page, comments)
}

func (h *Handler) listEventComments(w http.ResponseWriter, r *http.Request) {
	eventID, err := pathID(r, "id")
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	f, err := commentFilter(r)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	page, err := queryPage(r, paging.ByCreated)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	comments, err := h.comments.ListByEvent(r.Context(), eventID, f, page)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	writeComments(w, r, page, comments)
}

func (h *Handler) searchComments(w http.ResponseWriter, r *http.Request) {
	f, err := commentFilter(r)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	if f.Authors, err = queryIDs(r, "users"); err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	if f.Events, err = queryIDs(r, "events"); err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	page, err := queryPage(r, paging.ByCreated)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	comments, err := h.comments.Search(r.Context(), f, page)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	writeComments(w, r, page, comments)
}

func userAndCommentIDs(r *http.Request) (userID, commentID int64, err error) {
	if userID, err = pathID(r, "userId"); err != nil {
		return 0, 0, err
	}
	if commentID, err = pathID(r, "commentId"); err != nil {
		return 0, 0, err
	}
	return userID, commentID, nil
}
