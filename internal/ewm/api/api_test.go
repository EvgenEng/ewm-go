package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/api"
	"github.com/EvgenEng/ewm-go/internal/ewm/category"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
	"github.com/EvgenEng/ewm-go/internal/ewm/user"
	"github.com/EvgenEng/ewm-go/internal/openapitest"
)

type fakeUsers struct {
	err     error
	created [2]string
	gotIDs  []int64
	gotPage paging.Page
	deleted int64
}

func (f *fakeUsers) Create(_ context.Context, name, email string) (user.User, error) {
	f.created = [2]string{name, email}
	return user.User{ID: 7, Name: name, Email: email}, f.err
}

func (f *fakeUsers) List(_ context.Context, ids []int64, page paging.Page) ([]user.User, error) {
	f.gotIDs, f.gotPage = ids, page
	return []user.User{{ID: 1, Name: "Иван", Email: "ivan@example.com"}}, f.err
}

func (f *fakeUsers) Delete(_ context.Context, id int64) error {
	f.deleted = id
	return f.err
}

type fakeCategories struct {
	err     error
	renamed category.Category
	gotPage paging.Page
	deleted int64
}

func (f *fakeCategories) Create(_ context.Context, name string) (category.Category, error) {
	return category.Category{ID: 3, Name: name}, f.err
}

func (f *fakeCategories) Rename(_ context.Context, id int64, name string) (category.Category, error) {
	f.renamed = category.Category{ID: id, Name: name}
	return f.renamed, f.err
}

func (f *fakeCategories) Delete(_ context.Context, id int64) error {
	f.deleted = id
	return f.err
}

func (f *fakeCategories) Get(_ context.Context, id int64) (category.Category, error) {
	return category.Category{ID: id, Name: "Концерты"}, f.err
}

func (f *fakeCategories) List(_ context.Context, page paging.Page) ([]category.Category, error) {
	f.gotPage = page
	return []category.Category{{ID: 1, Name: "Концерты"}}, f.err
}

type fakePinger struct{ err error }

func (p fakePinger) Ping(context.Context) error { return p.err }

type fixture struct {
	srv          *httptest.Server
	users        *fakeUsers
	categories   *fakeCategories
	events       *fakeEvents
	requests     *fakeRequests
	compilations *fakeCompilations
	comments     *fakeComments
	statsURL     string
	// syncViews copies the views from stats-service, as the background job does.
	syncViews func(t *testing.T)
}

func newFixture(t *testing.T, db api.Pinger) *fixture {
	t.Helper()
	f := &fixture{users: &fakeUsers{}, categories: &fakeCategories{}, events: &fakeEvents{}, requests: &fakeRequests{}, compilations: &fakeCompilations{}, comments: &fakeComments{}}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	f.srv = httptest.NewServer(api.New(f.users, f.categories, f.events, f.requests, f.compilations, f.comments, db, log))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fixture) do(t *testing.T, method, path, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, f.srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func decode[T any](t *testing.T, resp *http.Response) T {
	t.Helper()
	var v T
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	return v
}

func TestCreateUser(t *testing.T) {
	f := newFixture(t, fakePinger{})
	resp := f.do(t, http.MethodPost, "/admin/users", `{"name":"Иван Петров","email":"ivan@example.com"}`)

	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want 201", resp.StatusCode)
	}
	got := decode[map[string]any](t, resp)
	want := map[string]any{"id": float64(7), "name": "Иван Петров", "email": "ivan@example.com"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("body = %v, want %v", got, want)
	}
	if f.users.created != [2]string{"Иван Петров", "ivan@example.com"} {
		t.Errorf("service saw %v", f.users.created)
	}
}

