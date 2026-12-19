package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/event"
	"github.com/EvgenEng/ewm-go/internal/ewm/request"
)

// Names of the database objects that tell what went wrong with a request.
const (
	requestLiveUnique   = "requests_live_unique"
	requestRequesterFK  = "requests_requester_fk"
	requestEventFK      = "requests_event_fk"
	requestColumns      = `r.id, r.event_id, r.requester_id, r.created, r.status`
	selectRequests      = `SELECT ` + requestColumns + ` FROM requests r`
	confirmedOfEventSQL = `(SELECT count(*) FROM requests c WHERE c.event_id = e.id AND c.status = 'CONFIRMED')`
)

// RequestStore keeps requests in the requests table.
type RequestStore struct {
	pool *pgxpool.Pool
}

// NewRequestStore returns a RequestStore that uses pool.
func NewRequestStore(pool *pgxpool.Pool) *RequestStore {
	return &RequestStore{pool: pool}
}

func scanRequest(row pgx.Row) (request.Request, error) {
	var (
		r      request.Request
		status string
	)
	if err := row.Scan(&r.ID, &r.Event, &r.Requester, &r.Created, &status); err != nil {
		return request.Request{}, err
	}
	r.Created = r.Created.UTC()
	r.Status = request.Status(status)
	return r, nil
}

func collectRequests(rows pgx.Rows) ([]request.Request, error) {
	requests, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (request.Request, error) {
		return scanRequest(row)
	})
	if err != nil {
		return nil, fmt.Errorf("read requests: %w", err)
	}
	return requests, nil
}

const eventInfoSQL = `
SELECT e.id, e.initiator_id, e.state = 'PUBLISHED', e.participant_limit, e.request_moderation, ` + confirmedOfEventSQL + `
FROM events e WHERE e.id = $1`

func scanEventInfo(row pgx.Row) (request.EventInfo, error) {
	var info request.EventInfo
	err := row.Scan(&info.ID, &info.InitiatorID, &info.Published, &info.Limit, &info.Moderation, &info.Confirmed)
	return info, err
}

