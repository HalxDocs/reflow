#!/usr/bin/env bash
# Local throughput benchmark: time full backfills of a seeded table at
# several batch sizes against local PostgreSQL + Temporal + api/worker.
#
#   PGPORT=5433 bash scripts/bench-local.sh
#
# Numbers are machine-relative; use them for trend comparisons (batch-size
# effects, regressions), not as absolute throughput claims.
set -euo pipefail

PGHOST="${PGHOST:-localhost}"
PGPORT="${PGPORT:-5432}"
PGUSER="${PGUSER:-postgres}"
export PGPASSWORD="${PGPASSWORD:-postgres}"
DB="${REFLOW_BENCH_DB:-reflow_bench}"
ROWS="${REFLOW_BENCH_ROWS:-20000}"
API_PORT="${REFLOW_BENCH_API_PORT:-18081}"
DSN="postgres://${PGUSER}:${PGPASSWORD}@${PGHOST}:${PGPORT}/${DB}?sslmode=disable"

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

psql_admin() { psql -h "$PGHOST" -p "$PGPORT" -U "$PGUSER" -d postgres "$@"; }
psql_db()    { psql -h "$PGHOST" -p "$PGPORT" -U "$PGUSER" -d "$DB" "$@"; }

echo "== scratch database $DB ($ROWS rows) =="
psql_admin -qc "DROP DATABASE IF EXISTS ${DB}" -qc "CREATE DATABASE ${DB}" >/dev/null
psql_db -q <<SQL
CREATE TABLE customers (id BIGINT PRIMARY KEY, name TEXT NOT NULL, email TEXT NOT NULL, updated_at TIMESTAMPTZ NOT NULL);
INSERT INTO customers SELECT g, 'customer-'||g, 'c'||g||'@bench.test', now() FROM generate_series(1, ${ROWS}) g;
CREATE TABLE customers_bench_dest (id BIGINT PRIMARY KEY, name TEXT NOT NULL, email TEXT NOT NULL, updated_at TIMESTAMPTZ NOT NULL);
SQL

make build-only >/dev/null 2>&1 || true

export DATABASE_URL="$DSN" REFLOW_DATABASE_URL="$DSN"
export REFLOW_TEMPORAL_HOST_PORT="${REFLOW_TEMPORAL_HOST_PORT:-localhost:7233}"
export REFLOW_TEMPORAL_NAMESPACE=default REFLOW_TEMPORAL_TASK_QUEUE=reflow
export REFLOW_PROJECT_ID=default REFLOW_ENV=development REFLOW_AUTO_MIGRATE=true
export REFLOW_API_TOKEN= SOURCE_DB_DSN="$DSN" DESTINATION_DB_DSN="$DSN"
export REFLOW_API_URL="http://localhost:${API_PORT}" REFLOW_OUTPUT=json

REFLOW_API_ADDR=":${API_PORT}" ./bin/reflow-api >/tmp/reflow-bench-api.log 2>&1 &
APIPID=$!
./bin/reflow-worker >/tmp/reflow-bench-worker.log 2>&1 &
WORKERPID=$!
cleanup() { kill "$WORKERPID" "$APIPID" 2>/dev/null || true; }
trap cleanup EXIT
for i in $(seq 1 50); do curl -fsS "http://localhost:${API_PORT}/readyz" >/dev/null 2>&1 && break; sleep 0.2; done
sleep 1

./bin/reflow connection add postgres --name source-db --secret-ref env://SOURCE_DB_DSN >/dev/null
./bin/reflow connection add postgres --name dest-db --secret-ref env://DESTINATION_DB_DSN >/dev/null

printf '%-10s %-10s %-10s %s\n' "batch" "batches" "seconds" "rows/sec"
for bs in 50 500 5000; do
  job="bench-$bs"
  psql_db -qc "TRUNCATE customers_bench_dest;" >/dev/null
  psql_db -qc "DELETE FROM _reflow_batch_log;" >/dev/null 2>&1 || true
  ./bin/reflow job create "$job" \
    --source-connection source-db --destination-connection dest-db \
    --source-table customers --destination-table customers_bench_dest \
    --key-column id --key-type integer --merge-keys id \
    --write-semantics merge_upsert --batch-size "$bs" \
    --columns id,name,email,updated_at >/dev/null 2>&1 || true
  start=$(date +%s.%N)
  ./bin/reflow job run "$job" --yes >/dev/null
  for i in $(seq 1 120); do
    sleep 1
    s=$(./bin/reflow job status "$job" 2>/dev/null | python3 -c 'import json,sys; print(json.load(sys.stdin)["status"])' 2>/dev/null || true)
    [ "$s" = "completed" ] && break
  done
  end=$(date +%s.%N)
  elapsed=$(python3 -c "print(f'{$end-$start:.2f}')")
  printf '%-10s %-10s %-10s %s\n' "$bs" "$(( (ROWS + bs - 1) / bs ))" "$elapsed" \
    "$(python3 -c "print(f'{${ROWS}/$elapsed:,.0f}')")"
  [ "$s" = "completed" ] || { echo "FAIL: $job status=$s"; exit 1; }
done
echo "BENCH DONE ($ROWS rows, local containers)"
