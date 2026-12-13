# Build log — how Reflow was built, what's verified, what's not

This documents the process honestly. **Reflow is not production-ready.** No
code has been called "production ready" without evidence; the only guarantees
below are those actually run in this environment. Source: *Reflow Project
Architecture and Integration Plan* v1.0; my structured plan:
[BUILD_PLAN.md](../BUILD_PLAN.md). *(Note: this environment's model cannot
ingest PDFs directly; the source PDF was extracted with `pdftotext` and read
in full.)*

## Approach ("structure myself, plan, then build")

1. **Read + map** the architecture/integration plan; extract scope, invariants,
   data model, batch protocol, connector contracts, workflow shape, API/CLI,
   security, testing, milestones, ADRs, risks.
2. **Cross-check environment** (Go 1.26.8, Docker, git; local PostgreSQL 16
   container; local Temporal dev server; no Snowflake; no kubectl pre-installed
   but Helm verified via container; module proxy; `gh` auth).
3. **Produce a structured build plan** (`BUILD_PLAN.md`); flag source conflicts
   (e.g. `job pause` vs `run pause`, `job status` vs `run status`; "source
   says ... my normalization"); flag what must remain honest (no padding, no
   false exactly-once, no production-ready claims).
4. **Build in thin vertical slices**, milestones ordered; tests per package;
   verify; commit atomically; document; package; push.

## Milestone mapping (from plan §13)

| # | Milestone | Status |
|---|---|---|
| 0 | Product contract | done (docs; ADRs; batch protocol; consistency model; write semantics; CLI verbs normalized + conflicts flagged) |
| 1 | Go foundation | done (modules; `cmd/{reflow,reflow-api,reflow-worker}`; embedded PostgreSQL migrations; repos; structured logs; validation; Makefile; CI) |
| 2 | First connector path | **PostgreSQL source + destination verified live** (250 rows, 5 + 50 batch runs, worker kill/restart); memory test connector |
| 3 | Correctness layer | done + tested (deterministic batch IDs; keyset; checkpoint monotonic + version; idempotent replay; verification; reconciliation; `needs-reconciliation`; dry-run `validate` + `plan`; retry classes; scrubbed errors) |
| 4 | Temporal | done + tested (workflow; activities; signals; retries; heartbeats; recovery; kill + restart harness + test-suite; versioning documented) |
| 5 | Operations | done (API + CLI; status; batches; events; checkpoint; audit; metrics + logs; `--output json`; runbooks; diagnosis) |
| 6 | Packaging | Dockerfile; Docker Compose (**full-stack tested**); Helm chart renders/lints and is **installed + exercised on Kind** (`kind-smoke` CI job); NetworkPolicy/HPA templates render |
| 7 | GitOps | Argo CD + Kargo **scaffolds + boundary docs**; not cluster-pipeline-verified (image publication itself is CI-gated on tags) |
| 8 | Ecosystem | Dagster + DynamoDB **documented as optional + interfaces**; not implemented |

## What is actually verified (commands run + passed)

```
go build ./...                                  # builds
go vet ./...                                    # vet clean
gofmt -l .                                      # clean
go test ./... -count=1 -race                    # all tests, race detector, PASS
go test ./... -count=1 -coverprofile=...        # 49.1% statement coverage
```

Environment-gated tests run against live services in this session:

```
TEST_POSTGRES_DSN=postgres://postgres:postgres@localhost:5433/reflow_e2e?sslmode=disable \
  go test ./... -race                           # PostgreSQL 16 live tests PASS
```

**PostgreSQL 16 (live):**
- embedded migrations `001..010` apply + re-apply; **concurrent migrations**
  (4 parallel `Migrate`) race-safe via advisory lock; tables + indexes;
- `projects` / `connections` / `jobs` / `runs` / `partitions` / `batches` /
  `checkpoints` / `audit_events` / `run_events` repository round-trips;
- job `version` optimistic checks; scrubbed `audit_events` + `run_events`;
  `batches` insert + update + retry + scrubbed error; `UpdateRunStatus`;
