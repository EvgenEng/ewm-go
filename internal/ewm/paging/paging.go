// Package paging describes the "from" and "size" parameters of list endpoints.
package paging

import "github.com/EvgenEng/ewm-go/internal/apperr"

// Page sizes accepted by the list endpoints.
const (
	DefaultSize = 10
	MaxSize     = 1000
)

// Page selects a window of a list: From items are skipped, then at most Size
// items are returned.
type Page struct {
	From int
	Size int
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
