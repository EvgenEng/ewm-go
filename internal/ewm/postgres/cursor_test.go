package postgres_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/EvgenEng/ewm-go/internal/ewm/category"
	"github.com/EvgenEng/ewm-go/internal/ewm/comment"
	"github.com/EvgenEng/ewm-go/internal/ewm/compilation"
	"github.com/EvgenEng/ewm-go/internal/ewm/event"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
	"github.com/EvgenEng/ewm-go/internal/ewm/postgres"
	"github.com/EvgenEng/ewm-go/internal/ewm/user"
)

// walk reads a whole list page by page with cursors and returns the items in
// the order they came. Every page but the last must be full, and the walk must
// stop: a list that never ends fails the test.
func walk[T any](t *testing.T, size int, fetch func(paging.Page) ([]T, error), next func(T) paging.Cursor) []T {
	t.Helper()
	var all []T
	page := paging.Page{Size: size}
	for range 100 {
		got, err := fetch(page)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, got...)
		if len(got) < size {
			return all
		}
		if page, err = paging.After(next(got[len(got)-1]), size); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatal("the list does not end")
	return nil
}

func byID(id int64) paging.Cursor { return paging.Cursor{Kind: paging.ByID, ID: id} }

func TestUserCursor(t *testing.T) {
	ctx := context.Background()
	s := postgres.NewUserStore(newPool(t))
	var ids []int64
	for i := range 7 {
		u, err := s.Add(ctx, mustUser(t, fmt.Sprintf("Пользователь %d", i), fmt.Sprintf("user%d@example.com", i)))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, u.ID)
	}
	idOf := func(u user.User) int64 { return u.ID }
	next := func(u user.User) paging.Cursor { return byID(u.ID) }

	all := walk(t, 3, func(p paging.Page) ([]user.User, error) { return s.List(ctx, nil, p) }, next)
	if got := mapSlice(all, idOf); !slices.Equal(got, ids) {
		t.Errorf("walk = %v, want %v", got, ids)
	}
	some := []int64{ids[1], ids[2], ids[5], ids[6]}
	filtered := walk(t, 3, func(p paging.Page) ([]user.User, error) { return s.List(ctx, some, p) }, next)
	if got := mapSlice(filtered, idOf); !slices.Equal(got, some) {
		t.Errorf("filtered walk = %v, want %v", got, some)
	}
	// users added after the cursor was taken show up, those before do not move it
	first, _ := s.List(ctx, nil, paging.Page{Size: 2})
	if _, err := s.Add(ctx, mustUser(t, "Новый", "new@example.com")); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, first[0].ID); err != nil {
		t.Fatal(err)
	}
	page, _ := paging.After(next(first[1]), 100)
	rest, err := s.List(ctx, nil, page)
	if err != nil || len(rest) != 6 || rest[0].ID != ids[2] {
		t.Errorf("after changes: %+v, %v", rest, err)
	}
}

