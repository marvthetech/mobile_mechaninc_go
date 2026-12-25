#!/bin/sh
# Save a dated copy of the database and delete copies older than 14 days.
# Old copies are deleted only after a new one has succeeded.
set -eu
umask 077 # Backups hold customer details, so only this user may read them.
cd "$(dirname "$0")/.."

dir=${BACKUP_DIR:-$HOME/repair-backups}
file="$dir/repair-$(date -u +%Y%m%dT%H%M%SZ).dump"
mkdir -p "$dir"
trap 'rm -f "$file.part"' EXIT

docker compose exec -T db pg_dump -U repair_owner -d raleigh_repair -Fc > "$file.part"
# Reject a damaged file before keeping it.
docker compose exec -T db pg_restore --list < "$file.part" > /dev/null
mv "$file.part" "$file"
find "$dir" -name 'repair-*.dump' -mtime +14 -delete
echo "Saved $file"
