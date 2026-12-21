package api_test

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/EvgenEng/ewm-go/internal/ewm/api"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
)

func TestCursorIsPassedToTheService(t *testing.T) {
	f := newFixture(t, fakePinger{})
	token := paging.Cursor{Kind: paging.ByID, ID: 41}.Encode()

	resp := f.do(t, http.MethodGet, "/admin/users?size=5&cursor="+token, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	got := f.users.gotPage
	if got.From != 0 || got.Size != 5 || got.After == nil || got.After.ID != 41 {
		t.Errorf("service saw %+v", got)
	}
}

func TestNextCursorIsOnlyOnFullPages(t *testing.T) {
	f := newFixture(t, fakePinger{}) // the fake returns exactly one user, id 1

	full := f.do(t, http.MethodGet, "/admin/users?size=1", "")
	token := full.Header.Get(api.NextCursorHeader)
	if token == "" {
		t.Fatal("a full page has no next cursor")
	}
	c, err := paging.Decode(token, paging.ByID)
	if err != nil || c.ID != 1 {
		t.Errorf("cursor = %+v, %v", c, err)
	}
	short := f.do(t, http.MethodGet, "/admin/users?size=2", "")
	if v := short.Header.Get(api.NextCursorHeader); v != "" {
		t.Errorf("a short page has the next cursor %q", v)
	}
}

func TestBadCursorsAreRefused(t *testing.T) {
	f := newFixture(t, fakePinger{})
	id := paging.Cursor{Kind: paging.ByID, ID: 3}.Encode()
	for name, path := range map[string]string{
		"garbage":                    "/admin/users?cursor=zzz",
		"with from":                  "/admin/users?from=1&cursor=" + id,
		"foreign list":               "/admin/users?cursor=" + url.QueryEscape(paging.Cursor{Kind: paging.ByDate, ID: 3}.Encode()),
		"size too big":               "/admin/users?size=5000&cursor=" + id,
		"list without any":           "/events?cursor=" + id,
		"comments with an id cursor": "/admin/comments?cursor=" + id,
	} {
		t.Run(name, func(t *testing.T) {
			if resp := f.do(t, http.MethodGet, path, ""); resp.StatusCode != http.StatusBadRequest {
				t.Errorf("GET %s = %d, want 400", path, resp.StatusCode)
			}
		})
	}
}

// pageThrough follows X-Next-Cursor until it is gone and returns the IDs.
func pageThrough(t *testing.T, f *fixture, path string, size int) []int64 {
	t.Helper()
	var ids []int64
	next := ""
	for range 50 {
		target := fmt.Sprintf("%s?size=%d", path, size)
		if next != "" {
			target += "&cursor=" + next
		}
		resp := f.do(t, http.MethodGet, target, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %d", target, resp.StatusCode)
		}
		for _, item := range decode[[]map[string]any](t, resp) {
			ids = append(ids, idOf(t, item))
		}
		if next = resp.Header.Get(api.NextCursorHeader); next == "" {
			return ids
		}
	}
	t.Fatal("the list does not end")
	return nil
}

func TestEndToEndCursorPaging(t *testing.T) {
	f := newE2E(t)
	var userIDs, catIDs []int64
	for i := range 5 {
		u := f.expect(t, http.StatusCreated, http.MethodPost, "/admin/users",
			fmt.Sprintf(`{"name":"Пользователь %d","email":"u%d@example.com"}`, i, i))
		userIDs = append(userIDs, idOf(t, u))
		c := f.expect(t, http.StatusCreated, http.MethodPost, "/admin/categories", fmt.Sprintf(`{"name":"Категория %d"}`, i))
		catIDs = append(catIDs, idOf(t, c))
	}
	for _, tt := range []struct {
		path string
		want []int64
		size int
	}{
		{"/admin/users", userIDs, 2},
		{"/admin/users", userIDs, 5}, // a full last page ends with one empty page
		{"/admin/users", userIDs, 100},
		{"/categories", catIDs, 3},
	} {
		if got := pageThrough(t, f, tt.path, tt.size); fmt.Sprint(got) != fmt.Sprint(tt.want) {
			t.Errorf("%s, size %d: got %v, want %v", tt.path, tt.size, got, tt.want)
		}
	}
	// the old parameters still work next to the new ones
	list := f.do(t, http.MethodGet, "/admin/users?from=3&size=5", "")
	if got := decode[[]map[string]any](t, list); len(got) != 2 {
		t.Errorf("from=3 returned %d users, want 2", len(got))
	}
}

func TestCommentListsContinueByTimeAndID(t *testing.T) {
	f := newFixture(t, fakePinger{})
	resp := f.do(t, http.MethodGet, "/events/4/comments?size=1", "")
	token := resp.Header.Get(api.NextCursorHeader)
	c, err := paging.Decode(token, paging.ByCreated)
	if err != nil || c.ID != sampleComment().ID || !c.At.Equal(sampleComment().Created) {
		t.Fatalf("cursor = %+v, %v", c, err)
	}
	if resp := f.do(t, http.MethodGet, "/events/4/comments?size=1&cursor="+token, ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if after := f.comments.page.After; after == nil || *after != c {
		t.Errorf("service saw %+v, want %+v", after, c)
	}
}

func TestPublicEventCursorFollowsTheSort(t *testing.T) {
	f := newFixture(t, fakePinger{})
	for sortName, kind := range map[string]paging.Kind{"": paging.ByDate, "EVENT_DATE": paging.ByDate, "VIEWS": paging.ByViews} {
		path := "/events?size=1&sort=" + sortName
		resp := f.do(t, http.MethodGet, path, "")
		c, err := paging.Decode(resp.Header.Get(api.NextCursorHeader), kind)
		if err != nil || c.ID != 3 || c.At.IsZero() || (kind == paging.ByViews && c.Views != 4) {
			t.Fatalf("sort %q: cursor = %+v, %v", sortName, c, err)
		}
		// the token continues the same list...
		if resp := f.do(t, http.MethodGet, path+"&cursor="+resp.Header.Get(api.NextCursorHeader), ""); resp.StatusCode != http.StatusOK {
			t.Errorf("sort %q: continuing = %d", sortName, resp.StatusCode)
		}
		if after := f.events.page.After; after == nil || *after != c {
			t.Errorf("sort %q: service saw %+v, want %+v", sortName, after, c)
		}
	}
	// ...and only that one
	token := paging.Cursor{Kind: paging.ByDate, ID: 3, At: time.Unix(0, 0)}.Encode()
	if resp := f.do(t, http.MethodGet, "/events?sort=VIEWS&cursor="+token, ""); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("a date cursor in a views list = %d, want 400", resp.StatusCode)
	}
}
