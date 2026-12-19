#!/usr/bin/env bash
# Starts the compose stack and checks the stats-service through its public API.
set -euo pipefail

base=http://localhost:9090
trap 'docker compose logs --no-color; docker compose down -v' EXIT

docker compose up -d --build --wait

for _ in $(seq 1 30); do
  curl -fsS "$base/healthz" >/dev/null && break
  sleep 1
done
curl -fsS "$base/healthz"; echo

curl -fsS -X POST "$base/hit" -H 'Content-Type: application/json' \
  -d '{"app":"ewm-main-service","uri":"/events/1","ip":"192.163.0.1","timestamp":"2022-09-06 11:00:23"}'
echo

stats=$(curl -fsS -G "$base/stats" \
  --data-urlencode 'start=2022-09-01 00:00:00' \
  --data-urlencode 'end=2022-09-30 23:59:59')
echo "$stats"
echo "$stats" | grep -q '"hits":1'

status=$(curl -s -o /dev/null -w '%{http_code}' "$base/stats")
test "$status" = 400
echo "smoke test passed"
