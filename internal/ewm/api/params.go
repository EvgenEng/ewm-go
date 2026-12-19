package api

import (
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/event"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
	"github.com/EvgenEng/ewm-go/internal/httpx"
)

// pathID reads a positive integer identifier from the URL path.
func pathID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id < 1 {
		return 0, apperr.New(apperr.Invalid, "%s: must be a positive integer", name)
	}
	return id, nil
}

// queryPage reads the "from" and "size" parameters of a list request.
func queryPage(r *http.Request) (paging.Page, error) {
	from, err := queryInt(r, "from", 0)
	if err != nil {
		return paging.Page{}, err
	}
	size, err := queryInt(r, "size", paging.DefaultSize)
	if err != nil {
		return paging.Page{}, err
	}
	return paging.New(from, size)
}

func queryInt(r *http.Request, name string, fallback int) (int, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, apperr.New(apperr.Invalid, "%s: must be an integer", name)
	}
	return n, nil
}

// queryList reads a list given either as a repeated parameter (a=1&a=2) or as
// a comma-separated value (a=1,2). Blank items are dropped.
func queryList(r *http.Request, name string) []string {
	var items []string
	for _, value := range r.URL.Query()[name] {
		for part := range strings.SplitSeq(value, ",") {
			if part = strings.TrimSpace(part); part != "" {
				items = append(items, part)
			}
		}
	}
	return items
}

// queryIDs reads a list of positive integer identifiers.
func queryIDs(r *http.Request, name string) ([]int64, error) {
	var ids []int64
	for _, part := range queryList(r, name) {
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil || id < 1 {
			return nil, apperr.New(apperr.Invalid, "%s: must be a list of positive integers", name)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// queryTime reads an optional date-time parameter; nil means it was absent.
func queryTime(r *http.Request, name string) (*time.Time, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return nil, nil //nolint:nilnil // absence is a valid, distinct answer
	}
	t, err := httpx.ParseTime(name, raw)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// queryBool reads an optional boolean parameter; nil means it was absent.
func queryBool(r *http.Request, name string) (*bool, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return nil, nil //nolint:nilnil // absence is a valid, distinct answer
	}
	b, err := strconv.ParseBool(raw)
	if err != nil {
		return nil, apperr.New(apperr.Invalid, "%s: must be true or false", name)
	}
	return &b, nil
}

// visitOf describes a request for the statistics: the address that was asked
// for and who asked.
func visitOf(r *http.Request) event.Visit {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	return event.Visit{URI: r.URL.Path, IP: ip}
}
