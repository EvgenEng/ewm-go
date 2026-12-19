package user_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
	"github.com/EvgenEng/ewm-go/internal/ewm/user"
)

func TestNew(t *testing.T) {
	t.Run("trims and keeps the data", func(t *testing.T) {
		u, err := user.New("  Иван Петров ", " ivan.petrov@practicummail.ru ")
		if err != nil {
			t.Fatal(err)
		}
		if u.Name != "Иван Петров" || u.Email != "ivan.petrov@practicummail.ru" || u.ID != 0 {
			t.Errorf("got %+v", u)
		}
	})

	long := func(n int) string { return strings.Repeat("a", n) }
	tests := []struct {
		name, userName, email, field string
	}{
		{"blank name", "   ", "a@b.co", "name"},
		{"one letter name", "И", "a@b.co", "name"},
		{"too long name", long(251), "a@b.co", "name"},
		{"blank email", "Иван", " ", "email"},
		{"short email", "Иван", "a@b.c", "email"},
		{"too long email", "Иван", long(250) + "@b.co", "email"},
		{"no at sign", "Иван", "ivan.example.com", "email"},
		{"no domain", "Иван", "ivan@", "email"},
		{"no dot in domain", "Иван", "ivan@localhost", "email"},
		{"two at signs", "Иван", "iv@an@example.com", "email"},
		{"display name", "Иван", "Ivan <ivan@example.com>", "email"},
		{"space inside", "Иван", "iv an@example.com", "email"},
		{"local part over 64", "Иван", long(65) + "@example.com", "email"},
		{"domain label over 63", "Иван", "ivan@" + long(64) + ".com", "email"},
		{"empty domain label", "Иван", "ivan@example..com", "email"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := user.New(tt.userName, tt.email)
			kind, ok := apperr.KindOf(err)
			if !ok || kind != apperr.Invalid {
				t.Fatalf("err = %v, want an invalid-input error", err)
			}
			if !strings.HasPrefix(err.Error(), tt.field+":") {
				t.Errorf("err = %q, want it to start with %q", err, tt.field+":")
			}
		})
	}

	boundary := []struct{ name, userName, email string }{
		{"two letter name", "Ян", "a@b.co"},
		{"longest name", strings.Repeat("я", 250), "a@b.co"},
		{"local part of 64", "Иван", long(64) + "@example.com"},
		{"domain label of 63", "Иван", "ivan@" + long(63) + ".com"},
		{"plus tag", "Иван", "ivan+news@example.com"},
	}
	for _, tt := range boundary {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := user.New(tt.userName, tt.email); err != nil {
				t.Errorf("rejected: %v", err)
			}
		})
	}
}

func TestEmailKey(t *testing.T) {
	if user.EmailKey("Ivan.Petrov@Example.COM") != user.EmailKey("ivan.petrov@example.com") {
		t.Error("addresses that differ only in case have different keys")
	}
	if user.EmailKey("a@example.com") == user.EmailKey("b@example.com") {
		t.Error("different addresses share a key")
	}
}

type fakeStore struct {
	added   []user.User
	gotIDs  []int64
	gotPage paging.Page
	err     error
}

func (f *fakeStore) Add(_ context.Context, u user.User) (user.User, error) {
	if f.err != nil {
		return user.User{}, f.err
	}
	u.ID = int64(len(f.added) + 1)
	f.added = append(f.added, u)
	return u, nil
}

func (f *fakeStore) List(_ context.Context, ids []int64, page paging.Page) ([]user.User, error) {
	f.gotIDs, f.gotPage = ids, page
	return f.added, f.err
}

func (f *fakeStore) Delete(context.Context, int64) error { return f.err }

func TestServiceCreate(t *testing.T) {
	store := &fakeStore{}
	svc := user.NewService(store)

	u, err := svc.Create(context.Background(), "Иван", "ivan@example.com")
	if err != nil || u.ID != 1 {
		t.Fatalf("Create = %+v, %v", u, err)
	}

	if _, err := svc.Create(context.Background(), "", "ivan@example.com"); err == nil {
		t.Error("invalid user was accepted")
	}
	if len(store.added) != 1 {
		t.Errorf("invalid user reached the store: %+v", store.added)
	}
}

func TestServicePassesStoreErrorsThrough(t *testing.T) {
	conflict := apperr.New(apperr.Conflict, "taken")
	svc := user.NewService(&fakeStore{err: conflict})

	_, err := svc.Create(context.Background(), "Иван", "ivan@example.com")
	if kind, ok := apperr.KindOf(err); !ok || kind != apperr.Conflict {
		t.Errorf("Create err = %v, want the conflict to survive wrapping", err)
	}
	if err := svc.Delete(context.Background(), 1); !errors.Is(err, conflict) {
		t.Errorf("Delete err = %v", err)
	}
	if _, err := svc.List(context.Background(), nil, paging.Page{Size: 10}); !errors.Is(err, conflict) {
		t.Errorf("List err = %v", err)
	}
}

func TestServiceList(t *testing.T) {
	store := &fakeStore{added: []user.User{{ID: 1, Name: "Иван"}}}
	svc := user.NewService(store)

	got, err := svc.List(context.Background(), []int64{1, 2}, paging.Page{From: 5, Size: 3})
	if err != nil || len(got) != 1 {
		t.Fatalf("List = %+v, %v", got, err)
	}
	if len(store.gotIDs) != 2 || store.gotPage != (paging.Page{From: 5, Size: 3}) {
		t.Errorf("arguments not passed to the store: %v %+v", store.gotIDs, store.gotPage)
	}
}
