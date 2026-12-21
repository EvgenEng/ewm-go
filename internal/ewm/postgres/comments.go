package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/comment"
	"github.com/EvgenEng/ewm-go/internal/ewm/event"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
)

const (
	commentEventFK  = "comments_event_fk"
	commentAuthorFK = "comments_author_fk"

	commentColumns = `m.id, m.event_id, m.author_id, u.name, m.message, m.created`
	commentJoins   = ` JOIN users u ON u.id = m.author_id`
	selectComments = `SELECT ` + commentColumns + ` FROM comments m` + commentJoins
)

// CommentStore keeps comments in the comments table.
type CommentStore struct {
	pool *pgxpool.Pool
}

// NewCommentStore returns a CommentStore that uses pool.
func NewCommentStore(pool *pgxpool.Pool) *CommentStore {
	return &CommentStore{pool: pool}
}

func scanComment(row pgx.Row) (comment.Comment, error) {
	var c comment.Comment
	err := row.Scan(&c.ID, &c.Event, &c.Author.ID, &c.Author.Name, &c.Message, &c.Created)
	c.Created = c.Created.UTC()
	return c, err
}

// CheckPublished reports a not-found error unless the event is published.
func (s *CommentStore) CheckPublished(ctx context.Context, eventID int64) error {
	var published bool
	err := s.pool.QueryRow(ctx, `SELECT state = 'PUBLISHED' FROM events WHERE id = $1`, eventID).Scan(&published)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !published) {
		return event.NotFound(eventID)
	}
	if err != nil {
		return fmt.Errorf("select event: %w", err)
	}
	return nil
}

// CheckUser reports a not-found error unless the user exists.
func (s *CommentStore) CheckUser(ctx context.Context, userID int64) error {
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1)`, userID).Scan(&exists); err != nil {
		return fmt.Errorf("select user: %w", err)
	}
	if !exists {
		return apperr.New(apperr.NotFound, "user with id=%d was not found", userID)
	}
	return nil
}

// Add inserts c. Once published, an event stays published, so the check of
// its state does not go stale before the insert.
func (s *CommentStore) Add(ctx context.Context, c comment.Comment) (comment.Comment, error) {
	var published bool
	err := s.pool.QueryRow(ctx, `SELECT state = 'PUBLISHED' FROM events WHERE id = $1`, c.Event).Scan(&published)
	if errors.Is(err, pgx.ErrNoRows) {
		return comment.Comment{}, event.NotFound(c.Event)
	}
	if err != nil {
		return comment.Comment{}, fmt.Errorf("select event: %w", err)
	}
	if !published {
		return comment.Comment{}, apperr.New(apperr.Conflict, "only a published event can be commented")
	}

	saved, err := scanComment(s.pool.QueryRow(ctx, `
		WITH m AS (
			INSERT INTO comments (event_id, author_id, message, created) VALUES ($1, $2, $3, $4)
			RETURNING *
		) SELECT `+commentColumns+` FROM m`+commentJoins,
		c.Event, c.Author.ID, c.Message, c.Created))
	if err != nil {
		return comment.Comment{}, fmt.Errorf("insert comment: %w", translateComment(err, c))
	}
	return saved, nil
}

// Edit changes the message of the author's own comment.
func (s *CommentStore) Edit(ctx context.Context, authorID, id int64, message string) (comment.Comment, error) {
	c, err := scanComment(s.pool.QueryRow(ctx, `
		WITH m AS (
			UPDATE comments SET message = $3 WHERE id = $1 AND author_id = $2 RETURNING *
		) SELECT `+commentColumns+` FROM m`+commentJoins, id, authorID, message))
	if errors.Is(err, pgx.ErrNoRows) {
		return comment.Comment{}, comment.NotFound(id)
	}
	if err != nil {
		return comment.Comment{}, fmt.Errorf("update comment: %w", err)
	}
	return c, nil
}

// DeleteOwn removes the author's own comment.
func (s *CommentStore) DeleteOwn(ctx context.Context, authorID, id int64) error {
	return s.deleteWhere(ctx, id, `DELETE FROM comments WHERE id = $1 AND author_id = $2`, id, authorID)
}

// Delete removes any comment.
func (s *CommentStore) Delete(ctx context.Context, id int64) error {
	return s.deleteWhere(ctx, id, `DELETE FROM comments WHERE id = $1`, id)
}

func (s *CommentStore) deleteWhere(ctx context.Context, id int64, sql string, args ...any) error {
	tag, err := s.pool.Exec(ctx, sql, args...)
	if err != nil {
		return fmt.Errorf("delete comment: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return comment.NotFound(id)
	}
	return nil
}

const searchComments = selectComments + `
WHERE ($1::bigint[] IS NULL OR m.author_id = ANY($1))
  AND ($2::bigint[] IS NULL OR m.event_id = ANY($2))
  AND ($3::timestamptz IS NULL OR m.created >= $3)
  AND ($4::timestamptz IS NULL OR m.created <= $4)
  AND ($7::timestamptz IS NULL OR (m.created, m.id) > ($7, $8::bigint))
ORDER BY m.created, m.id
LIMIT $5 OFFSET $6`

// List returns the comments that match f, oldest first.
func (s *CommentStore) List(ctx context.Context, f comment.Filter, page paging.Page) ([]comment.Comment, error) {
	rows, err := s.pool.Query(ctx, searchComments,
		idList(f.Authors), idList(f.Events), f.RangeStart, f.RangeEnd, page.Size, page.From,
		page.AfterAt(), page.AfterID())
	if err != nil {
		return nil, fmt.Errorf("query comments: %w", err)
	}
	comments, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (comment.Comment, error) {
		return scanComment(row)
	})
	if err != nil {
		return nil, fmt.Errorf("read comments: %w", err)
	}
	return comments, nil
}

func translateComment(err error, c comment.Comment) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == foreignKeyViolation {
		switch pgErr.ConstraintName {
		case commentAuthorFK:
			return apperr.New(apperr.NotFound, "user with id=%d was not found", c.Author.ID)
		case commentEventFK:
			return event.NotFound(c.Event)
		}
	}
	return err
}
