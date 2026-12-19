// Package user is the user registry of the main service.
package user

import (
	"context"
	"fmt"
	"net/mail"
	"strings"
	"unicode/utf8"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
)

// Limits of the user fields.
const (
	minNameLen  = 2
	maxNameLen  = 250
	minEmailLen = 6
	maxEmailLen = 254
	maxLocalLen = 64 // the part of an address before "@"
	maxLabelLen = 63 // one dot-separated part of the domain
)

// User is a registered user of the service.
type User struct {
	ID    int64
	Name  string
	Email string
}

// New validates the data of a new user. The ID is assigned by the store.
func New(name, email string) (User, error) {
	name, email = strings.TrimSpace(name), strings.TrimSpace(email)

	if n := utf8.RuneCountInString(name); n < minNameLen || n > maxNameLen {
		return User{}, apperr.New(apperr.Invalid,
			"name: must be between %d and %d characters", minNameLen, maxNameLen)
	}
	if n := utf8.RuneCountInString(email); n < minEmailLen || n > maxEmailLen {
		return User{}, apperr.New(apperr.Invalid,
			"email: must be between %d and %d characters", minEmailLen, maxEmailLen)
	}
	if !validEmail(email) {
		return User{}, apperr.New(apperr.Invalid, "email: must be a valid email address")
	}
	return User{Name: name, Email: email}, nil
}

// EmailKey is the form of an address in which two addresses that differ only
// in letter case are the same. Stores enforce uniqueness on it.
func EmailKey(email string) string {
	return strings.ToLower(email)
}

// validEmail accepts a bare address (no display name or angle brackets) whose
// parts fit the limits of the mail standards.
func validEmail(s string) bool {
	addr, err := mail.ParseAddress(s)
	if err != nil || addr.Address != s {
		return false
	}
	at := strings.LastIndexByte(s, '@')
	local, domain := s[:at], s[at+1:]
	if len(local) > maxLocalLen || !strings.Contains(domain, ".") {
		return false
	}
	for label := range strings.SplitSeq(domain, ".") {
		if label == "" || len(label) > maxLabelLen {
			return false
		}
	}
	return true
}

// Store persists users.
type Store interface {
	// Add saves u and returns it with its ID. It reports a conflict if the
	// email address is already registered.
	Add(ctx context.Context, u User) (User, error)
	// List returns users ordered by ID. With no ids, every user is a candidate.
	List(ctx context.Context, ids []int64, page paging.Page) ([]User, error)
	// Delete removes a user. It reports a not-found error if there is none.
	Delete(ctx context.Context, id int64) error
}

// Service implements the use cases around users.
type Service struct {
	store Store
}

// NewService returns a Service backed by store.
func NewService(store Store) *Service {
	return &Service{store: store}
}

// Create registers a new user.
func (s *Service) Create(ctx context.Context, name, email string) (User, error) {
	u, err := New(name, email)
	if err != nil {
		return User{}, err
	}
	saved, err := s.store.Add(ctx, u)
	if err != nil {
		return User{}, fmt.Errorf("create user: %w", err)
	}
	return saved, nil
}

// List returns the requested window of users, optionally only those with the
// given IDs.
func (s *Service) List(ctx context.Context, ids []int64, page paging.Page) ([]User, error) {
	users, err := s.store.List(ctx, ids, page)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	return users, nil
}

// Delete removes the user with the given ID.
func (s *Service) Delete(ctx context.Context, id int64) error {
	if err := s.store.Delete(ctx, id); err != nil {
		return fmt.Errorf("delete user: %w", err)
	}
	return nil
}