- `checkpoint.Load`; `checkpoint.Advance` monotonic + version; numeric integer
  keyset ordering; `ErrCheckpointBackwards`; `ErrVersionConflict`;
  concurrent `Advance` (one winner); checkpoint key types;
- source keyset integer + text; ordering + completeness; `start` / `end`;
  injection rejection (table / key column / column / key value); key type
  validation; plan key existence + type + readability; empty + partial pages.

**PostgreSQL destination (live, new):**
- `validateWriteSpec` rejects unsafe identifiers, missing merge keys,
  `replace_partition` without a partition column, and unknown semantics;
- `Validate` checks connectivity, target readability, and requested columns;
- `Prepare` creates `_reflow_batch_log` idempotently;
- `WriteBatch` in one transaction: `CREATE TEMP TABLE ... (LIKE target)`,
  `COPY` into staging, `INSERT ... ON CONFLICT` upsert, `INSERT` append, or
  `DELETE` + `INSERT` for `replace_partition`, then the batch marker; commit
  is atomic;
- replay of the same `batch_id` is detected and returns
  `Duplicate=true` without writing again (both `merge_upsert` and `append`);
- `merge_upsert` updates an existing business key instead of duplicating it;
- `Reconcile` reports `not_committed` for unknown batches and
  `committed` + destination count for committed batches;
- empty batches are no-ops; a failed batch leaves no marker.

**Temporal (test-suite, in-process):** happy path; batch counting; checkpoint;
validation failure; pause + resume; cancel; retry policy; permanent vs
retryable; **recovery release-gate**.

**Release gate (tested, in-memory destination mode `merge_upsert` + `append`):**
`TestCriticalUncertaintyNoDuplicateLogicalData`,
`TestCriticalUncertaintyAppendMode`.
- committed-but-response-lost; checkpoint not advanced; kill + restart from
  durable checkpoint; **no duplicate logical data**; checkpoint monotonic;
  checkpoint version == committed batches; checkpoint last key == source max;
  truthful final status; `Reconcile`; `needs-reconciliation` on not-committed
  / unknown; checkpoint advances **only after confirmed destination outcome**.

**Final reconciliation is fail-closed (tested):** `completed` requires the
destination to positively confirm every committed batch and matching counts.
`TestFinalReconciliationUnknownOutcomeIsNotCompleted`,
`TestFinalReconciliationListFailureIsNotCompleted`,
`TestFinalReconciliationCountMismatchIsNotCompleted`, and
`TestFinalReconciliationVerifiedCompletes` cover unknown outcome, inability to
enumerate batches, count disagreement, and the verified happy path. Failure
paths set `status=needs-reconciliation`, `error_code=reconciliation_unverified`,
and a reason; Reflow never falls back to `completed` when destination truth is
unavailable.

**Correctness unit tests:** batch ID determinism + sensitivity; config +
identifier + secret-ref validation; plaintext-secret rejection; embedded URI
password rejection; write-semantics rules; key type; `CompareKeys` numeric vs
text; retry classification (conservative `uncertain`); secret scrub + truncate;
env + file + rooted secrets; destination SQL builders and transaction paths.

**CLI + API (live, this environment):** real `reflow-api` + `reflow-worker` +
`reflow` CLI; `POST /v1/connections`, `POST /v1/jobs`, `POST :validate`,
`POST :plan`, `POST /runs`, `GET run`, `GET batches`, `GET events`, `POST
:pause/:resume/:cancel`, audit; CLI `connection add`, `job create`, `job
validate`, `job plan`, `job run -y`, `job status`, `job batches`, `job
events`, `run *`.

**Live end-to-end (real Temporal local server + real PostgreSQL 16 source and
destination):**
- `customers` (250 rows) → `customers_dest`, `batch_size=50`, `merge_upsert`:
  5 batches, all `committed`, `source_count=250`, `destination_count=250`,
  `checkpoint_position=250`, run status **`completed`**. Destination holds
  exactly 250 rows and 250 distinct IDs; `_reflow_batch_log` holds 5 committed
  markers summing 250.
- **Recovery run:** same source → `customers_dest_recovery`, `batch_size=5`,
  50 batches, `rate_limit=40/s`. The worker process was killed about two
  seconds after the run started, then restarted. The run resumed from the
  durable checkpoint and finished `completed`, `checkpoint_position=250`,
  `batches_completed=50`, `batches_failed=0`; the destination holds exactly
  250 rows and 250 distinct IDs. No duplicate logical rows.
