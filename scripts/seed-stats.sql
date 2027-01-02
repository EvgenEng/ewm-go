-- Fills the stats-service database with two million hits over the last 30
-- days, for the events 1..200000 and for the list of events.
--
--   docker compose exec -T stats-db psql -U postgres -d ewm_stats < scripts/seed-stats.sql
--   (in PowerShell: Get-Content scripts\seed-stats.sql | docker compose exec -T stats-db psql -U postgres -d ewm_stats)
\set ON_ERROR_STOP on
\timing on

INSERT INTO hits (app, uri, ip, ts)
SELECT 'ewm-main-service',
       CASE WHEN g % 20 = 0 THEN '/events' ELSE '/events/' || (1 + (g * 7919) % 200000) END,
       ('10.' || (g % 256) || '.' || ((g / 256) % 256) || '.' || ((g / 65536) % 256 + 1))::inet,
       now() - make_interval(secs => (g * 1297) % 2592000)
FROM generate_series(1::bigint, 2000000) AS g;

ANALYZE;
SELECT count(*) AS hits FROM hits;
