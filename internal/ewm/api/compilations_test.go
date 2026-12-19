package api_test

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/compilation"
	"github.com/EvgenEng/ewm-go/internal/ewm/event"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
)

type fakeCompilations struct {
	err     error
	input   compilation.NewInput
	patch   compilation.Patch
	id      int64
	pinned  *bool
	page    paging.Page
	deleted int64
}

func sampleCompilation() compilation.Compilation {
	e := sampleEvent()
	e.Views = 4
	return compilation.Compilation{ID: 2, Title: "Летние концерты", Pinned: true, Events: []event.Event{e}}
}

func (f *fakeCompilations) Create(_ context.Context, in compilation.NewInput) (compilation.Compilation, error) {
	f.input = in
	return sampleCompilation(), f.err
}

func (f *fakeCompilations) Update(_ context.Context, id int64, p compilation.Patch) (compilation.Compilation, error) {
	f.id, f.patch = id, p
	return sampleCompilation(), f.err
}

func (f *fakeCompilations) Delete(_ context.Context, id int64) error {
	f.deleted = id
	return f.err
}

func (f *fakeCompilations) Get(_ context.Context, id int64) (compilation.Compilation, error) {
	f.id = id
	return sampleCompilation(), f.err
}

func (f *fakeCompilations) List(_ context.Context, pinned *bool, page paging.Page) ([]compilation.Compilation, error) {
	f.pinned, f.page = pinned, page
	return []compilation.Compilation{sampleCompilation(), {ID: 3, Title: "Пустая"}}, f.err
}

func TestCreateCompilation(t *testing.T) {
	f := newFixture(t, fakePinger{})
	resp := f.do(t, http.MethodPost, "/admin/compilations", `{"title":"Летние концерты","pinned":true,"events":[1,2]}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want 201", resp.StatusCode)
	}
	body := decode[map[string]any](t, resp)
	events, _ := body["events"].([]any)
	if body["id"] != float64(2) || body["pinned"] != true || len(events) != 1 {
		t.Errorf("body = %v", body)
	}
	if ev, _ := events[0].(map[string]any); ev["views"] != float64(4) || ev["title"] != "Концерт" {
		t.Errorf("event = %v", events[0])
	}
	in := f.compilations.input
	if in.Title != "Летние концерты" || !in.Pinned || !slices.Equal(in.EventIDs, []int64{1, 2}) {
		t.Errorf("service saw %+v", in)
	}

	for name, body := range map[string]string{
		"not json": `{`, "unknown field": `{"title":"x","color":"red"}`, "wrong type": `{"title":"x","events":"1"}`,
	} {
		if resp := f.do(t, http.MethodPost, "/admin/compilations", body); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", name, resp.StatusCode)
		}
	}
}

func TestUpdateCompilation(t *testing.T) {
	f := newFixture(t, fakePinger{})
	resp := f.do(t, http.MethodPatch, "/admin/compilations/2", `{"title":"Новое","events":[]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	p := f.compilations.patch
	if f.compilations.id != 2 || p.Title == nil || *p.Title != "Новое" || p.Pinned != nil || p.EventIDs == nil || len(*p.EventIDs) != 0 {
		t.Errorf("service saw id=%d patch=%+v", f.compilations.id, p)
	}
	f.do(t, http.MethodPatch, "/admin/compilations/2", `{"pinned":false}`)
	p = f.compilations.patch
	if p.Pinned == nil || *p.Pinned || p.Title != nil || p.EventIDs != nil {
		t.Errorf("patch = %+v", p)
	}
	if resp := f.do(t, http.MethodPatch, "/admin/compilations/x", `{}`); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("bad id: status = %d", resp.StatusCode)
	}
}

func TestDeleteAndGetCompilation(t *testing.T) {
	f := newFixture(t, fakePinger{})
	if resp := f.do(t, http.MethodDelete, "/admin/compilations/2", ""); resp.StatusCode != http.StatusNoContent || f.compilations.deleted != 2 {
		t.Errorf("delete: status = %d, deleted = %d", resp.StatusCode, f.compilations.deleted)
	}
	resp := f.do(t, http.MethodGet, "/compilations/2", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get: status = %d", resp.StatusCode)
	}
	if body := decode[map[string]any](t, resp); body["title"] != "Летние концерты" {
		t.Errorf("body = %v", body)
	}
	for _, path := range []string{"/compilations/0", "/admin/compilations/-1"} {
		method := http.MethodGet
		if path[1] == 'a' {
			method = http.MethodDelete
		}
		if resp := f.do(t, method, path, ""); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", path, resp.StatusCode)
		}
	}
}

func TestListCompilations(t *testing.T) {
	f := newFixture(t, fakePinger{})
	resp := f.do(t, http.MethodGet, "/compilations?pinned=true&from=1&size=5", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	list := decode[[]map[string]any](t, resp)
	if len(list) != 2 {
		t.Fatalf("list = %v", list)
	}
	if empty, ok := list[1]["events"].([]any); !ok || len(empty) != 0 {
		t.Errorf("an empty compilation must show [] events, got %v", list[1]["events"])
	}
	if f.compilations.pinned == nil || !*f.compilations.pinned || f.compilations.page != (paging.Page{From: 1, Size: 5}) {
		t.Errorf("service saw pinned=%v page=%+v", f.compilations.pinned, f.compilations.page)
	}
	f.do(t, http.MethodGet, "/compilations", "")
	if f.compilations.pinned != nil {
		t.Error("pinned must be absent by default")
	}
	for _, q := range []string{"pinned=maybe", "size=0", "from=-1"} {
		if resp := f.do(t, http.MethodGet, "/compilations?"+q, ""); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", q, resp.StatusCode)
		}
	}
}

func TestCompilationErrorsAreMapped(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want int
	}{
		{apperr.New(apperr.Invalid, "x"), http.StatusBadRequest},
		{apperr.New(apperr.NotFound, "x"), http.StatusNotFound},
		{apperr.New(apperr.Conflict, "x"), http.StatusConflict},
	} {
		f := newFixture(t, fakePinger{})
		f.compilations.err = tt.err
		for _, req := range []struct{ method, path, body string }{
			{http.MethodPost, "/admin/compilations", `{"title":"x"}`},
			{http.MethodPatch, "/admin/compilations/2", `{}`},
			{http.MethodDelete, "/admin/compilations/2", ""},
			{http.MethodGet, "/compilations", ""},
			{http.MethodGet, "/compilations/2", ""},
		} {
			if resp := f.do(t, req.method, req.path, req.body); resp.StatusCode != tt.want {
				t.Errorf("%s %s with %v: status = %d, want %d", req.method, req.path, tt.err, resp.StatusCode, tt.want)
			}
		}
	}
}
