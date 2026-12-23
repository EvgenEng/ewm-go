package postgres_test

import (
	"context"
	"testing"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/auth"
	"github.com/EvgenEng/ewm-go/internal/ewm/postgres"
)

func TestAuthStore(t *testing.T) {
	ctx := context.Background()
	pool := newPool(t)
	s := postgres.NewAuthStore(pool)

	saved, err := s.Add(ctx, mustUser(t, "Иван Петров", "Ivan@Example.com"), "hash-1", auth.RoleAdmin)
	if err != nil || saved.ID == 0 {
		t.Fatalf("Add = %+v, %v", saved, err)
	}
	// the address is found whatever its case, with everything login needs
	acc, err := s.FindByEmail(ctx, "iVAN@example.COM")
	if err != nil {
		t.Fatal(err)
	}
	if acc.User != saved || acc.Role != auth.RoleAdmin || acc.Hash != "hash-1" {
		t.Errorf("account = %+v, want %+v as ADMIN with hash-1", acc, saved)
	}

	_, err = s.Add(ctx, mustUser(t, "Другой", "ivan@example.com"), "hash-2", auth.RoleUser)
	wantKind(t, err, apperr.Conflict)
	_, err = s.FindByEmail(ctx, "nobody@example.com")
	wantKind(t, err, apperr.NotFound)

	// a user made without a password is a USER with an empty hash
	plain, err := postgres.NewUserStore(pool).Add(ctx, mustUser(t, "Без пароля", "plain@example.com"))
	if err != nil {
		t.Fatal(err)
	}
	acc, err = s.FindByEmail(ctx, "plain@example.com")
	if err != nil || acc.User.ID != plain.ID || acc.Role != auth.RoleUser || acc.Hash != "" {
		t.Errorf("passwordless account = %+v, %v", acc, err)
	}

	// the database refuses a role that does not exist
	if _, err := pool.Exec(ctx, `UPDATE users SET role = 'ROOT' WHERE id = $1`, plain.ID); err == nil {
		t.Error("the role ROOT was accepted by the database")
	}
}