func TestListUsers(t *testing.T) {
	const base = "/admin/users"
	tests := []struct {
		name, query string
		wantIDs     []int64
		wantPage    paging.Page
	}{
		{"defaults", "", nil, paging.Page{From: 0, Size: 10}},
		{"window", "?from=20&size=5", nil, paging.Page{From: 20, Size: 5}},
		{"repeated ids", "?ids=1&ids=2", []int64{1, 2}, paging.Page{Size: 10}},
		{"comma separated ids", "?ids=3,4", []int64{3, 4}, paging.Page{Size: 10}},
		{"blank ids are ignored", "?ids=,5,", []int64{5}, paging.Page{Size: 10}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, fakePinger{})
			resp := f.do(t, http.MethodGet, base+tt.query, "")
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d", resp.StatusCode)
			}
			if !reflect.DeepEqual(f.users.gotIDs, tt.wantIDs) || f.users.gotPage != tt.wantPage {
				t.Errorf("service saw ids=%v page=%+v", f.users.gotIDs, f.users.gotPage)
			}
			users := decode[[]map[string]any](t, resp)
			if len(users) != 1 || users[0]["email"] != "ivan@example.com" {
				t.Errorf("body = %v", users)
			}
		})
	}
}

func TestListRejectsBadParameters(t *testing.T) {
	for _, path := range []string{
		"/admin/users?from=-1",
		"/admin/users?from=abc",
		"/admin/users?size=0",
		"/admin/users?size=5000",
		"/admin/users?ids=abc",
		"/admin/users?ids=0",
		"/admin/users?ids=1,-2",
		"/categories?from=-1",
		"/categories?size=x",
	} {
		t.Run(path, func(t *testing.T) {
			resp := newFixture(t, fakePinger{}).do(t, http.MethodGet, path, "")
			if resp.StatusCode != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", resp.StatusCode)
			}
		})
	}
}

func TestDeleteUser(t *testing.T) {
	f := newFixture(t, fakePinger{})
	resp := f.do(t, http.MethodDelete, "/admin/users/12", "")

	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", resp.StatusCode)
	}
	if body, _ := io.ReadAll(resp.Body); len(body) != 0 {
		t.Errorf("204 response has a body: %q", body)
	}
	if f.users.deleted != 12 {
		t.Errorf("deleted id = %d", f.users.deleted)
	}
}

func TestPathIDsAreValidated(t *testing.T) {
	for _, path := range []string{"/admin/users/abc", "/admin/users/0", "/admin/users/-4", "/categories/x", "/categories/0"} {
		method := http.MethodDelete
		if strings.HasPrefix(path, "/categories") {
			method = http.MethodGet
		}
		resp := newFixture(t, fakePinger{}).do(t, method, path, "")
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s %s = %d, want 400", method, path, resp.StatusCode)
		}
	}
}

