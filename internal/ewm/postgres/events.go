package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/event"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
)

// Names of the foreign keys of the events table, used to tell a missing
// category from a missing author.
const (
	categoryForeignKey  = "events_category_fk"
	initiatorForeignKey = "events_initiator_fk"
)

// EventStore keeps events in the events table.
type EventStore struct {
	pool *pgxpool.Pool
}

// NewEventStore returns an EventStore that uses pool.
func NewEventStore(pool *pgxpool.Pool) *EventStore {
	return &EventStore{pool: pool}
}

// Every query reads an event together with the names of its category and
// initiator. The events come from a relation aliased e: the table itself, or
// the rows that a statement has just written.
const (
	eventColumns = `
	e.id, e.title, e.annotation, e.description,
	e.category_id, c.name, e.initiator_id, u.name,
	e.lat, e.lon, e.event_date, e.created_on, e.published_on,
	e.paid, e.participant_limit, e.request_moderation, e.state,
	(SELECT count(*) FROM requests c WHERE c.event_id = e.id AND c.status = 'CONFIRMED'),
	(SELECT count(*) FROM comments k WHERE k.event_id = e.id),
	e.views`

	eventJoins = `
	JOIN categories c ON c.id = e.category_id
	JOIN users u ON u.id = e.initiator_id`

	selectEvents = `SELECT ` + eventColumns + ` FROM events e ` + eventJoins
)

// scanEvent reads the columns of an event. The lead destinations take the
// columns that precede them in a query that adds some of its own.
func scanEvent(row pgx.Row, lead ...any) (event.Event, error) {
	var (
		e         event.Event
		published *time.Time
		state     string
	)
	err := row.Scan(append(lead,
		&e.ID, &e.Title, &e.Annotation, &e.Description,
		&e.Category.ID, &e.Category.Name, &e.Initiator.ID, &e.Initiator.Name,
		&e.Location.Lat, &e.Location.Lon, &e.EventDate, &e.CreatedOn, &published,
		&e.Paid, &e.ParticipantLimit, &e.RequestModeration, &state, &e.ConfirmedRequests, &e.CommentsCount, &e.Views,
	)...)
	if err != nil {
		return event.Event{}, err
	}
	e.EventDate, e.CreatedOn = e.EventDate.UTC(), e.CreatedOn.UTC()
	if published != nil {
		e.PublishedOn = published.UTC()
	}
	e.State = event.State(state)
	return e, nil
}

func collectEvents(rows pgx.Rows) ([]event.Event, error) {
	events, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (event.Event, error) {
		return scanEvent(row)
	})
	if err != nil {
		return nil, fmt.Errorf("read events: %w", err)
	}
	return events, nil
}

const insertEvent = `
WITH e AS (
	INSERT INTO events (title, annotation, description, category_id, initiator_id, lat, lon,
	                    event_date, created_on, paid, participant_limit, request_moderation, state)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
	RETURNING *
)
SELECT ` + eventColumns + ` FROM e ` + eventJoins

// Add inserts e and returns it as stored.
func (s *EventStore) Add(ctx context.Context, e event.Event) (event.Event, error) {
	saved, err := scanEvent(s.pool.QueryRow(ctx, insertEvent,
		e.Title, e.Annotation, e.Description, e.Category.ID, e.Initiator.ID, e.Location.Lat, e.Location.Lon,
		e.EventDate, e.CreatedOn, e.Paid, e.ParticipantLimit, e.RequestModeration, string(e.State)))
	if err != nil {
		return event.Event{}, fmt.Errorf("insert event: %w", translateEvent(err, e))
	}
	return saved, nil
}

