package api

import (
	"net/http"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/event"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
	"github.com/EvgenEng/ewm-go/internal/httpx"
)

type locationJSON struct {
	Lat *float64 `json:"lat"`
	Lon *float64 `json:"lon"`
}

func (l *locationJSON) toLocation() (event.Location, error) {
	if l == nil || l.Lat == nil || l.Lon == nil {
		return event.Location{}, apperr.New(apperr.Invalid, "location: lat and lon are required")
	}
	return event.Location{Lat: *l.Lat, Lon: *l.Lon}, nil
}

type newEventRequest struct {
	Annotation        string        `json:"annotation"`
	Category          int64         `json:"category"`
	Description       string        `json:"description"`
	EventDate         string        `json:"eventDate"`
	Location          *locationJSON `json:"location"`
	Paid              bool          `json:"paid"`
	ParticipantLimit  int           `json:"participantLimit"`
	RequestModeration *bool         `json:"requestModeration"`
	Title             string        `json:"title"`
}

// toInput converts the request; an absent requestModeration means true.
func (r newEventRequest) toInput() (event.NewInput, error) {
	eventDate, err := httpx.ParseTime("eventDate", r.EventDate)
	if err != nil {
		return event.NewInput{}, err
	}
	location, err := r.Location.toLocation()
	if err != nil {
		return event.NewInput{}, err
	}
	moderation := true
	if r.RequestModeration != nil {
		moderation = *r.RequestModeration
	}
	return event.NewInput{
		Title:             r.Title,
		Annotation:        r.Annotation,
		Description:       r.Description,
		CategoryID:        r.Category,
		Location:          location,
		EventDate:         eventDate,
		Paid:              r.Paid,
		ParticipantLimit:  r.ParticipantLimit,
		RequestModeration: moderation,
	}, nil
}

// updateEventRequest serves both UpdateEventUserRequest and
// UpdateEventAdminRequest; they differ only in the allowed stateAction.
type updateEventRequest struct {
	Annotation        *string       `json:"annotation"`
	Category          *int64        `json:"category"`
	Description       *string       `json:"description"`
	EventDate         *string       `json:"eventDate"`
	Location          *locationJSON `json:"location"`
	Paid              *bool         `json:"paid"`
	ParticipantLimit  *int          `json:"participantLimit"`
	RequestModeration *bool         `json:"requestModeration"`
	StateAction       string        `json:"stateAction"`
	Title             *string       `json:"title"`
}

func (r updateEventRequest) toPatch() (event.Patch, error) {
	p := event.Patch{
		Title:             r.Title,
		Annotation:        r.Annotation,
		Description:       r.Description,
		CategoryID:        r.Category,
		Paid:              r.Paid,
		ParticipantLimit:  r.ParticipantLimit,
		RequestModeration: r.RequestModeration,
	}
	if r.EventDate != nil {
		t, err := httpx.ParseTime("eventDate", *r.EventDate)
		if err != nil {
			return event.Patch{}, err
		}
		p.EventDate = &t
	}
	if r.Location != nil {
		l, err := r.Location.toLocation()
		if err != nil {
			return event.Patch{}, err
		}
		p.Location = &l
	}
	return p, nil
}

type categoryRef struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type userShort struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type eventFull struct {
	ID                int64       `json:"id"`
	Title             string      `json:"title"`
	Annotation        string      `json:"annotation"`
	Description       string      `json:"description"`
	Category          categoryRef `json:"category"`
	Initiator         userShort   `json:"initiator"`
	Location          locationOut `json:"location"`
	EventDate         string      `json:"eventDate"`
	CreatedOn         string      `json:"createdOn"`
	PublishedOn       *string     `json:"publishedOn"`
	Paid              bool        `json:"paid"`
	ParticipantLimit  int         `json:"participantLimit"`
	RequestModeration bool        `json:"requestModeration"`
	State             event.State `json:"state"`
	ConfirmedRequests int64       `json:"confirmedRequests"`
	Views             int64       `json:"views"`
	CommentsCount     int64       `json:"commentsCount"`
}

type locationOut struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

type eventShort struct {
	ID                int64       `json:"id"`
	Title             string      `json:"title"`
	Annotation        string      `json:"annotation"`
	Category          categoryRef `json:"category"`
	Initiator         userShort   `json:"initiator"`
	EventDate         string      `json:"eventDate"`
	Paid              bool        `json:"paid"`
	ConfirmedRequests int64       `json:"confirmedRequests"`
	Views             int64       `json:"views"`
	CommentsCount     int64       `json:"commentsCount"`
}

func toEventFull(e event.Event) eventFull {
	out := eventFull{
		ID:                e.ID,
		Title:             e.Title,
		Annotation:        e.Annotation,
		Description:       e.Description,
		Category:          categoryRef{ID: e.Category.ID, Name: e.Category.Name},
		Initiator:         userShort{ID: e.Initiator.ID, Name: e.Initiator.Name},
		Location:          locationOut{Lat: e.Location.Lat, Lon: e.Location.Lon},
		EventDate:         httpx.FormatTime(e.EventDate),
		CreatedOn:         httpx.FormatTime(e.CreatedOn),
		Paid:              e.Paid,
		ParticipantLimit:  e.ParticipantLimit,
		RequestModeration: e.RequestModeration,
		State:             e.State,
		ConfirmedRequests: e.ConfirmedRequests,
		Views:             e.Views,
		CommentsCount:     e.CommentsCount,
	}
	if !e.PublishedOn.IsZero() {
		published := httpx.FormatTime(e.PublishedOn)
		out.PublishedOn = &published
	}
	return out
}

