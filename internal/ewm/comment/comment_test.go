package comment_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/comment"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
)

type fakeStore struct {
	err         error
	added       comment.Comment
	edited      string
	filter      comment.Filter
	checked     []string
	checkResult error
}

func (f *fakeStore) Add(_ context.Context, c comment.Comment) (comment.Comment, error) {
	f.added = c
	c.ID = 1
	return c, f.err
}

func (f *fakeStore) Edit(_ context.Context, authorID, id int64, message string) (comment.Comment, error) {
	f.edited = message
	return comment.Comment{ID: id, Author: comment.Author{ID: authorID}, Message: message}, f.err
}

func (f *fakeStore) DeleteOwn(context.Context, int64, int64) error { return f.err }
func (f *fakeStore) Delete(context.Context, int64) error           { return f.err }

func (f *fakeStore) List(_ context.Context, flt comment.Filter, _ paging.Page) ([]comment.Comment, error) {
	f.filter = flt
	return []comment.Comment{{ID: 1}}, f.err
}

func (f *fakeStore) CheckPublished(context.Context, int64) error {
	f.checked = append(f.checked, "event")
	return f.checkResult
}

func (f *fakeStore) CheckUser(context.Context, int64) error {
	f.checked = append(f.checked, "user")
	return f.checkResult
}

func wantKind(t *testing.T, err error, want apperr.Kind) {
	t.Helper()
	kind, ok := apperr.KindOf(err)
	if !ok || kind != want {
		t.Fatalf("err = %v, want an error of kind %v", err, want)
	}
}

var now = time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)

func TestCreateAndEdit(t *testing.T) {
	ctx := context.Background()
	store := &fakeStore{}
	svc := comment.NewService(store, comment.WithClock(func() time.Time { return now }))

	c, err := svc.Create(ctx, 7, 4, "  Отличное событие  ")
	if err != nil {
		t.Fatal(err)
	}
	if store.added.Message != "Отличное событие" || store.added.Author.ID != 7 || store.added.Event != 4 || !c.Created.Equal(now) {
		t.Errorf("added = %+v, saved = %+v", store.added, c)
	}
	if e, err := svc.Edit(ctx, 7, 1, " Исправлено "); err != nil || e.Message != "Исправлено" {
		t.Errorf("Edit = %+v, %v", e, err)
	}

	for name, msg := range map[string]string{
		"empty": "", "blank": "     ", "short": "да", "long": strings.Repeat("я", 2001),
	} {
		_, err := svc.Create(ctx, 7, 4, msg)
		if k, ok := apperr.KindOf(err); !ok || k != apperr.Invalid {
			t.Errorf("create %s: err = %v", name, err)
		}
		_, err = svc.Edit(ctx, 7, 1, msg)
		if k, ok := apperr.KindOf(err); !ok || k != apperr.Invalid {
			t.Errorf("edit %s: err = %v", name, err)
		}
	}
	if _, err := svc.Create(ctx, 7, 4, strings.Repeat("я", 2000)); err != nil {
		t.Errorf("the longest message: %v", err)
	}
	if _, err := svc.Create(ctx, 7, 4, "ага!"); err != nil {
		t.Errorf("a short message: %v", err)
	}
}

func TestLists(t *testing.T) {
	ctx := context.Background()
	store := &fakeStore{}
	svc := comment.NewService(store)
	page := paging.Page{Size: 10}
	start, end := now, now.Add(-time.Hour)

	// The path decides whose comments are listed, whatever the filter says.
	if _, err := svc.ListByEvent(ctx, 4, comment.Filter{Authors: []int64{9}, Events: []int64{8}}, page); err != nil {
		t.Fatal(err)
	}
	if len(store.filter.Events) != 1 || store.filter.Events[0] != 4 || store.filter.Authors != nil || store.checked[0] != "event" {
		t.Errorf("filter = %+v, checked = %v", store.filter, store.checked)
	}
	if _, err := svc.ListByUser(ctx, 7, comment.Filter{Authors: []int64{9}, Events: []int64{8}}, page); err != nil {
		t.Fatal(err)
	}
	if len(store.filter.Authors) != 1 || store.filter.Authors[0] != 7 || store.filter.Events != nil || store.checked[1] != "user" {
		t.Errorf("filter = %+v, checked = %v", store.filter, store.checked)
	}
	if _, err := svc.Search(ctx, comment.Filter{Authors: []int64{9}}, page); err != nil || store.filter.Authors[0] != 9 {
		t.Errorf("Search: %v, %+v", err, store.filter)
	}

	bad := comment.Filter{RangeStart: &start, RangeEnd: &end}
	_, err := svc.ListByEvent(ctx, 4, bad, page)
	wantKind(t, err, apperr.Invalid)
	_, err = svc.ListByUser(ctx, 7, bad, page)
	wantKind(t, err, apperr.Invalid)
	_, err = svc.Search(ctx, bad, page)
	wantKind(t, err, apperr.Invalid)

	store.checkResult = apperr.New(apperr.NotFound, "no")
	_, err = svc.ListByEvent(ctx, 4, comment.Filter{}, page)
	wantKind(t, err, apperr.NotFound)
	_, err = svc.ListByUser(ctx, 7, comment.Filter{}, page)
	wantKind(t, err, apperr.NotFound)
}

func TestStoreErrorsAreWrapped(t *testing.T) {
	boom := errors.New("db down")
	svc := comment.NewService(&fakeStore{err: boom})
	ctx := context.Background()
	page := paging.Page{Size: 10}

	checks := map[string]error{}
	_, checks["create"] = svc.Create(ctx, 1, 1, "хорошо")
	_, checks["edit"] = svc.Edit(ctx, 1, 1, "хорошо")
	checks["delete own"] = svc.DeleteOwn(ctx, 1, 1)
	checks["delete"] = svc.Delete(ctx, 1)
	_, checks["by event"] = svc.ListByEvent(ctx, 1, comment.Filter{}, page)
	_, checks["by user"] = svc.ListByUser(ctx, 1, comment.Filter{}, page)
	_, checks["search"] = svc.Search(ctx, comment.Filter{}, page)
	for name, err := range checks {
		if !errors.Is(err, boom) {
			t.Errorf("%s: err = %v, want it to wrap the store's error", name, err)
		}
	}
}
