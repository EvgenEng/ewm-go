package main

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/auth"
	"github.com/EvgenEng/ewm-go/internal/ewm/user"
)

const goodSecret = "0123456789abcdef0123456789abcdef"

type memAccounts struct{ accounts map[string]auth.Account }

func (m *memAccounts) Add(_ context.Context, u user.User, hash string, role auth.Role) (user.User, error) {
	key := user.EmailKey(u.Email)
	if _, ok := m.accounts[key]; ok {
		return user.User{}, apperr.New(apperr.Conflict, "a user with the email %s already exists", u.Email)
	}
	if m.accounts == nil {
		m.accounts = map[string]auth.Account{}
	}
	u.ID = int64(len(m.accounts) + 1)
	m.accounts[key] = auth.Account{User: u, Role: role, Hash: hash}
	return u, nil
}

func (m *memAccounts) FindByEmail(_ context.Context, email string) (auth.Account, error) {
	acc, ok := m.accounts[user.EmailKey(email)]
	if !ok {
		return auth.Account{}, apperr.New(apperr.NotFound, "no such user")
	}
	return acc, nil
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestAuthIsOffByDefault(t *testing.T) {
	for _, in := range []string{"", "false", "0", "FALSE"} {
		svc, err := newAuth(context.Background(), env(map[string]string{"AUTH_ENABLED": in, "JWT_SECRET": "short"}), &memAccounts{}, quiet())
		if err != nil || svc != nil {
			t.Errorf("AUTH_ENABLED=%q: %v, %v; want no service and no error", in, svc, err)
		}
	}
}

func TestAuthSettingsAreChecked(t *testing.T) {
	for name, tc := range map[string]struct {
		vars map[string]string
		want string
	}{
		"not a bool":         {map[string]string{"AUTH_ENABLED": "maybe"}, "AUTH_ENABLED"},
		"no secret":          {map[string]string{"AUTH_ENABLED": "true"}, "JWT_SECRET"},
		"short secret":       {map[string]string{"AUTH_ENABLED": "true", "JWT_SECRET": "short"}, "JWT_SECRET"},
		"bad ttl":            {map[string]string{"AUTH_ENABLED": "true", "JWT_SECRET": goodSecret, "JWT_TTL": "soon"}, "JWT_TTL"},
		"zero ttl":           {map[string]string{"AUTH_ENABLED": "true", "JWT_SECRET": goodSecret, "JWT_TTL": "0s"}, "JWT_TTL"},
		"email without pass": {map[string]string{"AUTH_ENABLED": "true", "JWT_SECRET": goodSecret, "ADMIN_EMAIL": "a@b.cc"}, "ADMIN_EMAIL"},
		"pass without email": {map[string]string{"AUTH_ENABLED": "true", "JWT_SECRET": goodSecret, "ADMIN_PASSWORD": "longenough1"}, "ADMIN_EMAIL"},
		"weak admin pass":    {map[string]string{"AUTH_ENABLED": "true", "JWT_SECRET": goodSecret, "ADMIN_EMAIL": "admin@example.com", "ADMIN_PASSWORD": "x"}, "ADMIN_PASSWORD"},
	} {
		t.Run(name, func(t *testing.T) {
			svc, err := newAuth(context.Background(), env(tc.vars), &memAccounts{}, quiet())
			if err == nil || svc != nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, %v; want an error mentioning %s", svc, err, tc.want)
			}
		})
	}
}

func TestAuthCreatesTheAdministratorOnce(t *testing.T) {
	store := &memAccounts{}
	vars := env(map[string]string{
		"AUTH_ENABLED": "true", "JWT_SECRET": goodSecret, "JWT_TTL": "30m",
		"ADMIN_EMAIL": "admin@example.com", "ADMIN_PASSWORD": "correct horse",
	})
	for i := range 2 { // a restart must not fail on the existing administrator
		svc, err := newAuth(context.Background(), vars, store, quiet())
		if err != nil || svc == nil {
			t.Fatalf("start %d: %v, %v", i+1, svc, err)
		}
	}
	acc, err := store.FindByEmail(context.Background(), "ADMIN@example.com")
	if err != nil || acc.Role != auth.RoleAdmin || acc.Hash == "" || strings.Contains(acc.Hash, "correct horse") {
		t.Errorf("account = %+v, %v", acc, err)
	}
	if len(store.accounts) != 1 {
		t.Errorf("%d accounts, want 1", len(store.accounts))
	}
}
