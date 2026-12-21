// Package event holds the events of the main service and the rules of their
// life cycle: who may change an event, in which state, and how it moves from
// review to publication.
package event

import (
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/category"
)

// Limits of the event fields.
const (
	minTitleLen       = 3
	maxTitleLen       = 120
	minAnnotationLen  = 20
	maxAnnotationLen  = 2000
	minDescriptionLen = 20
	maxDescriptionLen = 7000
)

// Lead times: how far ahead of "now" the event must start.
const (
	// MinLeadForUser applies when an author creates or reschedules an event.
	MinLeadForUser = 2 * time.Hour
	// MinLeadForPublication applies when an administrator publishes an event.
	MinLeadForPublication = time.Hour
)

// State is a step of the life cycle of an event.
type State string

// The states of an event.
const (
	// Pending: waiting for the administrator's review.
	Pending State = "PENDING"
	// Published: approved and visible to everyone.
	Published State = "PUBLISHED"
	// Canceled: rejected by the administrator or withdrawn by the author.
	Canceled State = "CANCELED"
)

// ParseState converts the name of a state, as used on the wire.
func ParseState(s string) (State, error) {
	switch st := State(s); st {
	case Pending, Published, Canceled:
		return st, nil
	}
	return "", apperr.New(apperr.Invalid, "states: unknown state %q", s)
}

// UserAction is a change of state that the author of an event may request.
type UserAction string

// The actions available to authors.
const (
	NoUserAction UserAction = ""
	SendToReview UserAction = "SEND_TO_REVIEW"
	CancelReview UserAction = "CANCEL_REVIEW"
)

// ParseUserAction converts the name of an action; an empty name means none.
func ParseUserAction(s string) (UserAction, error) {
	switch a := UserAction(s); a {
	case NoUserAction, SendToReview, CancelReview:
		return a, nil
	}
	return "", apperr.New(apperr.Invalid, "stateAction: must be SEND_TO_REVIEW or CANCEL_REVIEW")
}

// AdminAction is a decision of an administrator about an event.
type AdminAction string

// The actions available to administrators.
const (
	NoAdminAction AdminAction = ""
	PublishEvent  AdminAction = "PUBLISH_EVENT"
	RejectEvent   AdminAction = "REJECT_EVENT"
)

// ParseAdminAction converts the name of an action; an empty name means none.
func ParseAdminAction(s string) (AdminAction, error) {
	switch a := AdminAction(s); a {
	case NoAdminAction, PublishEvent, RejectEvent:
		return a, nil
	}
	return "", apperr.New(apperr.Invalid, "stateAction: must be PUBLISH_EVENT or REJECT_EVENT")
}

// Location is a point on the map.
type Location struct {
	Lat float64
	Lon float64
}

func (l Location) validate() error {
	if math.IsNaN(l.Lat) || l.Lat < -90 || l.Lat > 90 {
		return apperr.New(apperr.Invalid, "location: lat must be between -90 and 90")
	}
	if math.IsNaN(l.Lon) || l.Lon < -180 || l.Lon > 180 {
		return apperr.New(apperr.Invalid, "location: lon must be between -180 and 180")
	}
	return nil
}

// Initiator is the user who proposed an event.
type Initiator struct {
	ID   int64
	Name string
}

// Event is something users can take part in.
type Event struct {
	ID          int64
	Title       string
	Annotation  string
	Description string
	Category    category.Category
	Initiator   Initiator
	Location    Location
	EventDate   time.Time
	CreatedOn   time.Time
	// PublishedOn is the zero time until the event is published.
	PublishedOn time.Time
	Paid        bool
	// ParticipantLimit is the number of places; 0 means no limit.
	ParticipantLimit int
	// RequestModeration: the initiator confirms requests to take part by hand.
	RequestModeration bool
	State             State

	// ConfirmedRequests is the number of requests that have a place; the store
	// counts it.
	ConfirmedRequests int64
	// Views is the number of different visitors of the event's page. It is a
	// copy of what stats-service knows, refreshed by ViewSync, so it can lag
	// behind by a sync interval.
	Views int64
	// CommentsCount is the number of comments under the event; the store
	// counts it.
	CommentsCount int64
}

// NewInput is the data an author supplies for a new event.
type NewInput struct {
	Title             string
	Annotation        string
	Description       string
	CategoryID        int64
	Location          Location
	EventDate         time.Time
	Paid              bool
	ParticipantLimit  int
	RequestModeration bool
}

// build validates the input and creates a pending event of the given author.
func (in NewInput) build(initiatorID int64, now time.Time) (Event, error) {
	title, err := text("title", in.Title, minTitleLen, maxTitleLen)
	if err != nil {
		return Event{}, err
	}
	annotation, err := text("annotation", in.Annotation, minAnnotationLen, maxAnnotationLen)
	if err != nil {
		return Event{}, err
	}
	description, err := text("description", in.Description, minDescriptionLen, maxDescriptionLen)
	if err != nil {
		return Event{}, err
	}
	if in.CategoryID < 1 {
		return Event{}, apperr.New(apperr.Invalid, "category: must be a positive integer")
	}
	if err := in.Location.validate(); err != nil {
		return Event{}, err
	}
	if err := checkLimit(in.ParticipantLimit); err != nil {
		return Event{}, err
	}
	if in.EventDate.IsZero() {
		return Event{}, apperr.New(apperr.Invalid, "eventDate: is required")
	}
	if in.EventDate.Before(now.Add(MinLeadForUser)) {
		return Event{}, apperr.New(apperr.Conflict,
			"the event must start at least %s from now", MinLeadForUser)
	}

	return Event{
		Title:             title,
		Annotation:        annotation,
		Description:       description,
		Category:          category.Category{ID: in.CategoryID},
		Initiator:         Initiator{ID: initiatorID},
		Location:          in.Location,
		EventDate:         in.EventDate.UTC(),
		CreatedOn:         now.UTC(),
		Paid:              in.Paid,
		ParticipantLimit:  in.ParticipantLimit,
		RequestModeration: in.RequestModeration,
		State:             Pending,
	}, nil
}

