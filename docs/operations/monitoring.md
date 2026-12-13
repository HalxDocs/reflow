# Monitoring

Reflow exposes Prometheus metrics from **both** processes — this matters,
because the counters that prove progress live in the worker:

| Process | Endpoint | Key metrics |
|---|---|---|
| `reflow-api` | `GET /metrics` on the API port (8080) | `reflow_runs_started_total` |
| `reflow-worker` | `GET /metrics` on `REFLOW_METRICS_ADDR` (default `:9090`) | `reflow_records_read_total`, `reflow_records_written_total`, `reflow_batches_completed_total`, `reflow_batches_failed_total`, `reflow_retries_total`, `reflow_runs_completed_total`, `reflow_runs_failed_total` |

`reflow_runs_completed_total` counts `completed` terminal transitions;
`reflow_runs_failed_total` counts `failed` **and** `needs-reconciliation`
(both are non-success outcomes an operator must inspect).

## Docker Compose stack (local)

```bash
docker compose -f docker-compose.yml -f docker-compose.monitoring.yml up -d
# Prometheus: http://localhost:9090   Grafana: http://localhost:3000 (admin/admin)
```

- Scrape config: `deployments/monitoring/prometheus.yml` (jobs `reflow-api`,
  `reflow-worker`, `prometheus`).
- Alert rules: `deployments/monitoring/alerts.yaml` (validated in CI and by
  `scripts/verify-monitoring.sh` with `promtool`).
- Grafana: provisioned datasource + dashboard
  (`deployments/monitoring/grafana-*.yaml`, `grafana-dashboard.json`).
- Verify the whole loop (boot, backfill, metrics present, rules loaded):

```bash
make verify-monitoring
```

## Kubernetes (Helm)

```bash
helm upgrade --install reflow charts/reflow \
  --set monitoring.enabled=true ...
```

renders two `ServiceMonitor`s (api `:8080/metrics`, worker Service `:9090`)
and a `PrometheusRule` with the same five alerts as the Compose rules file.
Keep the two rule copies in sync when editing either.

## Alerts

| Alert | Condition | Severity | First response |
|---|---|---|---|
| `ReflowTargetDown` | a scrape target is down >1m | critical | check pod/process + `/metrics` reachability |
| `ReflowBatchesFailing` | batch failure rate > 0 for 2m | warning | `reflow job batches <job>`; read scrubbed batch errors |
| `ReflowRetryStorm` | retry rate > 1/s for 5m | warning | check source/destination health in run events |
| `ReflowRunFailures` | a run failed or needs reconciliation in 10m | critical | `reflow job status <job>`; compare destination `_reflow_batch_log` |
| `ReflowRunStalled` | run started, zero records written for 5m | warning | worker liveness, Temporal queue, destination |

A `needs-reconciliation` outcome is not data loss: it means Reflow refused
to claim success without destination proof. The alert exists so a human
checks it promptly — see [troubleshooting](troubleshooting.md).

## Worker endpoint notes

- `REFLOW_METRICS_ADDR` empty disables the worker endpoint (not recommended
  in production — you lose all progress metrics).
- The worker endpoint also serves `GET /healthz` for liveness probing.
- Neither endpoint requires auth; keep them on scrape-only network paths
  (NetworkPolicy `monitoring.enabled` in the chart restricts egress, and
  the worker Service is ClusterIP-only).
