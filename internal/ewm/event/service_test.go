package event_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/event"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
)

type memStore struct {
	err    error
	stored event.Event
	public []event.Event
}

func (m *memStore) Add(_ context.Context, e event.Event) (event.Event, error) {
	e.ID = 1
	m.stored = e
	return e, m.err
}

func (m *memStore) Get(context.Context, int64) (event.Event, error) { return m.stored, m.err }

func (m *memStore) ListByInitiator(context.Context, int64, paging.Page) ([]event.Event, error) {
	return []event.Event{m.stored}, m.err
}

func (m *memStore) Search(context.Context, event.AdminFilter, paging.Page) ([]event.Event, error) {
	return []event.Event{m.stored}, m.err
}

func (m *memStore) SearchPublic(context.Context, event.PublicFilter, *paging.Page) ([]event.Event, error) {
	return slices.Clone(m.public), m.err
}

func (m *memStore) Modify(_ context.Context, _ int64, change func(event.Event) (event.Event, error)) (event.Event, error) {
	if m.err != nil {
		return event.Event{}, m.err
	}
	e, err := change(m.stored)
	if err == nil {
		m.stored = e
	}
	return e, err
}

func newSvc(store event.Store) *event.Service {
	return event.NewService(store, event.WithClock(func() time.Time { return now }))
}

