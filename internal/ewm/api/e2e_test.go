package api_test

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/EvgenEng/ewm-go/internal/ewm/api"
	"github.com/EvgenEng/ewm-go/internal/ewm/category"
	"github.com/EvgenEng/ewm-go/internal/ewm/comment"
	"github.com/EvgenEng/ewm-go/internal/ewm/compilation"
	"github.com/EvgenEng/ewm-go/internal/ewm/event"
	"github.com/EvgenEng/ewm-go/internal/ewm/postgres"
	"github.com/EvgenEng/ewm-go/internal/ewm/request"
	"github.com/EvgenEng/ewm-go/internal/ewm/statsclient"
	"github.com/EvgenEng/ewm-go/internal/ewm/user"
	"github.com/EvgenEng/ewm-go/internal/openapitest"
	"github.com/EvgenEng/ewm-go/internal/pgdb/pgtest"
	"github.com/EvgenEng/ewm-go/internal/stats"
	statsapi "github.com/EvgenEng/ewm-go/internal/stats/api"
	statspg "github.com/EvgenEng/ewm-go/internal/stats/postgres"
)

// newE2E serves the real main service over a real database, together with a
// real stats-service on a database of its own.
func newE2E(t *testing.T) *fixture {
	t.Helper()
	return newE2EWith(t, nil)
}

