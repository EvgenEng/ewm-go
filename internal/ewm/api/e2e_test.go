package api_test

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/EvgenEng/ewm-go/internal/ewm/api"
	"github.com/EvgenEng/ewm-go/internal/ewm/category"
	"github.com/EvgenEng/ewm-go/internal/ewm/event"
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
		event.NewService(postgres.NewEventStore(pool)),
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

func TestEndToEndEvents(t *testing.T) {
	f := newE2E(t)

	author := idOf(t, f.expect(t, http.StatusCreated, http.MethodPost, "/admin/users",
		`{"name":"Иван Петров","email":"ivan@example.com"}`))
	stranger := idOf(t, f.expect(t, http.StatusCreated, http.MethodPost, "/admin/users",
		`{"name":"Пётр Сидоров","email":"petr@example.com"}`))
	cat := idOf(t, f.expect(t, http.StatusCreated, http.MethodPost, "/admin/categories", `{"name":"Концерты"}`))

	body := func(date string) string {
		return fmt.Sprintf(`{"title":"Концерт в парке","annotation":"Большой концерт под открытым небом",
		"description":"Подробное описание большого концерта под открытым небом","category":%d,
		"eventDate":%q,"location":{"lat":55.75,"lon":37.62},"paid":true,"participantLimit":100}`, cat, date)
	}
	mine := fmt.Sprintf("/users/%d/events", author)

	// Rules of creation.
	soon := time.Now().UTC().Add(time.Hour).Format("2006-01-02 15:04:05")
	f.expect(t, http.StatusConflict, http.MethodPost, mine, body(soon))
	f.expect(t, http.StatusNotFound, http.MethodPost, "/users/9999/events", body("2031-05-01 18:30:00"))
	missingCat := strings.Replace(body("2031-05-01 18:30:00"), fmt.Sprintf(`"category":%d`, cat), `"category":9999`, 1)
	f.expect(t, http.StatusNotFound, http.MethodPost, mine, missingCat)

	created := f.expect(t, http.StatusCreated, http.MethodPost, mine, body("2031-05-01 18:30:00"))
	id := idOf(t, created)
	if created["state"] != "PENDING" || created["publishedOn"] != nil || created["requestModeration"] != true {
		t.Errorf("created = %v", created)
	}
	if ini, _ := created["initiator"].(map[string]any); ini["name"] != "Иван Петров" {
		t.Errorf("initiator = %v", created["initiator"])
	}
	one := fmt.Sprintf("%s/%d", mine, id)

	// Visibility: the author sees it, a stranger does not.
	f.expect(t, http.StatusOK, http.MethodGet, one, "")
	f.expect(t, http.StatusNotFound, http.MethodGet, fmt.Sprintf("/users/%d/events/%d", stranger, id), "")
	f.expect(t, http.StatusNotFound, http.MethodPatch, fmt.Sprintf("/users/%d/events/%d", stranger, id), `{"title":"Мой"}`)
	resp := f.do(t, http.MethodGet, mine, "")
	if list := decode[[]map[string]any](t, resp); len(list) != 1 {
		t.Errorf("own list = %v", list)
	}
	resp = f.do(t, http.MethodGet, fmt.Sprintf("/users/%d/events", stranger), "")
	if list := decode[[]map[string]any](t, resp); len(list) != 0 {
		t.Errorf("stranger's list = %v", list)
	}

	// The category and the author are now in use.
	f.expect(t, http.StatusConflict, http.MethodDelete, fmt.Sprintf("/admin/categories/%d", cat), "")
	f.expect(t, http.StatusConflict, http.MethodDelete, fmt.Sprintf("/admin/users/%d", author), "")

	// The author edits, cancels and sends the event back to review.
	edited := f.expect(t, http.StatusOK, http.MethodPatch, one, `{"title":"Новое название","paid":false,"stateAction":"CANCEL_REVIEW"}`)
	if edited["title"] != "Новое название" || edited["paid"] != false || edited["state"] != "CANCELED" {
		t.Errorf("edited = %v", edited)
	}
	f.expect(t, http.StatusConflict, http.MethodPatch, one, fmt.Sprintf(`{"eventDate":%q}`, soon))
	f.expect(t, http.StatusBadRequest, http.MethodPatch, one, `{"title":"x"}`)
	f.expect(t, http.StatusOK, http.MethodPatch, one, `{"stateAction":"SEND_TO_REVIEW"}`)

	// The administrator's decisions.
	admin := fmt.Sprintf("/admin/events/%d", id)
	f.expect(t, http.StatusNotFound, http.MethodPatch, "/admin/events/9999", `{"stateAction":"PUBLISH_EVENT"}`)
	published := f.expect(t, http.StatusOK, http.MethodPatch, admin, `{"stateAction":"PUBLISH_EVENT"}`)
	if published["state"] != "PUBLISHED" || published["publishedOn"] == nil {
		t.Errorf("published = %v", published)
	}
	f.expect(t, http.StatusConflict, http.MethodPatch, admin, `{"stateAction":"PUBLISH_EVENT"}`)
	f.expect(t, http.StatusConflict, http.MethodPatch, admin, `{"stateAction":"REJECT_EVENT"}`)
	f.expect(t, http.StatusConflict, http.MethodPatch, one, `{"title":"Поздно"}`)

	// Search.
	search := func(query string) []map[string]any {
		t.Helper()
		resp := f.do(t, http.MethodGet, "/admin/events?"+query, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /admin/events?%s = %d", query, resp.StatusCode)
		}
		return decode[[]map[string]any](t, resp)
	}
	if got := search(fmt.Sprintf("users=%d&states=PUBLISHED&categories=%d", author, cat)); len(got) != 1 {
		t.Errorf("published search = %v", got)
	}
	if got := search("states=PENDING"); len(got) != 0 {
		t.Errorf("pending search = %v", got)
	}
	if got := search("rangeStart=2031-05-01%2018:30:00&rangeEnd=2031-05-01%2018:30:00"); len(got) != 1 {
		t.Errorf("range search = %v", got)
	}
	if got := search("rangeStart=2032-01-01%2000:00:00"); len(got) != 0 {
		t.Errorf("late range search = %v", got)
	}
	f.expect(t, http.StatusBadRequest, http.MethodGet,
		"/admin/events?rangeStart=2031-02-01%2000:00:00&rangeEnd=2031-01-01%2000:00:00", "")

	// Rejecting another event.
	second := idOf(t, f.expect(t, http.StatusCreated, http.MethodPost, mine, body("2031-06-01 18:30:00")))
	rejected := f.expect(t, http.StatusOK, http.MethodPatch, fmt.Sprintf("/admin/events/%d", second), `{"stateAction":"REJECT_EVENT"}`)
	if rejected["state"] != "CANCELED" {
		t.Errorf("rejected = %v", rejected)
	}
	f.expect(t, http.StatusConflict, http.MethodPatch, fmt.Sprintf("/admin/events/%d", second), `{"stateAction":"PUBLISH_EVENT"}`)
}
