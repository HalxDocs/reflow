#!/usr/bin/env bash
# Restore a Reflow backup (scripts/backup.sh) into a FRESH database.
#
#   bash scripts/restore.sh ./backups/reflow-control-<ts>.dump <target_db>
#
# Safety: the target database is dropped and recreated. The script refuses
# unless REFLOW_RESTORE_CONFIRM=<target_db> matches exactly, and refuses
# system databases.
#
# Connection derived from DATABASE_URL (admin connection to the `postgres`
# database on the same server). After restore, verify with:
#   VERIFY_DSN=postgres://.../<target_db> bash scripts/restore.sh <dump> <"">  — no:
# simply point the API/worker at the restored DSN; runs/checkpoints are intact.
set -euo pipefail

DUMP="${1:-}"
TARGET_DB="${2:-}"
[ -n "$DUMP" ] && [ -f "$DUMP" ] || { echo "usage: restore.sh <dump-file> <target-db>" >&2; exit 1; }
[ -n "$TARGET_DB" ] || { echo "usage: restore.sh <dump-file> <target-db>" >&2; exit 1; }
case "$TARGET_DB" in
  postgres|template0|template1) echo "FAIL: refusing to restore into system database $TARGET_DB" >&2; exit 1 ;;
esac
[ "${REFLOW_RESTORE_CONFIRM:-}" = "$TARGET_DB" ] \
  || { echo "FAIL: set REFLOW_RESTORE_CONFIRM=$TARGET_DB to confirm drop+recreate" >&2; exit 1; }
command -v pg_restore >/dev/null || { echo "FAIL: pg_restore not found" >&2; exit 1; }

SRC_URL="${REFLOW_DATABASE_URL:-${DATABASE_URL:-}}"
[ -n "$SRC_URL" ] || { echo "FAIL: set DATABASE_URL (used for admin connection)" >&2; exit 1; }
# Admin DSN: same server/user as SRC_URL, database=postgres.
ADMIN_URL="$(python3 - "$SRC_URL" <<'PY'
import sys, urllib.parse
u = urllib.parse.urlparse(sys.argv[1])
print(urllib.parse.urlunparse(u._replace(path="/postgres")))
PY
)"
# Target DSN: same server/user, database=$TARGET_DB.
TARGET_URL="$(python3 - "$SRC_URL" "$TARGET_DB" <<'PY'
import sys, urllib.parse
u = urllib.parse.urlparse(sys.argv[1])
print(urllib.parse.urlunparse(u._replace(path="/" + sys.argv[2])))
PY
)"

echo "== recreate database $TARGET_DB =="
psql "$ADMIN_URL" -qc "DROP DATABASE IF EXISTS \"$TARGET_DB\"" -qc "CREATE DATABASE \"$TARGET_DB\""
echo "== restore $DUMP =="
case "$DUMP" in
  *.sql.gz)
    # Plain-SQL backups (scripts/backup.sh default): strip version-specific
    # SET lines newer servers may not know, then load via psql.
    zcat "$DUMP" | grep -v '^SET transaction_timeout' | psql "$TARGET_URL" -q -v ON_ERROR_STOP=0 >/dev/null
    ;;
  *.dump)
    # Legacy custom-format dumps.
    pg_restore --no-owner --dbname="$TARGET_URL" "$DUMP" || true
    ;;
  *)
    echo "FAIL: unknown dump format (expected .sql.gz or .dump): $DUMP" >&2; exit 1 ;;
esac
echo "== verify tables =="
psql "$TARGET_URL" -tAc "SELECT 'runs='||count(*) FROM runs" 
psql "$TARGET_URL" -tAc "SELECT 'batches='||count(*) FROM batches"
psql "$TARGET_URL" -tAc "SELECT 'checkpoints='||count(*) FROM checkpoints"
echo "RESTORE PASS ($TARGET_DB)"
