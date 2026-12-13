# Release checklist

A release is a software artifact. A data operation is not a release. Do not
promote a backfill with a container image.

## Every change

- [ ] `gofmt -l .` is clean.
- [ ] `go vet ./...` is clean.
- [ ] `go test ./... -count=1 -race` passes.
- [ ] `TEST_POSTGRES_DSN=... go test ./... -count=1` passes (live source +
      destination integration tests).
- [ ] New behavior has a test; bug fixes have a regression test.
- [ ] No secrets, DSNs, or tokens in the diff.
- [ ] Docs updated where behavior, configuration, or guarantees changed.
- [ ] "Verified" claims name the command or test that produced them.

## Before tagging

- [ ] `go build ./...` and `make build` produce `reflow`, `reflow-api`,
      `reflow-worker`.
- [ ] `docker build -f deployments/docker/Dockerfile .` succeeds.
- [ ] `helm lint charts/reflow` and `helm template` succeed.
- [ ] Image runs as non-root and has CA certificates.
- [ ] Compose file starts PostgreSQL + Temporal + API + worker locally.
- [ ] A local end-to-end run reaches a truthful terminal status with the
      PostgreSQL destination (`make e2e-postgres`).
- [ ] Full-stack containers pass (`make e2e-compose`).
- [ ] Kind cluster smoke passes (`make smoke-kind`; also the CI `kind-smoke`
      job, which gates tagged releases).
- [ ] Recovery scenario: kill the worker mid-run, restart, verify checkpoint
      resume and no duplicate rows.
- [ ] OpenAPI renders and matches the handlers.
- [ ] ADRs and runbooks reflect the shipped behavior.

## Production gate (not satisfied by this repo alone)

- [ ] Managed PostgreSQL with TLS and backups; migration rollback plan.
- [ ] Temporal production cluster (not `start-dev`).
- [ ] External secret manager wired; no secrets in ConfigMaps or images.
- [ ] Least-privilege database roles for source and destination.
- [ ] Destination table has the unique constraint required by `merge_upsert`.
- [ ] `_reflow_batch_log` pre-created or `CREATE` granted.
- [x] Alerts for repeated failures, retry storms, stalled runs, and
      `needs-reconciliation` runs — rules ship in
      `deployments/monitoring/alerts.yaml` + Helm `PrometheusRule`
      (`monitoring.enabled=true`), validated by `make verify-monitoring`.
      Route them to your pager (Alertmanager) per environment.
- [ ] Load test at the expected batch size and record rate.
      (Local baseline: `scripts/bench-local.sh`, see benchmarks doc.)
- [ ] On-call runbook reviewed with the team that will operate it.
- [x] Dependency scan (`govulncheck` in CI, clean) and image scan hook
      (Trivy step in the build job when available).
- [x] Disaster recovery drill: `scripts/backup.sh` + `scripts/restore.sh`
      verified — restored control DB boots and prior runs read back at
      their checkpoints. Re-run quarterly; Temporal-side restore follows
      Temporal's own operator docs (see backup-restore runbook).

## Promotion

1. Build once; promote the immutable digest.
2. Argo CD reconciles the environment.
3. Kargo promotes dev → staging → production with smoke + recovery checks and
   a human gate.
4. Record the digest, the migration set, and the verification evidence.
