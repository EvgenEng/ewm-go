// Package compilation holds the compilations of events that administrators
// put together for the main page.
package compilation

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/event"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
)

// Limits of the title.
const (
	minTitleLen = 1
	maxTitleLen = 50
)

// Compilation is a titled set of published events.
type Compilation struct {
	ID     int64
	Title  string
	Pinned bool
	// Events are ordered by their date.
	Events []event.Event
}

// NewInput is the data of a new compilation.
type NewInput struct {
	Title    string
	Pinned   bool
	EventIDs []int64
}

// Patch is a partial change of a compilation: nil fields stay as they are.
// A non-nil EventIDs replaces the whole set of events, even by an empty one.
type Patch struct {
	Title    *string
	Pinned   *bool
	EventIDs *[]int64
}

// Draft is a new compilation as the store gets it: validated and normalized.
type Draft struct {
	Title    string
	Pinned   bool
	EventIDs []int64
}

// Change is a change of a compilation as the store gets it: validated and
// normalized.
type Change struct {
	Title    *string
	Pinned   *bool
	EventIDs *[]int64
}

// TitleKey is the form of a title in which two titles that differ only in
// letter case are equal.
func TitleKey(title string) string {
	return strings.ToLower(title)
}

func checkTitle(title string) (string, error) {
	title = strings.TrimSpace(title)
	if n := utf8.RuneCountInString(title); n < minTitleLen || n > maxTitleLen {
		return "", apperr.New(apperr.Invalid, "title: must be between %d and %d characters", minTitleLen, maxTitleLen)
	}
	return title, nil
}

// normalizeIDs checks the identifiers and removes repeats.
func normalizeIDs(ids []int64) ([]int64, error) {
	out := slices.Clone(ids)
	for _, id := range out {
		if id < 1 {
			return nil, apperr.New(apperr.Invalid, "events: must be positive integers")
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// Store persists compilations.
type Store interface {
	// Add saves a compilation. It reports a not-found error for an event that
	// does not exist, a conflict for one that is not published and a conflict
	// for a title that is taken.
	Add(ctx context.Context, d Draft) (Compilation, error)
	// Update changes a compilation and returns it; the errors are those of Add
	// and a not-found error for a missing compilation.
	Update(ctx context.Context, id int64, c Change) (Compilation, error)
	// Delete removes a compilation but not its events.
	Delete(ctx context.Context, id int64) error
	// Get returns a compilation with its events, or a not-found error.
	Get(ctx context.Context, id int64) (Compilation, error)
	// List returns compilations ordered by ID; a nil pinned means all.
	List(ctx context.Context, pinned *bool, page paging.Page) ([]Compilation, error)
}

// Viewer fills in the number of views of events.
type Viewer interface {
	FillViews(ctx context.Context, events []event.Event)
}

// Service implements the use cases around compilations.
type Service struct {
	store  Store
	viewer Viewer
}

// NewService returns a Service backed by store. A nil viewer leaves the
// views of events at zero.
func NewService(store Store, viewer Viewer) *Service {
	return &Service{store: store, viewer: viewer}
}

// Create adds a compilation.
func (s *Service) Create(ctx context.Context, in NewInput) (Compilation, error) {
	title, err := checkTitle(in.Title)
	if err != nil {
		return Compilation{}, err
	}
	ids, err := normalizeIDs(in.EventIDs)
	if err != nil {
		return Compilation{}, err
	}
	c, err := s.store.Add(ctx, Draft{Title: title, Pinned: in.Pinned, EventIDs: ids})
	if err != nil {
		return Compilation{}, fmt.Errorf("create compilation: %w", err)
	}
	s.fill(ctx, []Compilation{c})
	return c, nil
}

// Update changes a compilation.
func (s *Service) Update(ctx context.Context, id int64, p Patch) (Compilation, error) {
	change := Change{Pinned: p.Pinned}
	if p.Title != nil {
		title, err := checkTitle(*p.Title)
		if err != nil {
			return Compilation{}, err
		}
		change.Title = &title
	}
	if p.EventIDs != nil {
		ids, err := normalizeIDs(*p.EventIDs)
		if err != nil {
			return Compilation{}, err
		}
		change.EventIDs = &ids
	}
	c, err := s.store.Update(ctx, id, change)
	if err != nil {
		return Compilation{}, fmt.Errorf("update compilation: %w", err)
	}
	s.fill(ctx, []Compilation{c})
	return c, nil
}

// Delete removes a compilation.
func (s *Service) Delete(ctx context.Context, id int64) error {
	if err := s.store.Delete(ctx, id); err != nil {
		return fmt.Errorf("delete compilation: %w", err)
	}
	return nil
}

// Get returns a compilation.
func (s *Service) Get(ctx context.Context, id int64) (Compilation, error) {
	c, err := s.store.Get(ctx, id)
	if err != nil {
		return Compilation{}, fmt.Errorf("get compilation: %w", err)
	}
	s.fill(ctx, []Compilation{c})
	return c, nil
}

// List returns a window of the compilations, only the pinned or only the
// others if pinned is given.
func (s *Service) List(ctx context.Context, pinned *bool, page paging.Page) ([]Compilation, error) {
	list, err := s.store.List(ctx, pinned, page)
	if err != nil {
		return nil, fmt.Errorf("list compilations: %w", err)
	}
	s.fill(ctx, list)
	return list, nil
}

// fill sets the views of the events of all the compilations with one request
// to the statistics.
func (s *Service) fill(ctx context.Context, list []Compilation) {
	if s.viewer == nil {
		return
	}
	var all []event.Event
	for _, c := range list {
		all = append(all, c.Events...)
	}
	s.viewer.FillViews(ctx, all)
	next := 0
	for i := range list {
		copy(list[i].Events, all[next:next+len(list[i].Events)])
		next += len(list[i].Events)
	}
}
