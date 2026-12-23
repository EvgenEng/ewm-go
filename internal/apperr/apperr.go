// Package apperr classifies the errors that services report to their clients.
//
// A domain package returns an error of one of these kinds, and the HTTP layer
// turns the kind into a status code without knowing anything about the domain.
package apperr

import (
	"errors"
	"fmt"
)

// Kind says why an operation was refused.
type Kind int

// The kinds of refusal.
const (
	// Invalid: the request is malformed or violates a validation rule.
	Invalid Kind = iota + 1
	// NotFound: the requested object does not exist.
	NotFound
	// Conflict: the request is valid but contradicts the current state, for
	// example a duplicate or an object that other objects still refer to.
	Conflict
	// Unauthorized: the request has no valid credentials.
	Unauthorized
	// Forbidden: the caller is known but may not do this.
	Forbidden
)

func (k Kind) String() string {
	switch k {
	case Invalid:
		return "invalid"
	case NotFound:
		return "not found"
	case Conflict:
		return "conflict"
	case Unauthorized:
		return "unauthorized"
	case Forbidden:
		return "forbidden"
	default:
		return "unknown"
	}
}

// Error is an error of a known Kind. Its message is safe to show to clients.
type Error struct {
	Kind Kind
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

// New returns an error of the given kind with a formatted message.
func New(kind Kind, format string, args ...any) error {
	return &Error{Kind: kind, Msg: fmt.Sprintf(format, args...)}
}

// KindOf reports the kind of err, looking through wrapping. ok is false for
// errors that are not classified; those are the service's own failures.
func KindOf(err error) (kind Kind, ok bool) {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind, true
	}
	return 0, false
}

// Message returns the client-safe message of err, or ok == false when err is
// not classified and must not be shown.
func Message(err error) (msg string, ok bool) {
	var e *Error
	if errors.As(err, &e) {
		return e.Msg, true
	}
	return "", false
}
