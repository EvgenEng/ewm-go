-- +goose Up
-- Text search in public events (annotation ILIKE '%text%' OR description ILIKE
-- '%text%') cannot use an ordinary btree index, so on a big table every search
-- read all published events. Trigram indexes serve ILIKE with a leading
-- wildcard. They cover only published events, as the public search does.
--
-- CREATE EXTENSION needs a role that may create extensions; pg_trgm is among
-- the modules that PostgreSQL marks as trusted, so the database owner is enough.
-- The indexes are built with a lock on writes to events: on a table of millions
-- of rows create them by hand with CREATE INDEX CONCURRENTLY before the update.
CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE INDEX events_annotation_trgm_idx ON events USING gin (annotation gin_trgm_ops) WHERE state = 'PUBLISHED';
CREATE INDEX events_description_trgm_idx ON events USING gin (description gin_trgm_ops) WHERE state = 'PUBLISHED';

-- +goose Down
DROP INDEX events_description_trgm_idx;
DROP INDEX events_annotation_trgm_idx;
