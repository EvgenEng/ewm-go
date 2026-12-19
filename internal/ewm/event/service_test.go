package event_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/event"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
)

type memStore struct {
	err    error
	stored event.Event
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
