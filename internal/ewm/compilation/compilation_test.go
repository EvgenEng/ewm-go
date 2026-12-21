package compilation_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/compilation"
	"github.com/EvgenEng/ewm-go/internal/ewm/event"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
)

type fakeStore struct {
	err    error
	draft  compilation.Draft
	change compilation.Change
	list   []compilation.Compilation
}

func (f *fakeStore) Add(_ context.Context, d compilation.Draft) (compilation.Compilation, error) {
	f.draft = d
	return compilation.Compilation{ID: 1, Title: d.Title, Pinned: d.Pinned, Events: events(d.EventIDs...)}, f.err
}

func (f *fakeStore) Update(_ context.Context, id int64, c compilation.Change) (compilation.Compilation, error) {
	f.change = c
	return compilation.Compilation{ID: id, Events: events(1)}, f.err
}

func (f *fakeStore) Delete(context.Context, int64) error { return f.err }

func (f *fakeStore) Get(_ context.Context, id int64) (compilation.Compilation, error) {
	return compilation.Compilation{ID: id, Events: events(1, 2)}, f.err
}

func (f *fakeStore) List(context.Context, *bool, paging.Page) ([]compilation.Compilation, error) {
	return f.list, f.err
}

func events(ids ...int64) []event.Event {
	var out []event.Event
	for _, id := range ids {
		out = append(out, event.Event{ID: id})
	}
	return out
}

func wantKind(t *testing.T, err error, want apperr.Kind) {
	t.Helper()
	kind, ok := apperr.KindOf(err)
	if !ok || kind != want {
		t.Fatalf("err = %v, want an error of kind %v", err, want)
	}
}

func TestCreateNormalizesInput(t *testing.T) {
	store := &fakeStore{}
	svc := compilation.NewService(store)

	c, err := svc.Create(context.Background(), compilation.NewInput{Title: "  Летние концерты ", Pinned: true, EventIDs: []int64{3, 1, 3, 2}})
	if err != nil {
		t.Fatal(err)
	}
	if store.draft.Title != "Летние концерты" || !slices.Equal(store.draft.EventIDs, []int64{1, 2, 3}) || !store.draft.Pinned {
		t.Errorf("draft = %+v", store.draft)
	}
	if c.ID != 1 {
		t.Errorf("c = %+v", c)
	}
}

func TestCreateValidation(t *testing.T) {
	svc := compilation.NewService(&fakeStore{})
	for name, in := range map[string]compilation.NewInput{
		"empty title":  {Title: ""},
		"blank title":  {Title: "   "},
		"long title":   {Title: strings.Repeat("я", 51)},
		"bad event id": {Title: "Тема", EventIDs: []int64{1, 0}},
	} {
		_, err := svc.Create(context.Background(), in)
		if k, ok := apperr.KindOf(err); !ok || k != apperr.Invalid {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if _, err := svc.Create(context.Background(), compilation.NewInput{Title: strings.Repeat("я", 50)}); err != nil {
		t.Errorf("a title of the longest size: %v", err)
	}
}

func TestUpdate(t *testing.T) {
	store := &fakeStore{}
	svc := compilation.NewService(store)
	title, pinned, ids := "  Новая ", true, []int64{5, 4, 5}

	if _, err := svc.Update(context.Background(), 7, compilation.Patch{Title: &title, Pinned: &pinned, EventIDs: &ids}); err != nil {
		t.Fatal(err)
	}
	c := store.change
	if *c.Title != "Новая" || !*c.Pinned || !slices.Equal(*c.EventIDs, []int64{4, 5}) {
		t.Errorf("change = %+v", c)
	}

	if _, err := svc.Update(context.Background(), 7, compilation.Patch{}); err != nil {
		t.Fatal(err)
	}
	if store.change.Title != nil || store.change.Pinned != nil || store.change.EventIDs != nil {
		t.Errorf("an empty patch changed %+v", store.change)
	}

	empty := []int64{}
	if _, err := svc.Update(context.Background(), 7, compilation.Patch{EventIDs: &empty}); err != nil || store.change.EventIDs == nil {
		t.Errorf("an empty list must clear the events: %v, %+v", err, store.change)
	}

	bad, badIDs := "", []int64{-1}
	_, err := svc.Update(context.Background(), 7, compilation.Patch{Title: &bad})
	wantKind(t, err, apperr.Invalid)
	_, err = svc.Update(context.Background(), 7, compilation.Patch{EventIDs: &badIDs})
	wantKind(t, err, apperr.Invalid)
}

func TestEventsKeepTheViewsTheyWereStoredWith(t *testing.T) {
	withViews := func(id, views int64) event.Event { return event.Event{ID: id, Views: views} }
	store := &fakeStore{list: []compilation.Compilation{
		{ID: 1, Events: []event.Event{withViews(1, 10), withViews(2, 20)}}, {ID: 2},
	}}
	svc := compilation.NewService(store)

	list, err := svc.List(context.Background(), nil, paging.Page{Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	if list[0].Events[1].Views != 20 || len(list[1].Events) != 0 {
		t.Errorf("list = %+v", list)
	}
}

func TestStoreErrorsAreWrapped(t *testing.T) {
	boom := errors.New("db down")
	svc := compilation.NewService(&fakeStore{err: boom})
	ctx := context.Background()
	title := "Тема"

	checks := map[string]error{}
	_, checks["create"] = svc.Create(ctx, compilation.NewInput{Title: "Тема"})
	_, checks["update"] = svc.Update(ctx, 1, compilation.Patch{Title: &title})
	checks["delete"] = svc.Delete(ctx, 1)
	_, checks["get"] = svc.Get(ctx, 1)
	_, checks["list"] = svc.List(ctx, nil, paging.Page{Size: 10})
	for name, err := range checks {
		if !errors.Is(err, boom) {
			t.Errorf("%s: err = %v, want it to wrap the store's error", name, err)
		}
	}
}

func TestTitleKey(t *testing.T) {
	if compilation.TitleKey("ЛЕТНИЕ Концерты") != compilation.TitleKey("летние концерты") {
		t.Error("keys differ by case")
	}
}
