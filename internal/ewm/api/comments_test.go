package api_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/comment"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
)

type fakeComments struct {
	err error

	userID, eventID, id int64
	message             string
	filter              comment.Filter
	page                paging.Page
	deleted             int64
}

func sampleComment() comment.Comment {
	return comment.Comment{
		ID: 9, Event: 4, Author: comment.Author{ID: 7, Name: "Иван"}, Message: "Отлично",
		Created: time.Date(2026, 12, 19, 15, 53, 47, 0, time.UTC),
	}
}

func (f *fakeComments) Create(_ context.Context, userID, eventID int64, message string) (comment.Comment, error) {
	f.userID, f.eventID, f.message = userID, eventID, message
	return sampleComment(), f.err
}

func (f *fakeComments) Edit(_ context.Context, userID, id int64, message string) (comment.Comment, error) {
	f.userID, f.id, f.message = userID, id, message
	return sampleComment(), f.err
}

func (f *fakeComments) DeleteOwn(_ context.Context, userID, id int64) error {
	f.userID, f.deleted = userID, id
	return f.err
}

func (f *fakeComments) Delete(_ context.Context, id int64) error {
	f.deleted = id
	return f.err
}

func (f *fakeComments) ListByEvent(_ context.Context, eventID int64, flt comment.Filter, page paging.Page) ([]comment.Comment, error) {
	f.eventID, f.filter, f.page = eventID, flt, page
	return []comment.Comment{sampleComment()}, f.err
}

func (f *fakeComments) ListByUser(_ context.Context, userID int64, flt comment.Filter, page paging.Page) ([]comment.Comment, error) {
	f.userID, f.filter, f.page = userID, flt, page
	return []comment.Comment{sampleComment()}, f.err
}

func (f *fakeComments) Search(_ context.Context, flt comment.Filter, page paging.Page) ([]comment.Comment, error) {
	f.filter, f.page = flt, page
	return []comment.Comment{sampleComment()}, f.err
}

func TestCreateAndEditComment(t *testing.T) {
	f := newFixture(t, fakePinger{})
	resp := f.do(t, http.MethodPost, "/users/7/events/4/comments", `{"message":"Отлично"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want 201", resp.StatusCode)
	}
	body := decode[map[string]any](t, resp)
	if body["id"] != float64(9) || body["event"] != float64(4) || body["message"] != "Отлично" ||
		body["created"] != "2026-12-19 15:53:47" {
		t.Errorf("body = %v", body)
	}
	if author, _ := body["author"].(map[string]any); author["name"] != "Иван" {
		t.Errorf("author = %v", body["author"])
	}
	if f.comments.userID != 7 || f.comments.eventID != 4 || f.comments.message != "Отлично" {
		t.Errorf("service saw %+v", f.comments)
	}

	if resp := f.do(t, http.MethodPatch, "/users/7/comments/9", `{"message":"Лучше"}`); resp.StatusCode != http.StatusOK {
		t.Errorf("edit: status = %d", resp.StatusCode)
	}
	if f.comments.id != 9 || f.comments.message != "Лучше" {
		t.Errorf("service saw %+v", f.comments)
	}

	for _, req := range []struct{ method, path, body string }{
		{http.MethodPost, "/users/7/events/4/comments", `{`},
		{http.MethodPost, "/users/7/events/4/comments", `{"text":"x"}`},
		{http.MethodPost, "/users/x/events/4/comments", `{"message":"abc"}`},
		{http.MethodPatch, "/users/7/comments/0", `{"message":"abc"}`},
		{http.MethodPatch, "/users/7/comments/9", `[]`},
	} {
		if resp := f.do(t, req.method, req.path, req.body); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s %s %s: status = %d, want 400", req.method, req.path, req.body, resp.StatusCode)
		}
	}
}

func TestDeleteComments(t *testing.T) {
	f := newFixture(t, fakePinger{})
	if resp := f.do(t, http.MethodDelete, "/users/7/comments/9", ""); resp.StatusCode != http.StatusNoContent || f.comments.userID != 7 || f.comments.deleted != 9 {
		t.Errorf("own: status = %d, %+v", resp.StatusCode, f.comments)
	}
	f.comments.deleted = 0
	if resp := f.do(t, http.MethodDelete, "/admin/comments/5", ""); resp.StatusCode != http.StatusNoContent || f.comments.deleted != 5 {
		t.Errorf("admin: status = %d, deleted = %d", resp.StatusCode, f.comments.deleted)
	}
	for _, path := range []string{"/users/7/comments/x", "/admin/comments/0"} {
		if resp := f.do(t, http.MethodDelete, path, ""); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", path, resp.StatusCode)
		}
	}
}

func TestListComments(t *testing.T) {
	f := newFixture(t, fakePinger{})
	const times = "rangeStart=2026-01-01%2000:00:00&rangeEnd=2026-12-31%2000:00:00&from=2&size=3"

	for _, path := range []string{"/events/4/comments?" + times, "/users/7/comments?" + times, "/admin/comments?" + times} {
		resp := f.do(t, http.MethodGet, path, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status = %d", path, resp.StatusCode)
		}
		if list := decode[[]map[string]any](t, resp); len(list) != 1 || list[0]["message"] != "Отлично" {
			t.Errorf("%s: list = %v", path, list)
		}
		if f.comments.filter.RangeStart == nil || f.comments.filter.RangeEnd == nil || f.comments.page != (paging.Page{From: 2, Size: 3}) {
			t.Errorf("%s: filter = %+v, page = %+v", path, f.comments.filter, f.comments.page)
		}
	}
	if f.comments.eventID != 4 || f.comments.userID != 7 {
		t.Errorf("service saw event=%d user=%d", f.comments.eventID, f.comments.userID)
	}

	f.do(t, http.MethodGet, "/admin/comments?users=1,2&events=3", "")
	if len(f.comments.filter.Authors) != 2 || len(f.comments.filter.Events) != 1 {
		t.Errorf("filter = %+v", f.comments.filter)
	}
	for _, path := range []string{
		"/events/4/comments?rangeStart=вчера", "/events/x/comments", "/users/0/comments", "/admin/comments?users=a",
		"/admin/comments?events=0", "/admin/comments?size=0", "/users/7/comments?rangeEnd=2026",
	} {
		if resp := f.do(t, http.MethodGet, path, ""); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", path, resp.StatusCode)
		}
	}
}

func TestCommentErrorsAreMapped(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want int
	}{
		{apperr.New(apperr.Invalid, "x"), http.StatusBadRequest},
		{apperr.New(apperr.NotFound, "x"), http.StatusNotFound},
		{apperr.New(apperr.Conflict, "x"), http.StatusConflict},
	} {
		f := newFixture(t, fakePinger{})
		f.comments.err = tt.err
		for _, req := range []struct{ method, path, body string }{
			{http.MethodPost, "/users/7/events/4/comments", `{"message":"abc"}`},
			{http.MethodPatch, "/users/7/comments/9", `{"message":"abc"}`},
			{http.MethodDelete, "/users/7/comments/9", ""},
			{http.MethodDelete, "/admin/comments/9", ""},
			{http.MethodGet, "/events/4/comments", ""},
			{http.MethodGet, "/users/7/comments", ""},
			{http.MethodGet, "/admin/comments", ""},
		} {
			if resp := f.do(t, req.method, req.path, req.body); resp.StatusCode != tt.want {
				t.Errorf("%s %s with %v: status = %d, want %d", req.method, req.path, tt.err, resp.StatusCode, tt.want)
			}
		}
	}
}