- The earlier memory-destination run remains the honest negative control:
  because that connector is constructed per activity and not durable, final
  reconciliation cannot see the rows, so the run ends `needs-reconciliation`
  with `error_code=reconciliation_unverified`. Reflow refuses to claim
  `completed` without destination evidence.

**Fault-injection:** `memory.FailAfterCommitOnce`, `FailBeforeCommitOnce`;
committed-but-lost-response; before-commit; replay; concurrent checkpoint;
concurrent migration.

**Packaging:** `helm lint` + `helm template` render (via `alpine/helm`
container); **`docker build -f deployments/docker/Dockerfile` PASS**
(multi-stage; non-root; CA certs; tri-`reflow` / `reflow-api` /
`reflow-worker`; immutable digests preferred in prod); `docker compose`
written; K8s scaffolds. **Not** `docker compose up` full-stack test; **not**
cluster `kubectl apply`; **not** Kargo/Argo CD controller run; **not** image
pushed to registry. (CI contains build + scan + release steps.)

**Docs:** README answers required questions; honest guarantee vs non-guarantee
list; connector + contributing; runbooks; testing; ADRs; architecture; API
(OpenAPI renders as YAML); example.

## What's intentionally NOT done / NOT verified

- **No second production destination kind.** PostgreSQL is the only real
  destination in v1; DuckDB / ClickHouse / Snowflake are not shipped. A new
  destination must implement the connector contract + live tests before it is
  claimed.
- **`replace_partition` is implemented and tested for PostgreSQL only.** The
  memory test connector rejects it. No `DynamoDB`, no `Dagster`, no web UI, no
  multi-tenancy RBAC/SSO, no hosted control plane, no webhook/notification,
  no CDC.
- **Concurrency:** v1 processes partitions sequentially; per-job /
  per-connector / per-destination caps + backpressure scaffolded + documented;
  no multi-worker lease takeover tested live; `partitions.lease_*` reserved;
  source concurrent mutation depends on `consistency_model`, not prevented.
- **Consistency:** `high_water_mark` is **enforced** — `Plan` captures the
  max key and every batch read is bounded by it (proven by live test:
  rows inserted after planning are excluded). `immutable_range` remains an
  operator-attested assumption. `snapshot` is rejected explicitly in v1
  (no single-transaction-across-the-run source). CDC is not implemented.
- **PostgreSQL connection pooling** per batch opened + closed; not
  throughput-tuned. Destination pins one session per batch because the temp
  table, `COPY`, transaction, and marker are session-scoped.
- **`append` replay** relies on the `_reflow_batch_log` `batch_id`, not
  destination dedup of duplicate business keys.
- **Observability:** structured logs + scrub + metric counters + `/metrics`
  + event/audit; **no OpenTelemetry exporter**; no trace backend; no
  dashboards; no alert wiring (runbooks document).
- **Scaling:** HPA + NetworkPolicy Helm templates exist and render, but
  autoscaling *behavior* under load is not verified; no KEDA; no
  multi-region; no tenant isolation. Partitions are processed sequentially.
- **Workflow versioning** documented; no patch test run with active workflows;
  no migration guide test.
- **K8s/Argo CD/Kargo:** the Helm chart is installed and exercised on a real
  Kind cluster (`scripts/smoke-kind.sh`, CI job `kind-smoke`: pods roll out,
  a backfill completes in-cluster). Cloud/Argo CD/Kargo promotion itself is
  still scaffold-only; **production secrets** wiring (external-secrets
  operator) is documented, not exercised against a real secret backend.
- **Security:** no pen test; no external audit; `RejectPlaintextSecrets`
  heuristics + `ValidateSecretRef` schemes; no envelope encryption key
  management; no key rotation test.
- **CI** executes on GitHub runners (test+race+govulncheck, lint built from
  source, image build, Helm lint/render, scripted e2e, Kind smoke) and is a
  required gate for tagged image publication. Image *publishing* to a
  registry happens only on `v*` tags via the release job.
