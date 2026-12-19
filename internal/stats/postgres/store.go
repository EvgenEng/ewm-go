// Package postgres is the PostgreSQL implementation of stats.Store.
package postgres

import (
	"context"
	"embed"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/EvgenEng/ewm-go/internal/pgdb"
	"github.com/EvgenEng/ewm-go/internal/stats"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Migrate brings the schema of the hits table up to date.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	return pgdb.Migrate(ctx, pool, migrations, "migrations")
}

// Store keeps hits in the hits table.
type Store struct {
	pool *pgxpool.Pool
}

// New returns a Store that uses pool.
func New(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

const insertHit = `
INSERT INTO hits (app, uri, ip, ts)
VALUES ($1, $2, $3, $4)
RETURNING id`

// Add inserts h and returns it with its generated ID.
func (s *Store) Add(ctx context.Context, h stats.Hit) (stats.Hit, error) {
	err := s.pool.QueryRow(ctx, insertHit, h.App, h.URI, h.IP, h.At).Scan(&h.ID)
	if err != nil {
		return stats.Hit{}, fmt.Errorf("insert hit: %w", err)
	}
	return h, nil
}

// A missing or empty list of URIs selects every URI (pgx sends a nil slice as
// NULL, hence the coalesce). The count is chosen by a plain boolean so that
// one statement serves all four combinations of the options.
const selectStats = `
SELECT app, uri,
       CASE WHEN $4 THEN count(DISTINCT ip) ELSE count(*) END AS hits
FROM hits
WHERE ts >= $1 AND ts <= $2
  AND (coalesce(cardinality($3::text[]), 0) = 0 OR uri = ANY($3))
GROUP BY app, uri
ORDER BY hits DESC, app, uri`

// Stats counts the hits selected by q.
func (s *Store) Stats(ctx context.Context, q stats.Query) ([]stats.ViewStats, error) {
	rows, err := s.pool.Query(ctx, selectStats, q.Start, q.End, q.URIs, q.Unique)
	if err != nil {
		return nil, fmt.Errorf("query stats: %w", err)
	}
	res, err := pgx.CollectRows(rows, pgx.RowToStructByPos[stats.ViewStats])
	if err != nil {
		return nil, fmt.Errorf("read stats: %w", err)
	}
	return res, nil
}
