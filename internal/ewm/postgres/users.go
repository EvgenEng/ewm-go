package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
	"github.com/EvgenEng/ewm-go/internal/ewm/user"
)

// UserStore keeps users in the users table.
type UserStore struct {
	pool *pgxpool.Pool
}

// NewUserStore returns a UserStore that uses pool.
func NewUserStore(pool *pgxpool.Pool) *UserStore {
	return &UserStore{pool: pool}
}

// Uniqueness is decided by the database, not by a check before the insert,
// so that two simultaneous registrations of one address cannot both succeed.
const insertUser = `
INSERT INTO users (name, email, email_key)
VALUES ($1, $2, $3)
RETURNING id`

// Add inserts u and returns it with its generated ID.
func (s *UserStore) Add(ctx context.Context, u user.User) (user.User, error) {
	err := s.pool.QueryRow(ctx, insertUser, u.Name, u.Email, user.EmailKey(u.Email)).Scan(&u.ID)
	if err != nil {
		return user.User{}, fmt.Errorf("insert user: %w",
			translate(err, fmt.Sprintf("a user with the email %s already exists", u.Email)))
	}
	return u, nil
}

const selectUsers = `
SELECT id, name, email
FROM users
WHERE ($1::bigint[] IS NULL OR id = ANY($1))
  AND ($4::bigint IS NULL OR id > $4)
ORDER BY id
LIMIT $2 OFFSET $3`

// List returns a window of users ordered by ID, optionally only those whose
// ID is in ids. A page that starts after a cursor continues the list after
// that ID instead of skipping page.From users.
func (s *UserStore) List(ctx context.Context, ids []int64, page paging.Page) ([]user.User, error) {
	rows, err := s.pool.Query(ctx, selectUsers, idList(ids), page.Size, page.From, page.AfterID())
	if err != nil {
		return nil, fmt.Errorf("query users: %w", err)
	}
	users, err := pgx.CollectRows(rows, pgx.RowToStructByPos[user.User])
	if err != nil {
		return nil, fmt.Errorf("read users: %w", err)
	}
	return users, nil
}

// Delete removes the user with the given ID.
func (s *UserStore) Delete(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete user: %w", translate(err, ""))
	}
	if tag.RowsAffected() == 0 {
		return apperr.New(apperr.NotFound, "user with id=%d was not found", id)
	}
	return nil
}
