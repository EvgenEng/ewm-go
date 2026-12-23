#!/usr/bin/env bash
# Starts the compose stack and checks both services through their public APIs.
set -euo pipefail

stats=http://localhost:9090
main=http://localhost:8080
trap 'docker compose logs --no-color; docker compose down -v' EXIT

# Prints the HTTP status of a request and discards the body.
status() { curl -s -o /dev/null -w '%{http_code}' "$@"; }

# Fails unless the given command prints the expected status code.
expect() {
  local want=$1 got
  shift
  got=$("$@")
  if [ "$got" != "$want" ]; then
    echo "expected HTTP $want, got $got: $*" >&2
    exit 1
  fi
}

docker compose up -d --build --wait

for url in "$stats" "$main"; do
  for _ in $(seq 1 30); do
    curl -fsS "$url/healthz" >/dev/null && break
    sleep 1
  done
  curl -fsS "$url/healthz"; echo
done

echo "== stats-service"
curl -fsS -X POST "$stats/hit" -H 'Content-Type: application/json' \
  -d '{"app":"ewm-main-service","uri":"/pages/1","ip":"192.163.0.1","timestamp":"2022-09-06 11:00:23"}'
echo
result=$(curl -fsS -G "$stats/stats" \
  --data-urlencode 'start=2022-09-01 00:00:00' \
  --data-urlencode 'end=2022-09-30 23:59:59')
echo "$result"
echo "$result" | grep -q '"hits":1'
expect 400 status "$stats/stats"

echo "== main-service"
user='{"name":"Иван Петров","email":"ivan.petrov@practicummail.ru"}'
expect 201 status -X POST "$main/admin/users" -H 'Content-Type: application/json' -d "$user"
expect 409 status -X POST "$main/admin/users" -H 'Content-Type: application/json' -d "$user"
expect 400 status -X POST "$main/admin/users" -H 'Content-Type: application/json' -d '{"name":"И","email":"x"}'
curl -fsS "$main/admin/users" | grep -q 'ivan.petrov@practicummail.ru'

expect 201 status -X POST "$main/admin/categories" -H 'Content-Type: application/json' -d '{"name":"Концерты"}'
expect 409 status -X POST "$main/admin/categories" -H 'Content-Type: application/json' -d '{"name":"КОНЦЕРТЫ"}'
curl -fsS "$main/categories" | grep -q 'Концерты'
expect 404 status "$main/categories/9999"

echo "== events"
future=$(date -u -d '+3 days' '+%Y-%m-%d %H:%M:%S')
event='{"title":"Концерт в парке","annotation":"Большой концерт под открытым небом","description":"Подробное описание большого концерта","category":1,"eventDate":"'"$future"'","location":{"lat":55.75,"lon":37.62},"participantLimit":5}'
expect 201 status -X POST "$main/users/1/events" -H 'Content-Type: application/json' -d "$event"
expect 404 status -X POST "$main/users/999/events" -H 'Content-Type: application/json' -d "$event"
expect 404 status "$main/users/2/events/1"
curl -fsS "$main/users/1/events/1" | grep -q '"state":"PENDING"'
expect 200 status -X PATCH "$main/admin/events/1" -H 'Content-Type: application/json' -d '{"stateAction":"PUBLISH_EVENT"}'
expect 409 status -X PATCH "$main/admin/events/1" -H 'Content-Type: application/json' -d '{"stateAction":"REJECT_EVENT"}'
curl -fsS "$main/admin/events?states=PUBLISHED" | grep -q '"state":"PUBLISHED"'

echo "== public events and views"
expect 200 status "$main/events"
curl -fsS "$main/events/1" | grep -q '"views":1'
# the list reads views from the main service's own table, which the page above has just filled
listed=$(curl -fsS "$main/events?text=%D0%BA%D0%BE%D0%BD%D1%86%D0%B5%D1%80%D1%82&sort=VIEWS")
echo "$listed" | grep -q 'Концерт в парке'
echo "$listed" | grep -q '"views":1'
expect 400 status "$main/events?sort=POPULAR"
# a visit of the public page is in the statistics of the other service
curl -fsS -G "$stats/stats" --data-urlencode 'start=2000-01-01 00:00:00' --data-urlencode 'end=2100-01-01 00:00:00' \
  --data-urlencode 'uris=/events/1' | grep -q '"uri":"/events/1"'


