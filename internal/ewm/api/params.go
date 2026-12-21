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

// NextCursorHeader carries the token of the next page of a list that is read
// with a cursor. A page with fewer items than asked for is the last one, and
// the header is absent.
const NextCursorHeader = "X-Next-Cursor"

// queryPage reads the paging parameters of a list that is ordered as kind:
// "size", and either "from" or "cursor".
func queryPage(r *http.Request, kind paging.Kind) (paging.Page, error) { //nolint:unparam // the lists ordered by time and by views follow
	token := r.URL.Query().Get("cursor")
	if token == "" {
		return queryOffsetPage(r)
	}
	if r.URL.Query().Has("from") {
		return paging.Page{}, apperr.New(apperr.Invalid, "cursor: cannot be combined with from")
	}
	size, err := queryInt(r, "size", paging.DefaultSize)
	if err != nil {
		return paging.Page{}, err
	}
	after, err := paging.Decode(token, kind)
	if err != nil {
		return paging.Page{}, err
	}
	return paging.After(after, size)
}

// queryOffsetPage reads "from" and "size" of a list that has no cursors.
func queryOffsetPage(r *http.Request) (paging.Page, error) {
	if r.URL.Query().Has("cursor") {
		return paging.Page{}, apperr.New(apperr.Invalid, "cursor: is not supported by this list")
	}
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

func idCursor(id int64) paging.Cursor { return paging.Cursor{Kind: paging.ByID, ID: id} }

// setNextCursor tells where the next page of a list starts. A page that is
// full may have more items behind it; a short one is the end of the list.
func setNextCursor[T any](w http.ResponseWriter, page paging.Page, items []T, cursorOf func(T) paging.Cursor) {
	if len(items) == 0 || len(items) < page.Size {
		return
	}
	w.Header().Set(NextCursorHeader, cursorOf(items[len(items)-1]).Encode())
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
