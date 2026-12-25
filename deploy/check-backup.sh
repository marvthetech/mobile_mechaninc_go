#!/bin/sh
# Prove a backup can be restored, using a temporary database. Live data is
# never touched. Checks the newest backup unless you name one.
set -eu
cd "$(dirname "$0")/.."

dir=${BACKUP_DIR:-$HOME/repair-backups}
file=${1:-$(ls "$dir"/repair-*.dump 2>/dev/null | tail -n 1)}
[ -f "$file" ] || { echo "No backup found in $dir" >&2; exit 1; }

db() { docker compose exec -T db "$@"; }
drop() { db dropdb -U repair_owner --if-exists --force restore_check; }
drop 2>/dev/null
trap drop EXIT
db createdb -U repair_owner restore_check
db pg_restore -U repair_owner -d restore_check --exit-on-error < "$file"
count=$(db psql -U repair_owner -d restore_check -qAt -c "SELECT count(*) FROM public.repair_requests")
echo "Restored $file: $count requests"
