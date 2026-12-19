// Package httpx holds the HTTP plumbing shared by the EWM services: the error
// contract, JSON helpers, middleware and graceful server shutdown.
package httpx

import (
	"net/http"
	"strings"
	"time"

	"github.com/EvgenEng/ewm-go/internal/apperr"
)

// TimeLayout is the date-time format used on the wire by every EWM endpoint.
const TimeLayout = "2006-01-02 15:04:05"

// APIError is the error body defined by the EWM OpenAPI specifications.
type APIError struct {
	Errors    []string `json:"errors,omitempty"`
	Status    string   `json:"status"`
	Reason    string   `json:"reason"`
	Message   string   `json:"message"`
	Timestamp string   `json:"timestamp"`
}

func newAPIError(status int, reason, message string, now time.Time) APIError {
	return APIError{
		Status:    strings.ToUpper(strings.ReplaceAll(http.StatusText(status), " ", "_")),
		Reason:    reason,
		Message:   message,
		Timestamp: now.UTC().Format(TimeLayout),
	}
}

// ParseTime reads a date-time in TimeLayout, taken to be UTC, from the named
// request field.
func ParseTime(field, raw string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, apperr.New(apperr.Invalid, "%s: is required", field)
	}
	t, err := time.ParseInLocation(TimeLayout, raw, time.UTC)
	if err != nil {
		return time.Time{}, apperr.New(apperr.Invalid, `%s: must have the format "yyyy-MM-dd HH:mm:ss"`, field)
	}
	return t, nil
}

// FormatTime writes t in TimeLayout, in UTC.
func FormatTime(t time.Time) string {
	return t.UTC().Format(TimeLayout)
}