// Get returns the event with the given ID.
func (s *EventStore) Get(ctx context.Context, id int64) (event.Event, error) {
	e, err := scanEvent(s.pool.QueryRow(ctx, selectEvents+` WHERE e.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return event.Event{}, event.NotFound(id)
	}
	if err != nil {
		return event.Event{}, fmt.Errorf("select event: %w", err)
	}
	return e, nil
}

// ListByInitiator returns a window of the events of one author.
func (s *EventStore) ListByInitiator(ctx context.Context, userID int64, page paging.Page) ([]event.Event, error) {
	rows, err := s.pool.Query(ctx,
		selectEvents+` WHERE e.initiator_id = $1 AND ($4::bigint IS NULL OR e.id > $4)
		ORDER BY e.id LIMIT $2 OFFSET $3`,
		userID, page.Size, page.From, page.AfterID())
	if err != nil {
		return nil, fmt.Errorf("query events: %w", err)
	}
	return collectEvents(rows)
}

// A NULL argument switches its condition off; pgx sends a nil slice or
// pointer as NULL.
const searchEvents = selectEvents + `
WHERE ($1::bigint[] IS NULL OR e.initiator_id = ANY($1))
  AND ($2::text[] IS NULL OR e.state = ANY($2))
  AND ($3::bigint[] IS NULL OR e.category_id = ANY($3))
  AND ($4::timestamptz IS NULL OR e.event_date >= $4)
  AND ($5::timestamptz IS NULL OR e.event_date <= $5)
  AND ($8::bigint IS NULL OR e.id > $8)
ORDER BY e.id
LIMIT $6 OFFSET $7`

// Search returns the events that match f.
func (s *EventStore) Search(ctx context.Context, f event.AdminFilter, page paging.Page) ([]event.Event, error) {
	var states []string
	for _, st := range f.States {
		states = append(states, string(st))
	}
	rows, err := s.pool.Query(ctx, searchEvents,
		idList(f.Users), states, idList(f.Categories), f.RangeStart, f.RangeEnd, page.Size, page.From, page.AfterID())
	if err != nil {
		return nil, fmt.Errorf("query events: %w", err)
	}
	return collectEvents(rows)
}

const updateEvent = `
UPDATE events SET
	title = $2, annotation = $3, description = $4, category_id = $5,
	lat = $6, lon = $7, event_date = $8, published_on = $9,
	paid = $10, participant_limit = $11, request_moderation = $12, state = $13
WHERE id = $1`

// Modify changes an event inside a transaction that holds a lock on its row,
// so that two simultaneous changes cannot overwrite each other, and decisions
// such as "only a pending event can be published" are made on current data.
func (s *EventStore) Modify(ctx context.Context, id int64, change func(event.Event) (event.Event, error)) (event.Event, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return event.Event{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // a no-op once committed

	current, err := scanEvent(tx.QueryRow(ctx, selectEvents+` WHERE e.id = $1 FOR UPDATE OF e`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return event.Event{}, event.NotFound(id)
	}
	if err != nil {
		return event.Event{}, fmt.Errorf("lock event: %w", err)
	}

	changed, err := change(current)
	if err != nil {
		return event.Event{}, err
	}

	var published *time.Time
	if !changed.PublishedOn.IsZero() {
		published = &changed.PublishedOn
	}
	if _, err := tx.Exec(ctx, updateEvent, id,
		changed.Title, changed.Annotation, changed.Description, changed.Category.ID,
		changed.Location.Lat, changed.Location.Lon, changed.EventDate, published,
		changed.Paid, changed.ParticipantLimit, changed.RequestModeration, string(changed.State)); err != nil {
		return event.Event{}, fmt.Errorf("update event: %w", translateEvent(err, changed))
	}

	// Read back, so that the names of a new category show up.
	saved, err := scanEvent(tx.QueryRow(ctx, selectEvents+` WHERE e.id = $1`, id))
	if err != nil {
		return event.Event{}, fmt.Errorf("select event: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return event.Event{}, fmt.Errorf("commit: %w", err)
	}
	return saved, nil
}

// translateEvent turns the violation of a foreign key of events into a
// not-found error for the category or the user that was named by mistake.
func translateEvent(err error, e event.Event) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == foreignKeyViolation {
		switch pgErr.ConstraintName {
		case categoryForeignKey:
			return apperr.New(apperr.NotFound, "category with id=%d was not found", e.Category.ID)
		case initiatorForeignKey:
			return apperr.New(apperr.NotFound, "user with id=%d was not found", e.Initiator.ID)
		}
	}
	return err
}

// Only published events are public. The text is matched as a plain substring,
// ignoring case, so its LIKE wildcards are escaped by likePattern.
const searchPublicEvents = selectEvents + `
WHERE e.state = 'PUBLISHED'
  AND ($1::text IS NULL OR e.annotation ILIKE $1 OR e.description ILIKE $1)
  AND ($2::bigint[] IS NULL OR e.category_id = ANY($2))
  AND ($3::boolean IS NULL OR e.paid = $3)
  AND ($4::timestamptz IS NULL OR e.event_date >= $4)
  AND ($5::timestamptz IS NULL OR e.event_date <= $5)
  AND (NOT $8::boolean OR e.participant_limit = 0 OR e.participant_limit > (
        SELECT count(*) FROM requests c WHERE c.event_id = e.id AND c.status = 'CONFIRMED'))
`

// The two orders are fixed fragments, never built from input. Each starts with
// the condition that continues the list after a cursor, written as a row
// comparison over the sort key, so that events with equal keys are neither
// skipped nor repeated.
const (
	orderByDate = `
  AND ($9::timestamptz IS NULL OR (e.event_date, e.id) > ($9, $10::bigint))
ORDER BY e.event_date, e.id LIMIT $6 OFFSET $7`
	orderByViews = `
  AND ($9::timestamptz IS NULL OR e.views < $11::bigint
       OR (e.views = $11::bigint AND (e.event_date, e.id) > ($9, $10::bigint)))
ORDER BY e.views DESC, e.event_date, e.id LIMIT $6 OFFSET $7`
)

// SearchPublic returns a window of the published events that match f: soonest
// first, or the most viewed first. A page that starts after a cursor continues
// the same order after that event.
//
// With f.OnlyAvailable, events whose places are all taken are left out.
func (s *EventStore) SearchPublic(ctx context.Context, f event.PublicFilter, sortBy event.Sort, page paging.Page) ([]event.Event, error) {
	var pattern *string
	if f.Text != "" {
		p := likePattern(f.Text)
		pattern = &p
	}
	args := []any{
		pattern, idList(f.Categories), f.Paid, f.RangeStart, f.RangeEnd, page.Size, page.From, f.OnlyAvailable,
		page.AfterAt(), page.AfterID(),
	}
	query := searchPublicEvents + orderByDate
	if sortBy == event.ByViews {
		query = searchPublicEvents + orderByViews
		args = append(args, page.AfterViews())
	}
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query events: %w", err)
	}
	return collectEvents(rows)
}

const setViews = `
UPDATE events e SET views = v.views
FROM unnest($1::bigint[], $2::bigint[]) AS v(id, views)
WHERE e.id = v.id AND e.views <> v.views`

// SetViews stores the views of the given events. Events that already hold the
// given number are not written again.
func (s *EventStore) SetViews(ctx context.Context, views map[int64]int64) (int64, error) {
	ids := make([]int64, 0, len(views))
	counts := make([]int64, 0, len(views))
	for id, n := range views {
		ids = append(ids, id)
		counts = append(counts, n)
	}
	tag, err := s.pool.Exec(ctx, setViews, ids, counts)
	if err != nil {
		return 0, fmt.Errorf("update views: %w", err)
	}
	return tag.RowsAffected(), nil
}

// PublishedIDs returns up to limit IDs of published events after afterID.
func (s *EventStore) PublishedIDs(ctx context.Context, afterID int64, limit int) ([]int64, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id FROM events WHERE state = 'PUBLISHED' AND id > $1 ORDER BY id LIMIT $2`, afterID, limit)
	if err != nil {
		return nil, fmt.Errorf("query published ids: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("read published ids: %w", err)
	}
	return ids, nil
}

// likePattern turns text into a LIKE pattern that matches it anywhere.
func likePattern(text string) string {
	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(text)
	return "%" + escaped + "%"
}
