-- +goose Up
-- The number of different visitors of a published event, copied here from
-- stats-service so that lists can be ordered by it in SQL.
ALTER TABLE events ADD COLUMN views bigint NOT NULL DEFAULT 0 CONSTRAINT events_views_check CHECK (views >= 0);

CREATE INDEX events_published_views_idx ON events (views DESC, event_date, id) WHERE state = 'PUBLISHED';

-- +goose Down
DROP INDEX events_published_views_idx;
ALTER TABLE events DROP COLUMN views;