func toEventShort(e event.Event) eventShort {
	return eventShort{
		ID:                e.ID,
		Title:             e.Title,
		Annotation:        e.Annotation,
		Category:          categoryRef{ID: e.Category.ID, Name: e.Category.Name},
		Initiator:         userShort{ID: e.Initiator.ID, Name: e.Initiator.Name},
		EventDate:         httpx.FormatTime(e.EventDate),
		Paid:              e.Paid,
		ConfirmedRequests: e.ConfirmedRequests,
		Views:             e.Views,
		CommentsCount:     e.CommentsCount,
	}
}

func (h *Handler) createEvent(w http.ResponseWriter, r *http.Request) {
	userID, err := pathID(r, "userId")
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	var req newEventRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	in, err := req.toInput()
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	e, err := h.events.Create(r.Context(), userID, in)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusCreated, toEventFull(e))
}

func (h *Handler) listUserEvents(w http.ResponseWriter, r *http.Request) {
	userID, err := pathID(r, "userId")
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	page, err := queryPage(r, paging.ByID)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	events, err := h.events.ListByUser(r.Context(), userID, page)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	out := make([]eventShort, len(events))
	for i, e := range events {
		out[i] = toEventShort(e)
	}
	setNextCursor(w, page, events, func(e event.Event) paging.Cursor { return idCursor(e.ID) })
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) getUserEvent(w http.ResponseWriter, r *http.Request) {
	userID, eventID, err := userAndEventIDs(r)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	e, err := h.events.GetByUser(r.Context(), userID, eventID)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, toEventFull(e))
}

func (h *Handler) updateUserEvent(w http.ResponseWriter, r *http.Request) {
	userID, eventID, err := userAndEventIDs(r)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	var req updateEventRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	patch, err := req.toPatch()
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	action, err := event.ParseUserAction(req.StateAction)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	e, err := h.events.UpdateByUser(r.Context(), userID, eventID, patch, action)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, toEventFull(e))
}

func (h *Handler) searchEvents(w http.ResponseWriter, r *http.Request) {
	filter, err := adminFilter(r)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	page, err := queryPage(r, paging.ByID)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	events, err := h.events.Search(r.Context(), filter, page)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	out := make([]eventFull, len(events))
	for i, e := range events {
		out[i] = toEventFull(e)
	}
	setNextCursor(w, page, events, func(e event.Event) paging.Cursor { return idCursor(e.ID) })
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) updateAdminEvent(w http.ResponseWriter, r *http.Request) {
	eventID, err := pathID(r, "eventId")
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	var req updateEventRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	patch, err := req.toPatch()
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	action, err := event.ParseAdminAction(req.StateAction)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	e, err := h.events.UpdateByAdmin(r.Context(), eventID, patch, action)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, toEventFull(e))
}

func userAndEventIDs(r *http.Request) (userID, eventID int64, err error) {
	if userID, err = pathID(r, "userId"); err != nil {
		return 0, 0, err
	}
	if eventID, err = pathID(r, "eventId"); err != nil {
		return 0, 0, err
	}
	return userID, eventID, nil
}

// adminFilter reads the search parameters of GET /admin/events.
func adminFilter(r *http.Request) (event.AdminFilter, error) {
	var (
		f   event.AdminFilter
		err error
	)
	if f.Users, err = queryIDs(r, "users"); err != nil {
		return f, err
	}
	if f.Categories, err = queryIDs(r, "categories"); err != nil {
		return f, err
	}
	for _, name := range queryList(r, "states") {
		state, err := event.ParseState(name)
		if err != nil {
			return f, err
		}
		f.States = append(f.States, state)
	}
	if f.RangeStart, err = queryTime(r, "rangeStart"); err != nil {
		return f, err
	}
	f.RangeEnd, err = queryTime(r, "rangeEnd")
	return f, err
}

func (h *Handler) searchPublicEvents(w http.ResponseWriter, r *http.Request) {
	filter, err := publicFilter(r)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	sortBy, err := event.ParseSort(r.URL.Query().Get("sort"))
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	kind := paging.ByDate
	if sortBy == event.ByViews {
		kind = paging.ByViews
	}
	page, err := queryPage(r, kind)
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	events, err := h.events.SearchPublic(r.Context(), filter, sortBy, page, visitOf(r))
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	out := make([]eventShort, len(events))
	for i, e := range events {
		out[i] = toEventShort(e)
	}
	setNextCursor(w, page, events, func(e event.Event) paging.Cursor {
		return paging.Cursor{Kind: kind, ID: e.ID, At: e.EventDate, Views: e.Views}
	})
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) getPublicEvent(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	e, err := h.events.GetPublic(r.Context(), id, visitOf(r))
	if err != nil {
		httpx.Fail(h.log, w, r, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, toEventFull(e))
}

// publicFilter reads the search parameters of GET /events.
func publicFilter(r *http.Request) (event.PublicFilter, error) {
	f := event.PublicFilter{Text: r.URL.Query().Get("text")}
	var err error
	if f.Categories, err = queryIDs(r, "categories"); err != nil {
		return f, err
	}
	if f.Paid, err = queryBool(r, "paid"); err != nil {
		return f, err
	}
	if f.RangeStart, err = queryTime(r, "rangeStart"); err != nil {
		return f, err
	}
	if f.RangeEnd, err = queryTime(r, "rangeEnd"); err != nil {
		return f, err
	}
	available, err := queryBool(r, "onlyAvailable")
	if err != nil {
		return f, err
	}
	f.OnlyAvailable = available != nil && *available
	return f, nil
}