echo "== requests"
guest='{"name":"Анна Гостья","email":"anna.guest@practicummail.ru"}'
# A rejected insert still uses up an id, so the guest's id is read, not guessed.
guest_id=$(curl -fsS -X POST "$main/admin/users" -H 'Content-Type: application/json' -d "$guest" | sed 's/.*"id":\([0-9]*\).*/\1/')
expect 409 status -X POST "$main/users/1/requests?eventId=1"
expect 201 status -X POST "$main/users/$guest_id/requests?eventId=1"
expect 409 status -X POST "$main/users/$guest_id/requests?eventId=1"
curl -fsS "$main/users/1/events/1/requests" | grep -q '"status":"PENDING"'
curl -fsS -X PATCH "$main/users/1/events/1/requests" -H 'Content-Type: application/json' \
  -d '{"requestIds":[1],"status":"CONFIRMED"}' | grep -q '"confirmedRequests":\[{'
curl -fsS "$main/events/1" | grep -q '"confirmedRequests":1'
expect 200 status -X PATCH "$main/users/$guest_id/requests/1/cancel"

echo "== observability"
# The output is kept in a variable: grep -q may quit before curl has written
# a large body, which would fail the pipeline.
for url in "$stats" "$main"; do
  expect 200 status "$url/readyz"
  metrics=$(curl -fsS "$url/metrics")
  grep -q '^ewm_http_requests_total' <<<"$metrics"
  grep -q '^ewm_db_pool_max_connections' <<<"$metrics"
done
metrics=$(curl -fsS "$main/metrics")
grep -q 'route="GET /events/{id}"' <<<"$metrics"
grep -q '^ewm_views_sync_runs_total{result="ok"}' <<<"$metrics"
# an id sent by the caller comes back, and a missing one is made up
headers=$(curl -fsS -D - -o /dev/null -H 'X-Request-Id: smoke-1' "$main/events/1")
grep -qi '^x-request-id: smoke-1' <<<"$headers"
headers=$(curl -fsS -D - -o /dev/null "$main/healthz")
grep -qi '^x-request-id: [0-9a-f]\{16\}' <<<"$headers"

# the services describe themselves
for url in "$stats" "$main"; do
  spec=$(curl -fsS "$url/openapi.yaml")
  grep -q '^openapi: 3.0.3' <<<"$spec"
done

echo "== cursor paging"
# one user a page: the header leads to the next one, and the last page has none
headers=$(curl -fsS -D - -o /dev/null "$main/admin/users?size=1")
cursor=$(sed -n 's/^[Xx]-[Nn]ext-[Cc]ursor: \([^\r]*\).*/\1/p' <<<"$headers")
test -n "$cursor"
page=$(curl -fsS "$main/admin/users?size=1&cursor=$cursor")
second=$(curl -fsS "$main/admin/users?from=1&size=1")
test "$page" = "$second"
expect 400 status "$main/admin/users?from=1&cursor=$cursor"
expect 400 status "$main/admin/users?cursor=garbage"
headers=$(curl -fsS -D - -o /dev/null "$main/admin/users?size=1000")
if grep -qi '^x-next-cursor' <<<"$headers"; then
  echo 'the last page has a next cursor' >&2
  exit 1
fi