- **Full production readiness** intentionally **not** claimed. Required
  release gate + cluster + security + scale + recovery against representative
  infrastructure first.

## Senior-dev practices applied

- Narrow `Source` / `Destination` / `CheckpointStore` interfaces; vendor SDKs
  isolated; dependency injection; `context.Context` + deadlines + cancellation;
  constructor injection; no global singletons; modular monolith; clear package
  boundaries; no premature services.
- Strict identifier validation + quoting; parameterized queries; no raw SQL
  injection; no unrestricted SQL proxy; keyset not `OFFSET`; stable ordering.
- Bounded batches + in-flight + memory; backpressure; rate limits; bounded
  retries + backoff + jitter; retryable vs permanent vs uncertain; max
  attempts; `needs-reconciliation`.
- Checkpoint monotonic + versioned; conditional writes; `SELECT FOR UPDATE`;
  CAS; no backwards; no clear; checkpoint after confirmed destination;
  immutable run `config_snapshot`; `secret_ref`; no plaintext; scrubbed logs /
  events / errors / audit; correlation IDs; truncation.
- Destination atomicity: temporary staging + binary `COPY` + `ON CONFLICT`
  + batch marker in one transaction; replay detection before write; bounded
  connection acquisition; SQLSTATE-based retry classification.
- Append-only `audit_events` + `run_events`; migrations embedded + ordered +
  applied-once + advisory lock + transactional; backward-compatible DDL;
  retention documented.
- Temporal deterministic workflows; side effects in activities; heartbeats;
  timeouts; signals; pause/cancel at safe boundaries; in-flight defined;
  versioning; stable workflow IDs; duplicate-start rejection; `needs-
  reconciliation`.
- API: request IDs; body limits; timeouts; rate limiting; recover; scrubbed
  errors; `Content-Type`; `DisallowUnknownFields`; bearer + constant-time
  compare; project checks; `WWW-Authenticate`; CLI `--output json`; `--yes`;
  confirmations; `--timeout`; exit codes; no secret printing.
- Kubernetes: separate images + service accounts + least privilege + probes +
  PDB + resource limits + graceful + rolling + secrets; Argo CD + Kargo
  boundaries.
- Tests incl. fault injection; contract; concurrency; security; honest
  verification reporting. Comments explain *why*; package + exported docs.

## Hardening pass after the first verified build (2026-12-13)

Four follow-ups were executed and verified, in order:

1. **CI made real.** The first GitHub runs exposed three independent
   failures, each fixed properly rather than suppressed:
   - the workflow file did not parse (unquoted `${{ }}` inside a YAML flow
     mapping) — zero jobs ran;
   - the repository was in **SHA-256 object format**, which GitHub Actions
     tooling cannot fetch (`couldn't find remote ref <sha>`,
     `mismatched algorithms: client sha1; server sha256`). The repo was
     recreated as SHA-1 via `git fast-export`/`fast-import` (old remote
     preserved as `HalxDocs/reflow-sha256`; trees and subjects verified
     byte-identical before the swap);
   - `govulncheck` flagged reachable stdlib + `golang.org/x/net`
     advisories — fixed by moving to **Go 1.27.5** and `x/net v0.64.0`
     (verified clean locally and in CI), and `golangci-lint` was migrated
     to the v2 config (35 findings fixed, not suppressed: context passing,
     `%w` wrapping, naming, gosec items). CI now runs green: test, lint,
     build, helm, e2e, and (added in this pass) kind-smoke jobs.
2. **Full-stack Compose test** (`scripts/e2e-compose.sh`, `make
   e2e-compose`). Running every service as containers found a real bug the
   host-process tests could not: the Dockerfile's `ENTRYPOINT` made Compose
   `command:` overrides append as arguments, so **worker containers silently
   ran the API**. Fixed by using `CMD` as the default. Host ports are now
   overridable (`PG_PORT`/`TEMPORAL_PORT`/`API_PORT`) so the stack coexists
   with a host PostgreSQL. Result: `COMPOSE E2E PASS`.
