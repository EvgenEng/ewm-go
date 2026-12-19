package postgres_test

import (
	"context"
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
	"github.com/EvgenEng/ewm-go/internal/ewm/event"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
	"github.com/EvgenEng/ewm-go/internal/ewm/postgres"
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
			got, err := f.events.SearchPublic(ctx, tt.filter, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(titles(got), tt.want) {
				t.Errorf("titles = %v, want %v", titles(got), tt.want)
			}
		})
	}

	page, err := f.events.SearchPublic(ctx, event.PublicFilter{}, &paging.Page{From: 1, Size: 2})
	if err != nil || !slices.Equal(titles(page), []string{"два", "три"}) {
		t.Errorf("page = %v, %v", titles(page), err)
	}
}
