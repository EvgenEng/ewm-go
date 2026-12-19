package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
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

// queryIDs reads a list of identifiers given either as a repeated parameter
// (ids=1&ids=2) or as a comma-separated value (ids=1,2).
func queryIDs(r *http.Request, name string) ([]int64, error) {
	var ids []int64
	for _, value := range r.URL.Query()[name] {
		for part := range strings.SplitSeq(value, ",") {
			if part = strings.TrimSpace(part); part == "" {
				continue
			}
			id, err := strconv.ParseInt(part, 10, 64)
			if err != nil || id < 1 {
				return nil, apperr.New(apperr.Invalid, "%s: must be a list of positive integers", name)
			}
			ids = append(ids, id)
		}
	}
	return ids, nil
}
