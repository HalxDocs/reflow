# Changelog

All notable changes to Reflow are recorded here. The project is pre-1.0, so
minor versions may include breaking changes.

## [Unreleased]

### Added
- Prometheus monitoring stack: worker `/metrics` endpoint
  (`REFLOW_METRICS_ADDR`), Compose overlay with Prometheus + Grafana,
  five alert rules, Helm ServiceMonitor/PrometheusRule templates, and
  `make verify-monitoring` live verification.
- Control-plane backup/restore scripts (`scripts/backup.sh`,
  `scripts/restore.sh`) with a verified restore drill; monitoring and
  backup-restore operations guides.
- Helm: worker Service for metrics scraping; `extraEnv` for api/worker.
- CI: Kind smoke job gating releases, Dependabot, docs link checker,
  GitHub Release creation on tags.

## [0.1.0] - 2026-12-13

First public release. See [release notes](docs/releases/v0.1.0.md) for
highlights and known limitations.

### Added
- Enforced `high_water_mark` consistency: `Plan` captures the max key and
  every batch read is bounded by it, so rows inserted after planning are
  excluded from the run. `snapshot` consistency is rejected explicitly.
- Full-stack verification scripts: `scripts/e2e-compose.sh` (all services
  as containers) and `scripts/smoke-kind.sh` (Helm chart on a real Kind
  cluster), both wired into CI; `scripts/bench-local.sh` throughput
  benchmark with recorded results.
- Helm: NetworkPolicy and HPA templates; `worker.maxConcurrentActivities`
  wired to `REFLOW_WORKER_MAX_CONCURRENT_ACTIVITIES`.
- GitHub issue/PR templates.
- GitHub-ready README with badges, architecture diagram, and real terminal
  screenshots of the backfill, race-test, and worker-recovery runs
  (`docs/assets/`).
- Scripted end-to-end check (`scripts/e2e-postgres.sh`, `make e2e-postgres`):
  live PostgreSQL→PostgreSQL smoke test including a worker kill/restart
  recovery run; also wired as a CI job gating tagged releases.
- Documentation index, local-development guide, PostgreSQL destination and
  error-model docs; expanded unit coverage for config, auth, runs, checkpoint,
  API client, and connector helpers.
- Transactional PostgreSQL destination: temporary staging table, binary `COPY`,
  `INSERT ... ON CONFLICT` upsert, `append`, and `replace_partition`, with the
  target write and `_reflow_batch_log` marker in one transaction.
- Replay detection and `Reconcile` for the PostgreSQL destination.
- Reusable source and destination contract-test suites
  (`internal/connectors/contracttest`).
- `--partition-column` CLI flag and `replace_partition` validation.
- Data model, checkpoint protocol, configuration, troubleshooting, threat
  model, connector-authoring, coding-standards, and release-checklist docs.
- Tests for config, auth, runs lifecycle, and checkpoint memory store.

### Changed
- The first supported path is PostgreSQL source → PostgreSQL destination
  (ADR-005 revised). Snowflake was removed rather than shipped unverified.
- README, build log, OpenAPI, Helm values, Compose, and examples updated for
  the PostgreSQL destination.

### Fixed
- Docker image: default binary now via `CMD` instead of `ENTRYPOINT`, so
  Compose/K8s `command:` overrides run the intended binary (worker
  containers previously started the API); numeric UID 10001 so chart
  `runAsNonRoot` verifies in Kubernetes.
- Compose host ports are overridable (`PG_PORT`, `TEMPORAL_PORT`,
  `TEMPORAL_UI_PORT`, `API_PORT`).
- Memory source now honors start/end key bounds (it silently ignored them).
- `ErrUnsupported` is classified permanent: retrying cannot fix it.
- CI: workflow YAML parse error fixed (quoted `${{ }}` expressions);
  repository recreated in SHA-1 object format (GitHub Actions cannot fetch
  SHA-256 repos); `govulncheck` findings fixed via Go 1.27.5 and
  `golang.org/x/net` v0.64.0; golangci-lint migrated to v2 (35 findings
  fixed). CI runs green, including the Kind smoke job.
- Final reconciliation is fail-closed: `completed` requires destination proof;
  otherwise the run is `needs-reconciliation`.
- PostgreSQL destination pins one session per batch so temp tables, `COPY`,
  transactions, and the batch marker share a session.
- The memory connector rejects `replace_partition` instead of silently
  appending.

### Removed
- The Snowflake connector, SQL builders, example, and `gosnowflake` dependency.

## [0.1.0] - 2026-12-11

- Initial modular monolith: connector contracts, batch engine, jobs/runs
  domain, PostgreSQL storage + migrations, Temporal workflow/activities, API,
  CLI, secrets, observability, Docker/Compose, Helm, Argo CD/Kargo scaffolds,
  CI, and docs.
