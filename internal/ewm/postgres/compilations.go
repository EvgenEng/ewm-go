package postgres

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/compilation"
	"github.com/EvgenEng/ewm-go/internal/ewm/event"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
)

// CompilationStore keeps compilations in the compilations and
// compilation_events tables.
type CompilationStore struct {
	pool *pgxpool.Pool
}

// NewCompilationStore returns a CompilationStore that uses pool.
func NewCompilationStore(pool *pgxpool.Pool) *CompilationStore {
	return &CompilationStore{pool: pool}
}

const compilationTitleUnique = "compilations_title_unique"

func translateCompilation(err error, title string) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation && pgErr.ConstraintName == compilationTitleUnique {
		return apperr.New(apperr.Conflict, "a compilation titled %q already exists", title)
	}
	return err
}

// checkEvents makes sure that every event exists and is published: a
// compilation is public, so it must not show an event that is not.
func checkEvents(ctx context.Context, tx pgx.Tx, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT id, state = 'PUBLISHED' FROM events WHERE id = ANY($1) ORDER BY id`, ids)
	if err != nil {
		return fmt.Errorf("select events: %w", err)
	}
	published := make(map[int64]bool, len(ids))
	for rows.Next() {
		var (
			id int64
			ok bool
		)
		if err := rows.Scan(&id, &ok); err != nil {
			return fmt.Errorf("read events: %w", err)
		}
		published[id] = ok
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read events: %w", err)
	}
	for _, id := range ids {
		ok, exists := published[id]
		if !exists {
			return event.NotFound(id)
		}
		if !ok {
			return apperr.New(apperr.Conflict, "event with id=%d is not published", id)
		}
	}
	return nil
}

func setEvents(ctx context.Context, tx pgx.Tx, compilationID int64, ids []int64) error {
	if _, err := tx.Exec(ctx, `DELETE FROM compilation_events WHERE compilation_id = $1`, compilationID); err != nil {
		return fmt.Errorf("clear events: %w", err)
	}
	if len(ids) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO compilation_events (compilation_id, event_id) SELECT $1, unnest($2::bigint[])`,
		compilationID, ids); err != nil {
		return fmt.Errorf("insert events: %w", err)
	}
	return nil
}

// Add saves a compilation and its links to events.
func (s *CompilationStore) Add(ctx context.Context, d compilation.Draft) (compilation.Compilation, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return compilation.Compilation{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := checkEvents(ctx, tx, d.EventIDs); err != nil {
		return compilation.Compilation{}, err
	}
	var id int64
	err = tx.QueryRow(ctx,
		`INSERT INTO compilations (title, title_key, pinned) VALUES ($1, $2, $3) RETURNING id`,
		d.Title, compilation.TitleKey(d.Title), d.Pinned).Scan(&id)
	if err != nil {
		return compilation.Compilation{}, fmt.Errorf("insert compilation: %w", translateCompilation(err, d.Title))
	}
	if err := setEvents(ctx, tx, id, d.EventIDs); err != nil {
		return compilation.Compilation{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return compilation.Compilation{}, fmt.Errorf("commit: %w", err)
	}
	return s.Get(ctx, id)
}

// Update changes a compilation.
func (s *CompilationStore) Update(ctx context.Context, id int64, c compilation.Change) (compilation.Compilation, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return compilation.Compilation{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var titleKey *string
	title := ""
	if c.Title != nil {
		key := compilation.TitleKey(*c.Title)
		titleKey, title = &key, *c.Title
	}
	tag, err := tx.Exec(ctx, `
		UPDATE compilations SET
			title = coalesce($2, title), title_key = coalesce($3, title_key), pinned = coalesce($4, pinned)
		WHERE id = $1`, id, c.Title, titleKey, c.Pinned)
	if err != nil {
		return compilation.Compilation{}, fmt.Errorf("update compilation: %w", translateCompilation(err, title))
	}
	if tag.RowsAffected() == 0 {
		return compilation.Compilation{}, notFoundCompilation(id)
	}
	if c.EventIDs != nil {
		if err := checkEvents(ctx, tx, *c.EventIDs); err != nil {
			return compilation.Compilation{}, err
		}
		if err := setEvents(ctx, tx, id, *c.EventIDs); err != nil {
			return compilation.Compilation{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return compilation.Compilation{}, fmt.Errorf("commit: %w", err)
	}
	return s.Get(ctx, id)
}

// Delete removes a compilation; its links go with it, the events stay.
func (s *CompilationStore) Delete(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM compilations WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete compilation: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return notFoundCompilation(id)
	}
	return nil
}

func notFoundCompilation(id int64) error {
	return apperr.New(apperr.NotFound, "compilation with id=%d was not found", id)
}

// Get returns a compilation with its events.
func (s *CompilationStore) Get(ctx context.Context, id int64) (compilation.Compilation, error) {
	var c compilation.Compilation
	err := s.pool.QueryRow(ctx, `SELECT id, title, pinned FROM compilations WHERE id = $1`, id).
		Scan(&c.ID, &c.Title, &c.Pinned)
	if errors.Is(err, pgx.ErrNoRows) {
		return compilation.Compilation{}, notFoundCompilation(id)
	}
	if err != nil {
		return compilation.Compilation{}, fmt.Errorf("select compilation: %w", err)
	}
	list := []compilation.Compilation{c}
	if err := s.loadEvents(ctx, list); err != nil {
		return compilation.Compilation{}, err
	}
	return list[0], nil
}

// List returns a window of the compilations; a nil pinned means all.
func (s *CompilationStore) List(ctx context.Context, pinned *bool, page paging.Page) ([]compilation.Compilation, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, title, pinned FROM compilations
		WHERE ($1::boolean IS NULL OR pinned = $1)
		  AND ($4::bigint IS NULL OR id > $4)
		ORDER BY id LIMIT $2 OFFSET $3`, pinned, page.Size, page.From, page.AfterID())
	if err != nil {
		return nil, fmt.Errorf("query compilations: %w", err)
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (compilation.Compilation, error) {
		var c compilation.Compilation
		err := row.Scan(&c.ID, &c.Title, &c.Pinned)
		return c, err
	})
	if err != nil {
		return nil, fmt.Errorf("read compilations: %w", err)
	}
	if err := s.loadEvents(ctx, list); err != nil {
		return nil, err
	}
	return list, nil
}

// loadEvents fills the events of all the compilations with one query.
func (s *CompilationStore) loadEvents(ctx context.Context, list []compilation.Compilation) error {
	if len(list) == 0 {
		return nil
	}
	ids := make([]int64, len(list))
	index := make(map[int64]int, len(list))
	for i, c := range list {
		ids[i], index[c.ID] = c.ID, i
		list[i].Events = []event.Event{}
	}
	rows, err := s.pool.Query(ctx, `SELECT ce.compilation_id, `+eventColumns+`
		FROM compilation_events ce JOIN events e ON e.id = ce.event_id `+eventJoins+`
		WHERE ce.compilation_id = ANY($1)
		ORDER BY ce.compilation_id, e.event_date, e.id`, slices.Clone(ids))
	if err != nil {
		return fmt.Errorf("query events: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var compilationID int64
		e, err := scanEvent(rows, &compilationID)
		if err != nil {
			return fmt.Errorf("read events: %w", err)
		}
		i := index[compilationID]
		list[i].Events = append(list[i].Events, e)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read events: %w", err)
	}
	return nil
}
