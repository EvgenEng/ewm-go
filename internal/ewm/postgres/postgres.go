// Package postgres is the PostgreSQL storage of the main service.
package postgres

import (
	"context"
	"embed"
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/pgdb"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Migrate brings the schema of the main service up to date.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	return pgdb.Migrate(ctx, pool, migrations, "migrations")
}

// SQLSTATE codes of the constraint violations the stores translate.
const (
	uniqueViolation     = "23505"
	foreignKeyViolation = "23503"
)

// translate turns the violation of a database constraint into a conflict that
// can be shown to the client. Any other error is returned unchanged.
// uniqueMsg is the message for a duplicate value.
func translate(err error, uniqueMsg string) error {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return err
	}
	switch pgErr.Code {
	case uniqueViolation:
		return apperr.New(apperr.Conflict, "%s", uniqueMsg)
	case foreignKeyViolation:
		return apperr.New(apperr.Conflict, "the object is still referenced by other objects")
	}
	return err
}

// idList is the argument for a "match any of these IDs" condition. A nil list
// reaches the database as NULL, which the queries treat as "no filter".
func idList(ids []int64) []int64 {
	if len(ids) == 0 {
		return nil
	}
	return ids
}
