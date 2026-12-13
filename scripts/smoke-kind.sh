#!/usr/bin/env bash
# Kind smoke test: create (or reuse) a Kind cluster, load the locally built
# image, install the Helm chart against in-cluster PostgreSQL + Temporal,
# run a real backfill through the public API, and assert the result.
#
#   bash scripts/smoke-kind.sh
#
# Requires: docker, kind, kubectl, helm, go, python3, psql (client only for
# the script's own seeding via kubectl exec — actually not needed on host).
# Env: KEEP_CLUSTER=1 keeps the cluster on exit; CLUSTER=reflow-smoke.
set -euo pipefail

CLUSTER="${CLUSTER:-reflow-smoke}"
export PATH="$HOME/.local/bin:$PATH"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

fail() { echo "FAIL: $*" >&2; exit 1; }
command -v kind >/dev/null || fail "kind not installed"
command -v kubectl >/dev/null || fail "kubectl not installed"
command -v helm >/dev/null || fail "helm not installed"

PF_PID=""
cleanup() {
  [ -n "$PF_PID" ] && kill "$PF_PID" >/dev/null 2>&1 || true
  if [ "${KEEP_CLUSTER:-0}" != "1" ]; then
    kind delete cluster --name "$CLUSTER" >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

echo "== cluster $CLUSTER =="
if ! kind get clusters 2>/dev/null | grep -qx "$CLUSTER"; then
  kind create cluster --name "$CLUSTER" --wait 120s >/dev/null
fi
kubectl config use-context "kind-${CLUSTER}" >/dev/null

echo "== build + load image =="
docker build -f deployments/docker/Dockerfile -t reflow:kindtest . >/dev/null
kind load docker-image reflow:kindtest --name "$CLUSTER" >/dev/null

echo "== infra: postgres + temporal =="
kubectl apply -f examples/kind/infra.yaml >/dev/null
kubectl rollout status deployment/reflow-pg --timeout=300s >/dev/null
kubectl rollout status deployment/temporal-frontend --timeout=300s >/dev/null

PGPOD=$(kubectl get pod -l app=reflow-pg -o jsonpath='{.items[0].metadata.name}')
kubectl exec -i "$PGPOD" -- psql -U postgres -d reflow -v ON_ERROR_STOP=1 \
  < examples/postgres-to-postgres/sample.sql >/dev/null
[ "$(kubectl exec "$PGPOD" -- psql -U postgres -d reflow -tAc 'SELECT count(*) FROM customers')" = "250" ] \
  || fail "seed failed"

echo "== secret + helm install =="
DSN='postgres://postgres:postgres@reflow-pg:5432/reflow?sslmode=disable'
kubectl create secret generic reflow-secrets \
  --from-literal=SOURCE_DB_DSN="$DSN" \
  --from-literal=DESTINATION_DB_DSN="$DSN" \
  --from-literal=REFLOW_DATABASE_URL="$DSN" \
  --dry-run=client -o yaml | kubectl apply -f - >/dev/null

helm upgrade --install reflow charts/reflow -f examples/kind/values-smoke.yaml >/dev/null
kubectl rollout status deployment/reflow-reflow-api --timeout=300s >/dev/null
kubectl rollout status deployment/reflow-reflow-worker --timeout=300s >/dev/null
echo "pods ready"

echo "== run a backfill through the in-cluster API =="
kubectl port-forward svc/reflow-reflow-api 18080:8080 >/tmp/reflow-kind-pf.log 2>&1 &
PF_PID=$!
for i in $(seq 1 30); do
  curl -fsS http://localhost:18080/readyz >/dev/null 2>&1 && break
  sleep 1
  [ "$i" = "30" ] && fail "api not reachable via port-forward"
done

make build-only >/dev/null
export REFLOW_API_URL=http://localhost:18080 REFLOW_API_TOKEN=
export REFLOW_PROJECT_ID=default REFLOW_OUTPUT=json
export SOURCE_DB_DSN="$DSN" DESTINATION_DB_DSN="$DSN"

# Idempotent setup: reuse connections/job when re-running against a kept cluster.
add_conn() {
  ./bin/reflow connection list 2>/dev/null | grep -q "\"name\": \"$1\"" && return 0
  ./bin/reflow connection add postgres --name "$1" --secret-ref "$2" >/dev/null
}
add_conn source-db env://SOURCE_DB_DSN
add_conn dest-db env://DESTINATION_DB_DSN
./bin/reflow job status kind-e2e >/dev/null 2>&1 || \
  ./bin/reflow job create kind-e2e \
  --source-connection source-db --destination-connection dest-db \
  --source-table customers --destination-table customers_dest \
  --key-column id --key-type integer --merge-keys id \
  --write-semantics merge_upsert --batch-size 50 \
  --columns id,name,email,updated_at >/dev/null || fail "job create"
./bin/reflow job validate kind-e2e >/dev/null || fail "job validate"
./bin/reflow job run kind-e2e --yes >/dev/null

for i in $(seq 1 30); do
  sleep 2
  s=$(./bin/reflow job status kind-e2e 2>/dev/null | python3 -c 'import json,sys; print(json.load(sys.stdin)["status"])' 2>/dev/null || true)
  [ "$s" = "completed" ] && break
  [ "$s" = "failed" ] && { kubectl logs -l app.kubernetes.io/component=worker --tail=40; fail "run failed"; }
done
[ "$s" = "completed" ] || fail "run did not complete (status=$s)"

./bin/reflow job status kind-e2e | python3 -c '
import json,sys
d=json.load(sys.stdin)
assert d["source_count"]==250 and d["destination_count"]==250, d
assert d["checkpoint_position"]=="250", d
assert d["batches_failed"]==0, d
' || fail "run counters"

kubectl exec "$PGPOD" -- psql -U postgres -d reflow -tAc \
  "SELECT count(*)||','||count(DISTINCT id) FROM customers_dest" | grep -qx "250,250" \
  || fail "destination contents in cluster"

echo "KIND SMOKE PASS"
