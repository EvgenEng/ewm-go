// Package category holds the event categories of the main service.
package category

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
)

const maxNameLen = 50

// Category groups events, for example "Концерты".
type Category struct {
	ID   int64
	Name string
}

// New validates the data of a category. The ID is assigned by the store.
func New(name string) (Category, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > maxNameLen {
		return Category{}, apperr.New(apperr.Invalid, "name: must be between 1 and %d characters", maxNameLen)
	}
	return Category{Name: name}, nil
}

// NameKey is the form of a name in which two names that differ only in letter
// case are the same. Stores enforce uniqueness on it.
func NameKey(name string) string {
	return strings.ToLower(name)
}

// Store persists categories.
type Store interface {
	// Add saves c and returns it with its ID. It reports a conflict if the
	// name is taken.
	Add(ctx context.Context, c Category) (Category, error)
	// Update renames the category c.ID. It reports a not-found error if there
	// is none and a conflict if another category has the name.
	Update(ctx context.Context, c Category) (Category, error)
	// Delete removes a category. It reports a not-found error if there is none
	// and a conflict if events still refer to it.
	Delete(ctx context.Context, id int64) error
	// Get returns one category, or a not-found error.
	Get(ctx context.Context, id int64) (Category, error)
	// List returns categories ordered by ID.
	List(ctx context.Context, page paging.Page) ([]Category, error)
}

// Service implements the use cases around categories.
type Service struct {
	store Store
}

// NewService returns a Service backed by store.
func NewService(store Store) *Service {
	return &Service{store: store}
}

// Create adds a category.
func (s *Service) Create(ctx context.Context, name string) (Category, error) {
	c, err := New(name)
	if err != nil {
		return Category{}, err
	}
	saved, err := s.store.Add(ctx, c)
	if err != nil {
		return Category{}, fmt.Errorf("create category: %w", err)
	}
	return saved, nil
}

// Rename changes the name of a category.
func (s *Service) Rename(ctx context.Context, id int64, name string) (Category, error) {
	c, err := New(name)
	if err != nil {
		return Category{}, err
	}
	c.ID = id
	saved, err := s.store.Update(ctx, c)
	if err != nil {
		return Category{}, fmt.Errorf("rename category: %w", err)
	}
	return saved, nil
}

// Delete removes a category that no event refers to.
func (s *Service) Delete(ctx context.Context, id int64) error {
	if err := s.store.Delete(ctx, id); err != nil {
		return fmt.Errorf("delete category: %w", err)
	}
	return nil
}

// Get returns the category with the given ID.
func (s *Service) Get(ctx context.Context, id int64) (Category, error) {
	c, err := s.store.Get(ctx, id)
	if err != nil {
		return Category{}, fmt.Errorf("get category: %w", err)
	}
	return c, nil
}

// List returns the requested window of categories.
func (s *Service) List(ctx context.Context, page paging.Page) ([]Category, error) {
	cats, err := s.store.List(ctx, page)
	if err != nil {
		return nil, fmt.Errorf("list categories: %w", err)
	}
	return cats, nil
}
