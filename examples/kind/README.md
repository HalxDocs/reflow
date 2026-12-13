# Kind smoke test assets

Used by `scripts/smoke-kind.sh` (`make smoke-kind`, CI job `kind-smoke`):

- `infra.yaml` — throwaway PostgreSQL 16 + Temporal dev server Deployments
  and Services (smoke-only; never for production data).
- `values-smoke.yaml` — Helm values pointing the chart at that infra and the
  locally loaded `reflow:kindtest` image (`pullPolicy: IfNotPresent`).

The script creates/reuses a Kind cluster, loads the image, seeds the sample
dataset, creates the `reflow-secrets` Secret, installs the chart, runs a
250-row backfill through the public API, and asserts completion plus
destination contents. Set `KEEP_CLUSTER=1` to keep the cluster afterwards.
