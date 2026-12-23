package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/auth"
	"github.com/EvgenEng/ewm-go/internal/ewm/user"
)

// AuthStore keeps the credentials of users in the users table.
type AuthStore struct {
	pool *pgxpool.Pool
}

// NewAuthStore returns an AuthStore that uses pool.
func NewAuthStore(pool *pgxpool.Pool) *AuthStore {
	return &AuthStore{pool: pool}
}

const insertAccount = `
INSERT INTO users (name, email, email_key, password_hash, role)
VALUES ($1, $2, $3, $4, $5)
RETURNING id`

// Add inserts u with its password hash and role and returns it with its ID.
func (s *AuthStore) Add(ctx context.Context, u user.User, hash string, role auth.Role) (user.User, error) {
	err := s.pool.QueryRow(ctx, insertAccount, u.Name, u.Email, user.EmailKey(u.Email), hash, string(role)).Scan(&u.ID)
	if err != nil {
		return user.User{}, fmt.Errorf("insert account: %w",
			translate(err, fmt.Sprintf("a user with the email %s already exists", u.Email)))
	}
	return u, nil
}

const selectAccount = `
SELECT id, name, email, password_hash, role
FROM users
WHERE email_key = $1`

// FindByEmail returns the account with the email, ignoring letter case.
func (s *AuthStore) FindByEmail(ctx context.Context, email string) (auth.Account, error) {
	var (
		acc  auth.Account
		role string
	)
	err := s.pool.QueryRow(ctx, selectAccount, user.EmailKey(email)).
		Scan(&acc.User.ID, &acc.User.Name, &acc.User.Email, &acc.Hash, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		return auth.Account{}, apperr.New(apperr.NotFound, "no user with this email")
	}
	if err != nil {
		return auth.Account{}, fmt.Errorf("select account: %w", err)
	}
	acc.Role = auth.Role(role)
	return acc, nil
}