// newE2EWith is newE2E with extra options for the handler. They are built
// from the pool of the main service, because they may need the database.
func newE2EWith(t *testing.T, option func(*pgxpool.Pool) api.Option) *fixture {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	statsPool := pgtest.New(t, statspg.Migrate)
	statsSrv := httptest.NewServer(statsapi.New(stats.NewService(statspg.New(statsPool)), statsPool, log))
	t.Cleanup(statsSrv.Close)
	statsClient, err := statsclient.New(statsSrv.URL)
	if err != nil {
		t.Fatal(err)
	}

	pool := pgtest.New(t, postgres.Migrate)
	eventStore := postgres.NewEventStore(pool)
	events := event.NewService(eventStore, event.WithStats(statsClient))
	viewSync := event.NewViewSync(eventStore, statsClient, log)
	var opts []api.Option
	if option != nil {
		opts = append(opts, option(pool))
	}
	handler := api.New(
		user.NewService(postgres.NewUserStore(pool)),
		category.NewService(postgres.NewCategoryStore(pool)),
		events,
		request.NewService(postgres.NewRequestStore(pool)),
		compilation.NewService(postgres.NewCompilationStore(pool)),
		comment.NewService(postgres.NewCommentStore(pool)),
		pool, slog.New(slog.NewTextHandler(io.Discard, nil)),
		opts...,
	)
	// Every response of the end-to-end tests must match the OpenAPI document.
	srv := httptest.NewServer(openapitest.Load(t, api.OpenAPI()).Wrap(t, handler))
	t.Cleanup(srv.Close)
	return &fixture{srv: srv, statsURL: statsSrv.URL, syncViews: func(t *testing.T) {
		t.Helper()
		if _, err := viewSync.Sync(t.Context()); err != nil {
			t.Fatal(err)
		}
	}}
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

func TestEndToEndPublicEvents(t *testing.T) {
	f := newE2E(t)

	author := idOf(t, f.expect(t, http.StatusCreated, http.MethodPost, "/admin/users",
		`{"name":"Иван Петров","email":"ivan@example.com"}`))
	music := idOf(t, f.expect(t, http.StatusCreated, http.MethodPost, "/admin/categories", `{"name":"Музыка"}`))
	art := idOf(t, f.expect(t, http.StatusCreated, http.MethodPost, "/admin/categories", `{"name":"Искусство"}`))

	create := func(title string, cat int64, paid bool, date string) int64 {
		body := fmt.Sprintf(`{"title":%q,"annotation":"Аннотация события %s, подробная","description":"Описание события %s, подробное",
			"category":%d,"eventDate":%q,"location":{"lat":1,"lon":2},"paid":%t}`, title, title, title, cat, date, paid)
		return idOf(t, f.expect(t, http.StatusCreated, http.MethodPost, fmt.Sprintf("/users/%d/events", author), body))
	}
	publish := func(id int64) {
		f.expect(t, http.StatusOK, http.MethodPatch, fmt.Sprintf("/admin/events/%d", id), `{"stateAction":"PUBLISH_EVENT"}`)
	}
	rock := create("Рок", music, true, "2031-05-01 18:00:00")
	expo := create("Выставка", art, false, "2031-05-02 18:00:00")
	jazz := create("Джаз", music, true, "2031-05-03 18:00:00")
	draft := create("Черновик", music, true, "2031-05-04 18:00:00")
	past := create("Старое", music, false, "2031-05-05 18:00:00")
	publish(rock)
	publish(expo)
	publish(jazz)
	publish(past)

	list := func(query string) []map[string]any {
		t.Helper()
		resp := f.do(t, http.MethodGet, "/events"+query, "")
		if resp.StatusCode != http.StatusOK {
			raw, _ := io.ReadAll(resp.Body)
			t.Fatalf("GET /events%s = %d: %s", query, resp.StatusCode, raw)
		}
		return decode[[]map[string]any](t, resp)
	}
	idsOf := func(events []map[string]any) []int64 {
		var out []int64
		for _, e := range events {
			out = append(out, int64(e["id"].(float64)))
		}
		return out
	}

	// Drafts never show up, and the list is in the order of dates.
	if got := idsOf(list("")); !slices.Equal(got, []int64{rock, expo, jazz, past}) {
		t.Errorf("all = %v", got)
	}
	if got := idsOf(list("?paid=false")); !slices.Equal(got, []int64{expo, past}) {
		t.Errorf("free = %v", got)
	}
	if got := idsOf(list(fmt.Sprintf("?categories=%d&text=%%D0%%B4%%D0%%B6%%D0%%B0%%D0%%B7", music))); !slices.Equal(got, []int64{jazz}) {
		t.Errorf("text = %v", got)
	}
	if got := idsOf(list("?rangeStart=2031-05-02%2000:00:00&rangeEnd=2031-05-03%2023:59:59")); !slices.Equal(got, []int64{expo, jazz}) {
		t.Errorf("range = %v", got)
	}
	if got := idsOf(list("?from=1&size=2")); !slices.Equal(got, []int64{expo, jazz}) {
		t.Errorf("page = %v", got)
	}
	f.expect(t, http.StatusBadRequest, http.MethodGet, "/events?rangeStart=2031-02-01%2000:00:00&rangeEnd=2031-01-01%2000:00:00", "")

	// A draft is not found, and asking for it is not a visit.
	f.expect(t, http.StatusNotFound, http.MethodGet, fmt.Sprintf("/events/%d", draft), "")
	f.expect(t, http.StatusNotFound, http.MethodGet, "/events/9999", "")

	// The first visitor sees one view; the same address coming again is not
	// a new visitor.
	one := fmt.Sprintf("/events/%d", jazz)
	for range 3 {
		got := f.expect(t, http.StatusOK, http.MethodGet, one, "")
		if got["views"] != float64(1) || got["state"] != "PUBLISHED" || got["publishedOn"] == nil {
			t.Errorf("event = %v", got)
		}
	}

	// Another visitor, as seen by stats-service, raises the views of the expo.
	resp, err := http.Post(f.statsURL+"/hit", "application/json", strings.NewReader(
		fmt.Sprintf(`{"app":"ewm-main-service","uri":"/events/%d","ip":"192.168.5.5","timestamp":%q}`,
			expo, time.Now().UTC().Format("2006-01-02 15:04:05"))))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	f.expect(t, http.StatusOK, http.MethodGet, fmt.Sprintf("/events/%d", expo), "") // 2 different visitors

	// A visit that reaches the statistics without passing through the main
	// service is not known to lists until the next sync.
	postHit := func(id int64, ip string) {
		resp, err := http.Post(f.statsURL+"/hit", "application/json", strings.NewReader(
			fmt.Sprintf(`{"app":"ewm-main-service","uri":"/events/%d","ip":%q,"timestamp":%q}`,
				id, ip, time.Now().UTC().Format("2006-01-02 15:04:05"))))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	postHit(rock, "192.168.7.7")

	// The pages that were opened wrote the views they saw; lists read them
	// from our own table.
	byViews := list("?sort=VIEWS")
	if got := idsOf(byViews); !slices.Equal(got, []int64{expo, jazz, rock, past}) {
		t.Errorf("by views before the sync = %v", got)
	}
	if byViews[0]["views"] != float64(2) || byViews[1]["views"] != float64(1) || byViews[2]["views"] != float64(0) {
		t.Errorf("views before the sync = %v", byViews)
	}

	f.syncViews(t)
	byViews = list("?sort=VIEWS")
	if got := idsOf(byViews); !slices.Equal(got, []int64{expo, rock, jazz, past}) { // equal views: the earlier date first
		t.Errorf("by views = %v", got)
	}
	if byViews[0]["views"] != float64(2) || byViews[1]["views"] != float64(1) || byViews[3]["views"] != float64(0) {
		t.Errorf("views = %v", byViews)
	}
	if got := idsOf(list("?sort=VIEWS&from=1&size=2")); !slices.Equal(got, []int64{rock, jazz}) {
		t.Errorf("second page by views = %v", got)
	}
	f.expect(t, http.StatusBadRequest, http.MethodGet, "/events?sort=POPULAR", "")

	// The statistics hold the visits of the public pages and nothing else.
	statsResp, err := http.Get(f.statsURL + "/stats?start=2000-01-01%2000:00:00&end=2100-01-01%2000:00:00&uris=/events")
	if err != nil {
		t.Fatal(err)
	}
	defer statsResp.Body.Close()
	rows := decode[[]map[string]any](t, statsResp)
	if len(rows) != 1 || rows[0]["hits"].(float64) < 1 {
		t.Errorf("stats for /events = %v", rows)
	}
}

func TestEndToEndRequests(t *testing.T) {
	f := newE2E(t)

	newUser := func(name string) int64 {
		return idOf(t, f.expect(t, http.StatusCreated, http.MethodPost, "/admin/users",
			fmt.Sprintf(`{"name":%q,"email":"%s@example.com"}`, name, strings.ToLower(strings.ReplaceAll(name, " ", "."))+"x")))
	}
	author := newUser("Автор Событий")
	guests := []int64{newUser("Гость Первый"), newUser("Гость Второй"), newUser("Гость Третий"), newUser("Гость Четвёртый")}
	cat := idOf(t, f.expect(t, http.StatusCreated, http.MethodPost, "/admin/categories", `{"name":"Встречи"}`))

	newEvent := func(title string, limit int, moderation bool, publish bool) int64 {
		body := fmt.Sprintf(`{"title":%q,"annotation":"Аннотация события %s, подробная","description":"Описание события %s, подробное",
			"category":%d,"eventDate":"2031-05-01 18:30:00","location":{"lat":1,"lon":2},"participantLimit":%d,"requestModeration":%t}`,
			title, title, title, cat, limit, moderation)
		id := idOf(t, f.expect(t, http.StatusCreated, http.MethodPost, fmt.Sprintf("/users/%d/events", author), body))
		if publish {
			f.expect(t, http.StatusOK, http.MethodPatch, fmt.Sprintf("/admin/events/%d", id), `{"stateAction":"PUBLISH_EVENT"}`)
		}
		return id
	}
	join := func(user, event int64) string {
		return fmt.Sprintf("/users/%d/requests?eventId=%d", user, event)
	}

	// Rules of filing a request.
	draft := newEvent("Черновик", 2, true, false)
	meeting := newEvent("Встреча", 2, true, true)
	f.expect(t, http.StatusConflict, http.MethodPost, join(guests[0], draft), "")
	f.expect(t, http.StatusConflict, http.MethodPost, join(author, meeting), "")
	f.expect(t, http.StatusNotFound, http.MethodPost, join(guests[0], 9999), "")
	f.expect(t, http.StatusNotFound, http.MethodPost, join(9999, meeting), "")
	f.expect(t, http.StatusBadRequest, http.MethodPost, fmt.Sprintf("/users/%d/requests", guests[0]), "")

	var ids []int64
	for _, g := range guests[:3] {
		r := f.expect(t, http.StatusCreated, http.MethodPost, join(g, meeting), "")
		if r["status"] != "PENDING" || r["requester"] != float64(g) || r["event"] != float64(meeting) {
			t.Errorf("request = %v", r)
		}
		ids = append(ids, idOf(t, r))
	}
	f.expect(t, http.StatusConflict, http.MethodPost, join(guests[0], meeting), "") // twice

	own := f.do(t, http.MethodGet, fmt.Sprintf("/users/%d/requests", guests[0]), "")
	if list := decode[[]map[string]any](t, own); len(list) != 1 {
		t.Errorf("own requests = %v", list)
	}
	f.expect(t, http.StatusNotFound, http.MethodGet, "/users/9999/requests", "")

	// Only the author sees and decides requests of the event.
	forEvent := fmt.Sprintf("/users/%d/events/%d/requests", author, meeting)
	if list := decode[[]map[string]any](t, f.do(t, http.MethodGet, forEvent, "")); len(list) != 3 {
		t.Errorf("requests of the event = %v", list)
	}
	f.expect(t, http.StatusNotFound, http.MethodGet, fmt.Sprintf("/users/%d/events/%d/requests", guests[0], meeting), "")
	f.expect(t, http.StatusNotFound, http.MethodPatch, fmt.Sprintf("/users/%d/events/%d/requests", guests[0], meeting),
		fmt.Sprintf(`{"requestIds":[%d],"status":"CONFIRMED"}`, ids[0]))
	f.expect(t, http.StatusNotFound, http.MethodPatch, forEvent, `{"requestIds":[9999],"status":"CONFIRMED"}`)
	f.expect(t, http.StatusBadRequest, http.MethodPatch, forEvent, `{"requestIds":[],"status":"CONFIRMED"}`)

	// Confirming two of three exhausts the limit: the third is turned down.
	res := f.expect(t, http.StatusOK, http.MethodPatch, forEvent, fmt.Sprintf(`{"requestIds":[%d,%d],"status":"CONFIRMED"}`, ids[0], ids[1]))
	confirmed, _ := res["confirmedRequests"].([]any)
	rejected, _ := res["rejectedRequests"].([]any)
	if len(confirmed) != 2 || len(rejected) != 1 {
		t.Errorf("result = %v", res)
	}
	f.expect(t, http.StatusConflict, http.MethodPatch, forEvent, fmt.Sprintf(`{"requestIds":[%d],"status":"CONFIRMED"}`, ids[2])) // no longer pending
	f.expect(t, http.StatusConflict, http.MethodPost, join(guests[3], meeting), "")                                               // full

	// The numbers on the event and the public search follow.
	if got := f.expect(t, http.StatusOK, http.MethodGet, fmt.Sprintf("/events/%d", meeting), ""); got["confirmedRequests"] != float64(2) {
		t.Errorf("event = %v", got)
	}
	if list := decode[[]map[string]any](t, f.do(t, http.MethodGet, "/events?onlyAvailable=true", "")); len(list) != 0 {
		t.Errorf("a full event is listed as available: %v", list)
	}
	if list := decode[[]map[string]any](t, f.do(t, http.MethodGet, "/events", "")); len(list) != 1 {
		t.Errorf("list = %v", list)
	}

	// A canceled confirmed request frees a place; a rejected one cannot be canceled.
	cancel := func(user, request int64) string { return fmt.Sprintf("/users/%d/requests/%d/cancel", user, request) }
	f.expect(t, http.StatusNotFound, http.MethodPatch, cancel(guests[1], ids[0]), "")
	if got := f.expect(t, http.StatusOK, http.MethodPatch, cancel(guests[0], ids[0]), ""); got["status"] != "CANCELED" {
		t.Errorf("canceled = %v", got)
	}
	f.expect(t, http.StatusConflict, http.MethodPatch, cancel(guests[2], ids[2]), "")
	if list := decode[[]map[string]any](t, f.do(t, http.MethodGet, "/events?onlyAvailable=true", "")); len(list) != 1 {
		t.Errorf("a freed place is not seen: %v", list)
	}
	again := f.expect(t, http.StatusCreated, http.MethodPost, join(guests[0], meeting), "")
	if again["status"] != "PENDING" || idOf(t, again) == ids[0] {
		t.Errorf("new request = %v", again)
	}

	// An event without moderation confirms at once, up to its limit.
	open := newEvent("Открытая", 1, false, true)
	if r := f.expect(t, http.StatusCreated, http.MethodPost, join(guests[0], open), ""); r["status"] != "CONFIRMED" {
		t.Errorf("request = %v", r)
	}
	f.expect(t, http.StatusConflict, http.MethodPost, join(guests[1], open), "")
	unlimited := newEvent("Без лимита", 0, true, true)
	if r := f.expect(t, http.StatusCreated, http.MethodPost, join(guests[1], unlimited), ""); r["status"] != "CONFIRMED" {
		t.Errorf("request = %v", r)
	}

	// Rejecting.
	pendingID := idOf(t, again)
	rej := f.expect(t, http.StatusOK, http.MethodPatch, forEvent, fmt.Sprintf(`{"requestIds":[%d],"status":"REJECTED"}`, pendingID))
	if r, _ := rej["rejectedRequests"].([]any); len(r) != 1 {
		t.Errorf("rejected = %v", rej)
	}
	f.expect(t, http.StatusConflict, http.MethodPost, join(guests[0], meeting), "") // a refusal stands

	// Users who took part in events cannot be deleted.
	f.expect(t, http.StatusConflict, http.MethodDelete, fmt.Sprintf("/admin/users/%d", guests[0]), "")
}

func TestEndToEndCompilations(t *testing.T) {
	f := newE2E(t)

	author := idOf(t, f.expect(t, http.StatusCreated, http.MethodPost, "/admin/users",
		`{"name":"Иван Петров","email":"ivan@example.com"}`))
	cat := idOf(t, f.expect(t, http.StatusCreated, http.MethodPost, "/admin/categories", `{"name":"Музыка"}`))
	newEvent := func(title, date string, publish bool) int64 {
		body := fmt.Sprintf(`{"title":%q,"annotation":"Аннотация события %s, подробная","description":"Описание события %s, подробное",
			"category":%d,"eventDate":%q,"location":{"lat":1,"lon":2}}`, title, title, title, cat, date)
		id := idOf(t, f.expect(t, http.StatusCreated, http.MethodPost, fmt.Sprintf("/users/%d/events", author), body))
		if publish {
			f.expect(t, http.StatusOK, http.MethodPatch, fmt.Sprintf("/admin/events/%d", id), `{"stateAction":"PUBLISH_EVENT"}`)
		}
		return id
	}
	later := newEvent("Позже", "2031-06-01 18:00:00", true)
	sooner := newEvent("Раньше", "2031-05-01 18:00:00", true)
	draft := newEvent("Черновик", "2031-07-01 18:00:00", false)

	// Opening the event reads its views from the statistics and keeps them in the table.
	f.expect(t, http.StatusOK, http.MethodGet, fmt.Sprintf("/events/%d", later), "")

	created := f.expect(t, http.StatusCreated, http.MethodPost, "/admin/compilations",
		fmt.Sprintf(`{"title":"Летние концерты","pinned":true,"events":[%d,%d,%d]}`, later, sooner, later))
	id := idOf(t, created)
	events, _ := created["events"].([]any)
	if len(events) != 2 || created["pinned"] != true {
		t.Fatalf("created = %v", created)
	}
	first, _ := events[0].(map[string]any)
	second, _ := events[1].(map[string]any)
	if first["title"] != "Раньше" || second["title"] != "Позже" || second["views"] != float64(1) || first["views"] != float64(0) {
		t.Errorf("events = %v", events)
	}

	// Rules.
	f.expect(t, http.StatusCreated, http.MethodPost, "/admin/compilations", `{"title":"Пустая"}`)
	f.expect(t, http.StatusConflict, http.MethodPost, "/admin/compilations", `{"title":"ЛЕТНИЕ КОНЦЕРТЫ"}`)
	f.expect(t, http.StatusBadRequest, http.MethodPost, "/admin/compilations", `{"title":""}`)
	f.expect(t, http.StatusBadRequest, http.MethodPost, "/admin/compilations", `{}`)
	f.expect(t, http.StatusNotFound, http.MethodPost, "/admin/compilations", `{"title":"Нет такого","events":[9999]}`)
	f.expect(t, http.StatusConflict, http.MethodPost, "/admin/compilations",
		fmt.Sprintf(`{"title":"С черновиком","events":[%d]}`, draft))

	// Public reading.
	got := f.expect(t, http.StatusOK, http.MethodGet, fmt.Sprintf("/compilations/%d", id), "")
	if got["title"] != "Летние концерты" {
		t.Errorf("got = %v", got)
	}
	f.expect(t, http.StatusNotFound, http.MethodGet, "/compilations/9999", "")
	list := func(query string) []map[string]any {
		return decode[[]map[string]any](t, f.do(t, http.MethodGet, "/compilations"+query, ""))
	}
	if all, pinned, others := list(""), list("?pinned=true"), list("?pinned=false"); len(all) != 2 || len(pinned) != 1 || len(others) != 1 {
		t.Errorf("all=%d pinned=%d others=%d", len(all), len(pinned), len(others))
	}
	if page := list("?from=1&size=1"); len(page) != 1 || page[0]["title"] != "Пустая" {
		t.Errorf("page = %v", page)
	}

	// Update.
	one := fmt.Sprintf("/admin/compilations/%d", id)
	updated := f.expect(t, http.StatusOK, http.MethodPatch, one, fmt.Sprintf(`{"title":"Осенние","pinned":false,"events":[%d]}`, sooner))
	if ev, _ := updated["events"].([]any); updated["title"] != "Осенние" || updated["pinned"] != false || len(ev) != 1 {
		t.Errorf("updated = %v", updated)
	}
	kept := f.expect(t, http.StatusOK, http.MethodPatch, one, `{"pinned":true}`)
	if ev, _ := kept["events"].([]any); kept["title"] != "Осенние" || len(ev) != 1 {
		t.Errorf("a partial update lost data: %v", kept)
	}
	cleared := f.expect(t, http.StatusOK, http.MethodPatch, one, `{"events":[]}`)
	if ev, ok := cleared["events"].([]any); !ok || len(ev) != 0 {
		t.Errorf("cleared = %v", cleared)
	}
	f.expect(t, http.StatusConflict, http.MethodPatch, one, `{"title":"пустая"}`)
	f.expect(t, http.StatusNotFound, http.MethodPatch, "/admin/compilations/9999", `{"pinned":true}`)

	// Delete: the compilation goes, the events stay.
	f.expect(t, http.StatusNoContent, http.MethodDelete, one, "")
	f.expect(t, http.StatusNotFound, http.MethodDelete, one, "")
	f.expect(t, http.StatusNotFound, http.MethodGet, fmt.Sprintf("/compilations/%d", id), "")
	f.expect(t, http.StatusOK, http.MethodGet, fmt.Sprintf("/events/%d", sooner), "")
}

func TestEndToEndComments(t *testing.T) {
	f := newE2E(t)

	newUser := func(name, email string) int64 {
		return idOf(t, f.expect(t, http.StatusCreated, http.MethodPost, "/admin/users",
			fmt.Sprintf(`{"name":%q,"email":%q}`, name, email)))
	}
	author := newUser("Автор Событий", "author@example.com")
	anna := newUser("Анна Гостья", "anna@example.com")
	boris := newUser("Борис Гость", "boris@example.com")
	cat := idOf(t, f.expect(t, http.StatusCreated, http.MethodPost, "/admin/categories", `{"name":"Музыка"}`))
	newEvent := func(title string, publish bool) int64 {
		body := fmt.Sprintf(`{"title":%q,"annotation":"Аннотация события %s, подробная","description":"Описание события %s, подробное",
			"category":%d,"eventDate":"2031-05-01 18:00:00","location":{"lat":1,"lon":2}}`, title, title, title, cat)
		id := idOf(t, f.expect(t, http.StatusCreated, http.MethodPost, fmt.Sprintf("/users/%d/events", author), body))
		if publish {
			f.expect(t, http.StatusOK, http.MethodPatch, fmt.Sprintf("/admin/events/%d", id), `{"stateAction":"PUBLISH_EVENT"}`)
		}
		return id
	}
	concert, draft := newEvent("Концерт", true), newEvent("Черновик", false)
	under := func(user, event int64) string { return fmt.Sprintf("/users/%d/events/%d/comments", user, event) }
	own := func(user, comment int64) string { return fmt.Sprintf("/users/%d/comments/%d", user, comment) }

	// Rules of writing.
	f.expect(t, http.StatusConflict, http.MethodPost, under(anna, draft), `{"message":"Рано хвалить"}`)
	f.expect(t, http.StatusNotFound, http.MethodPost, under(anna, 9999), `{"message":"Нет такого"}`)
	f.expect(t, http.StatusNotFound, http.MethodPost, under(9999, concert), `{"message":"Кто я такой"}`)
	f.expect(t, http.StatusBadRequest, http.MethodPost, under(anna, concert), `{"message":"да"}`)
	f.expect(t, http.StatusBadRequest, http.MethodPost, under(anna, concert), `{}`)

	first := f.expect(t, http.StatusCreated, http.MethodPost, under(anna, concert), `{"message":"Отличный концерт!"}`)
	second := f.expect(t, http.StatusCreated, http.MethodPost, under(boris, concert), `{"message":"Согласен с Анной"}`)
	if a, _ := first["author"].(map[string]any); a["name"] != "Анна Гостья" || first["event"] != float64(concert) {
		t.Errorf("first = %v", first)
	}
	firstID, secondID := idOf(t, first), idOf(t, second)

	// The count on the event, and the public list in order of writing.
	if e := f.expect(t, http.StatusOK, http.MethodGet, fmt.Sprintf("/events/%d", concert), ""); e["commentsCount"] != float64(2) {
		t.Errorf("event = %v", e)
	}
	if list := decode[[]map[string]any](t, f.do(t, http.MethodGet, "/events", "")); len(list) != 1 || list[0]["commentsCount"] != float64(2) {
		t.Errorf("list = %v", list)
	}
	comments := decode[[]map[string]any](t, f.do(t, http.MethodGet, fmt.Sprintf("/events/%d/comments", concert), ""))
	if len(comments) != 2 || comments[0]["message"] != "Отличный концерт!" || comments[1]["message"] != "Согласен с Анной" {
		t.Errorf("comments = %v", comments)
	}
	if page := decode[[]map[string]any](t, f.do(t, http.MethodGet, fmt.Sprintf("/events/%d/comments?from=1&size=1", concert), "")); len(page) != 1 || page[0]["id"] != float64(secondID) {
		t.Errorf("page = %v", page)
	}
	f.expect(t, http.StatusNotFound, http.MethodGet, fmt.Sprintf("/events/%d/comments", draft), "")
	f.expect(t, http.StatusNotFound, http.MethodGet, "/events/9999/comments", "")
	f.expect(t, http.StatusBadRequest, http.MethodGet,
		fmt.Sprintf("/events/%d/comments?rangeStart=2031-02-01%%2000:00:00&rangeEnd=2031-01-01%%2000:00:00", concert), "")

	// Own list.
	if mine := decode[[]map[string]any](t, f.do(t, http.MethodGet, fmt.Sprintf("/users/%d/comments", anna), "")); len(mine) != 1 {
		t.Errorf("anna's comments = %v", mine)
	}
	f.expect(t, http.StatusNotFound, http.MethodGet, "/users/9999/comments", "")

	// Editing and deleting: only one's own.
	edited := f.expect(t, http.StatusOK, http.MethodPatch, own(anna, firstID), `{"message":"Лучший концерт!"}`)
	if edited["message"] != "Лучший концерт!" || edited["created"] != first["created"] {
		t.Errorf("edited = %v", edited)
	}
	f.expect(t, http.StatusNotFound, http.MethodPatch, own(boris, firstID), `{"message":"Подделка"}`)
	f.expect(t, http.StatusNotFound, http.MethodDelete, own(boris, firstID), "")
	f.expect(t, http.StatusBadRequest, http.MethodPatch, own(anna, firstID), `{"message":"  "}`)

	// Moderation by the administrator.
	if all := decode[[]map[string]any](t, f.do(t, http.MethodGet, "/admin/comments", "")); len(all) != 2 {
		t.Errorf("all = %v", all)
	}
	if byUser := decode[[]map[string]any](t, f.do(t, http.MethodGet, fmt.Sprintf("/admin/comments?users=%d&events=%d", boris, concert), "")); len(byUser) != 1 || byUser[0]["id"] != float64(secondID) {
		t.Errorf("byUser = %v", byUser)
	}
	f.expect(t, http.StatusNoContent, http.MethodDelete, fmt.Sprintf("/admin/comments/%d", secondID), "")
	f.expect(t, http.StatusNotFound, http.MethodDelete, fmt.Sprintf("/admin/comments/%d", secondID), "")
	f.expect(t, http.StatusNoContent, http.MethodDelete, own(anna, firstID), "")
	if e := f.expect(t, http.StatusOK, http.MethodGet, fmt.Sprintf("/events/%d", concert), ""); e["commentsCount"] != float64(0) {
		t.Errorf("event = %v", e)
	}
}
