# ewm-go

[![ci](https://github.com/EvgenEng/ewm-go/actions/workflows/ci.yml/badge.svg)](https://github.com/EvgenEng/ewm-go/actions/workflows/ci.yml)
[![Go](https://img.shields.io/badge/go-1.26-00ADD8?logo=go)](go.mod)
[![License: MIT](https://img.shields.io/badge/license-MIT-green.svg)](LICENSE)

"Explore With Me" in Go: an events board made of two services. It is a from-scratch rewrite of my
learning project [java-explore-with-me](https://github.com/EvgenEng/java-explore-with-me) (Spring Boot, Hibernate).
The full documentation of every endpoint is in Russian: [README.md](README.md).

| Service | What it does |
| --- | --- |
| **stats-service** (`:9090`) | records hits of endpoints and counts them, optionally by unique IP |
| **main-service** (`:8080`) | users, categories, events with moderation, participation requests, compilations, comments |

The API contract is the same as in the Java version; everything under it was redone.

## Java version vs. this one

| | Java | ewm-go |
| --- | --- | --- |
| HTTP | Spring MVC | `net/http` with the standard method-and-path router |
| Database | Hibernate, `create-drop` (data lost on restart) | `pgx`, hand-written SQL, embedded [goose](https://github.com/pressly/goose) migrations |
| Tests | Postman collections only | unit and integration tests on a real PostgreSQL, end-to-end tests over HTTP, race detector |
| Uniqueness | check, then insert (racy) | database constraints; concurrent requests cannot create duplicates |
| Participant limit | check, then save | row lock in a transaction; a test fires 20 concurrent requests for 3 seats |
| Errors | stack trace in the response | safe message for the client, details in the log |
| Shutdown | none | graceful: in-flight requests finish |
| CI/CD | the course's shared workflow | own: vet, tests, golangci-lint, compose smoke test, tagged releases to GHCR |
| Image | JDK + Maven | static binary in distroless, non-root |

## Quick start

Docker is all you need. Images are published on every release (`linux/amd64`, `linux/arm64`):

```bash
curl -fsSLO https://raw.githubusercontent.com/EvgenEng/ewm-go/main/docker-compose.ghcr.yml
docker compose -f docker-compose.ghcr.yml up
```

Pick a version with `EWM_VERSION=0.7.0` (PowerShell: `$env:EWM_VERSION = "0.7.0"`). Binaries for Linux, macOS and
Windows with checksums are attached to every [release](https://github.com/EvgenEng/ewm-go/releases).
To build from source instead: `docker compose up --build`.

```bash
curl -X POST localhost:8080/admin/users -H 'Content-Type: application/json' \
  -d '{"name":"Ivan Petrov","email":"ivan@example.com"}'
curl localhost:8080/admin/users
```

```powershell
$body = '{"name":"Ivan Petrov","email":"ivan@example.com"}'
Invoke-RestMethod -Method Post -Uri http://localhost:8080/admin/users `
  -ContentType 'application/json; charset=utf-8' -Body ([Text.Encoding]::UTF8.GetBytes($body))
```

Configuration is by environment variables: `DATABASE_URL` (required), `HTTP_ADDR`, `LOG_LEVEL`, `LOG_FORMAT`,
`SHUTDOWN_TIMEOUT`, `SHUTDOWN_DELAY`, and for main-service `STATS_SERVICE_URL` (empty: views are not counted),
`VIEWS_SYNC_INTERVAL`, `AUTH_ENABLED`, `JWT_SECRET`, `JWT_TTL`, `ADMIN_EMAIL` and `ADMIN_PASSWORD`.

## Performance

How to check that the service holds up under load and where it gives out. Everything below can be repeated on your own machine.

**1. Data.** Any query is fast on an empty database, so fill it first: 5,000 users, 200,000 events, about
800,000 requests and 2,000,000 visits in the statistics (about 15 seconds per script).

```powershell
docker compose up -d
Get-Content scripts\seed-main.sql  | docker compose exec -T main-db  psql -U postgres -d ewm_main
Get-Content scripts\seed-stats.sql | docker compose exec -T stats-db psql -U postgres -d ewm_stats
```

**2. Load.** [hammer](https://github.com/EvgenEng/hammer) hits an endpoint with 20 parallel clients for 10 seconds:

```powershell
hammer -d 10s -c 20 "http://localhost:8080/events"
hammer -d 10s -c 20 "http://localhost:8080/events?text=event%2019999"
hammer -d 10s -c 20 "http://localhost:8080/events?sort=VIEWS"
hammer -d 10s -c 20 "http://localhost:8080/events/1234"
```

**3. Profile.** Profiling is off by default. The `PPROF_ADDR` variable turns it on at a separate port that must
not be exposed; a ready setup for compose is in `docker-compose.pprof.yml`.

```powershell
docker compose -f docker-compose.yml -f docker-compose.pprof.yml up -d
# in a second window, while hammer runs:
go tool pprof -top -cum "http://127.0.0.1:6060/debug/pprof/profile?seconds=10"
```

**4. Query plan.** The profile finds the slow query, and `EXPLAIN (ANALYZE, BUFFERS)` shows why it is slow:

```powershell
docker compose exec main-db psql -U postgres -d ewm_main -c "EXPLAIN (ANALYZE, BUFFERS) SELECT id FROM events WHERE state = 'PUBLISHED' AND (annotation ILIKE '%zzzznotfound%' OR description ILIKE '%zzzznotfound%') ORDER BY event_date, id LIMIT 10"
```

### What was found

Data: 200,000 events, 2,000,000 visits; hammer, 20 clients, 10 seconds, a laptop running Docker Desktop.

**Text search.** The profile and the query plan point to one bottleneck: `annotation ILIKE '%text%' OR description ILIKE '%text%'`
cannot use an ordinary index. `EXPLAIN (ANALYZE)` shows a walk over `events_state_date_idx` that discards about 180,000 rows one by
one on every request. Migration `00008` adds two GIN indexes with `pg_trgm` over published events, and the same query
runs as a bitmap over the two indexes.

| `GET /events?text=event%2019999` | Before | After |
| --- | --- | --- |
| Throughput | 12.8 requests/s | 513.6 requests/s |
| p50 | 1.20 s | 37.3 ms |
| p99 | 2.34 s | 68.8 ms |

That is about 40 times more throughput and a 32 times lower p50.

**Connections to stats-service.** Every public request makes one call to stats-service. The client kept only two idle
connections, so under load it opened a new one for almost every call: in the CPU profile of `GET /events` about 10% of the
time went into setting up TCP connections. Now the client keeps up to 128 connections (`TestDefaultClientReusesConnections`
fails if it goes back to two). Throughput does not show it on my machine: `/events` gave 1842 requests/s before and 1825
after, which is within the noise, so I do not claim a gain.

**About noise.** On a laptop the same request varies a lot from run to run: `/events/1234` showed 787, 556 and 1034
requests/s on the same data, `sort=VIEWS` showed 991, 871 and 1455. So a difference below one and a half times between
two runs is not a result, and a comparison needs several repeated runs. The text search is far outside this spread.

## Observability

Both services serve `GET /healthz` (database reachable), `GET /readyz` (database reachable and not shutting
down: it turns `503` as soon as shutdown begins, and `SHUTDOWN_DELAY` keeps the server up for that long so a load
balancer can notice) and `GET /metrics` (Prometheus).

- **Request id.** Every response has an `X-Request-Id` header: the caller's own if it is a short plain token,
  otherwise a random one. It is in every access-log line as `request_id`, and main-service passes it on to
  stats-service, so one user request can be found by one id in both logs.
- **Metrics:** `ewm_http_requests_total`, `ewm_http_request_duration_seconds`, `ewm_http_requests_in_flight`
  (labeled by route pattern, not by path, with unknown routes folded into `unmatched`), `ewm_db_pool_*` from the
  connection pool, `ewm_views_sync_*` for the background job (alert on
  `time() - ewm_views_sync_last_success_timestamp_seconds`), plus the standard `go_*` and `process_*`.
  `/metrics` shares the API port and has no access control: restrict it at the reverse proxy.

## Paging

Every list takes `from` and `size`, as in the original specification, and long lists can be read with a **cursor**:

```
curl -i 'localhost:8080/admin/users?size=100'
# X-Next-Cursor: eyJrIjoiaWQiLCJpIjoxMDB9
curl 'localhost:8080/admin/users?size=100&cursor=eyJrIjoiaWQiLCJpIjoxMDB9'
```

- A full page answers with `X-Next-Cursor`; its value is the `cursor` of the next request. A page shorter than `size`
  is the last one and has no header. The body is still an array, so clients that do not need cursors do not notice.
- `cursor` replaces `from`; both together are `400`. The token is opaque; a token of another list, or of another
  `sort`, is `400` too.
- A cursor is the position of the last item returned, and the next page is chosen by a condition on the sort key
  (`WHERE (event_date, id) > (...)`), not by skipping rows. A page therefore costs the same at any depth, and items
  added or removed meanwhile neither shift the neighbouring pages nor repeat, which `OFFSET` cannot promise.
- Orders: by `id` (users, categories, the events of a user, the administrator's event search, compilations), by time
  and `id` (comments), by event date and `id` (`GET /events`), by views, date and `id` (`GET /events?sort=VIEWS`).
  The last key is always `id`, so items with equal keys are neither lost nor repeated.
- The views counter changes (a background sync refreshes it) while a cursor remembers the value at the time. An event
  whose views overtake the cursor between two requests does not show up on the next page, which is the price of
  keyset paging on a counter. Sort by date for an exact walk in a fixed order.

## Authentication

By default (`AUTH_ENABLED=false`) nothing changes and every endpoint is open. With `AUTH_ENABLED=true` the main service
wants a token: `/admin/...` is for administrators, `/users/{userId}/...` for that user and administrators, everything
else (`/events`, `/categories`, `/compilations`, `/auth/...`, probes) is public. The rule comes from the route path, so a
new route under those prefixes is protected at once; a test walks every route with no token, a bad, an expired and
another user's token, and a second test compares the OpenAPI document with the result.

`POST /auth/register` creates a `USER`, `POST /auth/login` returns an HS256 JWT with the role and the expiry time, and
`POST /admin/users` takes an optional `password`. The first administrator is created at start from `ADMIN_EMAIL` and
`ADMIN_PASSWORD` unless the address exists. Passwords are bcrypt hashes (8 characters to 72 bytes); a wrong email and a
wrong password look the same. A missing, bad or expired token gives `401` with `WWW-Authenticate: Bearer`, someone
else's resource or a wrong role `403`. The service does not start with authentication on and no `JWT_SECRET` of at
least 32 bytes. `JWT_TTL` defaults to `1h`.

Left out on purpose: refresh tokens, revoking a token before it expires, email confirmation, password recovery and
limits on login attempts.

## API documentation (OpenAPI)

Both services are described by an OpenAPI 3.0 document and serve it themselves:

| Service | Document in the repository | Address of a running service |
| --- | --- | --- |
| main-service | `internal/ewm/api/openapi.yaml` | `GET http://localhost:8080/openapi.yaml` |
| stats-service | `internal/stats/api/openapi.yaml` | `GET http://localhost:9090/openapi.yaml` |

To browse it as a page with try-it-out requests, run Swagger UI (then open `http://localhost:8081`) or paste the
file into editor.swagger.io:

```
docker run --rm -p 8081:8080 -e SWAGGER_JSON=/spec/openapi.yaml \
  -v "$PWD/internal/ewm/api/openapi.yaml:/spec/openapi.yaml" swaggerapi/swagger-ui
```

The documents cannot drift silently, the tests see to that:

- **routes**: the routes of the router and the operations of the document must be the same set. A new endpoint
  without a description, or a description of a missing endpoint, fails the build;
- **responses**: in the end-to-end tests (a real database and a real stats-service) every response is validated
  against the schema of its operation, error codes and the `ApiError` body included. A renamed field or an undocumented
  status does not pass CI;
- the document itself is checked for validity by [kin-openapi](https://github.com/getkin/kin-openapi).

## Development

Go 1.26 or newer. Integration tests need PostgreSQL and are skipped without `TEST_DATABASE_URL`
(each test works in its own schema, so any database will do):

```bash
docker run -d --name ewm-test-db -e POSTGRES_PASSWORD=postgres -p 55432:5432 postgres:17
export TEST_DATABASE_URL="postgres://postgres:postgres@127.0.0.1:55432/postgres?sslmode=disable"
go test -race -count=1 ./...
```

## Design notes

- **Layers.** `api` (HTTP) → domain services → `postgres` (storage). Interfaces are declared where they are
  used, so every layer is tested with fakes and only the storage and the end-to-end tests need a database.
- **Errors** have three kinds (`apperr`: invalid, not found, conflict) that the HTTP layer maps to 400, 404, 409
  once. Anything else is logged and shown to the client as an opaque 500.
- **Seat limits.** A request and the initiator's decision run in a transaction that locks the event row first and
  counts confirmed requests in a separate statement afterwards: a count in the same statement as the wait for
  the lock would use a stale snapshot. A concurrency test found exactly this bug.
- **Views** are copied from stats-service into `events.views`, so lists are ordered and paged by views in SQL
  and do not call another service. A single event page reads the exact count from stats-service and stores it at
  once; a background job refreshes all published events every `VIEWS_SYNC_INTERVAL` (default `1m`), in batches of
  200. A list can therefore lag by one interval, and if stats-service is down the last known values are served.
  The sync is linear in the number of published events: fine for thousands, while millions would need the
  statistics to report which pages changed.
- **Releases.** A tag `vX.Y.Z` runs the tests, pushes both images to GHCR (`X.Y.Z`, `X.Y`, `latest`) and creates
  a GitHub release with binaries and `SHA256SUMS`. The version is injected with `-ldflags`, so the tag is the
  single source of truth.

## License

MIT
