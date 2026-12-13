---
name: Bug report
about: Something behaves incorrectly (wrong status, duplicate rows, stuck run)
title: "bug: "
labels: bug
---

## What happened

<!-- A clear description. Include the run/job IDs and the observed status. -->

## Expected behavior

## Reproduction

```bash
# Exact commands you ran (redact DSNs/passwords — secret_refs only)
reflow job ...
```

## Environment

- Reflow version / commit:
- Go version (`go version`):
- PostgreSQL version:
- Temporal version:
- Deployment: local binaries / Docker Compose / Kubernetes (Helm)

## Evidence (redacted)

```bash
reflow job status <job> --output json
reflow job batches <job> --output json
reflow job events <job> --output json
```

<!-- Paste scrubbed output only. Never paste DSNs, tokens, or customer data. -->

## Logs

<!-- Worker/API log lines around the failure, secrets already scrubbed. -->
