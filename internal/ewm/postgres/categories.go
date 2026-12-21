package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/category"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
)

// CategoryStore keeps categories in the categories table.
type CategoryStore struct {
	pool *pgxpool.Pool
}

// NewCategoryStore returns a CategoryStore that uses pool.
func NewCategoryStore(pool *pgxpool.Pool) *CategoryStore {
	return &CategoryStore{pool: pool}
}

func duplicateName(name string) string {
	return fmt.Sprintf("a category named %q already exists", name)
}

// Add inserts c and returns it with its generated ID.
func (s *CategoryStore) Add(ctx context.Context, c category.Category) (category.Category, error) {
	err := s.pool.QueryRow(ctx,
		`INSERT INTO categories (name, name_key) VALUES ($1, $2) RETURNING id`,
		c.Name, category.NameKey(c.Name)).Scan(&c.ID)
	if err != nil {
		return category.Category{}, fmt.Errorf("insert category: %w", translate(err, duplicateName(c.Name)))
	}
	return c, nil
}

// Update renames the category c.ID.
func (s *CategoryStore) Update(ctx context.Context, c category.Category) (category.Category, error) {
	err := s.pool.QueryRow(ctx,
		`UPDATE categories SET name = $2, name_key = $3 WHERE id = $1 RETURNING id, name`,
		c.ID, c.Name, category.NameKey(c.Name)).Scan(&c.ID, &c.Name)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return category.Category{}, notFound(c.ID)
	case err != nil:
		return category.Category{}, fmt.Errorf("update category: %w", translate(err, duplicateName(c.Name)))
	}
	return c, nil
}

// Delete removes the category with the given ID.
func (s *CategoryStore) Delete(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM categories WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete category: %w", translate(err, ""))
	}
	if tag.RowsAffected() == 0 {
		return notFound(id)
	}
	return nil
}

// Get returns the category with the given ID.
func (s *CategoryStore) Get(ctx context.Context, id int64) (category.Category, error) {
	var c category.Category
	err := s.pool.QueryRow(ctx, `SELECT id, name FROM categories WHERE id = $1`, id).Scan(&c.ID, &c.Name)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return category.Category{}, notFound(id)
	case err != nil:
		return category.Category{}, fmt.Errorf("select category: %w", err)
	}
	return c, nil
}

// List returns a window of categories ordered by ID.
func (s *CategoryStore) List(ctx context.Context, page paging.Page) ([]category.Category, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id, name FROM categories WHERE $3::bigint IS NULL OR id > $3 ORDER BY id LIMIT $1 OFFSET $2`,
		page.Size, page.From, page.AfterID())
	if err != nil {
		return nil, fmt.Errorf("query categories: %w", err)
	}
	cats, err := pgx.CollectRows(rows, pgx.RowToStructByPos[category.Category])
	if err != nil {
		return nil, fmt.Errorf("read categories: %w", err)
	}
	return cats, nil
}

func notFound(id int64) error {
	return apperr.New(apperr.NotFound, "category with id=%d was not found", id)
}
