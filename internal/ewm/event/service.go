package event

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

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

// MaxTextQuery is the longest text a public search accepts.
const MaxTextQuery = 7000

// Sort is the order of a public search.
type Sort string

// The orders of a public search.
const (
	ByEventDate Sort = "EVENT_DATE"
	ByViews     Sort = "VIEWS"
)

// ParseSort converts the name of an order; an empty name means by date.
func ParseSort(s string) (Sort, error) {
	switch v := Sort(s); v {
	case "":
		return ByEventDate, nil
	case ByEventDate, ByViews:
		return v, nil
	}
	return "", apperr.New(apperr.Invalid, "sort: must be EVENT_DATE or VIEWS")
}

// PublicFilter selects published events for the public search. Empty fields
// do not restrict the result.
type PublicFilter struct {
	// Text is looked for in the annotation and the description, ignoring case.
	Text       string
	Categories []int64
	Paid       *bool
	// With neither bound given, only upcoming events are shown.
	RangeStart *time.Time
	RangeEnd   *time.Time
	// OnlyAvailable hides events whose places are all taken.
	OnlyAvailable bool
}

// Visit is a request of a public page, to be counted in the statistics.
type Visit struct {
	URI string
	IP  string
}

// Stats is the statistics of visits: where the number of views comes from.
type Stats interface {
	RecordHit(ctx context.Context, uri, ip string) error
	Views(ctx context.Context, ids []int64) (map[int64]int64, error)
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
	// SearchPublic returns the published events that match the filter,
	// ordered by date and ID. A nil page means all of them.
	SearchPublic(ctx context.Context, f PublicFilter, page *paging.Page) ([]Event, error)
	// Modify reads the event, calls change on it while no one else can change
	// it, and stores the result. A not-found error is returned if there is no
	// such event; an error from change is returned as it is.
	Modify(ctx context.Context, id int64, change func(Event) (Event, error)) (Event, error)
}

// Service implements the use cases around events.
type Service struct {
	store Store
	stats Stats
	log   *slog.Logger
	now   func() time.Time
}

// Option customizes a Service.
type Option func(*Service)

// WithClock replaces the source of the current time.
func WithClock(now func() time.Time) Option {
	return func(s *Service) { s.now = now }
}

// WithStats connects the service to the statistics. Without it nothing is
// counted and every event has no views.
func WithStats(stats Stats) Option {
	return func(s *Service) { s.stats = stats }
}

// WithLogger sets the logger for problems that do not fail a request.
func WithLogger(log *slog.Logger) Option {
	return func(s *Service) { s.log = log }
}

// NewService returns a Service backed by store.
func NewService(store Store, opts ...Option) *Service {
	s := &Service{store: store, log: slog.Default(), now: time.Now}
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

// SearchPublic is the public search over published events. The request is
// counted as a visit of visit.URI.
func (s *Service) SearchPublic(ctx context.Context, f PublicFilter, sortBy Sort, page paging.Page, visit Visit) ([]Event, error) {
	if utf8.RuneCountInString(f.Text) > MaxTextQuery {
		return nil, apperr.New(apperr.Invalid, "text: must not be longer than %d characters", MaxTextQuery)
	}
	f.Text = strings.TrimSpace(f.Text)
	if f.RangeStart == nil && f.RangeEnd == nil {
		start := s.now()
		f.RangeStart = &start
	}
	if f.RangeStart != nil && f.RangeEnd != nil && f.RangeStart.After(*f.RangeEnd) {
		return nil, apperr.New(apperr.Invalid, "rangeStart: must not be after rangeEnd")
	}

	var (
		events []Event
		err    error
	)
	if sortBy == ByViews {
		// Views live in another service, so the order is known only after
		// asking it about every candidate.
		events, err = s.store.SearchPublic(ctx, f, nil)
	} else {
		events, err = s.store.SearchPublic(ctx, f, &page)
	}
	if err != nil {
		return nil, fmt.Errorf("search public events: %w", err)
	}

	s.record(ctx, visit)
	s.fillViews(ctx, events)
	if sortBy == ByViews {
		sort.SliceStable(events, func(i, j int) bool { return events[i].Views > events[j].Views })
		events = window(events, page)
	}
	return events, nil
}

// GetPublic returns a published event. Only a request that found one is
// counted as a visit.
func (s *Service) GetPublic(ctx context.Context, id int64, visit Visit) (Event, error) {
	e, err := s.store.Get(ctx, id)
	if err != nil {
		return Event{}, fmt.Errorf("get event: %w", err)
	}
	if e.State != Published {
		return Event{}, NotFound(id)
	}

	s.record(ctx, visit)
	events := []Event{e}
	s.fillViews(ctx, events)
	return events[0], nil
}

// record counts a visit. The statistics are secondary: if they are down, the
// page is still served.
func (s *Service) record(ctx context.Context, v Visit) {
	if s.stats == nil {
		return
	}
	if err := s.stats.RecordHit(ctx, v.URI, v.IP); err != nil {
		s.log.WarnContext(ctx, "record hit", "uri", v.URI, "err", err)
	}
}

// fillViews sets the number of views of each event; if the statistics are
// unavailable the views stay zero.
func (s *Service) fillViews(ctx context.Context, events []Event) {
	if s.stats == nil || len(events) == 0 {
		return
	}
	ids := make([]int64, len(events))
	for i, e := range events {
		ids[i] = e.ID
	}
	views, err := s.stats.Views(ctx, ids)
	if err != nil {
		s.log.WarnContext(ctx, "read views", "err", err)
		return
	}
	for i := range events {
		events[i].Views = views[events[i].ID]
	}
}

// window returns the part of events that page asks for.
func window(events []Event, page paging.Page) []Event {
	if page.From >= len(events) {
		return nil
	}
	end := min(page.From+page.Size, len(events))
	return events[page.From:end]
}
