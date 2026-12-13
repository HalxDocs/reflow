#!/usr/bin/env bash
# Monitoring verification: validate Prometheus config + rules with promtool,
# boot the full stack with the monitoring overlay, run a real backfill, and
# assert that worker/API metrics land in Prometheus and rules are loaded.
#
#   bash scripts/verify-monitoring.sh
#
# Uses project "reflowfull" (same as e2e-compose; stop dev containers using
# TEMPORAL_PORT first). Defaults avoid the host PostgreSQL on 5432.
set -euo pipefail

PROJECT="${REFLOW_COMPOSE_PROJECT:-reflowfull}"
export PG_PORT="${PG_PORT:-55432}"
export API_PORT="${API_PORT:-18080}"
export TEMPORAL_PORT="${TEMPORAL_PORT:-17233}"
export TEMPORAL_UI_PORT="${TEMPORAL_UI_PORT:-18233}"
export PROM_PORT="${PROM_PORT:-19090}"
export GRAFANA_PORT="${GRAFANA_PORT:-13000}"

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

fail() { echo "FAIL: $*" >&2; exit 1; }
COMPOSE="docker compose -p $PROJECT -f docker-compose.yml -f docker-compose.monitoring.yml"

cleanup() { $COMPOSE down -v >/dev/null 2>&1 || true; }
trap cleanup EXIT

echo "== promtool validate =="
docker run --rm --entrypoint promtool \
  -v "$ROOT/deployments/monitoring:/etc/prometheus:ro" \
  prom/prometheus:v3.5.0 check config /etc/prometheus/prometheus.yml >/dev/null \
  || fail "promtool check config"
docker run --rm --entrypoint promtool \
  -v "$ROOT/deployments/monitoring:/etc/prometheus:ro" \
  prom/prometheus:v3.5.0 check rules /etc/prometheus/alerts.yaml >/dev/null \
  || fail "promtool check rules"
echo "config + rules valid"

echo "== boot stack with monitoring =="
$COMPOSE up -d --build >/dev/null 2>&1 || { $COMPOSE logs --tail=30 prometheus; fail "compose up"; }

for i in $(seq 1 60); do
  curl -fsS "http://localhost:${PROM_PORT}/-/healthy" >/dev/null 2>&1 && break
  sleep 2
  [ "$i" = "60" ] && { $COMPOSE logs --tail=20 prometheus; fail "prometheus not healthy"; }
done
for i in $(seq 1 60); do
  curl -fsS "http://localhost:${API_PORT}/readyz" >/dev/null 2>&1 && break
  sleep 2
  [ "$i" = "60" ] && fail "api not ready"
done
echo "prometheus + api healthy"

# wait until both reflow targets are up
for i in $(seq 1 30); do
  ups=$(curl -fsS "http://localhost:${PROM_PORT}/api/v1/query?query=up%7Bjob%3D~%22reflow-.%2A%22%7D" \
    | python3 -c 'import json,sys; d=json.load(sys.stdin); print(",".join(sorted(r["value"][1] for r in d["data"]["result"])))' 2>/dev/null || true)
  [ "$ups" = "1,1" ] && break
  sleep 2
done
[ "$ups" = "1,1" ] || fail "reflow targets not both up (got: $ups)"
echo "both targets up"

echo "== run backfill through containerized stack =="
make build-only >/dev/null
export REFLOW_API_URL="http://localhost:${API_PORT}" REFLOW_API_TOKEN=
export REFLOW_PROJECT_ID=default REFLOW_OUTPUT=json
export SOURCE_DB_DSN='postgres://postgres:postgres@postgres:5432/reflow?sslmode=disable'
export DESTINATION_DB_DSN="$SOURCE_DB_DSN"

./bin/reflow connection add postgres --name source-db --secret-ref env://SOURCE_DB_DSN >/dev/null
./bin/reflow connection add postgres --name dest-db --secret-ref env://DESTINATION_DB_DSN >/dev/null
./bin/reflow job create mon-e2e \
  --source-connection source-db --destination-connection dest-db \
  --source-table customers --destination-table customers_dest \
  --key-column id --key-type integer --merge-keys id \
  --write-semantics merge_upsert --batch-size 50 \
  --columns id,name,email,updated_at >/dev/null || fail "job create"
./bin/reflow job run mon-e2e --yes >/dev/null
for i in $(seq 1 30); do
  sleep 2
  s=$(./bin/reflow job status mon-e2e 2>/dev/null | python3 -c 'import json,sys; print(json.load(sys.stdin)["status"])' 2>/dev/null || true)
  [ "$s" = "completed" ] && break
done
[ "$s" = "completed" ] || fail "run did not complete (status=$s)"
echo "backfill completed"

echo "== assert metrics in Prometheus =="
written=""
for i in $(seq 1 30); do
  written=$(curl -fsS "http://localhost:${PROM_PORT}/api/v1/query?query=reflow_records_written_total" \
    | python3 -c 'import json,sys; d=json.load(sys.stdin); print(sum(float(r["value"][1]) for r in d["data"]["result"]))' 2>/dev/null || true)
  [ "${written:-0}" != "0" ] && [ -n "$written" ] && break
  sleep 3
done
[ "${written:-0}" = "250" ] || [ "${written:-0}" = "250.0" ] \
  || fail "reflow_records_written_total = $written, want 250"
echo "reflow_records_written_total = $written"

rules=$(curl -fsS "http://localhost:${PROM_PORT}/api/v1/rules" \
  | python3 -c 'import json,sys; d=json.load(sys.stdin); print(",".join(g["name"] for g in d["data"]["groups"]))')
case "$rules" in *reflow*) ;; *) fail "alert group not loaded: $rules";; esac
echo "alert groups loaded: $rules"

curl -fsS "http://localhost:${GRAFANA_PORT}/api/health" >/dev/null || fail "grafana not healthy"
echo "grafana healthy"

echo "MONITORING PASS"
