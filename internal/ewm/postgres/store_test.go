package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/category"
	"github.com/EvgenEng/ewm-go/internal/ewm/comment"
	"github.com/EvgenEng/ewm-go/internal/ewm/compilation"
	"github.com/EvgenEng/ewm-go/internal/ewm/event"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
	"github.com/EvgenEng/ewm-go/internal/ewm/postgres"
	"github.com/EvgenEng/ewm-go/internal/ewm/request"
	"github.com/EvgenEng/ewm-go/internal/ewm/user"
	"github.com/EvgenEng/ewm-go/internal/pgdb/pgtest"
)

func newPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	return pgtest.New(t, postgres.Migrate)
}

func wantKind(t *testing.T, err error, want apperr.Kind) {
	t.Helper()
	kind, ok := apperr.KindOf(err)
	if !ok || kind != want {
		t.Fatalf("err = %v, want an error of kind %v", err, want)
	}
}

func mustUser(t *testing.T, name, email string) user.User {
	t.Helper()
	u, err := user.New(name, email)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestMigrateIsRepeatable(t *testing.T) {
	pool := newPool(t)
	if err := postgres.Migrate(context.Background(), pool); err != nil {
		t.Errorf("second Migrate: %v", err)
	}
}

func TestUserAddAndList(t *testing.T) {
	ctx := context.Background()
	s := postgres.NewUserStore(newPool(t))

	var ids []int64
	for i := range 5 {
		u, err := s.Add(ctx, mustUser(t, fmt.Sprintf("Пользователь %d", i), fmt.Sprintf("user%d@example.com", i)))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, u.ID)
	}
	if !slices.IsSorted(ids) || ids[0] == 0 {
		t.Errorf("IDs = %v, want increasing positive values", ids)
	}

	t.Run("all, ordered by id", func(t *testing.T) {
		got, err := s.List(ctx, nil, paging.Page{Size: 10})
		if err != nil || len(got) != 5 || got[0].Email != "user0@example.com" || got[4].Name != "Пользователь 4" {
			t.Errorf("got %+v, %v", got, err)
		}
	})
	t.Run("window", func(t *testing.T) {
		got, err := s.List(ctx, nil, paging.Page{From: 1, Size: 2})
		if err != nil || len(got) != 2 || got[0].ID != ids[1] || got[1].ID != ids[2] {
			t.Errorf("got %+v, %v", got, err)
		}
	})
	t.Run("window past the end", func(t *testing.T) {
		got, err := s.List(ctx, nil, paging.Page{From: 100, Size: 10})
		if err != nil || got == nil || len(got) != 0 {
			t.Errorf("got %#v, %v, want an empty non-nil list", got, err)
		}
	})
	t.Run("selected ids", func(t *testing.T) {
		got, err := s.List(ctx, []int64{ids[3], ids[0], 9999}, paging.Page{Size: 10})
		if err != nil || len(got) != 2 || got[0].ID != ids[0] || got[1].ID != ids[3] {
			t.Errorf("got %+v, %v", got, err)
		}
	})
	t.Run("selected ids respect the window", func(t *testing.T) {
		got, err := s.List(ctx, ids, paging.Page{From: 4, Size: 10})
		if err != nil || len(got) != 1 || got[0].ID != ids[4] {
			t.Errorf("got %+v, %v", got, err)
		}
	})
}

func TestUserEmailIsUniqueIgnoringCase(t *testing.T) {
	ctx := context.Background()
	s := postgres.NewUserStore(newPool(t))

	if _, err := s.Add(ctx, mustUser(t, "Иван", "Ivan.Petrov@Example.com")); err != nil {
		t.Fatal(err)
	}
	_, err := s.Add(ctx, mustUser(t, "Другой Иван", "ivan.petrov@example.COM"))
	wantKind(t, err, apperr.Conflict)

	msg, _ := apperr.Message(err)
	if msg == "" {
		t.Error("conflict has no client-safe message")
	}
	got, _ := s.List(ctx, nil, paging.Page{Size: 10})
	if len(got) != 1 {
		t.Errorf("duplicate was stored: %+v", got)
	}
}

