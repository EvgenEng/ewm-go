-- Fills the main-service database with a volume of data that makes the
-- queries measurable: 5,000 users, 30 categories, 200,000 events (nine in ten
-- published, spread over the next year) and a few confirmed requests for each
-- published event. Meant for an empty database, for load tests only.
--
--   docker compose exec -T main-db psql -U postgres -d ewm_main < scripts/seed-main.sql
--   (in PowerShell: Get-Content scripts\seed-main.sql | docker compose exec -T main-db psql -U postgres -d ewm_main)
--
-- The numbers come from a fixed formula, not from random(), so that two runs
-- make the same data.
\set ON_ERROR_STOP on
\timing on

INSERT INTO users (name, email, email_key)
SELECT 'User ' || g, 'user' || g || '@example.com', 'user' || g || '@example.com'
FROM generate_series(1, 5000) AS g;

INSERT INTO categories (name, name_key)
SELECT 'Seed category ' || g, 'seed category ' || g
FROM generate_series(1, 30) AS g;

-- The ids of the new categories are not taken for granted: they may not start at 1.
INSERT INTO events (title, annotation, description, category_id, initiator_id, lat, lon,
                    event_date, created_on, published_on, paid, participant_limit,
                    request_moderation, state, views)
SELECT 'Event ' || g,
       'Annotation of the event ' || g || ': ' || repeat(md5(g::text) || ' ', 1 + g % 3),
       'Description of the event ' || g || '. ' || repeat(md5((g * 7)::text) || ' ', 4 + g % 8),
       (SELECT min(id) FROM categories WHERE name LIKE 'Seed category %') + g % 30,
       (SELECT min(id) FROM users WHERE email LIKE 'user%@example.com') + g % 5000,
       55 + (g % 1000) / 100.0, 37 + (g % 777) / 100.0,
       now() + make_interval(mins => 180 + (g * 2653) % 525600),
       now() - interval '30 days',
       CASE WHEN g % 10 <> 0 THEN now() - interval '20 days' END,
       g % 7 = 0,
       CASE WHEN g % 4 = 0 THEN 0 ELSE 10 + g % 190 END,
       g % 2 = 0,
       CASE WHEN g % 10 <> 0 THEN 'PUBLISHED' ELSE 'PENDING' END,
       CASE WHEN g % 10 <> 0 THEN (g * 31) % 1000 ELSE 0 END
FROM generate_series(1, 200000) AS g;

-- One to eight confirmed requests for each published event. The requester
-- is chosen so that one person never asks twice for the same event.
INSERT INTO requests (event_id, requester_id, created, status)
SELECT e.id,
       (SELECT min(id) FROM users WHERE email LIKE 'user%@example.com') + (e.id + j * 37) % 5000,
       now() - interval '10 days',
       CASE WHEN j % 5 = 0 THEN 'PENDING' ELSE 'CONFIRMED' END
FROM events e
CROSS JOIN LATERAL generate_series(1, 1 + e.id % 8) AS j
WHERE e.state = 'PUBLISHED';

ANALYZE;
SELECT (SELECT count(*) FROM events) AS events, (SELECT count(*) FROM requests) AS requests;
