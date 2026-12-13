#!/usr/bin/env bash
# Back up the Reflow control database (projects, connections, jobs, runs,
# batches, checkpoints, audit/run events) with pg_dump in custom format,
# plus an optional destination database (which holds _reflow_batch_log
# markers and destination data) when DESTINATION_DB_URL is set.
#
#   DATABASE_URL=postgres://... bash scripts/backup.sh
#   DESTINATION_DB_URL=postgres://... bash scripts/backup.sh
#
# Output: $REFLOW_BACKUP_DIR (default ./backups)/
#   reflow-control-<timestamp>.sql.gz           (+ .sha256)
#   reflow-destination-<timestamp>.sql.gz       (+ .sha256, when requested)
# Plain SQL + gzip (not custom format) so restores work across
# PostgreSQL major versions. Retention is the operator's job
# (e.g. cron + object storage lifecycle).
set -euo pipefail

CONTROL_URL="${REFLOW_DATABASE_URL:-${DATABASE_URL:-}}"
[ -n "$CONTROL_URL" ] || { echo "FAIL: set DATABASE_URL (control plane)" >&2; exit 1; }
command -v pg_dump >/dev/null || { echo "FAIL: pg_dump not found" >&2; exit 1; }

OUT_DIR="${REFLOW_BACKUP_DIR:-./backups}"
mkdir -p "$OUT_DIR"
TS="$(date -u +%Y%m%dT%H%M%SZ)"

dump_one() {
  local url="$1" label="$2"
  local file="${OUT_DIR}/reflow-${label}-${TS}.sql.gz"
  echo "== backing up $label -> $file =="
  pg_dump --format=plain --no-owner --dbname="$url" | gzip > "$file"
  (cd "$OUT_DIR" && sha256sum "$(basename "$file")" > "$(basename "$file").sha256")
  ls -lh "$file"
}

dump_one "$CONTROL_URL" control
if [ -n "${DESTINATION_DB_URL:-}" ]; then
  dump_one "$DESTINATION_DB_URL" destination
fi

echo "BACKUP PASS ($OUT_DIR)"