func TestCategoryCursor(t *testing.T) {
	ctx := context.Background()
	s := postgres.NewCategoryStore(newPool(t))
	for i := range 5 {
		if _, err := s.Add(ctx, category.Category{Name: fmt.Sprintf("c%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	all := walk(t, 2, func(p paging.Page) ([]category.Category, error) { return s.List(ctx, p) },
		func(c category.Category) paging.Cursor { return byID(c.ID) })
	if got := mapSlice(all, func(c category.Category) string { return c.Name }); !slices.Equal(got, []string{"c0", "c1", "c2", "c3", "c4"}) {
		t.Errorf("walk = %v", got)
	}
}

func TestEventCursorsById(t *testing.T) {
	ctx := context.Background()
	f := newEventFixture(t)
	other, err := f.users.Add(ctx, mustUser(t, "Другой Автор", "other@example.com"))
	if err != nil {
		t.Fatal(err)
	}
	var mine, published []int64
	for i := range 7 {
		e := f.newEvent(fmt.Sprintf("событие %d", i), eventDate.AddDate(0, 0, 7-i))
		if i%3 == 1 {
			e.Initiator.ID = other.ID
		}
		if i%2 == 0 {
			e.State, e.PublishedOn = event.Published, eventDate.Add(-time.Hour)
		}
		saved, err := f.events.Add(ctx, e)
		if err != nil {
			t.Fatal(err)
		}
		if e.Initiator.ID == f.author.ID {
			mine = append(mine, saved.ID)
		}
		if e.State == event.Published {
			published = append(published, saved.ID)
		}
	}
	idOf := func(e event.Event) int64 { return e.ID }
	next := func(e event.Event) paging.Cursor { return byID(e.ID) }

	own := walk(t, 2, func(p paging.Page) ([]event.Event, error) { return f.events.ListByInitiator(ctx, f.author.ID, p) }, next)
	if got := mapSlice(own, idOf); !slices.Equal(got, mine) {
		t.Errorf("events of the author: %v, want %v", got, mine)
	}
	found := walk(t, 3, func(p paging.Page) ([]event.Event, error) {
		return f.events.Search(ctx, event.AdminFilter{States: []event.State{event.Published}}, p)
	}, next)
	if got := mapSlice(found, idOf); !slices.Equal(got, published) {
		t.Errorf("published events: %v, want %v", got, published)
	}
}

func TestCompilationCursor(t *testing.T) {
	ctx := context.Background()
	f := newEventFixture(t)
	s := postgres.NewCompilationStore(f.pool)
	var pinned []int64
	for i := range 6 {
		c, err := s.Add(ctx, compilation.Draft{Title: fmt.Sprintf("подборка %d", i), Pinned: i%2 == 0})
		if err != nil {
			t.Fatal(err)
		}
		if c.Pinned {
			pinned = append(pinned, c.ID)
		}
	}
	yes := true
	got := walk(t, 2, func(p paging.Page) ([]compilation.Compilation, error) { return s.List(ctx, &yes, p) },
		func(c compilation.Compilation) paging.Cursor { return byID(c.ID) })
	if ids := mapSlice(got, func(c compilation.Compilation) int64 { return c.ID }); !slices.Equal(ids, pinned) {
		t.Errorf("pinned compilations: %v, want %v", ids, pinned)
	}
}

func mapSlice[T, R any](in []T, f func(T) R) []R {
	out := make([]R, len(in))
	for i, v := range in {
		out[i] = f(v)
	}
	return out
}

// Comments are ordered by the time they were made, then by ID, and several
// comments may share a moment: the cursor must not skip or repeat them.
func TestCommentCursorWithEqualTimes(t *testing.T) {
	ctx := context.Background()
	f := newEventFixture(t)
	s := postgres.NewCommentStore(f.pool)
	e := f.newEvent("Концерт", eventDate)
	e.State, e.PublishedOn = event.Published, eventDate.Add(-time.Hour)
	pub, err := f.events.Add(ctx, e)
	if err != nil {
		t.Fatal(err)
	}
	var want []int64
	for i := range 9 {
		// three moments, three comments in each
		at := eventDate.Add(time.Duration(i/3) * time.Minute).Add(123456 * time.Microsecond)
		c, err := s.Add(ctx, comment.Comment{Event: pub.ID, Author: comment.Author{ID: f.author.ID}, Message: fmt.Sprintf("комментарий %d", i), Created: at})
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, c.ID)
	}
	for _, size := range []int{1, 2, 4} {
		all := walk(t, size, func(p paging.Page) ([]comment.Comment, error) { return s.List(ctx, comment.Filter{}, p) },
			func(c comment.Comment) paging.Cursor {
				return paging.Cursor{Kind: paging.ByCreated, ID: c.ID, At: c.Created}
			})
		if got := mapSlice(all, func(c comment.Comment) int64 { return c.ID }); !slices.Equal(got, want) {
			t.Errorf("size %d: walk = %v, want %v", size, got, want)
		}
	}
}

// Events are listed by date or by views, and both keys repeat: the walk must
// give every event once, in the order of a single big page.
func TestPublicEventCursors(t *testing.T) {
	ctx := context.Background()
	f := newEventFixture(t)
	views := map[int64]int64{}
	for i := range 12 {
		e := f.newEvent(fmt.Sprintf("событие %d", i), eventDate.AddDate(0, 0, i/4)) // four events a day
		e.State, e.PublishedOn = event.Published, eventDate.Add(-time.Hour)
		saved, err := f.events.Add(ctx, e)
		if err != nil {
			t.Fatal(err)
		}
		views[saved.ID] = int64(i % 3 * 10) // three values of views
	}
	if _, err := f.events.SetViews(ctx, views); err != nil {
		t.Fatal(err)
	}
	idOf := func(e event.Event) int64 { return e.ID }

	for _, tt := range []struct {
		sort event.Sort
		kind paging.Kind
	}{{event.ByEventDate, paging.ByDate}, {event.ByViews, paging.ByViews}} {
		whole, err := f.events.SearchPublic(ctx, event.PublicFilter{}, tt.sort, paging.Page{Size: 100})
		if err != nil || len(whole) != 12 {
			t.Fatalf("%s: %d events, %v", tt.kind, len(whole), err)
		}
		want := mapSlice(whole, idOf)
		for _, size := range []int{1, 5, 12} {
			got := walk(t, size, func(p paging.Page) ([]event.Event, error) {
				return f.events.SearchPublic(ctx, event.PublicFilter{}, tt.sort, p)
			}, func(e event.Event) paging.Cursor {
				return paging.Cursor{Kind: tt.kind, ID: e.ID, At: e.EventDate, Views: e.Views}
			})
			if ids := mapSlice(got, idOf); !slices.Equal(ids, want) {
				t.Errorf("%s, size %d: walk = %v, want %v", tt.kind, size, ids, want)
			}
		}
	}
}
