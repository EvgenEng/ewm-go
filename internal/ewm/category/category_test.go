package category_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/category"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
)

func TestNew(t *testing.T) {
	c, err := category.New("  Концерты ")
	if err != nil || c.Name != "Концерты" {
		t.Fatalf("New = %+v, %v", c, err)
	}
	if _, err := category.New(strings.Repeat("я", 50)); err != nil {
		t.Errorf("longest name rejected: %v", err)
	}
	for _, name := range []string{"", "   ", strings.Repeat("я", 51)} {
		_, err := category.New(name)
		if kind, ok := apperr.KindOf(err); !ok || kind != apperr.Invalid {
			t.Errorf("New(%q) err = %v, want an invalid-input error", name, err)
		}
	}
}

func TestNameKey(t *testing.T) {
	if category.NameKey("Концерты") != category.NameKey("КОНЦЕРТЫ") {
		t.Error("names that differ only in case have different keys")
	}
	if category.NameKey("Концерты") == category.NameKey("Театры") {
		t.Error("different names share a key")
	}
}

type fakeStore struct {
	last category.Category
	err  error
}

func (f *fakeStore) Add(_ context.Context, c category.Category) (category.Category, error) {
	c.ID = 1
	f.last = c
	return c, f.err
}

func (f *fakeStore) Update(_ context.Context, c category.Category) (category.Category, error) {
	f.last = c
	return c, f.err
}

func (f *fakeStore) Delete(context.Context, int64) error { return f.err }

func (f *fakeStore) Get(context.Context, int64) (category.Category, error) {
	return category.Category{ID: 7, Name: "x"}, f.err
}

func (f *fakeStore) List(context.Context, paging.Page) ([]category.Category, error) {
	return []category.Category{{ID: 1, Name: "x"}}, f.err
}

func TestServiceValidatesBeforeStoring(t *testing.T) {
	store := &fakeStore{}
	svc := category.NewService(store)

	if _, err := svc.Create(context.Background(), " "); err == nil {
		t.Error("blank name accepted by Create")
	}
	if _, err := svc.Rename(context.Background(), 3, ""); err == nil {
		t.Error("blank name accepted by Rename")
	}
	if store.last != (category.Category{}) {
		t.Errorf("invalid input reached the store: %+v", store.last)
	}
}

func TestServiceRename(t *testing.T) {
	store := &fakeStore{}
	svc := category.NewService(store)

	c, err := svc.Rename(context.Background(), 3, " Театры ")
	if err != nil {
		t.Fatal(err)
	}
	if c != (category.Category{ID: 3, Name: "Театры"}) || store.last != c {
		t.Errorf("got %+v, store saw %+v", c, store.last)
	}
}

func TestServiceKeepsErrorKinds(t *testing.T) {
	notFound := apperr.New(apperr.NotFound, "gone")
	svc := category.NewService(&fakeStore{err: notFound})
	ctx := context.Background()

	checks := map[string]error{}
	_, checks["Create"] = svc.Create(ctx, "x")
	_, checks["Rename"] = svc.Rename(ctx, 1, "x")
	checks["Delete"] = svc.Delete(ctx, 1)
	_, checks["Get"] = svc.Get(ctx, 1)
	_, checks["List"] = svc.List(ctx, paging.Page{Size: 10})

	for name, err := range checks {
		if !errors.Is(err, notFound) {
			t.Errorf("%s: err = %v, want the store's error to survive wrapping", name, err)
		}
	}
}

func TestServiceSuccess(t *testing.T) {
	svc := category.NewService(&fakeStore{})
	ctx := context.Background()

	if c, err := svc.Create(ctx, "Концерты"); err != nil || c.ID != 1 {
		t.Errorf("Create = %+v, %v", c, err)
	}
	if c, err := svc.Get(ctx, 7); err != nil || c.ID != 7 {
		t.Errorf("Get = %+v, %v", c, err)
	}
	if cats, err := svc.List(ctx, paging.Page{Size: 10}); err != nil || len(cats) != 1 {
		t.Errorf("List = %+v, %v", cats, err)
	}
	if err := svc.Delete(ctx, 1); err != nil {
		t.Errorf("Delete = %v", err)
	}
}