echo "== comments"
expect 201 status -X POST "$main/users/$guest_id/events/1/comments" -H 'Content-Type: application/json' -d '{"message":"Отличный концерт!"}'
expect 400 status -X POST "$main/users/$guest_id/events/1/comments" -H 'Content-Type: application/json' -d '{"message":"да"}'
expect 404 status -X POST "$main/users/$guest_id/events/999/comments" -H 'Content-Type: application/json' -d '{"message":"Нет такого"}'
curl -fsS "$main/events/1/comments" | grep -q 'Отличный концерт'
curl -fsS "$main/events/1" | grep -q '"commentsCount":1'
expect 404 status -X PATCH "$main/users/1/comments/1" -H 'Content-Type: application/json' -d '{"message":"Подделка"}'
expect 200 status -X PATCH "$main/users/$guest_id/comments/1" -H 'Content-Type: application/json' -d '{"message":"Лучший концерт!"}'
curl -fsS "$main/admin/comments?events=1" | grep -q 'Лучший концерт'
expect 409 status -X DELETE "$main/admin/users/$guest_id"
expect 204 status -X DELETE "$main/admin/comments/1"
expect 404 status -X DELETE "$main/users/$guest_id/comments/1"

echo "== compilations"
expect 201 status -X POST "$main/admin/compilations" -H 'Content-Type: application/json' -d '{"title":"Летние концерты","pinned":true,"events":[1]}'
expect 409 status -X POST "$main/admin/compilations" -H 'Content-Type: application/json' -d '{"title":"ЛЕТНИЕ КОНЦЕРТЫ"}'
expect 404 status -X POST "$main/admin/compilations" -H 'Content-Type: application/json' -d '{"title":"Другая","events":[999]}'
curl -fsS "$main/compilations?pinned=true" | grep -q 'Концерт в парке'
expect 200 status "$main/compilations/1"
expect 204 status -X DELETE "$main/admin/compilations/1"
expect 404 status "$main/compilations/1"
expect 200 status "$main/events/1"

expect 409 status -X DELETE "$main/admin/categories/1"
expect 409 status -X DELETE "$main/admin/users/1"
expect 409 status -X DELETE "$main/admin/users/$guest_id"

echo "== authentication"
# Restart the main service with authentication on. Its database stays.
AUTH_ENABLED=true JWT_SECRET=smoke-test-secret-of-32-bytes-or-more \
  ADMIN_EMAIL=admin@example.com ADMIN_PASSWORD='smoke admin password' \
  docker compose up -d --force-recreate --no-deps --wait main-service
for _ in $(seq 1 30); do
  curl -fsS "$main/healthz" >/dev/null && break
  sleep 1
done
json='Content-Type: application/json'
expect 200 status "$main/categories"
expect 401 status "$main/admin/users"
expect 401 status -X POST "$main/auth/login" -H "$json" -d '{"email":"admin@example.com","password":"wrong password"}'
admin_login=$(curl -fsS -X POST "$main/auth/login" -H "$json" -d '{"email":"admin@example.com","password":"smoke admin password"}')
admin_token=$(echo "$admin_login" | grep -o '"token":"[^"]*"' | cut -d'"' -f4)
test -n "$admin_token"
expect 200 status "$main/admin/users" -H "Authorization: Bearer $admin_token"
expect 201 status -X POST "$main/auth/register" -H "$json" -d '{"name":"Мария Сидорова","email":"maria@example.com","password":"maria password 1"}'
maria_login=$(curl -fsS -X POST "$main/auth/login" -H "$json" -d '{"email":"maria@example.com","password":"maria password 1"}')
maria_token=$(echo "$maria_login" | grep -o '"token":"[^"]*"' | cut -d'"' -f4)
test -n "$maria_token"
maria_id=$(echo "$maria_login" | grep -o '"id":[0-9]*' | cut -d: -f2)
expect 401 status "$main/users/$maria_id/events"
expect 200 status "$main/users/$maria_id/events" -H "Authorization: Bearer $maria_token"
expect 403 status "$main/users/1/events" -H "Authorization: Bearer $maria_token"
expect 403 status "$main/admin/users" -H "Authorization: Bearer $maria_token"
expect 200 status "$main/users/$maria_id/events" -H "Authorization: Bearer $admin_token"

echo "smoke test passed"
