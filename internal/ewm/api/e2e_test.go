package api_test

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/EvgenEng/ewm-go/internal/ewm/api"
	"github.com/EvgenEng/ewm-go/internal/ewm/category"
	"github.com/EvgenEng/ewm-go/internal/ewm/postgres"
	"github.com/EvgenEng/ewm-go/internal/ewm/user"
	"github.com/EvgenEng/ewm-go/internal/pgdb/pgtest"
)

// newE2E serves the real services over a real database.
func newE2E(t *testing.T) *fixture {
	t.Helper()
	pool := pgtest.New(t, postgres.Migrate)
	handler := api.New(
		user.NewService(postgres.NewUserStore(pool)),
		category.NewService(postgres.NewCategoryStore(pool)),
		pool, slog.New(slog.NewTextHandler(io.Discard, nil)),
	)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return &fixture{srv: srv}
}

func (f *fixture) expect(t *testing.T, want int, method, path, body string) map[string]any {
	t.Helper()
	resp := f.do(t, method, path, body)
	if resp.StatusCode != want {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("%s %s = %d, want %d: %s", method, path, resp.StatusCode, want, raw)
	}
	if resp.StatusCode == http.StatusNoContent {
		return nil
	}
	return decode[map[string]any](t, resp)
}

func idOf(t *testing.T, obj map[string]any) int64 {
	t.Helper()
	id, ok := obj["id"].(float64)
	if !ok {
		t.Fatalf("no numeric id in %v", obj)
	}
	return int64(id)
}

func TestEndToEndUsers(t *testing.T) {
	f := newE2E(t)

	created := f.expect(t, http.StatusCreated, http.MethodPost, "/admin/users",
		`{"name":"Иван Петров","email":"ivan.petrov@practicummail.ru"}`)
	id := idOf(t, created)

	f.expect(t, http.StatusConflict, http.MethodPost, "/admin/users",
		`{"name":"Другой","email":"IVAN.PETROV@practicummail.ru"}`)
	for _, body := range []string{
		`{"name":"И","email":"ivan@example.com"}`,
		`{"name":"Иван","email":"not-an-email"}`,
		`{"email":"ivan@example.com"}`,
	} {
		f.expect(t, http.StatusBadRequest, http.MethodPost, "/admin/users", body)
	}

	f.expect(t, http.StatusCreated, http.MethodPost, "/admin/users", `{"name":"Анна","email":"anna@example.com"}`)

	resp := f.do(t, http.MethodGet, "/admin/users", "")
	if list := decode[[]map[string]any](t, resp); len(list) != 2 || list[0]["email"] != "ivan.petrov@practicummail.ru" {
		t.Errorf("list = %v", list)
	}
	resp = f.do(t, http.MethodGet, fmt.Sprintf("/admin/users?ids=%d", id), "")
	if list := decode[[]map[string]any](t, resp); len(list) != 1 || list[0]["name"] != "Иван Петров" {
		t.Errorf("filtered list = %v", list)
	}
	resp = f.do(t, http.MethodGet, "/admin/users?from=1&size=1", "")
	if list := decode[[]map[string]any](t, resp); len(list) != 1 || list[0]["name"] != "Анна" {
		t.Errorf("window = %v", list)
	}

	f.expect(t, http.StatusNoContent, http.MethodDelete, fmt.Sprintf("/admin/users/%d", id), "")
	f.expect(t, http.StatusNotFound, http.MethodDelete, fmt.Sprintf("/admin/users/%d", id), "")
	f.expect(t, http.StatusCreated, http.MethodPost, "/admin/users",
		`{"name":"Иван Петров","email":"ivan.petrov@practicummail.ru"}`) // the address is free again
}

func TestEndToEndCategories(t *testing.T) {
	f := newE2E(t)

	concerts := idOf(t, f.expect(t, http.StatusCreated, http.MethodPost, "/admin/categories", `{"name":"Концерты"}`))
	theater := idOf(t, f.expect(t, http.StatusCreated, http.MethodPost, "/admin/categories", `{"name":"Театры"}`))

	f.expect(t, http.StatusConflict, http.MethodPost, "/admin/categories", `{"name":"концерты"}`)
	f.expect(t, http.StatusBadRequest, http.MethodPost, "/admin/categories", `{"name":""}`)

	got := f.expect(t, http.StatusOK, http.MethodGet, fmt.Sprintf("/categories/%d", concerts), "")
	if got["name"] != "Концерты" {
		t.Errorf("get = %v", got)
	}
	f.expect(t, http.StatusNotFound, http.MethodGet, "/categories/9999", "")

	renamed := f.expect(t, http.StatusOK, http.MethodPatch, fmt.Sprintf("/admin/categories/%d", concerts), `{"name":"Живая музыка"}`)
	if renamed["name"] != "Живая музыка" {
		t.Errorf("rename = %v", renamed)
	}
	f.expect(t, http.StatusConflict, http.MethodPatch, fmt.Sprintf("/admin/categories/%d", theater), `{"name":"живая МУЗЫКА"}`)
	f.expect(t, http.StatusNotFound, http.MethodPatch, "/admin/categories/9999", `{"name":"x"}`)

	resp := f.do(t, http.MethodGet, "/categories?size=1", "")
	if list := decode[[]map[string]any](t, resp); len(list) != 1 || list[0]["name"] != "Живая музыка" {
		t.Errorf("list = %v", list)
	}

	f.expect(t, http.StatusNoContent, http.MethodDelete, fmt.Sprintf("/admin/categories/%d", theater), "")
	f.expect(t, http.StatusNotFound, http.MethodDelete, fmt.Sprintf("/admin/categories/%d", theater), "")
}

func TestEndToEndHealth(t *testing.T) {
	f := newE2E(t)
	if got := f.expect(t, http.StatusOK, http.MethodGet, "/healthz", ""); got["status"] != "ok" {
		t.Errorf("health = %v", got)
	}
}