3. **Kind + Helm smoke** (`scripts/smoke-kind.sh`, `make smoke-kind`).
   Found and fixed another real bug: kubelet rejects `runAsNonRoot` pods
   whose image user is a *name* it cannot resolve to a UID — the image now
   uses numeric UID/GID 10001. After the fix the chart installs, both
   Deployments roll out, and a 250-row backfill completes in-cluster
   (`completed`, checkpoint 250, destination verified by `psql` in-pod).
   The chart also gained the previously-dangling pieces its values already
   promised: `worker.maxConcurrentActivities` is now wired to
   `REFLOW_WORKER_MAX_CONCURRENT_ACTIVITIES`, and NetworkPolicy + HPA
   templates were added (render-verified; autoscaling behavior under load
   remains unverified).
4. **High-water-mark consistency enforcement.** `Plan` captures the max
   key; the bound threads Plan → Partition → every `BatchInput` →
   `ReadSpec.HighWaterKey` (inclusive, distinct from the exclusive
   `EndKey`). Live PostgreSQL test proves rows inserted after planning are
   excluded; a Temporal workflow test proves the threading end-to-end.
   `snapshot` is now rejected explicitly (validate activity + both source
   `Plan`s) instead of being silently ignored, and `ErrUnsupported` is
   classified permanent (retrying cannot help). A first implementation bug
   — `max(key::text)` comparing lexicographically ("9" > "50") — was caught
   by the new test and fixed to `max(key)::text`.

Also added: `scripts/bench-local.sh` with recorded local results
([benchmarks](development/benchmarks.md): batch 50 → ~394 rows/s,
500 → ~3,774, 5000 → ~9,346 on the dev machine).

## Production-readiness pass: monitoring + backup (2026-12-13)

Two operational gaps closed with live verification:

- **Monitoring.** The batch/record counters always lived in the worker
  process's registry, but only the API exposed `/metrics` — in other words
  the *progress* metrics were invisible to scrapers. The worker now serves
  `REFLOW_METRICS_ADDR` (default `:9090`), terminal run outcomes are
  counted (`reflow_runs_completed_total` / `failed`, with
  `needs-reconciliation` counted as failed), and a full stack ships:
  Prometheus scrape config + five alert rules (validated by `promtool`),
  Grafana dashboard/provisioning, a Compose overlay, and Helm
  `ServiceMonitor`/`PrometheusRule` templates plus a worker Service.
  `make verify-monitoring` boots everything, runs a backfill, and asserts
  `reflow_records_written_total = 250` in Prometheus with rules loaded —
  passing.
- **Backup/restore.** `scripts/backup.sh` dumps the control plane (and
  optionally the destination, whose `_reflow_batch_log` is the commit
  record) to checksummed plain-SQL gzip archives — plain format chosen
  because custom-format dumps from newer `pg_dump` embed
  `SET transaction_timeout`, which older servers reject on restore (the
  first drill attempt hit exactly this; data landed but the exit code was
  dirty). `scripts/restore.sh` is guarded (confirm-by-name, system-DB
  denylist) and prints verification counts. Drill result: restored
  database row counts match the source exactly (runs 18, batches 59,
  checkpoints 16) and an API booted against the restored DB reads the
  prior run `completed` at checkpoint 250.

Also landed in this pass: Dependabot (six PRs merged after green CI; the
`setup-go` v7 major bump is red in CI and left open), a concurrent
first-advance checkpoint race fix (found by a flaky CI test, fixed in the
store), and the `v0.1.0` tag moved to the final release commit — the
release job then published `ghcr.io/halxdocs/reflow:v0.1.0` and created
the GitHub Release after three real fixes (tag trigger, lowercase GHCR
path, `contents: write`).

## Commit history

The repository history was normalized into small, per-file commits so each
commit is reviewable. **No commit is empty**: every commit in the current
history changes at least one real file, and the final tree is unchanged by
the regrouping. The earlier labeled `(no changes)` padding commits were
removed with `git filter-branch`; see [history.md](history.md).

The scripted equivalent of the live runs above,
`scripts/e2e-postgres.sh` (`make e2e-postgres`), was executed in this
environment on 2026-12-13 and passed both the happy path and the
worker-kill/restart recovery check. The same script runs as a CI job gating
tagged releases.
