// Package comment holds the comments that users leave under published events.
package comment

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
)

// Limits of the message.
const (
	minMessageLen = 3
	maxMessageLen = 2000
)

// Author is the user who wrote a comment.
type Author struct {
	ID   int64
	Name string
}

// Comment is a message of a user under an event.
type Comment struct {
	ID      int64
	Event   int64
	Author  Author
	Message string
	Created time.Time
}

// Filter selects comments. Empty fields do not restrict the result.
type Filter struct {
	Authors []int64
	Events  []int64
	// RangeStart and RangeEnd bound the time of writing, both inclusive.
	RangeStart *time.Time
	RangeEnd   *time.Time
}

func (f Filter) validate() error {
	if f.RangeStart != nil && f.RangeEnd != nil && f.RangeStart.After(*f.RangeEnd) {
		return apperr.New(apperr.Invalid, "rangeStart: must not be after rangeEnd")
	}
	return nil
}

// NotFound is the error for a comment that does not exist or that the caller
// may not touch.
func NotFound(id int64) error {
	return apperr.New(apperr.NotFound, "comment with id=%d was not found", id)
}

func checkMessage(message string) (string, error) {
	message = strings.TrimSpace(message)
	if n := utf8.RuneCountInString(message); n < minMessageLen || n > maxMessageLen {
		return "", apperr.New(apperr.Invalid, "message: must be between %d and %d characters", minMessageLen, maxMessageLen)
	}
	return message, nil
}

// Store persists comments.
type Store interface {
	// Add saves a new comment. It reports a not-found error for a missing
	// event or author, and a conflict for an event that is not published.
	Add(ctx context.Context, c Comment) (Comment, error)
	// Edit changes the message of a comment of the given author; for anyone
	// else's comment it reports a not-found error.
	Edit(ctx context.Context, authorID, id int64, message string) (Comment, error)
	// DeleteOwn removes a comment of the given author, with a not-found error
	// for anyone else's.
	DeleteOwn(ctx context.Context, authorID, id int64) error
	// Delete removes any comment.
	Delete(ctx context.Context, id int64) error
	// List returns the comments that match the filter, oldest first.
	List(ctx context.Context, f Filter, page paging.Page) ([]Comment, error)
	// CheckPublished reports a not-found error unless the event exists and is
	// published.
	CheckPublished(ctx context.Context, eventID int64) error
	// CheckUser reports a not-found error unless the user exists.
	CheckUser(ctx context.Context, userID int64) error
}

// Service implements the use cases around comments.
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

// Create adds a comment of the user under the event.
func (s *Service) Create(ctx context.Context, userID, eventID int64, message string) (Comment, error) {
	message, err := checkMessage(message)
	if err != nil {
		return Comment{}, err
	}
	c, err := s.store.Add(ctx, Comment{
		Event: eventID, Author: Author{ID: userID}, Message: message, Created: s.now().UTC(),
	})
	if err != nil {
		return Comment{}, fmt.Errorf("create comment: %w", err)
	}
	return c, nil
}

// Edit changes the message of the user's own comment.
func (s *Service) Edit(ctx context.Context, userID, id int64, message string) (Comment, error) {
	message, err := checkMessage(message)
	if err != nil {
		return Comment{}, err
	}
	c, err := s.store.Edit(ctx, userID, id, message)
	if err != nil {
		return Comment{}, fmt.Errorf("edit comment: %w", err)
	}
	return c, nil
}

// DeleteOwn removes the user's own comment.
func (s *Service) DeleteOwn(ctx context.Context, userID, id int64) error {
	if err := s.store.DeleteOwn(ctx, userID, id); err != nil {
		return fmt.Errorf("delete comment: %w", err)
	}
	return nil
}

// Delete removes any comment: the moderation by an administrator.
func (s *Service) Delete(ctx context.Context, id int64) error {
	if err := s.store.Delete(ctx, id); err != nil {
		return fmt.Errorf("delete comment: %w", err)
	}
	return nil
}

// ListByEvent returns the comments under a published event.
func (s *Service) ListByEvent(ctx context.Context, eventID int64, f Filter, page paging.Page) ([]Comment, error) {
	if err := f.validate(); err != nil {
		return nil, err
	}
	if err := s.store.CheckPublished(ctx, eventID); err != nil {
		return nil, fmt.Errorf("list comments of event: %w", err)
	}
	f.Events, f.Authors = []int64{eventID}, nil
	return s.list(ctx, f, page)
}

// ListByUser returns the comments of one user.
func (s *Service) ListByUser(ctx context.Context, userID int64, f Filter, page paging.Page) ([]Comment, error) {
	if err := f.validate(); err != nil {
		return nil, err
	}
	if err := s.store.CheckUser(ctx, userID); err != nil {
		return nil, fmt.Errorf("list comments of user: %w", err)
	}
	f.Authors, f.Events = []int64{userID}, nil
	return s.list(ctx, f, page)
}

// Search is the administrator's search over all comments.
func (s *Service) Search(ctx context.Context, f Filter, page paging.Page) ([]Comment, error) {
	if err := f.validate(); err != nil {
		return nil, err
	}
	return s.list(ctx, f, page)
}

func (s *Service) list(ctx context.Context, f Filter, page paging.Page) ([]Comment, error) {
	comments, err := s.store.List(ctx, f, page)
	if err != nil {
		return nil, fmt.Errorf("list comments: %w", err)
	}
	return comments, nil
}
