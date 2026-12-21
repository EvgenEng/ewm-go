// Package paging describes how list endpoints are paged: by the "from" and
// "size" parameters, or by "cursor" and "size" (keyset paging).
package paging

import (
	"encoding/base64"
	"encoding/json"
	"time"

	"github.com/EvgenEng/ewm-go/internal/apperr"
)

// Page sizes accepted by the list endpoints.
const (
	DefaultSize = 10
	MaxSize     = 1000
)

// Page selects a window of a list: From items are skipped, then at most Size
// items are returned. With After set, the items that follow it in the order of
// the list are returned instead and From is zero.
type Page struct {
	From  int
	Size  int
	After *Cursor
}

// New validates the window.
func New(from, size int) (Page, error) {
	switch {
	case from < 0:
		return Page{}, apperr.New(apperr.Invalid, "from: must not be negative")
	case size < 1 || size > MaxSize:
		return Page{}, apperr.New(apperr.Invalid, "size: must be between 1 and %d", MaxSize)
	}
	return Page{From: from, Size: size}, nil
}

// After validates a window that starts after the position c.
func After(c Cursor, size int) (Page, error) {
	p, err := New(0, size)
	if err != nil {
		return Page{}, err
	}
	p.After = &c
	return p, nil
}

// Kind names the order of a list, so that a position taken from one list is
// not used in another.
type Kind string

// The orders of the lists.
const (
	// ByID is the order of identifiers.
	ByID Kind = "id"
	// ByCreated is the order of creation time, then identifier.
	ByCreated Kind = "created"
	// ByDate is the order of event date, then identifier.
	ByDate Kind = "date"
	// ByViews is the most viewed first, then by event date and identifier.
	ByViews Kind = "views"
)

// Cursor is the position of the last item of a page: everything the keyset
// order puts after it is the next page.
type Cursor struct {
	Kind  Kind
	ID    int64
	At    time.Time // creation time or event date, by Kind
	Views int64
}

type wire struct {
	Kind  Kind   `json:"k"`
	ID    int64  `json:"i"`
	At    *int64 `json:"t,omitempty"` // Unix microseconds
	Views *int64 `json:"v,omitempty"`
}

// Encode writes c as an opaque URL-safe token.
func (c Cursor) Encode() string {
	w := wire{Kind: c.Kind, ID: c.ID}
	if c.Kind != ByID {
		t := c.At.UnixMicro()
		w.At = &t
	}
	if c.Kind == ByViews {
		w.Views = &c.Views
	}
	raw, _ := json.Marshal(w) // a struct of plain fields cannot fail
	return base64.RawURLEncoding.EncodeToString(raw)
}

// Decode reads a token written by Encode for a list of the given kind.
func Decode(token string, kind Kind) (Cursor, error) {
	bad := func() (Cursor, error) {
		return Cursor{}, apperr.New(apperr.Invalid, "cursor: is not valid for this list")
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return bad()
	}
	var w wire
	if err := json.Unmarshal(raw, &w); err != nil || w.Kind != kind || w.ID < 1 {
		return bad()
	}
	c := Cursor{Kind: kind, ID: w.ID}
	if kind != ByID {
		if w.At == nil {
			return bad()
		}
		c.At = time.UnixMicro(*w.At).UTC()
	}
	if kind == ByViews {
		if w.Views == nil {
			return bad()
		}
		c.Views = *w.Views
	}
	return c, nil
}

// AfterID is the identifier after which the list continues, or nil.
func (p Page) AfterID() *int64 {
	if p.After == nil {
		return nil
	}
	return &p.After.ID
}

// AfterAt is the time after which the list continues, or nil.
func (p Page) AfterAt() *time.Time {
	if p.After == nil {
		return nil
	}
	return &p.After.At
}

// AfterViews is the number of views after which the list continues, or nil.
func (p Page) AfterViews() *int64 {
	if p.After == nil {
		return nil
	}
	return &p.After.Views
}