func TestUserSimultaneousRegistrationsOfOneEmail(t *testing.T) {
	ctx := context.Background()
	s := postgres.NewUserStore(newPool(t))

	var created, conflicts atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Add(ctx, mustUser(t, "Иван", "race@example.com"))
			if kind, ok := apperr.KindOf(err); ok && kind == apperr.Conflict {
				conflicts.Add(1)
			} else if err == nil {
				created.Add(1)
			} else {
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()

	if created.Load() != 1 || conflicts.Load() != 19 {
		t.Errorf("created %d, conflicts %d, want exactly one winner", created.Load(), conflicts.Load())
	}
}

func TestUserDelete(t *testing.T) {
	ctx := context.Background()
	s := postgres.NewUserStore(newPool(t))

	u, err := s.Add(ctx, mustUser(t, "Иван", "ivan@example.com"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	wantKind(t, s.Delete(ctx, u.ID), apperr.NotFound)

	// The address is free again.
	if _, err := s.Add(ctx, mustUser(t, "Иван", "ivan@example.com")); err != nil {
		t.Errorf("address was not released: %v", err)
	}
}

func TestCategoryLifecycle(t *testing.T) {
	ctx := context.Background()
	s := postgres.NewCategoryStore(newPool(t))

	concerts, err := s.Add(ctx, category.Category{Name: "Концерты"})
	if err != nil {
		t.Fatal(err)
	}
	theater, err := s.Add(ctx, category.Category{Name: "Театры"})
	if err != nil {
		t.Fatal(err)
	}

	got, err := s.Get(ctx, concerts.ID)
	if err != nil || got != concerts {
		t.Errorf("Get = %+v, %v", got, err)
	}

	renamed, err := s.Update(ctx, category.Category{ID: concerts.ID, Name: "Живая музыка"})
	if err != nil || renamed.Name != "Живая музыка" || renamed.ID != concerts.ID {
		t.Errorf("Update = %+v, %v", renamed, err)
	}

	list, err := s.List(ctx, paging.Page{Size: 10})
	if err != nil || len(list) != 2 || list[0].Name != "Живая музыка" || list[1] != theater {
		t.Errorf("List = %+v, %v", list, err)
	}

	if err := s.Delete(ctx, theater.ID); err != nil {
		t.Fatal(err)
	}
	_, err = s.Get(ctx, theater.ID)
	wantKind(t, err, apperr.NotFound)
}

func TestCategoryNameIsUniqueIgnoringCase(t *testing.T) {
	ctx := context.Background()
	s := postgres.NewCategoryStore(newPool(t))

	first, err := s.Add(ctx, category.Category{Name: "Концерты"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Add(ctx, category.Category{Name: "КОНЦЕРТЫ"})
	wantKind(t, err, apperr.Conflict)

	second, err := s.Add(ctx, category.Category{Name: "Театры"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Update(ctx, category.Category{ID: second.ID, Name: "концерты"})
	wantKind(t, err, apperr.Conflict)

	// A category may change its own spelling, and keep its own name.
	for _, name := range []string{"КОНЦЕРТЫ", "Концерты"} {
		if _, err := s.Update(ctx, category.Category{ID: first.ID, Name: name}); err != nil {
			t.Errorf("renaming a category to %q: %v", name, err)
		}
	}
}

func TestCategoryNotFound(t *testing.T) {
	ctx := context.Background()
	s := postgres.NewCategoryStore(newPool(t))

	_, err := s.Get(ctx, 42)
	wantKind(t, err, apperr.NotFound)
	_, err = s.Update(ctx, category.Category{ID: 42, Name: "x"})
	wantKind(t, err, apperr.NotFound)
	wantKind(t, s.Delete(ctx, 42), apperr.NotFound)
}

func TestCategoryPaging(t *testing.T) {
	ctx := context.Background()
	s := postgres.NewCategoryStore(newPool(t))
	for i := range 4 {
		if _, err := s.Add(ctx, category.Category{Name: fmt.Sprintf("c%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.List(ctx, paging.Page{From: 1, Size: 2})
	if err != nil || len(got) != 2 || got[0].Name != "c1" || got[1].Name != "c2" {
		t.Errorf("got %+v, %v", got, err)
	}
}

// Rows that other tables refer to must not be deletable. The events table does
// not exist yet; a stand-in table with the same kind of foreign keys checks
// that the violation is reported as a conflict and not as a server error.
func TestDeleteOfReferencedRowsIsAConflict(t *testing.T) {
	ctx := context.Background()
	pool := newPool(t)
	users, categories := postgres.NewUserStore(pool), postgres.NewCategoryStore(pool)

	u, err := users.Add(ctx, mustUser(t, "Иван", "ivan@example.com"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := categories.Add(ctx, category.Category{Name: "Концерты"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		CREATE TABLE refs (user_id bigint REFERENCES users (id), category_id bigint REFERENCES categories (id))`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO refs VALUES ($1, $2)`, u.ID, c.ID); err != nil {
		t.Fatal(err)
	}

	wantKind(t, users.Delete(ctx, u.ID), apperr.Conflict)
	wantKind(t, categories.Delete(ctx, c.ID), apperr.Conflict)

	if _, err := pool.Exec(ctx, `DELETE FROM refs`); err != nil {
		t.Fatal(err)
	}
	if err := categories.Delete(ctx, c.ID); err != nil {
		t.Errorf("Delete after the reference is gone: %v", err)
	}
}

func TestContextCancellation(t *testing.T) {
	pool := newPool(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := postgres.NewUserStore(pool).List(ctx, nil, paging.Page{Size: 10}); err == nil {
		t.Error("List with a canceled context succeeded")
	}
	if _, err := postgres.NewCategoryStore(pool).Get(ctx, 1); err == nil {
		t.Error("Get with a canceled context succeeded")
	} else if _, classified := apperr.KindOf(err); classified {
		t.Errorf("a canceled context was reported to the client as %v", err)
	}
}

// eventFixture is a user and a category to hang events on.
type eventFixture struct {
	pool     *pgxpool.Pool
	events   *postgres.EventStore
	users    *postgres.UserStore
	cats     *postgres.CategoryStore
	author   user.User
	category category.Category
}

func newEventFixture(t *testing.T) eventFixture {
	t.Helper()
	ctx := context.Background()
	pool := newPool(t)
	f := eventFixture{
		pool:   pool,
		events: postgres.NewEventStore(pool),
		users:  postgres.NewUserStore(pool),
		cats:   postgres.NewCategoryStore(pool),
	}
	var err error
	if f.author, err = f.users.Add(ctx, mustUser(t, "Автор Событий", "author@example.com")); err != nil {
		t.Fatal(err)
	}
	if f.category, err = f.cats.Add(ctx, mustCategory(t, "Концерты")); err != nil {
		t.Fatal(err)
	}
	return f
}

func mustCategory(t *testing.T, name string) category.Category {
	t.Helper()
	c, err := category.New(name)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (f eventFixture) newEvent(title string, date time.Time) event.Event {
	return event.Event{
		Title: title, Annotation: "Аннотация события, достаточно длинная", Description: "Описание события, достаточно длинное",
		Category: category.Category{ID: f.category.ID}, Initiator: event.Initiator{ID: f.author.ID},
		Location: event.Location{Lat: 55.75, Lon: 37.62}, EventDate: date, CreatedOn: date.Add(-48 * time.Hour),
		Paid: true, ParticipantLimit: 10, RequestModeration: true, State: event.Pending,
	}
}

var eventDate = time.Date(2031, 5, 1, 18, 30, 0, 0, time.UTC)

func TestEventAddAndGet(t *testing.T) {
	ctx := context.Background()
	f := newEventFixture(t)

	saved, err := f.events.Add(ctx, f.newEvent("Концерт", eventDate))
	if err != nil {
		t.Fatal(err)
	}
	if saved.ID == 0 || saved.Category.Name != "Концерты" || saved.Initiator.Name != "Автор Событий" {
		t.Errorf("saved = %+v", saved)
	}
	got, err := f.events.Get(ctx, saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, saved) {
		t.Errorf("Get = %+v, want %+v", got, saved)
	}
	if !got.EventDate.Equal(eventDate) || !got.PublishedOn.IsZero() || !got.Paid || got.ParticipantLimit != 10 {
		t.Errorf("fields were not kept: %+v", got)
	}

	_, err = f.events.Get(ctx, saved.ID+100)
	wantKind(t, err, apperr.NotFound)
}

func TestEventAddWithMissingReferences(t *testing.T) {
	ctx := context.Background()
	f := newEventFixture(t)

	e := f.newEvent("Концерт", eventDate)
	e.Category.ID = 9999
	_, err := f.events.Add(ctx, e)
	wantKind(t, err, apperr.NotFound)
	if !strings.Contains(err.Error(), "category") {
		t.Errorf("err = %v, want it to name the category", err)
	}

	e = f.newEvent("Концерт", eventDate)
	e.Initiator.ID = 9999
	_, err = f.events.Add(ctx, e)
	wantKind(t, err, apperr.NotFound)
	if !strings.Contains(err.Error(), "user") {
		t.Errorf("err = %v, want it to name the user", err)
	}
}

func TestEventListAndSearch(t *testing.T) {
	ctx := context.Background()
	f := newEventFixture(t)
	other, err := f.users.Add(ctx, mustUser(t, "Другой Автор", "other@example.com"))
	if err != nil {
		t.Fatal(err)
	}
	cat2, err := f.cats.Add(ctx, mustCategory(t, "Выставки"))
	if err != nil {
		t.Fatal(err)
	}

	var ids []int64
	add := func(title string, date time.Time, mutate func(*event.Event)) {
		e := f.newEvent(title, date)
		if mutate != nil {
			mutate(&e)
		}
		saved, err := f.events.Add(ctx, e)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, saved.ID)
	}
	add("раз", eventDate, nil)
	add("два", eventDate.AddDate(0, 0, 1), func(e *event.Event) { e.State = event.Published; e.PublishedOn = eventDate.Add(-time.Hour) })
	add("три", eventDate.AddDate(0, 0, 2), func(e *event.Event) { e.Initiator.ID = other.ID; e.Category.ID = cat2.ID })
	add("четыре", eventDate.AddDate(0, 0, 3), func(e *event.Event) { e.State = event.Canceled })

	page := paging.Page{From: 0, Size: 10}
	titles := func(events []event.Event) []string {
		var out []string
		for _, e := range events {
			out = append(out, e.Title)
		}
		return out
	}
	day := func(n int) *time.Time { d := eventDate.AddDate(0, 0, n); return &d }

	own, err := f.events.ListByInitiator(ctx, f.author.ID, page)
	if err != nil {
		t.Fatal(err)
	}
	if got := titles(own); !slices.Equal(got, []string{"раз", "два", "четыре"}) {
		t.Errorf("own = %v", got)
	}
	second, err := f.events.ListByInitiator(ctx, f.author.ID, paging.Page{From: 1, Size: 1})
	if err != nil || len(second) != 1 || second[0].Title != "два" {
		t.Errorf("paged = %v, %v", second, err)
	}

	tests := []struct {
		name   string
		filter event.AdminFilter
		want   []string
	}{
		{"no filter", event.AdminFilter{}, []string{"раз", "два", "три", "четыре"}},
		{"users", event.AdminFilter{Users: []int64{other.ID}}, []string{"три"}},
		{"states", event.AdminFilter{States: []event.State{event.Pending, event.Canceled}}, []string{"раз", "три", "четыре"}},
		{"categories", event.AdminFilter{Categories: []int64{cat2.ID}}, []string{"три"}},
		{"range", event.AdminFilter{RangeStart: day(1), RangeEnd: day(2)}, []string{"два", "три"}},
		{"start only", event.AdminFilter{RangeStart: day(2)}, []string{"три", "четыре"}},
		{"end only", event.AdminFilter{RangeEnd: day(0)}, []string{"раз"}},
		{"combined", event.AdminFilter{Users: []int64{f.author.ID}, States: []event.State{event.Published}}, []string{"два"}},
		{"nothing", event.AdminFilter{Users: []int64{f.author.ID}, Categories: []int64{cat2.ID}}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := f.events.Search(ctx, tt.filter, page)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(titles(got), tt.want) {
				t.Errorf("titles = %v, want %v", titles(got), tt.want)
			}
		})
	}
}

func TestEventModify(t *testing.T) {
	ctx := context.Background()
	f := newEventFixture(t)
	saved, err := f.events.Add(ctx, f.newEvent("Концерт", eventDate))
	if err != nil {
		t.Fatal(err)
	}
	cat2, err := f.cats.Add(ctx, mustCategory(t, "Выставки"))
	if err != nil {
		t.Fatal(err)
	}

	published := eventDate.Add(-time.Hour)
	got, err := f.events.Modify(ctx, saved.ID, func(e event.Event) (event.Event, error) {
		e.Title = "Новое название"
		e.Category = category.Category{ID: cat2.ID}
		e.State = event.Published
		e.PublishedOn = published
		return e, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Новое название" || got.Category.Name != "Выставки" || got.State != event.Published || !got.PublishedOn.Equal(published) {
		t.Errorf("Modify = %+v", got)
	}
	again, err := f.events.Get(ctx, saved.ID)
	if err != nil || !reflect.DeepEqual(again, got) {
		t.Errorf("stored = %+v, %v; want %+v", again, err, got)
	}

	_, err = f.events.Modify(ctx, 9999, func(e event.Event) (event.Event, error) { return e, nil })
	wantKind(t, err, apperr.NotFound)

	// An error from the change function leaves the event as it was.
	boom := apperr.New(apperr.Conflict, "no")
	_, err = f.events.Modify(ctx, saved.ID, func(event.Event) (event.Event, error) { return event.Event{}, boom })
	wantKind(t, err, apperr.Conflict)
	if after, _ := f.events.Get(ctx, saved.ID); !reflect.DeepEqual(after, got) {
		t.Errorf("event changed after a failed Modify: %+v", after)
	}

	// A category that does not exist is reported, and nothing is saved.
	_, err = f.events.Modify(ctx, saved.ID, func(e event.Event) (event.Event, error) {
		e.Category = category.Category{ID: 9999}
		return e, nil
	})
	wantKind(t, err, apperr.NotFound)
}

// Only one of many simultaneous attempts to publish an event may win: each
// decision is made on the state that the previous one left.
func TestEventSimultaneousPublication(t *testing.T) {
	ctx := context.Background()
	f := newEventFixture(t)
	saved, err := f.events.Add(ctx, f.newEvent("Концерт", eventDate))
	if err != nil {
		t.Fatal(err)
	}

	const attempts = 20
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range attempts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.events.Modify(ctx, saved.ID, func(e event.Event) (event.Event, error) {
				return e.ChangedByAdmin(event.Patch{}, event.PublishEvent, eventDate.Add(-24*time.Hour))
			})
			if err == nil {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Errorf("%d publications succeeded, want exactly 1", wins.Load())
	}
}

func TestDeleteOfUserAndCategoryWithEventsIsAConflict(t *testing.T) {
	ctx := context.Background()
	f := newEventFixture(t)
	if _, err := f.events.Add(ctx, f.newEvent("Концерт", eventDate)); err != nil {
		t.Fatal(err)
	}
	wantKind(t, f.users.Delete(ctx, f.author.ID), apperr.Conflict)
	wantKind(t, f.cats.Delete(ctx, f.category.ID), apperr.Conflict)
}

func TestEventSearchPublic(t *testing.T) {
	ctx := context.Background()
	f := newEventFixture(t)
	cat2, err := f.cats.Add(ctx, mustCategory(t, "Выставки"))
	if err != nil {
		t.Fatal(err)
	}

	add := func(title, annotation, description string, day int, mutate func(*event.Event)) {
		e := f.newEvent(title, eventDate.AddDate(0, 0, day))
		e.Annotation, e.Description = annotation, description
		e.State, e.PublishedOn = event.Published, eventDate.Add(-24*time.Hour)
		if mutate != nil {
			mutate(&e)
		}
		if _, err := f.events.Add(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	add("раз", "Рок-фестиваль в парке", "Живая музыка весь день", 0, nil)
	add("два", "Выставка картин", "Современная живопись, скидка 50% для студентов", 1, func(e *event.Event) {
		e.Category.ID = cat2.ID
		e.Paid = false
	})
	add("три", "Лекция о звёздах", "Приходите узнать о ЖИВЫХ звёздах", 2, nil)
	add("четыре", "Лекция на чёрновике", "Ещё не одобрена модератором", 3, func(e *event.Event) { e.State, e.PublishedOn = event.Pending, time.Time{} })
	add("пять", "Концерт под_дождём", "Акустика", 4, nil)

	titles := func(events []event.Event) []string {
		var out []string
		for _, e := range events {
			out = append(out, e.Title)
		}
		return out
	}
	yes, no := true, false
	day := func(n int) *time.Time { d := eventDate.AddDate(0, 0, n); return &d }

	tests := []struct {
		name   string
		filter event.PublicFilter
		want   []string
	}{
		{"only published", event.PublicFilter{}, []string{"раз", "два", "три", "пять"}},
		{"text in annotation, any case", event.PublicFilter{Text: "РОК-ФЕСТИВАЛЬ"}, []string{"раз"}},
		{"text in description, any case", event.PublicFilter{Text: "живые"}, nil},
		{"text matches a part of a word", event.PublicFilter{Text: "живы"}, []string{"три"}},
		{"percent sign is not a wildcard", event.PublicFilter{Text: "50%"}, []string{"два"}},
		{"lone percent matches only itself", event.PublicFilter{Text: "%"}, []string{"два"}},
		{"underscore is not a wildcard", event.PublicFilter{Text: "под_дождём"}, []string{"пять"}},
		{"underscore does not match a letter", event.PublicFilter{Text: "под дождём"}, nil},
		{"backslash is literal", event.PublicFilter{Text: `\`}, nil},
		{"category", event.PublicFilter{Categories: []int64{cat2.ID}}, []string{"два"}},
		{"paid", event.PublicFilter{Paid: &yes}, []string{"раз", "три", "пять"}},
		{"free", event.PublicFilter{Paid: &no}, []string{"два"}},
		{"range", event.PublicFilter{RangeStart: day(1), RangeEnd: day(2)}, []string{"два", "три"}},
		{"nothing found", event.PublicFilter{Text: "несуществующее"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := f.events.SearchPublic(ctx, tt.filter, event.ByEventDate, paging.Page{Size: 100})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(titles(got), tt.want) {
				t.Errorf("titles = %v, want %v", titles(got), tt.want)
			}
		})
	}

	page, err := f.events.SearchPublic(ctx, event.PublicFilter{}, event.ByEventDate, paging.Page{From: 1, Size: 2})
	if err != nil || !slices.Equal(titles(page), []string{"два", "три"}) {
		t.Errorf("page = %v, %v", titles(page), err)
	}
}

func TestEventViews(t *testing.T) {
	ctx := context.Background()
	f := newEventFixture(t)

	add := func(title string, day int, state event.State) int64 {
		e := f.newEvent(title, eventDate.AddDate(0, 0, day))
		e.State = state
		if state == event.Published {
			e.PublishedOn = eventDate.Add(-24 * time.Hour)
		}
		saved, err := f.events.Add(ctx, e)
		if err != nil {
			t.Fatal(err)
		}
		if saved.Views != 0 {
			t.Errorf("a new event has %d views", saved.Views)
		}
		return saved.ID
	}
	a, b, c, d := add("А", 0, event.Published), add("Б", 1, event.Published), add("В", 2, event.Published), add("Г", 3, event.Published)
	draft := add("Черновик", 4, event.Pending)

	ids, err := f.events.PublishedIDs(ctx, 0, 100)
	if err != nil || !slices.Equal(ids, []int64{a, b, c, d}) {
		t.Fatalf("PublishedIDs = %v, %v", ids, err)
	}
	if ids, _ := f.events.PublishedIDs(ctx, a, 2); !slices.Equal(ids, []int64{b, c}) {
		t.Errorf("after a, two = %v", ids)
	}
	if ids, _ := f.events.PublishedIDs(ctx, d, 2); len(ids) != 0 {
		t.Errorf("after the last = %v", ids)
	}

	// Only changed events are written.
	n, err := f.events.SetViews(ctx, map[int64]int64{a: 5, b: 50, c: 5, d: 0, draft: 7, 9999: 1})
	if err != nil || n != 4 {
		t.Errorf("SetViews = %d, %v, want 4 changes (a, b, c and the draft)", n, err)
	}
	if n, err := f.events.SetViews(ctx, map[int64]int64{a: 5, b: 50}); err != nil || n != 0 {
		t.Errorf("the same views again changed %d events, %v", n, err)
	}
	if n, err := f.events.SetViews(ctx, nil); err != nil || n != 0 {
		t.Errorf("no views: %d, %v", n, err)
	}
	if got, err := f.events.Get(ctx, b); err != nil || got.Views != 50 {
		t.Errorf("Get = %+v, %v", got, err)
	}

	titles := func(events []event.Event) []string {
		var out []string
		for _, e := range events {
			out = append(out, e.Title)
		}
		return out
	}
	// The most viewed first; the date breaks ties; the draft is not public.
	byViews, err := f.events.SearchPublic(ctx, event.PublicFilter{}, event.ByViews, paging.Page{Size: 10})
	if err != nil || !slices.Equal(titles(byViews), []string{"Б", "А", "В", "Г"}) {
		t.Errorf("by views = %v, %v", titles(byViews), err)
	}
	if byViews[0].Views != 50 || byViews[3].Views != 0 {
		t.Errorf("views = %d..%d", byViews[0].Views, byViews[3].Views)
	}
	page, _ := f.events.SearchPublic(ctx, event.PublicFilter{}, event.ByViews, paging.Page{From: 1, Size: 2})
	if !slices.Equal(titles(page), []string{"А", "В"}) {
		t.Errorf("page by views = %v", titles(page))
	}
	// The order combines with filters, and the window is taken after them.
	from := eventDate.AddDate(0, 0, 1)
	filtered, _ := f.events.SearchPublic(ctx, event.PublicFilter{RangeStart: &from}, event.ByViews, paging.Page{Size: 10})
	if !slices.Equal(titles(filtered), []string{"Б", "В", "Г"}) {
		t.Errorf("filtered by views = %v", titles(filtered))
	}
	byDate, _ := f.events.SearchPublic(ctx, event.PublicFilter{}, event.ByEventDate, paging.Page{Size: 10})
	if !slices.Equal(titles(byDate), []string{"А", "Б", "В", "Г"}) {
		t.Errorf("by date = %v", titles(byDate))
	}

	// A negative count cannot be stored.
	if _, err := f.events.SetViews(ctx, map[int64]int64{a: -1}); err == nil {
		t.Error("negative views accepted")
	}
}

// requestFixture adds a published event with a limit of places and a crowd of
// users who might want to join it.
type requestFixture struct {
	eventFixture
	requests *postgres.RequestStore
	event    event.Event
	crowd    []user.User
}

func newRequestFixture(t *testing.T, limit int, moderation bool, crowd int) requestFixture {
	t.Helper()
	ctx := context.Background()
	base := newEventFixture(t)
	f := requestFixture{eventFixture: base, requests: postgres.NewRequestStore(base.pool)}

	e := base.newEvent("Концерт", eventDate)
	e.State, e.PublishedOn = event.Published, eventDate.Add(-time.Hour)
	e.ParticipantLimit, e.RequestModeration = limit, moderation
	var err error
	if f.event, err = base.events.Add(ctx, e); err != nil {
		t.Fatal(err)
	}
	for i := range crowd {
		u, err := base.users.Add(ctx, mustUser(t, fmt.Sprintf("Гость %d", i), fmt.Sprintf("guest%d@example.com", i)))
		if err != nil {
			t.Fatal(err)
		}
		f.crowd = append(f.crowd, u)
	}
	return f
}

func (f requestFixture) join(t *testing.T, u user.User) (request.Request, error) {
	t.Helper()
	return f.requests.Create(context.Background(), f.event.ID, u.ID, eventDate, func(info request.EventInfo) (request.Status, error) {
		return request.StatusForNew(info, u.ID)
	})
}

func TestRequestCreate(t *testing.T) {
	f := newRequestFixture(t, 2, true, 3)

	r, err := f.join(t, f.crowd[0])
	if err != nil {
		t.Fatal(err)
	}
	if r.ID == 0 || r.Status != request.Pending || r.Event != f.event.ID || r.Requester != f.crowd[0].ID || !r.Created.Equal(eventDate) {
		t.Errorf("request = %+v", r)
	}

	_, err = f.join(t, f.crowd[0])
	wantKind(t, err, apperr.Conflict)
	_, err = f.join(t, f.author)
	wantKind(t, err, apperr.Conflict)

	_, err = f.requests.Create(context.Background(), 9999, f.crowd[1].ID, eventDate, func(request.EventInfo) (request.Status, error) {
		return request.Pending, nil
	})
	wantKind(t, err, apperr.NotFound)

	ghost := user.User{ID: 9999}
	_, err = f.join(t, ghost)
	wantKind(t, err, apperr.NotFound)
	if !strings.Contains(err.Error(), "user") {
		t.Errorf("err = %v, want it to name the user", err)
	}
}

func TestRequestListsAndCancel(t *testing.T) {
	ctx := context.Background()
	f := newRequestFixture(t, 5, true, 2)
	a, err := f.join(t, f.crowd[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.join(t, f.crowd[1]); err != nil {
		t.Fatal(err)
	}

	own, err := f.requests.ListByRequester(ctx, f.crowd[0].ID)
	if err != nil || len(own) != 1 || own[0].ID != a.ID {
		t.Errorf("own = %v, %v", own, err)
	}
	_, err = f.requests.ListByRequester(ctx, 9999)
	wantKind(t, err, apperr.NotFound)

	byEvent, err := f.requests.ListByEvent(ctx, f.event.ID, func(request.EventInfo) error { return nil })
	if err != nil || len(byEvent) != 2 || byEvent[0].ID > byEvent[1].ID {
		t.Errorf("byEvent = %v, %v", byEvent, err)
	}
	_, err = f.requests.ListByEvent(ctx, f.event.ID, func(request.EventInfo) error { return apperr.New(apperr.NotFound, "no") })
	wantKind(t, err, apperr.NotFound)
	_, err = f.requests.ListByEvent(ctx, 9999, func(request.EventInfo) error { return nil })
	wantKind(t, err, apperr.NotFound)

	// Cancel: the owner only, and repeatedly without harm.
	_, err = f.requests.Cancel(ctx, f.crowd[1].ID, a.ID)
	wantKind(t, err, apperr.NotFound)
	_, err = f.requests.Cancel(ctx, f.crowd[0].ID, 9999)
	wantKind(t, err, apperr.NotFound)
	for range 2 {
		c, err := f.requests.Cancel(ctx, f.crowd[0].ID, a.ID)
		if err != nil || c.Status != request.Canceled {
			t.Fatalf("Cancel = %+v, %v", c, err)
		}
	}

	// A canceled request does not block a new one, a rejected one does.
	again, err := f.join(t, f.crowd[0])
	if err != nil || again.ID == a.ID || again.Status != request.Pending {
		t.Fatalf("second request = %+v, %v", again, err)
	}
	if _, err := f.requests.Decide(ctx, f.event.ID, func(_ request.EventInfo, all []request.Request) ([]request.Request, error) {
		for _, r := range all {
			if r.ID == again.ID {
				r.Status = request.Rejected
				return []request.Request{r}, nil
			}
		}
		return nil, errors.New("request not found")
	}); err != nil {
		t.Fatal(err)
	}
	_, err = f.join(t, f.crowd[0])
	wantKind(t, err, apperr.Conflict)
	_, err = f.requests.Cancel(ctx, f.crowd[0].ID, again.ID)
	wantKind(t, err, apperr.Conflict)
}

// However many people ask at once, no more than the limit get a place.
func TestRequestLimitHoldsUnderConcurrency(t *testing.T) {
	const limit, guests = 3, 20
	f := newRequestFixture(t, limit, false, guests)

	var confirmed, refused atomic.Int32
	var wg sync.WaitGroup
	for _, u := range f.crowd {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := f.join(t, u)
			switch {
			case err == nil && r.Status == request.Confirmed:
				confirmed.Add(1)
			case err != nil:
				refused.Add(1)
			}
		}()
	}
	wg.Wait()
	if confirmed.Load() != limit || refused.Load() != guests-limit {
		t.Errorf("confirmed = %d, refused = %d; want %d and %d", confirmed.Load(), refused.Load(), limit, guests-limit)
	}
	got, err := f.events.Get(context.Background(), f.event.ID)
	if err != nil || got.ConfirmedRequests != limit {
		t.Errorf("event.ConfirmedRequests = %d, %v", got.ConfirmedRequests, err)
	}
}

func TestRequestDecideAndEventCounters(t *testing.T) {
	ctx := context.Background()
	f := newRequestFixture(t, 2, true, 4)
	for _, u := range f.crowd {
		if _, err := f.join(t, u); err != nil {
			t.Fatal(err)
		}
	}
	page := paging.Page{Size: 10}
	available := func() int {
		t.Helper()
		events, err := f.events.SearchPublic(ctx, event.PublicFilter{OnlyAvailable: true}, event.ByEventDate, page)
		if err != nil {
			t.Fatal(err)
		}
		return len(events)
	}
	if got := available(); got != 1 {
		t.Fatalf("available before = %d, want 1", got)
	}

	changed, err := f.requests.Decide(ctx, f.event.ID, func(info request.EventInfo, all []request.Request) ([]request.Request, error) {
		if info.Confirmed != 0 || len(all) != 4 {
			t.Errorf("info = %+v, %d requests", info, len(all))
		}
		return request.Moderate(info, f.author.ID, all, []int64{all[0].ID, all[1].ID}, request.Confirmed)
	})
	if err != nil || len(changed) != 4 {
		t.Fatalf("changed = %v, %v", changed, err)
	}

	got, err := f.events.Get(ctx, f.event.ID)
	if err != nil || got.ConfirmedRequests != 2 {
		t.Errorf("ConfirmedRequests = %d, %v", got.ConfirmedRequests, err)
	}
	if n := available(); n != 0 {
		t.Errorf("a full event is still listed as available")
	}
	all, _ := f.events.SearchPublic(ctx, event.PublicFilter{}, event.ByEventDate, page)
	if len(all) != 1 || all[0].ConfirmedRequests != 2 {
		t.Errorf("search = %+v", all)
	}

	// A canceled confirmed request frees a place.
	own, _ := f.requests.ListByRequester(ctx, f.crowd[0].ID)
	if _, err := f.requests.Cancel(ctx, f.crowd[0].ID, own[0].ID); err != nil {
		t.Fatal(err)
	}
	if n := available(); n != 1 {
		t.Errorf("a freed place is not seen")
	}

	// A failing decision changes nothing.
	_, err = f.requests.Decide(ctx, f.event.ID, func(request.EventInfo, []request.Request) ([]request.Request, error) {
		return nil, apperr.New(apperr.Conflict, "no")
	})
	wantKind(t, err, apperr.Conflict)
	_, err = f.requests.Decide(ctx, 9999, func(request.EventInfo, []request.Request) ([]request.Request, error) { return nil, nil })
	wantKind(t, err, apperr.NotFound)
}

func TestDeleteOfUserWithRequestsIsAConflict(t *testing.T) {
	f := newRequestFixture(t, 0, true, 1)
	if _, err := f.join(t, f.crowd[0]); err != nil {
		t.Fatal(err)
	}
	wantKind(t, f.users.Delete(context.Background(), f.crowd[0].ID), apperr.Conflict)
}

func TestCompilations(t *testing.T) {
	ctx := context.Background()
	f := newEventFixture(t)
	s := postgres.NewCompilationStore(f.pool)

	publish := func(title string, day int) int64 {
		e := f.newEvent(title, eventDate.AddDate(0, 0, day))
		e.State, e.PublishedOn = event.Published, eventDate.Add(-time.Hour)
		saved, err := f.events.Add(ctx, e)
		if err != nil {
			t.Fatal(err)
		}
		return saved.ID
	}
	late, early := publish("Позже", 5), publish("Раньше", 1)
	draft, err := f.events.Add(ctx, f.newEvent("Черновик", eventDate))
	if err != nil {
		t.Fatal(err)
	}
	titles := func(c compilation.Compilation) []string {
		var out []string
		for _, e := range c.Events {
			out = append(out, e.Title)
		}
		return out
	}

	c, err := s.Add(ctx, compilation.Draft{Title: "Летние концерты", Pinned: true, EventIDs: []int64{late, early}})
	if err != nil {
		t.Fatal(err)
	}
	if c.ID == 0 || !c.Pinned || !slices.Equal(titles(c), []string{"Раньше", "Позже"}) {
		t.Errorf("added = %+v", c)
	}
	if c.Events[0].Category.Name != "Концерты" || c.Events[0].Initiator.Name != "Автор Событий" {
		t.Errorf("event = %+v", c.Events[0])
	}

	// An empty compilation has an empty, not missing, list of events.
	empty, err := s.Add(ctx, compilation.Draft{Title: "Пустая"})
	if err != nil || empty.Events == nil || len(empty.Events) != 0 {
		t.Errorf("empty = %+v, %v", empty, err)
	}

	// Title is unique ignoring case; events must exist and be published.
	_, err = s.Add(ctx, compilation.Draft{Title: "ЛЕТНИЕ КОНЦЕРТЫ"})
	wantKind(t, err, apperr.Conflict)
	_, err = s.Add(ctx, compilation.Draft{Title: "Новая", EventIDs: []int64{early, 9999}})
	wantKind(t, err, apperr.NotFound)
	_, err = s.Add(ctx, compilation.Draft{Title: "Новая", EventIDs: []int64{draft.ID}})
	wantKind(t, err, apperr.Conflict)
	if _, err := s.Get(ctx, c.ID+2); err == nil {
		t.Error("a failed Add left a compilation behind")
	}

	// Update: partial, replaces the set of events, keeps the rest.
	title := "Осенние концерты"
	updated, err := s.Update(ctx, c.ID, compilation.Change{Title: &title})
	if err != nil || updated.Title != title || !updated.Pinned || len(updated.Events) != 2 {
		t.Errorf("renamed = %+v, %v", updated, err)
	}
	unpin, only := false, []int64{late}
	updated, err = s.Update(ctx, c.ID, compilation.Change{Pinned: &unpin, EventIDs: &only})
	if err != nil || updated.Pinned || !slices.Equal(titles(updated), []string{"Позже"}) || updated.Title != title {
		t.Errorf("changed = %+v, %v", updated, err)
	}
	none := []int64{}
	if updated, err = s.Update(ctx, c.ID, compilation.Change{EventIDs: &none}); err != nil || len(updated.Events) != 0 {
		t.Errorf("cleared = %+v, %v", updated, err)
	}
	taken := "пустая"
	_, err = s.Update(ctx, c.ID, compilation.Change{Title: &taken})
	wantKind(t, err, apperr.Conflict)
	_, err = s.Update(ctx, c.ID, compilation.Change{EventIDs: &[]int64{draft.ID}})
	wantKind(t, err, apperr.Conflict)
	_, err = s.Update(ctx, 9999, compilation.Change{Title: &title})
	wantKind(t, err, apperr.NotFound)
	if got, _ := s.Get(ctx, c.ID); len(got.Events) != 0 {
		t.Errorf("a failed Update changed the events: %+v", got)
	}

	// List.
	if _, err := s.Update(ctx, c.ID, compilation.Change{EventIDs: &[]int64{early, late}}); err != nil {
		t.Fatal(err)
	}
	pinned, others := true, false
	pin := true
	if _, err := s.Update(ctx, empty.ID, compilation.Change{Pinned: &pin}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, c.ID, compilation.Change{Pinned: &others}); err != nil {
		t.Fatal(err)
	}
	all, err := s.List(ctx, nil, paging.Page{Size: 10})
	if err != nil || len(all) != 2 || len(all[0].Events) != 2 || all[1].Events == nil {
		t.Errorf("all = %+v, %v", all, err)
	}
	if got, _ := s.List(ctx, &pinned, paging.Page{Size: 10}); len(got) != 1 || got[0].ID != empty.ID {
		t.Errorf("pinned = %+v", got)
	}
	if got, _ := s.List(ctx, &others, paging.Page{Size: 10}); len(got) != 1 || got[0].ID != c.ID {
		t.Errorf("not pinned = %+v", got)
	}
	if got, _ := s.List(ctx, nil, paging.Page{From: 1, Size: 1}); len(got) != 1 || got[0].ID != empty.ID {
		t.Errorf("second page = %+v", got)
	}

	// Delete removes the compilation and keeps the events.
	if err := s.Delete(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	wantKind(t, s.Delete(ctx, c.ID), apperr.NotFound)
	_, err = s.Get(ctx, c.ID)
	wantKind(t, err, apperr.NotFound)
	if _, err := f.events.Get(ctx, early); err != nil {
		t.Errorf("the event went with the compilation: %v", err)
	}
}

func TestComments(t *testing.T) {
	ctx := context.Background()
	f := newEventFixture(t)
	s := postgres.NewCommentStore(f.pool)

	published := f.newEvent("Концерт", eventDate)
	published.State, published.PublishedOn = event.Published, eventDate.Add(-time.Hour)
	pub, err := f.events.Add(ctx, published)
	if err != nil {
		t.Fatal(err)
	}
	other := published
	other.Title = "Другой"
	otherEvent, err := f.events.Add(ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := f.events.Add(ctx, f.newEvent("Черновик", eventDate))
	if err != nil {
		t.Fatal(err)
	}
	guest, err := f.users.Add(ctx, mustUser(t, "Гость Комментатор", "guest@example.com"))
	if err != nil {
		t.Fatal(err)
	}

	add := func(eventID, authorID int64, msg string, at time.Time) (comment.Comment, error) {
		return s.Add(ctx, comment.Comment{Event: eventID, Author: comment.Author{ID: authorID}, Message: msg, Created: at})
	}
	c1, err := add(pub.ID, guest.ID, "Первый", eventDate)
	if err != nil {
		t.Fatal(err)
	}
	if c1.ID == 0 || c1.Author.Name != "Гость Комментатор" || c1.Message != "Первый" || !c1.Created.Equal(eventDate) {
		t.Errorf("added = %+v", c1)
	}
	c2, _ := add(pub.ID, f.author.ID, "Второй", eventDate.Add(time.Hour))
	c3, _ := add(otherEvent.ID, guest.ID, "Третий", eventDate.Add(2*time.Hour))

	// What can be commented.
	_, err = add(draft.ID, guest.ID, "Рано", eventDate)
	wantKind(t, err, apperr.Conflict)
	_, err = add(9999, guest.ID, "Нет", eventDate)
	wantKind(t, err, apperr.NotFound)
	_, err = add(pub.ID, 9999, "Кто я", eventDate)
	wantKind(t, err, apperr.NotFound)
	if !strings.Contains(err.Error(), "user") {
		t.Errorf("err = %v, want it to name the user", err)
	}

	// Lists.
	page := paging.Page{Size: 10}
	messages := func(filter comment.Filter) []string {
		t.Helper()
		list, err := s.List(ctx, filter, page)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range list {
			out = append(out, c.Message)
		}
		return out
	}
	hour := func(n int) *time.Time { d := eventDate.Add(time.Duration(n) * time.Hour); return &d }
	for name, tt := range map[string]struct {
		filter comment.Filter
		want   []string
	}{
		"all":        {comment.Filter{}, []string{"Первый", "Второй", "Третий"}},
		"by event":   {comment.Filter{Events: []int64{pub.ID}}, []string{"Первый", "Второй"}},
		"by author":  {comment.Filter{Authors: []int64{guest.ID}}, []string{"Первый", "Третий"}},
		"both":       {comment.Filter{Authors: []int64{guest.ID}, Events: []int64{pub.ID}}, []string{"Первый"}},
		"range":      {comment.Filter{RangeStart: hour(1), RangeEnd: hour(1)}, []string{"Второй"}},
		"start only": {comment.Filter{RangeStart: hour(1)}, []string{"Второй", "Третий"}},
		"end only":   {comment.Filter{RangeEnd: hour(1)}, []string{"Первый", "Второй"}},
	} {
		if got := messages(tt.filter); !slices.Equal(got, tt.want) {
			t.Errorf("%s: %v, want %v", name, got, tt.want)
		}
	}
	if list, _ := s.List(ctx, comment.Filter{}, paging.Page{From: 1, Size: 1}); len(list) != 1 || list[0].ID != c2.ID {
		t.Errorf("page = %+v", list)
	}

	// Checks.
	if err := s.CheckPublished(ctx, pub.ID); err != nil {
		t.Error(err)
	}
	wantKind(t, s.CheckPublished(ctx, draft.ID), apperr.NotFound)
	wantKind(t, s.CheckPublished(ctx, 9999), apperr.NotFound)
	if err := s.CheckUser(ctx, guest.ID); err != nil {
		t.Error(err)
	}
	wantKind(t, s.CheckUser(ctx, 9999), apperr.NotFound)

	// The counter on the event.
	got, err := f.events.Get(ctx, pub.ID)
	if err != nil || got.CommentsCount != 2 {
		t.Errorf("CommentsCount = %d, %v", got.CommentsCount, err)
	}

	// Edit and delete: only the author's own.
	edited, err := s.Edit(ctx, guest.ID, c1.ID, "Исправленный")
	if err != nil || edited.Message != "Исправленный" || edited.Author.Name != "Гость Комментатор" || !edited.Created.Equal(eventDate) {
		t.Errorf("edited = %+v, %v", edited, err)
	}
	_, err = s.Edit(ctx, f.author.ID, c1.ID, "Чужой")
	wantKind(t, err, apperr.NotFound)
	_, err = s.Edit(ctx, guest.ID, 9999, "Нет")
	wantKind(t, err, apperr.NotFound)
	wantKind(t, s.DeleteOwn(ctx, f.author.ID, c1.ID), apperr.NotFound)
	if err := s.DeleteOwn(ctx, guest.ID, c1.ID); err != nil {
		t.Fatal(err)
	}
	wantKind(t, s.DeleteOwn(ctx, guest.ID, c1.ID), apperr.NotFound)
	if err := s.Delete(ctx, c3.ID); err != nil {
		t.Fatal(err)
	}
	wantKind(t, s.Delete(ctx, c3.ID), apperr.NotFound)
	if got := messages(comment.Filter{}); !slices.Equal(got, []string{"Второй"}) {
		t.Errorf("left = %v", got)
	}

	// A user with comments cannot be deleted.
	wantKind(t, f.users.Delete(ctx, f.author.ID), apperr.Conflict)
}
