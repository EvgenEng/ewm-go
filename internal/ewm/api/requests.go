package api

import (
	"net/http"
	"strconv"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/request"
	"github.com/EvgenEng/ewm-go/internal/httpx"
)

// requestTimeLayout is the date format of a request, as in the specification.
const requestTimeLayout = "2006-01-02T15:04:05.000"

type requestJSON struct {
	ID        int64          `json:"id"`
	Event     int64          `json:"event"`
	Requester int64          `json:"requester"`
	Created   string         `json:"created"`
	Status    request.Status `json:"status"`
}

func toRequestJSON(r request.Request) requestJSON {
	return requestJSON{
		ID: r.ID, Event: r.Event, Requester: r.Requester,
		Created: r.Created.UTC().Format(requestTimeLayout), Status: r.Status,
	}
}

func toRequestsJSON(requests []request.Request) []requestJSON {
	out := make([]requestJSON, len(requests))
	for i, r := range requests {
		out[i] = toRequestJSON(r)
	}
	return out
}

type moderationRequest struct {
	RequestIDs []int64 `json:"requestIds"`
	Status     string  `json:"status"`
}

type moderationResult struct {
	Confirmed []requestJSON `json:"confirmedRequests"`
	Rejected  []requestJSON `json:"rejectedRequests"`
}

func (h *Handler) createRequest(w http.ResponseWriter, r *http.Request) {
	userID, err := pathID(r, "userId")
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	raw := r.URL.Query().Get("eventId")
	eventID, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || eventID < 1 {
		httpx.Fail(h.log, w, r, apperr.New(apperr.Invalid, "eventId: must be a positive integer"))
		return
	}
	created, err := h.requests.Create(r.Context(), userID, eventID)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusCreated, toRequestJSON(created))
}

func (h *Handler) listUserRequests(w http.ResponseWriter, r *http.Request) {
	userID, err := pathID(r, "userId")
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	requests, err := h.requests.ListByUser(r.Context(), userID)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, toRequestsJSON(requests))
}

func (h *Handler) cancelRequest(w http.ResponseWriter, r *http.Request) {
	userID, err := pathID(r, "userId")
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	requestID, err := pathID(r, "requestId")
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	canceled, err := h.requests.Cancel(r.Context(), userID, requestID)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, toRequestJSON(canceled))
}

func (h *Handler) listEventRequests(w http.ResponseWriter, r *http.Request) {
	userID, eventID, err := userAndEventIDs(r)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	requests, err := h.requests.ListByEvent(r.Context(), userID, eventID)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, toRequestsJSON(requests))
}

func (h *Handler) moderateRequests(w http.ResponseWriter, r *http.Request) {
	userID, eventID, err := userAndEventIDs(r)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	var req moderationRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	decision, err := request.ParseDecision(req.Status)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	res, err := h.requests.Moderate(r.Context(), userID, eventID, req.RequestIDs, decision)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, moderationResult{
		Confirmed: toRequestsJSON(res.Confirmed),
		Rejected:  toRequestsJSON(res.Rejected),
	})
}