func TestServiceLifecycle(t *testing.T) {
	ctx := context.Background()
	store := &memStore{}
	svc := newSvc(store)

	created, err := svc.Create(ctx, 10, event.NewInput{
		Title: "Концерт", Annotation: "Аннотация длиной больше двадцати", Description: "Описание длиной больше двадцати",
		CategoryID: 1, EventDate: now.Add(48 * time.Hour), RequestModeration: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.State != event.Pending || created.Initiator.ID != 10 || !created.CreatedOn.Equal(now) {
		t.Errorf("created = %+v", created)
	}

	if _, err := svc.GetByUser(ctx, 10, 1); err != nil {
		t.Errorf("author: %v", err)
	}
	_, err = svc.GetByUser(ctx, 11, 1)
	wantKind(t, err, apperr.NotFound)

	if _, err := svc.UpdateByUser(ctx, 11, 1, event.Patch{}, event.NoUserAction); err == nil {
		t.Error("a stranger changed the event")
	}
	_, err = svc.UpdateByUser(ctx, 10, 1, event.Patch{Title: ptr("x")}, event.NoUserAction)
	wantKind(t, err, apperr.Invalid)

	published, err := svc.UpdateByAdmin(ctx, 1, event.Patch{}, event.PublishEvent)
	if err != nil || published.State != event.Published || !published.PublishedOn.Equal(now) {
		t.Errorf("published = %+v, %v", published, err)
	}
	_, err = svc.UpdateByAdmin(ctx, 1, event.Patch{Paid: ptr(true)}, event.AdminAction("DANCE"))
	if err != nil {
		t.Errorf("an unparsed action is the caller's business, got %v", err)
	}
	_, err = svc.UpdateByAdmin(ctx, 1, event.Patch{Title: ptr("x")}, event.NoAdminAction)
	wantKind(t, err, apperr.Invalid)

	if list, err := svc.ListByUser(ctx, 10, paging.Page{Size: 10}); err != nil || len(list) != 1 {
		t.Errorf("list = %v, %v", list, err)
	}
}

func TestServiceSearchRange(t *testing.T) {
	svc := newSvc(&memStore{})
	late, early := now.Add(time.Hour), now
	_, err := svc.Search(context.Background(), event.AdminFilter{RangeStart: &late, RangeEnd: &early}, paging.Page{Size: 10})
	wantKind(t, err, apperr.Invalid)
	if _, err := svc.Search(context.Background(), event.AdminFilter{RangeStart: &early, RangeEnd: &late}, paging.Page{Size: 10}); err != nil {
		t.Error(err)
	}
}

func TestServiceStoreErrorsAreWrapped(t *testing.T) {
	boom := errors.New("db down")
	svc := newSvc(&memStore{err: boom})
	ctx := context.Background()
	page := paging.Page{Size: 10}

	checks := map[string]error{}
	_, checks["create"] = svc.Create(ctx, 1, event.NewInput{
		Title: "Концерт", Annotation: "Аннотация длиной больше двадцати", Description: "Описание длиной больше двадцати",
		CategoryID: 1, EventDate: now.Add(48 * time.Hour),
	})
	_, checks["list"] = svc.ListByUser(ctx, 1, page)
	_, checks["get"] = svc.GetByUser(ctx, 1, 1)
	_, checks["search"] = svc.Search(ctx, event.AdminFilter{}, page)
	_, checks["user update"] = svc.UpdateByUser(ctx, 1, 1, event.Patch{}, event.NoUserAction)
	_, checks["admin update"] = svc.UpdateByAdmin(ctx, 1, event.Patch{}, event.NoAdminAction)
	for name, err := range checks {
		if !errors.Is(err, boom) {
			t.Errorf("%s: err = %v, want it to wrap the store's error", name, err)
		}
	}
}

type fakeStats struct {
	hits     []event.Visit
	hitErr   error
	views    map[int64]int64
	viewsErr error
}

func (f *fakeStats) RecordHit(_ context.Context, uri, ip string) error {
	f.hits = append(f.hits, event.Visit{URI: uri, IP: ip})
	return f.hitErr
}

func (f *fakeStats) Views(context.Context, []int64) (map[int64]int64, error) {
	return f.views, f.viewsErr
}

func published(id int64) event.Event {
	e := stored(event.Published, now.Add(24*time.Hour))
	e.ID = id
	return e
}

func TestSearchPublicSortsByViews(t *testing.T) {
	store := &memStore{public: []event.Event{published(1), published(2), published(3), published(4)}}
	stats := &fakeStats{views: map[int64]int64{1: 5, 2: 50, 3: 5, 4: 20}}
	svc := event.NewService(store, event.WithStats(stats), event.WithClock(func() time.Time { return now }))

	ids := func(events []event.Event) []int64 {
		var out []int64
		for _, e := range events {
			out = append(out, e.ID)
		}
		return out
	}
	visit := event.Visit{URI: "/events", IP: "10.0.0.1"}
	got, err := svc.SearchPublic(context.Background(), event.PublicFilter{}, event.ByViews, paging.Page{From: 0, Size: 3}, visit)
	if err != nil {
		t.Fatal(err)
	}
	// Equal views keep the order by date that the store gave.
	if want := []int64{2, 4, 1}; !slices.Equal(ids(got), want) {
		t.Errorf("ids = %v, want %v", ids(got), want)
	}
	if got[0].Views != 50 {
		t.Errorf("views = %d", got[0].Views)
	}
	if len(stats.hits) != 1 || stats.hits[0] != visit {
		t.Errorf("hits = %v", stats.hits)
	}

	got, _ = svc.SearchPublic(context.Background(), event.PublicFilter{}, event.ByViews, paging.Page{From: 3, Size: 3}, visit)
	if !slices.Equal(ids(got), []int64{3}) {
		t.Errorf("second page = %v", ids(got))
	}
	got, _ = svc.SearchPublic(context.Background(), event.PublicFilter{}, event.ByViews, paging.Page{From: 10, Size: 3}, visit)
	if len(got) != 0 {
		t.Errorf("page past the end = %v", ids(got))
	}

	got, _ = svc.SearchPublic(context.Background(), event.PublicFilter{}, event.ByEventDate, paging.Page{Size: 10}, visit)
	if !slices.Equal(ids(got), []int64{1, 2, 3, 4}) {
		t.Errorf("by date = %v", ids(got))
	}
}

func TestSearchPublicRules(t *testing.T) {
	svc := event.NewService(&memStore{}, event.WithClock(func() time.Time { return now }))
	ctx := context.Background()
	page := paging.Page{Size: 10}

	late, early := now.Add(time.Hour), now
	_, err := svc.SearchPublic(ctx, event.PublicFilter{RangeStart: &late, RangeEnd: &early}, event.ByEventDate, page, event.Visit{})
	wantKind(t, err, apperr.Invalid)
	_, err = svc.SearchPublic(ctx, event.PublicFilter{Text: strings.Repeat("я", event.MaxTextQuery+1)}, event.ByEventDate, page, event.Visit{})
	wantKind(t, err, apperr.Invalid)
	// A lone upper bound is taken as it is, without the "upcoming" default.
	past := now.Add(-time.Hour)
	if _, err = svc.SearchPublic(ctx, event.PublicFilter{RangeEnd: &past}, event.ByEventDate, page, event.Visit{}); err != nil {
		t.Errorf("lone rangeEnd: %v", err)
	}
}

func TestSearchPublicDefaultsToUpcoming(t *testing.T) {
	var seen event.PublicFilter
	store := &spyStore{memStore: memStore{}, seen: &seen}
	svc := event.NewService(store, event.WithClock(func() time.Time { return now }))
	if _, err := svc.SearchPublic(context.Background(), event.PublicFilter{Text: "  Рок  "}, event.ByEventDate, paging.Page{Size: 10}, event.Visit{}); err != nil {
		t.Fatal(err)
	}
	if seen.RangeStart == nil || !seen.RangeStart.Equal(now) || seen.Text != "Рок" {
		t.Errorf("store saw %+v", seen)
	}
}

type spyStore struct {
	memStore
	seen *event.PublicFilter
}

func (s *spyStore) SearchPublic(_ context.Context, f event.PublicFilter, _ *paging.Page) ([]event.Event, error) {
	*s.seen = f
	return nil, nil
}

func TestGetPublic(t *testing.T) {
	ctx := context.Background()
	stats := &fakeStats{views: map[int64]int64{1: 9}}
	store := &memStore{stored: published(1)}
	svc := event.NewService(store, event.WithStats(stats), event.WithClock(func() time.Time { return now }))

	e, err := svc.GetPublic(ctx, 1, event.Visit{URI: "/events/1", IP: "10.0.0.1"})
	if err != nil || e.Views != 9 || len(stats.hits) != 1 {
		t.Errorf("e = %+v, err = %v, hits = %v", e, err, stats.hits)
	}

	// An unpublished event is invisible and its request is not counted.
	store.stored = stored(event.Pending, now.Add(time.Hour))
	_, err = svc.GetPublic(ctx, 5, event.Visit{URI: "/events/5", IP: "10.0.0.1"})
	wantKind(t, err, apperr.NotFound)
	if len(stats.hits) != 1 {
		t.Errorf("hits = %v", stats.hits)
	}
}

func TestPublicPagesSurviveBrokenStatistics(t *testing.T) {
	ctx := context.Background()
	stats := &fakeStats{hitErr: errors.New("down"), viewsErr: errors.New("down")}
	svc := event.NewService(&memStore{stored: published(1), public: []event.Event{published(1)}},
		event.WithStats(stats), event.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
		event.WithClock(func() time.Time { return now }))

	e, err := svc.GetPublic(ctx, 1, event.Visit{})
	if err != nil || e.Views != 0 {
		t.Errorf("GetPublic = %+v, %v", e, err)
	}
	list, err := svc.SearchPublic(ctx, event.PublicFilter{}, event.ByViews, paging.Page{Size: 10}, event.Visit{})
	if err != nil || len(list) != 1 {
		t.Errorf("SearchPublic = %v, %v", list, err)
	}
}

func TestParseSort(t *testing.T) {
	for in, want := range map[string]event.Sort{"": event.ByEventDate, "EVENT_DATE": event.ByEventDate, "VIEWS": event.ByViews} {
		if got, err := event.ParseSort(in); err != nil || got != want {
			t.Errorf("ParseSort(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := event.ParseSort("views"); err == nil {
		t.Error("lower case accepted")
	}
}
