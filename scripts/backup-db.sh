#!/bin/sh
set -eu

if [ "$#" -ne 2 ]; then
  echo "usage: $0 /path/to/valet.db /path/to/off-machine-backups" >&2
  exit 2
fi

source_db=$1
backup_dir=$2

if ! command -v sqlite3 >/dev/null 2>&1; then
  echo "sqlite3 is required" >&2
  exit 1
fi
if [ ! -f "$source_db" ]; then
  echo "database not found: $source_db" >&2
  exit 1
fi

mkdir -p "$backup_dir"
stamp=$(date -u +%Y%m%dT%H%M%SZ)
temporary="$backup_dir/.valet-$stamp.tmp.db"
destination="$backup_dir/valet-$stamp.db"
trap 'rm -f "$temporary"' EXIT HUP INT TERM

# .backup uses SQLite's online backup API, so this is consistent even while
# Valet is writing to the source database.
sqlite3 "$source_db" ".backup '$temporary'"

integrity=$(sqlite3 "$temporary" "PRAGMA integrity_check;")
if [ "$integrity" != "ok" ]; then
  echo "backup failed integrity check: $integrity" >&2
  exit 1
fi

chmod 600 "$temporary"
mv "$temporary" "$destination"
trap - EXIT HUP INT TERM
echo "$destination"
