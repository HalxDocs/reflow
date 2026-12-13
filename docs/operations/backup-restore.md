# Backup and restore

Reflow's recoverable state lives in two places:

1. **Control PostgreSQL** (the big one): projects, connections, jobs, runs,
   partitions, batches, checkpoints, audit + run events. Lose this and you
   lose the ability to resume or even enumerate runs.
2. **Destination PostgreSQL**: your data plus `_reflow_batch_log`, the
   authoritative record of which batches committed. Back it up with your
   normal PostgreSQL tooling; `scripts/backup.sh` can include it when it is
   a separate database.

Temporal history is the third leg: workflow state lives in Temporal's own
database. Back up Temporal per its operator docs. With control DB restored
but Temporal lost, in-flight workflows cannot resume — start fresh runs for
unfinished ranges (idempotent batch IDs make this safe).

## Backup

```bash
export DATABASE_URL='postgres://reflow-backup:***@control-db:5432/reflow?sslmode=require'
# Optional: also dump the destination database (batch log + data)
export DESTINATION_DB_URL='postgres://reflow-backup:***@dest-db:5432/app_data?sslmode=require'

bash scripts/backup.sh
# -> backups/reflow-control-<ts>.sql.gz (+ .sha256)
# -> backups/reflow-destination-<ts>.sql.gz (when DESTINATION_DB_URL set)
```

- Plain SQL + gzip: restores across PostgreSQL major versions (custom-format
  dumps can embed version-specific `SET` lines that older servers reject).
- Use a dedicated backup role with `SELECT` on the Reflow schemas (or
  `pg_read_all_data`); never back up with the app role's credentials in
  scripts — inject the DSN from your secret store at runtime.
- Ship `backups/` to object storage with lifecycle retention (e.g. daily
  × 14d, weekly × 12). Verify `.sha256` after transfer.

Schedule example (cron, nightly):

```cron
15 2 * * *  cd /opt/reflow && DATABASE_URL=... bash scripts/backup.sh >> /var/log/reflow-backup.log 2>&1
```

## Restore

```bash
export DATABASE_URL='postgres://postgres:***@target-server:5432/postgres?sslmode=require'
REFLOW_RESTORE_CONFIRM=<target_db> bash scripts/restore.sh \
  backups/reflow-control-<ts>.sql.gz <target_db>
```

The script drops and recreates `<target_db>` (guarded by the confirm env
var and a system-database denylist), loads the dump, and prints row counts
for `runs`, `batches`, `checkpoints`. Then point the API/worker at the
restored DSN: completed runs still read `completed` with their checkpoint
positions, and paused/running runs resume from durable checkpoints.

### Restore drill (verified 2026-12-13)

1. `scripts/backup.sh` against a database containing completed + in-flight
   runs.
2. `scripts/restore.sh` into a fresh database on the same server.
3. Row counts match exactly (`runs`, `batches`, `checkpoints`).
4. Boot `reflow-api` against the restored DSN; `reflow job status` shows
   the prior run `completed` at its checkpoint (250 in the drill).

Re-run this drill quarterly and after every major version upgrade.

## Disaster scenarios

| Loss | Recovery |
|---|---|
| Control DB | Restore latest dump → API/worker resume; runs continue from checkpoints. Batches committed to destinations but not yet checkpointed reconcile via `_reflow_batch_log`. |
| Destination DB (data + batch log) | Restore destination backup. If the batch log is lost but data is not, re-running a job replays batches idempotently (`merge_upsert`) — checkpoint says where you were; the log's absence means Reconcile reports not-committed and the write is re-applied safely. |
| Temporal | Restore Temporal's DB per its docs, or accept workflow loss: control-DB runs in `running` state need operator action (cancel + start a new run for the remaining range; deterministic batch IDs prevent duplicates). |
| Everything | Restore control + destination + Temporal to the same point-in-time; reconcile any in-flight batch through `_reflow_batch_log` before resuming. |

## What backups do not protect against

- Source data loss (back up sources with their own tooling).
- Logical corruption replicated into backups (test restores; keep WAL/PITR
  if your RPO needs it — pg_dump is a logical snapshot, not PITR).
