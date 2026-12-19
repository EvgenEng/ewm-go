package request

import (
	"context"
	"fmt"
	"time"

	"github.com/EvgenEng/ewm-go/internal/apperr"
)

// Store persists requests. The methods that decide something call the given
// function while no one else can change the event or its requests, so the
// decision is made on current data and the limit of places cannot be exceeded.
type Store interface {
	// Create saves a new request with the status that decide returns. It
	// reports not-found errors for a missing event or user, and a conflict
	// for a live request of the same user.
	Create(ctx context.Context, eventID, requesterID int64, created time.Time,
		decide func(EventInfo) (Status, error)) (Request, error)
	// ListByRequester returns the requests of one user, ordered by ID. It
	// reports a not-found error for a missing user.
	ListByRequester(ctx context.Context, userID int64) ([]Request, error)
	// ListByEvent returns the requests for an event, ordered by ID, after
	// checking with allowed that the caller may see them.
	ListByEvent(ctx context.Context, eventID int64, allowed func(EventInfo) error) ([]Request, error)
	// Cancel withdraws a request of the given user.
	Cancel(ctx context.Context, userID, requestID int64) (Request, error)
	// Decide lets decide look at an event and all its requests and returns
	// the requests that must change, with their new statuses; the store saves
	// them.
	Decide(ctx context.Context, eventID int64, decide func(EventInfo, []Request) ([]Request, error)) ([]Request, error)
}

// Service implements the use cases around requests.
type Service struct {
	store Store
	now   func() time.Time
}

// Option customizes a Service.
type Option func(*Service)

// WithClock replaces the source of the current time.
func WithClock(now func() time.Time) Option {
	return func(s *Service) { s.now = now }
}

// NewService returns a Service backed by store.
func NewService(store Store, opts ...Option) *Service {
	s := &Service{store: store, now: time.Now}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Create files a request of the user to take part in the event.
func (s *Service) Create(ctx context.Context, userID, eventID int64) (Request, error) {
	r, err := s.store.Create(ctx, eventID, userID, s.now().UTC(), func(info EventInfo) (Status, error) {
		return StatusForNew(info, userID)
	})
	if err != nil {
		return Request{}, fmt.Errorf("create request: %w", err)
	}
	return r, nil
}

// ListByUser returns the requests of a user to take part in events.
func (s *Service) ListByUser(ctx context.Context, userID int64) ([]Request, error) {
	requests, err := s.store.ListByRequester(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list requests of user: %w", err)
	}
	return requests, nil
}

// ListByEvent returns the requests for an event of the given initiator. For
// anyone else's event the answer is the same as for a missing one.
func (s *Service) ListByEvent(ctx context.Context, userID, eventID int64) ([]Request, error) {
	requests, err := s.store.ListByEvent(ctx, eventID, func(info EventInfo) error {
		if info.InitiatorID != userID {
			return info.notFound()
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list requests of event: %w", err)
	}
	return requests, nil
}

// Cancel withdraws a request of the user.
func (s *Service) Cancel(ctx context.Context, userID, requestID int64) (Request, error) {
	r, err := s.store.Cancel(ctx, userID, requestID)
	if err != nil {
		return Request{}, fmt.Errorf("cancel request: %w", err)
	}
	return r, nil
}

// Result is the outcome of a decision about requests: the requests that got a
// place and those that were refused, among them the ones that the decision
// pushed out.
type Result struct {
	Confirmed []Request
	Rejected  []Request
}

// Moderate confirms or rejects requests for an event of the given initiator.
func (s *Service) Moderate(ctx context.Context, userID, eventID int64, ids []int64, decision Status) (Result, error) {
	if len(ids) == 0 {
		return Result{}, apperr.New(apperr.Invalid, "requestIds: must not be empty")
	}
	for _, id := range ids {
		if id < 1 {
			return Result{}, apperr.New(apperr.Invalid, "requestIds: must be positive integers")
		}
	}
	if decision != Confirmed && decision != Rejected {
		return Result{}, apperr.New(apperr.Invalid, "status: must be CONFIRMED or REJECTED")
	}

	changed, err := s.store.Decide(ctx, eventID, func(info EventInfo, all []Request) ([]Request, error) {
		return Moderate(info, userID, all, ids, decision)
	})
	if err != nil {
		return Result{}, fmt.Errorf("moderate requests: %w", err)
	}

	res := Result{Confirmed: []Request{}, Rejected: []Request{}}
	for _, r := range changed {
		if r.Status == Confirmed {
			res.Confirmed = append(res.Confirmed, r)
		} else {
			res.Rejected = append(res.Rejected, r)
		}
	}
	return res, nil
}
