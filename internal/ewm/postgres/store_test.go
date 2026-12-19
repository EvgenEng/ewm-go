package postgres_test

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/category"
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