// eventInfo reads the facts about an event that the rules of requests need.
// With a lock, the event row is held until the end of the transaction.
//
// The lock is taken by a statement of its own: a statement that waited for a
// lock keeps counting with the snapshot it started with, and would not see
// the requests confirmed meanwhile by the one that held the lock.
func eventInfo(ctx context.Context, q interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}, id int64, lock bool,
) (request.EventInfo, error) {
	if lock {
		var locked int64
		err := q.QueryRow(ctx, `SELECT id FROM events WHERE id = $1 FOR UPDATE`, id).Scan(&locked)
		if errors.Is(err, pgx.ErrNoRows) {
			return request.EventInfo{}, event.NotFound(id)
		}
		if err != nil {
			return request.EventInfo{}, fmt.Errorf("lock event: %w", err)
		}
	}
	info, err := scanEventInfo(q.QueryRow(ctx, eventInfoSQL, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return request.EventInfo{}, event.NotFound(id)
	}
	if err != nil {
		return request.EventInfo{}, fmt.Errorf("select event: %w", err)
	}
	return info, nil
}

const insertRequest = `
INSERT INTO requests (event_id, requester_id, created, status) VALUES ($1, $2, $3, $4)
RETURNING id, event_id, requester_id, created, status`

// Create inserts a request while the event is locked, so the number of
// confirmed requests that decide sees cannot change under it.
func (s *RequestStore) Create(ctx context.Context, eventID, requesterID int64, created time.Time,
	decide func(request.EventInfo) (request.Status, error),
) (request.Request, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return request.Request{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	info, err := eventInfo(ctx, tx, eventID, true)
	if err != nil {
		return request.Request{}, err
	}
	status, err := decide(info)
	if err != nil {
		return request.Request{}, err
	}
	r, err := scanRequest(tx.QueryRow(ctx, insertRequest, eventID, requesterID, created, string(status)))
	if err != nil {
		return request.Request{}, fmt.Errorf("insert request: %w", translateRequest(err, eventID, requesterID))
	}
	if err := tx.Commit(ctx); err != nil {
		return request.Request{}, fmt.Errorf("commit: %w", err)
	}
	return r, nil
}

// ListByRequester returns the requests of one user.
func (s *RequestStore) ListByRequester(ctx context.Context, userID int64) ([]request.Request, error) {
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1)`, userID).Scan(&exists); err != nil {
		return nil, fmt.Errorf("select user: %w", err)
	}
	if !exists {
		return nil, apperr.New(apperr.NotFound, "user with id=%d was not found", userID)
	}
	rows, err := s.pool.Query(ctx, selectRequests+` WHERE r.requester_id = $1 ORDER BY r.id`, userID)
	if err != nil {
		return nil, fmt.Errorf("query requests: %w", err)
	}
	return collectRequests(rows)
}

// ListByEvent returns the requests for an event.
func (s *RequestStore) ListByEvent(ctx context.Context, eventID int64, allowed func(request.EventInfo) error) ([]request.Request, error) {
	info, err := eventInfo(ctx, s.pool, eventID, false)
	if err != nil {
		return nil, err
	}
	if err := allowed(info); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, selectRequests+` WHERE r.event_id = $1 ORDER BY r.id`, eventID)
	if err != nil {
		return nil, fmt.Errorf("query requests: %w", err)
	}
	return collectRequests(rows)
}

// Cancel withdraws a pending or confirmed request of the user. Withdrawing a
// withdrawn request changes nothing; a rejected one cannot be withdrawn,
// because that would let its author file a new one.
func (s *RequestStore) Cancel(ctx context.Context, userID, requestID int64) (request.Request, error) {
	r, err := scanRequest(s.pool.QueryRow(ctx, `
		UPDATE requests r SET status = 'CANCELED'
		WHERE r.id = $1 AND r.requester_id = $2 AND r.status IN ('PENDING', 'CONFIRMED')
		RETURNING `+requestColumns, requestID, userID))
	if err == nil {
		return r, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return request.Request{}, fmt.Errorf("update request: %w", err)
	}

	// Nothing was updated: find out why.
	r, err = scanRequest(s.pool.QueryRow(ctx, selectRequests+` WHERE r.id = $1 AND r.requester_id = $2`, requestID, userID))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return request.Request{}, apperr.New(apperr.NotFound, "request with id=%d was not found", requestID)
	case err != nil:
		return request.Request{}, fmt.Errorf("select request: %w", err)
	case r.Status == request.Canceled:
		return r, nil
	}
	return request.Request{}, apperr.New(apperr.Conflict, "a %s request cannot be canceled", r.Status)
}

// Decide runs decide on an event and all its requests while they are locked,
// and saves the changes it returns.
func (s *RequestStore) Decide(ctx context.Context, eventID int64,
	decide func(request.EventInfo, []request.Request) ([]request.Request, error),
) ([]request.Request, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	info, err := eventInfo(ctx, tx, eventID, true)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, selectRequests+` WHERE r.event_id = $1 ORDER BY r.id`, eventID)
	if err != nil {
		return nil, fmt.Errorf("query requests: %w", err)
	}
	all, err := collectRequests(rows)
	if err != nil {
		return nil, err
	}

	changed, err := decide(info, all)
	if err != nil {
		return nil, err
	}
	for _, r := range changed {
		if _, err := tx.Exec(ctx, `UPDATE requests SET status = $2 WHERE id = $1`, r.ID, string(r.Status)); err != nil {
			return nil, fmt.Errorf("update request: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return changed, nil
}

// translateRequest turns the violation of a constraint of requests into an
// error that can be shown to the client.
func translateRequest(err error, eventID, requesterID int64) error {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return err
	}
	switch pgErr.ConstraintName {
	case requestLiveUnique:
		return apperr.New(apperr.Conflict, "the user has already made a request for this event")
	case requestRequesterFK:
		return apperr.New(apperr.NotFound, "user with id=%d was not found", requesterID)
	case requestEventFK:
		return event.NotFound(eventID)
	}
	return err
}
