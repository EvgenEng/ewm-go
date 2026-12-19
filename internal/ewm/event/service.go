package event

import (
	"context"
	"fmt"
	"time"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
)

// AdminFilter selects events for the administrator's search. Empty fields do
// not restrict the result.
type AdminFilter struct {
	Users      []int64
	States     []State
	Categories []int64
	// RangeStart and RangeEnd bound the date of the event, both inclusive.
	RangeStart *time.Time
	RangeEnd   *time.Time
}

// Store persists events.
type Store interface {
	// Add saves a new event and returns it as stored, with the names of its
	// category and initiator. It reports a not-found error if the category or
	// the initiator does not exist.
	Add(ctx context.Context, e Event) (Event, error)
	// Get returns one event, or a not-found error.
	Get(ctx context.Context, id int64) (Event, error)
	// ListByInitiator returns the events of one author, ordered by ID.
	ListByInitiator(ctx context.Context, userID int64, page paging.Page) ([]Event, error)
	// Search returns the events that match the filter, ordered by ID.
	Search(ctx context.Context, f AdminFilter, page paging.Page) ([]Event, error)
	// Modify reads the event, calls change on it while no one else can change
	// it, and stores the result. A not-found error is returned if there is no
	// such event; an error from change is returned as it is.
	Modify(ctx context.Context, id int64, change func(Event) (Event, error)) (Event, error)
}

// Service implements the use cases around events.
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

// Create adds a new event of the given author. It starts out pending.
func (s *Service) Create(ctx context.Context, userID int64, in NewInput) (Event, error) {
	e, err := in.build(userID, s.now())
	if err != nil {
		return Event{}, err
	}
	saved, err := s.store.Add(ctx, e)
	if err != nil {
		return Event{}, fmt.Errorf("create event: %w", err)
	}
	return saved, nil
}

// ListByUser returns a window of the events of one author.
func (s *Service) ListByUser(ctx context.Context, userID int64, page paging.Page) ([]Event, error) {
	events, err := s.store.ListByInitiator(ctx, userID, page)
	if err != nil {
		return nil, fmt.Errorf("list events of user: %w", err)
	}
	return events, nil
}

// GetByUser returns an event of the given author. For anyone else's event the
// answer is the same as for a missing one.
func (s *Service) GetByUser(ctx context.Context, userID, eventID int64) (Event, error) {
	e, err := s.store.Get(ctx, eventID)
	if err != nil {
		return Event{}, fmt.Errorf("get event: %w", err)
	}
	if e.Initiator.ID != userID {
		return Event{}, NotFound(eventID)
	}
	return e, nil
}

// UpdateByUser changes an event on behalf of its author.
func (s *Service) UpdateByUser(ctx context.Context, userID, eventID int64, p Patch, action UserAction) (Event, error) {
	if err := p.Validate(); err != nil {
		return Event{}, err
	}
	now := s.now()
	e, err := s.store.Modify(ctx, eventID, func(e Event) (Event, error) {
		return e.ChangedByAuthor(userID, p, action, now)
	})
	if err != nil {
		return Event{}, fmt.Errorf("update event: %w", err)
	}
	return e, nil
}

// Search is the administrator's search over all events.
func (s *Service) Search(ctx context.Context, f AdminFilter, page paging.Page) ([]Event, error) {
	if f.RangeStart != nil && f.RangeEnd != nil && f.RangeStart.After(*f.RangeEnd) {
		return nil, apperr.New(apperr.Invalid, "rangeStart: must not be after rangeEnd")
	}
	events, err := s.store.Search(ctx, f, page)
	if err != nil {
		return nil, fmt.Errorf("search events: %w", err)
	}
	return events, nil
}

// UpdateByAdmin changes an event on behalf of an administrator, who may also
// publish or reject it.
func (s *Service) UpdateByAdmin(ctx context.Context, eventID int64, p Patch, action AdminAction) (Event, error) {
	if err := p.Validate(); err != nil {
		return Event{}, err
	}
	now := s.now()
	e, err := s.store.Modify(ctx, eventID, func(e Event) (Event, error) {
		return e.ChangedByAdmin(p, action, now)
	})
	if err != nil {
		return Event{}, fmt.Errorf("update event: %w", err)
	}
	return e, nil
}
