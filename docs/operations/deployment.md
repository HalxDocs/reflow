# Deployment

Reflow runs as two Deployments (API + worker) from one image, with
PostgreSQL (control plane + checkpoints) and Temporal external by default.

## Helm install (reference shape)

```bash
helm upgrade --install reflow charts/reflow \
  --set image.repository=ghcr.io/HalxDocs/reflow \
  --set image.tag=v0.1.0 \
  --set config.env=production \
  --set config.temporalHostPort=temporal-frontend.temporal.svc.cluster.local:7233 \
  --set config.autoMigrate=false \
  --set secrets.existingSecret=reflow-secrets \
  --set database.urlSecretRef=reflow-secrets \
  --set config.apiTokenSecretRef=reflow-secrets
```

Production requirements enforced by the binaries:

- `REFLOW_ENV=production` requires `REFLOW_API_TOKEN` and a database DSN
  with TLS (`sslmode=require` or stronger; `disable` is rejected).
- Run migrations **before** rolling out (CI/CD step), not from every pod:
  `config.autoMigrate=false` in production. In development/small installs
  `true` is safe because migration DDL is serialized with an advisory lock.
- Secrets via `secrets.existingSecret` (external-secrets operator or your
  secret manager) containing `SOURCE_DB_DSN`, `DESTINATION_DB_DSN`, and
  `REFLOW_DATABASE_URL`. Connections reference them as `env://NAME`.

## Key values

| Value | Default | Notes |
|---|---|---|
| `image.repository` / `image.tag` / `image.digest` | `reflow` / chart version | Pin by digest in production |
| `api.replicas` / `worker.replicas` | 1 / 1 | Worker is stateless; scale freely |
| `worker.maxConcurrentActivities` | 10 | → `REFLOW_WORKER_MAX_CONCURRENT_ACTIVITIES` |
| `config.temporalHostPort` | `temporal-frontend.temporal.svc.cluster.local:7233` | External Temporal in prod |
| `config.autoMigrate` | `false` | See above |
| `secrets.existingSecret` | `""` | Env secret bundle (DSNs) |
| `database.urlSecretRef` | `""` | Secret holding `REFLOW_DATABASE_URL` |
| `networkPolicy.enabled` | `false` | Default-deny + DNS/PG/Temporal/443 egress |
| `networkPolicy.allowDatabaseCidr` | `""` | Empty = same-namespace PG pods |
| `networkPolicy.allowTemporalNamespace` | `temporal` | Namespace selector for :7233 |
| `autoscaling.enabled` | `false` | CPU HPA for api/worker (needs metrics-server) |
| `podDisruptionBudget.enabled` | `true` | `minAvailable: 1` |

## Verified paths

- **Kind smoke (CI-enforced):** `scripts/smoke-kind.sh` creates a cluster,
  loads the local image, installs the chart against in-cluster PostgreSQL +
  Temporal (`examples/kind/`), and completes a real backfill. Run it with
  `make smoke-kind`. This verifies installability, probes, security
  contexts, secret wiring, and worker execution — not cloud-specific
  concerns (load balancers, storage classes, external secrets backends).
- **Docker Compose:** `scripts/e2e-compose.sh` boots the identical image
  for all services; host ports are overridable (`PG_PORT`, `API_PORT`, …).

## GitOps

Argo CD application + Kargo stages live in `deployments/` as scaffolds.
Kargo promotes **software releases** (image digests) dev → staging →
production with smoke gates; it never promotes customer backfills. Cluster-
applying the GitOps stack itself remains future verification work.

## Upgrades

1. Apply migrations (backward-compatible DDL only; expand/contract).
2. Roll the image digest; Temporal workers are stateless — in-flight
   activities complete or retry safely by batch ID.
3. Workflow code changes must respect Temporal versioning rules
   (see batch-protocol docs) before old workers drain.