// Patch is a partial change of an event: nil fields stay as they are.
type Patch struct {
	Title             *string
	Annotation        *string
	Description       *string
	CategoryID        *int64
	Location          *Location
	EventDate         *time.Time
	Paid              *bool
	ParticipantLimit  *int
	RequestModeration *bool
}

// Validate checks the fields that are present.
func (p Patch) Validate() error {
	for _, f := range []struct {
		field  string
		value  *string
		lo, hi int
	}{
		{"title", p.Title, minTitleLen, maxTitleLen},
		{"annotation", p.Annotation, minAnnotationLen, maxAnnotationLen},
		{"description", p.Description, minDescriptionLen, maxDescriptionLen},
	} {
		if f.value == nil {
			continue
		}
		if _, err := text(f.field, *f.value, f.lo, f.hi); err != nil {
			return err
		}
	}
	if p.CategoryID != nil && *p.CategoryID < 1 {
		return apperr.New(apperr.Invalid, "category: must be a positive integer")
	}
	if p.Location != nil {
		if err := p.Location.validate(); err != nil {
			return err
		}
	}
	if p.ParticipantLimit != nil {
		return checkLimit(*p.ParticipantLimit)
	}
	return nil
}

// apply returns a copy of e with the present fields of p applied. The patch
// must have been validated.
func (e Event) apply(p Patch) Event {
	if p.Title != nil {
		e.Title = strings.TrimSpace(*p.Title)
	}
	if p.Annotation != nil {
		e.Annotation = strings.TrimSpace(*p.Annotation)
	}
	if p.Description != nil {
		e.Description = strings.TrimSpace(*p.Description)
	}
	if p.CategoryID != nil && *p.CategoryID != e.Category.ID {
		e.Category = category.Category{ID: *p.CategoryID}
	}
	if p.Location != nil {
		e.Location = *p.Location
	}
	if p.EventDate != nil {
		e.EventDate = p.EventDate.UTC()
	}
	if p.Paid != nil {
		e.Paid = *p.Paid
	}
	if p.ParticipantLimit != nil {
		e.ParticipantLimit = *p.ParticipantLimit
	}
	if p.RequestModeration != nil {
		e.RequestModeration = *p.RequestModeration
	}
	return e
}

// ChangedByAuthor applies an author's edit and state change to e.
//
// An event is invisible to everyone but its author, so an author who is not
// the initiator gets "not found". Published events are final for authors, and
// a new date must keep the usual lead time.
func (e Event) ChangedByAuthor(userID int64, p Patch, action UserAction, now time.Time) (Event, error) {
	if e.Initiator.ID != userID {
		return Event{}, NotFound(e.ID)
	}
	if e.State == Published {
		return Event{}, apperr.New(apperr.Conflict, "only pending or canceled events can be changed")
	}
	if p.EventDate != nil && p.EventDate.Before(now.Add(MinLeadForUser)) {
		return Event{}, apperr.New(apperr.Conflict,
			"the event must start at least %s from now", MinLeadForUser)
	}

	e = e.apply(p)
	switch action {
	case SendToReview:
		e.State = Pending
	case CancelReview:
		e.State = Canceled
	}
	return e, nil
}

// ChangedByAdmin applies an administrator's edit and decision to e.
//
// Only a pending event can be published, and only if it starts at least an
// hour after the publication. A published event cannot be rejected.
func (e Event) ChangedByAdmin(p Patch, action AdminAction, now time.Time) (Event, error) {
	switch {
	case action == PublishEvent && e.State != Pending:
		return Event{}, apperr.New(apperr.Conflict, "only pending events can be published")
	case action == RejectEvent && e.State == Published:
		return Event{}, apperr.New(apperr.Conflict, "a published event cannot be rejected")
	}

	e = e.apply(p)
	switch action {
	case PublishEvent:
		if e.EventDate.Before(now.Add(MinLeadForPublication)) {
			return Event{}, apperr.New(apperr.Conflict,
				"the event must start at least %s after its publication", MinLeadForPublication)
		}
		e.State = Published
		e.PublishedOn = now.UTC()
	case RejectEvent:
		e.State = Canceled
	}
	return e, nil
}

// NotFound is the error for an event that does not exist or that the caller
// may not see.
func NotFound(id int64) error {
	return apperr.New(apperr.NotFound, "event with id=%d was not found", id)
}

func text(field, s string, minLen, maxLen int) (string, error) {
	s = strings.TrimSpace(s)
	if n := utf8.RuneCountInString(s); n < minLen || n > maxLen {
		return "", apperr.New(apperr.Invalid, "%s: must be between %d and %d characters", field, minLen, maxLen)
	}
	return s, nil
}

func checkLimit(n int) error {
	if n < 0 {
		return apperr.New(apperr.Invalid, "participantLimit: must not be negative")
	}
	return nil
}
