# Reflow Helm chart

Deploys the Reflow API (control plane) and worker (Temporal activities) from
one image. PostgreSQL and Temporal are external by default; see the
[deployment guide](../../docs/operations/deployment.md) for the full
production shape and [`examples/kind/`](../../examples/kind/README.md) for a
tested local install.

## Installing

```bash
helm upgrade --install reflow charts/reflow \
  --set image.repository=ghcr.io/HalxDocs/reflow \
  --set image.tag=v0.1.0 \
  --set config.env=production \
  --set secrets.existingSecret=reflow-secrets \
  --set database.urlSecretRef=reflow-secrets
```

The bundle secret must contain `SOURCE_DB_DSN`, `DESTINATION_DB_DSN`, and
`REFLOW_DATABASE_URL` (referenced by connections as `env://NAME`). In
production, run migrations before rollout (`config.autoMigrate=false`) and
require `REFLOW_API_TOKEN` via `config.apiTokenSecretRef`.

## Key values

| Parameter | Description | Default |
|---|---|---|
| `image.repository` / `image.tag` / `image.digest` | Image coordinates; digest wins when set | `reflow` / chart version |
| `image.pullPolicy` | | `IfNotPresent` |
| `api.replicas`, `worker.replicas` | Initial replica counts | `1`, `1` |
| `api.extraEnv`, `worker.extraEnv` | Extra plain env vars (`name: value`) | `{}` |
| `api.service.type` / `port` | API Service | `ClusterIP` / `8080` |
| `worker.maxConcurrentActivities` | → `REFLOW_WORKER_MAX_CONCURRENT_ACTIVITIES` | `10` |
| `config.env` | `production` enforces token + TLS DSN | `production` |
| `config.temporalHostPort` | Temporal frontend `host:port` | `temporal-frontend.temporal.svc.cluster.local:7233` |
| `config.temporalNamespace` / `temporalTaskQueue` | | `default` / `reflow` |
| `config.autoMigrate` | Apply embedded DB migrations at startup | `false` |
| `config.apiTokenSecretRef` | Secret+key for `REFLOW_API_TOKEN` | `""` |
| `secrets.existingSecret` | Secret with connection DSNs (envFrom) | `""` |
| `secrets.create` / `secrets.data` | Dev-only inline secret (avoid in prod) | `false` / `{}` |
| `database.urlSecretRef` / `urlSecretKey` | Secret holding `REFLOW_DATABASE_URL` | `""` / `REFLOW_DATABASE_URL` |
| `networkPolicy.enabled` | Default-deny policies for api/worker | `false` |
| `networkPolicy.allowTemporalNamespace` | Namespace allowed to :7233 | `temporal` |
| `networkPolicy.allowDatabaseCidr` | PG egress CIDR (empty = same-namespace pods) | `""` |
| `autoscaling.enabled` | CPU HPAs for api + worker | `false` |
| `autoscaling.api` / `autoscaling.worker` | `minReplicas`, `maxReplicas`, `targetCPUUtilizationPercentage` | `1/5/80`, `1/10/80` |
| `podDisruptionBudget.enabled` / `minAvailable` | | `true` / `1` |
| `serviceAccount.create` / `apiName` / `workerName` | | `true` / `reflow-api` / `reflow-worker` |

## Notes

- Both containers run non-root with read-only root filesystems and dropped
  capabilities; the image user is numeric UID 10001 so `runAsNonRoot`
  verifies.
- Workers are stateless: safe to scale and roll. In-flight activities either
  finish or retry by deterministic batch ID.
- Verified by `scripts/smoke-kind.sh` (local Kind) and the CI `kind-smoke`
  job on every push.