func TestCategoryEndpoints(t *testing.T) {
	f := newFixture(t, fakePinger{})

	resp := f.do(t, http.MethodPost, "/admin/categories", `{"name":"Концерты"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Errorf("create: status = %d", resp.StatusCode)
	}
	if got := decode[map[string]any](t, resp); got["id"] != float64(3) || got["name"] != "Концерты" {
		t.Errorf("create: body = %v", got)
	}

	resp = f.do(t, http.MethodPatch, "/admin/categories/5", `{"id":99,"name":"Театры"}`)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("rename: status = %d", resp.StatusCode)
	}
	if f.categories.renamed != (category.Category{ID: 5, Name: "Театры"}) {
		t.Errorf("rename: the id comes from the URL, the body's id is ignored; service saw %+v", f.categories.renamed)
	}

	resp = f.do(t, http.MethodGet, "/categories/5", "")
	if got := decode[map[string]any](t, resp); resp.StatusCode != http.StatusOK || got["id"] != float64(5) {
		t.Errorf("get: status = %d, body = %v", resp.StatusCode, got)
	}

	resp = f.do(t, http.MethodGet, "/categories?from=3&size=7", "")
	if resp.StatusCode != http.StatusOK || f.categories.gotPage != (paging.Page{From: 3, Size: 7}) {
		t.Errorf("list: status = %d, page = %+v", resp.StatusCode, f.categories.gotPage)
	}

	resp = f.do(t, http.MethodDelete, "/admin/categories/5", "")
	if resp.StatusCode != http.StatusNoContent || f.categories.deleted != 5 {
		t.Errorf("delete: status = %d, deleted = %d", resp.StatusCode, f.categories.deleted)
	}
}

func TestBadBodies(t *testing.T) {
	tests := []struct{ name, method, path, body string }{
		{"user: empty body", http.MethodPost, "/admin/users", ""},
		{"user: malformed", http.MethodPost, "/admin/users", `{"name":`},
		{"user: unknown field", http.MethodPost, "/admin/users", `{"name":"Иван","email":"a@b.co","role":"admin"}`},
		{"user: wrong type", http.MethodPost, "/admin/users", `{"name":5}`},
		{"category: empty body", http.MethodPost, "/admin/categories", ""},
		{"category: unknown field", http.MethodPost, "/admin/categories", `{"name":"x","color":"red"}`},
		{"rename: malformed", http.MethodPatch, "/admin/categories/1", `[`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := newFixture(t, fakePinger{}).do(t, tt.method, tt.path, tt.body)
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", resp.StatusCode)
			}
			apiErr := decode[map[string]any](t, resp)
			if apiErr["status"] != "BAD_REQUEST" || apiErr["message"] == "" {
				t.Errorf("body = %v", apiErr)
			}
		})
	}
}

func TestErrorKindsMapToStatuses(t *testing.T) {
	tests := []struct {
		kind   apperr.Kind
		status int
		name   string
	}{
		{apperr.Invalid, http.StatusBadRequest, "BAD_REQUEST"},
		{apperr.NotFound, http.StatusNotFound, "NOT_FOUND"},
		{apperr.Conflict, http.StatusConflict, "CONFLICT"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, fakePinger{})
			f.users.err = apperr.New(tt.kind, "reason for the client")
			f.categories.err = f.users.err

			for _, req := range []struct{ method, path, body string }{
				{http.MethodPost, "/admin/users", `{"name":"Иван","email":"a@b.co"}`},
				{http.MethodGet, "/admin/users", ""},
				{http.MethodDelete, "/admin/users/1", ""},
				{http.MethodPost, "/admin/categories", `{"name":"x"}`},
				{http.MethodPatch, "/admin/categories/1", `{"name":"x"}`},
				{http.MethodDelete, "/admin/categories/1", ""},
				{http.MethodGet, "/categories/1", ""},
				{http.MethodGet, "/categories", ""},
			} {
				resp := f.do(t, req.method, req.path, req.body)
				if resp.StatusCode != tt.status {
					t.Errorf("%s %s = %d, want %d", req.method, req.path, resp.StatusCode, tt.status)
					continue
				}
				if got := decode[map[string]any](t, resp); got["status"] != tt.name || got["message"] != "reason for the client" {
					t.Errorf("%s %s: body = %v", req.method, req.path, got)
				}
			}
		})
	}
}

func TestInternalErrorsDoNotLeak(t *testing.T) {
	f := newFixture(t, fakePinger{})
	f.users.err = errors.New("pq: password authentication failed for user postgres")

	resp := f.do(t, http.MethodGet, "/admin/users", "")
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", resp.StatusCode)
	}
	if body, _ := io.ReadAll(resp.Body); strings.Contains(string(body), "password") {
		t.Errorf("internal error leaked to the client: %s", body)
	}
}

func TestEmptyListsAreArrays(t *testing.T) {
	f := newFixture(t, fakePinger{})
	for _, path := range []string{"/admin/users", "/categories"} {
		resp := f.do(t, http.MethodGet, path, "")
		if body, _ := io.ReadAll(resp.Body); !strings.HasPrefix(strings.TrimSpace(string(body)), "[") {
			t.Errorf("GET %s = %q, want a JSON array", path, body)
		}
	}
}

func TestRouting(t *testing.T) {
	f := newFixture(t, fakePinger{})
	if resp := f.do(t, http.MethodGet, "/admin/categories", ""); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET /admin/categories = %d, want 405", resp.StatusCode)
	}
	if resp := f.do(t, http.MethodGet, "/nope", ""); resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET /nope = %d, want 404", resp.StatusCode)
	}
}

func TestHealth(t *testing.T) {
	if resp := newFixture(t, fakePinger{}).do(t, http.MethodGet, "/healthz", ""); resp.StatusCode != http.StatusOK {
		t.Errorf("healthy: status = %d, want 200", resp.StatusCode)
	}
	down := newFixture(t, fakePinger{errors.New("down")})
	if resp := down.do(t, http.MethodGet, "/healthz", ""); resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("database down: status = %d, want 503", resp.StatusCode)
	}
}

func TestPatternsListEveryRoute(t *testing.T) {
	patterns := api.Patterns()
	if len(patterns) < 30 {
		t.Fatalf("only %d patterns: %v", len(patterns), patterns)
	}
	seen := map[string]bool{}
	for _, p := range patterns {
		if seen[p] {
			t.Errorf("%q is registered twice", p)
		}
		seen[p] = true
		if method, path, ok := strings.Cut(p, " "); !ok || method == "" || !strings.HasPrefix(path, "/") {
			t.Errorf("%q is not of the form \"METHOD /path\"", p)
		}
	}
	for _, want := range []string{"GET /events/{id}", "POST /admin/users", "GET /healthz", "GET /openapi.yaml"} {
		if !seen[want] {
			t.Errorf("%q is missing", want)
		}
	}
}

// notDocumentedYet lists the routes whose OpenAPI description is still to come.
var notDocumentedYet = map[string]bool{
	"POST /users/{userId}/events":                       true,
	"GET /users/{userId}/events":                        true,
	"GET /users/{userId}/events/{eventId}":              true,
	"PATCH /users/{userId}/events/{eventId}":            true,
	"GET /users/{userId}/events/{eventId}/requests":     true,
	"PATCH /users/{userId}/events/{eventId}/requests":   true,
	"POST /users/{userId}/requests":                     true,
	"GET /users/{userId}/requests":                      true,
	"PATCH /users/{userId}/requests/{requestId}/cancel": true,
	"GET /admin/events":                                 true,
	"PATCH /admin/events/{eventId}":                     true,
	"GET /events":                                       true,
	"GET /events/{id}":                                  true,
	"POST /admin/compilations":                          true,
	"PATCH /admin/compilations/{compId}":                true,
	"DELETE /admin/compilations/{compId}":               true,
	"GET /compilations":                                 true,
	"GET /compilations/{compId}":                        true,
	"POST /users/{userId}/events/{eventId}/comments":    true,
	"GET /users/{userId}/comments":                      true,
	"PATCH /users/{userId}/comments/{commentId}":        true,
	"DELETE /users/{userId}/comments/{commentId}":       true,
	"GET /events/{id}/comments":                         true,
	"GET /admin/comments":                               true,
	"DELETE /admin/comments/{commentId}":                true,
}

func TestOpenAPIMatchesRoutes(t *testing.T) {
	var patterns []string
	for _, p := range api.Patterns() {
		if !notDocumentedYet[p] {
			patterns = append(patterns, p)
		}
	}
	contract := openapitest.Load(t, api.OpenAPI())
	contract.CheckRoutes(t, patterns, []string{"GET /readyz", "GET /metrics"})
}

func TestOpenAPIIsServed(t *testing.T) {
	resp := newFixture(t, fakePinger{}).do(t, http.MethodGet, "/openapi.yaml", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /openapi.yaml = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/yaml") {
		t.Errorf("Content-Type = %q", ct)
	}
	body, _ := io.ReadAll(resp.Body)
	if !bytes.Equal(body, api.OpenAPI()) {
		t.Error("the served document differs from the embedded one")
	}
}
