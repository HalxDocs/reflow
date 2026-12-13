#!/usr/bin/env bash
# Full-stack compose test: builds the image, boots postgres + temporal +
# api + worker via docker compose, runs a real backfill through the public
# API/CLI, and asserts the destination contents.
#
#   bash scripts/e2e-compose.sh
#
# Uses project "reflowfull" (ports 5432/7233/8080 must be free) and removes
# its containers + volume on exit (KEEP_VOLUME=1 to keep the volume).
set -euo pipefail

PROJECT="${REFLOW_COMPOSE_PROJECT:-reflowfull}"
export PG_PORT="${PG_PORT:-55432}"
export API_PORT="${API_PORT:-8080}"
export TEMPORAL_PORT="${TEMPORAL_PORT:-7233}"
export TEMPORAL_UI_PORT="${TEMPORAL_UI_PORT:-8233}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

fail() { echo "FAIL: $*" >&2; exit 1; }

cleanup() {
  if [ "${KEEP_VOLUME:-0}" = "1" ]; then
    docker compose -p "$PROJECT" down >/dev/null 2>&1 || true
  else
    docker compose -p "$PROJECT" down -v >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

echo "== build + up (project $PROJECT) =="
docker compose -p "$PROJECT" up -d --build 2>&1 | tail -3

for i in $(seq 1 60); do
  curl -fsS http://localhost:${API_PORT}/readyz >/dev/null 2>&1 && break
  sleep 2
  [ "$i" = "60" ] && fail "api did not become ready (see: docker compose -p $PROJECT logs api)"
done
echo "api ready"

export REFLOW_API_URL=http://localhost:${API_PORT}
export REFLOW_API_TOKEN= REFLOW_PROJECT_ID=default REFLOW_OUTPUT=json
export SOURCE_DB_DSN='postgres://postgres:postgres@postgres:5432/reflow?sslmode=disable'
export DESTINATION_DB_DSN="$SOURCE_DB_DSN"

make build-only >/dev/null

echo "== connections + job (through containerized api/worker) =="
./bin/reflow connection add postgres --name source-db --secret-ref env://SOURCE_DB_DSN >/dev/null
./bin/reflow connection add postgres --name dest-db --secret-ref env://DESTINATION_DB_DSN >/dev/null
./bin/reflow job create compose-e2e \
  --source-connection source-db --destination-connection dest-db \
  --source-table customers --destination-table customers_dest \
  --key-column id --key-type integer --merge-keys id \
  --write-semantics merge_upsert --batch-size 50 \
  --columns id,name,email,updated_at >/dev/null || {
    echo "--- api logs ---"; docker compose -p "$PROJECT" logs --tail=30 api worker
    fail "job create failed"
  }
./bin/reflow job validate compose-e2e >/dev/null || fail "job validate failed"
./bin/reflow job run compose-e2e --yes >/dev/null

for i in $(seq 1 30); do
  sleep 2
  s=$(./bin/reflow job status compose-e2e 2>/dev/null | python3 -c 'import json,sys; print(json.load(sys.stdin)["status"])' 2>/dev/null || true)
  [ "$s" = "completed" ] && break
  [ "$s" = "failed" ] && { docker compose -p "$PROJECT" logs --tail=40 worker; fail "run failed"; }
done
[ "$s" = "completed" ] || fail "run did not complete (status=$s)"

./bin/reflow job status compose-e2e | python3 -c '
import json,sys
d=json.load(sys.stdin)
assert d["source_count"]==250 and d["destination_count"]==250, d
assert d["checkpoint_position"]=="250", d
assert d["batches_failed"]==0, d
print("run counters OK")
' || fail "run counters"

PGPASSWORD=postgres psql -h localhost -p ${PG_PORT} -U postgres -d reflow -tAc \
  "SELECT count(*)||','||count(DISTINCT id) FROM customers_dest" | grep -qx "250,250" \
  || fail "destination contents"

echo "COMPOSE E2E PASS"
